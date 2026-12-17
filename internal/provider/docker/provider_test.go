package docker

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"zyp/internal/target"

	"github.com/docker/docker/api/types"
	"github.com/docker/docker/api/types/container"
)

type fakeContainerLister struct {
	containers []container.Summary
	err        error
}

func (f *fakeContainerLister) ContainerList(_ context.Context, _ container.ListOptions) ([]container.Summary, error) {
	return f.containers, f.err
}

func (f *fakeContainerLister) Ping(_ context.Context) (types.Ping, error) {
	if f.err != nil {
		return types.Ping{}, fmt.Errorf("Ping() = %v, want empty string", f.err)
	}
	return types.Ping{}, nil
}

func (f *fakeContainerLister) ContainerExecCreate(_ context.Context, _ string, _ container.ExecOptions) (container.ExecCreateResponse, error) {
	return container.ExecCreateResponse{}, errors.New("not implemented")
}

func (f *fakeContainerLister) ContainerExecAttach(_ context.Context, _ string, _ container.ExecAttachOptions) (types.HijackedResponse, error) {
	return types.HijackedResponse{}, errors.New("not implemented")
}

func (f *fakeContainerLister) ContainerExecInspect(_ context.Context, _ string) (container.ExecInspect, error) {
	return container.ExecInspect{}, errors.New("not implemented")
}

//nolint:gosec // test
const testPgURI = "postgresql://user:pass@localhost:5432/db"

func TestDockerProvider(t *testing.T) {
	tests := []struct {
		name        string
		containers  []container.Summary
		listErr     error
		wantTargets []target.Target
		wantErr     bool
		wantErrMsgs []string
	}{
		{
			name:       "no containers",
			containers: []container.Summary{},
			listErr:    nil,
			wantErr:    false,
		},
		{
			name: "container not opted in for backup",
			containers: []container.Summary{
				{
					Names:  []string{"/my-container"},
					ID:     "1234567890",
					Labels: map[string]string{"zyp.enable": "false", "zyp.kind": "postgres"},
				},
			},
			wantErr: false,
		},
		{
			name:    "Docker API Error",
			listErr: errors.New("BOOM"),
			wantErr: true,
		},
		{
			name: "prefixed container name",
			containers: []container.Summary{
				{
					Names:  []string{"/my-container"},
					ID:     "1234567890",
					Labels: map[string]string{"zyp.enable": "true", "zyp.kind": "postgres", "zyp.pg-uri": testPgURI},
				},
			},
			wantTargets: []target.Target{
				{
					Name:   "my-container",
					Kind:   target.KindPostgres,
					Source: testPgURI,
					Meta:   map[string]string{"docker.containerID": "1234567890"},
				},
			},
			wantErr: false,
		},
		{
			name: "non-prefixed container name",
			containers: []container.Summary{
				{
					Names:  []string{"my-container"},
					ID:     "1234567890",
					Labels: map[string]string{"zyp.enable": "true", "zyp.kind": "postgres", "zyp.pg-uri": testPgURI},
				},
			},
			wantTargets: []target.Target{
				{
					Name:   "my-container",
					Kind:   target.KindPostgres,
					Source: testPgURI,
					Meta:   map[string]string{"docker.containerID": "1234567890"},
				},
			},
			wantErr: false,
		},
		{
			name: "Invalid labels",
			containers: []container.Summary{
				{
					Names:  []string{"/my-container"},
					ID:     "1234567890",
					Labels: map[string]string{"zyp.enable": "true", "zyp.kind": "invalid-kind"},
				},
				{
					Names:  []string{"/my-container-2"},
					ID:     "0987654321",
					Labels: map[string]string{"zyp.enable": "true"},
				},
				{
					Names:  []string{"/my-container-3"},
					ID:     "1122334455",
					Labels: map[string]string{"zyp.enable": "true", "zyp.kind": "postgres", "zyp.pg-uri": testPgURI},
				},
			},
			wantTargets: []target.Target{
				{
					Name:   "my-container-3",
					Kind:   target.KindPostgres,
					Source: testPgURI,
					Meta:   map[string]string{"docker.containerID": "1122334455"},
				},
			},
			wantErr: true,
			wantErrMsgs: []string{
				"container my-container: unsupported kind invalid-kind",
				"container my-container-2: zyp.kind label is not set",
			},
		},
		{
			name: "typo'd labels don't stop valid containers",
			containers: []container.Summary{
				{
					Names:  []string{"/typo"},
					ID:     "1234567890",
					Labels: map[string]string{"zyp.enabled": "true", "zyp.kind": "postgres", "zyp.pg-uri": testPgURI},
				},
				{
					Names:  []string{"/valid"},
					ID:     "0987654321",
					Labels: map[string]string{"zyp.enable": "true", "zyp.kind": "postgres", "zyp.pg-uri": testPgURI},
				},
			},
			wantTargets: []target.Target{
				{
					Name:   "valid",
					Kind:   target.KindPostgres,
					Source: testPgURI,
					Meta:   map[string]string{"docker.containerID": "0987654321"},
				},
			},
			wantErr:     true,
			wantErrMsgs: []string{"container typo: unknown label(s) zyp.enabled"},
		},
		{
			name: "multiple valid kinds",
			containers: []container.Summary{
				{
					Names:  []string{"/my-container"},
					ID:     "1234567890",
					Labels: map[string]string{"zyp.enable": "true", "zyp.kind": "postgres", "zyp.pg-uri": testPgURI},
				},
				{
					Names:  []string{"/my-container-2"},
					ID:     "0987654321",
					Labels: map[string]string{"zyp.enable": "true", "zyp.kind": "sqlite", "zyp.file-path": "/data/db.sqlite"},
					Mounts: []container.MountPoint{
						{
							Destination: "/data",
							Source:      "/mnt/data",
						},
					},
				},
				{
					Names:  []string{"/my-container-3"},
					ID:     "1122334455",
					Labels: map[string]string{"zyp.enable": "true"},
				},
			},
			wantTargets: []target.Target{
				{
					Name:   "my-container",
					Kind:   target.KindPostgres,
					Source: testPgURI,
					Meta:   map[string]string{"docker.containerID": "1234567890"},
				},
				{
					Name:   "my-container-2",
					Kind:   target.KindSQLite,
					Source: "/mnt/data/db.sqlite",
					Meta:   map[string]string{"docker.containerID": "0987654321"},
				},
			},
			wantErr:     true,
			wantErrMsgs: []string{"container my-container-3: zyp.kind label is not set"},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			p := &Provider{
				cli: &fakeContainerLister{
					containers: test.containers,
					err:        test.listErr,
				},
			}

			got, err := p.Discover(context.Background())

			if (err != nil) != test.wantErr {
				t.Errorf("Discover() error = %v, wantErr %v", err, test.wantErr)
			}

			for _, msg := range test.wantErrMsgs {
				if err == nil || !strings.Contains(err.Error(), msg) {
					t.Errorf("Discover() error = %v, want it to contain %q", err, msg)
				}
			}

			if !reflect.DeepEqual(got, test.wantTargets) {
				t.Errorf("Discover() = %v, want %v", got, test.wantTargets)
			}
		})
	}
}

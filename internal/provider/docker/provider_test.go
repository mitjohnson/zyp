package docker

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"reflect"
	"strings"
	"testing"
	"zyp/internal/target"

	"github.com/docker/docker/api/types"
	"github.com/docker/docker/api/types/container"
	"github.com/docker/docker/pkg/stdcopy"
)

type fakeContainerLister struct {
	containers []container.Summary
	err        error

	// exec behaviour
	execStdout   string
	execStderr   string
	execExitCode int
	createErr    error
	attachErr    error
	inspectErr   error
	execHang     bool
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
	if f.createErr != nil {
		return container.ExecCreateResponse{}, f.createErr
	}
	return container.ExecCreateResponse{ID: "exec-id"}, nil
}

func (f *fakeContainerLister) ContainerExecAttach(_ context.Context, _ string, _ container.ExecAttachOptions) (types.HijackedResponse, error) {
	if f.attachErr != nil {
		return types.HijackedResponse{}, f.attachErr
	}

	if f.execHang {
		client, _ := net.Pipe()
		return types.HijackedResponse{Conn: client, Reader: bufio.NewReader(client)}, nil
	}

	var stream bytes.Buffer
	if f.execStdout != "" {
		if _, err := stdcopy.NewStdWriter(&stream, stdcopy.Stdout).Write([]byte(f.execStdout)); err != nil {
			return types.HijackedResponse{}, err
		}
	}
	if f.execStderr != "" {
		if _, err := stdcopy.NewStdWriter(&stream, stdcopy.Stderr).Write([]byte(f.execStderr)); err != nil {
			return types.HijackedResponse{}, err
		}
	}

	conn, _ := net.Pipe()
	return types.HijackedResponse{Conn: conn, Reader: bufio.NewReader(&stream)}, nil
}

func (f *fakeContainerLister) ContainerExecInspect(_ context.Context, _ string) (container.ExecInspect, error) {
	if f.inspectErr != nil {
		return container.ExecInspect{}, f.inspectErr
	}
	return container.ExecInspect{ExitCode: f.execExitCode}, nil
}

//nolint:gosec // test
const (
	testPgURI          = "postgresql://user:pass@localhost:5432/db"
	testImmichPgURI    = "postgres://postgres:pw@postgres:5432/immich"
	testPaperlessPgURI = "postgres://paperless:pw@postgres:5432/paperless"
)

func TestDockerProvider(t *testing.T) {
	tests := []struct {
		name         string
		containers   []container.Summary
		listErr      error
		wantTargets  []target.Target
		wantErr      bool
		wantErrMsgs  []string
		wantErrCount int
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
			name: "apps sharing one postgres container",
			containers: []container.Summary{
				{
					Names: []string{"/postgres"},
					ID:    "db-id",
				},
				{
					Names: []string{"/immich"},
					ID:    "immich-id",
					Labels: map[string]string{
						"zyp.enable": "true", "zyp.kind": "postgres",
						"zyp.pg-uri": testImmichPgURI, "zyp.pg-container": "postgres",
					},
				},
				{
					Names: []string{"/paperless"},
					ID:    "paperless-id",
					Labels: map[string]string{
						"zyp.enable": "true", "zyp.kind": "postgres",
						"zyp.pg-uri": testPaperlessPgURI, "zyp.pg-container": "postgres",
					},
				},
			},
			wantTargets: []target.Target{
				{
					Name:   "immich",
					Kind:   target.KindPostgres,
					Source: testImmichPgURI,
					Meta:   map[string]string{"docker.containerID": "db-id", "docker.pg-container": "postgres"},
				},
				{
					Name:   "paperless",
					Kind:   target.KindPostgres,
					Source: testPaperlessPgURI,
					Meta:   map[string]string{"docker.containerID": "db-id", "docker.pg-container": "postgres"},
				},
			},
		},
		{
			name: "duplicate zyp.name skips both containers",
			containers: []container.Summary{
				{
					Names:  []string{"/app-a"},
					ID:     "a-id",
					Labels: map[string]string{"zyp.enable": "true", "zyp.kind": "postgres", "zyp.pg-uri": testPgURI, "zyp.name": "app"},
				},
				{
					Names:  []string{"/app-b"},
					ID:     "b-id",
					Labels: map[string]string{"zyp.enable": "true", "zyp.kind": "postgres", "zyp.pg-uri": testPgURI, "zyp.name": "app"},
				},
				{
					Names:  []string{"/other"},
					ID:     "other-id",
					Labels: map[string]string{"zyp.enable": "true", "zyp.kind": "postgres", "zyp.pg-uri": testPgURI},
				},
			},
			wantTargets: []target.Target{
				{
					Name:   "other",
					Kind:   target.KindPostgres,
					Source: testPgURI,
					Meta:   map[string]string{"docker.containerID": "other-id"},
				},
			},
			wantErr:     true,
			wantErrMsgs: []string{`target name "app" is used by containers app-a, app-b; skipping all of them`},
		},
		{
			name: "groups become separate targets, and a broken group doesn't drop the others",
			containers: []container.Summary{
				{
					Names: []string{"/app"},
					ID:    "app-id",
					Labels: map[string]string{
						"zyp.enable":       "true",
						"zyp.db.kind":      "postgres",
						"zyp.db.pg-uri":    testPgURI,
						"zyp.cache.kind":   "postgres",
						"zyp.cache.pg-url": testPgURI,
					},
				},
			},
			wantTargets: []target.Target{
				{
					Name:   "app-db",
					Kind:   target.KindPostgres,
					Source: testPgURI,
					Meta:   map[string]string{"docker.containerID": "app-id", "docker.group": "db"},
				},
			},
			wantErr:     true,
			wantErrMsgs: []string{"container app (group cache): unknown label(s) zyp.cache.pg-url"},
		},
		{
			name: "a group's name clashing with another container names the group",
			containers: []container.Summary{
				{
					Names:  []string{"/app"},
					ID:     "app-id",
					Labels: map[string]string{"zyp.enable": "true", "zyp.db.kind": "postgres", "zyp.db.pg-uri": testPgURI},
				},
				{
					Names:  []string{"/app-db"},
					ID:     "app-db-id",
					Labels: map[string]string{"zyp.enable": "true", "zyp.kind": "postgres", "zyp.pg-uri": testPgURI},
				},
			},
			wantErr:     true,
			wantErrMsgs: []string{`target name "app-db" is used by containers app (group db), app-db; skipping all of them`},
		},
		{
			name: "two groups of one container with the same name are both skipped",
			containers: []container.Summary{
				{
					Names: []string{"/app"},
					ID:    "app-id",
					Labels: map[string]string{
						"zyp.enable":   "true",
						"zyp.a.kind":   "postgres",
						"zyp.a.pg-uri": testPgURI,
						"zyp.a.name":   "shared",
						"zyp.b.kind":   "postgres",
						"zyp.b.pg-uri": testPgURI,
						"zyp.b.name":   "shared",
					},
				},
			},
			wantErr:     true,
			wantErrMsgs: []string{`target name "shared" is used by containers app (group a), app (group b); skipping all of them`},
		},
		{
			name: "zyp.name matching another container's default name",
			containers: []container.Summary{
				{
					Names:  []string{"/paperless-old"},
					ID:     "old-id",
					Labels: map[string]string{"zyp.enable": "true", "zyp.kind": "postgres", "zyp.pg-uri": testPgURI, "zyp.name": "paperless"},
				},
				{
					Names:  []string{"/paperless"},
					ID:     "new-id",
					Labels: map[string]string{"zyp.enable": "true", "zyp.kind": "postgres", "zyp.pg-uri": testPgURI},
				},
			},
			wantErr:     true,
			wantErrMsgs: []string{`target name "paperless" is used by containers paperless, paperless-old; skipping all of them`},
		},
		{
			name: "three containers sharing a name give one error",
			containers: []container.Summary{
				{
					Names:  []string{"/c"},
					ID:     "c-id",
					Labels: map[string]string{"zyp.enable": "true", "zyp.kind": "postgres", "zyp.pg-uri": testPgURI, "zyp.name": "db"},
				},
				{
					Names:  []string{"/a"},
					ID:     "a-id",
					Labels: map[string]string{"zyp.enable": "true", "zyp.kind": "postgres", "zyp.pg-uri": testPgURI, "zyp.name": "db"},
				},
				{
					Names:  []string{"/b"},
					ID:     "b-id",
					Labels: map[string]string{"zyp.enable": "true", "zyp.kind": "postgres", "zyp.pg-uri": testPgURI, "zyp.name": "db"},
				},
			},
			wantErr:      true,
			wantErrMsgs:  []string{`target name "db" is used by containers a, b, c; skipping all of them`},
			wantErrCount: 1,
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
					Root:   "/mnt/data",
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

			if test.wantErrCount != 0 {
				var count int
				if joined, ok := err.(interface{ Unwrap() []error }); ok {
					count = len(joined.Unwrap())
				}
				if count != test.wantErrCount {
					t.Errorf("Discover() returned %d errors, want %d: %v", count, test.wantErrCount, err)
				}
			}

			if !reflect.DeepEqual(got, test.wantTargets) {
				t.Errorf("Discover() = %v, want %v", got, test.wantTargets)
			}
		})
	}
}

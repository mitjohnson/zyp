package docker

import (
	"reflect"
	"testing"

	"zyp/internal/target"

	"github.com/docker/docker/api/types/container"
)

const testContainerID = "container-id-123"

func TestParseLabels(t *testing.T) {
	t.Run("not opted in", func(t *testing.T) {
		_, ok, err := parseLabels("test-container", testContainerID, map[string]string{}, nil)
		if ok {
			t.Errorf("ok = %v, want false", ok)
		}
		if err != nil {
			t.Errorf("err = %v, want nil", err)
		}
	})

	t.Run("unknown backup.kind errors", func(t *testing.T) {
		_, ok, err := parseLabels("test-container", testContainerID, map[string]string{
			"zyp.enable": "true",
			"zyp.kind":   "mongodb",
		}, nil)
		if ok {
			t.Errorf("ok = %v, want false", ok)
		}
		if err == nil {
			t.Error("err = nil, want an error")
		}
	})

	t.Run("sqlite", func(t *testing.T) {
		tests := []struct {
			name       string
			labels     map[string]string
			mounts     []container.MountPoint
			wantOk     bool
			wantErr    bool
			wantTarget target.Target
		}{
			{
				name: "missing backup.path errors",
				labels: map[string]string{
					"zyp.enable": "true",
					"zyp.kind":   "sqlite",
				},
				wantOk:  false,
				wantErr: true,
			},
			{
				name: "resolves host path via matching mount",
				labels: map[string]string{
					"zyp.enable":    "true",
					"zyp.kind":      "sqlite",
					"zyp.file-path": "/data/db.sqlite3",
				},
				mounts: []container.MountPoint{
					{Destination: "/data", Source: "/srv/prod/vaultwarden/data"},
				},
				wantOk: true,
				wantTarget: target.Target{
					Name:   "test-container",
					Kind:   target.KindSQLite,
					Source: "/srv/prod/vaultwarden/data/db.sqlite3",
					Meta:   map[string]string{"docker.containerID": testContainerID},
				},
			},
			{
				name: "zyp.name overrides container name",
				labels: map[string]string{
					"zyp.enable":    "true",
					"zyp.kind":      "sqlite",
					"zyp.file-path": "/data/db.sqlite3",
					"zyp.name":      "vaultwarden-db",
				},
				mounts: []container.MountPoint{
					{Destination: "/data", Source: "/srv/prod/vaultwarden/data"},
				},
				wantOk: true,
				wantTarget: target.Target{
					Name:   "vaultwarden-db",
					Kind:   target.KindSQLite,
					Source: "/srv/prod/vaultwarden/data/db.sqlite3",
					Meta:   map[string]string{"docker.containerID": testContainerID},
				},
			},
			{
				name: "no matching mount errors",
				labels: map[string]string{
					"zyp.enable":    "true",
					"zyp.kind":      "sqlite",
					"zyp.file-path": "/data/db.sqlite3",
				},
				mounts: []container.MountPoint{
					{Destination: "/other", Source: "/srv/prod/other/data"},
				},
				wantOk:  false,
				wantErr: true,
			},
			{
				name: "mount destination prefix boundary is respected",
				labels: map[string]string{
					"zyp.enable":    "true",
					"zyp.kind":      "sqlite",
					"zyp.file-path": "/data2/db.sqlite3",
				},
				mounts: []container.MountPoint{
					{Destination: "/data", Source: "/srv/prod/vaultwarden/data"},
				},
				wantOk:  false,
				wantErr: true,
			},
		}

		for _, test := range tests {
			t.Run(test.name, func(t *testing.T) {
				got, ok, err := parseLabels("test-container", testContainerID, test.labels, test.mounts)

				if ok != test.wantOk {
					t.Errorf("ok = %v, want %v", ok, test.wantOk)
				}
				if (err != nil) != test.wantErr {
					t.Errorf("err = %v, wantErr %v", err, test.wantErr)
				}
				if test.wantOk && !reflect.DeepEqual(got, test.wantTarget) {
					t.Errorf("target = %+v, want %+v", got, test.wantTarget)
				}
			})
		}
	})

	t.Run("postgres", func(t *testing.T) {
		tests := []struct {
			name       string
			labels     map[string]string
			wantOk     bool
			wantErr    bool
			wantTarget target.Target
		}{
			{
				name: "missing zyp.pg-uri errors",
				labels: map[string]string{
					"zyp.enable": "true",
					"zyp.kind":   "postgres",
				},
				wantOk:  false,
				wantErr: true,
			},
			{
				name: "resolves pg-uri as-is",
				//nolint:gosec // test
				labels: map[string]string{
					"zyp.enable": "true",
					"zyp.kind":   "postgres",
					"zyp.pg-uri": "postgresql://user:pass@localhost:5432/app",
				},
				wantOk: true,
				//nolint:gosec // test
				wantTarget: target.Target{
					Name:   "test-container",
					Kind:   target.KindPostgres,
					Source: "postgresql://user:pass@localhost:5432/app",
					Meta:   map[string]string{"docker.containerID": testContainerID},
				},
			},
			{
				name: "zyp.pg-restrict-key opts into a fixed restic-friendly key",
				//nolint:gosec // test
				labels: map[string]string{
					"zyp.enable":          "true",
					"zyp.kind":            "postgres",
					"zyp.pg-uri":          "postgresql://user:pass@localhost:5432/app",
					"zyp.pg-restrict-key": "myChosenKey123",
				},
				wantOk: true,
				//nolint:gosec // test
				wantTarget: target.Target{
					Name:   "test-container",
					Kind:   target.KindPostgres,
					Source: "postgresql://user:pass@localhost:5432/app",
					Meta: map[string]string{
						"docker.containerID":    testContainerID,
						"postgres.restrict-key": "myChosenKey123",
					},
				},
			},
			{
				name: "zyp.pg-restrict-key with punctuation errors, matching pg_dump's own requirement",
				//nolint:gosec // test
				labels: map[string]string{
					"zyp.enable":          "true",
					"zyp.kind":            "postgres",
					"zyp.pg-uri":          "postgresql://user:pass@localhost:5432/app",
					"zyp.pg-restrict-key": "my-chosen-key",
				},
				wantOk:  false,
				wantErr: true,
			},
		}

		for _, test := range tests {
			t.Run(test.name, func(t *testing.T) {
				got, ok, err := parseLabels("test-container", testContainerID, test.labels, nil)

				if ok != test.wantOk {
					t.Errorf("ok = %v, want %v", ok, test.wantOk)
				}
				if (err != nil) != test.wantErr {
					t.Errorf("err = %v, wantErr %v", err, test.wantErr)
				}
				if test.wantOk && !reflect.DeepEqual(got, test.wantTarget) {
					t.Errorf("target = %+v, want %+v", got, test.wantTarget)
				}
			})
		}
	})
}

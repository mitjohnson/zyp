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

	t.Run("missing zyp.kind errors", func(t *testing.T) {
		for name, labels := range map[string]map[string]string{
			"label absent": {"zyp.enable": "true"},
			"label empty":  {"zyp.enable": "true", "zyp.kind": ""},
		} {
			t.Run(name, func(t *testing.T) {
				_, ok, err := parseLabels("test-container", testContainerID, labels, nil)
				if ok {
					t.Errorf("ok = %v, want false", ok)
				}
				want := "container test-container: zyp.kind label is not set"
				if err == nil || err.Error() != want {
					t.Errorf("err = %v, want %q", err, want)
				}
			})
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

	t.Run("path traversal safety", func(t *testing.T) {
		tests := []struct {
			name    string
			labels  map[string]string
			mounts  []container.MountPoint
			wantOk  bool
			wantErr bool
		}{
			{
				name: "zyp.name with parent directory traversal is rejected",
				labels: map[string]string{
					"zyp.enable":    "true",
					"zyp.kind":      "sqlite",
					"zyp.file-path": "/data/db.sqlite3",
					"zyp.name":      "../../etc/passwd",
				},
				mounts: []container.MountPoint{
					{Destination: "/data", Source: "/srv/prod/vaultwarden/data"},
				},
				wantOk:  false,
				wantErr: true,
			},
			{
				name: "zyp.name with embedded traversal segment is rejected",
				labels: map[string]string{
					"zyp.enable":    "true",
					"zyp.kind":      "sqlite",
					"zyp.file-path": "/data/db.sqlite3",
					"zyp.name":      "foo/../bar",
				},
				mounts: []container.MountPoint{
					{Destination: "/data", Source: "/srv/prod/vaultwarden/data"},
				},
				wantOk:  false,
				wantErr: true,
			},
			{
				name: "zyp.file-path escaping the mount via parent directory segments is rejected, even with a safe name",
				labels: map[string]string{
					"zyp.enable":    "true",
					"zyp.kind":      "sqlite",
					"zyp.file-path": "/data/../../../etc/shadow",
					"zyp.name":      "totally-safe-name",
				},
				mounts: []container.MountPoint{
					{Destination: "/data", Source: "/srv/prod/vaultwarden/data"},
				},
				wantOk:  false,
				wantErr: true,
			},
			{
				name: "zyp.file-path escaping the mount from a subdirectory is rejected",
				labels: map[string]string{
					"zyp.enable":    "true",
					"zyp.kind":      "sqlite",
					"zyp.file-path": "/data/sub/../../outside/secret",
					"zyp.name":      "totally-safe-name",
				},
				mounts: []container.MountPoint{
					{Destination: "/data", Source: "/srv/prod/vaultwarden/data"},
				},
				wantOk:  false,
				wantErr: true,
			},
			{
				name: "zyp.file-path ending in a traversal segment is rejected",
				labels: map[string]string{
					"zyp.enable":    "true",
					"zyp.kind":      "sqlite",
					"zyp.file-path": "/data/foo/..",
					"zyp.name":      "totally-safe-name",
				},
				mounts: []container.MountPoint{
					{Destination: "/data", Source: "/srv/prod/vaultwarden/data"},
				},
				wantOk:  false,
				wantErr: true,
			},
			{
				name: "both an unsafe name and a traversing source is rejected",
				labels: map[string]string{
					"zyp.enable":    "true",
					"zyp.kind":      "sqlite",
					"zyp.file-path": "/data/../../etc/shadow",
					"zyp.name":      "../evil",
				},
				mounts: []container.MountPoint{
					{Destination: "/data", Source: "/srv/prod/vaultwarden/data"},
				},
				wantOk:  false,
				wantErr: true,
			},
			{
				name: "a filename that merely contains dots, without a traversal segment, is allowed",
				labels: map[string]string{
					"zyp.enable":    "true",
					"zyp.kind":      "sqlite",
					"zyp.file-path": "/data/db..backup.sqlite3",
					"zyp.name":      "totally-safe-name",
				},
				mounts: []container.MountPoint{
					{Destination: "/data", Source: "/srv/prod/vaultwarden/data"},
				},
				wantOk:  true,
				wantErr: false,
			},
		}

		for _, test := range tests {
			t.Run(test.name, func(t *testing.T) {
				_, ok, err := parseLabels("test-container", testContainerID, test.labels, test.mounts)

				if ok != test.wantOk {
					t.Errorf("ok = %v, want %v", ok, test.wantOk)
				}
				if (err != nil) != test.wantErr {
					t.Errorf("err = %v, wantErr %v", err, test.wantErr)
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

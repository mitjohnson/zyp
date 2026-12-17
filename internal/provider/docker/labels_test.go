package docker

import (
	"reflect"
	"strings"
	"testing"

	"zyp/internal/target"

	"github.com/docker/docker/api/types/container"
)

const testContainerID = "container-id-123"

func TestParseLabels(t *testing.T) {
	t.Run("not opted in", func(t *testing.T) {
		_, ok, err := parseLabels("test-container", testContainerID, map[string]string{}, nil, nil)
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
		}, nil, nil)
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
				_, ok, err := parseLabels("test-container", testContainerID, labels, nil, nil)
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

	t.Run("whitespace-only zyp.kind errors as unsupported", func(t *testing.T) {
		_, ok, err := parseLabels("test-container", testContainerID, map[string]string{
			"zyp.enable": "true",
			"zyp.kind":   " ",
		}, nil, nil)
		if ok {
			t.Errorf("ok = %v, want false", ok)
		}
		if err == nil {
			t.Fatal("err = nil, want an error")
		}
		if !strings.Contains(err.Error(), "unsupported") {
			t.Errorf("err = %v, want it to mention unsupported kind", err)
		}
	})

	t.Run("label combinations", func(t *testing.T) {
		//nolint:gosec // test
		const pgURI = "postgresql://user:pass@localhost:5432/app"
		pgTarget := func(compress bool) target.Target {
			return target.Target{
				Name:     "test-container",
				Kind:     target.KindPostgres,
				Source:   pgURI,
				Compress: compress,
				Meta:     map[string]string{"docker.containerID": testContainerID},
			}
		}

		tests := []struct {
			name       string
			labels     map[string]string
			wantOk     bool
			wantTarget target.Target
			wantErrMsg string
		}{
			{
				name:   "other tools labels are ignored",
				labels: map[string]string{"com.docker.compose.service": "db", "traefik.enable": "true"},
			},
			{
				name:   "explicitly disabled container is skipped even with bad labels",
				labels: map[string]string{"zyp.enable": "false", "zyp.kind": "mongodb", "zyp.pg-url": "x"},
			},
			{
				name:       "zyp.enable=True is accepted",
				labels:     map[string]string{"zyp.enable": "True", "zyp.kind": "postgres", "zyp.pg-uri": pgURI},
				wantOk:     true,
				wantTarget: pgTarget(false),
			},
			{
				name:       "zyp.enable=1 is accepted",
				labels:     map[string]string{"zyp.enable": "1", "zyp.kind": "postgres", "zyp.pg-uri": pgURI},
				wantOk:     true,
				wantTarget: pgTarget(false),
			},
			{
				name:       "zyp.enable=yes errors",
				labels:     map[string]string{"zyp.enable": "yes", "zyp.kind": "postgres", "zyp.pg-uri": pgURI},
				wantErrMsg: `container test-container: zyp.enable must be true or false, got "yes"`,
			},
			{
				name:       "typo in zyp.enable is reported by name",
				labels:     map[string]string{"zyp.enabled": "true", "zyp.kind": "postgres", "zyp.pg-uri": pgURI},
				wantErrMsg: "container test-container: unknown label(s) zyp.enabled",
			},
			{
				name:       "zyp labels without zyp.enable error",
				labels:     map[string]string{"zyp.kind": "postgres", "zyp.pg-uri": pgURI},
				wantErrMsg: "container test-container: has zyp.* labels but zyp.enable is not set",
			},
			{
				name:       "unknown labels are listed sorted",
				labels:     map[string]string{"zyp.enable": "true", "zyp.kind": "postgres", "zyp.pg-uri": pgURI, "zyp.pg-url": "x", "zyp.compres": "true"},
				wantErrMsg: "container test-container: unknown label(s) zyp.compres, zyp.pg-url",
			},
			{
				name:       "label for another kind errors",
				labels:     map[string]string{"zyp.enable": "true", "zyp.kind": "sqlite", "zyp.file-path": "/data/db.sqlite", "zyp.pg-uri": pgURI},
				wantErrMsg: "container test-container: label zyp.pg-uri does not apply to kind sqlite",
			},
			{
				name:       "zyp.compress=yes errors",
				labels:     map[string]string{"zyp.enable": "true", "zyp.kind": "postgres", "zyp.pg-uri": pgURI, "zyp.compress": "yes"},
				wantErrMsg: `container test-container: zyp.compress must be true or false, got "yes"`,
			},
			{
				name:   "explicitly disabled container is skipped even with malformed zyp.compress",
				labels: map[string]string{"zyp.enable": "false", "zyp.kind": "postgres", "zyp.pg-uri": pgURI, "zyp.compress": "yes"},
			},
			{
				name:       "zyp.compress=1 enables compression",
				labels:     map[string]string{"zyp.enable": "true", "zyp.kind": "postgres", "zyp.pg-uri": pgURI, "zyp.compress": "1"},
				wantOk:     true,
				wantTarget: pgTarget(true),
			},
		}

		for _, test := range tests {
			t.Run(test.name, func(t *testing.T) {
				got, ok, err := parseLabels("test-container", testContainerID, test.labels, nil, nil)
				if ok != test.wantOk {
					t.Errorf("ok = %v, want %v", ok, test.wantOk)
				}
				if test.wantErrMsg == "" && err != nil {
					t.Errorf("err = %v, want nil", err)
				}
				if test.wantErrMsg != "" && (err == nil || err.Error() != test.wantErrMsg) {
					t.Errorf("err = %v, want %q", err, test.wantErrMsg)
				}
				if test.wantOk && !reflect.DeepEqual(got, test.wantTarget) {
					t.Errorf("target = %+v, want %+v", got, test.wantTarget)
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
				got, ok, err := parseLabels("test-container", testContainerID, test.labels, test.mounts, nil)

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
				_, ok, err := parseLabels("test-container", testContainerID, test.labels, test.mounts, nil)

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
				got, ok, err := parseLabels("test-container", testContainerID, test.labels, nil, nil)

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

	t.Run("zyp.pg-container", func(t *testing.T) {
		//nolint:gosec // test
		const pgURI = "postgresql://paperless:pass@postgres:5432/paperless"
		const dbID = "db-container-id"
		lookup := func(name string) (string, bool) {
			if name == "postgres" {
				return dbID, true
			}
			return "", false
		}

		tests := []struct {
			name       string
			labels     map[string]string
			wantOk     bool
			wantErrMsg string
			wantTarget target.Target
		}{
			{
				name: "execs into the named container",
				labels: map[string]string{
					"zyp.enable":       "true",
					"zyp.kind":         "postgres",
					"zyp.pg-uri":       pgURI,
					"zyp.pg-container": "postgres",
				},
				wantOk: true,
				wantTarget: target.Target{
					Name:   "test-container",
					Kind:   target.KindPostgres,
					Source: pgURI,
					Meta: map[string]string{
						"docker.containerID":  dbID,
						"docker.pg-container": "postgres",
					},
				},
			},
			{
				name: "container that is not running errors",
				labels: map[string]string{
					"zyp.enable":       "true",
					"zyp.kind":         "postgres",
					"zyp.pg-uri":       pgURI,
					"zyp.pg-container": "missing",
				},
				wantErrMsg: `container test-container: zyp.pg-container "missing" is not a running container`,
			},
			{
				name: "invalid container name errors",
				labels: map[string]string{
					"zyp.enable":       "true",
					"zyp.kind":         "postgres",
					"zyp.pg-uri":       pgURI,
					"zyp.pg-container": "../postgres",
				},
				wantErrMsg: `container test-container: zyp.pg-container "../postgres" is not a valid container name`,
			},
			{
				name: "does not apply to sqlite",
				labels: map[string]string{
					"zyp.enable":       "true",
					"zyp.kind":         "sqlite",
					"zyp.file-path":    "/data/app.db",
					"zyp.pg-container": "postgres",
				},
				wantErrMsg: "container test-container: label zyp.pg-container does not apply to kind sqlite",
			},
		}

		for _, test := range tests {
			t.Run(test.name, func(t *testing.T) {
				got, ok, err := parseLabels("test-container", testContainerID, test.labels, nil, lookup)
				if ok != test.wantOk {
					t.Errorf("ok = %v, want %v", ok, test.wantOk)
				}
				if test.wantErrMsg != "" {
					if err == nil || err.Error() != test.wantErrMsg {
						t.Errorf("err = %v, want %q", err, test.wantErrMsg)
					}
					return
				}
				if err != nil {
					t.Fatalf("err = %v, want nil", err)
				}
				if !reflect.DeepEqual(got, test.wantTarget) {
					t.Errorf("target = %+v, want %+v", got, test.wantTarget)
				}
			})
		}
	})
}

package docker

import (
	"reflect"
	"strings"
	"testing"

	"zyp/internal/target"

	"github.com/docker/docker/api/types/container"
)

const testContainerID = "container-id-123"

func parseOne(t *testing.T, labels map[string]string, mounts []container.MountPoint, running map[string]string) (target.Target, bool, error) {
	t.Helper()
	targets, err := parseLabels("test-container", testContainerID, labels, mounts, running)
	switch len(targets) {
	case 0:
		return target.Target{}, false, err
	case 1:
		return targets[0], true, err
	default:
		t.Fatalf("parseLabels() returned %d targets, want at most 1: %+v", len(targets), targets)
		return target.Target{}, false, err
	}
}

func TestParseLabels(t *testing.T) {
	t.Run("not opted in", func(t *testing.T) {
		_, ok, err := parseOne(t, map[string]string{}, nil, nil)
		if ok {
			t.Errorf("ok = %v, want false", ok)
		}
		if err != nil {
			t.Errorf("err = %v, want nil", err)
		}
	})

	t.Run("unknown backup.kind errors", func(t *testing.T) {
		_, ok, err := parseOne(t, map[string]string{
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
				_, ok, err := parseOne(t, labels, nil, nil)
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
		_, ok, err := parseOne(t, map[string]string{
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
				got, ok, err := parseOne(t, test.labels, nil, nil)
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
					Root:   "/srv/prod/vaultwarden/data",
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
					Root:   "/srv/prod/vaultwarden/data",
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
				got, ok, err := parseOne(t, test.labels, test.mounts, nil)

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
				_, ok, err := parseOne(t, test.labels, test.mounts, nil)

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
					Name:    "test-container",
					Kind:    target.KindPostgres,
					Source:  "postgresql://user:pass@localhost:5432/app",
					Options: map[string]string{"pg-restrict-key": "myChosenKey123"},
					Meta:    map[string]string{"docker.containerID": testContainerID},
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
				got, ok, err := parseOne(t, test.labels, nil, nil)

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
		longName := strings.Repeat("a", 80)
		running := map[string]string{"postgres": dbID, longName: "long-id"}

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
				name: "long container names are allowed, as in docker",
				labels: map[string]string{
					"zyp.enable":       "true",
					"zyp.kind":         "postgres",
					"zyp.pg-uri":       pgURI,
					"zyp.pg-container": longName,
				},
				wantOk: true,
				wantTarget: target.Target{
					Name:   "test-container",
					Kind:   target.KindPostgres,
					Source: pgURI,
					Meta: map[string]string{
						"docker.containerID":  "long-id",
						"docker.pg-container": longName,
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
				got, ok, err := parseOne(t, test.labels, nil, running)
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

func errStrings(err error) []string {
	if err == nil {
		return nil
	}
	if joined, ok := err.(interface{ Unwrap() []error }); ok {
		var msgs []string
		for _, e := range joined.Unwrap() {
			msgs = append(msgs, e.Error())
		}
		return msgs
	}
	return []string{err.Error()}
}

func TestParseLabels_Groups(t *testing.T) {
	//nolint:gosec // test
	const pgURI = "postgresql://app:pass@postgres:5432/app"
	mounts := []container.MountPoint{{Destination: "/data", Source: "/srv/app/data"}}
	running := map[string]string{"postgres": "db-container-id"}

	meta := func(group string) map[string]string {
		m := map[string]string{"docker.containerID": testContainerID}
		if group != "" {
			m["docker.group"] = group
		}
		return m
	}
	sqlite := func(name, group string) target.Target {
		return target.Target{Name: name, Kind: target.KindSQLite, Source: "/srv/app/data/app.db", Root: "/srv/app/data", Meta: meta(group)}
	}
	files := func(name, group string) target.Target {
		return target.Target{Name: name, Kind: target.KindFile, Source: "/srv/app/data/uploads", Root: "/srv/app/data", Meta: meta(group)}
	}
	withRepo := func(t target.Target, repo string, compress bool) target.Target {
		t.Repository, t.Compress = repo, compress
		return t
	}

	tests := []struct {
		name string
		// containerName defaults to test-container.
		containerName string
		labels        map[string]string
		wantTargets   []target.Target
		wantErrs      []string
	}{
		{
			name: "each group is a target named after the container and group",
			labels: map[string]string{
				"zyp.enable":          "true",
				"zyp.db.kind":         "sqlite",
				"zyp.db.file-path":    "/data/app.db",
				"zyp.media.kind":      "file",
				"zyp.media.file-path": "/data/uploads",
			},
			wantTargets: []target.Target{sqlite("test-container-db", "db"), files("test-container-media", "media")},
		},
		{
			name: "container repository and compress are defaults a group can override",
			labels: map[string]string{
				"zyp.enable":           "true",
				"zyp.repository":       "offsite",
				"zyp.compress":         "true",
				"zyp.db.kind":          "sqlite",
				"zyp.db.file-path":     "/data/app.db",
				"zyp.media.kind":       "file",
				"zyp.media.file-path":  "/data/uploads",
				"zyp.media.repository": "local",
				"zyp.media.compress":   "false",
			},
			wantTargets: []target.Target{
				withRepo(sqlite("test-container-db", "db"), "offsite", true),
				withRepo(files("test-container-media", "media"), "local", false),
			},
		},
		{
			name: "the container's own target sits alongside its groups",
			labels: map[string]string{
				"zyp.enable":          "true",
				"zyp.kind":            "sqlite",
				"zyp.file-path":       "/data/app.db",
				"zyp.media.kind":      "file",
				"zyp.media.file-path": "/data/uploads",
			},
			wantTargets: []target.Target{sqlite("test-container", ""), files("test-container-media", "media")},
		},
		{
			name: "only defaults at the top level is not a target of its own",
			labels: map[string]string{
				"zyp.enable":          "true",
				"zyp.repository":      "offsite",
				"zyp.media.kind":      "file",
				"zyp.media.file-path": "/data/uploads",
			},
			wantTargets: []target.Target{withRepo(files("test-container-media", "media"), "offsite", false)},
		},
		{
			name: "zyp.<group>.name overrides the default name",
			labels: map[string]string{
				"zyp.enable":       "true",
				"zyp.db.kind":      "sqlite",
				"zyp.db.file-path": "/data/app.db",
				"zyp.db.name":      "app-database",
			},
			wantTargets: []target.Target{sqlite("app-database", "db")},
		},
		{
			name: "postgres group execs into zyp.<group>.pg-container",
			labels: map[string]string{
				"zyp.enable":          "true",
				"zyp.pg.kind":         "postgres",
				"zyp.pg.pg-uri":       pgURI,
				"zyp.pg.pg-container": "postgres",
			},
			wantTargets: []target.Target{{
				Name:   "test-container-pg",
				Kind:   target.KindPostgres,
				Source: pgURI,
				Meta:   map[string]string{"docker.containerID": "db-container-id", "docker.group": "pg", "docker.pg-container": "postgres"},
			}},
		},
		{
			name: "a broken group doesn't stop the others",
			labels: map[string]string{
				"zyp.enable":          "true",
				"zyp.db.kind":         "sqlite",
				"zyp.db.file-path":    "/data/app.db",
				"zyp.media.file-path": "/data/uploads",
			},
			wantTargets: []target.Target{sqlite("test-container-db", "db")},
			wantErrs:    []string{"container test-container (group media): zyp.media.kind label is not set"},
		},
		{
			name: "unknown key in a group fails only that group",
			labels: map[string]string{
				"zyp.enable":          "true",
				"zyp.db.kidn":         "sqlite",
				"zyp.media.kind":      "file",
				"zyp.media.file-path": "/data/uploads",
			},
			wantTargets: []target.Target{files("test-container-media", "media")},
			wantErrs:    []string{"container test-container (group db): unknown label(s) zyp.db.kidn"},
		},
		{
			name: "zyp.enable can't be set per group",
			labels: map[string]string{
				"zyp.enable":       "true",
				"zyp.db.enable":    "false",
				"zyp.db.kind":      "sqlite",
				"zyp.db.file-path": "/data/app.db",
			},
			wantErrs: []string{"container test-container (group db): unknown label(s) zyp.db.enable"},
		},
		{
			name: "a group's label for another kind is named in full",
			labels: map[string]string{
				"zyp.enable":       "true",
				"zyp.db.kind":      "sqlite",
				"zyp.db.file-path": "/data/app.db",
				"zyp.db.pg-uri":    pgURI,
			},
			wantErrs: []string{"container test-container (group db): label zyp.db.pg-uri does not apply to kind sqlite"},
		},
		{
			name: "a group's bad compress names the group's label",
			labels: map[string]string{
				"zyp.enable":       "true",
				"zyp.db.kind":      "sqlite",
				"zyp.db.file-path": "/data/app.db",
				"zyp.db.compress":  "yes",
			},
			wantErrs: []string{`container test-container (group db): zyp.db.compress must be true or false, got "yes"`},
		},
		{
			name: "a bad container-level default fails every group",
			labels: map[string]string{
				"zyp.enable":       "true",
				"zyp.compress":     "yes",
				"zyp.db.kind":      "sqlite",
				"zyp.db.file-path": "/data/app.db",
			},
			wantErrs: []string{`container test-container: zyp.compress must be true or false, got "yes"`},
		},
		{
			name: "uppercase group name is rejected, not merged",
			labels: map[string]string{
				"zyp.enable":       "true",
				"zyp.DB.kind":      "sqlite",
				"zyp.DB.file-path": "/data/app.db",
			},
			wantErrs: []string{`container test-container (group DB): invalid group name "DB": use up to 32 lowercase letters, digits, '_' or '-', not a label name like kind`},
		},
		{
			name: "a label name can't be a group name",
			labels: map[string]string{
				"zyp.enable":    "true",
				"zyp.kind.kind": "sqlite",
			},
			wantErrs: []string{`container test-container (group kind): invalid group name "kind": use up to 32 lowercase letters, digits, '_' or '-', not a label name like kind`},
		},
		{
			name: "too many segments is an unknown label",
			labels: map[string]string{
				"zyp.enable":     "true",
				"zyp.db.x.kind":  "sqlite",
				"zyp.media.kind": "file",
			},
			wantErrs: []string{"container test-container: unknown label(s) zyp.db.x.kind"},
		},
		{
			name: "an empty segment is an unknown label",
			labels: map[string]string{
				"zyp.enable": "true",
				"zyp..kind":  "sqlite",
			},
			wantErrs: []string{"container test-container: unknown label(s) zyp..kind"},
		},
		{
			name: "groups still need zyp.enable",
			labels: map[string]string{
				"zyp.db.kind":      "sqlite",
				"zyp.db.file-path": "/data/app.db",
			},
			wantErrs: []string{"container test-container: has zyp.* labels but zyp.enable is not set"},
		},
		{
			name: "a disabled container skips its groups, even broken ones",
			labels: map[string]string{
				"zyp.enable":  "false",
				"zyp.db.kidn": "sqlite",
			},
		},
		{
			name:          "a default name too long to be a target name errors",
			containerName: "a-container-name-that-is-already-fifty-characters",
			labels: map[string]string{
				"zyp.enable":                      "true",
				"zyp.uploads-and-media.kind":      "file",
				"zyp.uploads-and-media.file-path": "/data/uploads",
			},
			wantErrs: []string{`container a-container-name-that-is-already-fifty-characters (group uploads-and-media): target name "a-container-name-that-is-already-fifty-characters-uploads-and-media" is not valid: use up to 64 letters, digits, '.', '_' or '-', starting with a letter or digit`},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			containerName := test.containerName
			if containerName == "" {
				containerName = "test-container"
			}
			got, err := parseLabels(containerName, testContainerID, test.labels, mounts, running)
			if !reflect.DeepEqual(got, test.wantTargets) {
				t.Errorf("targets =\n%+v\nwant\n%+v", got, test.wantTargets)
			}
			if msgs := errStrings(err); !reflect.DeepEqual(msgs, test.wantErrs) {
				t.Errorf("errors =\n%q\nwant\n%q", msgs, test.wantErrs)
			}
		})
	}
}

func TestParseLabels_Sources(t *testing.T) {
	nested := []container.MountPoint{
		{Destination: "/data", Source: "/srv/data"},
		{Destination: "/data/uploads", Source: "/srv/uploads"},
	}

	tests := []struct {
		name       string
		labels     map[string]string
		mounts     []container.MountPoint
		wantSource string
		wantRoot   string
		wantErrMsg string
	}{
		{
			name:       "nested mounts resolve to the innermost one",
			labels:     map[string]string{"zyp.enable": "true", "zyp.kind": "file", "zyp.file-path": "/data/uploads/photos"},
			mounts:     nested,
			wantSource: "/srv/uploads/photos",
			wantRoot:   "/srv/uploads",
		},
		{
			name:       "nested mounts in the other order",
			labels:     map[string]string{"zyp.enable": "true", "zyp.kind": "file", "zyp.file-path": "/data/uploads/photos"},
			mounts:     []container.MountPoint{nested[1], nested[0]},
			wantSource: "/srv/uploads/photos",
			wantRoot:   "/srv/uploads",
		},
		{
			name:       "a path beside the inner mount stays on the outer one",
			labels:     map[string]string{"zyp.enable": "true", "zyp.kind": "sqlite", "zyp.file-path": "/data/app.db"},
			mounts:     nested,
			wantSource: "/srv/data/app.db",
			wantRoot:   "/srv/data",
		},
		{
			name:       "the inner mount's own path",
			labels:     map[string]string{"zyp.enable": "true", "zyp.kind": "file", "zyp.file-path": "/data/uploads"},
			mounts:     nested,
			wantSource: "/srv/uploads",
			wantRoot:   "/srv/uploads",
		},
		{
			name:       "postgresql:// is accepted",
			labels:     map[string]string{"zyp.enable": "true", "zyp.kind": "postgres", "zyp.pg-uri": "postgresql://app@db:5432/app?sslmode=disable"},
			wantSource: "postgresql://app@db:5432/app?sslmode=disable",
		},
		{
			// Key/value conninfo isn't read correctly by every dump path, and
			// discover can't mask its password.
			name:       "a key/value connection string is rejected without echoing it",
			labels:     map[string]string{"zyp.enable": "true", "zyp.kind": "postgres", "zyp.pg-uri": "host=db dbname=app password=secret"},
			wantErrMsg: "container test-container: zyp.pg-uri must be a postgres:// or postgresql:// URI",
		},
		{
			name: "another scheme is rejected",
			//nolint:gosec // test
			labels:     map[string]string{"zyp.enable": "true", "zyp.kind": "postgres", "zyp.pg-uri": "mysql://app:secret@db/app"},
			wantErrMsg: "container test-container: zyp.pg-uri must be a postgres:// or postgresql:// URI",
		},
		{
			name:       "an unparseable uri is rejected without echoing it",
			labels:     map[string]string{"zyp.enable": "true", "zyp.kind": "postgres", "zyp.pg-uri": "postgres://app:secret@db:notaport/app"},
			wantErrMsg: "container test-container: zyp.pg-uri must be a postgres:// or postgresql:// URI",
		},
		{
			name:       "a password in the query string is accepted",
			labels:     map[string]string{"zyp.enable": "true", "zyp.kind": "postgres", "zyp.pg-uri": "postgres://db/app?user=app&password=secret"},
			wantSource: "postgres://db/app?user=app&password=secret",
		},
		{
			name: "a password both before the @ and in the query string is rejected",
			//nolint:gosec // test
			labels:     map[string]string{"zyp.enable": "true", "zyp.kind": "postgres", "zyp.pg-uri": "postgres://app:secret@db/app?password=secret2"},
			wantErrMsg: "container test-container: zyp.pg-uri sets a password both before the @ and in the query string: keep one",
		},
		{
			name: "a group's bad uri names the group's label",
			labels: map[string]string{
				"zyp.enable":    "true",
				"zyp.pg.kind":   "postgres",
				"zyp.pg.pg-uri": "host=db dbname=app",
			},
			wantErrMsg: "container test-container (group pg): zyp.pg.pg-uri must be a postgres:// or postgresql:// URI",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, ok, err := parseOne(t, test.labels, test.mounts, nil)
			if test.wantErrMsg != "" {
				if ok || err == nil || err.Error() != test.wantErrMsg {
					t.Errorf("target ok = %v, err = %v, want error %q", ok, err, test.wantErrMsg)
				}
				if err != nil && strings.Contains(err.Error(), "secret") {
					t.Errorf("error %q repeats the password", err)
				}
				return
			}
			if err != nil || !ok {
				t.Fatalf("ok = %v, err = %v, want a target", ok, err)
			}
			if got.Source != test.wantSource || got.Root != test.wantRoot {
				t.Errorf("Source, Root = %q, %q, want %q, %q", got.Source, got.Root, test.wantSource, test.wantRoot)
			}
		})
	}
}

package postgres

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"zyp/internal/provider"
	"zyp/internal/provider/docker"
	"zyp/internal/target"
	"zyp/internal/workdir"
)

func TestPostgresCollector_Collect(t *testing.T) {
	tests := []struct {
		name            string
		target          target.Target
		providers       []provider.Provider
		breakPath       bool
		wantErr         bool
		wantErrContains []string
		wantErrPrefix   string
	}{
		{
			name:    "wrong kind",
			target:  target.Target{Name: "test-sqlite", Kind: target.KindSQLite},
			wantErr: true,
		},
		{
			name:    "empty source URI",
			target:  target.Target{Name: "test-postgres", Kind: target.KindPostgres, Source: ""},
			wantErr: true,
		},
		{
			name: "pg_dump not found on host produces a clear error",
			//nolint:gosec // test
			target:    target.Target{Name: "test-postgres", Kind: target.KindPostgres, Source: "postgresql://user:pass@localhost/dbname"},
			breakPath: true,
			wantErr:   true,
		},
		{
			name: "failed container exec is reported alongside the host fallback error",
			//nolint:gosec // test
			target: target.Target{
				Name: "test-postgres", Kind: target.KindPostgres,
				Source:   "postgresql://user:pass@localhost/dbname",
				Provider: "fake-exec",
			},
			providers:       []provider.Provider{fakeExecProvider{err: errors.New("lock timeout")}},
			breakPath:       true,
			wantErr:         true,
			wantErrContains: []string{"lock timeout", "host fallback: pg_dump binary not found"},
		},
		{
			name: "owner without exec goes straight to the host",
			//nolint:gosec // test
			target: target.Target{
				Name: "test-postgres", Kind: target.KindPostgres,
				Source:   "postgresql://user:pass@localhost/dbname",
				Provider: "non-exec",
			},
			providers:     []provider.Provider{fakeNonExecProvider{}, fakeExecProvider{err: errors.New("boom")}},
			breakPath:     true,
			wantErr:       true,
			wantErrPrefix: "pg_dump binary not found in $PATH",
		},
		{
			name: "target without a provider goes straight to the host",
			//nolint:gosec // test
			target: target.Target{
				Name: "test-postgres", Kind: target.KindPostgres,
				Source: "postgresql://user:pass@localhost/dbname",
			},
			providers:     []provider.Provider{fakeExecProvider{err: errors.New("boom")}},
			breakPath:     true,
			wantErr:       true,
			wantErrPrefix: "pg_dump binary not found in $PATH",
		},
		{
			name: "exec provider that didn't find the target is not used",
			//nolint:gosec // test
			target: target.Target{
				Name: "test-postgres", Kind: target.KindPostgres,
				Source:   "postgresql://user:pass@localhost/dbname",
				Provider: "file",
			},
			providers:     []provider.Provider{fakeExecProvider{err: errors.New("boom")}},
			breakPath:     true,
			wantErr:       true,
			wantErrPrefix: "pg_dump binary not found in $PATH",
		},
		{
			name: "exec through the owner",
			//nolint:gosec // test
			target: target.Target{
				Name: "test-postgres", Kind: target.KindPostgres,
				Source:   "postgresql://user:pass@localhost/dbname",
				Provider: "fake-exec",
			},
			providers: []provider.Provider{fakeNonExecProvider{}, fakeExecProvider{stdout: []byte("-- dump")}},
			breakPath: true,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if test.breakPath {
				t.Setenv("PATH", t.TempDir())
			}

			root := t.TempDir()
			wd, err := workdir.Open(root)
			if err != nil {
				t.Fatalf("failed to open workdir: %v", err)
			}
			defer func() {
				if err := wd.Close(); err != nil {
					t.Errorf("close workdir: %v", err)
				}
			}()

			collector := &Collector{providers: test.providers}
			_, err = collector.Collect(context.Background(), test.target, wd)

			if (err != nil) != test.wantErr {
				t.Errorf("Collect() error = %v, wantErr %v", err, test.wantErr)
			}
			for _, want := range test.wantErrContains {
				if err == nil || !strings.Contains(err.Error(), want) {
					t.Errorf("Collect() error = %v, want it to contain %q", err, want)
				}
			}
			if test.wantErrPrefix != "" && (err == nil || !strings.HasPrefix(err.Error(), test.wantErrPrefix)) {
				t.Errorf("Collect() error = %v, want it to start with %q", err, test.wantErrPrefix)
			}
		})
	}
}

func TestPostgresCollector_DumpName(t *testing.T) {
	tests := []struct {
		name     string
		uri      string
		wantFile string
		wantErr  bool
	}{
		//nolint:gosec // test
		{name: "password before the @", uri: "postgresql://user:secret@db:5432/app", wantFile: "app.sql"},
		{name: "password in the query string", uri: "postgresql://db/app?user=user&password=secret", wantFile: "app.sql"},
		{name: "other query options", uri: "postgresql://user@db/app?sslmode=disable", wantFile: "app.sql"},
		{name: "url-encoded database name", uri: "postgresql://user@db/my%20app", wantFile: "my app.sql"},
		{name: "no database name", uri: "postgresql://user@db/", wantErr: true},
		{name: "no path at all", uri: "postgresql://user@db", wantErr: true},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			wd, err := workdir.Open(t.TempDir())
			if err != nil {
				t.Fatalf("open workdir: %v", err)
			}
			t.Cleanup(func() {
				if err := wd.Close(); err != nil {
					t.Errorf("close workdir: %v", err)
				}
			})

			coll := &Collector{providers: []provider.Provider{fakeExecProvider{stdout: []byte("-- dump")}}}
			tgt := target.Target{
				Name:     "app-db",
				Kind:     target.KindPostgres,
				Source:   test.uri,
				Provider: "fake-exec",
			}
			dump, err := coll.Collect(context.Background(), tgt, wd)
			if (err != nil) != test.wantErr {
				t.Fatalf("Collect() error = %v, wantErr %v", err, test.wantErr)
			}
			if test.wantErr {
				return
			}
			if got := filepath.Base(dump.Path); got != test.wantFile {
				t.Errorf("dump file = %q, want %q", got, test.wantFile)
			}
			if strings.Contains(dump.Path, "secret") {
				t.Errorf("dump path %q contains the password", dump.Path)
			}
		})
	}
}

func TestBuildContainerExecCommand(t *testing.T) {
	tests := []struct {
		name        string
		uri         string
		restrictKey string
		wantCmd     []string
		wantEnv     []string
		wantErr     bool
	}{
		//nolint:gosec // test
		{
			name:    "user and password produce -U and PGPASSWORD",
			uri:     "postgresql://myuser:mypass@localhost:5432/mydb",
			wantCmd: []string{"pg_dump", "-U", "myuser", "--lock-wait-timeout=5min", "mydb"},
			wantEnv: []string{"PGPASSWORD=mypass"},
		},
		{
			name:    "no password omits PGPASSWORD",
			uri:     "postgresql://myuser@localhost:5432/mydb",
			wantCmd: []string{"pg_dump", "-U", "myuser", "--lock-wait-timeout=5min", "mydb"},
			wantEnv: nil,
		},
		{
			name:    "no user omits -U",
			uri:     "postgresql://localhost:5432/mydb",
			wantCmd: []string{"pg_dump", "--lock-wait-timeout=5min", "mydb"},
			wantEnv: nil,
		},
		//nolint:gosec // test
		{
			name:        "restrict key is passed through as its own flag",
			uri:         "postgresql://myuser:mypass@localhost:5432/mydb",
			restrictKey: "myKey123",
			wantCmd:     []string{"pg_dump", "-U", "myuser", "--lock-wait-timeout=5min", "--restrict-key=myKey123", "mydb"},
			wantEnv:     []string{"PGPASSWORD=mypass"},
		},
		//nolint:gosec // test
		{
			name:    "missing database name errors",
			uri:     "postgresql://myuser:mypass@localhost:5432/",
			wantErr: true,
		},
		{
			name:    "unparseable uri errors",
			uri:     "postgresql://%zz",
			wantErr: true,
		},
		{
			name:    "user and password from the query string",
			uri:     "postgresql://localhost:5432/mydb?user=myuser&password=mypass&sslmode=disable",
			wantCmd: []string{"pg_dump", "-U", "myuser", "--lock-wait-timeout=5min", "mydb"},
			wantEnv: []string{"PGPASSWORD=mypass"},
		},
		{
			name:    "password from the query string with the user before the @",
			uri:     "postgresql://myuser@localhost:5432/mydb?password=mypass",
			wantCmd: []string{"pg_dump", "-U", "myuser", "--lock-wait-timeout=5min", "mydb"},
			wantEnv: []string{"PGPASSWORD=mypass"},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			gotCmd, gotEnv, err := buildContainerExecCommand(test.uri, test.restrictKey)

			if (err != nil) != test.wantErr {
				t.Fatalf("buildContainerExecCommand() error = %v, wantErr %v", err, test.wantErr)
			}
			if test.wantErr {
				return
			}
			if !reflect.DeepEqual(gotCmd, test.wantCmd) {
				t.Errorf("cmd = %v, want %v", gotCmd, test.wantCmd)
			}
			if !reflect.DeepEqual(gotEnv, test.wantEnv) {
				t.Errorf("env = %v, want %v", gotEnv, test.wantEnv)
			}
		})
	}
}

func TestBuildHostPgDumpArgs(t *testing.T) {
	tests := []struct {
		name        string
		uri         string
		restrictKey string
		wantArgs    []string
		wantEnv     []string
		wantErr     bool
	}{
		//nolint:gosec // test
		{
			name:     "password moves from the uri to PGPASSWORD",
			uri:      "postgresql://user:pass@localhost/db",
			wantArgs: []string{"postgresql://user@localhost/db", "-f", "/tmp/dump.sql", "--lock-wait-timeout=5min"},
			wantEnv:  []string{"PGPASSWORD=pass"},
		},
		//nolint:gosec // test
		{
			name:        "with restrict key",
			uri:         "postgresql://user:pass@localhost/db",
			restrictKey: "myKey123",
			wantArgs:    []string{"postgresql://user@localhost/db", "-f", "/tmp/dump.sql", "--lock-wait-timeout=5min", "--restrict-key=myKey123"},
			wantEnv:     []string{"PGPASSWORD=pass"},
		},
		{
			name:     "no password leaves the uri as it is",
			uri:      "postgresql://user@localhost/db?sslmode=disable",
			wantArgs: []string{"postgresql://user@localhost/db?sslmode=disable", "-f", "/tmp/dump.sql", "--lock-wait-timeout=5min"},
		},
		//nolint:gosec // test
		{
			name:     "special characters in the password survive",
			uri:      "postgresql://user:p%40ss%2Fw0rd@localhost/db",
			wantArgs: []string{"postgresql://user@localhost/db", "-f", "/tmp/dump.sql", "--lock-wait-timeout=5min"},
			wantEnv:  []string{"PGPASSWORD=p@ss/w0rd"},
		},
		{
			name:    "unparseable uri errors",
			uri:     "postgresql://user:secret@%zz/db",
			wantErr: true,
		},
		{
			name:     "a password in the query string also moves to PGPASSWORD",
			uri:      "postgresql://localhost/db?user=user&password=pass&sslmode=disable",
			wantArgs: []string{"postgresql://user@localhost/db?sslmode=disable", "-f", "/tmp/dump.sql", "--lock-wait-timeout=5min"},
			wantEnv:  []string{"PGPASSWORD=pass"},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			args, env, err := buildHostPgDumpArgs(test.uri, "/tmp/dump.sql", test.restrictKey)
			if (err != nil) != test.wantErr {
				t.Fatalf("buildHostPgDumpArgs() error = %v, wantErr %v", err, test.wantErr)
			}
			if !reflect.DeepEqual(args, test.wantArgs) {
				t.Errorf("args = %v, want %v", args, test.wantArgs)
			}
			if !reflect.DeepEqual(env, test.wantEnv) {
				t.Errorf("env = %v, want %v", env, test.wantEnv)
			}
		})
	}
}

func TestParseURI_ErrorHidesURI(t *testing.T) {
	for _, uri := range []string{
		"postgresql://user:secret@%zz/db",
		"postgresql://user:sec#ret@localhost:5432/db",
		"postgresql://user:secret@localhost:notaport/db",
	} {
		t.Run(uri, func(t *testing.T) {
			_, err := parseURI(uri)
			if err == nil {
				t.Fatal("parseURI() error = nil, want error")
			}
			if strings.Contains(err.Error(), "secret") || strings.Contains(err.Error(), "sec#ret") {
				t.Errorf("error %q repeats the password", err)
			}
		})
	}
}

type fakeNonExecProvider struct{}

func (fakeNonExecProvider) Name() string                                      { return "non-exec" }
func (fakeNonExecProvider) Discover(context.Context) ([]target.Target, error) { return nil, nil }
func (fakeNonExecProvider) HealthCheck(context.Context) error                 { return nil }

var _ execProvider = (*docker.Provider)(nil)

type fakeExecProvider struct {
	stdout []byte
	err    error
}

func (fakeExecProvider) Name() string                                      { return "fake-exec" }
func (fakeExecProvider) Discover(context.Context) ([]target.Target, error) { return nil, nil }
func (fakeExecProvider) HealthCheck(context.Context) error                 { return nil }

func (f fakeExecProvider) Exec(_ context.Context, _ target.Target, _ []string, _ []string, stdout io.Writer) error {
	if _, err := stdout.Write(f.stdout); err != nil {
		return err
	}
	return f.err
}

func TestCollectViaContainerExec(t *testing.T) {
	errBoom := errors.New("boom")
	execTarget := target.Target{Name: "test-target", Kind: target.KindPostgres, Provider: "fake-exec"}
	//nolint:gosec // test
	const uri = "postgresql://user:pass@ignored/dbname"

	t.Run("streams the dump into a 0600 file, replacing an older one", func(t *testing.T) {
		dest := filepath.Join(t.TempDir(), "dump.sql")
		if err := os.WriteFile(dest, []byte("an older, much longer dump that must not survive"), 0o600); err != nil {
			t.Fatalf("write old dump: %v", err)
		}

		ep := fakeExecProvider{stdout: []byte("-- new dump")}
		if err := collectViaContainerExec(context.Background(), ep, execTarget, uri, dest, ""); err != nil {
			t.Fatalf("collectViaContainerExec() error = %v", err)
		}

		got, err := os.ReadFile(dest)
		if err != nil {
			t.Fatalf("read dump: %v", err)
		}
		if string(got) != "-- new dump" {
			t.Errorf("dump = %q, want %q", got, "-- new dump")
		}
		info, err := os.Stat(dest)
		if err != nil {
			t.Fatalf("stat dump: %v", err)
		}
		if perm := info.Mode().Perm(); perm != 0o600 {
			t.Errorf("dump permissions = %o, want 600", perm)
		}
	})

	t.Run("failed exec wraps the error and removes the partial dump", func(t *testing.T) {
		dest := filepath.Join(t.TempDir(), "dump.sql")

		ep := fakeExecProvider{stdout: []byte("-- half a dump"), err: errBoom}
		err := collectViaContainerExec(context.Background(), ep, execTarget, uri, dest, "")

		if !errors.Is(err, errBoom) {
			t.Errorf("collectViaContainerExec() error = %v, want it to wrap %v", err, errBoom)
		}
		if _, statErr := os.Stat(dest); !errors.Is(statErr, os.ErrNotExist) {
			t.Errorf("partial dump still exists (stat error = %v)", statErr)
		}
	})

	t.Run("unwritable destination errors before running pg_dump", func(t *testing.T) {
		dest := filepath.Join(t.TempDir(), "missing-dir", "dump.sql")

		err := collectViaContainerExec(context.Background(), fakeExecProvider{}, execTarget, uri, dest, "")

		if err == nil || !strings.Contains(err.Error(), "create dump file") {
			t.Errorf("collectViaContainerExec() error = %v, want a create dump file error", err)
		}
	})
}

func TestFinalize(t *testing.T) {
	tests := []struct {
		name       string
		createFile bool
		wantErr    bool
	}{
		{
			name:       "stamps mtime and returns the dump",
			createFile: true,
		},
		{
			name:       "missing file errors",
			createFile: false,
			wantErr:    true,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			dest := filepath.Join(t.TempDir(), "dump.sql")
			if test.createFile {
				if err := os.WriteFile(dest, []byte("dump content"), 0o600); err != nil {
					t.Fatalf("write dump: %v", err)
				}
			}

			tgt := target.Target{Name: "test-postgres", Kind: target.KindPostgres}
			dump, err := finalize(tgt, dest)

			if (err != nil) != test.wantErr {
				t.Fatalf("finalize() error = %v, wantErr %v", err, test.wantErr)
			}
			if test.wantErr {
				return
			}
			if dump.Path != dest {
				t.Errorf("dump.Path = %q, want %q", dump.Path, dest)
			}
			if !reflect.DeepEqual(dump.Target, tgt) {
				t.Errorf("dump.Target = %+v, want %+v", dump.Target, tgt)
			}
		})
	}
}

// TODO: find a better way to test without needing a shell script
const fakePgDumpScript = `#!/bin/sh
if [ -n "$HELPER_LOG" ]; then
  echo "ARGS:$@" >> "$HELPER_LOG"
  echo "PGPASSWORD:$PGPASSWORD" >> "$HELPER_LOG"
fi
if [ -n "$HELPER_EXIT_CODE" ]; then
  echo "boom" >&2
  exit "$HELPER_EXIT_CODE"
fi
exit 0
`

func writeFakePgDump(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "pg_dump")
	if err := os.WriteFile(path, []byte(fakePgDumpScript), 0o755); err != nil {
		t.Fatalf("write fake pg_dump: %v", err)
	}
	return dir
}

func TestCollectViaHostPgDump(t *testing.T) {
	tests := []struct {
		name            string
		exitCode        string
		wantErr         bool
		wantErrContains string
	}{
		{
			name: "succeeds and passes the expected args",
		},
		{
			name:            "wraps stderr into the error on failure",
			exitCode:        "1",
			wantErr:         true,
			wantErrContains: "boom",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Setenv("PATH", writeFakePgDump(t))

			logPath := filepath.Join(t.TempDir(), "calls.log")
			t.Setenv("HELPER_LOG", logPath)
			if test.exitCode != "" {
				t.Setenv("HELPER_EXIT_CODE", test.exitCode)
			}

			dest := filepath.Join(t.TempDir(), "dump.sql")
			//nolint:gosec // test
			const uri = "postgresql://user:pass@localhost/db"
			err := collectViaHostPgDump(context.Background(), uri, dest, "myKey123")

			if (err != nil) != test.wantErr {
				t.Fatalf("collectViaHostPgDump() error = %v, wantErr %v", err, test.wantErr)
			}
			if test.wantErrContains != "" && (err == nil || !strings.Contains(err.Error(), test.wantErrContains)) {
				t.Errorf("expected error to contain %q, got: %v", test.wantErrContains, err)
			}

			logged, readErr := os.ReadFile(logPath)
			if readErr != nil {
				t.Fatalf("read call log: %v", readErr)
			}
			wantArgs := "ARGS:" + strings.Join([]string{"postgresql://user@localhost/db", "-f", dest, "--lock-wait-timeout=5min", "--restrict-key=myKey123"}, " ")
			if !strings.Contains(string(logged), wantArgs) {
				t.Errorf("expected call log to contain %q, got:\n%s", wantArgs, logged)
			}
			if !strings.Contains(string(logged), "PGPASSWORD:pass\n") {
				t.Errorf("expected pg_dump to get the password in PGPASSWORD, got:\n%s", logged)
			}
		})
	}
}

package sqlite

import (
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"zyp/internal/target"
	"zyp/internal/workdir"
)

func createTestSqliteDB(path string) (err error) {
	conn, err := sql.Open("sqlite", path)
	if err != nil {
		return fmt.Errorf("failed to create test sqlite database: %w", err)
	}
	defer func() {
		if closeErr := conn.Close(); closeErr != nil && err == nil {
			err = fmt.Errorf("failed to close test sqlite connection: %w", closeErr)
		}
	}()

	if _, err := conn.Exec("CREATE TABLE test (id INTEGER PRIMARY KEY, name TEXT)"); err != nil {
		return fmt.Errorf("failed to create test table: %w", err)
	}

	return nil
}

func TestCollect_NotADatabase(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "test.db")
	if err := os.WriteFile(dbPath, []byte("hello, this is not sqlite"), 0o600); err != nil {
		t.Fatalf("write file: %v", err)
	}

	if _, err := (&Collector{}).Collect(context.Background(), sqliteTarget(dbPath), openWorkDir(t)); err == nil {
		t.Fatal("Collect() error = nil, want error for non-database file")
	}
}

func TestSqliteCollector_Collect(t *testing.T) {
	wantMirroredMTime := time.Date(2020, time.January, 2, 3, 4, 5, 0, time.UTC)

	tests := []struct {
		name      string
		setup     func(t *testing.T, wd *workdir.WorkDir) target.Target
		wantErr   bool
		wantMTime *time.Time
	}{
		{
			name: "valid sqlite target",
			setup: func(t *testing.T, _ *workdir.WorkDir) target.Target {
				dbPath := filepath.Join(t.TempDir(), "test.db")
				if err := createTestSqliteDB(dbPath); err != nil {
					t.Fatalf("failed to create test sqlite database: %v", err)
				}
				return target.Target{Name: "test-sqlite", Kind: target.KindSQLite, Source: dbPath, Provider: "docker"}
			},
		},
		{
			// Locks in that the scratch copy's mtime tracks the real source db's mtime
			// (via workdir.MirrorSourceMTime), which is what lets backup engines dedupe
			// unchanged dumps while still detecting real changes.
			name: "mirrors source db's mtime",
			setup: func(t *testing.T, _ *workdir.WorkDir) target.Target {
				dbPath := filepath.Join(t.TempDir(), "test.db")
				if err := createTestSqliteDB(dbPath); err != nil {
					t.Fatalf("failed to create test sqlite database: %v", err)
				}
				if err := os.Chtimes(dbPath, wantMirroredMTime, wantMirroredMTime); err != nil {
					t.Fatalf("chtimes source db: %v", err)
				}
				return target.Target{Name: "test-sqlite", Kind: target.KindSQLite, Source: dbPath, Provider: "docker"}
			},
			wantMTime: &wantMirroredMTime,
		},
		{
			name: "wrong kind",
			setup: func(_ *testing.T, _ *workdir.WorkDir) target.Target {
				return target.Target{Name: "test-postgres", Kind: target.KindPostgres}
			},
			wantErr: true,
		},
		{
			name: "source path does not exist",
			setup: func(t *testing.T, _ *workdir.WorkDir) target.Target {
				dbPath := filepath.Join(t.TempDir(), "missing-dir", "test.db")
				return target.Target{Name: "test-sqlite", Kind: target.KindSQLite, Source: dbPath, Provider: "docker"}
			},
			wantErr: true,
		},
		{
			name: "stale scratch file from a previous run is cleared, not treated as an error",
			setup: func(t *testing.T, wd *workdir.WorkDir) target.Target {
				dbPath := filepath.Join(t.TempDir(), "test.db")
				if err := createTestSqliteDB(dbPath); err != nil {
					t.Fatalf("failed to create test sqlite database: %v", err)
				}

				target := target.Target{Name: "test-sqlite", Kind: target.KindSQLite, Source: dbPath, Provider: "docker"}

				stale, err := wd.Path(target.Name, filepath.Base(dbPath))
				if err != nil {
					t.Fatalf("failed to prepare stale destination: %v", err)
				}
				if err := os.WriteFile(stale, []byte("not a valid sqlite database"), 0644); err != nil {
					t.Fatalf("failed to create stale backup file: %v", err)
				}

				return target
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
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

			target := test.setup(t, wd)

			collector := &Collector{}
			got, err := collector.Collect(context.Background(), target, wd)

			if (err != nil) != test.wantErr {
				t.Errorf("Collect() error = %v, wantErr %v", err, test.wantErr)
			}

			if !test.wantErr {
				wantPath := filepath.Join(root, target.ID(), filepath.Base(target.Source))
				if got.Path != wantPath {
					t.Errorf("Collect() got path = %v, want %v", got.Path, wantPath)
				}

				if test.wantMTime != nil {
					info, err := os.Stat(got.Path)
					if err != nil {
						t.Fatalf("stat scratch file: %v", err)
					}
					if !info.ModTime().Equal(*test.wantMTime) {
						t.Errorf("scratch file mtime = %v, want %v", info.ModTime(), *test.wantMTime)
					}
				}
			}
		})
	}
}

func TestCollect_URICharactersInPath(t *testing.T) {
	tests := []struct {
		name           string
		dbName         string
		source         func(dir string) string
		wantErrContain string
	}{
		{
			name:           "percent-encoded .. doesn't climb out of the directory",
			dbName:         "real.db",
			source:         func(dir string) string { return filepath.Join(dir, "sub") + "/%2e%2e/real.db" },
			wantErrContain: "no such file or directory",
		},
		{
			name:   "?, # and % are part of the file name",
			dbName: "a?mode=rwc#b%41.db",
			source: func(dir string) string { return filepath.Join(dir, "a?mode=rwc#b%41.db") },
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.Mkdir(filepath.Join(dir, "sub"), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := createTestSqliteDB((&url.URL{Scheme: "file", Path: filepath.Join(dir, test.dbName)}).String()); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(filepath.Join(dir, test.dbName)); err != nil {
				t.Fatalf("test database wasn't created where expected: %v", err)
			}

			dump, err := (&Collector{}).Collect(context.Background(), sqliteTarget(test.source(dir)), openWorkDir(t))

			if test.wantErrContain != "" {
				if err == nil || !strings.Contains(err.Error(), test.wantErrContain) {
					t.Fatalf("Collect() error = %v, want it to contain %q", err, test.wantErrContain)
				}
				return
			}
			if err != nil {
				t.Fatalf("Collect() error = %v", err)
			}
			conn, err := sql.Open("sqlite", (&url.URL{Scheme: "file", Path: dump.Path}).String())
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = conn.Close() }()
			var tables int
			if err := conn.QueryRow("SELECT count(*) FROM sqlite_master WHERE name = 'test'").Scan(&tables); err != nil || tables != 1 {
				t.Errorf("dump has %d test tables (err %v), want 1: the wrong database was read", tables, err)
			}
		})
	}
}

func TestCollect_Root(t *testing.T) {
	tests := []struct {
		name    string
		escape  bool
		wantErr string
	}{
		{name: "symlink inside root"},
		{name: "symlink out of root", escape: true, wantErr: "outside"},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			root, outside := t.TempDir(), t.TempDir()
			db := filepath.Join(root, "real.db")
			if test.escape {
				db = filepath.Join(outside, "secret.db")
			}
			if err := createTestSqliteDB(db); err != nil {
				t.Fatal(err)
			}
			link := filepath.Join(root, "app.db")
			if err := os.Symlink(db, link); err != nil {
				t.Fatal(err)
			}
			tgt := sqliteTarget(link)
			tgt.Root = root

			_, err := (&Collector{}).Collect(context.Background(), tgt, openWorkDir(t))

			if test.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), test.wantErr) {
					t.Errorf("Collect() error = %v, want it to contain %q", err, test.wantErr)
				}
				return
			}
			if err != nil {
				t.Errorf("Collect() error = %v", err)
			}
		})
	}
}

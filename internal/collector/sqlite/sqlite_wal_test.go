package sqlite

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"testing"
	"time"

	"zyp/internal/target"
	"zyp/internal/workdir"
)

var (
	walOldTime = time.Date(2020, time.January, 1, 0, 0, 0, 0, time.UTC)
	walNewTime = time.Date(2021, time.January, 1, 0, 0, 0, 0, time.UTC)
)

// openWALWriter mimics an app holding a WAL-mode database open. Auto-checkpoint
// is disabled so committed writes stay in the -wal file until the test says so.
func openWALWriter(t *testing.T, path string) *sql.DB {
	t.Helper()

	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatalf("open writer: %v", err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = db.Close() })

	for _, q := range []string{
		"PRAGMA journal_mode=WAL",
		"PRAGMA wal_autocheckpoint=0",
		"CREATE TABLE IF NOT EXISTS test (id INTEGER PRIMARY KEY, name TEXT)",
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("writer %q: %v", q, err)
		}
	}

	return db
}

func insertRows(t *testing.T, db *sql.DB, n int) {
	t.Helper()
	for range n {
		if _, err := db.Exec("INSERT INTO test (name) VALUES ('row')"); err != nil {
			t.Fatalf("insert: %v", err)
		}
	}
}

func chtimes(t *testing.T, path string, ts time.Time) {
	t.Helper()
	if err := os.Chtimes(path, ts, ts); err != nil {
		t.Fatalf("chtimes %s: %v", path, err)
	}
}

func mtimeOf(t *testing.T, path string) time.Time {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat %s: %v", path, err)
	}
	return info.ModTime()
}

func rowCount(t *testing.T, path string) int {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+path+"?mode=ro")
	if err != nil {
		t.Fatalf("open %s: %v", path, err)
	}
	defer func() { _ = db.Close() }()

	var n int
	if err := db.QueryRow("SELECT count(*) FROM test").Scan(&n); err != nil {
		t.Fatalf("count rows in %s: %v", path, err)
	}
	return n
}

func openWorkDir(t *testing.T) *workdir.WorkDir {
	t.Helper()
	wd, err := workdir.Open(t.TempDir())
	if err != nil {
		t.Fatalf("open workdir: %v", err)
	}
	t.Cleanup(func() {
		if err := wd.Close(); err != nil {
			t.Errorf("close workdir: %v", err)
		}
	})
	return wd
}

func collect(t *testing.T, tgt target.Target, wd *workdir.WorkDir) string {
	t.Helper()
	dump, err := (&Collector{}).Collect(context.Background(), tgt, wd)
	if err != nil {
		t.Fatalf("Collect() error = %v", err)
	}
	return dump.Path
}

func sqliteTarget(path string) target.Target {
	return target.Target{Name: "test-sqlite", Kind: target.KindSQLite, Source: path}
}

// An unchanged database must produce the same dump mtime on every run, otherwise
// the backup engine re-uploads it. Starts from a cleanly closed WAL database (no
// -wal file), so the collector's own read-only connection is what creates -wal.
func TestCollect_WALUnchangedIsStable(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "test.db")
	w := openWALWriter(t, dbPath)
	insertRows(t, w, 3)
	if err := w.Close(); err != nil {
		t.Fatalf("close writer: %v", err)
	}
	if _, err := os.Stat(dbPath + "-wal"); !os.IsNotExist(err) {
		t.Fatalf("precondition: expected no -wal after clean close, stat err = %v", err)
	}
	chtimes(t, dbPath, walOldTime)

	wd := openWorkDir(t)
	tgt := sqliteTarget(dbPath)

	first := mtimeOf(t, collect(t, tgt, wd))
	second := mtimeOf(t, collect(t, tgt, wd))

	if !first.Equal(walOldTime) {
		t.Errorf("first dump mtime = %v, want source mtime %v", first, walOldTime)
	}
	if !second.Equal(first) {
		t.Errorf("second dump mtime = %v, want unchanged %v", second, first)
	}
}

func TestCollect_WALNewerWins(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "test.db")
	w := openWALWriter(t, dbPath)
	insertRows(t, w, 5)

	chtimes(t, dbPath, walOldTime)
	chtimes(t, dbPath+"-wal", walNewTime)

	dump := collect(t, sqliteTarget(dbPath), openWorkDir(t))

	if got := rowCount(t, dump); got != 5 {
		t.Errorf("rows in dump = %d, want 5 (WAL contents missing)", got)
	}
	if got := mtimeOf(t, dump); !got.Equal(walNewTime) {
		t.Errorf("dump mtime = %v, want -wal mtime %v", got, walNewTime)
	}
}

func TestCollect_WALOlderThanSource(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "test.db")
	w := openWALWriter(t, dbPath)
	insertRows(t, w, 1)

	chtimes(t, dbPath, walNewTime)
	chtimes(t, dbPath+"-wal", walOldTime)

	dump := collect(t, sqliteTarget(dbPath), openWorkDir(t))

	if got := mtimeOf(t, dump); !got.Equal(walNewTime) {
		t.Errorf("dump mtime = %v, want source mtime %v", got, walNewTime)
	}
}

func TestCollect_WALWriteAdvancesMTime(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "test.db")
	w := openWALWriter(t, dbPath)
	insertRows(t, w, 1)
	chtimes(t, dbPath, walOldTime)
	chtimes(t, dbPath+"-wal", walOldTime)

	wd := openWorkDir(t)
	tgt := sqliteTarget(dbPath)

	first := mtimeOf(t, collect(t, tgt, wd))

	insertRows(t, w, 1)
	chtimes(t, dbPath+"-wal", walNewTime)

	second := mtimeOf(t, collect(t, tgt, wd))

	if !second.After(first) {
		t.Errorf("dump mtime after write = %v, want later than %v", second, first)
	}
}

func TestGetNewestMtime(t *testing.T) {
	tests := []struct {
		name    string
		source  *time.Time
		wal     *time.Time
		walSize int
		want    string
	}{
		{name: "wal newer", source: &walOldTime, wal: &walNewTime, walSize: 10, want: "wal"},
		{name: "source newer", source: &walNewTime, wal: &walOldTime, walSize: 10, want: "source"},
		{name: "equal", source: &walOldTime, wal: &walOldTime, walSize: 10, want: "source"},
		{name: "wal missing", source: &walOldTime, want: "source"},
		{name: "wal empty", source: &walOldTime, wal: &walNewTime, walSize: 0, want: "source"},
		{name: "source missing", wal: &walNewTime, walSize: 10, want: "source"},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			dir := t.TempDir()
			source := filepath.Join(dir, "test.db")
			wal := source + "-wal"

			if test.source != nil {
				if err := os.WriteFile(source, []byte("db"), 0o600); err != nil {
					t.Fatal(err)
				}
				chtimes(t, source, *test.source)
			}
			if test.wal != nil {
				if err := os.WriteFile(wal, make([]byte, test.walSize), 0o600); err != nil {
					t.Fatal(err)
				}
				chtimes(t, wal, *test.wal)
			}

			want := map[string]string{"source": source, "wal": wal}[test.want]
			if got := getNewestMtime(source, wal); got != want {
				t.Errorf("getNewestMtime() = %q, want %q", got, want)
			}
		})
	}
}

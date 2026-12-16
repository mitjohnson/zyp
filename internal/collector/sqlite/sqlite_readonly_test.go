package sqlite

import (
	"context"
	"crypto/sha256"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

type fileSnapshot struct {
	sum   [32]byte
	mtime time.Time
}

func snapshot(t *testing.T, path string) fileSnapshot {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return fileSnapshot{sum: sha256.Sum256(data), mtime: mtimeOf(t, path)}
}

func assertUnchanged(t *testing.T, path string, before fileSnapshot) {
	t.Helper()
	after := snapshot(t, path)
	if after.sum != before.sum {
		t.Errorf("%s contents changed during Collect", filepath.Base(path))
	}
	if !after.mtime.Equal(before.mtime) {
		t.Errorf("%s mtime changed during Collect: %v -> %v", filepath.Base(path), before.mtime, after.mtime)
	}
}

func TestCollect_DoesNotModifySource(t *testing.T) {
	t.Run("rollback journal", func(t *testing.T) {
		dbPath := filepath.Join(t.TempDir(), "test.db")
		if err := createTestSqliteDB(dbPath); err != nil {
			t.Fatalf("create db: %v", err)
		}
		chtimes(t, dbPath, walOldTime)
		before := snapshot(t, dbPath)

		collect(t, sqliteTarget(dbPath), openWorkDir(t))

		assertUnchanged(t, dbPath, before)
	})

	t.Run("wal with uncheckpointed writes", func(t *testing.T) {
		dbPath := filepath.Join(t.TempDir(), "test.db")
		w := openWALWriter(t, dbPath)
		insertRows(t, w, 5)
		chtimes(t, dbPath, walOldTime)
		chtimes(t, dbPath+"-wal", walNewTime)
		beforeDB := snapshot(t, dbPath)
		beforeWAL := snapshot(t, dbPath+"-wal")

		collect(t, sqliteTarget(dbPath), openWorkDir(t))

		assertUnchanged(t, dbPath, beforeDB)
		assertUnchanged(t, dbPath+"-wal", beforeWAL)
	})
}

func TestCollect_CancelledContext(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "test.db")
	if err := createTestSqliteDB(dbPath); err != nil {
		t.Fatalf("create db: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	_, err := (&Collector{}).Collect(ctx, sqliteTarget(dbPath), openWorkDir(t))
	if err == nil {
		t.Fatal("Collect() error = nil, want error for cancelled context")
	}
	if !errors.Is(err, context.Canceled) {
		t.Errorf("Collect() error = %v, want it to wrap context.Canceled", err)
	}
}

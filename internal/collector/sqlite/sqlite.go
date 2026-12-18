package sqlite

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"

	// Register SQLite driver.
	_ "modernc.org/sqlite"

	"zyp/internal/collector"
	"zyp/internal/provider"
	"zyp/internal/target"
	"zyp/internal/workdir"
)

type Collector struct{}

func init() {
	collector.Register(target.KindSQLite, target.KindSchema{SourceKey: "file-path", SourceType: target.SourcePath}, func(_ []provider.Provider) collector.Collector {
		return &Collector{}
	})
}

// finds the greater mtime of a wal and a source file.
// if there is an error stating, returns the source so that we can return
// the error in our MirrorSourceMTime function.
func getNewestMtime(source string, wal string) string {
	sourceStat, statErr := os.Stat(source)
	if statErr != nil {
		return source
	}
	walStat, statErr := os.Stat(wal)
	if statErr != nil || walStat.Size() == 0 || !walStat.ModTime().After(sourceStat.ModTime()) {
		return source
	}
	return wal
}

func (s *Collector) Collect(ctx context.Context, t target.Target, wd *workdir.WorkDir) (collector.Dump, error) {
	if t.Kind != target.KindSQLite {
		return collector.Dump{}, fmt.Errorf("invalid target kind: %s", t.Kind)
	}

	con, connErr := sql.Open("sqlite", "file:"+t.Source+"?mode=ro")
	if connErr != nil {
		return collector.Dump{}, fmt.Errorf("failed to open sqlite database: %w", connErr)
	}

	defer func() {
		if closeErr := con.Close(); closeErr != nil {
			slog.Warn("failed to close sqlite connection", "error", closeErr)
		}
	}()

	var mode string
	if journalErr := con.QueryRowContext(ctx, "PRAGMA journal_mode").Scan(&mode); journalErr != nil {
		return collector.Dump{}, fmt.Errorf("failed to collect journal mode: %w", journalErr)
	}

	dest, workDirErr := wd.Path(t.Name, filepath.Base(t.Source))
	if workDirErr != nil {
		return collector.Dump{}, fmt.Errorf("failed to prepare scratch path: %w", workDirErr)
	}

	_, backupErr := con.ExecContext(ctx, "VACUUM INTO ?", dest)
	if backupErr != nil {
		return collector.Dump{}, fmt.Errorf("failed to create sqlite backup: %w", backupErr)
	}

	// in wal mode, we should consider the wal's mtime to avoid skipping updates
	mtime := t.Source
	if strings.EqualFold(mode, "wal") {
		mtime = getNewestMtime(t.Source, t.Source+"-wal")
	}

	if mtimeErr := workdir.MirrorSourceMTime(dest, mtime); mtimeErr != nil {
		return collector.Dump{}, fmt.Errorf("failed to set scratch file mtime: %w", mtimeErr)
	}

	return collector.Dump{Target: t, Path: dest}, nil
}

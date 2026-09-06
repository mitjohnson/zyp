package sqlite

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"path/filepath"

	// Register SQLite driver.
	_ "modernc.org/sqlite"

	"zyp/internal/collector"
	"zyp/internal/provider"
	"zyp/internal/target"
	"zyp/internal/workdir"
)

type Collector struct{}

func init() {
	collector.Register(target.KindSQLite, func(_ []provider.Provider) collector.Collector {
		return &Collector{}
	})
}

func (s *Collector) Collect(ctx context.Context, t target.Target, wd *workdir.WorkDir) (collector.Dump, error) {
	if t.Kind != target.KindSQLite {
		return collector.Dump{}, fmt.Errorf("invalid target kind: %s", t.Kind)
	}

	con, err := sql.Open("sqlite", "file:"+t.Source+"?mode=ro")
	if err != nil {
		return collector.Dump{}, fmt.Errorf("failed to open sqlite database: %w", err)
	}

	defer func() {
		if closeErr := con.Close(); closeErr != nil {
			slog.Warn("failed to close sqlite connection", "error", closeErr)
		}
	}()

	dest, err := wd.Path(t.Name, filepath.Base(t.Source))
	if err != nil {
		return collector.Dump{}, fmt.Errorf("failed to prepare scratch path: %w", err)
	}

	if _, err = con.ExecContext(ctx, "VACUUM INTO ?", dest); err != nil {
		return collector.Dump{}, fmt.Errorf("failed to create sqlite backup: %w", err)
	}

	if err := workdir.MirrorSourceMTime(dest, t.Source); err != nil {
		return collector.Dump{}, fmt.Errorf("failed to set scratch file mtime: %w", err)
	}

	return collector.Dump{Target: t, Path: dest}, nil
}

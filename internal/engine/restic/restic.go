package restic

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os/exec"
	"sync"

	"golang.org/x/sync/errgroup"

	"zyp/internal/collector"
	"zyp/internal/config"
	"zyp/internal/engine"
	"zyp/internal/target"
	"zyp/internal/workdir"
)

func init() {
	engine.Register("restic", func(repo config.Repository) engine.Engine {
		resticPath, err := exec.LookPath("restic")
		if err != nil {
			slog.Warn("restic binary not found in $PATH, restic engine will not be available", "error", err)
		}
		return Runner{
			engine.Runner{
				Repository: repo.Remote,
				Env:        repo.Env,
				BinPath:    resticPath,
			},
		}
	})
}

type Runner struct {
	engine.Runner
}

const maxConcurrentBackups = 3

func (r Runner) Backup(ctx context.Context, dumps []collector.Dump, wd *workdir.WorkDir) error {
	var g errgroup.Group
	g.SetLimit(maxConcurrentBackups)

	var mu sync.Mutex
	var errs []error

	for _, dump := range dumps {
		if ctx.Err() != nil {
			break
		}
		g.Go(func() error {
			if err := r.backupOne(ctx, dump, wd); err != nil {
				mu.Lock()
				errs = append(errs, err)
				mu.Unlock()
			}
			return nil
		})
	}

	_ = g.Wait()
	return errors.Join(errs...)
}

func (r Runner) backupOne(ctx context.Context, dump collector.Dump, wd *workdir.WorkDir) error {
	args := []string{"backup", "--tag", "zyp", "--tag", dump.Target.ID()}

	path := dump.Path
	if wd.Contains(path) {
		// Collectors give unchanged scratch copies the same mtime each run,
		// but a fresh copy always has a new inode and ctime: ignore both,
		// so restic doesn't re-read it.
		args = append(args, "--ignore-inode", "--ignore-ctime")
	} else {
		// An in-place source keeps its inode and ctime
		resolved, err := target.ResolveIn(path, dump.Target.Root)
		if err != nil {
			return fmt.Errorf("restic backup %s: resolve %s: %w", dump.Target.Name, path, err)
		}
		path = resolved
	}

	args = append(args, "-r", r.Repository, "--", path)

	if err := engine.RunCommand(ctx, r.Runner, args); err != nil {
		return fmt.Errorf("restic backup %s (%s) to %s: %w", dump.Target.Name, path, r.Repository, err)
	}
	return nil
}

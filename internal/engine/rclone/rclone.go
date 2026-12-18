package rclone

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path"
	"path/filepath"

	"golang.org/x/sync/errgroup"

	"zyp/internal/collector"
	"zyp/internal/config"
	"zyp/internal/engine"
	"zyp/internal/target"
	"zyp/internal/workdir"
)

// how many rclone copy processes run at once.
const maxConcurrentCopies = 8

func init() {
	engine.Register("rclone", func(repo config.Repository) engine.Engine {
		rclonePath, err := exec.LookPath("rclone")
		if err != nil {
			slog.Warn("rclone binary not found in $PATH, rclone engine will not be available", "error", err)
		}

		return Runner{
			engine.Runner{
				Repository: repo.Remote,
				Env:        repo.Env,
				BinPath:    rclonePath,
			},
		}
	})
}

type Runner struct {
	engine.Runner
}

func (r Runner) Backup(ctx context.Context, dumps []collector.Dump, wd *workdir.WorkDir) error {
	var g errgroup.Group
	g.SetLimit(maxConcurrentCopies)

	for _, dump := range dumps {
		g.Go(func() error {
			return r.processDump(ctx, dump, wd)
		})
	}

	return g.Wait()
}

func (r Runner) processDump(ctx context.Context, dump collector.Dump, wd *workdir.WorkDir) error {
	localPath := dump.Path
	var root string
	if !wd.Contains(localPath) {
		root = dump.Target.Root
	}

	if dump.Target.Compress {
		resolved, err := target.ResolveIn(localPath, root)
		if err != nil {
			return fmt.Errorf("resolve %s: %w", localPath, err)
		}
		compressedPath, err := engine.Compress(ctx, resolved, filepath.Base(localPath), wd, dump.Target.ID())
		if err != nil {
			return fmt.Errorf("compress %s: %w", localPath, err)
		}
		localPath = compressedPath
		root = ""
		defer func() {
			if rmErr := os.Remove(compressedPath); rmErr != nil {
				slog.Warn("failed to remove temporary compressed file", "path", compressedPath, "error", rmErr)
			}
		}()
	}

	args, dest, err := r.copyArgs(localPath, root, dump.Target.ID())
	if err != nil {
		return err
	}
	if err := engine.RunCommand(ctx, r.Runner, args); err != nil {
		return fmt.Errorf("rclone copy %s to %s: %w", localPath, dest, err)
	}

	return nil
}

func (r Runner) copyArgs(localPath, root, targetID string) (args []string, dest string, err error) {
	resolved, err := target.ResolveIn(localPath, root)
	if err != nil {
		return nil, "", fmt.Errorf("resolve %s: %w", localPath, err)
	}
	info, err := os.Stat(resolved)
	if err != nil {
		return nil, "", fmt.Errorf("stat %s: %w", localPath, err)
	}

	dest = path.Join(r.Repository, targetID, filepath.Base(localPath))
	if info.IsDir() {
		return []string{"copy", "--links", resolved, dest}, dest, nil
	}
	return []string{"copyto", resolved, dest}, dest, nil
}

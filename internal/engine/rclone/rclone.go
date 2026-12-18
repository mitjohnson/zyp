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

	if dump.Target.Compress {
		compressedPath, err := engine.Compress(ctx, localPath, wd, dump.Target.Name)
		if err != nil {
			return fmt.Errorf("compress %s: %w", localPath, err)
		}
		localPath = compressedPath
		defer func() {
			if rmErr := os.Remove(compressedPath); rmErr != nil {
				slog.Warn("failed to remove temporary compressed file", "path", compressedPath, "error", rmErr)
			}
		}()
	}

	args, dest, err := r.copyArgs(localPath, dump.Target.Name)
	if err != nil {
		return err
	}
	if err := engine.RunCommand(ctx, r.Runner, args); err != nil {
		return fmt.Errorf("rclone copy %s to %s: %w", localPath, dest, err)
	}

	return nil
}

func (r Runner) copyArgs(localPath, targetName string) (args []string, dest string, err error) {
	dest = path.Join(r.Repository, targetName)

	info, err := os.Stat(localPath)
	if err != nil {
		return nil, "", fmt.Errorf("stat %s: %w", localPath, err)
	}
	if !info.IsDir() {
		return []string{"copy", localPath, dest}, dest, nil
	}

	// The source may be a symlink to a directory: give rclone the directory
	// itself, but keep the name the target was configured with.
	resolved, err := filepath.EvalSymlinks(localPath)
	if err != nil {
		return nil, "", fmt.Errorf("resolve %s: %w", localPath, err)
	}
	dest = path.Join(dest, filepath.Base(localPath))
	return []string{"copy", "--links", resolved, dest}, dest, nil
}

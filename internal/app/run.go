package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sync"

	"golang.org/x/sync/errgroup"

	"zyp/internal/collector"
	"zyp/internal/config"
	"zyp/internal/engine"
	"zyp/internal/provider"
	"zyp/internal/target"
	"zyp/internal/workdir"

	// register engines
	_ "zyp/internal/engine/rclone"
	_ "zyp/internal/engine/restic"
)

// maxConcurrentRepositoryBackups caps how many repositories back up at
// once, independent of how many repositories are configured.
const maxConcurrentRepositoryBackups = 4

func DiscoverAllTargets(ctx context.Context, providers []provider.Provider) (map[string][]target.Target, error) {
	results := map[string][]target.Target{}
	var errs []error

	for _, p := range providers {
		if ctx.Err() != nil {
			break
		}
		targets, err := p.Discover(ctx)
		if ctx.Err() != nil {
			break
		}
		for _, e := range flattenErrors(err) {
			slog.Error("discovery failed", "provider", p.Name(), "error", e)
			errs = append(errs, fmt.Errorf("discover %s: %w", p.Name(), e))
		}
		for i := range targets {
			targets[i].Provider = p.Name()
		}
		results[p.Name()] = targets
	}
	return results, errors.Join(errs...)
}

func collectDumps(ctx context.Context, targets []target.Target, wd *workdir.WorkDir, providers []provider.Provider) ([]collector.Dump, error) {
	var dumps []collector.Dump
	var errs []error

	for _, t := range targets {
		if ctx.Err() != nil {
			break
		}

		constructor, ok := collector.Registered()[t.Kind]
		if !ok {
			slog.Error("no collector for target kind, skipping", "target", t.Name, "kind", t.Kind)
			errs = append(errs, fmt.Errorf("collect %s: no collector for %q", t.Name, t.Kind))
			continue
		}

		coll := constructor(providers)

		dump, err := coll.Collect(ctx, t, wd)
		if err != nil {
			if ctx.Err() != nil {
				break
			}
			slog.Error("failed to collect target", "target", t.Name, "error", err)
			errs = append(errs, fmt.Errorf("collect %s: %w", t.Name, err))
			continue
		}

		dumps = append(dumps, dump)
	}
	return dumps, errors.Join(errs...)
}

func defaultWorkDirPath() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return filepath.Join(os.TempDir(), "zyp")
	}
	return filepath.Join(home, ".cache", "zyp")
}

func groupByRepository(dumps []collector.Dump, cfg config.Config) map[string][]collector.Dump {
	groups := map[string][]collector.Dump{}
	for _, dump := range dumps {
		name := dump.Target.Repository
		if name == "" {
			name = cfg.DefaultRepository
		}
		groups[name] = append(groups[name], dump)
	}
	return groups
}

func backupGroups(ctx context.Context, groups map[string][]collector.Dump, cfg config.Config, wd *workdir.WorkDir) error {
	var g errgroup.Group
	var errMutex sync.Mutex
	var errs []error

	g.SetLimit(maxConcurrentRepositoryBackups)

	for name, dumps := range groups {
		if ctx.Err() != nil {
			break
		}

		repo, ok := cfg.Repositories[name]
		if !ok {
			slog.Error("unknown repository, skipping", "repository", name)
			errMutex.Lock()
			errs = append(errs, fmt.Errorf("backup %s: %s", name, "unknown repository"))
			errMutex.Unlock()
			continue
		}

		constructor, ok := engine.Registered()[repo.Engine]
		if !ok {
			slog.Error("unsupported engine, skipping", "repository", name, "engine", repo.Engine)
			errMutex.Lock()
			errs = append(errs, fmt.Errorf("backup %s: unsupported engine %q", name, repo.Engine))
			errMutex.Unlock()
			continue
		}

		eng := constructor(repo)
		g.Go(func() error {
			if err := eng.Backup(ctx, dumps, wd); err != nil {
				if ctx.Err() != nil {
					return nil
				}
				slog.Error("backup failed", "repository", name, "error", err)
				errMutex.Lock()
				errs = append(errs, fmt.Errorf("backup to %s: %w", name, err))
				errMutex.Unlock()
			}
			return nil
		})
	}

	_ = g.Wait()
	return errors.Join(errs...)
}

func Run(ctx context.Context, cfg config.Config, providers []provider.Provider) error {
	wd, err := workdir.Open(defaultWorkDirPath())
	if err != nil {
		slog.Error("failed to acquire work dir", "error", err)
		return fmt.Errorf("acquire work dir: %w", err)
	}
	defer func() {
		if err := wd.Close(); err != nil {
			slog.Warn("failed to close work dir", "error", err)
		}
	}()

	var targets []target.Target
	discovered, discoverErrs := DiscoverAllTargets(ctx, providers)

	for _, found := range discovered {
		targets = append(targets, found...)
	}

	dumps, collectErrs := collectDumps(ctx, targets, wd, providers)
	if ctx.Err() != nil {
		return errors.Join(context.Cause(ctx), discoverErrs, collectErrs)
	}

	if len(dumps) == 0 {
		slog.Info("nothing to back up")
		return errors.Join(discoverErrs, collectErrs)
	}

	backupErrs := backupGroups(ctx, groupByRepository(dumps, cfg), cfg, wd)
	if ctx.Err() != nil {
		return errors.Join(context.Cause(ctx), discoverErrs, collectErrs, backupErrs)
	}

	return errors.Join(discoverErrs, collectErrs, backupErrs)
}

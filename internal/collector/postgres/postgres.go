package postgres

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"zyp/internal/collector"
	"zyp/internal/provider"
	"zyp/internal/target"
	"zyp/internal/workdir"
)

type execProvider interface {
	Exec(ctx context.Context, containerID string, cmd []string, env []string) (stdout, stderr []byte, err error)
}

type Collector struct {
	providers []provider.Provider
}

func init() {
	collector.Register(target.KindPostgres, func(providers []provider.Provider) collector.Collector {
		return &Collector{providers: providers}
	})
}

func (p *Collector) Collect(ctx context.Context, t target.Target, wd *workdir.WorkDir) (collector.Dump, error) {
	if t.Kind != target.KindPostgres {
		return collector.Dump{}, fmt.Errorf("invalid target kind: %s", t.Kind)
	}

	uri := t.Source
	if uri == "" {
		return collector.Dump{}, fmt.Errorf("postgres source URI is empty")
	}

	dest, err := wd.Path(t.Name, filepath.Base(t.Source+".sql"))
	if err != nil {
		return collector.Dump{}, fmt.Errorf("failed to prepare scratch path: %w", err)
	}

	// zyp.restrict-key sets an operater defined security key for dedup purposes.
	// This is mostly useful when using the restic engine.
	restrictKey := t.Meta["postgres.restrict-key"]

	if containerID := t.Meta["docker.containerID"]; containerID != "" {
		if collectViaFirstExecProvider(ctx, p.providers, t.Name, containerID, uri, dest, restrictKey) {
			return finalize(t, dest)
		}
	}

	if err := collectViaHostPgDump(ctx, uri, dest, restrictKey); err != nil {
		return collector.Dump{}, err
	}

	return finalize(t, dest)
}

func buildContainerExecCommand(uri, restrictKey string) (cmd, env []string, err error) {
	parsed, err := url.Parse(uri)
	if err != nil {
		return nil, nil, fmt.Errorf("parse postgres uri: %w", err)
	}

	dbName := strings.TrimPrefix(parsed.Path, "/")
	if dbName == "" {
		return nil, nil, fmt.Errorf("postgres uri has no database name")
	}

	cmd = []string{"pg_dump"}
	if user := parsed.User.Username(); user != "" {
		cmd = append(cmd, "-U", user)
	}
	if restrictKey != "" {
		cmd = append(cmd, "--restrict-key="+restrictKey)
	}
	cmd = append(cmd, dbName)

	if password, ok := parsed.User.Password(); ok && password != "" {
		env = append(env, "PGPASSWORD="+password)
	}

	return cmd, env, nil
}

func collectViaContainerExec(ctx context.Context, ep execProvider, containerID, uri, dest, restrictKey string) error {
	cmd, env, err := buildContainerExecCommand(uri, restrictKey)
	if err != nil {
		return err
	}

	stdout, _, err := ep.Exec(ctx, containerID, cmd, env)
	if err != nil {
		return fmt.Errorf("container exec pg_dump: %w", err)
	}

	if err := os.WriteFile(dest, stdout, 0o600); err != nil {
		return fmt.Errorf("write dump: %w", err)
	}

	return nil
}

func collectViaFirstExecProvider(ctx context.Context, providers []provider.Provider, targetName, containerID, uri, dest, restrictKey string) bool {
	for _, prov := range providers {
		ep, ok := prov.(execProvider)
		if !ok {
			continue
		}

		if err := collectViaContainerExec(ctx, ep, containerID, uri, dest, restrictKey); err != nil {
			slog.Warn("docker exec pg_dump failed, falling back to host pg_dump", "target", targetName, "error", err)
			return false
		}
		return true
	}
	return false
}

func buildHostPgDumpArgs(uri, dest, restrictKey string) []string {
	args := []string{uri, "-f", dest}
	if restrictKey != "" {
		args = append(args, "--restrict-key="+restrictKey)
	}
	return args
}

func collectViaHostPgDump(ctx context.Context, uri, dest, restrictKey string) error {
	pgDumpPath, err := exec.LookPath("pg_dump")
	if err != nil {
		return fmt.Errorf("pg_dump binary not found in $PATH: %w", err)
	}

	//nolint:gosec // args are fixed flags plus the dest path, the target's own configured URI, and an operator-chosen restrict key
	cmd := exec.CommandContext(ctx, pgDumpPath, buildHostPgDumpArgs(uri, dest, restrictKey)...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("pg_dump failed: %w: %s", err, stderr.String())
	}

	return nil
}

func finalize(t target.Target, dest string) (collector.Dump, error) {
	if err := workdir.StampContentMTime(dest); err != nil {
		return collector.Dump{}, fmt.Errorf("failed to set scratch file mtime: %w", err)
	}
	return collector.Dump{Target: t, Path: dest}, nil
}

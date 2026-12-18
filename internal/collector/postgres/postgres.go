package postgres

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/url"
	"os"
	"os/exec"
	"path"
	"regexp"
	"strings"

	"zyp/internal/collector"
	"zyp/internal/proc"
	"zyp/internal/provider"
	"zyp/internal/target"
	"zyp/internal/workdir"
)

const lockWaitTimeout = "5min"

// pg_dump's --restrict-key requires a non-empty alphanumeric string
var restrictKeyPattern = regexp.MustCompile(`^[A-Za-z0-9]+$`)

type execProvider interface {
	Exec(ctx context.Context, t target.Target, cmd []string, env []string, stdout io.Writer) error
}

type Collector struct {
	providers []provider.Provider
}

func init() {
	collector.Register(target.KindPostgres, target.KindSchema{
		SourceKey:  "pg-uri",
		SourceType: target.SourceURI,
		Keys:       []string{"pg-restrict-key"},
		Exec:       true,
		Validate:   validateOptions,
	}, func(providers []provider.Provider) collector.Collector {
		return &Collector{providers: providers}
	})
}

func validateOptions(source string, options map[string]string) error {
	uri, err := url.Parse(source)
	if err != nil || (uri.Scheme != "postgres" && uri.Scheme != "postgresql") {
		return errors.New("pg-uri must be a postgres:// or postgresql:// URI")
	}
	if _, set := uri.User.Password(); set && uri.Query().Has("password") {
		return errors.New("pg-uri sets a password both before the @ and in the query string: keep one")
	}
	if key := options["pg-restrict-key"]; key != "" && !restrictKeyPattern.MatchString(key) {
		return errors.New("pg-restrict-key must be non-empty and alphanumeric (pg_dump's own requirement)")
	}
	return nil
}

func (p *Collector) Collect(ctx context.Context, t target.Target, wd *workdir.WorkDir) (collector.Dump, error) {
	if t.Kind != target.KindPostgres {
		return collector.Dump{}, fmt.Errorf("invalid target kind: %s", t.Kind)
	}

	uri := t.Source
	if uri == "" {
		return collector.Dump{}, fmt.Errorf("postgres source URI is empty")
	}

	// The dump is named after the database alone. The rest of the URI can
	// hold a password, and the file name is kept in snapshots and remotes.
	parsed, err := parseURI(uri)
	if err != nil {
		return collector.Dump{}, err
	}
	dbName := path.Base(parsed.Path)
	if dbName == "/" || dbName == "." || dbName == ".." {
		return collector.Dump{}, fmt.Errorf("postgres uri has no database name")
	}

	dest, err := wd.Path(t.ID(), dbName+".sql")
	if err != nil {
		return collector.Dump{}, fmt.Errorf("failed to prepare scratch path: %w", err)
	}

	// pg-restrict-key sets an operator defined security key for dedup purposes.
	// This is mostly useful when using the restic engine.
	restrictKey := t.Options["pg-restrict-key"]

	var execErr error
	for _, prov := range p.providers {
		if prov.Name() != t.Provider {
			continue
		}
		if ep, ok := prov.(execProvider); ok {
			if execErr = collectViaContainerExec(ctx, ep, t, uri, dest, restrictKey); execErr == nil {
				return finalize(t, dest)
			}
			slog.Warn("pg_dump through provider failed, falling back to host pg_dump", "target", t.Name, "provider", t.Provider, "error", execErr)
		}
		break
	}

	if err := collectViaHostPgDump(ctx, uri, dest, restrictKey); err != nil {
		if execErr != nil {
			return collector.Dump{}, fmt.Errorf("%w; host fallback: %w", execErr, err)
		}
		return collector.Dump{}, err
	}

	return finalize(t, dest)
}

func parseURI(uri string) (*url.URL, error) {
	parsed, err := url.Parse(uri)
	if err != nil {
		var urlErr *url.Error
		if errors.As(err, &urlErr) {
			err = urlErr.Err
		}
		return nil, fmt.Errorf("parse postgres uri: %w", err)
	}

	query := parsed.Query()
	if !query.Has("user") && !query.Has("password") {
		return parsed, nil
	}
	user := parsed.User.Username()
	if query.Has("user") {
		user = query.Get("user")
	}
	password, hasPassword := parsed.User.Password()
	if query.Has("password") {
		password, hasPassword = query.Get("password"), true
	}
	query.Del("user")
	query.Del("password")
	parsed.RawQuery = query.Encode()
	if hasPassword {
		parsed.User = url.UserPassword(user, password)
	} else {
		parsed.User = url.User(user)
	}
	return parsed, nil
}

func buildContainerExecCommand(uri, restrictKey string) (cmd, env []string, err error) {
	parsed, err := parseURI(uri)
	if err != nil {
		return nil, nil, err
	}

	dbName := strings.TrimPrefix(parsed.Path, "/")
	if dbName == "" {
		return nil, nil, fmt.Errorf("postgres uri has no database name")
	}

	cmd = []string{"pg_dump"}
	if user := parsed.User.Username(); user != "" {
		cmd = append(cmd, "-U", user)
	}
	cmd = append(cmd, "--lock-wait-timeout="+lockWaitTimeout)
	if restrictKey != "" {
		cmd = append(cmd, "--restrict-key="+restrictKey)
	}
	cmd = append(cmd, dbName)

	if password, ok := parsed.User.Password(); ok && password != "" {
		env = append(env, "PGPASSWORD="+password)
	}

	return cmd, env, nil
}

func collectViaContainerExec(ctx context.Context, ep execProvider, t target.Target, uri, dest, restrictKey string) error {
	cmd, env, err := buildContainerExecCommand(uri, restrictKey)
	if err != nil {
		return err
	}

	//nolint:gosec // dest is derived from the workdir, not external input
	file, fileErr := os.OpenFile(dest, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if fileErr != nil {
		return fmt.Errorf("create dump file: %w", fileErr)
	}

	if dumpErr := ep.Exec(ctx, t, cmd, env, file); dumpErr != nil {
		_ = file.Close()
		if rmErr := os.Remove(dest); rmErr != nil {
			slog.Warn("failed to remove partial dump", "path", dest, "error", rmErr)
		}
		return fmt.Errorf("container exec pg_dump: %w", dumpErr)
	}

	if fileCloseErr := file.Close(); fileCloseErr != nil {
		return fmt.Errorf("write dump: %w", fileCloseErr)
	}

	return nil
}

func buildHostPgDumpArgs(uri, dest, restrictKey string) (args, env []string, err error) {
	parsed, err := parseURI(uri)
	if err != nil {
		return nil, nil, err
	}
	if password, ok := parsed.User.Password(); ok {
		env = append(env, "PGPASSWORD="+password)
		parsed.User = url.User(parsed.User.Username())
	}

	args = []string{parsed.String(), "-f", dest, "--lock-wait-timeout=" + lockWaitTimeout}
	if restrictKey != "" {
		args = append(args, "--restrict-key="+restrictKey)
	}
	return args, env, nil
}

func collectViaHostPgDump(ctx context.Context, uri, dest, restrictKey string) error {
	pgDumpPath, err := exec.LookPath("pg_dump")
	if err != nil {
		return fmt.Errorf("pg_dump binary not found in $PATH: %w", err)
	}

	args, env, err := buildHostPgDumpArgs(uri, dest, restrictKey)
	if err != nil {
		return err
	}

	cmd := proc.Command(ctx, pgDumpPath, args...)
	cmd.Env = append(os.Environ(), env...)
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

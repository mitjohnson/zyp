package file

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"zyp/internal/provider"
	"zyp/internal/target"

	"gopkg.in/yaml.v3"
)

type Provider struct {
	filename  string
	directory string
}

func init() {
	provider.Register("file", NewProvider)
}

type fileConfig struct {
	Enabled   bool   `yaml:"enabled"`
	Filename  string `yaml:"filename"`
	Directory string `yaml:"directory"`
}

func NewProvider(ctx context.Context, raw yaml.Node) (provider.Provider, bool, error) {
	var cfg fileConfig
	if err := raw.Decode(&cfg); err != nil {
		return nil, false, fmt.Errorf("decode file config: %w", err)
	}
	if !cfg.Enabled {
		return nil, false, nil
	}
	if (cfg.Filename == "") == (cfg.Directory == "") {
		return nil, true, errors.New("set one of filename or directory")
	}

	p := &Provider{filename: cfg.Filename, directory: cfg.Directory}
	if err := p.HealthCheck(ctx); err != nil {
		return nil, true, err
	}
	return p, true, nil
}

func (p *Provider) Name() string {
	return "file"
}

func (p *Provider) HealthCheck(context.Context) error {
	if p.directory != "" {
		info, err := os.Stat(p.directory)
		if err != nil {
			return err
		}
		if !info.IsDir() {
			return fmt.Errorf("%s is not a directory", p.directory)
		}
		return nil
	}

	info, err := os.Stat(p.filename)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("%s is not a regular file", p.filename)
	}
	return nil
}

func (p *Provider) Discover(context.Context) ([]target.Target, error) {
	files := []string{p.filename}
	if p.directory != "" {
		entries, err := os.ReadDir(p.directory)
		if err != nil {
			return nil, err
		}
		files = files[:0]
		for _, entry := range entries {
			if ext := filepath.Ext(entry.Name()); !entry.IsDir() && (ext == ".yaml" || ext == ".yml") {
				files = append(files, filepath.Join(p.directory, entry.Name()))
			}
		}
	}

	var targets []target.Target
	var errs []error
	owners := map[string][]string{}
	for _, file := range files {
		found, err := readFile(file)
		if err != nil {
			errs = append(errs, err)
		}
		for _, t := range found {
			owners[t.Name] = append(owners[t.Name], file)
		}
		targets = append(targets, found...)
	}

	for _, name := range slices.Sorted(maps.Keys(owners)) {
		if len(owners[name]) > 1 {
			errs = append(errs, fmt.Errorf("target name %q is used in %s; skipping all of them", name, strings.Join(owners[name], ", ")))
		}
	}
	targets = slices.DeleteFunc(targets, func(t target.Target) bool { return len(owners[t.Name]) > 1 })
	slices.SortFunc(targets, func(a, b target.Target) int { return strings.Compare(a.Name, b.Name) })

	return targets, errors.Join(errs...)
}

func readFile(path string) ([]target.Target, error) {
	//nolint:gosec // path comes from the user's config, reading it is the point
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()

	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", path)
	}

	var doc struct {
		Targets map[string]map[string]string `yaml:"targets"`
	}
	decoder := yaml.NewDecoder(f)
	decoder.KnownFields(true)
	if err := decoder.Decode(&doc); err != nil && !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("%s: %w", path, err)
	}

	var targets []target.Target
	var errs []error
	for _, name := range slices.Sorted(maps.Keys(doc.Targets)) {
		values := doc.Targets[name]
		prefix := "targets." + name + "."

		if _, set := values["name"]; set {
			errs = append(errs, fmt.Errorf("%s: %sname is not allowed: the target's name is its key", path, prefix))
			continue
		}

		spec, err := target.ParseSpec(values, prefix, "key")
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", path, err))
			continue
		}
		if schema, _ := target.LookupKind(spec.Kind); schema.SourceType == target.SourcePath && !filepath.IsAbs(spec.Source) {
			errs = append(errs, fmt.Errorf("%s: %s%s must be an absolute path", path, prefix, schema.SourceKey))
			continue
		}

		t, err := spec.Build(name, spec.Source, map[string]string{"file.path": path})
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %s: %w", path, name, err))
			continue
		}
		targets = append(targets, t)
	}

	return targets, errors.Join(errs...)
}

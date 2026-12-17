package docker

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"zyp/internal/provider"
	"zyp/internal/target"

	"github.com/docker/docker/api/types/container"
	"github.com/docker/docker/client"
	"gopkg.in/yaml.v3"
)

type Provider struct {
	cli Client
}

func init() {
	provider.Register("docker", NewProvider)
}

type dockerConfig struct {
	Enabled bool   `yaml:"enabled"`
	Socket  string `yaml:"socket"`
}

func NewProvider(ctx context.Context, raw yaml.Node) (provider.Provider, bool, error) {
	var cfg dockerConfig
	if err := raw.Decode(&cfg); err != nil {
		return nil, false, fmt.Errorf("decode docker config: %w", err)
	}

	if !cfg.Enabled {
		return nil, false, nil
	}

	opts := []client.Opt{client.WithAPIVersionNegotiation()}
	if cfg.Socket != "" {
		opts = append(opts, client.WithHost(cfg.Socket))
	} else {
		opts = append(opts, client.FromEnv)
	}

	cli, err := client.NewClientWithOpts(opts...)
	if err != nil {
		return nil, true, fmt.Errorf("create docker client: %w", err)
	}

	p := &Provider{cli: cli}

	if err := p.HealthCheck(ctx); err != nil {
		return nil, true, fmt.Errorf("docker health check failed: %w", err)
	}

	return p, true, nil
}

func (p *Provider) Discover(ctx context.Context) ([]target.Target, error) {
	var errs []error
	containers, listErr := p.cli.ContainerList(ctx, container.ListOptions{})
	if listErr != nil {
		return nil, fmt.Errorf("list containers: %w", listErr)
	}

	running := make(map[string]string, len(containers))
	for _, c := range containers {
		running[containerName(c)] = c.ID
	}

	type match struct {
		target    target.Target
		container string
	}

	byTarget := map[string][]match{}

	for _, c := range containers {
		name := containerName(c)
		t, ok, err := parseLabels(name, c.ID, c.Labels, c.Mounts, running)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if ok {
			byTarget[t.Name] = append(byTarget[t.Name], match{t, name})
		}
	}

	var targets []target.Target
	for _, name := range slices.Sorted(maps.Keys(byTarget)) {
		matches := byTarget[name]
		if len(matches) == 1 {
			targets = append(targets, matches[0].target)
			continue
		}
		owners := make([]string, len(matches))
		for i, m := range matches {
			owners[i] = m.container
		}
		slices.Sort(owners)
		errs = append(errs, fmt.Errorf("target name %q is used by containers %s; skipping all of them", name, strings.Join(owners, ", ")))
	}

	return targets, errors.Join(errs...)
}

func (p *Provider) HealthCheck(ctx context.Context) error {
	if _, err := p.cli.Ping(ctx); err != nil {
		return fmt.Errorf("ping docker daemon: %w", err)
	}
	return nil
}

func (p *Provider) Name() string {
	return "docker"
}

func containerName(c container.Summary) string {
	if len(c.Names) == 0 {
		return c.ID
	}
	return strings.TrimPrefix(c.Names[0], "/")
}

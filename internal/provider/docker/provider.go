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
	containers, err := p.cli.ContainerList(ctx, container.ListOptions{})
	if err != nil {
		return nil, fmt.Errorf("list containers: %w", err)
	}

	names := make([]string, len(containers))
	running := make(map[string]string, len(containers))
	for i, c := range containers {
		names[i] = c.ID
		if len(c.Names) > 0 {
			names[i] = strings.TrimPrefix(c.Names[0], "/")
		}
		running[names[i]] = c.ID
	}

	var errs []error
	var found []target.Target

	owners := map[string][]string{}
	for i, c := range containers {
		parsed, err := parseLabels(names[i], c.ID, c.Labels, c.Mounts, running)
		if err != nil {
			errs = append(errs, err)
		}
		for _, t := range parsed {
			owner := names[i]
			if group := t.Meta["docker.group"]; group != "" {
				owner += " (group " + group + ")"
			}
			owners[t.Name] = append(owners[t.Name], owner)
			found = append(found, t)
		}
	}

	var targets []target.Target
	for _, t := range found {
		if len(owners[t.Name]) == 1 {
			targets = append(targets, t)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(owners)) {
		if len(owners[name]) > 1 {
			slices.Sort(owners[name])
			errs = append(errs, fmt.Errorf("target name %q is used by containers %s; skipping all of them", name, strings.Join(owners[name], ", ")))
		}
	}
	slices.SortFunc(targets, func(a, b target.Target) int { return strings.Compare(a.Name, b.Name) })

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

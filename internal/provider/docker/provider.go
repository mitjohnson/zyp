package docker

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"zyp/internal/provider"
	"zyp/internal/target"

	"github.com/docker/docker/api/types/container"
	"github.com/docker/docker/client"
	"gopkg.in/yaml.v3"
)

type Provider struct {
	cli Client
	// Target name -> Container ID
	containers map[string]string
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

	p := &Provider{cli: cli, containers: map[string]string{}}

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

	if p.containers == nil {
		p.containers = map[string]string{}
	}

	byName := make(map[string]string, len(containers))
	for _, c := range containers {
		byName[containerName(c)] = c.ID
	}
	lookup := func(name string) (string, bool) {
		id, ok := byName[name]
		return id, ok
	}

	var targets []target.Target
	for _, c := range containers {
		target, ok, err := parseLabels(containerName(c), c.ID, c.Labels, c.Mounts, lookup)

		if err != nil {
			errs = append(errs, err)
			continue
		}

		if ok {
			p.containers[target.Name] = target.Meta["docker.containerID"]
			targets = append(targets, target)
		}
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

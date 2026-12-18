package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	// Registers providers
	_ "zyp/internal/provider/docker"
	_ "zyp/internal/provider/file"

	"zyp/internal/config"
	"zyp/internal/provider"
)

func BuildProviders(ctx context.Context, cfg config.Config) ([]provider.Provider, error) {
	var providers []provider.Provider
	var errs []error

	for name, rawCfg := range cfg.Providers {
		constructor, ok := provider.Registered()[name]
		if !ok {
			slog.Error("unknown provider in config", "provider", name)
			errs = append(errs, fmt.Errorf("providers: unknown provider in config %s", name))
			continue
		}

		p, enabled, err := constructor(ctx, rawCfg)
		if ctx.Err() != nil {
			break
		}
		if err != nil {
			slog.Error("provider unavailable, skipping", "provider", name, "error", err)
			errs = append(errs, fmt.Errorf("providers: provider unavailable %s: %w", name, err))
			continue
		}
		if !enabled {
			slog.Info("provider disabled, skipping", "provider", name)
			continue
		}

		slog.Info("provider ready", "provider", name)
		providers = append(providers, p)
	}

	return providers, errors.Join(errs...)
}

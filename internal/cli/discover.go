package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/spf13/cobra"

	"zyp/internal/app"
	"zyp/internal/config"
)

var discoverCmd = &cobra.Command{
	Use:   "discover",
	Short: "Show what targets would be backed up, without collecting or backing up",
	RunE: func(cmd *cobra.Command, _ []string) error {
		cfg, err := config.Load(confPath)
		if err != nil {
			return fmt.Errorf("load config: %w", err)
		}

		ctx, cancel := withRunTimeout(cmd, cfg)
		defer cancel()

		providers, providerErrs := app.BuildProviders(ctx, cfg)
		discovered, discoveredErrs := app.DiscoverAllTargets(ctx, providers)
		if ctx.Err() != nil {
			return context.Cause(ctx)
		}

		data, err := json.MarshalIndent(discovered, "", "  ")
		if err != nil {
			return fmt.Errorf("format results: %w", err)
		}

		fmt.Println(string(data))

		return app.Reported("discover", errors.Join(providerErrs, discoveredErrs))
	},
}

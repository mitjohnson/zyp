package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"

	"github.com/spf13/cobra"

	"zyp/internal/app"
	"zyp/internal/config"
	"zyp/internal/target"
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

		// URI sources usually hold a password: mask it before printing.
		for _, targets := range discovered {
			for i, t := range targets {
				if schema, _ := target.LookupKind(t.Kind); schema.SourceType != target.SourceURI {
					continue
				}
				if u, err := url.Parse(t.Source); err == nil {
					if query := u.Query(); query.Has("password") {
						query.Set("password", "xxxxx")
						u.RawQuery = query.Encode()
					}
					targets[i].Source = u.Redacted()
				} else {
					targets[i].Source = "(hidden: not a valid URI)"
				}
			}
		}

		data, err := json.MarshalIndent(discovered, "", "  ")
		if err != nil {
			return fmt.Errorf("format results: %w", err)
		}

		fmt.Println(string(data))

		return app.Reported("discover", errors.Join(providerErrs, discoveredErrs))
	},
}

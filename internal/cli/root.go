package cli

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/spf13/cobra"

	"zyp/internal/app"
	"zyp/internal/config"
)

var confPath string

var rootCmd = &cobra.Command{
	Use:           "zyp",
	Short:         "Zyp is a backup tool for various data sources",
	SilenceErrors: true,
	SilenceUsage:  true,
}

func init() {
	rootCmd.Version = resolvedVersion()
	rootCmd.PersistentFlags().StringVar(&confPath, "config", "zyp.yaml", "Path to the configuration file")
	rootCmd.AddCommand(backupCmd)
	rootCmd.AddCommand(discoverCmd)
}

func withRunTimeout(cmd *cobra.Command, cfg config.Config) (context.Context, context.CancelFunc) {
	return context.WithTimeoutCause(cmd.Context(), cfg.Timeout, fmt.Errorf("%s timed out after %s", cmd.Name(), cfg.Timeout))
}

func Execute() error {
	ctx, cancel := context.WithCancelCause(context.Background())
	defer cancel(nil)

	sigs := make(chan os.Signal, 1)
	signal.Notify(sigs, syscall.SIGINT, syscall.SIGTERM)
	defer signal.Stop(sigs)

	go func() {
		select {
		case sig := <-sigs:
			signal.Reset(syscall.SIGINT, syscall.SIGTERM)
			interrupted := &app.InterruptedError{Signal: sig}
			fmt.Fprintf(os.Stderr, "zyp: %s, stopping and cleaning up (send it again to force quit)\n", interrupted)
			cancel(interrupted)
		case <-ctx.Done():
		}
	}()

	return rootCmd.ExecuteContext(ctx)
}

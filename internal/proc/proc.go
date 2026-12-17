// Package proc runs external tools so they can shut down cleanly when the
// run is cancelled.
package proc

import (
	"context"
	"os"
	"os/exec"
	"time"
)

const WaitDelay = 30 * time.Second

func Command(ctx context.Context, name string, args ...string) *exec.Cmd {
	//nolint:gosec // callers pass a tool found with exec.LookPath and args they build themselves; see the call sites
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Cancel = func() error {
		return cmd.Process.Signal(os.Interrupt)
	}
	cmd.WaitDelay = WaitDelay
	return cmd
}

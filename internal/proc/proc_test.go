package proc

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// waitForFile polls until path exists, so the test cancels only after the
// child has installed its signal handler.
func waitForFile(t *testing.T, path string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(path); err == nil {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", path)
}

func TestCommandSendsSIGINTOnCancel(t *testing.T) {
	dir := t.TempDir()
	ready := filepath.Join(dir, "ready")
	gotInt := filepath.Join(dir, "got-sigint")

	// The background sleep + wait lets the trap run as soon as SIGINT arrives.
	script := `trap 'touch "$2"; exit 0' INT; touch "$1"; sleep 30 & wait`

	ctx, cancel := context.WithCancel(context.Background())
	cmd := Command(ctx, "sh", "-c", script, "sh", ready, gotInt)
	if err := cmd.Start(); err != nil {
		t.Fatalf("start: %v", err)
	}

	waitForFile(t, ready)
	start := time.Now()
	cancel()
	_ = cmd.Wait() // the error reports the cancellation; the marker is what matters

	if _, err := os.Stat(gotInt); err != nil {
		t.Errorf("child didn't see SIGINT (no marker file): %v", err)
	}
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Errorf("child took %s to stop, want it to stop promptly after SIGINT", elapsed)
	}
}

func TestCommandSetsWaitDelay(t *testing.T) {
	cmd := Command(context.Background(), "true")
	if cmd.WaitDelay != WaitDelay {
		t.Errorf("WaitDelay = %s, want %s", cmd.WaitDelay, WaitDelay)
	}
}

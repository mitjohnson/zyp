package main

import (
	"bytes"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"zyp/internal/app"
)

func TestExitCodeMapping(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want int
	}{
		{name: "SIGINT", err: &app.InterruptedError{Signal: syscall.SIGINT}, want: 130},
		{name: "SIGTERM", err: &app.InterruptedError{Signal: syscall.SIGTERM}, want: 143},
		{name: "wrapped interrupt", err: fmt.Errorf("run: %w", &app.InterruptedError{Signal: syscall.SIGINT}), want: 130},
		{name: "any other error", err: errors.New("boom"), want: 1},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := exitCode(test.err); got != test.want {
				t.Errorf("exitCode() = %d, want %d", got, test.want)
			}
		})
	}
}

// silentDockerSocket accepts connections and never answers, so zyp hangs in
// the docker health check until it's interrupted or times out. accepted
// receives one value per connection.
func silentDockerSocket(t *testing.T) (socket string, accepted <-chan struct{}) {
	t.Helper()
	dir, err := os.MkdirTemp("", "zyp") // short path: unix sockets cap it at ~108 bytes
	if err != nil {
		t.Fatalf("temp dir: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })

	path := filepath.Join(dir, "docker.sock")
	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	t.Cleanup(func() { _ = ln.Close() })

	ch := make(chan struct{}, 16)
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			t.Cleanup(func() { _ = conn.Close() })
			ch <- struct{}{}
		}
	}()
	return "unix://" + path, ch
}

func hangingDiscoverConfig(t *testing.T, socket, timeout string) string {
	return writeConfig(t, fmt.Sprintf(`
timeout: %s
repositories:
  local:
    engine: restic
    remote: /tmp/does-not-matter
providers:
  docker:
    enabled: true
    socket: %s
`, timeout, socket))
}

func startZyp(t *testing.T, args ...string) (*exec.Cmd, *bytes.Buffer) {
	t.Helper()
	//nolint:gosec // test
	cmd := exec.Command(os.Args[0], args...)
	cmd.Env = append(os.Environ(), runMainEnv+"=1")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		t.Fatalf("start zyp: %v", err)
	}
	return cmd, &stderr
}

func waitExit(t *testing.T, cmd *exec.Cmd) int {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			return exitErr.ExitCode()
		}
		if err != nil {
			t.Fatalf("wait: %v", err)
		}
		return 0
	case <-time.After(10 * time.Second):
		_ = cmd.Process.Kill()
		t.Fatal("zyp didn't exit")
		return -1
	}
}

func TestSignalStopsRun(t *testing.T) {
	tests := []struct {
		name     string
		signal   syscall.Signal
		wantCode int
		wantMsg  string
	}{
		{name: "SIGINT", signal: syscall.SIGINT, wantCode: 130, wantMsg: "zyp: interrupted by SIGINT"},
		{name: "SIGTERM", signal: syscall.SIGTERM, wantCode: 143, wantMsg: "zyp: interrupted by SIGTERM"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			socket, accepted := silentDockerSocket(t)
			cmd, stderr := startZyp(t, "discover", "--config", hangingDiscoverConfig(t, socket, "1h"))

			select {
			case <-accepted: // zyp is now blocked on the health check
			case <-time.After(10 * time.Second):
				_ = cmd.Process.Kill()
				t.Fatal("zyp never connected to the docker socket")
			}
			if err := cmd.Process.Signal(test.signal); err != nil {
				t.Fatalf("signal: %v", err)
			}

			if code := waitExit(t, cmd); code != test.wantCode {
				t.Errorf("exit code = %d, want %d (stderr: %q)", code, test.wantCode, stderr)
			}
			if !strings.Contains(stderr.String(), test.wantMsg) {
				t.Errorf("stderr = %q, want it to contain %q", stderr, test.wantMsg)
			}
			if strings.Contains(stderr.String(), "provider unavailable") {
				t.Errorf("stderr = %q: the interruption was also logged as a provider failure", stderr)
			}
		})
	}
}

func TestTimeoutStopsRun(t *testing.T) {
	socket, _ := silentDockerSocket(t)
	cmd, stderr := startZyp(t, "discover", "--config", hangingDiscoverConfig(t, socket, "300ms"))

	if code := waitExit(t, cmd); code != 1 {
		t.Errorf("exit code = %d, want 1 (stderr: %q)", code, stderr)
	}
	if want := "zyp: discover timed out after 300ms"; !strings.Contains(stderr.String(), want) {
		t.Errorf("stderr = %q, want it to contain %q", stderr, want)
	}
}

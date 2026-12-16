package main

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const runMainEnv = "ZYP_TEST_RUN_MAIN"

func TestMain(m *testing.M) {
	if os.Getenv(runMainEnv) == "1" {
		os.Args = append([]string{"zyp"}, os.Args[1:]...)
		main()
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func runZyp(t *testing.T, args ...string) (code int, stdout, stderr string) {
	t.Helper()

	//nolint:gosec // test
	cmd := exec.Command(os.Args[0], args...)
	cmd.Env = append(os.Environ(), runMainEnv+"=1")
	var out, errOut bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errOut

	err := cmd.Run()
	var exitErr *exec.ExitError
	switch {
	case err == nil:
		return 0, out.String(), errOut.String()
	case errors.As(err, &exitErr):
		return exitErr.ExitCode(), out.String(), errOut.String()
	default:
		t.Fatalf("run zyp: %v", err)
		return -1, "", ""
	}
}

func writeConfig(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "zyp.yaml")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	return path
}

func TestExitCode(t *testing.T) {
	validConfig := `
repositories:
  local:
    engine: restic
    remote: /tmp/does-not-matter
`
	invalidConfig := `
defaultRepository: nope
repositories:
  local:
    engine: restic
    remote: /tmp/does-not-matter
`

	tests := []struct {
		name     string
		args     func(t *testing.T) []string
		wantCode int
	}{
		{
			name: "missing config",
			args: func(t *testing.T) []string {
				return []string{"backup", "--config", filepath.Join(t.TempDir(), "missing.yaml")}
			},
			wantCode: 1,
		},
		{
			name: "invalid config",
			args: func(t *testing.T) []string {
				return []string{"backup", "--config", writeConfig(t, invalidConfig)}
			},
			wantCode: 1,
		},
		{
			name: "unknown command",
			args: func(_ *testing.T) []string {
				return []string{"definitely-not-a-command"}
			},
			wantCode: 1,
		},
		{
			name: "discover with valid config succeeds",
			args: func(t *testing.T) []string {
				return []string{"discover", "--config", writeConfig(t, validConfig)}
			},
			wantCode: 0,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			code, _, stderr := runZyp(t, test.args(t)...)

			if code != test.wantCode {
				t.Fatalf("exit code = %d, want %d (stderr: %q)", code, test.wantCode, stderr)
			}
			if test.wantCode != 0 && !strings.HasPrefix(stderr, "zyp: ") {
				t.Errorf("stderr = %q, want it to start with %q", stderr, "zyp: ")
			}
		})
	}
}

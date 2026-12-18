package restic

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"zyp/internal/collector"
	"zyp/internal/engine"
	"zyp/internal/target"
	"zyp/internal/workdir"
)

// TODO: Find better way to test without needing a shell script fake
const fakeBinaryScript = `#!/bin/sh
if [ -n "$HELPER_LOG" ]; then
  echo "$@" >> "$HELPER_LOG"
fi
if [ -n "$HELPER_EXIT_CODE" ]; then
  exit "$HELPER_EXIT_CODE"
fi
exit 0
`

func writeFakeBinary(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "fake-restic")
	if err := os.WriteFile(path, []byte(fakeBinaryScript), 0755); err != nil {
		t.Fatalf("write fake binary: %v", err)
	}
	return path
}

func newRunner(t *testing.T, repository string) Runner {
	t.Helper()
	return Runner{engine.Runner{
		Repository: repository,
		BinPath:    writeFakeBinary(t),
	}}
}

func openWorkDir(t *testing.T) *workdir.WorkDir {
	t.Helper()
	wd, err := workdir.Open(t.TempDir())
	if err != nil {
		t.Fatalf("open workdir: %v", err)
	}
	t.Cleanup(func() {
		if err := wd.Close(); err != nil {
			t.Errorf("close workdir: %v", err)
		}
	})
	return wd
}

func readCalls(t *testing.T, callLog string) []string {
	t.Helper()
	logged, err := os.ReadFile(callLog)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		t.Fatalf("read call log: %v", err)
	}
	calls := strings.Split(strings.TrimSpace(string(logged)), "\n")
	slices.Sort(calls)
	return calls
}

const testRepo = "s3:bucket/repo"

func wantCall(name, path string, scratch bool) string {
	call := "backup --tag zyp --tag " + name + "@docker"
	if scratch {
		call += " --ignore-inode --ignore-ctime"
	}
	return call + " -r " + testRepo + " -- " + path
}

func scratchDump(t *testing.T, wd *workdir.WorkDir, name string) collector.Dump {
	t.Helper()
	path, err := wd.Path(name, name+".dump")
	if err != nil {
		t.Fatalf("workdir path: %v", err)
	}
	return collector.Dump{Target: target.Target{Name: name, Provider: "docker"}, Path: path}
}

func inPlaceDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatalf("resolve temp dir: %v", err)
	}
	return dir
}

func TestBackup(t *testing.T) {
	tests := []struct {
		name            string
		setup           func(t *testing.T, wd *workdir.WorkDir) (dumps []collector.Dump, wantCalls []string)
		exitCode        string
		cancelled       bool
		wantErr         bool
		wantErrContains []string
	}{
		{
			name: "no dumps runs nothing",
			setup: func(*testing.T, *workdir.WorkDir) ([]collector.Dump, []string) {
				return nil, nil
			},
		},
		{
			name: "scratch dump ignores inode and ctime",
			setup: func(t *testing.T, wd *workdir.WorkDir) ([]collector.Dump, []string) {
				d := scratchDump(t, wd, "app-db")
				return []collector.Dump{d}, []string{wantCall("app-db", d.Path, true)}
			},
		},
		{
			name: "in-place source keeps normal change detection",
			setup: func(t *testing.T, _ *workdir.WorkDir) ([]collector.Dump, []string) {
				dir := inPlaceDir(t)
				d := collector.Dump{Target: target.Target{Name: "uploads", Provider: "docker"}, Path: dir}
				return []collector.Dump{d}, []string{wantCall("uploads", dir, false)}
			},
		},
		{
			name: "one call per target",
			setup: func(t *testing.T, wd *workdir.WorkDir) ([]collector.Dump, []string) {
				db := scratchDump(t, wd, "app-db")
				dir := inPlaceDir(t)
				dumps := []collector.Dump{db, {Target: target.Target{Name: "uploads", Provider: "docker"}, Path: dir}}
				calls := []string{wantCall("app-db", db.Path, true), wantCall("uploads", dir, false)}
				return dumps, calls
			},
		},
		{
			name: "symlinked source backs up the link's target, not the link",
			setup: func(t *testing.T, _ *workdir.WorkDir) ([]collector.Dump, []string) {
				dir := inPlaceDir(t)
				link := filepath.Join(t.TempDir(), "uploads")
				if err := os.Symlink(dir, link); err != nil {
					t.Fatalf("symlink: %v", err)
				}
				d := collector.Dump{Target: target.Target{Name: "uploads", Provider: "docker"}, Path: link}
				return []collector.Dump{d}, []string{wantCall("uploads", dir, false)}
			},
		},
		{
			name: "symlink inside root is followed",
			setup: func(t *testing.T, _ *workdir.WorkDir) ([]collector.Dump, []string) {
				root := inPlaceDir(t)
				dir := filepath.Join(root, "uploads")
				if err := os.Mkdir(dir, 0o700); err != nil {
					t.Fatal(err)
				}
				link := filepath.Join(root, "link")
				if err := os.Symlink(dir, link); err != nil {
					t.Fatal(err)
				}
				d := collector.Dump{Target: target.Target{Name: "uploads", Provider: "docker", Root: root}, Path: link}
				return []collector.Dump{d}, []string{wantCall("uploads", dir, false)}
			},
		},
		{
			name: "symlink out of root fails without running restic",
			setup: func(t *testing.T, _ *workdir.WorkDir) ([]collector.Dump, []string) {
				root := inPlaceDir(t)
				link := filepath.Join(root, "uploads")
				if err := os.Symlink(inPlaceDir(t), link); err != nil {
					t.Fatal(err)
				}
				d := collector.Dump{Target: target.Target{Name: "uploads", Provider: "docker", Root: root}, Path: link}
				return []collector.Dump{d}, nil
			},
			wantErr:         true,
			wantErrContains: []string{"restic backup uploads", "outside"},
		},
		{
			name: "root doesn't apply to scratch dumps",
			setup: func(t *testing.T, wd *workdir.WorkDir) ([]collector.Dump, []string) {
				d := scratchDump(t, wd, "app-db")
				d.Target.Root = inPlaceDir(t)
				return []collector.Dump{d}, []string{wantCall("app-db", d.Path, true)}
			},
		},
		{
			name: "missing source fails without running restic",
			setup: func(t *testing.T, _ *workdir.WorkDir) ([]collector.Dump, []string) {
				missing := filepath.Join(t.TempDir(), "missing")
				return []collector.Dump{{Target: target.Target{Name: "gone", Provider: "docker"}, Path: missing}}, nil
			},
			wantErr:         true,
			wantErrContains: []string{"restic backup gone"},
		},
		{
			name: "a failure doesn't stop other targets",
			setup: func(t *testing.T, wd *workdir.WorkDir) ([]collector.Dump, []string) {
				var dumps []collector.Dump
				var calls []string
				for _, name := range []string{"alpha", "beta", "gamma", "delta"} {
					d := scratchDump(t, wd, name)
					dumps = append(dumps, d)
					calls = append(calls, wantCall(name, d.Path, true))
				}
				return dumps, calls
			},
			exitCode: "1",
			wantErr:  true,
			wantErrContains: []string{
				"restic backup alpha", "restic backup beta", "restic backup gamma", "restic backup delta",
			},
		},
		{
			name: "cancelled context runs nothing",
			setup: func(t *testing.T, wd *workdir.WorkDir) ([]collector.Dump, []string) {
				return []collector.Dump{scratchDump(t, wd, "alpha")}, nil
			},
			cancelled: true,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			callLog := filepath.Join(t.TempDir(), "calls.log")
			t.Setenv("HELPER_LOG", callLog)
			if test.exitCode != "" {
				t.Setenv("HELPER_EXIT_CODE", test.exitCode)
			}

			wd := openWorkDir(t)
			dumps, wantCalls := test.setup(t, wd)

			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if test.cancelled {
				cancel()
			}

			err := newRunner(t, testRepo).Backup(ctx, dumps, wd)

			if !test.cancelled && (err != nil) != test.wantErr {
				t.Fatalf("Backup() error = %v, wantErr %v", err, test.wantErr)
			}
			for _, want := range test.wantErrContains {
				if err == nil || !strings.Contains(err.Error(), want) {
					t.Errorf("Backup() error = %v, want it to contain %q", err, want)
				}
			}

			slices.Sort(wantCalls)
			if got := readCalls(t, callLog); !slices.Equal(got, wantCalls) {
				t.Errorf("restic calls =\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(wantCalls, "\n"))
			}
		})
	}
}

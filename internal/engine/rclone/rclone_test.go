package rclone

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"zyp/internal/collector"
	"zyp/internal/engine"
	"zyp/internal/target"
	"zyp/internal/workdir"
)

// TODO: Find better way to test without needing a shell script fake
const fakeBinaryScript = `#!/bin/sh
if [ -n "$HELPER_DONE_LOG" ]; then
  echo "$@" >> "$HELPER_DONE_LOG"
fi
exit 0
`

func writeFakeBinary(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "fake-rclone")
	if err := os.WriteFile(path, []byte(fakeBinaryScript), 0o755); err != nil {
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

func newDump(t *testing.T, dir, name string, compress bool) collector.Dump {
	t.Helper()
	path := filepath.Join(dir, name+".dump")
	if err := os.WriteFile(path, []byte("data-"+name), 0o644); err != nil {
		t.Fatalf("write dump file: %v", err)
	}
	return collector.Dump{
		Target: target.Target{Name: name, Provider: "docker", Compress: compress},
		Path:   path,
	}
}

func TestBackup_CopiesEachDump(t *testing.T) {
	doneLog := filepath.Join(t.TempDir(), "done.log")
	t.Setenv("HELPER_DONE_LOG", doneLog)

	r := newRunner(t, "remote:bucket")
	dir := t.TempDir()
	dumps := []collector.Dump{
		newDump(t, dir, "alpha", false),
		newDump(t, dir, "beta", false),
	}

	if err := r.Backup(context.Background(), dumps, nil); err != nil {
		t.Fatalf("Backup() error = %v", err)
	}

	logged, err := os.ReadFile(doneLog)
	if err != nil {
		t.Fatalf("read done log: %v", err)
	}
	for _, d := range dumps {
		resolved, err := filepath.EvalSymlinks(d.Path)
		if err != nil {
			t.Fatalf("resolve %s: %v", d.Path, err)
		}
		want := "copyto " + resolved + " remote:bucket/" + d.Target.Name + "@docker/" + filepath.Base(d.Path)
		if !strings.Contains(string(logged), want) {
			t.Errorf("expected call %q not found in log:\n%s", want, logged)
		}
	}
}

func openWorkDir(t *testing.T) (*workdir.WorkDir, string) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatalf("resolve temp dir: %v", err)
	}
	wd, err := workdir.Open(root)
	if err != nil {
		t.Fatalf("open workdir: %v", err)
	}
	t.Cleanup(func() {
		if err := wd.Close(); err != nil {
			t.Errorf("close workdir: %v", err)
		}
	})
	return wd, root
}

func TestBackup_CompressesWhenRequested(t *testing.T) {
	tests := []struct {
		name     string
		source   func(t *testing.T) string
		wantFile string
	}{
		{
			name: "file is gzipped",
			source: func(t *testing.T) string {
				path := filepath.Join(t.TempDir(), "app.db")
				if err := os.WriteFile(path, []byte("data"), 0o600); err != nil {
					t.Fatalf("write file: %v", err)
				}
				return path
			},
			wantFile: "app.db.gz",
		},
		{
			name: "directory is tarred and gzipped",
			source: func(t *testing.T) string {
				dir := filepath.Join(t.TempDir(), "uploads")
				if err := os.MkdirAll(dir, 0o700); err != nil {
					t.Fatalf("mkdir: %v", err)
				}
				if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("a"), 0o600); err != nil {
					t.Fatalf("write file: %v", err)
				}
				return dir
			},
			wantFile: "uploads.tar.gz",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			doneLog := filepath.Join(t.TempDir(), "done.log")
			t.Setenv("HELPER_DONE_LOG", doneLog)

			r := newRunner(t, "remote:bucket")
			wd, root := openWorkDir(t)
			src := test.source(t)
			d := collector.Dump{Target: target.Target{Name: "alpha", Provider: "docker", Compress: true}, Path: src}

			if err := r.Backup(context.Background(), []collector.Dump{d}, wd); err != nil {
				t.Fatalf("Backup() error = %v", err)
			}

			logged, err := os.ReadFile(doneLog)
			if err != nil {
				t.Fatalf("read done log: %v", err)
			}
			fields := strings.Fields(string(logged))
			if len(fields) != 3 || fields[0] != "copyto" || fields[2] != "remote:bucket/alpha@docker/"+test.wantFile {
				t.Fatalf("rclone call = %q, want copyto <compressed> remote:bucket/alpha@docker/%s", logged, test.wantFile)
			}
			uploaded := fields[1]
			if filepath.Base(uploaded) != test.wantFile {
				t.Errorf("uploaded %s, want a file named %s", uploaded, test.wantFile)
			}
			if rel, err := filepath.Rel(root, uploaded); err != nil || strings.HasPrefix(rel, "..") {
				t.Errorf("uploaded %s, want a path inside the workdir %s", uploaded, root)
			}
			if _, err := os.Stat(uploaded); !os.IsNotExist(err) { //nolint:gosec // path is read back from the test's own fake rclone log
				t.Errorf("expected temporary compressed file to be removed, stat err = %v", err)
			}
			// Nothing may be written next to the source: it can be an app's live volume.
			siblings, err := os.ReadDir(filepath.Dir(src))
			if err != nil {
				t.Fatalf("read source dir: %v", err)
			}
			if len(siblings) != 1 {
				t.Errorf("source directory has %d entries after backup, want only the source", len(siblings))
			}
		})
	}
}

func resolvedTempDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatalf("resolve temp dir: %v", err)
	}
	return dir
}

func TestBackup_Uncompressed(t *testing.T) {
	tests := []struct {
		name   string
		source func(t *testing.T) (src, wantCall string)
	}{
		{
			name: "file",
			source: func(t *testing.T) (string, string) {
				file := filepath.Join(resolvedTempDir(t), "app.conf")
				if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
					t.Fatalf("write file: %v", err)
				}
				return file, "copyto " + file + " remote:bucket/app@docker/app.conf"
			},
		},
		{
			name: "symlink to a file uploads the file under the link's name",
			source: func(t *testing.T) (string, string) {
				file := filepath.Join(resolvedTempDir(t), "real.conf")
				if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
					t.Fatalf("write file: %v", err)
				}
				link := filepath.Join(t.TempDir(), "app.conf")
				if err := os.Symlink(file, link); err != nil {
					t.Fatalf("symlink: %v", err)
				}
				return link, "copyto " + file + " remote:bucket/app@docker/app.conf"
			},
		},
		{
			name: "directory",
			source: func(t *testing.T) (string, string) {
				dir := filepath.Join(resolvedTempDir(t), "uploads")
				if err := os.Mkdir(dir, 0o700); err != nil {
					t.Fatalf("mkdir: %v", err)
				}
				return dir, "copy --links " + dir + " remote:bucket/app@docker/uploads"
			},
		},
		{
			name: "symlink to a directory keeps the link's name",
			source: func(t *testing.T) (string, string) {
				dir := resolvedTempDir(t)
				link := filepath.Join(t.TempDir(), "uploads")
				if err := os.Symlink(dir, link); err != nil {
					t.Fatalf("symlink: %v", err)
				}
				return link, "copy --links " + dir + " remote:bucket/app@docker/uploads"
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			doneLog := filepath.Join(t.TempDir(), "done.log")
			t.Setenv("HELPER_DONE_LOG", doneLog)

			r := newRunner(t, "remote:bucket")
			src, want := test.source(t)
			d := collector.Dump{Target: target.Target{Name: "app", Provider: "docker"}, Path: src}

			if err := r.Backup(context.Background(), []collector.Dump{d}, nil); err != nil {
				t.Fatalf("Backup() error = %v", err)
			}

			logged, err := os.ReadFile(doneLog)
			if err != nil {
				t.Fatalf("read done log: %v", err)
			}
			if got := strings.TrimSpace(string(logged)); got != want {
				t.Errorf("rclone call = %q, want %q", got, want)
			}
		})
	}
}

func TestBackup_MissingSource(t *testing.T) {
	r := newRunner(t, "remote:bucket")
	d := collector.Dump{Target: target.Target{Name: "app", Provider: "docker"}, Path: filepath.Join(t.TempDir(), "missing")}

	if err := r.Backup(context.Background(), []collector.Dump{d}, nil); err == nil {
		t.Fatal("Backup() error = nil, want error for a missing source")
	}
}

func TestBackup_Root(t *testing.T) {
	tests := []struct {
		name     string
		compress bool
		escape   bool
		scratch  bool
		wantDest string
	}{
		{name: "symlink inside root", wantDest: "remote:bucket/app@docker/link"},
		{name: "scratch dump outside root", scratch: true, wantDest: "remote:bucket/app@docker/app.db"},
		{name: "symlink inside root, compressed", compress: true, wantDest: "remote:bucket/app@docker/link.tar.gz"},
		{name: "symlink out of root", escape: true},
		{name: "symlink out of root, compressed", compress: true, escape: true},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			doneLog := filepath.Join(t.TempDir(), "done.log")
			t.Setenv("HELPER_DONE_LOG", doneLog)

			root := resolvedTempDir(t)
			dest := filepath.Join(root, "uploads")
			if test.escape {
				dest = resolvedTempDir(t)
			} else if err := os.Mkdir(dest, 0o700); err != nil {
				t.Fatal(err)
			}
			link := filepath.Join(root, "link")
			if err := os.Symlink(dest, link); err != nil {
				t.Fatal(err)
			}

			wd, _ := openWorkDir(t)
			d := collector.Dump{Target: target.Target{Name: "app", Provider: "docker", Root: root, Compress: test.compress}, Path: link}
			if test.scratch {
				scratch, err := wd.Path("app@docker", "app.db")
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(scratch, []byte("x"), 0o600); err != nil {
					t.Fatal(err)
				}
				d.Path = scratch
			}
			err := newRunner(t, "remote:bucket").Backup(context.Background(), []collector.Dump{d}, wd)

			_, logErr := os.Stat(doneLog)
			ran := logErr == nil
			if test.escape {
				if err == nil || !strings.Contains(err.Error(), "outside") {
					t.Errorf("Backup() error = %v, want an outside-root error", err)
				}
				if ran {
					t.Error("rclone ran for a source outside its root")
				}
				return
			}
			if err != nil {
				t.Fatalf("Backup() error = %v", err)
			}
			logged, err := os.ReadFile(doneLog)
			if err != nil {
				t.Fatalf("rclone didn't run: %v", err)
			}
			if fields := strings.Fields(string(logged)); len(fields) == 0 || fields[len(fields)-1] != test.wantDest {
				t.Errorf("rclone call = %q, want it to upload to %s", logged, test.wantDest)
			}
		})
	}
}

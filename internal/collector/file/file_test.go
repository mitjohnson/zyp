package file

import (
	"context"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"zyp/internal/collector"
	"zyp/internal/target"
)

func fileTarget(source string) target.Target {
	return target.Target{Name: "test", Kind: target.KindFile, Source: source}
}

func TestRegistered(t *testing.T) {
	constructor, ok := collector.Registered()[target.KindFile]
	if !ok {
		t.Fatalf("no collector registered for kind %q", target.KindFile)
	}
	if _, isFile := constructor(nil).(*Collector); !isFile {
		t.Fatalf("collector for kind %q is %T, want *file.Collector", target.KindFile, constructor(nil))
	}
}

func TestCollect(t *testing.T) {
	tests := []struct {
		name    string
		setup   func(t *testing.T) target.Target
		wantErr bool
	}{
		{
			name: "regular file",
			setup: func(t *testing.T) target.Target {
				path := filepath.Join(t.TempDir(), "app.conf")
				if err := os.WriteFile(path, []byte("key=value"), 0o600); err != nil {
					t.Fatalf("write file: %v", err)
				}
				return fileTarget(path)
			},
		},
		{
			name: "directory",
			setup: func(t *testing.T) target.Target {
				dir := t.TempDir()
				if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("a"), 0o600); err != nil {
					t.Fatalf("write file: %v", err)
				}
				return fileTarget(dir)
			},
		},
		{
			name: "empty directory",
			setup: func(t *testing.T) target.Target {
				return fileTarget(t.TempDir())
			},
		},
		{
			name: "symlink to file",
			setup: func(t *testing.T) target.Target {
				dir := t.TempDir()
				linked := filepath.Join(dir, "real.conf")
				if err := os.WriteFile(linked, []byte("x"), 0o600); err != nil {
					t.Fatalf("write file: %v", err)
				}
				link := filepath.Join(dir, "link.conf")
				if err := os.Symlink(linked, link); err != nil {
					t.Fatalf("symlink: %v", err)
				}
				return fileTarget(link)
			},
		},
		{
			name: "symlink inside root",
			setup: func(t *testing.T) target.Target {
				root := t.TempDir()
				if err := os.WriteFile(filepath.Join(root, "real.conf"), []byte("x"), 0o600); err != nil {
					t.Fatalf("write file: %v", err)
				}
				link := filepath.Join(root, "link.conf")
				if err := os.Symlink(filepath.Join(root, "real.conf"), link); err != nil {
					t.Fatalf("symlink: %v", err)
				}
				tgt := fileTarget(link)
				tgt.Root = root
				return tgt
			},
		},
		{
			name: "symlink out of root",
			setup: func(t *testing.T) target.Target {
				root := t.TempDir()
				link := filepath.Join(root, "link")
				if err := os.Symlink(t.TempDir(), link); err != nil {
					t.Fatalf("symlink: %v", err)
				}
				tgt := fileTarget(link)
				tgt.Root = root
				return tgt
			},
			wantErr: true,
		},
		{
			name: "symlink to directory",
			setup: func(t *testing.T) target.Target {
				dir := t.TempDir()
				link := filepath.Join(t.TempDir(), "link")
				if err := os.Symlink(dir, link); err != nil {
					t.Fatalf("symlink: %v", err)
				}
				return fileTarget(link)
			},
		},
		{
			name: "missing path",
			setup: func(t *testing.T) target.Target {
				return fileTarget(filepath.Join(t.TempDir(), "does-not-exist"))
			},
			wantErr: true,
		},
		{
			name: "dangling symlink",
			setup: func(t *testing.T) target.Target {
				link := filepath.Join(t.TempDir(), "dangling")
				if err := os.Symlink(filepath.Join(t.TempDir(), "gone"), link); err != nil {
					t.Fatalf("symlink: %v", err)
				}
				return fileTarget(link)
			},
			wantErr: true,
		},
		{
			name: "fifo is rejected",
			setup: func(t *testing.T) target.Target {
				path := filepath.Join(t.TempDir(), "pipe")
				if err := syscall.Mkfifo(path, 0o600); err != nil {
					t.Fatalf("mkfifo: %v", err)
				}
				return fileTarget(path)
			},
			wantErr: true,
		},
		{
			name: "wrong kind",
			setup: func(t *testing.T) target.Target {
				path := filepath.Join(t.TempDir(), "app.db")
				if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
					t.Fatalf("write file: %v", err)
				}
				tgt := fileTarget(path)
				tgt.Kind = target.KindSQLite
				return tgt
			},
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tgt := tt.setup(t)

			dump, err := (&Collector{}).Collect(context.Background(), tgt, nil)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("Collect() error = nil, want error")
				}
				return
			}
			if err != nil {
				t.Fatalf("Collect() error = %v, want nil", err)
			}

			if dump.Path != tgt.Source {
				t.Errorf("dump.Path = %q, want %q", dump.Path, tgt.Source)
			}
			if dump.Target.Name != tgt.Name || dump.Target.Kind != tgt.Kind {
				t.Errorf("dump.Target = %+v, want %+v", dump.Target, tgt)
			}
		})
	}
}

func TestCollect_LeavesSourceUntouched(t *testing.T) {
	path := filepath.Join(t.TempDir(), "app.conf")
	if err := os.WriteFile(path, []byte("key=value"), 0o600); err != nil {
		t.Fatalf("write file: %v", err)
	}
	before, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}

	if _, err := (&Collector{}).Collect(context.Background(), fileTarget(path), nil); err != nil {
		t.Fatalf("Collect() error = %v", err)
	}

	after, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat after collect: %v", err)
	}
	if !after.ModTime().Equal(before.ModTime()) || after.Size() != before.Size() {
		t.Errorf("source changed: before %v/%d, after %v/%d", before.ModTime(), before.Size(), after.ModTime(), after.Size())
	}
}

package target

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTargetID(t *testing.T) {
	tests := []struct {
		name   string
		target Target
		want   string
	}{
		{name: "docker target", target: Target{Name: "app-db", Provider: "docker"}, want: "app-db@docker"},
		{name: "same name from another provider", target: Target{Name: "app-db", Provider: "file"}, want: "app-db@file"},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := test.target.ID(); got != test.want {
				t.Errorf("ID() = %q, want %q", got, test.want)
			}
		})
	}
}

func TestResolveIn(t *testing.T) {
	// Layout:
	//   root/file, root/dir/, root/inside -> root/file, root/escape -> outside/secret,
	//   root/escapedir -> outside, rootlink -> root, rootsibling/file, outside/secret
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	mk := func(path string) string { return filepath.Join(base, path) }
	for _, dir := range []string{"root/dir", "rootsibling", "outside"} {
		if err := os.MkdirAll(mk(dir), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for _, file := range []string{"root/file", "rootsibling/file", "outside/secret"} {
		if err := os.WriteFile(mk(file), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for link, to := range map[string]string{
		"root/inside":    mk("root/file"),
		"root/escape":    mk("outside/secret"),
		"root/escapedir": mk("outside"),
		"rootlink":       mk("root"),
	} {
		if err := os.Symlink(to, mk(link)); err != nil {
			t.Fatal(err)
		}
	}

	tests := []struct {
		name    string
		path    string
		root    string
		want    string
		wantErr string
	}{
		{name: "file inside root", path: mk("root/file"), root: mk("root"), want: mk("root/file")},
		{name: "the root itself", path: mk("root"), root: mk("root"), want: mk("root")},
		{name: "symlink that stays inside", path: mk("root/inside"), root: mk("root"), want: mk("root/file")},
		{name: "root reached through a symlink", path: mk("rootlink/file"), root: mk("rootlink"), want: mk("root/file")},
		{name: "symlink to a file outside", path: mk("root/escape"), root: mk("root"), wantErr: "outside"},
		{name: "symlinked directory outside", path: mk("root/escapedir/secret"), root: mk("root"), wantErr: "outside"},
		{name: "sibling sharing the root's prefix", path: mk("rootsibling/file"), root: mk("root"), wantErr: "outside"},
		{name: "no root allows the escape", path: mk("root/escape"), want: mk("outside/secret")},
		{name: "missing path", path: mk("root/missing"), root: mk("root"), wantErr: "no such file or directory"},
		{name: "missing root", path: mk("root/file"), root: mk("missing"), wantErr: "no such file or directory"},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, err := ResolveIn(test.path, test.root)

			if test.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), test.wantErr) {
					t.Fatalf("ResolveIn() = %q, %v; want an error containing %q", got, err, test.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("ResolveIn() error = %v", err)
			}
			if got != test.want {
				t.Errorf("ResolveIn() = %q, want %q", got, test.want)
			}
		})
	}
}

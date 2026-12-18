package workdir

import (
	"path/filepath"
	"testing"
)

func TestContains(t *testing.T) {
	root := t.TempDir()
	wd, err := Open(root)
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	t.Cleanup(func() {
		if err := wd.Close(); err != nil {
			t.Errorf("Close() error = %v", err)
		}
	})

	scratch, err := wd.Path("app", "app.db")
	if err != nil {
		t.Fatalf("Path() error = %v", err)
	}

	tests := []struct {
		name string
		path string
		want bool
	}{
		{name: "scratch file", path: scratch, want: true},
		{name: "nested path", path: filepath.Join(root, "a", "b", "c"), want: true},
		{name: "a name starting with dots", path: filepath.Join(root, "..app"), want: true},
		{name: "the root itself", path: root, want: false},
		{name: "parent of the root", path: filepath.Dir(root), want: false},
		{name: "sibling with a shared prefix", path: root + "-other/app.db", want: false},
		{name: "unrelated path", path: "/var/lib/docker/volumes/app/_data", want: false},
		{name: "escapes through ..", path: filepath.Join(root, "app") + "/../../x", want: false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := wd.Contains(test.path); got != test.want {
				t.Errorf("Contains(%q) = %v, want %v", test.path, got, test.want)
			}
		})
	}

	var nilWD *WorkDir
	if nilWD.Contains(scratch) {
		t.Error("nil WorkDir Contains() = true, want false")
	}
}

package file

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"testing"
	"time"

	"zyp/internal/target"

	"gopkg.in/yaml.v3"
)

func TestNewProvider(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "targets.yaml")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name        string
		config      string
		wantEnabled bool
		wantErr     string
	}{
		{name: "disabled", config: "enabled: false\nfilename: " + file},
		{name: "filename", config: "enabled: true\nfilename: " + file, wantEnabled: true},
		{name: "directory", config: "enabled: true\ndirectory: " + dir, wantEnabled: true},
		{name: "neither path", config: "enabled: true", wantEnabled: true, wantErr: "set one of filename or directory"},
		{name: "both paths", config: "enabled: true\nfilename: " + file + "\ndirectory: " + dir, wantEnabled: true, wantErr: "set one of filename or directory"},
		{name: "missing file", config: "enabled: true\nfilename: " + filepath.Join(dir, "missing.yaml"), wantEnabled: true, wantErr: "no such file or directory"},
		{name: "filename is a directory", config: "enabled: true\nfilename: " + dir, wantEnabled: true, wantErr: dir + " is not a regular file"},
		{name: "directory is a file", config: "enabled: true\ndirectory: " + file, wantEnabled: true, wantErr: file + " is not a directory"},
		{name: "misspelled path key", config: "enabled: true\nfilenmae: " + file, wantEnabled: true, wantErr: "set one of filename or directory"},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var node yaml.Node
			if err := yaml.Unmarshal([]byte(test.config), &node); err != nil {
				t.Fatal(err)
			}

			p, enabled, err := NewProvider(context.Background(), *node.Content[0])

			if enabled != test.wantEnabled {
				t.Errorf("enabled = %v, want %v", enabled, test.wantEnabled)
			}
			if test.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), test.wantErr) {
					t.Errorf("err = %v, want it to contain %q", err, test.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("err = %v, want nil", err)
			}
			if (p != nil) != test.wantEnabled {
				t.Errorf("provider = %v, want one only when enabled", p)
			}
		})
	}
}

func TestReadFile(t *testing.T) {
	tests := []struct {
		name     string
		content  string
		want     []target.Target
		wantErrs []string
	}{
		{
			name: "file and postgres targets",
			content: `
targets:
  photos:
    kind: file
    file-path: /srv/photos
    compress: true
    repository: offsite
  billing-db:
    kind: postgres
    pg-uri: postgres://backup@db.internal:5432/billing
    pg-restrict-key: billing
`,
			want: []target.Target{
				{Name: "billing-db", Kind: target.KindPostgres, Source: "postgres://backup@db.internal:5432/billing", Options: map[string]string{"pg-restrict-key": "billing"}},
				{Name: "photos", Kind: target.KindFile, Source: "/srv/photos", Repository: "offsite", Compress: true},
			},
		},
		{
			name:    "empty file",
			content: "",
		},
		{
			name:     "a bad target doesn't drop the others",
			content:  "targets:\n  good:\n    kind: file\n    file-path: /srv/good\n  bad:\n    kind: file\n",
			want:     []target.Target{{Name: "good", Kind: target.KindFile, Source: "/srv/good"}},
			wantErrs: []string{"FILE: targets.bad.file-path key is not set"},
		},
		{
			name:     "name key",
			content:  "targets:\n  photos:\n    kind: file\n    file-path: /srv/photos\n    name: other\n",
			wantErrs: []string{"FILE: targets.photos.name is not allowed: the target's name is its key"},
		},
		{
			name:     "relative path",
			content:  "targets:\n  photos:\n    kind: file\n    file-path: srv/photos\n",
			wantErrs: []string{"FILE: targets.photos.file-path must be an absolute path"},
		},
		{
			name:     "path traversal",
			content:  "targets:\n  photos:\n    kind: file\n    file-path: /srv/../etc\n",
			wantErrs: []string{"FILE: photos: detected potential path traversal, skipping target"},
		},
		{
			name:     "invalid name",
			content:  "targets:\n  -photos:\n    kind: file\n    file-path: /srv/photos\n",
			wantErrs: []string{`FILE: -photos: target name "-photos" is not valid`},
		},
		{
			name:     "unknown key",
			content:  "targets:\n  photos:\n    kind: file\n    pth: /srv/photos\n",
			wantErrs: []string{"FILE: unknown key(s) targets.photos.pth"},
		},
		{
			name:     "pg-container is docker's own key",
			content:  "targets:\n  db:\n    kind: postgres\n    pg-uri: postgres://db/app\n    pg-container: postgres\n",
			wantErrs: []string{"FILE: unknown key(s) targets.db.pg-container"},
		},
		{
			name:     "unknown top-level key",
			content:  "target:\n  photos:\n    kind: file\n",
			wantErrs: []string{"FILE: yaml: unmarshal errors:\n  line 1: field target not found"},
		},
		{
			name:     "duplicate target",
			content:  "targets:\n  photos:\n    kind: file\n    file-path: /a\n  photos:\n    kind: file\n    file-path: /b\n",
			wantErrs: []string{`mapping key "photos" already defined`},
		},
		{
			name:     "nested value",
			content:  "targets:\n  photos:\n    kind: file\n    file-path:\n      nested: true\n",
			wantErrs: []string{"FILE: yaml: unmarshal errors"},
		},
		{
			name:     "invalid yaml",
			content:  "targets: [",
			wantErrs: []string{"FILE: yaml:"},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "targets.yaml")
			if err := os.WriteFile(path, []byte(test.content), 0o600); err != nil {
				t.Fatal(err)
			}

			got, err := readFile(path)

			for i := range got {
				if got[i].Meta["file.path"] != path {
					t.Errorf("target %s: Meta = %v, want file.path %s", got[i].Name, got[i].Meta, path)
				}
				got[i].Meta = nil
			}
			if !reflect.DeepEqual(got, test.want) {
				t.Errorf("targets = %+v, want %+v", got, test.want)
			}
			checkErrs(t, err, test.wantErrs, path, "FILE")
		})
	}
}

func TestDiscoverDirectory(t *testing.T) {
	const photos = "targets:\n  photos:\n    kind: file\n    file-path: /srv/photos\n"
	const db = "targets:\n  db:\n    kind: sqlite\n    file-path: /srv/app.db\n"

	tests := []struct {
		name      string
		files     map[string]string
		dirs      []string
		fifos     []string
		links     map[string]string
		wantNames []string
		wantErrs  []string
	}{
		{
			name:      "merges files, sorted by name",
			files:     map[string]string{"one.yaml": photos, "two.yml": db},
			wantNames: []string{"db", "photos"},
		},
		{
			name:      "ignores other files and directories",
			files:     map[string]string{"one.yaml": photos, "notes.txt": db, "two.yaml.bak": db},
			dirs:      []string{"nested.yaml"},
			wantNames: []string{"photos"},
		},
		{
			name:     "a name in two files keeps neither",
			files:    map[string]string{"one.yaml": photos, "two.yaml": photos},
			wantErrs: []string{`target name "photos" is used in DIR/one.yaml, DIR/two.yaml; skipping all of them`},
		},
		{
			name:      "a FIFO named like a targets file errors instead of hanging",
			files:     map[string]string{"one.yaml": photos},
			fifos:     []string{"pipe.yaml"},
			wantNames: []string{"photos"},
			wantErrs:  []string{"DIR/pipe.yaml is not a regular file"},
		},
		{
			name:      "a symlinked targets file is read, as in Kubernetes ConfigMap mounts",
			files:     map[string]string{"..data/one.yaml": photos},
			dirs:      []string{"..data"},
			links:     map[string]string{"one.yaml": "..data/one.yaml"},
			wantNames: []string{"photos"},
		},
		{
			name:      "a .yaml symlink to a directory errors",
			files:     map[string]string{"one.yaml": photos},
			dirs:      []string{"elsewhere"},
			links:     map[string]string{"two.yaml": "elsewhere"},
			wantNames: []string{"photos"},
			wantErrs:  []string{"DIR/two.yaml is not a regular file"},
		},
		{
			name:      "a bad file doesn't block the others",
			files:     map[string]string{"one.yaml": photos, "two.yaml": "targets: ["},
			wantNames: []string{"photos"},
			wantErrs:  []string{"DIR/two.yaml: yaml:"},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			dir := t.TempDir()
			for _, name := range test.dirs {
				if err := os.Mkdir(filepath.Join(dir, name), 0o700); err != nil {
					t.Fatal(err)
				}
			}
			for name, content := range test.files {
				if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			for _, name := range test.fifos {
				if err := syscall.Mkfifo(filepath.Join(dir, name), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			for name, to := range test.links {
				if err := os.Symlink(filepath.Join(dir, to), filepath.Join(dir, name)); err != nil {
					t.Fatal(err)
				}
			}

			type result struct {
				targets []target.Target
				err     error
			}
			done := make(chan result, 1)
			go func() {
				targets, err := (&Provider{directory: dir}).Discover(context.Background())
				done <- result{targets, err}
			}()
			var got []target.Target
			var err error
			select {
			case r := <-done:
				got, err = r.targets, r.err
			case <-time.After(5 * time.Second):
				t.Fatal("Discover() hung")
			}

			var names []string
			for _, tgt := range got {
				names = append(names, tgt.Name)
			}
			if !reflect.DeepEqual(names, test.wantNames) {
				t.Errorf("targets = %v, want %v", names, test.wantNames)
			}
			checkErrs(t, err, test.wantErrs, dir, "DIR")
		})
	}
}

// checkErrs looks for each wanted message in err, with path written as placeholder.
func checkErrs(t *testing.T, err error, want []string, path, placeholder string) {
	t.Helper()
	if len(want) == 0 {
		if err != nil {
			t.Errorf("err = %v, want nil", err)
		}
		return
	}
	if err == nil {
		t.Fatalf("err = nil, want %q", want)
	}
	msg := strings.ReplaceAll(err.Error(), path, placeholder)
	for _, w := range want {
		if !strings.Contains(msg, w) {
			t.Errorf("errors =\n%s\nwant one containing %q", msg, w)
		}
	}
}

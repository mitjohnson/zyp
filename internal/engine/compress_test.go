package engine

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"syscall"
	"testing"
	"time"

	"zyp/internal/workdir"
)

const maxDecompressedSize = 10 << 20

func openWorkDir(t *testing.T) (*workdir.WorkDir, string) {
	t.Helper()
	root := t.TempDir()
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

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func gunzip(t *testing.T, path string) []byte {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatalf("open %s: %v", path, err)
	}
	defer func() {
		if err := f.Close(); err != nil {
			t.Errorf("close %s: %v", path, err)
		}
	}()

	gz, err := gzip.NewReader(f)
	if err != nil {
		t.Fatalf("gzip.NewReader() error = %v", err)
	}
	var out bytes.Buffer
	if _, err := io.Copy(&out, io.LimitReader(gz, maxDecompressedSize)); err != nil {
		t.Fatalf("decompress %s: %v", path, err)
	}
	if err := gz.Close(); err != nil {
		t.Fatalf("close gzip reader: %v", err)
	}
	return out.Bytes()
}

type tarEntry struct {
	typeflag byte
	content  string
	linkname string
}

func symlink(t *testing.T, oldname, newname string) {
	t.Helper()
	if err := os.Symlink(oldname, newname); err != nil {
		t.Fatalf("symlink: %v", err)
	}
}

func mkfifo(t *testing.T, path string) {
	t.Helper()
	if err := syscall.Mkfifo(path, 0o600); err != nil {
		t.Fatalf("mkfifo: %v", err)
	}
}

func listDir(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read dir %s: %v", dir, err)
	}
	names := make([]string, len(entries))
	for i, e := range entries {
		names[i] = e.Name()
	}
	return names
}

func untar(t *testing.T, path string) map[string]tarEntry {
	t.Helper()
	entries := map[string]tarEntry{}
	tr := tar.NewReader(bytes.NewReader(gunzip(t, path)))
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return entries
		}
		if err != nil {
			t.Fatalf("read tar: %v", err)
		}
		content, err := io.ReadAll(io.LimitReader(tr, maxDecompressedSize))
		if err != nil {
			t.Fatalf("read tar entry %s: %v", hdr.Name, err)
		}
		entries[hdr.Name] = tarEntry{typeflag: hdr.Typeflag, content: string(content), linkname: hdr.Linkname}
	}
}

func readOutput(t *testing.T, path string) ([]byte, time.Time) {
	t.Helper()
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat %s: %v", path, err)
	}
	return content, info.ModTime()
}

func TestCompress(t *testing.T) {
	tests := []struct {
		name      string
		setup     func(t *testing.T) (src string, wantEntries map[string]tarEntry)
		cancelled bool

		wantName string
		wantGzip string
		wantErr  bool
		wantIs   error
	}{
		{
			name: "file is gzipped",
			setup: func(t *testing.T) (string, map[string]tarEntry) {
				src := filepath.Join(t.TempDir(), "app.db")
				writeFile(t, src, "the quick brown fox jumps over the lazy dog")
				return src, nil
			},
			wantName: "app.db.gz",
			wantGzip: "the quick brown fox jumps over the lazy dog",
		},
		{
			name: "empty file",
			setup: func(t *testing.T) (string, map[string]tarEntry) {
				src := filepath.Join(t.TempDir(), "empty.log")
				writeFile(t, src, "")
				return src, nil
			},
			wantName: "empty.log.gz",
		},
		{
			name: "symlink to a file is gzipped under the link's name",
			setup: func(t *testing.T) (string, map[string]tarEntry) {
				linked := filepath.Join(t.TempDir(), "real.conf")
				writeFile(t, linked, "real")
				link := filepath.Join(t.TempDir(), "app.conf")
				symlink(t, linked, link)
				return link, nil
			},
			wantName: "app.conf.gz",
			wantGzip: "real",
		},
		{
			name: "directory is tarred under its own name",
			setup: func(t *testing.T) (string, map[string]tarEntry) {
				src := filepath.Join(t.TempDir(), "uploads")
				writeFile(t, filepath.Join(src, "a.txt"), "alpha")
				writeFile(t, filepath.Join(src, "nested", "b.txt"), "beta")
				if err := os.Mkdir(filepath.Join(src, "empty"), 0o700); err != nil {
					t.Fatalf("mkdir: %v", err)
				}
				return src, map[string]tarEntry{
					"uploads/":             {typeflag: tar.TypeDir},
					"uploads/a.txt":        {typeflag: tar.TypeReg, content: "alpha"},
					"uploads/empty/":       {typeflag: tar.TypeDir},
					"uploads/nested/":      {typeflag: tar.TypeDir},
					"uploads/nested/b.txt": {typeflag: tar.TypeReg, content: "beta"},
				}
			},
			wantName: "uploads.tar.gz",
		},
		{
			name: "symlinks inside a directory are stored, not followed",
			setup: func(t *testing.T) (string, map[string]tarEntry) {
				outside := t.TempDir()
				writeFile(t, filepath.Join(outside, "secret.txt"), "should not be archived")

				src := filepath.Join(t.TempDir(), "data")
				writeFile(t, filepath.Join(src, "real.txt"), "real")
				symlink(t, "real.txt", filepath.Join(src, "file-link"))
				symlink(t, outside, filepath.Join(src, "dir-link"))
				return src, map[string]tarEntry{
					"data/":          {typeflag: tar.TypeDir},
					"data/real.txt":  {typeflag: tar.TypeReg, content: "real"},
					"data/file-link": {typeflag: tar.TypeSymlink, linkname: "real.txt"},
					"data/dir-link":  {typeflag: tar.TypeSymlink, linkname: outside},
				}
			},
			wantName: "data.tar.gz",
		},
		{
			name: "symlink to a directory is archived under the link's name",
			setup: func(t *testing.T) (string, map[string]tarEntry) {
				dir := filepath.Join(t.TempDir(), "real")
				writeFile(t, filepath.Join(dir, "a.txt"), "alpha")
				link := filepath.Join(t.TempDir(), "config")
				symlink(t, dir, link)
				return link, map[string]tarEntry{
					"config/":      {typeflag: tar.TypeDir},
					"config/a.txt": {typeflag: tar.TypeReg, content: "alpha"},
				}
			},
			wantName: "config.tar.gz",
		},
		{
			name: "special files in a directory are skipped",
			setup: func(t *testing.T) (string, map[string]tarEntry) {
				src := filepath.Join(t.TempDir(), "data")
				writeFile(t, filepath.Join(src, "a.txt"), "alpha")
				mkfifo(t, filepath.Join(src, "pipe"))
				return src, map[string]tarEntry{
					"data/":      {typeflag: tar.TypeDir},
					"data/a.txt": {typeflag: tar.TypeReg, content: "alpha"},
				}
			},
			wantName: "data.tar.gz",
		},
		{
			name: "missing source",
			setup: func(t *testing.T) (string, map[string]tarEntry) {
				return filepath.Join(t.TempDir(), "missing"), nil
			},
			wantErr: true,
			wantIs:  fs.ErrNotExist,
		},
		{
			name: "source is a FIFO",
			setup: func(t *testing.T) (string, map[string]tarEntry) {
				path := filepath.Join(t.TempDir(), "pipe")
				mkfifo(t, path)
				return path, nil
			},
			wantErr: true,
		},
		{
			name: "cancelled context stops a directory walk",
			setup: func(t *testing.T) (string, map[string]tarEntry) {
				src := filepath.Join(t.TempDir(), "data")
				writeFile(t, filepath.Join(src, "a.txt"), "alpha")
				return src, nil
			},
			cancelled: true,
			wantErr:   true,
			wantIs:    context.Canceled,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			src, wantEntries := test.setup(t)

			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if test.cancelled {
				cancel()
			}

			wd, root := openWorkDir(t)
			srcDir := filepath.Dir(src)
			before := listDir(t, srcDir)

			got, err := Compress(ctx, src, filepath.Base(src), wd, "target")
			if test.wantErr {
				if err == nil {
					t.Fatal("Compress() error = nil, want error")
				}
				if test.wantIs != nil && !errors.Is(err, test.wantIs) {
					t.Errorf("Compress() error = %v, want it to wrap %v", err, test.wantIs)
				}
				return
			}
			if err != nil {
				t.Fatalf("Compress() error = %v", err)
			}

			if filepath.Base(got) != test.wantName {
				t.Errorf("compressed name = %q, want %q", filepath.Base(got), test.wantName)
			}
			if !wd.Contains(got) {
				t.Errorf("compressed output %s is outside the workdir %s", got, root)
			}
			if after := listDir(t, srcDir); !slices.Equal(before, after) {
				t.Errorf("source directory changed: %v, then %v", before, after)
			}

			if wantEntries == nil {
				if content := string(gunzip(t, got)); content != test.wantGzip {
					t.Errorf("decompressed content = %q, want %q", content, test.wantGzip)
				}
			} else if entries := untar(t, got); !maps.Equal(entries, wantEntries) {
				t.Errorf("archive entries =\n%v\nwant\n%v", entries, wantEntries)
			}

			// An unchanged source must give the same bytes and mtime on the
			// next run, so rclone doesn't re-upload it. The first run read
			// the source, updating access times, which must not leak in.
			firstBytes, firstMTime := readOutput(t, got)
			wd2, _ := openWorkDir(t)
			again, err := Compress(ctx, src, filepath.Base(src), wd2, "target")
			if err != nil {
				t.Fatalf("second Compress() error = %v", err)
			}
			againBytes, againMTime := readOutput(t, again)
			if !bytes.Equal(firstBytes, againBytes) {
				t.Error("compressing an unchanged source twice gave different bytes")
			}
			if !firstMTime.Equal(againMTime) {
				t.Errorf("mtime changed between runs: %v, then %v", firstMTime, againMTime)
			}
		})
	}
}

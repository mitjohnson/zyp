package engine

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"zyp/internal/workdir"
)

// test fixtures are tiny; this just bounds reads of decompressed data
const maxDecompressedSize = 10 << 20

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

// untar reads a .tar.gz into a map of entry name to entry.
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

func TestCompress_File(t *testing.T) {
	wd := openWorkDir(t)
	src := filepath.Join(t.TempDir(), "app.db")
	writeFile(t, src, "the quick brown fox jumps over the lazy dog")

	got, err := Compress(context.Background(), src, wd, "app")
	if err != nil {
		t.Fatalf("Compress() error = %v", err)
	}

	if filepath.Base(got) != "app.db.gz" {
		t.Errorf("compressed name = %q, want app.db.gz", filepath.Base(got))
	}
	if content := string(gunzip(t, got)); content != "the quick brown fox jumps over the lazy dog" {
		t.Errorf("decompressed content = %q", content)
	}
	// Nothing may be written next to the source: it can be an app's live volume.
	if _, err := os.Stat(src + ".gz"); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("found %s.gz next to the source, stat err = %v", src, err)
	}
}

func TestCompress_Directory(t *testing.T) {
	wd := openWorkDir(t)
	src := filepath.Join(t.TempDir(), "uploads")
	writeFile(t, filepath.Join(src, "a.txt"), "alpha")
	writeFile(t, filepath.Join(src, "nested", "b.txt"), "beta")
	if err := os.Mkdir(filepath.Join(src, "empty"), 0o700); err != nil {
		t.Fatalf("mkdir: %v", err)
	}

	got, err := Compress(context.Background(), src, wd, "uploads")
	if err != nil {
		t.Fatalf("Compress() error = %v", err)
	}
	if filepath.Base(got) != "uploads.tar.gz" {
		t.Errorf("compressed name = %q, want uploads.tar.gz", filepath.Base(got))
	}

	entries := untar(t, got)
	want := map[string]tarEntry{
		"uploads/":             {typeflag: tar.TypeDir},
		"uploads/a.txt":        {typeflag: tar.TypeReg, content: "alpha"},
		"uploads/empty/":       {typeflag: tar.TypeDir},
		"uploads/nested/":      {typeflag: tar.TypeDir},
		"uploads/nested/b.txt": {typeflag: tar.TypeReg, content: "beta"},
	}
	if len(entries) != len(want) {
		t.Errorf("archive has %d entries, want %d: %v", len(entries), len(want), entries)
	}
	for name, w := range want {
		if e, ok := entries[name]; !ok || e != w {
			t.Errorf("entry %q = %+v (present %v), want %+v", name, e, ok, w)
		}
	}
}

func TestCompress_SymlinksAreStoredNotFollowed(t *testing.T) {
	wd := openWorkDir(t)
	outside := t.TempDir()
	writeFile(t, filepath.Join(outside, "secret.txt"), "should not be archived")

	src := filepath.Join(t.TempDir(), "data")
	writeFile(t, filepath.Join(src, "real.txt"), "real")
	if err := os.Symlink("real.txt", filepath.Join(src, "file-link")); err != nil {
		t.Fatalf("symlink: %v", err)
	}
	if err := os.Symlink(outside, filepath.Join(src, "dir-link")); err != nil {
		t.Fatalf("symlink: %v", err)
	}

	got, err := Compress(context.Background(), src, wd, "data")
	if err != nil {
		t.Fatalf("Compress() error = %v", err)
	}

	entries := untar(t, got)
	if e := entries["data/file-link"]; e.typeflag != tar.TypeSymlink || e.linkname != "real.txt" {
		t.Errorf("data/file-link = %+v, want symlink to real.txt", e)
	}
	if e := entries["data/dir-link"]; e.typeflag != tar.TypeSymlink || e.linkname != outside {
		t.Errorf("data/dir-link = %+v, want symlink to %s", e, outside)
	}
	for name := range entries {
		if strings.Contains(name, "secret.txt") {
			t.Errorf("followed a symlink out of the source: archive contains %q", name)
		}
	}
}

func TestCompress_SourceIsSymlinkToDirectory(t *testing.T) {
	wd := openWorkDir(t)
	targetDir := filepath.Join(t.TempDir(), "real")
	writeFile(t, filepath.Join(targetDir, "a.txt"), "alpha")
	link := filepath.Join(t.TempDir(), "config")
	if err := os.Symlink(targetDir, link); err != nil {
		t.Fatalf("symlink: %v", err)
	}

	got, err := Compress(context.Background(), link, wd, "config")
	if err != nil {
		t.Fatalf("Compress() error = %v", err)
	}

	entries := untar(t, got)
	if e := entries["config/a.txt"]; e.content != "alpha" {
		t.Errorf("config/a.txt = %+v, want the linked directory's contents under the link's name; entries: %v", e, entries)
	}
}

func TestCompress_SkipsSpecialFiles(t *testing.T) {
	wd := openWorkDir(t)
	src := filepath.Join(t.TempDir(), "data")
	writeFile(t, filepath.Join(src, "a.txt"), "alpha")
	// Reading a FIFO would block forever, so it must be skipped, not read.
	if err := syscall.Mkfifo(filepath.Join(src, "pipe"), 0o600); err != nil {
		t.Fatalf("mkfifo: %v", err)
	}

	got, err := Compress(context.Background(), src, wd, "data")
	if err != nil {
		t.Fatalf("Compress() error = %v", err)
	}

	entries := untar(t, got)
	if _, ok := entries["data/pipe"]; ok {
		t.Errorf("archive contains the FIFO")
	}
	if entries["data/a.txt"].content != "alpha" {
		t.Errorf("data/a.txt missing or wrong: %v", entries)
	}
}

// An unchanged source must give the same bytes and mtime each run, so rclone
// doesn't re-upload it.
func TestCompress_IsRepeatable(t *testing.T) {
	src := filepath.Join(t.TempDir(), "data")
	writeFile(t, filepath.Join(src, "a.txt"), "alpha")
	writeFile(t, filepath.Join(src, "nested", "b.txt"), "beta")

	compress := func() ([]byte, os.FileInfo) {
		got, err := Compress(context.Background(), src, openWorkDir(t), "data")
		if err != nil {
			t.Fatalf("Compress() error = %v", err)
		}
		content, err := os.ReadFile(got)
		if err != nil {
			t.Fatalf("read %s: %v", got, err)
		}
		info, err := os.Stat(got)
		if err != nil {
			t.Fatalf("stat %s: %v", got, err)
		}
		return content, info
	}

	first, firstInfo := compress()
	// Reading the source updates access times, which must not leak in.
	second, secondInfo := compress()

	if !bytes.Equal(first, second) {
		t.Error("compressing an unchanged directory twice gave different bytes")
	}
	if !firstInfo.ModTime().Equal(secondInfo.ModTime()) {
		t.Errorf("mtime changed between runs: %v, then %v", firstInfo.ModTime(), secondInfo.ModTime())
	}
}

func TestCompress_OutputStaysInWorkDir(t *testing.T) {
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

	src := filepath.Join(t.TempDir(), "data")
	writeFile(t, filepath.Join(src, "a.txt"), "alpha")

	got, err := Compress(context.Background(), src, wd, "data")
	if err != nil {
		t.Fatalf("Compress() error = %v", err)
	}
	rel, err := filepath.Rel(root, got)
	if err != nil || strings.HasPrefix(rel, "..") {
		t.Errorf("compressed output %s is outside the workdir %s", got, root)
	}
}

func TestCompress_Errors(t *testing.T) {
	tests := []struct {
		name  string
		setup func(t *testing.T) string
	}{
		{
			name: "missing source",
			setup: func(t *testing.T) string {
				return filepath.Join(t.TempDir(), "missing")
			},
		},
		{
			name: "source is a FIFO",
			setup: func(t *testing.T) string {
				path := filepath.Join(t.TempDir(), "pipe")
				if err := syscall.Mkfifo(path, 0o600); err != nil {
					t.Fatalf("mkfifo: %v", err)
				}
				return path
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if _, err := Compress(context.Background(), test.setup(t), openWorkDir(t), "target"); err == nil {
				t.Fatal("Compress() error = nil, want error")
			}
		})
	}
}

func TestCompress_StopsWhenCancelled(t *testing.T) {
	src := filepath.Join(t.TempDir(), "data")
	writeFile(t, filepath.Join(src, "a.txt"), "alpha")

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	if _, err := Compress(ctx, src, openWorkDir(t), "data"); !errors.Is(err, context.Canceled) {
		t.Fatalf("Compress() error = %v, want context.Canceled", err)
	}
}

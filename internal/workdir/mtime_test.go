package workdir

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func TestMirrorSourceMTime(t *testing.T) {
	fixedMTime := time.Date(2020, time.January, 2, 3, 4, 5, 0, time.UTC)

	tests := []struct {
		name      string
		setup     func(t *testing.T, dir string) (dest, source string)
		wantErr   bool
		wantMTime *time.Time
	}{
		{
			name: "stamps dest with source's mtime",
			setup: func(t *testing.T, dir string) (string, string) {
				source := filepath.Join(dir, "source.db")
				dest := filepath.Join(dir, "dest.db")
				writeFile(t, source, "source content")
				writeFile(t, dest, "dest content")
				if err := os.Chtimes(source, fixedMTime, fixedMTime); err != nil {
					t.Fatalf("chtimes source: %v", err)
				}
				return dest, source
			},
			wantMTime: &fixedMTime,
		},
		{
			name: "missing source errors",
			setup: func(t *testing.T, dir string) (string, string) {
				dest := filepath.Join(dir, "dest.db")
				writeFile(t, dest, "dest content")
				return dest, filepath.Join(dir, "missing.db")
			},
			wantErr: true,
		},
		{
			name: "missing dest errors",
			setup: func(t *testing.T, dir string) (string, string) {
				source := filepath.Join(dir, "source.db")
				writeFile(t, source, "source content")
				return filepath.Join(dir, "missing-dest.db"), source
			},
			wantErr: true,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			dest, source := test.setup(t, t.TempDir())

			err := MirrorSourceMTime(dest, source)
			if (err != nil) != test.wantErr {
				t.Fatalf("MirrorSourceMTime() error = %v, wantErr %v", err, test.wantErr)
			}
			if test.wantMTime == nil {
				return
			}

			info, err := os.Stat(dest)
			if err != nil {
				t.Fatalf("stat dest: %v", err)
			}
			if !info.ModTime().Equal(*test.wantMTime) {
				t.Errorf("dest mtime = %v, want %v", info.ModTime(), *test.wantMTime)
			}
		})
	}
}

func TestStampContentMTime(t *testing.T) {
	tests := []struct {
		name          string
		content1      string
		content2      string
		missingFile   bool
		wantErr       bool
		wantSameMTime bool
	}{
		{
			name:          "identical content yields identical mtime",
			content1:      "stable content",
			content2:      "stable content",
			wantSameMTime: true,
		},
		{
			// Same length, different bytes - proves this isn't just a size check.
			name:          "different content yields different mtime even with the same size",
			content1:      "Alan Turing",
			content2:      "Bob Turingg",
			wantSameMTime: false,
		},
		{
			name:        "missing file errors",
			missingFile: true,
			wantErr:     true,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "dump.sql")

			if test.missingFile {
				if err := StampContentMTime(path); (err != nil) != test.wantErr {
					t.Errorf("StampContentMTime() error = %v, wantErr %v", err, test.wantErr)
				}
				return
			}

			if len(test.content1) != len(test.content2) {
				t.Fatalf("test setup invalid: content lengths differ (%d != %d)", len(test.content1), len(test.content2))
			}

			writeFile(t, path, test.content1)
			if err := StampContentMTime(path); err != nil {
				t.Fatalf("StampContentMTime() error = %v", err)
			}
			before, err := os.Stat(path)
			if err != nil {
				t.Fatalf("stat file: %v", err)
			}

			writeFile(t, path, test.content2)
			if err := StampContentMTime(path); err != nil {
				t.Fatalf("StampContentMTime() error = %v", err)
			}
			after, err := os.Stat(path)
			if err != nil {
				t.Fatalf("stat file: %v", err)
			}

			gotSame := before.ModTime().Equal(after.ModTime())
			if gotSame != test.wantSameMTime {
				t.Errorf("mtime same after rewrite = %v, want %v (before=%v after=%v)", gotSame, test.wantSameMTime, before.ModTime(), after.ModTime())
			}
		})
	}
}

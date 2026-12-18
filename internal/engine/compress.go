package engine

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	"zyp/internal/workdir"
)

const compressedDir = ".compressed"

// Compress names its output, and a directory's top-level tar entry, after name
// rather than src, so a resolved symlink keeps the link's name.
func Compress(ctx context.Context, src, name string, wd *workdir.WorkDir, targetID string) (path string, err error) {
	file, statErr := os.Stat(src)
	if statErr != nil {
		return "", fmt.Errorf("stat %s: %w", src, statErr)
	}

	outName := name + ".gz"
	if file.IsDir() {
		outName = name + ".tar.gz"
	} else if !file.Mode().IsRegular() {
		return "", fmt.Errorf("compress %s: not a regular file or directory", src)
	}

	dest, err := wd.Path(filepath.Join(compressedDir, targetID), outName)
	if err != nil {
		return "", fmt.Errorf("prepare compressed path: %w", err)
	}

	if compressErr := writeCompressed(ctx, src, name, dest, file.IsDir()); compressErr != nil {
		if rmErr := os.Remove(dest); rmErr != nil && !errors.Is(rmErr, fs.ErrNotExist) {
			slog.Warn("failed to remove partial compressed file", "path", dest, "error", rmErr)
		}
		return "", compressErr
	}

	if err := workdir.StampContentMTime(dest); err != nil {
		return "", err
	}

	return dest, nil
}

func writeCompressed(ctx context.Context, src, name, dest string, isDir bool) (err error) {
	//nolint:gosec // dest is derived from the workdir, not external input
	out, err := os.Create(dest)
	if err != nil {
		return fmt.Errorf("create %s: %w", dest, err)
	}
	defer func() {
		if closeErr := out.Close(); closeErr != nil && err == nil {
			err = fmt.Errorf("close %s: %w", dest, closeErr)
		}
	}()

	gz := gzip.NewWriter(out)

	if isDir {
		tw := tar.NewWriter(gz)
		if tarWriteErr := writeTar(ctx, tw, src, name); tarWriteErr != nil {
			return tarWriteErr
		}
		if tarCloseErr := tw.Close(); tarCloseErr != nil {
			return fmt.Errorf("finalize tar for %s: %w", src, tarCloseErr)
		}
	} else if copyErr := copyFile(gz, src); copyErr != nil {
		return copyErr
	}

	if gzCloseErr := gz.Close(); gzCloseErr != nil {
		return fmt.Errorf("finalize gzip for %s: %w", src, gzCloseErr)
	}
	return nil
}

func copyFile(w io.Writer, src string) (err error) {
	//nolint:gosec // src is a target source resolved by a provider
	in, err := os.Open(src)
	if err != nil {
		return fmt.Errorf("open %s: %w", src, err)
	}
	defer func() {
		if closeErr := in.Close(); closeErr != nil {
			slog.Warn("failed to close source file", "path", src, "error", closeErr)
		}
	}()

	if _, err := io.Copy(w, in); err != nil {
		return fmt.Errorf("compress %s: %w", src, err)
	}
	return nil
}

func writeTar(ctx context.Context, tw *tar.Writer, src, base string) error {
	root, err := filepath.EvalSymlinks(src)
	if err != nil {
		return fmt.Errorf("resolve %s: %w", src, err)
	}
	return filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return fmt.Errorf("walk %s: %w", path, walkErr)
		}
		if err := ctx.Err(); err != nil {
			return err
		}

		info, err := entry.Info()
		if err != nil {
			return fmt.Errorf("stat %s: %w", path, err)
		}

		var link string
		switch mode := info.Mode(); {
		case mode&fs.ModeSymlink != 0:
			if link, err = os.Readlink(path); err != nil {
				return fmt.Errorf("read link %s: %w", path, err)
			}
		case !mode.IsRegular() && !mode.IsDir():
			slog.Warn("skipping file that is not a regular file, directory or symlink", "path", path, "mode", mode.Type())
			return nil
		}

		rel, err := filepath.Rel(root, path)
		if err != nil {
			return fmt.Errorf("relative path for %s: %w", path, err)
		}

		hdr, err := tar.FileInfoHeader(info, link)
		if err != nil {
			return fmt.Errorf("tar header for %s: %w", path, err)
		}
		hdr.Name = filepath.ToSlash(filepath.Join(base, rel))
		if info.IsDir() {
			hdr.Name += "/"
		}
		// Reading the files changes their access times, so keep them out
		// of the archive to keep its bytes stable.
		hdr.AccessTime = time.Time{}
		hdr.ChangeTime = time.Time{}

		if err := tw.WriteHeader(hdr); err != nil {
			return fmt.Errorf("write tar header for %s: %w", path, err)
		}

		if hdr.Typeflag == tar.TypeReg {
			return copyTarFile(tw, path, hdr.Size)
		}
		return nil
	})
}

func copyTarFile(tw *tar.Writer, path string, size int64) (err error) {
	f, err := os.Open(path) //nolint:gosec // path is found by walking a target source
	if err != nil {
		return fmt.Errorf("open %s: %w", path, err)
	}
	defer func() {
		if closeErr := f.Close(); closeErr != nil {
			slog.Warn("failed to close file", "path", path, "error", closeErr)
		}
	}()

	if _, err := io.CopyN(tw, f, size); err != nil {
		if errors.Is(err, io.EOF) {
			return fmt.Errorf("archive %s: file shrank while it was being read", path)
		}
		return fmt.Errorf("archive %s: %w", path, err)
	}
	return nil
}

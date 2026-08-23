package workdir

import (
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"os"
	"time"
)

// MirrorSourceMTime ...
// sets dest's mtime to match source's mtime.
// useful for file-backed sources where we want to preserve the original mtime in the workdir.
func MirrorSourceMTime(dest, source string) error {
	srcInfo, err := os.Stat(source)
	if err != nil {
		return fmt.Errorf("stat source %s: %w", source, err)
	}

	if err := os.Chtimes(dest, srcInfo.ModTime(), srcInfo.ModTime()); err != nil {
		return fmt.Errorf("mirror source mtime for %s: %w", dest, err)
	}

	return nil
}

// StampContentMTime ...
// sets dest's mtime to a deterministic value based on the content of the file.
// useful for sources that are not file-backed, where we want to preserve the same mtime for unchanged content.
func StampContentMTime(dest string) error {
	//nolint:gosec // dest is derived from the workdir, not external input
	data, err := os.ReadFile(dest)
	if err != nil {
		return fmt.Errorf("read %s: %w", dest, err)
	}

	sum := sha256.Sum256(data)
	mtime := time.Unix(int64(binary.BigEndian.Uint32(sum[:4])), 0)

	if err := os.Chtimes(dest, mtime, mtime); err != nil {
		return fmt.Errorf("stamp content mtime for %s: %w", dest, err)
	}

	return nil
}

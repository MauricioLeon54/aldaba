package release

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/MauricioLeon54/aldaba/internal/atomicfile"
)

// swap keeps the running binary as .prev, then swaps the new one in with one rename.
// /tmp is tmpfs and /usr/bin is the overlay, so both steps copy into the destination directory
// first; a power cut leaves either binary whole, never a mix.
func swap(downloadPath string, binaryPath string) error {
	if err := copyFileAtomic(binaryPath, binaryPath+".prev", 0o755); err != nil {
		return fmt.Errorf("keep previous binary: %w", err)
	}
	if err := copyFileAtomic(downloadPath, binaryPath, 0o755); err != nil {
		return fmt.Errorf("install new binary: %w", err)
	}
	return nil
}

func copyFileAtomic(source string, destination string, mode os.FileMode) error {
	contents, err := os.ReadFile(source)
	if err != nil {
		return err
	}
	return atomicfile.Write(destination, contents, mode)
}

func ResolveBinaryPath() (string, error) {
	path, err := os.Executable()
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(path)
}

package setup

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

var errStorageRejected = errors.New("storageRejected")

func storageRejected(format string, args ...any) error {
	return fmt.Errorf("%w: %s", errStorageRejected, fmt.Sprintf(format, args...))
}

func validateOutputRoot(root string) error {
	if root == "" || !filepath.IsAbs(root) || filepath.Clean(root) != root {
		return storageRejected("output root must be a clean absolute path")
	}
	info, err := os.Lstat(root)
	if err != nil {
		return storageRejected("inspect output root: %v", err)
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return storageRejected("output root must be a real directory")
	}
	return nil
}

func safeRelativePath(name string) error {
	if name == "" || !filepath.IsLocal(name) || filepath.Clean(name) != name {
		return storageRejected("output name must be a clean local path")
	}
	return nil
}

func ensureOutputDirectory(root, directory string) error {
	if err := validateOutputRoot(root); err != nil {
		return err
	}
	current := root
	if directory == "." {
		return nil
	}
	for _, part := range strings.Split(directory, string(filepath.Separator)) {
		current = filepath.Join(current, part)
		info, err := os.Lstat(current)
		if errors.Is(err, fs.ErrNotExist) {
			if err := os.Mkdir(current, 0700); err != nil {
				return storageRejected("create output directory: %v", err)
			}
			continue
		}
		if err != nil {
			return storageRejected("inspect output directory: %v", err)
		}
		if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
			return storageRejected("output directory contains a symbolic link or non-directory")
		}
	}
	return nil
}

func inspectOutput(root, name string, allowMissing bool) error {
	if err := safeRelativePath(name); err != nil {
		return err
	}
	if err := ensureOutputDirectory(root, filepath.Dir(name)); err != nil {
		return err
	}
	info, err := os.Lstat(filepath.Join(root, name))
	if errors.Is(err, fs.ErrNotExist) && allowMissing {
		return nil
	}
	if err != nil {
		return storageRejected("inspect output file: %v", err)
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return storageRejected("output file must be a regular file, not a symbolic link")
	}
	return nil
}

func readOutput(root, name string) ([]byte, error) {
	if err := inspectOutput(root, name, false); err != nil {
		return nil, err
	}
	data, err := os.ReadFile(filepath.Join(root, name))
	if err != nil {
		return nil, storageRejected("read output file: %v", err)
	}
	return data, nil
}

func readOutputIfPresent(root, name string) ([]byte, bool, error) {
	if err := inspectOutput(root, name, true); err != nil {
		return nil, false, err
	}
	data, err := os.ReadFile(filepath.Join(root, name))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, storageRejected("read output file: %v", err)
	}
	return data, true, nil
}

// writeOutput atomically replaces one file below root without accepting a
// symbolic link in the existing output path. New directories are private and
// every temporary and final file starts with mode 0600.
func writeOutput(root, name string, data []byte) (bool, error) {
	if err := inspectOutput(root, name, true); err != nil {
		return false, err
	}
	path := filepath.Join(root, name)
	if old, err := os.ReadFile(path); err == nil && bytes.Equal(old, data) {
		return false, nil
	} else if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return false, storageRejected("read existing output file: %v", err)
	}

	directory := filepath.Dir(path)
	temporary, err := os.CreateTemp(directory, ".setup-*")
	if err != nil {
		return false, storageRejected("create temporary output: %v", err)
	}
	temporaryName := temporary.Name()
	committed := false
	defer func() {
		if !committed {
			_ = os.Remove(temporaryName)
		}
	}()
	if err := temporary.Chmod(0600); err != nil {
		_ = temporary.Close()
		return false, storageRejected("set temporary output permissions: %v", err)
	}
	if _, err := temporary.Write(data); err != nil {
		_ = temporary.Close()
		return false, storageRejected("write temporary output: %v", err)
	}
	if err := temporary.Sync(); err != nil {
		_ = temporary.Close()
		return false, storageRejected("flush temporary output: %v", err)
	}
	if err := temporary.Close(); err != nil {
		return false, storageRejected("close temporary output: %v", err)
	}
	if err := inspectOutput(root, name, true); err != nil {
		return false, err
	}
	if err := os.Rename(temporaryName, path); err != nil {
		return false, storageRejected("replace output file: %v", err)
	}
	committed = true
	if err := inspectOutput(root, name, false); err != nil {
		return true, err
	}
	return true, nil
}

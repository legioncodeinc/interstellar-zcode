// Package store provides private, strict, durable JSON state storage.
package store

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync/atomic"
)

var (
	ErrStorageRejected = errors.New("storageRejected")
	ErrNotFound        = errors.New("stateNotFound")
	ErrStoreFull       = errors.New("storeFull")
)

const (
	maxJSONBytes = 16 << 20
	maxJSONLLine = 1 << 20
)

var processTempSequence atomic.Uint64

// RotateOptions bounds one append-only JSONL collection.
type RotateOptions struct {
	MaxFileBytes  int64
	MaxTotalBytes int64
}

// Entry is validated metadata for a direct child of a state directory.
type Entry struct {
	Name      string
	Directory bool
	Size      int64
}

// Store owns paths beneath one private state root.
type Store struct {
	root string
	seq  atomic.Uint64
}

// Open creates or opens a state root. Symbolic links are never accepted as the root.
func Open(root string) (*Store, error) {
	if root == "" {
		return nil, reject("empty state root")
	}
	absolute, err := filepath.Abs(root)
	if err != nil {
		return nil, reject("state root is not absolute")
	}
	absolute = filepath.Clean(absolute)
	if err := os.MkdirAll(absolute, 0o700); err != nil {
		return nil, rejected(err)
	}
	info, err := os.Lstat(absolute)
	if err != nil {
		return nil, rejected(err)
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return nil, reject("state root is not a real directory")
	}
	if err := os.Chmod(absolute, 0o700); err != nil {
		return nil, rejected(err)
	}
	return &Store{root: absolute}, nil
}

func (s *Store) Root() string { return s.root }

func reject(reason string) error {
	return fmt.Errorf("%w: %s", ErrStorageRejected, reason)
}

func rejected(err error) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("%w: %w", ErrStorageRejected, err)
}

func (s *Store) resolve(relative string) (string, error) {
	if relative == "" || filepath.IsAbs(relative) || strings.ContainsRune(relative, '\x00') {
		return "", reject("invalid relative state path")
	}
	clean := filepath.Clean(relative)
	if clean == "." || clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
		return "", reject("state path escapes its root")
	}
	joined := filepath.Join(s.root, clean)
	rel, err := filepath.Rel(s.root, joined)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", reject("state path escapes its root")
	}
	return joined, nil
}

func realDirectory(path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return reject("symbolic link or non-directory in state path")
	}
	return nil
}

// checkPath rejects every existing link from the state root through the leaf.
func (s *Store) checkPath(relative string, leafRequired bool) (string, error) {
	path, err := s.resolve(relative)
	if err != nil {
		return "", err
	}
	if err := realDirectory(s.root); err != nil {
		return "", rejected(err)
	}
	rel, _ := filepath.Rel(s.root, path)
	current := s.root
	parts := strings.Split(rel, string(filepath.Separator))
	for i, part := range parts {
		current = filepath.Join(current, part)
		info, statErr := os.Lstat(current)
		last := i == len(parts)-1
		if errors.Is(statErr, os.ErrNotExist) {
			if last && !leafRequired {
				return path, nil
			}
			return "", rejected(statErr)
		}
		if statErr != nil {
			return "", rejected(statErr)
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return "", reject("symbolic link in state path")
		}
		if !last && !info.IsDir() {
			return "", reject("non-directory in state path")
		}
		if last && !info.Mode().IsRegular() && !info.IsDir() {
			return "", reject("state leaf is a special file")
		}
	}
	return path, nil
}

func (s *Store) ensureParent(relative string) (string, error) {
	path, err := s.resolve(relative)
	if err != nil {
		return "", err
	}
	if err := realDirectory(s.root); err != nil {
		return "", rejected(err)
	}
	parent := filepath.Dir(path)
	rel, err := filepath.Rel(s.root, parent)
	if err != nil {
		return "", reject("invalid state parent")
	}
	current := s.root
	if rel != "." {
		for _, part := range strings.Split(rel, string(filepath.Separator)) {
			current = filepath.Join(current, part)
			info, statErr := os.Lstat(current)
			if errors.Is(statErr, os.ErrNotExist) {
				if mkdirErr := os.Mkdir(current, 0o700); mkdirErr != nil && !errors.Is(mkdirErr, os.ErrExist) {
					return "", rejected(mkdirErr)
				}
				info, statErr = os.Lstat(current)
			}
			if statErr != nil {
				return "", rejected(statErr)
			}
			if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
				return "", reject("symbolic link or non-directory in state parent")
			}
			if chmodErr := os.Chmod(current, 0o700); chmodErr != nil {
				return "", rejected(chmodErr)
			}
		}
	}
	if _, err := s.checkPath(relative, false); err != nil {
		return "", err
	}
	return path, nil
}

func syncDirectory(path string) error {
	dir, err := os.Open(path)
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}

// ReadJSON strictly decodes one bounded JSON value and rejects unknown fields.
func (s *Store) ReadJSON(relative string, destination any) error {
	path, err := s.checkPath(relative, true)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) || strings.Contains(err.Error(), os.ErrNotExist.Error()) {
			return ErrNotFound
		}
		return err
	}
	file, err := os.Open(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return ErrNotFound
		}
		return rejected(err)
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return reject("state is not a regular file")
	}
	if info.Size() > maxJSONBytes {
		return reject("state JSON exceeds the codec bound")
	}
	decoder := json.NewDecoder(io.LimitReader(file, maxJSONBytes+1))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(destination); err != nil {
		return rejected(err)
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		if err == nil {
			return reject("multiple JSON values in state file")
		}
		return rejected(err)
	}
	return nil
}

// WriteJSON performs a 0600 same-directory temporary write, fsync, and atomic rename.
func (s *Store) WriteJSON(relative string, value any) error {
	data, err := json.Marshal(value)
	if err != nil {
		return rejected(err)
	}
	if len(data) > maxJSONBytes {
		return reject("state JSON exceeds the codec bound")
	}
	path, err := s.ensureParent(relative)
	if err != nil {
		return err
	}
	if info, statErr := os.Lstat(path); statErr == nil && !info.Mode().IsRegular() {
		return reject("state target is not a regular file")
	} else if statErr != nil && !errors.Is(statErr, os.ErrNotExist) {
		return rejected(statErr)
	}
	var random [16]byte
	if _, err := rand.Read(random[:]); err != nil {
		return rejected(err)
	}
	sequence := processTempSequence.Add(1)
	localSequence := s.seq.Add(1)
	temporary := filepath.Join(filepath.Dir(path), fmt.Sprintf(".%s.%x.%x.%x.tmp", filepath.Base(path), sequence, localSequence, random))
	file, err := os.OpenFile(temporary, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return rejected(err)
	}
	renamed := false
	defer func() {
		if !renamed {
			_ = os.Remove(temporary)
		}
	}()
	if err := file.Chmod(0o600); err != nil {
		_ = file.Close()
		return rejected(err)
	}
	if _, err := file.Write(data); err != nil {
		_ = file.Close()
		return rejected(err)
	}
	if err := file.Sync(); err != nil {
		_ = file.Close()
		return rejected(err)
	}
	if err := file.Close(); err != nil {
		return rejected(err)
	}
	checked, err := s.checkPath(relative, false)
	if err != nil || checked != path {
		if err == nil {
			err = reject("state target changed during write")
		}
		return err
	}
	if err := os.Rename(temporary, path); err != nil {
		return rejected(err)
	}
	renamed = true
	if err := syncDirectory(filepath.Dir(path)); err != nil {
		return rejected(err)
	}
	return nil
}

// Remove deletes one validated regular state file and fsyncs its parent.
func (s *Store) Remove(relative string) error {
	path, err := s.checkPath(relative, true)
	if err != nil {
		return err
	}
	info, err := os.Lstat(path)
	if err != nil {
		return rejected(err)
	}
	if !info.Mode().IsRegular() {
		return reject("state removal target is not a regular file")
	}
	if err := os.Remove(path); err != nil {
		return rejected(err)
	}
	return syncDirectory(filepath.Dir(path))
}

// List returns sorted regular-file and real-directory children, rejecting links.
func (s *Store) List(relative string) ([]Entry, error) {
	var path string
	var err error
	if relative == "." || relative == "" {
		if err = realDirectory(s.root); err == nil {
			path = s.root
		}
	} else {
		path, err = s.checkPath(relative, true)
	}
	if err != nil {
		return nil, err
	}
	if path != s.root {
		if err := realDirectory(path); err != nil {
			return nil, rejected(err)
		}
	}
	entries, err := os.ReadDir(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, ErrNotFound
		}
		return nil, rejected(err)
	}
	result := make([]Entry, 0, len(entries))
	for _, entry := range entries {
		info, statErr := os.Lstat(filepath.Join(path, entry.Name()))
		if statErr != nil {
			return nil, rejected(statErr)
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return nil, reject("symbolic link in state directory")
		}
		if !info.IsDir() && !info.Mode().IsRegular() {
			return nil, reject("special file in state directory")
		}
		if !info.IsDir() && strings.HasPrefix(entry.Name(), ".") && strings.HasSuffix(entry.Name(), ".tmp") {
			continue
		}
		result = append(result, Entry{Name: entry.Name(), Directory: info.IsDir(), Size: info.Size()})
	}
	sort.Slice(result, func(i, j int) bool { return result[i].Name < result[j].Name })
	return result, nil
}

// ReadJSONL reads a regular JSONL file with a strict per-line byte bound.
func (s *Store) ReadJSONL(relative string, consume func([]byte) error) error {
	path, err := s.checkPath(relative, true)
	if err != nil {
		return err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return rejected(err)
	}
	if len(data) > maxJSONBytes {
		return reject("event file exceeds codec bound")
	}
	for len(data) > 0 {
		line := data
		if index := bytes.IndexByte(data, '\n'); index >= 0 {
			line = data[:index]
			data = data[index+1:]
		} else {
			data = nil
		}
		if len(line) > maxJSONLLine {
			return reject("event line exceeds codec bound")
		}
		if len(bytes.TrimSpace(line)) == 0 {
			return reject("empty event line")
		}
		if err := consume(line); err != nil {
			return err
		}
	}
	return nil
}

// AppendJSONL appends and fsyncs one event, rotating within configured byte bounds.
func (s *Store) AppendJSONL(baseRelative string, data []byte, options RotateOptions) error {
	if len(data) == 0 || len(data) > maxJSONLLine || bytes.Contains(data, []byte("\n")) {
		return reject("invalid JSONL record")
	}
	if options.MaxFileBytes <= 0 || (int64(len(data))+1 > options.MaxFileBytes) {
		return ErrStoreFull
	}
	directory := filepath.Dir(baseRelative)
	entries, err := s.List(directory)
	if IsNotFound(err) {
		if _, ensureErr := s.ensureParent(baseRelative); ensureErr != nil {
			return ensureErr
		}
		entries = nil
	} else if err != nil {
		return err
	}
	var total int64
	for _, entry := range entries {
		if !entry.Directory && strings.HasSuffix(entry.Name, ".jsonl") {
			total += entry.Size
		}
	}
	if options.MaxTotalBytes > 0 && (total > options.MaxTotalBytes-int64(len(data))-1) {
		return ErrStoreFull
	}
	base := filepath.Base(baseRelative)
	extension := filepath.Ext(base)
	stem := strings.TrimSuffix(base, extension)
	selected := ""
	sequence := 0
	for {
		name := base
		if sequence > 0 {
			name = fmt.Sprintf("%s.%d%s", stem, sequence, extension)
		}
		relative := filepath.Join(directory, name)
		var size int64
		found := false
		for _, entry := range entries {
			if !entry.Directory && entry.Name == name {
				found = true
				size = entry.Size
				break
			}
		}
		if !found || size+int64(len(data))+1 <= options.MaxFileBytes {
			selected = relative
			break
		}
		sequence++
		if sequence > 1000000 {
			return reject("event rotation bound exceeded")
		}
	}
	path, err := s.ensureParent(selected)
	if err != nil {
		return err
	}
	if _, err := s.checkPath(selected, false); err != nil {
		return err
	}
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600)
	if err != nil {
		return rejected(err)
	}
	if err := file.Chmod(0o600); err != nil {
		_ = file.Close()
		return rejected(err)
	}
	if _, err := file.Write(append(data, '\n')); err != nil {
		_ = file.Close()
		return rejected(err)
	}
	if err := file.Sync(); err != nil {
		_ = file.Close()
		return rejected(err)
	}
	return file.Close()
}

// IsNotFound reports missing durable state without exposing platform errors.
func IsNotFound(err error) bool { return errors.Is(err, ErrNotFound) || errors.Is(err, fs.ErrNotExist) }

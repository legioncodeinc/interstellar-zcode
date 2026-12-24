// Package operator implements local, preview-first operator operations.
package operator

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/legioncodeinc/interstellar-supervisor/internal/api"
	"github.com/legioncodeinc/interstellar-supervisor/internal/store"
)

const (
	maxMigrationFiles = 4096
	maxMigrationBytes = 64 << 20
	maxMigrationFile  = 8 << 20
)

type Effect struct {
	Action string `json:"action"`
	State  string `json:"state"`
	Reason string `json:"reason"`
}

type FileEntry struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
	Bytes  int64  `json:"bytes"`
}

type Manifest struct {
	SchemaVersion int         `json:"schemaVersion"`
	Entries       []FileEntry `json:"entries"`
	ManifestHash  string      `json:"manifestHash"`
	Bytes         int64       `json:"byteCount"`
}

type MigrationOptions struct {
	Mode          string
	Source        string
	Archive       string
	Destination   string
	ApprovedRoots []string
	StateRoot     string
	Apply         bool
}

type MigrationResult struct {
	SchemaVersion int       `json:"schemaVersion"`
	Operation     string    `json:"operation"`
	State         string    `json:"state"`
	Applied       bool      `json:"applied"`
	ManifestHash  string    `json:"manifestHash"`
	FileCount     int       `json:"fileCount"`
	ByteCount     int64     `json:"byteCount"`
	CreatedAt     time.Time `json:"createdAt"`
	Effects       []Effect  `json:"effects"`
}

func notRunEffects() []Effect {
	return []Effect{
		{Action: "pendingNativeSends", State: "NOT_RUN", Reason: "operator migration never submits work"},
		{Action: "legacyDisable", State: "NOT_RUN", Reason: "separate operator authorization required"},
		{Action: "principalActivation", State: "NOT_RUN", Reason: "fresh proof required"},
		{Action: "serviceActivation", State: "NOT_RUN", Reason: "separate operator authorization required"},
	}
}

func safeRelative(path string) bool {
	return path != "" && path != "." && filepath.IsLocal(path) && filepath.Clean(path) == path && !filepath.IsAbs(path) && !strings.ContainsRune(path, '\x00') && filepath.Base(path) != ".DS_Store"
}

func realDirectory(path string) error {
	if path == "" || !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return api.Reject("invalidArguments")
	}
	info, err := os.Lstat(path)
	if err != nil || info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return api.Reject("invalidArguments")
	}
	return nil
}

func inventory(root string) (Manifest, error) {
	manifest := Manifest{SchemaVersion: 1, Entries: []FileEntry{}}
	if err := realDirectory(root); err != nil {
		return manifest, err
	}
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return api.Reject("archiveMismatch")
		}
		if path == root {
			return nil
		}
		relative, err := filepath.Rel(root, path)
		if err != nil || !safeRelative(relative) {
			if filepath.Base(path) == ".DS_Store" && !entry.IsDir() {
				return nil
			}
			return api.Reject("archiveMismatch")
		}
		info, err := os.Lstat(path)
		if err != nil || info.Mode()&os.ModeSymlink != 0 {
			return api.Reject("archiveMismatch")
		}
		if entry.IsDir() {
			if info.Mode().Perm()&0o077 != 0 && root != path {
				// Source permissions are inventoried, not relaxed or copied.
			}
			return nil
		}
		if !info.Mode().IsRegular() || info.Size() < 0 || info.Size() > maxMigrationFile || len(manifest.Entries) >= maxMigrationFiles || manifest.Bytes+info.Size() > maxMigrationBytes {
			return api.Reject("archiveMismatch")
		}
		file, err := os.Open(path)
		if err != nil {
			return api.Reject("archiveMismatch")
		}
		hash := sha256.New()
		written, copyErr := io.Copy(hash, io.LimitReader(file, maxMigrationFile+1))
		closeErr := file.Close()
		if copyErr != nil || closeErr != nil || written != info.Size() || written > maxMigrationFile {
			return api.Reject("archiveMismatch")
		}
		manifest.Entries = append(manifest.Entries, FileEntry{Path: relative, SHA256: hex.EncodeToString(hash.Sum(nil)), Bytes: written})
		manifest.Bytes += written
		return nil
	})
	if err != nil {
		return Manifest{}, err
	}
	sort.Slice(manifest.Entries, func(i, j int) bool { return manifest.Entries[i].Path < manifest.Entries[j].Path })
	manifest.ManifestHash = hashEntries(manifest.Entries)
	return manifest, nil
}

func hashEntries(entries []FileEntry) string {
	type entryList struct {
		Entries []FileEntry `json:"entries"`
	}
	data, _ := json.Marshal(entryList{Entries: entries})
	digest := sha256.Sum256(data)
	return hex.EncodeToString(digest[:])
}

func sameManifest(left, right Manifest) bool {
	return left.SchemaVersion == 1 && right.SchemaVersion == 1 && left.ManifestHash == right.ManifestHash && left.Bytes == right.Bytes && len(left.Entries) == len(right.Entries) && left.ManifestHash == hashEntries(left.Entries) && right.ManifestHash == hashEntries(right.Entries)
}

func protectedTree(path string) bool {
	lower := strings.ToLower(filepath.Clean(path))
	for _, root := range []string{"/applications", "/library", "/usr", "/opt", "/bin", "/sbin", "/etc", "/private/etc"} {
		if lower == root || strings.HasPrefix(lower, root+string(filepath.Separator)) {
			return true
		}
	}
	for current := path; ; current = filepath.Dir(current) {
		for _, marker := range []string{".git", ".worktree"} {
			if info, err := os.Lstat(filepath.Join(current, marker)); err == nil && (info.IsDir() || info.Mode().IsRegular()) {
				return true
			}
		}
		base := strings.ToLower(filepath.Base(current))
		if base == "plugins" || base == "plugin" || base == "worktrees" || base == "node_modules" {
			return true
		}
		next := filepath.Dir(current)
		if next == current {
			break
		}
	}
	return false
}

func ValidateApprovedRoots(roots []string) error {
	if len(roots) == 0 {
		return api.Reject("destinationNotApproved")
	}
	seen := make(map[string]bool, len(roots))
	for _, root := range roots {
		if seen[root] || realDirectory(root) != nil || protectedTree(root) {
			return api.Reject("destinationNotApproved")
		}
		seen[root] = true
	}
	return nil
}

func approvedBodyDestination(destination string, roots []string) error {
	if len(roots) == 0 {
		return api.Reject("destinationNotApproved")
	}
	for _, root := range roots {
		if err := realDirectory(root); err != nil || protectedTree(root) {
			continue
		}
		relative, err := filepath.Rel(root, destination)
		if err == nil && relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator)) && !protectedTree(filepath.Dir(destination)) {
			return nil
		}
	}
	return api.Reject("destinationNotApproved")
}

func newDestination(destination, source string) error {
	if destination == "" || !filepath.IsAbs(destination) || filepath.Clean(destination) != destination {
		return api.Reject("invalidArguments")
	}
	if info, err := os.Lstat(destination); err == nil {
		_ = info
		return api.Reject("destinationConflict")
	} else if !errors.Is(err, os.ErrNotExist) {
		return api.Reject("archiveMismatch")
	}
	parent := filepath.Dir(destination)
	if err := realDirectory(parent); err != nil {
		return err
	}
	for current := parent; ; current = filepath.Dir(current) {
		info, err := os.Lstat(current)
		if err != nil || info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
			return api.Reject("archiveMismatch")
		}
		next := filepath.Dir(current)
		if next == current {
			break
		}
	}
	if source != "" {
		if relative, err := filepath.Rel(source, destination); err == nil && relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
			return api.Reject("invalidArguments")
		}
	}
	if err := os.Mkdir(destination, 0o700); err != nil {
		return api.Reject("destinationConflict")
	}
	return nil
}

func copyEntries(source, destination string, manifest Manifest) error {
	if manifest.SchemaVersion != 1 || len(manifest.Entries) > maxMigrationFiles || manifest.Bytes > maxMigrationBytes || manifest.ManifestHash != hashEntries(manifest.Entries) {
		return api.Reject("archiveMismatch")
	}
	seen := map[string]bool{}
	var total int64
	for _, entry := range manifest.Entries {
		if !safeRelative(entry.Path) || seen[entry.Path] || entry.Bytes < 0 || entry.Bytes > maxMigrationFile || total+entry.Bytes > maxMigrationBytes {
			return api.Reject("archiveMismatch")
		}
		seen[entry.Path] = true
		total += entry.Bytes
		sourcePath := filepath.Join(source, entry.Path)
		info, err := os.Lstat(sourcePath)
		if err != nil || !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 || info.Size() != entry.Bytes {
			return api.Reject("archiveMismatch")
		}
		data, err := os.ReadFile(sourcePath)
		if err != nil || int64(len(data)) != entry.Bytes {
			return api.Reject("archiveMismatch")
		}
		digest := sha256.Sum256(data)
		if hex.EncodeToString(digest[:]) != entry.SHA256 {
			return api.Reject("archiveMismatch")
		}
		target := filepath.Join(destination, entry.Path)
		if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
			return api.Reject("storageRejected")
		}
		file, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err != nil {
			return api.Reject("destinationConflict")
		}
		_, writeErr := file.Write(data)
		syncErr := file.Sync()
		closeErr := file.Close()
		if writeErr != nil || syncErr != nil || closeErr != nil {
			return api.Reject("storageRejected")
		}
	}
	return nil
}

func writePrivateJSON(path string, value any) error {
	data, err := json.Marshal(value)
	if err != nil {
		return api.Reject("storageRejected")
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return api.Reject("destinationConflict")
	}
	_, writeErr := file.Write(append(data, '\n'))
	syncErr := file.Sync()
	closeErr := file.Close()
	if writeErr != nil || syncErr != nil || closeErr != nil {
		return api.Reject("storageRejected")
	}
	return nil
}

func readManifest(archive string) (Manifest, error) {
	var manifest Manifest
	if err := realDirectory(archive); err != nil {
		return manifest, err
	}
	path := filepath.Join(archive, "manifest.json")
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 || info.Size() > 1<<20 {
		return manifest, api.Reject("archiveMismatch")
	}
	data, err := os.ReadFile(path)
	if err != nil || json.Unmarshal(data, &manifest) != nil {
		return manifest, api.Reject("archiveMismatch")
	}
	if manifest.SchemaVersion != 1 || manifest.ManifestHash != hashEntries(manifest.Entries) {
		return manifest, api.Reject("archiveMismatch")
	}
	actual, err := inventory(filepath.Join(archive, "files"))
	if err != nil || actual.ManifestHash != manifest.ManifestHash || actual.Bytes != manifest.Bytes {
		return manifest, api.Reject("archiveMismatch")
	}
	manifest.Entries = actual.Entries
	return manifest, nil
}

func stateReceipt(stateRoot, name string, value any) error {
	if stateRoot == "" {
		return api.Reject("invalidArguments")
	}
	state, err := store.Open(stateRoot)
	if err != nil {
		return api.Reject("storageRejected")
	}
	if err := state.WriteJSON("receipts/"+name+".json", value); err != nil {
		return api.Reject("storageRejected")
	}
	return nil
}

func RunMigration(options MigrationOptions) (MigrationResult, error) {
	result := MigrationResult{SchemaVersion: 1, Operation: options.Mode, Applied: options.Apply, CreatedAt: time.Now().UTC(), Effects: notRunEffects()}
	if options.Apply && options.Mode != "check" && options.Mode != "shadow" {
		if err := ValidateApprovedRoots(options.ApprovedRoots); err != nil {
			return MigrationResult{}, err
		}
	}
	switch options.Mode {
	case "check", "archive", "shadow", "cutover", "rollback":
	default:
		return MigrationResult{}, api.Reject("invalidArguments")
	}
	sourceManifest := Manifest{}
	var err error
	if options.Source != "" {
		sourceManifest, err = inventory(options.Source)
		if err != nil {
			return MigrationResult{}, err
		}
	}
	archiveManifest := Manifest{}
	if options.Archive != "" {
		archiveManifest, err = readManifest(options.Archive)
		if err != nil {
			return MigrationResult{}, err
		}
	}
	manifest := sourceManifest
	if options.Mode == "rollback" || options.Mode == "cutover" && options.Source == "" {
		manifest = archiveManifest
	}
	if options.Mode != "archive" && options.Mode != "check" && archiveManifest.SchemaVersion == 0 {
		return MigrationResult{}, api.Reject("archiveMismatch")
	}
	if options.Mode == "shadow" || options.Mode == "cutover" {
		if options.Source == "" || !sameManifest(sourceManifest, archiveManifest) {
			return MigrationResult{}, api.Reject("archiveMismatch")
		}
	}
	result.ManifestHash = manifest.ManifestHash
	result.FileCount = len(manifest.Entries)
	result.ByteCount = manifest.Bytes
	result.State = "preview"
	if !options.Apply {
		return result, nil
	}
	if options.Mode == "check" {
		result.State = "checked"
		return result, nil
	}
	if options.Mode == "archive" {
		if options.Source == "" || options.Destination == "" {
			return MigrationResult{}, api.Reject("invalidArguments")
		}
		if len(sourceManifest.Entries) > 0 {
			if err := approvedBodyDestination(options.Destination, options.ApprovedRoots); err != nil {
				return MigrationResult{}, err
			}
		}
		if err := newDestination(options.Destination, options.Source); err != nil {
			return MigrationResult{}, err
		}
		filesRoot := filepath.Join(options.Destination, "files")
		if err := os.Mkdir(filesRoot, 0o700); err != nil {
			return MigrationResult{}, api.Reject("destinationConflict")
		}
		if err := copyEntries(options.Source, filesRoot, sourceManifest); err != nil {
			return MigrationResult{}, err
		}
		if err := writePrivateJSON(filepath.Join(options.Destination, "manifest.json"), sourceManifest); err != nil {
			return MigrationResult{}, err
		}
		result.State = "archived"
		return result, writePrivateJSON(filepath.Join(options.Destination, "receipt.json"), result)
	}
	if options.Mode == "shadow" {
		result.State = "shadowVerified"
		if err := writePrivateJSON(filepath.Join(options.Archive, "shadow.json"), result); err != nil {
			return MigrationResult{}, err
		}
		return result, stateReceipt(options.StateRoot, "migration-shadow-"+result.ManifestHash[:16], result)
	}
	if options.Mode == "cutover" {
		var shadow MigrationResult
		data, err := os.ReadFile(filepath.Join(options.Archive, "shadow.json"))
		if err != nil || json.Unmarshal(data, &shadow) != nil || shadow.State != "shadowVerified" || shadow.ManifestHash != result.ManifestHash {
			return MigrationResult{}, api.Reject("archiveMismatch")
		}
	}
	if options.Destination == "" {
		return MigrationResult{}, api.Reject("invalidArguments")
	}
	if len(archiveManifest.Entries) > 0 {
		if err := approvedBodyDestination(options.Destination, options.ApprovedRoots); err != nil {
			return MigrationResult{}, err
		}
	}
	if err := newDestination(options.Destination, options.Source); err != nil {
		return MigrationResult{}, err
	}
	if err := copyEntries(filepath.Join(options.Archive, "files"), options.Destination, archiveManifest); err != nil {
		return MigrationResult{}, err
	}
	result.State = "rollbackStaged"
	if options.Mode == "cutover" {
		result.State = "cutoverStaged"
	}
	return result, stateReceipt(options.StateRoot, "migration-"+options.Mode+"-"+result.ManifestHash[:16], result)
}

func decodeStrictFile(path string, limit int64, destination any) error {
	if path == "" || !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return api.Reject("invalidArguments")
	}
	info, err := os.Lstat(path)
	if err != nil || info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() || info.Size() < 0 || info.Size() > limit {
		return api.Reject("invalidArguments")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return api.Reject("invalidArguments")
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(destination); err != nil {
		return api.Reject("invalidArguments")
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return api.Reject("invalidArguments")
	}
	return nil
}

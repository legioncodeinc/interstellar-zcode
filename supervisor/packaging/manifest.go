package packaging

import (
	"archive/zip"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// FileRecord is one canonical, timestamp-free payload entry.
type FileRecord struct {
	Path   string `json:"path"`
	Mode   string `json:"mode"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

// BundleManifest binds every payload file. The manifest itself is bound by ArchiveManifest.
type BundleManifest struct {
	SchemaVersion int          `json:"schemaVersion"`
	Algorithm     string       `json:"algorithm"`
	Files         []FileRecord `json:"files"`
}

// Digest returns the SHA-256 of the exact canonical manifest bytes.
func (BundleManifest) Digest(data []byte) string { return sha256Hex(data) }

// ArchiveManifest binds the ZIP bytes and unsigned bundle manifest.
type ArchiveManifest struct {
	SchemaVersion        int      `json:"schemaVersion"`
	DistributionFormat   string   `json:"distributionFormat"`
	Archive              string   `json:"archive"`
	ArchiveSHA256        string   `json:"archiveSha256"`
	Bundle               string   `json:"bundle"`
	BundleManifest       string   `json:"bundleManifest"`
	BundleManifestSHA256 string   `json:"bundleManifestSha256"`
	Version              string   `json:"version"`
	BuildNumber          int      `json:"buildNumber"`
	Architectures        []string `json:"architectures"`
}

func writeBundleManifest(app string) (BundleManifest, []byte, error) {
	files, err := inventoryBundle(app)
	if err != nil {
		return BundleManifest{}, nil, err
	}
	manifest := BundleManifest{SchemaVersion: 1, Algorithm: "sha256", Files: files}
	data, err := jsonBytes(manifest)
	if err != nil {
		return manifest, nil, err
	}
	if err := os.WriteFile(filepath.Join(app, filepath.FromSlash(ManifestPath)), data, 0o644); err != nil {
		return manifest, nil, fmt.Errorf("packaging: write bundle manifest: %w", err)
	}
	return manifest, data, nil
}

func inventoryBundle(app string) ([]FileRecord, error) {
	records := []FileRecord{}
	err := filepath.WalkDir(app, func(current string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if current == app || entry.IsDir() {
			return nil
		}
		relative, err := filepath.Rel(app, current)
		if err != nil {
			return err
		}
		relative = filepath.ToSlash(relative)
		if relative == ManifestPath {
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() || info.Size() > maxPackageFileSize {
			return fmt.Errorf("packaging: non-regular or oversized bundle entry")
		}
		if len(records) >= maxPackageFiles {
			return fmt.Errorf("packaging: too many bundle files")
		}
		hash, err := fileSHA256(current)
		if err != nil {
			return err
		}
		records = append(records, FileRecord{Path: relative, Mode: fmt.Sprintf("%04o", info.Mode().Perm()), Size: info.Size(), SHA256: hash})
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("packaging: inventory bundle: %w", err)
	}
	sort.Slice(records, func(i, j int) bool { return records[i].Path < records[j].Path })
	return records, nil
}

func writeDeterministicZIP(app, destination string) error {
	paths := []string{}
	err := filepath.WalkDir(app, func(current string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		relative, err := filepath.Rel(filepath.Dir(app), current)
		if err != nil {
			return err
		}
		relative = filepath.ToSlash(relative)
		if entry.IsDir() {
			relative += "/"
		}
		paths = append(paths, relative)
		return nil
	})
	if err != nil {
		return fmt.Errorf("packaging: archive inventory: %w", err)
	}
	sort.Strings(paths)
	file, err := os.OpenFile(destination, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		return fmt.Errorf("packaging: create archive: %w", err)
	}
	writer := zip.NewWriter(file)
	closeWithError := func(cause error) error { _ = writer.Close(); _ = file.Close(); return cause }
	for _, name := range paths {
		current := filepath.Join(filepath.Dir(app), filepath.FromSlash(name))
		info, err := os.Lstat(current)
		if err != nil {
			return closeWithError(err)
		}
		header := &zip.FileHeader{Name: name, Method: zip.Deflate}
		header.Modified = time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)
		header.SetMode(info.Mode())
		if info.IsDir() {
			header.Method = zip.Store
		}
		entry, err := writer.CreateHeader(header)
		if err != nil {
			return closeWithError(fmt.Errorf("packaging: archive header: %w", err))
		}
		if info.IsDir() {
			continue
		}
		if !info.Mode().IsRegular() {
			return closeWithError(fmt.Errorf("packaging: non-regular archive entry"))
		}
		input, err := os.Open(current)
		if err != nil {
			return closeWithError(err)
		}
		_, copyErr := io.Copy(entry, input)
		closeErr := input.Close()
		if copyErr != nil {
			return closeWithError(copyErr)
		}
		if closeErr != nil {
			return closeWithError(closeErr)
		}
	}
	if err := writer.Close(); err != nil {
		_ = file.Close()
		return fmt.Errorf("packaging: close archive: %w", err)
	}
	if err := file.Close(); err != nil {
		return fmt.Errorf("packaging: close archive: %w", err)
	}
	return nil
}

func verifyArchive(app, archivePath, manifestPath string) (ArchiveManifest, error) {
	var archiveManifest ArchiveManifest
	if err := readStrictJSON(manifestPath, &archiveManifest); err != nil {
		return archiveManifest, err
	}
	if archiveManifest.SchemaVersion != 1 || archiveManifest.DistributionFormat != "zip" ||
		archiveManifest.Archive != filepath.Base(archivePath) || archiveManifest.Bundle != filepath.Base(app) ||
		archiveManifest.BundleManifest != ManifestPath || archiveManifest.BuildNumber < 1 || len(archiveManifest.Architectures) == 0 {
		return archiveManifest, fmt.Errorf("packaging: archive identity mismatch")
	}
	hash, err := fileSHA256(archivePath)
	if err != nil || hash != archiveManifest.ArchiveSHA256 {
		return archiveManifest, fmt.Errorf("packaging: archive digest mismatch")
	}
	manifestData, err := os.ReadFile(filepath.Join(app, filepath.FromSlash(ManifestPath)))
	if err != nil || sha256Hex(manifestData) != archiveManifest.BundleManifestSHA256 {
		return archiveManifest, fmt.Errorf("packaging: bundle manifest digest mismatch")
	}
	var bundleManifest BundleManifest
	if err := readStrictJSON(filepath.Join(app, filepath.FromSlash(ManifestPath)), &bundleManifest); err != nil {
		return archiveManifest, err
	}
	expected := map[string]FileRecord{}
	for _, record := range bundleManifest.Files {
		expected[archiveManifest.Bundle+"/"+record.Path] = record
	}
	expected[archiveManifest.Bundle+"/"+ManifestPath] = FileRecord{Mode: "0644", Size: int64(len(manifestData)), SHA256: sha256Hex(manifestData)}
	reader, err := zip.OpenReader(archivePath)
	if err != nil {
		return archiveManifest, fmt.Errorf("packaging: open archive: %w", err)
	}
	defer reader.Close()
	previous := ""
	seen := 0
	for _, entry := range reader.File {
		if !validArchiveName(entry.Name) || entry.Name <= previous {
			return archiveManifest, fmt.Errorf("packaging: unsafe or unsorted archive entry")
		}
		previous = entry.Name
		if entry.Mode()&os.ModeSymlink != 0 {
			return archiveManifest, fmt.Errorf("packaging: archive symlink rejected")
		}
		if strings.HasSuffix(entry.Name, "/") {
			continue
		}
		record, ok := expected[entry.Name]
		if !ok {
			return archiveManifest, fmt.Errorf("packaging: unexpected archive file")
		}
		if entry.UncompressedSize64 != uint64(record.Size) || entry.Mode().Perm() != parseMode(record.Mode) {
			return archiveManifest, fmt.Errorf("packaging: archive metadata mismatch")
		}
		input, err := entry.Open()
		if err != nil {
			return archiveManifest, err
		}
		digest := sha256.New()
		written, copyErr := io.Copy(digest, io.LimitReader(input, record.Size+1))
		closeErr := input.Close()
		if copyErr != nil || closeErr != nil || written != record.Size || hex.EncodeToString(digest.Sum(nil)) != record.SHA256 {
			return archiveManifest, fmt.Errorf("packaging: archive content mismatch")
		}
		seen++
	}
	if seen != len(expected) {
		return archiveManifest, fmt.Errorf("packaging: archive file count mismatch")
	}
	return archiveManifest, nil
}

func validArchiveName(name string) bool {
	if name == "" || strings.HasPrefix(name, "/") || strings.Contains(name, "\\") {
		return false
	}
	clean := path.Clean(strings.TrimSuffix(name, "/"))
	return clean != "." && clean != ".." && !strings.HasPrefix(clean, "../") && clean == strings.TrimSuffix(name, "/")
}

func parseMode(mode string) os.FileMode {
	var value uint64
	if _, err := fmt.Sscanf(mode, "%04o", &value); err != nil {
		return 0
	}
	return os.FileMode(value)
}

func fileSHA256(path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", fmt.Errorf("packaging: open for digest: %w", err)
	}
	defer file.Close()
	digest := sha256.New()
	if _, err := io.Copy(digest, io.LimitReader(file, maxPackageFileSize+1)); err != nil {
		return "", fmt.Errorf("packaging: digest: %w", err)
	}
	return hex.EncodeToString(digest.Sum(nil)), nil
}

func sha256Hex(data []byte) string {
	digest := sha256.Sum256(data)
	return hex.EncodeToString(digest[:])
}

func equalStrings(left, right []string) bool {
	if len(left) != len(right) {
		return false
	}
	for index := range left {
		if left[index] != right[index] {
			return false
		}
	}
	return true
}

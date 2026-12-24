package packaging

import (
	"bytes"
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestRealRelocatedBuildAndOfflineLifecycle(t *testing.T) {
	if os.Getenv("SUPERVISOR_PACKAGE_LOCAL_INTEGRATION") != "1" {
		t.Skip("NOT_RUN: set SUPERVISOR_PACKAGE_LOCAL_INTEGRATION=1 for real local Go builds and offline packaged-binary checks")
	}
	_, currentFile, _, _ := runtime.Caller(0)
	source := filepath.Dir(filepath.Dir(currentFile))
	firstSource := copyIntegrationModule(t, source)
	secondSource := copyIntegrationModule(t, source)
	firstOut := filepath.Join(t.TempDir(), "first-real-output")
	secondOut := filepath.Join(t.TempDir(), "second-real-output")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	first, err := Build(ctx, BuildOptions{SourceDir: firstSource, OutDir: firstOut, Architecture: "current"})
	if err != nil {
		t.Fatalf("first real Build() error: %v", err)
	}
	second, err := Build(ctx, BuildOptions{SourceDir: secondSource, OutDir: secondOut, Architecture: "current"})
	if err != nil {
		t.Fatalf("second real Build() error: %v", err)
	}
	assertSameBytes(t, first.ArchivePath, second.ArchivePath)
	assertSameBytes(t, first.ArchiveManifestPath, second.ArchiveManifestPath)
	assertNoIntegrationPaths(t, first.AppPath, []string{source, firstSource, secondSource, firstOut, secondOut})
	workingDirectory, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	relativeFirstOut, err := filepath.Rel(workingDirectory, firstOut)
	if err != nil {
		t.Fatal(err)
	}
	report, err := Verify(ctx, VerifyOptions{ArtifactDir: relativeFirstOut, RuntimeChecks: true})
	if err != nil {
		t.Fatalf("real Verify() error: %v", err)
	}
	for _, id := range []string{"offline_version_startup", "offline_headless_startup", "orderly_shutdown"} {
		assertCheck(t, report, id, "PASS")
	}
	for _, id := range []string{"developer_id_signature", "notarization_and_gatekeeper", "update_install_restart_rollback", "desktop_tray_and_service"} {
		assertCheck(t, report, id, "NOT_RUN")
	}
}

func copyIntegrationModule(t *testing.T, source string) string {
	t.Helper()
	destination := filepath.Join(t.TempDir(), "real-relocated-module")
	err := filepath.WalkDir(source, func(current string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		relative, err := filepath.Rel(source, current)
		if err != nil {
			return err
		}
		if relative == "." {
			return os.MkdirAll(destination, 0o755)
		}
		if entry.IsDir() && (entry.Name() == "dist" || entry.Name() == ".git") {
			return filepath.SkipDir
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if entry.IsDir() {
			return os.MkdirAll(filepath.Join(destination, relative), 0o755)
		}
		if !info.Mode().IsRegular() || info.Size() > maxPackageFileSize {
			return fs.ErrInvalid
		}
		data, err := os.ReadFile(current)
		if err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(destination, relative), data, 0o644)
	})
	if err != nil {
		t.Fatalf("copyIntegrationModule() error: %v", err)
	}
	return destination
}

func assertNoIntegrationPaths(t *testing.T, app string, forbidden []string) {
	t.Helper()
	for _, root := range forbidden {
		if root == "" || root == "/" || !strings.HasPrefix(root, string(filepath.Separator)) {
			continue
		}
		err := filepath.WalkDir(app, func(current string, entry fs.DirEntry, walkErr error) error {
			if walkErr != nil || entry.IsDir() {
				return walkErr
			}
			data, err := os.ReadFile(current)
			if err != nil {
				return err
			}
			if bytes.Contains(data, []byte(root)) {
				return &integrationPathError{path: current}
			}
			return nil
		})
		if err != nil {
			t.Fatalf("developer path check failed: %v", err)
		}
	}
}

type integrationPathError struct{ path string }

func (err *integrationPathError) Error() string {
	return "developer path embedded in package payload: " + err.path
}

package packaging

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestBuildReproducibleAcrossSourceAndOutputPaths(t *testing.T) {
	firstSource := fixtureSource(t, 1)
	secondSource := fixtureSource(t, 1)
	firstOut := filepath.Join(t.TempDir(), "first-output")
	secondOut := filepath.Join(t.TempDir(), "second-output")
	first := buildFixture(t, firstSource, firstOut, "arm64")
	second := buildFixture(t, secondSource, secondOut, "arm64")
	assertSameBytes(t, first.ArchivePath, second.ArchivePath)
	assertSameBytes(t, first.ArchiveManifestPath, second.ArchiveManifestPath)
	assertSameBytes(t, filepath.Join(first.AppPath, filepath.FromSlash(ManifestPath)), filepath.Join(second.AppPath, filepath.FromSlash(ManifestPath)))
	report, err := Verify(context.Background(), VerifyOptions{ArtifactDir: secondOut, RuntimeChecks: false})
	if err != nil {
		t.Fatalf("Verify() error: %v", err)
	}
	assertCheck(t, report, "offline_startup_and_shutdown", "NOT_RUN")
}

func buildFixture(t *testing.T, source, out, architecture string) BuildResult {
	t.Helper()
	result, err := Build(context.Background(), BuildOptions{SourceDir: source, OutDir: out, Architecture: architecture, BuildBinary: syntheticMachOBuilder, GoVersion: "go1.test"})
	if err != nil {
		t.Fatalf("Build() error: %v", err)
	}
	return result
}

func syntheticMachOBuilder(_ context.Context, _, architecture, destination string) error {
	data := make([]byte, 32)
	binary.LittleEndian.PutUint32(data[0:4], 0xfeedfacf)
	cpu := uint32(0x0100000c)
	if architecture == "amd64" {
		cpu = 0x01000007
	}
	binary.LittleEndian.PutUint32(data[4:8], cpu)
	binary.LittleEndian.PutUint32(data[12:16], 2)
	return os.WriteFile(destination, data, 0o755)
}

func fixtureSource(t *testing.T, buildNumber int) string {
	t.Helper()
	_, currentFile, _, _ := runtime.Caller(0)
	repositoryModule := filepath.Dir(filepath.Dir(currentFile))
	root := filepath.Join(t.TempDir(), fmt.Sprintf("relocated-source-%d", buildNumber))
	for _, directory := range []string{"packaging", filepath.Join("internal", "tray", "assets")} {
		if err := os.MkdirAll(filepath.Join(root, directory), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	writeFixture(t, filepath.Join(root, "go.mod"), []byte("module fixture.example/supervisor\n\ngo 1.25\n\nrequire github.com/getlantern/systray v1.2.2\n"))
	_, err := os.Stat(filepath.Join(repositoryModule, "packaging", "release.json"))
	if err != nil {
		t.Fatal(err)
	}
	releaseData, err := os.ReadFile(filepath.Join(repositoryModule, "packaging", "release.json"))
	if err != nil {
		t.Fatal(err)
	}
	var release Release
	if err := json.Unmarshal(releaseData, &release); err != nil {
		t.Fatal(err)
	}
	release.BuildNumber = buildNumber
	canonical, err := jsonBytes(release)
	if err != nil {
		t.Fatal(err)
	}
	writeFixture(t, filepath.Join(root, "packaging", "release.json"), canonical)
	for _, name := range []string{"LICENSE.txt", "THIRD_PARTY_NOTICES.txt", "LICENSE-APACHE-2.0.txt"} {
		copyFixture(t, filepath.Join(repositoryModule, "packaging", name), filepath.Join(root, "packaging", name))
	}
	for _, name := range []string{"Interstellar.icns", "starting.png", "healthy.png", "degraded.png", "paused.png", "offline.png"} {
		copyFixture(t, filepath.Join(repositoryModule, "internal", "tray", "assets", name), filepath.Join(root, "internal", "tray", "assets", name))
	}
	return root
}

func copyFixture(t *testing.T, source, destination string) {
	t.Helper()
	data, err := os.ReadFile(source)
	if err != nil {
		t.Fatal(err)
	}
	writeFixture(t, destination, data)
}

func writeFixture(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestDittoExtractionPreservesExecutableAndManifest(t *testing.T) {
	result := buildFixture(t, fixtureSource(t, 1), filepath.Join(t.TempDir(), "out"), "amd64")
	extracted := filepath.Join(t.TempDir(), "ditto-output")
	if err := os.Mkdir(extracted, 0o755); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if output, err := exec.CommandContext(ctx, "ditto", "-x", "-k", result.ArchivePath, extracted).CombinedOutput(); err != nil {
		t.Fatalf("ditto extraction failed: %v: %s", err, output)
	}
	copyFixture(t, result.ArchiveManifestPath, filepath.Join(extracted, ArchiveManifestName))
	copyFixture(t, result.ArchivePath, filepath.Join(extracted, filepath.Base(result.ArchivePath)))
	if _, _, err := verifyArtifact(extracted); err != nil {
		t.Fatalf("ditto-extracted artifact failed verification: %v", err)
	}
	info, err := os.Stat(filepath.Join(extracted, "Interstellar Supervisor.app", "Contents", "MacOS", "interstellar-supervisor"))
	if err != nil || info.Mode().Perm() != 0o755 {
		t.Fatalf("executable mode = %v, err = %v", info.Mode().Perm(), err)
	}
}

func TestVerificationRejectsTampering(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*testing.T, BuildResult)
	}{
		{"payload_content", func(t *testing.T, result BuildResult) {
			writeFixture(t, filepath.Join(result.AppPath, "Contents", "PkgInfo"), []byte("tampered"))
		}},
		{"unexpected_payload", func(t *testing.T, result BuildResult) {
			writeFixture(t, filepath.Join(result.AppPath, "Contents", "Resources", "unexpected"), []byte("tampered"))
		}},
		{"executable_mode", func(t *testing.T, result BuildResult) {
			if err := os.Chmod(filepath.Join(result.AppPath, "Contents", "MacOS", "interstellar-supervisor"), 0o644); err != nil {
				t.Fatal(err)
			}
		}},
		{"archive_bytes", func(t *testing.T, result BuildResult) {
			file, err := os.OpenFile(result.ArchivePath, os.O_APPEND|os.O_WRONLY, 0)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := file.Write([]byte("tampered")); err != nil {
				t.Fatal(err)
			}
			if err := file.Close(); err != nil {
				t.Fatal(err)
			}
		}},
		{"archive_symlink", func(t *testing.T, result BuildResult) {
			if err := os.Symlink("/tmp", filepath.Join(result.AppPath, "Contents", "Resources", "escape")); err != nil {
				t.Fatal(err)
			}
		}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			result := buildFixture(t, fixtureSource(t, 1), filepath.Join(t.TempDir(), "out"), "arm64")
			test.mutate(t, result)
			report, err := Verify(context.Background(), VerifyOptions{ArtifactDir: filepath.Dir(result.AppPath), RuntimeChecks: false})
			if err == nil {
				t.Fatal("tampered artifact unexpectedly passed")
			}
			if report.Overall != "FAIL" || len(report.Checks) == 0 {
				t.Fatalf("unexpected failure report: %+v", report)
			}
			if !strings.Contains(report.Checks[0].Detail, "packaging:") {
				t.Fatalf("missing public failure: %+v", report.Checks[0])
			}
		})
	}
}

func TestUpdateCandidateChecksAndExternalBoundaries(t *testing.T) {
	previous := buildFixture(t, fixtureSource(t, 1), filepath.Join(t.TempDir(), "old"), "arm64")
	candidate := buildFixture(t, fixtureSource(t, 2), filepath.Join(t.TempDir(), "new"), "arm64")
	report, err := Verify(context.Background(), VerifyOptions{ArtifactDir: filepath.Dir(candidate.AppPath), PreviousArtifactDir: filepath.Dir(previous.AppPath), RuntimeChecks: false})
	if err != nil {
		t.Fatalf("Verify() error: %v", err)
	}
	if report.Overall != "LOCAL_PASS_EXTERNAL_NOT_RUN" {
		t.Fatalf("overall = %s", report.Overall)
	}
	assertCheck(t, report, "update_candidate_static", "PASS")
	for _, id := range []string{"developer_id_signature", "notarization_and_gatekeeper", "update_install_restart_rollback", "desktop_tray_and_service", "offline_startup_and_shutdown"} {
		assertCheck(t, report, id, "NOT_RUN")
	}
	if _, err := Verify(context.Background(), VerifyOptions{ArtifactDir: filepath.Dir(previous.AppPath), PreviousArtifactDir: filepath.Dir(candidate.AppPath), RuntimeChecks: false}); err == nil || !strings.Contains(err.Error(), "build number did not increase") {
		t.Fatalf("downgrade error = %v", err)
	}
}

func TestPackageMetadataContainsNoDeveloperPaths(t *testing.T) {
	source := fixtureSource(t, 1)
	out := filepath.Join(t.TempDir(), "out")
	result := buildFixture(t, source, out, "arm64")
	for _, forbidden := range []string{source, out, repositoryHomePrefix(t)} {
		if forbidden == "" || forbidden == "/" {
			continue
		}
		err := filepath.WalkDir(result.AppPath, func(path string, entry fs.DirEntry, err error) error {
			if err != nil || entry.IsDir() {
				return err
			}
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			if bytes.Contains(data, []byte(forbidden)) {
				return fmt.Errorf("developer path in %s", path)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}

func assertSameBytes(t *testing.T, first, second string) {
	t.Helper()
	firstData, err := os.ReadFile(first)
	if err != nil {
		t.Fatal(err)
	}
	secondData, err := os.ReadFile(second)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(firstData, secondData) {
		t.Fatalf("artifacts differ: %s and %s", first, second)
	}
}

func assertCheck(t *testing.T, report VerificationReport, id, status string) {
	t.Helper()
	for _, check := range report.Checks {
		if check.ID == id {
			if check.Status != status {
				t.Fatalf("check %s = %s, want %s", id, check.Status, status)
			}
			return
		}
	}
	t.Fatalf("missing check %s", id)
}

func repositoryHomePrefix(t *testing.T) string {
	t.Helper()
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	return home
}

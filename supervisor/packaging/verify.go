package packaging

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"syscall"
	"time"
)

// Check is an evidence-limited verification result.
type Check struct {
	ID            string `json:"id"`
	Status        string `json:"status"`
	EvidenceClass string `json:"evidenceClass"`
	Detail        string `json:"detail"`
}

// VerificationReport separates local fixture evidence from external release proof.
type VerificationReport struct {
	SchemaVersion int     `json:"schemaVersion"`
	Overall       string  `json:"overall"`
	Checks        []Check `json:"checks"`
}

// VerifyOptions controls verification. RuntimeChecks is false only for synthetic unit fixtures.
type VerifyOptions struct {
	ArtifactDir         string
	PreviousArtifactDir string
	RuntimeChecks       bool
}

// Verify inspects local artifacts and optionally executes the real bundled binary without activation.
func Verify(ctx context.Context, options VerifyOptions) (report VerificationReport, err error) {
	report = VerificationReport{SchemaVersion: 1, Overall: "FAIL", Checks: []Check{}}
	defer func() {
		report.Checks = append(report.Checks, externalBoundaries()...)
		if err == nil {
			report.Overall = "LOCAL_PASS_EXTERNAL_NOT_RUN"
		}
	}()
	release, current, verifyErr := verifyArtifact(options.ArtifactDir)
	if verifyErr != nil {
		report.Checks = append(report.Checks, Check{ID: "artifact_integrity", Status: "FAIL", EvidenceClass: "LOCAL_INSPECTION", Detail: publicFailure(verifyErr)})
		return report, verifyErr
	}
	report.Checks = append(report.Checks,
		Check{ID: "bundle_layout_and_manifest", Status: "PASS", EvidenceClass: "LOCAL_INSPECTION", Detail: "all payload hashes, sizes, modes, metadata, and paths match"},
		Check{ID: "archive_reproducibility_format", Status: "PASS", EvidenceClass: "LOCAL_INSPECTION", Detail: "archive digest and sorted canonical entries match"},
		Check{ID: "architecture", Status: "PASS", EvidenceClass: "LOCAL_MACHO_INSPECTION", Detail: strings.Join(current.Architectures, ",")},
	)
	app := filepath.Join(options.ArtifactDir, current.Bundle)
	if options.RuntimeChecks {
		runtimeChecks, runtimeErr := verifyOfflineLifecycle(ctx, app, release, current.Architectures)
		report.Checks = append(report.Checks, runtimeChecks...)
		if runtimeErr != nil {
			return report, runtimeErr
		}
	} else {
		report.Checks = append(report.Checks, Check{ID: "offline_startup_and_shutdown", Status: "NOT_RUN", EvidenceClass: "SYNTHETIC_FIXTURE", Detail: "synthetic Mach-O fixtures are never executed or offered as native proof"})
	}
	if options.PreviousArtifactDir != "" {
		previousRelease, previous, previousErr := verifyArtifact(options.PreviousArtifactDir)
		if previousErr != nil {
			return report, previousErr
		}
		if updateErr := verifyUpdateCandidate(previousRelease, previous, release, current); updateErr != nil {
			report.Checks = append(report.Checks, Check{ID: "update_candidate_static", Status: "FAIL", EvidenceClass: "LOCAL_INSPECTION", Detail: publicFailure(updateErr)})
			return report, updateErr
		}
		report.Checks = append(report.Checks, Check{ID: "update_candidate_static", Status: "PASS", EvidenceClass: "LOCAL_INSPECTION", Detail: "same bundle identity, newer build number, and preserved architecture coverage"})
	}
	return report, nil
}

func verifyArtifact(directory string) (Release, ArchiveManifest, error) {
	var release Release
	var sidecar ArchiveManifest
	if directory == "" {
		return release, sidecar, fmt.Errorf("packaging: artifact directory required")
	}
	if err := readStrictJSON(filepath.Join(directory, ArchiveManifestName), &sidecar); err != nil {
		return release, sidecar, err
	}
	if sidecar.Bundle == "" || sidecar.Archive == "" || filepath.Base(sidecar.Bundle) != sidecar.Bundle || filepath.Base(sidecar.Archive) != sidecar.Archive {
		return release, sidecar, fmt.Errorf("packaging: unsafe archive identity")
	}
	app := filepath.Join(directory, sidecar.Bundle)
	releasePath := filepath.Join(app, filepath.FromSlash(ReleasePath))
	if err := readStrictJSON(releasePath, &release); err != nil {
		return release, sidecar, err
	}
	canonicalRelease, err := jsonBytes(release)
	if err != nil {
		return release, sidecar, err
	}
	rawRelease, err := os.ReadFile(releasePath)
	if err != nil || !bytes.Equal(rawRelease, canonicalRelease) {
		return release, sidecar, fmt.Errorf("packaging: noncanonical release metadata")
	}
	expectedInfo, err := infoPlist(release)
	if err != nil {
		return release, sidecar, err
	}
	actualInfo, err := os.ReadFile(filepath.Join(app, "Contents", "Info.plist"))
	if err != nil || !bytes.Equal(actualInfo, expectedInfo) {
		return release, sidecar, fmt.Errorf("packaging: Info.plist mismatch")
	}
	var metadata BuildMetadata
	if err := readStrictJSON(filepath.Join(app, filepath.FromSlash(MetadataPath)), &metadata); err != nil {
		return release, sidecar, err
	}
	if metadata.SchemaVersion != 1 || metadata.Target != "darwin" || len(metadata.Architectures) == 0 {
		return release, sidecar, fmt.Errorf("packaging: build metadata mismatch")
	}
	observed, err := executableArchitectures(filepath.Join(app, "Contents", "MacOS", release.ExecutableName))
	if err != nil || !equalStrings(observed, metadata.Architectures) {
		return release, sidecar, fmt.Errorf("packaging: executable architecture mismatch")
	}
	manifestData, err := os.ReadFile(filepath.Join(app, filepath.FromSlash(ManifestPath)))
	if err != nil {
		return release, sidecar, err
	}
	var bundleManifest BundleManifest
	if err := readStrictJSON(filepath.Join(app, filepath.FromSlash(ManifestPath)), &bundleManifest); err != nil {
		return release, sidecar, err
	}
	if bundleManifest.SchemaVersion != 1 || bundleManifest.Algorithm != "sha256" || sha256Hex(manifestData) != sidecar.BundleManifestSHA256 {
		return release, sidecar, fmt.Errorf("packaging: bundle manifest mismatch")
	}
	actualFiles, err := inventoryBundle(app)
	if err != nil || !reflect.DeepEqual(actualFiles, bundleManifest.Files) {
		return release, sidecar, fmt.Errorf("packaging: bundle content or mode mismatch")
	}
	archiveManifest, err := verifyArchive(app, filepath.Join(directory, sidecar.Archive), filepath.Join(directory, ArchiveManifestName))
	if err != nil {
		return release, sidecar, err
	}
	if archiveManifest.Version != release.Version || archiveManifest.BuildNumber != release.BuildNumber || !equalStrings(archiveManifest.Architectures, observed) {
		return release, sidecar, fmt.Errorf("packaging: release and archive metadata mismatch")
	}
	return release, archiveManifest, nil
}

func verifyUpdateCandidate(previousRelease Release, previous ArchiveManifest, candidateRelease Release, candidate ArchiveManifest) error {
	if previousRelease.BundleIdentifier != candidateRelease.BundleIdentifier {
		return fmt.Errorf("packaging: update bundle identity changed")
	}
	if candidateRelease.BuildNumber <= previousRelease.BuildNumber || candidate.BuildNumber <= previous.BuildNumber {
		return fmt.Errorf("packaging: update build number did not increase")
	}
	coverage := map[string]bool{}
	for _, architecture := range candidate.Architectures {
		coverage[architecture] = true
	}
	for _, architecture := range previous.Architectures {
		if !coverage[architecture] {
			return fmt.Errorf("packaging: update dropped architecture")
		}
	}
	return nil
}

func externalBoundaries() []Check {
	return []Check{
		{ID: "developer_id_signature", Status: "NOT_RUN", EvidenceClass: "EXTERNAL_RELEASE_PROOF_REQUIRED", Detail: "no credentials accessed and no codesign or identity validation invoked; linker ad hoc signatures are not distribution proof"},
		{ID: "notarization_and_gatekeeper", Status: "NOT_RUN", EvidenceClass: "EXTERNAL_RELEASE_PROOF_REQUIRED", Detail: "no notarization service, spctl, or stapler invocation occurred"},
		{ID: "update_install_restart_rollback", Status: "NOT_RUN", EvidenceClass: "PACKAGED_TARGET_REQUIRED", Detail: "no installation, replacement, service activation, persisted-state migration, or rollback was performed"},
		{ID: "desktop_tray_and_service", Status: "NOT_RUN", EvidenceClass: "NATIVE_DESKTOP_REQUIRED", Detail: "headless local lifecycle checks do not prove tray presentation, launchd, or Desktop integration"},
	}
}

func verifyOfflineLifecycle(ctx context.Context, app string, release Release, architectures []string) ([]Check, error) {
	app, err := filepath.Abs(app)
	if err != nil {
		return nil, fmt.Errorf("packaging: resolve artifact path: %w", err)
	}
	hostSupported := false
	for _, architecture := range architectures {
		if architecture == runtime.GOARCH {
			hostSupported = true
		}
	}
	if !hostSupported {
		return []Check{{ID: "offline_startup_and_shutdown", Status: "NOT_RUN", EvidenceClass: "LOCAL_PACKAGE", Detail: "package has no slice executable on this host architecture"}}, nil
	}
	binary := filepath.Join(app, "Contents", "MacOS", release.ExecutableName)
	if _, err := exec.LookPath("sandbox-exec"); err != nil {
		return nil, fmt.Errorf("packaging: sandbox-exec required for offline proof")
	}
	workspace, err := os.MkdirTemp("/tmp", "supv-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(workspace)
	profile := "(version 1)(allow default)(deny network-outbound (remote ip))(deny network-inbound (local ip))"
	versionCtx, cancelVersion := context.WithTimeout(ctx, 10*time.Second)
	defer cancelVersion()
	versionCommand := exec.CommandContext(versionCtx, "sandbox-exec", "-p", profile, binary, "version")
	versionCommand.Env = append(os.Environ(), "HOME="+workspace, "TMPDIR="+workspace)
	output, err := versionCommand.CombinedOutput()
	if err != nil || strings.TrimSpace(string(output)) != release.Version {
		return nil, fmt.Errorf("packaging: offline version startup failed: %s", boundedText(output))
	}
	stateRoot := filepath.Join(workspace, "state")
	configPath := filepath.Join(workspace, "no-user-config.json")
	runCtx, cancelRun := context.WithTimeout(ctx, 20*time.Second)
	defer cancelRun()
	command := exec.CommandContext(runCtx, "sandbox-exec", "-p", profile, binary, "run", "--foreground", "--state-root", stateRoot, "--config", configPath)
	command.Dir = workspace
	command.Env = append(os.Environ(), "HOME="+workspace, "TMPDIR="+workspace)
	var processOutput limitedBuffer
	command.Stdout = &processOutput
	command.Stderr = &processOutput
	if err := command.Start(); err != nil {
		return nil, fmt.Errorf("packaging: offline core start failed: %w", err)
	}
	waitResult := make(chan error, 1)
	go func() { waitResult <- command.Wait() }()
	socket := filepath.Join(stateRoot, "control", "supervisor.sock")
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	started := false
	for !started {
		select {
		case waitErr := <-waitResult:
			return nil, fmt.Errorf("packaging: offline core exited before readiness: %v: %s", waitErr, processOutput.String())
		case <-runCtx.Done():
			_ = command.Process.Kill()
			<-waitResult
			return nil, fmt.Errorf("packaging: offline core readiness timeout")
		case <-ticker.C:
			if info, statErr := os.Lstat(socket); statErr == nil && info.Mode()&os.ModeSocket != 0 {
				started = true
			}
		}
	}
	if err := command.Process.Signal(syscall.SIGTERM); err != nil {
		_ = command.Process.Kill()
		<-waitResult
		return nil, fmt.Errorf("packaging: shutdown signal failed")
	}
	shutdownTimer := time.NewTimer(8 * time.Second)
	defer shutdownTimer.Stop()
	select {
	case waitErr := <-waitResult:
		if waitErr != nil {
			return nil, fmt.Errorf("packaging: offline shutdown failed: %v: %s", waitErr, processOutput.String())
		}
	case <-shutdownTimer.C:
		_ = command.Process.Kill()
		<-waitResult
		return nil, fmt.Errorf("packaging: offline shutdown timeout")
	}
	return []Check{
		{ID: "offline_version_startup", Status: "PASS", EvidenceClass: "LOCAL_PACKAGED_BINARY", Detail: "version command passed with network denied by sandbox-exec"},
		{ID: "offline_headless_startup", Status: "PASS", EvidenceClass: "LOCAL_PACKAGED_BINARY", Detail: "fresh empty state reached local IPC readiness with lifecycle disabled and network denied"},
		{ID: "orderly_shutdown", Status: "PASS", EvidenceClass: "LOCAL_PACKAGED_BINARY", Detail: "SIGTERM exited zero within eight seconds without service registration"},
	}, nil
}

type limitedBuffer struct{ data []byte }

func (buffer *limitedBuffer) Write(data []byte) (int, error) {
	original := len(data)
	remaining := 4096 - len(buffer.data)
	if remaining > 0 {
		if len(data) > remaining {
			data = data[:remaining]
		}
		buffer.data = append(buffer.data, data...)
	}
	return original, nil
}
func (buffer *limitedBuffer) String() string { return boundedText(buffer.data) }
func publicFailure(err error) string {
	text := err.Error()
	if len(text) > 512 {
		text = text[:512]
	}
	return strings.NewReplacer("\n", " ", "\r", " ", os.TempDir(), "<temp>").Replace(text)
}

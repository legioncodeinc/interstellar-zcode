package nativeprotocol

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestMain(m *testing.M) {
	if os.Getenv("INTERSTELLAR_FAKE_APP_SERVER") == "1" {
		os.Exit(runFakeAppServer())
	}
	os.Exit(m.Run())
}

func runFakeAppServer() int {
	for _, name := range []string{"NODE_OPTIONS", "NODE_PATH", "NODE_REPL_EXTERNAL_MODULE", "NODE_COMPILE_CACHE", "DYLD_INSERT_LIBRARIES", "DYLD_LIBRARY_PATH", "DYLD_FRAMEWORK_PATH", "DYLD_FALLBACK_LIBRARY_PATH", "DYLD_FALLBACK_FRAMEWORK_PATH", "DYLD_VERSIONED_LIBRARY_PATH", "DYLD_VERSIONED_FRAMEWORK_PATH", "DYLD_IMAGE_SUFFIX", "LD_PRELOAD", "LD_LIBRARY_PATH"} {
		if os.Getenv(name) != "" {
			return 90
		}
	}
	if len(os.Args) == 7 {
		if filepath.Base(os.Args[1]) != "zcode.cjs" {
			return 2
		}
		os.Args = append(os.Args[:1], os.Args[2:]...)
	}
	if len(os.Args) != 6 || os.Args[1] != "app-server" || os.Args[2] != "--cwd" || os.Args[3] == "" || os.Args[4] != "--surface" || os.Args[5] != "desktop" {
		return 2
	}
	codec, err := newCodec(os.Stdin, os.Stdout, DefaultMaxFrameBytes)
	if err != nil {
		return 2
	}
	capabilities, err := codec.readMessage()
	if err != nil || capabilities.method != "runtime/capabilities" {
		return 2
	}
	if err := codec.writeMessage(map[string]any{"id": capabilities.id, "result": map[string]bool{
		"sessionLifecycleWorkspace": true, "sessionWorkspaceRouting": true,
	}}); err != nil {
		return 2
	}
	state, err := codec.readMessage()
	if err != nil || state.method != "session/lifecycle/getState" {
		return 2
	}
	if err := codec.writeMessage(map[string]any{"id": state.id, "result": map[string]any{
		"sessionId": "sess_test", "state": "ready", "generation": 1, "revision": 1, "lastError": nil,
	}}); err != nil {
		return 2
	}
	for {
		_, err := codec.readMessage()
		if errors.Is(err, io.EOF) {
			return 0
		}
		if err != nil {
			return 2
		}
	}
}

func approvedTestPackage(t *testing.T) (string, string, *PackageApproval, PackageProvenance) {
	t.Helper()
	source, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(source)
	if err != nil {
		t.Fatal(err)
	}
	packageRoot := filepath.Join(t.TempDir(), "package")
	if err := os.Mkdir(packageRoot, 0o700); err != nil {
		t.Fatal(err)
	}
	packageRoot, err = filepath.EvalSymlinks(packageRoot)
	if err != nil {
		t.Fatal(err)
	}
	executable := filepath.Join(packageRoot, "zcode")
	if err := os.WriteFile(executable, data, 0o700); err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(data)
	provenance := PackageProvenance{
		SchemaVersion: 1, Distribution: "fixture-distribution", PackagePath: packageRoot,
		Version: "0.18.4", SigningIdentity: "fixture-signer", SigningEvidence: "platform-codesign",
		ExecutableSHA256:     hex.EncodeToString(digest[:]),
		RequiredCapabilities: []string{"sessionLifecycleWorkspace", "sessionWorkspaceRouting"},
	}
	encoded, err := json.Marshal(provenance)
	if err != nil {
		t.Fatal(err)
	}
	metadata := executable + ".supervisor-package.json"
	if err := os.WriteFile(metadata, encoded, 0o600); err != nil {
		t.Fatal(err)
	}
	approval := &PackageApproval{
		AllowedDistributions: []string{provenance.Distribution}, AllowedPackagePaths: []string{packageRoot},
		AllowedSigningIdentities: []string{provenance.SigningIdentity}, AllowedVersions: []string{provenance.Version},
		AllowedCapabilities:     []string{"sessionLifecycleWorkspace", "sessionWorkspaceRouting"},
		AllowedExecutableSHA256: []string{provenance.ExecutableSHA256},
		signingVerifier:         func(_, _ string) (string, error) { return "fixture-signer", nil },
	}
	return executable, metadata, approval, provenance
}

func TestConnectFixedArgvAndOwnedChildShutdown(t *testing.T) {
	executable, metadata, approval, _ := approvedTestPackage(t)
	t.Setenv("INTERSTELLAR_FAKE_APP_SERVER", "1")
	workspace := t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	connection, err := Connect(ctx, ConnectConfig{
		ExecutablePath:      executable,
		PackageMetadataPath: metadata,
		PackageApproval:     approval,
		Workspace:           WorkspaceBinding{WorkspacePath: workspace, WorkspaceKey: "ws1_0123456789abcdef0123"},
		Generation:          9,
	})
	if err != nil {
		t.Fatal(err)
	}
	if connection.Generation() != 9 || connection.Workspace().WorkspaceKey != "ws1_0123456789abcdef0123" {
		t.Fatal("connection fence or Workspace binding changed")
	}
	if connection.PackageVersion() != "0.18.4" {
		t.Fatalf("package version = %q", connection.PackageVersion())
	}
	if err := connection.CheckGeneration(8); errorCode(err) != "staleGeneration" {
		t.Fatalf("stale generation error = %v", err)
	}
	state, err := connection.LifecycleState(ctx, "sess_test")
	if err != nil || state.State != "ready" {
		t.Fatalf("child lifecycle state failed: %#v, %v", state, err)
	}
	closeCtx, closeCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer closeCancel()
	started := time.Now()
	if err := connection.Close(closeCtx); err != nil {
		t.Fatal(err)
	}
	if elapsed := time.Since(started); elapsed > 5*time.Second {
		t.Fatalf("owned child shutdown took %v", elapsed)
	}
}

func TestApprovedExecutableRejectsAlteredPackageMetadata(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*PackageProvenance)
	}{
		{"signing identity", func(p *PackageProvenance) { p.SigningIdentity = "other" }},
		{"version", func(p *PackageProvenance) { p.Version = "0.18.3" }},
		{"distribution", func(p *PackageProvenance) { p.Distribution = "other" }},
		{"bundle path", func(p *PackageProvenance) { p.PackagePath = "/" }},
		{"capabilities", func(p *PackageProvenance) { p.RequiredCapabilities = nil }},
		{"signature claim", func(p *PackageProvenance) { p.SigningEvidence = "verified" }},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			executable, metadata, approval, provenance := approvedTestPackage(t)
			test.mutate(&provenance)
			encoded, err := json.Marshal(provenance)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(metadata, encoded, 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := approvedExecutable(executable, metadata, approval); errorCode(err) != CodeInvalidInput {
				t.Fatalf("altered package accepted: %v", err)
			}
		})
	}
	t.Run("executable bytes", func(t *testing.T) {
		executable, metadata, approval, _ := approvedTestPackage(t)
		file, err := os.OpenFile(executable, os.O_APPEND|os.O_WRONLY, 0)
		if err != nil {
			t.Fatal(err)
		}
		_, err = file.Write([]byte("tampered"))
		closeErr := file.Close()
		if err != nil {
			t.Fatal(err)
		}
		if closeErr != nil {
			t.Fatal(closeErr)
		}
		if _, err := approvedExecutable(executable, metadata, approval); errorCode(err) != CodeInvalidInput {
			t.Fatalf("altered executable accepted: %v", err)
		}
	})
}

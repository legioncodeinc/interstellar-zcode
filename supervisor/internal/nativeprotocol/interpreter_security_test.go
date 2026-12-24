package nativeprotocol

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func approvedTestScriptPackage(t *testing.T) (string, string, *PackageApproval, PackageProvenance) {
	t.Helper()
	source, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	interpreterBytes, err := os.ReadFile(source)
	if err != nil {
		t.Fatal(err)
	}
	packageRoot := filepath.Join(t.TempDir(), "Fixture.app")
	if err := os.Mkdir(packageRoot, 0o700); err != nil {
		t.Fatal(err)
	}
	packageRoot, err = filepath.EvalSymlinks(packageRoot)
	if err != nil {
		t.Fatal(err)
	}
	interpreter := filepath.Join(packageRoot, "node")
	if err := os.WriteFile(interpreter, interpreterBytes, 0o700); err != nil {
		t.Fatal(err)
	}
	entrypoint := filepath.Join(packageRoot, "zcode.cjs")
	entrypointBytes := []byte("#!/usr/bin/env node\n// synthetic app-server entrypoint\n")
	if err := os.WriteFile(entrypoint, entrypointBytes, 0o700); err != nil {
		t.Fatal(err)
	}
	entrypointDigest := sha256.Sum256(entrypointBytes)
	interpreterDigest := sha256.Sum256(interpreterBytes)
	provenance := PackageProvenance{
		SchemaVersion: 1, Distribution: "fixture-distribution", PackagePath: packageRoot,
		Version: "0.18.4", SigningIdentity: "fixture-signer", SigningEvidence: "platform-codesign",
		ExecutableSHA256:     hex.EncodeToString(entrypointDigest[:]),
		InterpreterPath:      interpreter,
		InterpreterSHA256:    hex.EncodeToString(interpreterDigest[:]),
		RequiredCapabilities: []string{"sessionLifecycleWorkspace", "sessionWorkspaceRouting"},
	}
	encoded, err := json.Marshal(provenance)
	if err != nil {
		t.Fatal(err)
	}
	metadata := entrypoint + ".supervisor-package.json"
	if err := os.WriteFile(metadata, encoded, 0o600); err != nil {
		t.Fatal(err)
	}
	approval := &PackageApproval{
		AllowedDistributions: []string{provenance.Distribution}, AllowedPackagePaths: []string{packageRoot},
		AllowedSigningIdentities: []string{provenance.SigningIdentity}, AllowedVersions: []string{provenance.Version},
		AllowedCapabilities:      []string{"sessionLifecycleWorkspace", "sessionWorkspaceRouting"},
		AllowedExecutableSHA256:  []string{provenance.ExecutableSHA256},
		AllowedInterpreterPaths:  []string{interpreter},
		AllowedInterpreterSHA256: []string{provenance.InterpreterSHA256},
		signingVerifier:          func(_, _ string) (string, error) { return "fixture-signer", nil },
	}
	return entrypoint, metadata, approval, provenance
}

func TestDesktopBuiltinProviderRequiresBundleResource(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	resource := filepath.Join(root, "Contents", "Resources", "config", "provider", "zcode-builtin.json")
	if _, err := desktopBuiltinProvider(root); err == nil {
		t.Fatal("missing resource accepted")
	}
	if err := os.MkdirAll(filepath.Dir(resource), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(resource, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := desktopBuiltinProvider(root); err != nil || got != resource {
		t.Fatalf("bundle resource = %q, %v", got, err)
	}
	other := t.TempDir()
	if err := os.Symlink(filepath.Join(root, "Contents"), filepath.Join(other, "Contents")); err != nil {
		t.Fatal(err)
	}
	if _, err := desktopBuiltinProvider(other); err == nil {
		t.Fatal("redirected resource accepted")
	}
}

func TestScriptConnectionUsesApprovedInterpreterAndSanitizedEnvironment(t *testing.T) {
	entrypoint, metadata, approval, _ := approvedTestScriptPackage(t)
	counterfeitRoot := t.TempDir()
	counterfeitMarker := filepath.Join(counterfeitRoot, "counterfeit-executed")
	counterfeit := filepath.Join(counterfeitRoot, "node")
	counterfeitBytes := []byte("#!/bin/sh\nprintf executed > \"$COUNTERFEIT_MARKER\"\n")
	if err := os.WriteFile(counterfeit, counterfeitBytes, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("COUNTERFEIT_MARKER", counterfeitMarker)
	t.Setenv("PATH", counterfeitRoot+string(os.PathListSeparator)+os.Getenv("PATH"))
	if selected, err := exec.LookPath("node"); err != nil || selected != counterfeit {
		t.Fatalf("counterfeit PATH precondition = %q, %v", selected, err)
	}
	for _, name := range []string{"NODE_OPTIONS", "NODE_PATH", "NODE_REPL_EXTERNAL_MODULE", "NODE_COMPILE_CACHE", "DYLD_INSERT_LIBRARIES", "DYLD_LIBRARY_PATH", "DYLD_FRAMEWORK_PATH", "DYLD_FALLBACK_LIBRARY_PATH", "DYLD_FALLBACK_FRAMEWORK_PATH", "DYLD_VERSIONED_LIBRARY_PATH", "DYLD_VERSIONED_FRAMEWORK_PATH", "DYLD_IMAGE_SUFFIX", "LD_PRELOAD", "LD_LIBRARY_PATH"} {
		t.Setenv(name, "counterfeit-startup-override")
	}
	t.Setenv("INTERSTELLAR_FAKE_APP_SERVER", "1")
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	connection, err := Connect(ctx, ConnectConfig{
		ExecutablePath:      entrypoint,
		PackageMetadataPath: metadata,
		PackageApproval:     approval,
		Workspace:           WorkspaceBinding{WorkspacePath: t.TempDir(), WorkspaceKey: "host-fixture"},
		Generation:          1,
	})
	if err != nil {
		t.Fatal(err)
	}
	closeCtx, closeCancel := context.WithTimeout(context.Background(), closeTimeout)
	defer closeCancel()
	if err := connection.Close(closeCtx); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(counterfeitMarker); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("counterfeit node executed or marker check failed: %v", err)
	}
}

func TestApprovedScriptInterpreterRejectsUnapprovedChanges(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*PackageProvenance, *PackageApproval)
	}{
		{"missing path", func(p *PackageProvenance, _ *PackageApproval) { p.InterpreterPath = "" }},
		{"missing hash", func(p *PackageProvenance, _ *PackageApproval) { p.InterpreterSHA256 = "" }},
		{"parent path policy", func(p *PackageProvenance, a *PackageApproval) {
			a.AllowedInterpreterPaths = []string{filepath.Dir(p.InterpreterPath)}
		}},
		{"wrong hash policy", func(_ *PackageProvenance, a *PackageApproval) {
			a.AllowedInterpreterSHA256 = []string{"0"}
		}},
		{"native interpreter claim", func(p *PackageProvenance, _ *PackageApproval) { p.InterpreterSHA256 = "0" }},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			entrypoint, metadata, approval, provenance := approvedTestScriptPackage(t)
			test.mutate(&provenance, approval)
			encoded, err := json.Marshal(provenance)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(metadata, encoded, 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := approvedExecutable(entrypoint, metadata, approval); errorCode(err) != CodeInvalidInput {
				t.Fatalf("unapproved interpreter accepted: %v", err)
			}
		})
	}
	t.Run("altered interpreter bytes", func(t *testing.T) {
		entrypoint, metadata, approval, provenance := approvedTestScriptPackage(t)
		file, err := os.OpenFile(provenance.InterpreterPath, os.O_APPEND|os.O_WRONLY, 0)
		if err != nil {
			t.Fatal(err)
		}
		_, writeErr := file.Write([]byte("tampered"))
		closeErr := file.Close()
		if writeErr != nil || closeErr != nil {
			t.Fatal("interpreter fixture mutation failed")
		}
		if _, err := approvedExecutable(entrypoint, metadata, approval); errorCode(err) != CodeInvalidInput {
			t.Fatalf("altered interpreter accepted: %v", err)
		}
	})
}

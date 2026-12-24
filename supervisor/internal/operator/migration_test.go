package operator

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/legioncodeinc/interstellar-supervisor/internal/api"
)

func TestMigrationWorkflowPreviewAndAdversarialInputs(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	source := filepath.Join(root, "legacy")
	if err := os.Mkdir(source, 0o700); err != nil {
		t.Fatal(err)
	}
	original := []byte("router and mailbox fixture\n")
	if err := os.WriteFile(filepath.Join(source, "router.json"), original, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(source, ".DS_Store"), []byte("ignored"), 0o600); err != nil {
		t.Fatal(err)
	}
	archive := filepath.Join(root, "archive")
	stateRoot := filepath.Join(root, "state")
	preview, err := RunMigration(MigrationOptions{Mode: "check", Source: source, Destination: filepath.Join(root, "not-written")})
	if err != nil || preview.Applied || preview.FileCount != 1 {
		t.Fatalf("unexpected dry-run result: %#v, %v", preview, err)
	}
	if _, err := os.Stat(filepath.Join(root, "not-written")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("check wrote destination: %v", err)
	}
	archived, err := RunMigration(MigrationOptions{Mode: "archive", Source: source, Destination: archive, ApprovedRoots: []string{root}, Apply: true})
	if err != nil || archived.State != "archived" {
		t.Fatalf("archive failed: %#v, %v", archived, err)
	}
	if _, err := RunMigration(MigrationOptions{Mode: "archive", Source: source, Destination: archive, ApprovedRoots: []string{root}, Apply: true}); api.ErrorCode(err) != "destinationConflict" {
		t.Fatalf("reused destination error = %v", err)
	}
	if err := os.WriteFile(filepath.Join(source, "router.json"), []byte("changed"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := RunMigration(MigrationOptions{Mode: "shadow", Source: source, Archive: archive, StateRoot: stateRoot, ApprovedRoots: []string{root}, Apply: true}); api.ErrorCode(err) != "archiveMismatch" {
		t.Fatalf("mutated source error = %v", err)
	}
	if err := os.WriteFile(filepath.Join(source, "router.json"), original, 0o600); err != nil {
		t.Fatal(err)
	}
	shadow, err := RunMigration(MigrationOptions{Mode: "shadow", Source: source, Archive: archive, StateRoot: stateRoot, ApprovedRoots: []string{root}, Apply: true})
	if err != nil || shadow.State != "shadowVerified" {
		t.Fatalf("shadow failed: %#v, %v", shadow, err)
	}
	cutover := filepath.Join(root, "cutover")
	if _, err := RunMigration(MigrationOptions{Mode: "cutover", Source: source, Archive: archive, Destination: cutover, StateRoot: stateRoot, ApprovedRoots: []string{root}, Apply: true}); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(filepath.Join(cutover, "router.json")); err != nil || string(data) != string(original) {
		t.Fatalf("cutover content = %q, %v", data, err)
	}
	rollback := filepath.Join(root, "rollback")
	if _, err := RunMigration(MigrationOptions{Mode: "rollback", Archive: archive, Destination: rollback, StateRoot: stateRoot, ApprovedRoots: []string{root}, Apply: true}); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(filepath.Join(source, "router.json")); err != nil || string(data) != string(original) {
		t.Fatalf("legacy source changed = %q, %v", data, err)
	}
	if err := os.Symlink(filepath.Join(source, "router.json"), filepath.Join(source, "linked.json")); err != nil {
		t.Fatal(err)
	}
	if _, err := RunMigration(MigrationOptions{Mode: "check", Source: source}); api.ErrorCode(err) != "archiveMismatch" {
		t.Fatalf("source symlink error = %v", err)
	}
}

func TestMigrationRejectsTraversalManifest(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	source := filepath.Join(root, "source")
	if err := os.Mkdir(source, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(source, "item.json"), []byte("source"), 0o600); err != nil {
		t.Fatal(err)
	}
	archive := filepath.Join(root, "archive")
	if _, err := RunMigration(MigrationOptions{Mode: "archive", Source: source, Destination: archive, ApprovedRoots: []string{root}, Apply: true}); err != nil {
		t.Fatal(err)
	}
	manifestPath := filepath.Join(archive, "manifest.json")
	data, err := os.ReadFile(manifestPath)
	if err != nil {
		t.Fatal(err)
	}
	var manifest Manifest
	if err := json.Unmarshal(data, &manifest); err != nil {
		t.Fatal(err)
	}
	manifest.Entries[0].Path = "../escape.json"
	manifest.ManifestHash = hashEntries(manifest.Entries)
	data, _ = json.Marshal(manifest)
	if err := os.WriteFile(manifestPath, data, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := RunMigration(MigrationOptions{Mode: "rollback", Archive: archive, Destination: filepath.Join(root, "new"), StateRoot: filepath.Join(root, "state"), ApprovedRoots: []string{root}, Apply: true}); err == nil {
		t.Fatal("traversal manifest was accepted")
	}
	if _, err := os.Stat(filepath.Join(root, "escape.json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("traversal wrote outside destination: %v", err)
	}
}

func TestResolutionReceiptIdentityAndTamperFences(t *testing.T) {
	receipt := ResolutionReceipt{SchemaVersion: 1, Resolution: "unresolved", Operation: "resolve-delivery", ReceiptID: "receipt_local", MessageID: "msg_local", WorkspaceKey: "ws1_0123456789abcdef0123", NativeGeneration: 2, NativeRevision: 5}
	canonical := receipt
	canonical.ReceiptHash = ""
	encoded, _ := json.Marshal(receipt)
	digest := sha256.Sum256(encoded)
	receipt.ReceiptHash = hex.EncodeToString(digest[:])
	if !validResolution(receipt) {
		t.Fatal("well-formed local receipt rejected")
	}
	for name, mutate := range map[string]func(*ResolutionReceipt){
		"workspace": func(r *ResolutionReceipt) { r.WorkspaceKey = "ws1_1123456789abcdef0123" },
		"message":   func(r *ResolutionReceipt) { r.MessageID = "receipt_local" },
		"hash":      func(r *ResolutionReceipt) { r.ReceiptHash = "00" },
		"outcome":   func(r *ResolutionReceipt) { r.Resolution = "forced-success" },
	} {
		t.Run(name, func(t *testing.T) {
			candidate := receipt
			mutate(&candidate)
			if validResolution(candidate) {
				t.Fatal("tampered receipt accepted")
			}
		})
	}
}

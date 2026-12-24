package nativeprotocol

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestLiveRepositoryRegistration reuses the newest exact host session in an
// explicitly selected real repository and performs one bounded setup admission.
func TestLiveRepositoryRegistration(t *testing.T) {
	workspace := os.Getenv("SUPERVISOR_LIVE_REPOSITORY_WORKSPACE")
	approvalRoot := os.Getenv("SUPERVISOR_PACKAGE_APPROVAL_ROOT")
	if workspace == "" || approvalRoot == "" || os.Getenv("SUPERVISOR_LIVE_SETUP_BINARY") == "" || os.Getenv("SUPERVISOR_LIVE_SETUP_STATE_ROOT") == "" {
		t.Skip("explicit real repository registration inputs not supplied")
	}
	workspace, err := filepath.EvalSymlinks(workspace)
	if err != nil || !filepath.IsAbs(workspace) || filepath.Clean(workspace) != workspace {
		t.Fatal("repository registration workspace is not canonical")
	}
	approvalRoot, err = filepath.EvalSymlinks(approvalRoot)
	if err != nil || !filepath.IsAbs(approvalRoot) || filepath.Clean(approvalRoot) != approvalRoot {
		t.Fatal("repository package approval root is not canonical")
	}
	var provenance PackageProvenance
	packageData, err := os.ReadFile(filepath.Join(approvalRoot, "zcode-package.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := decodeStrict(packageData, &provenance); err != nil {
		t.Fatal(err)
	}
	approval, err := LoadPackageApproval(filepath.Join(approvalRoot, "approval.json"))
	if err != nil {
		t.Fatal(err)
	}
	config := ConnectConfig{
		ExecutablePath:      filepath.Join(provenance.PackagePath, "Contents", "Resources", "glm", "zcode.cjs"),
		PackageMetadataPath: filepath.Join(approvalRoot, "zcode-package.json"),
		PackageApproval:     approval,
		Generation:          1,
		Workspace:           WorkspaceBinding{WorkspacePath: workspace, WorkspaceKey: "repository-discovery"},
		MaxFrameBytes:       8 << 20,
		RuntimePreferences:  RuntimePreferences{NativeSearchEnhancementsEnabled: false},
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	connection, err := Connect(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	raw, _, err := connection.call(ctx, "session/list", struct {
		Limit int `json:"limit"`
	}{Limit: 200}, metadataReadTimeout)
	closeCtx, closeCancel := context.WithTimeout(context.Background(), closeTimeout)
	closeErr := connection.Close(closeCtx)
	closeCancel()
	if err != nil || closeErr != nil {
		t.Fatal("native repository session discovery failed")
	}
	var envelope struct {
		Sessions []wireSession `json:"sessions"`
	}
	if bytes.HasPrefix(bytes.TrimSpace(raw), []byte("[")) {
		err = decodeStrict(raw, &envelope.Sessions)
	} else {
		err = decodeStrict(raw, &envelope)
	}
	if err != nil {
		t.Fatal("native repository session list is invalid")
	}
	var selected wireSession
	workspaceCandidates := 0
	var newestCreatedAt int64
	ambiguousNewest := false
	seenSessions := make(map[string]struct{})
	for _, session := range envelope.Sessions {
		canonical, pathErr := filepath.EvalSymlinks(session.Workspace.WorkspacePath)
		if pathErr != nil || canonical != workspace {
			continue
		}
		workspaceCandidates++
		if session.SessionID == "" || session.Workspace.WorkspaceKey == "" || validateSessionID(session.SessionID) != nil {
			t.Fatal("native repository session identity is invalid")
		}
		if session.CreatedAt <= 0 || session.UpdatedAt <= 0 {
			t.Fatal("native repository session ordering is invalid")
		}
		if _, duplicate := seenSessions[session.SessionID]; duplicate {
			t.Fatal("duplicate native repository session identity")
		}
		seenSessions[session.SessionID] = struct{}{}
		switch {
		case workspaceCandidates == 1 || session.CreatedAt > newestCreatedAt:
			selected = session
			newestCreatedAt = session.CreatedAt
			ambiguousNewest = false
		case session.CreatedAt == newestCreatedAt:
			ambiguousNewest = true
		}
	}
	selected = wireSession{}
	syntheticCandidates := 0
	for _, session := range envelope.Sessions {
		canonical, pathErr := filepath.EvalSymlinks(session.Workspace.WorkspacePath)
		if pathErr != nil || canonical != workspace || session.Title != "Desktop supervisor probe test" {
			continue
		}
		syntheticCandidates++
		selected = session
	}
	if workspaceCandidates == 0 || ambiguousNewest || syntheticCandidates != 1 || selected.SessionID == "" {
		t.Fatal("real repository does not have one exact synthetic verification session")
	}
	fmt.Printf("LIVE_REPOSITORY_SESSION_DISCOVERY=exact_synthetic_title=true,workspace_candidates=%d\n", workspaceCandidates)
	config.Workspace = WorkspaceBinding{WorkspacePath: workspace, WorkspaceKey: selected.Workspace.WorkspaceKey}
	runLiveSetupApply(t, ctx, config, workspace, selected.Workspace.WorkspaceKey, selected.SessionID, workspaceCandidates)
}

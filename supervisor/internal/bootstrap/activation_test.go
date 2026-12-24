package bootstrap

import (
	"context"
	"testing"
	"time"

	"github.com/legioncodeinc/interstellar-supervisor/internal/store"
	"github.com/legioncodeinc/interstellar-supervisor/internal/workspace"
)

func TestActivationRecordAndVerify(t *testing.T) {
	state, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	workspacePath := t.TempDir()
	binding, err := workspace.NewBindingForIdentity(workspace.CanonicalIdentity{Kind: "workspace-path", WorkspacePath: workspacePath, SourceServerID: "test"}, workspacePath, "host", "test", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	binding.Enabled = true
	binding.InteractiveCompatible = true
	binding.ConnectionGeneration = 1
	if err := state.WriteJSON("projects/"+binding.WorkspaceKey+"/binding.json", binding); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	record := HostRecord{SchemaVersion: 1, WorkspaceKey: binding.WorkspaceKey, SessionID: "sess_test", Role: "TARS", ClaimGeneration: 1, CWD: binding.Workspace.WorkspacePath, WorkspacePathHash: binding.WorkspacePathHash, ObservedAt: now}
	if err := Record(state, binding.WorkspaceKey)(context.Background(), record); err != nil {
		t.Fatal(err)
	}
	evidence := workspace.ClaimEvidence{WorkspaceKey: binding.WorkspaceKey, SessionID: "sess_test", Role: "TARS", ClaimGeneration: 1, ConnectionGeneration: 1, ObservedAt: now.Add(time.Second), HookVerified: true}
	if err := Verify(state, binding.WorkspaceKey)(context.Background(), evidence); err != nil {
		t.Fatal(err)
	}
	evidence.SessionID = "sess_other"
	if err := Verify(state, binding.WorkspaceKey)(context.Background(), evidence); err == nil {
		t.Fatal("mismatched host session was accepted")
	}
}

func TestActivationRecordRejectsWrongWorkspace(t *testing.T) {
	state, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	workspacePath := t.TempDir()
	binding, err := workspace.NewBindingForIdentity(workspace.CanonicalIdentity{Kind: "workspace-path", WorkspacePath: workspacePath, SourceServerID: "test"}, workspacePath, "host", "test", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err := state.WriteJSON("projects/"+binding.WorkspaceKey+"/binding.json", binding); err != nil {
		t.Fatal(err)
	}
	record := HostRecord{SchemaVersion: 1, WorkspaceKey: binding.WorkspaceKey, SessionID: "sess_test", Role: "TARS", ClaimGeneration: 1, CWD: t.TempDir(), WorkspacePathHash: binding.WorkspacePathHash, ObservedAt: time.Now()}
	if err := Record(state, binding.WorkspaceKey)(context.Background(), record); err == nil {
		t.Fatal("wrong host cwd was accepted")
	}
}

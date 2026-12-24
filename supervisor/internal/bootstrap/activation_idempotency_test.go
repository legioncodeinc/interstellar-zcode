package bootstrap

import (
	"context"
	"testing"
	"time"

	"github.com/legioncodeinc/interstellar-supervisor/internal/store"
	"github.com/legioncodeinc/interstellar-supervisor/internal/workspace"
)

func TestActivationAcceptsReconciliationOfExistingClaim(t *testing.T) {
	state, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	path := t.TempDir()
	binding, err := workspace.NewBindingForIdentity(workspace.CanonicalIdentity{Kind: "workspace-path", WorkspacePath: path, SourceServerID: "test"}, path, "host", "test", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	binding.Enabled = true
	binding.InteractiveCompatible = true
	binding.ConnectionGeneration = 1
	if err := state.WriteJSON("projects/"+binding.WorkspaceKey+"/binding.json", binding); err != nil {
		t.Fatal(err)
	}
	record := HostRecord{SchemaVersion: 1, WorkspaceKey: binding.WorkspaceKey, SessionID: "sess_existing", Role: "TARS", ClaimGeneration: 1, CWD: binding.Workspace.WorkspacePath, WorkspacePathHash: binding.WorkspacePathHash, ObservedAt: time.Now().UTC()}
	roster := workspace.Roster{SchemaVersion: 1, WorkspaceKey: binding.WorkspaceKey, Generation: 1, Claims: []workspace.Claim{{Role: "TARS", SessionID: record.SessionID, State: "owned", ClaimGeneration: 1}}}
	if err := state.WriteJSON("projects/"+binding.WorkspaceKey+"/roster.json", roster); err != nil {
		t.Fatal(err)
	}
	if err := Record(state, binding.WorkspaceKey)(context.Background(), record); err != nil {
		t.Fatal(err)
	}
	evidence := workspace.ClaimEvidence{WorkspaceKey: binding.WorkspaceKey, SessionID: record.SessionID, Role: record.Role, ClaimGeneration: 1, ConnectionGeneration: 1, ObservedAt: time.Now().Add(time.Millisecond), HookVerified: true}
	if err := Verify(state, binding.WorkspaceKey)(context.Background(), evidence); err != nil {
		t.Fatal(err)
	}
}

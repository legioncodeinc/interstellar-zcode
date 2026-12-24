package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/legioncodeinc/interstellar-supervisor/internal/api"
	"github.com/legioncodeinc/interstellar-supervisor/internal/setup"
	"github.com/legioncodeinc/interstellar-supervisor/internal/store"
	"github.com/legioncodeinc/interstellar-supervisor/internal/workspace"
)

func TestSetupPreviewFailureAndSuccessReceipts(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	stateRoot := filepath.Join(root, "new-state")
	baseArgs := []string{"--state-root", stateRoot, "--workspace", root, "--host-workspace-key", "host-fixture", "--display-name", "Fixture", "--zcode-command", "/fake/not-executed", "--session-id", "sess_setup_fixture", "--role", "TARS", "--zcode-version", "operator-claim-is-ignored", "--capabilities", "sessionLifecycleWorkspace=true,sessionWorkspaceRouting=true", "--recovery-evidence", "pass", "--desktop-evidence", "pass", "--history-evidence", "pass", "--interactive-compatible", "--history-proven", "--intentional-turns", "2"}
	setupVerificationHostFactory = func(setupOptions) setup.VerificationHost { return &honestSetupHost{} }
	if err := RunSetup(baseArgs); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(stateRoot); !os.IsNotExist(err) {
		t.Fatalf("preview created state: %v", err)
	}

	setupVerificationHostFactory = func(setupOptions) setup.VerificationHost { return &honestSetupHost{historyFails: true} }
	failedArgs := append([]string{}, baseArgs...)
	failedArgs = append(failedArgs, "--apply")
	if err := RunSetup(failedArgs); api.ErrorCode(err) != "workspaceVerificationRequired" {
		t.Fatalf("failure code = %v", err)
	}
	state, err := store.Open(stateRoot)
	if err != nil {
		t.Fatal(err)
	}
	identity, _ := workspace.NewCanonicalIdentity(workspace.IdentityInput{SourceServerID: nativeSourceServer, WorkspacePath: root})
	key, _ := workspace.DeriveWorkspaceKey(identity)
	var binding workspace.Binding
	if err := state.ReadJSON("projects/"+key+"/binding.json", &binding); err != nil || binding.Enabled {
		t.Fatalf("failed setup binding = %#v, %v", binding, err)
	}
	var receipt seedReceipt
	if err := state.ReadJSON("projects/"+key+"/receipts/seed.json", &receipt); err != nil {
		t.Fatal(err)
	}
	if receipt.FailureCode != "workspaceVerificationRequired" || receipt.Checks[4].State != "fail" || receipt.Checks[5].State != "NOT_RUN" || receipt.LiveVerification != "NOT_RUN" {
		t.Fatalf("failed receipt = %#v", receipt)
	}

	setupVerificationHostFactory = func(setupOptions) setup.VerificationHost { return &honestSetupHost{} }
	if err := RunSetup(failedArgs); err != nil {
		t.Fatal(err)
	}
	if err := state.ReadJSON("projects/"+key+"/binding.json", &binding); err != nil || !binding.Enabled || !binding.InteractiveCompatible {
		t.Fatalf("enabled binding = %#v, %v", binding, err)
	}
	if err := state.ReadJSON("projects/"+key+"/receipts/seed.json", &receipt); err != nil {
		t.Fatal(err)
	}
	if receipt.FailureCode != "" || receipt.ProtocolVersion != 1 || receipt.ZCodeVersion != "fixture-1" || receipt.NativeRecovery != "pass" || receipt.DesktopAttachment != "pass" || receipt.BidirectionalHistory != "pass" || receipt.IntentionalTestTurns != 2 || receipt.EvidenceSource != "nativeHostVerified" || receipt.LiveVerification != "VERIFIED" {
		t.Fatalf("unexpected success receipt: %#v", receipt)
	}
}

func TestSetupRegistersDisabledWorkspaceWithoutInteractiveEvidence(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	stateRoot := filepath.Join(root, "new-state")
	setupVerificationHostFactory = func(setupOptions) setup.VerificationHost { return &readOnlySetupHost{} }
	args := []string{"--state-root", stateRoot, "--workspace", root, "--host-workspace-key", "host-fixture", "--display-name", "Fixture", "--zcode-command", "/fake/not-executed", "--session-id", "sess_setup_fixture", "--role", "TARS", "--apply"}
	if err := RunSetup(args); err != nil {
		t.Fatal(err)
	}
	state, err := store.Open(stateRoot)
	if err != nil {
		t.Fatal(err)
	}
	identity, _ := workspace.NewCanonicalIdentity(workspace.IdentityInput{SourceServerID: nativeSourceServer, WorkspacePath: root})
	key, _ := workspace.DeriveWorkspaceKey(identity)
	var binding workspace.Binding
	if err := state.ReadJSON("projects/"+key+"/binding.json", &binding); err != nil || binding.Enabled || binding.InteractiveCompatible {
		t.Fatalf("disabled setup binding = %#v, %v", binding, err)
	}
	var receipt seedReceipt
	if err := state.ReadJSON("projects/"+key+"/receipts/seed.json", &receipt); err != nil {
		t.Fatal(err)
	}
	if receipt.FailureCode != "" || receipt.BidirectionalHistory != "NOT_RUN" || receipt.IntentionalTestTurns != 0 || receipt.EvidenceSource != "nativeHostVerified" || receipt.LiveVerification != "NATIVE_VERIFIED_INTERACTIVE_NOT_RUN" || receipt.Checks[4].State != "NOT_RUN" || receipt.Checks[4].Code != "intentionalTurnsNotRequested" || receipt.Checks[5].State != "pass" {
		t.Fatalf("disabled setup receipt = %#v", receipt)
	}
}

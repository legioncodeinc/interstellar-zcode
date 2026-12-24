package main

import (
	"path/filepath"
	"testing"

	"github.com/legioncodeinc/interstellar-supervisor/internal/nativeprotocol"
	"github.com/legioncodeinc/interstellar-supervisor/internal/setup"
	"github.com/legioncodeinc/interstellar-supervisor/internal/store"
	"github.com/legioncodeinc/interstellar-supervisor/internal/workspace"
)

func TestZeroTurnSetupDemotesEnabledBindingBeforeReconfiguration(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	stateRoot := filepath.Join(root, "new-state")
	previousFactory := setupVerificationHostFactory
	t.Cleanup(func() { setupVerificationHostFactory = previousFactory })
	baseArgs := []string{
		"--state-root", stateRoot,
		"--workspace", root,
		"--host-workspace-key", "host-fixture",
		"--display-name", "Fixture",
		"--session-id", "sess_setup_fixture",
		"--role", "TARS",
		"--apply",
	}
	setupVerificationHostFactory = func(setupOptions) setup.VerificationHost { return &honestSetupHost{} }
	initialArgs := append(append([]string{}, baseArgs...),
		"--zcode-command", "/fake/initial-host",
		"--package-approval", "/fake/initial-approval.json",
		"--package-metadata", "/fake/initial-package.json",
		"--model-provider", "fixture-initial-provider",
		"--model-id", "fixture-initial-model",
		"--intentional-turns", "1",
	)
	if err := RunSetup(initialArgs); err != nil {
		t.Fatal(err)
	}

	setupVerificationHostFactory = func(setupOptions) setup.VerificationHost { return &readOnlySetupHost{} }
	reconfiguredArgs := append(append([]string{}, baseArgs...),
		"--zcode-command", "/fake/reconfigured-host",
		"--package-approval", "/fake/reconfigured-approval.json",
		"--package-metadata", "/fake/reconfigured-package.json",
		"--model-provider", "fixture-reconfigured-provider",
		"--model-id", "fixture-reconfigured-model",
	)
	if err := RunSetup(reconfiguredArgs); err != nil {
		t.Fatal(err)
	}

	state, err := store.Open(stateRoot)
	if err != nil {
		t.Fatal(err)
	}
	identity, _ := workspace.NewCanonicalIdentity(workspace.IdentityInput{SourceServerID: nativeSourceServer, WorkspacePath: root})
	key, _ := workspace.DeriveWorkspaceKey(identity)
	var binding workspace.Binding
	if err := state.ReadJSON("projects/"+key+"/binding.json", &binding); err != nil {
		t.Fatal(err)
	}
	if binding.Enabled || binding.InteractiveCompatible {
		t.Fatalf("reconfiguration retained interactive authority: %#v", binding)
	}
	var durable durableHostPackage
	if err := state.ReadJSON("projects/"+key+"/host.json", &durable); err != nil {
		t.Fatal(err)
	}
	if durable.ExecutablePath != "/fake/reconfigured-host" {
		t.Fatalf("host reconfiguration was not persisted after demotion: %#v", durable)
	}
	var selection nativeprotocol.ModelSelection
	if err := state.ReadJSON("projects/"+key+"/model.json", &selection); err != nil {
		t.Fatal(err)
	}
	if selection.ProviderID != "fixture-reconfigured-provider" || selection.ModelID != "fixture-reconfigured-model" {
		t.Fatalf("model reconfiguration was not persisted after demotion: %#v", selection)
	}
	var receipt seedReceipt
	if err := state.ReadJSON("projects/"+key+"/receipts/seed.json", &receipt); err != nil {
		t.Fatal(err)
	}
	if receipt.IntentionalTestTurns != 0 || receipt.BidirectionalHistory != "NOT_RUN" || receipt.LiveVerification != "NATIVE_VERIFIED_INTERACTIVE_NOT_RUN" {
		t.Fatalf("reconfigured receipt = %#v", receipt)
	}
}

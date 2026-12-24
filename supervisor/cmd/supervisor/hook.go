package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/legioncodeinc/interstellar-supervisor/internal/api"
	"github.com/legioncodeinc/interstellar-supervisor/internal/auth"
	"github.com/legioncodeinc/interstellar-supervisor/internal/bootstrap"
	"github.com/legioncodeinc/interstellar-supervisor/internal/clientauth"
	"github.com/legioncodeinc/interstellar-supervisor/internal/setup"
	"github.com/legioncodeinc/interstellar-supervisor/internal/workspace"
)

type hookInput struct {
	SessionID string `json:"session_id"`
	CWD       string `json:"cwd"`
}

func decodeHookInput(reader io.Reader) (hookInput, error) {
	var input hookInput
	data, err := io.ReadAll(io.LimitReader(reader, 4097))
	if err != nil || len(data) > 4096 {
		return input, api.Reject("invalidProtocolEnvelope")
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&input); err != nil || input.SessionID == "" || input.CWD == "" {
		return hookInput{}, api.Reject("invalidProtocolEnvelope")
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return hookInput{}, api.Reject("invalidProtocolEnvelope")
	}
	return input, nil
}

func RunHook(args []string) error {
	if len(args) == 0 || args[0] != "SessionStart" && args[0] != "UserPromptSubmit" {
		return api.Reject("invalidArguments")
	}
	flags := newFlagSet("hook " + args[0])
	var stateRoot, identitiesRoot, identityPath string
	flags.StringVar(&stateRoot, "state-root", "", "private supervisor state root")
	flags.StringVar(&identitiesRoot, "identities-root", "", "private principal identity root")
	flags.StringVar(&identityPath, "identity", "", "operator test identity override")
	flags.StringVar(&identityPath, "identity-path", "", "operator test identity override")
	if err := flags.Parse(args[1:]); err != nil || flags.NArg() != 0 {
		return api.Reject("invalidArguments")
	}
	input, err := decodeHookInput(os.Stdin)
	if err != nil {
		return err
	}
	workspaceKey := os.Getenv("INTERSTELLAR_WORKSPACE_KEY")
	if setup.ValidateWorkspaceKey(workspaceKey) != nil {
		return api.Reject("workspaceScopeRejected")
	}
	selectedSession := os.Getenv("ZCODE_SESSION_ID")
	if identityPath == "" && (selectedSession == "" || selectedSession != input.SessionID) {
		return api.Reject("principalProofRequired")
	}
	workspacePath, err := canonicalWorkspace(input.CWD)
	if err != nil {
		return api.Reject("workspaceScopeRejected")
	}
	if stateRoot == "" {
		stateRoot, err = defaultStateRoot()
		if err != nil {
			return err
		}
	}
	state, manager, err := openWorkspaceManager(stateRoot)
	if err != nil {
		return err
	}
	binding, err := manager.Binding(workspaceKey)
	if err != nil || !binding.Enabled || !binding.InteractiveCompatible || binding.ConnectionGeneration == 0 {
		return api.Reject("workspaceVerificationRequired")
	}
	if binding.Workspace.WorkspacePath != workspacePath {
		return api.Reject("workspaceScopeRejected")
	}
	actor, err := manager.Workspace(workspaceKey)
	if err != nil {
		return err
	}
	roster := actor.Roster()
	claimGeneration := roster.Generation + 1
	for _, claim := range roster.Claims {
		if claim.SessionID == input.SessionID && (claim.State == "owned" || claim.State == "starting") {
			claimGeneration = claim.ClaimGeneration
			break
		}
	}
	var identity clientauth.IdentityFile
	var privateKey []byte
	if identityPath != "" {
		identity, privateKey, err = clientauth.LoadIdentity(identityPath)
	} else {
		identity, privateKey, err = clientauth.LoadIdentityForSession(identitiesRootOrDefault(identitiesRoot), workspaceKey, selectedSession)
	}
	if err != nil {
		return err
	}
	if identity.WorkspaceKey != workspaceKey || identity.SessionID != input.SessionID || identity.Role != auth.RoleTARS && identity.Role != auth.RoleCOOP ||
		identity.Role == auth.RoleTARS && identity.PrincipalGeneration != 1 {
		return api.Reject("principalProofRejected")
	}
	if identity.Role == auth.RoleCOOP {
		if _, err := bootstrap.DelegationForIdentity(state, identity.Identity); err != nil {
			return err
		}
	}
	now := time.Now().UTC()
	if err := bootstrap.Record(state, workspaceKey)(context.Background(), bootstrap.HostRecord{
		SchemaVersion: 1, WorkspaceKey: workspaceKey, SessionID: input.SessionID,
		Role: string(identity.Role), ClaimGeneration: claimGeneration, CWD: workspacePath,
		WorkspacePathHash: workspace.HashString(workspacePath), ObservedAt: now,
	}); err != nil {
		return err
	}
	backend, err := newDelegateDispatcher(state.Root())
	if err != nil {
		return err
	}
	signer := clientauth.NewSigner(backend, identity.Identity, privateKey)
	params, _ := json.Marshal(map[string]any{
		"sessionId": input.SessionID, "role": identity.Role, "claimGeneration": claimGeneration,
	})
	_, err = signer.Dispatch(context.Background(), api.Request{
		ProtocolVersion: api.ProtocolVersion, WorkspaceKey: workspaceKey,
		Method: "role_claim", RPCID: json.RawMessage("1"), Params: params,
	})
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(os.Stdout, "{}")
	return err
}

func identitiesRootOrDefault(root string) string {
	if root != "" {
		return filepath.Clean(root)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, "Library", "Application Support", "Interstellar", "identities")
}

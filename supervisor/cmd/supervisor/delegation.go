package main

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"time"

	"github.com/legioncodeinc/interstellar-supervisor/internal/api"
	"github.com/legioncodeinc/interstellar-supervisor/internal/auth"
	"github.com/legioncodeinc/interstellar-supervisor/internal/bootstrap"
	"github.com/legioncodeinc/interstellar-supervisor/internal/clientauth"
	"github.com/legioncodeinc/interstellar-supervisor/internal/ipc"
)

var newDelegateDispatcher = func(stateRoot string) (clientauth.Dispatcher, error) {
	generation, err := ipc.CurrentGeneration(stateRoot)
	if err != nil {
		return nil, err
	}
	return &ipc.Client{Root: stateRoot, Generation: generation}, nil
}

func RunDelegate(args []string) error {
	if len(args) > 0 && args[0] == "delegate" {
		args = args[1:]
	}
	flags := newFlagSet("identity delegate")
	var stateRoot, requestPath, parentProof, zcodeCommand, workspaceInput, hostWorkspaceKey string
	flags.StringVar(&stateRoot, "state-root", "", "private supervisor state root")
	flags.StringVar(&requestPath, "request", "", "delegation request JSON")
	flags.StringVar(&parentProof, "parent-proof", "", "parent private identity file")
	flags.StringVar(&zcodeCommand, "zcode-command", "", "ZCode executable")
	flags.StringVar(&workspaceInput, "workspace", "", "canonical host workspace")
	flags.StringVar(&hostWorkspaceKey, "host-workspace-key", "", "native workspace key")
	if err := flags.Parse(args); err != nil || flags.NArg() != 0 || stateRoot == "" || requestPath == "" || parentProof == "" || zcodeCommand == "" {
		return api.Reject("invalidArguments")
	}
	var supplied bootstrap.DelegationRequest
	data, err := readJSONFile(requestPath, &supplied)
	if err != nil {
		return err
	}
	request, canonical, err := bootstrap.ParseDelegationRequest(data)
	if err != nil {
		return err
	}
	identity, privateKey, err := clientauth.LoadIdentity(parentProof)
	if err != nil {
		return err
	}
	parentPrincipalID, err := auth.PrincipalID(identity.Identity)
	if err != nil || identity.Role != auth.RoleTARS && identity.Role != auth.RoleBRAND || identity.Role != request.Parent.Role || identity.WorkspaceKey != request.WorkspaceKey ||
		identity.SessionID != request.Parent.SessionID || parentPrincipalID != request.Parent.PrincipalID {
		return api.RejectDetail("delegationRejected", "parent identity does not match request")
	}
	workspacePath, err := canonicalWorkspace(workspaceInput)
	if err != nil {
		return err
	}
	state, manager, err := openWorkspaceManager(stateRoot)
	if err != nil {
		return err
	}
	binding, err := manager.Binding(request.WorkspaceKey)
	if err != nil || !binding.Enabled || !binding.InteractiveCompatible || binding.Workspace.WorkspacePath != workspacePath || binding.Workspace.WorkspaceKey != hostWorkspaceKey {
		return api.Reject("workspaceScopeRejected")
	}
	if _, err := bootstrap.CheckDelegation(state, request); err != nil {
		return api.RejectDetail("delegationRejected", err.Error())
	}
	backend, err := newDelegateDispatcher(state.Root())
	if err != nil {
		return err
	}
	resultJSON, err := dispatchDelegation(context.Background(), backend, identity.Identity, privateKey, canonical)
	if err != nil {
		return err
	}
	var result bootstrap.DelegationResult
	if err := json.Unmarshal(resultJSON, &result); err != nil || result != bootstrap.PendingDelegationResult(request) {
		return api.Reject("delegationRejected")
	}
	if err := bootstrap.RecordDelegationRuntimeAcceptance(state, request); err != nil {
		return api.Reject("delegationRejected")
	}
	if _, _, err := bootstrap.SaveDelegation(state, request); err != nil {
		return err
	}
	return printPublicJSON(result)
}
func dispatchDelegation(ctx context.Context, backend clientauth.Dispatcher, identity auth.Identity, privateKey ed25519.PrivateKey, canonical []byte) (json.RawMessage, error) {
	challengeParams, _ := json.Marshal(map[string]string{"keyId": identity.KeyID})
	challengeJSON, err := backend.Dispatch(ctx, api.Request{
		ProtocolVersion: api.ProtocolVersion, WorkspaceKey: identity.WorkspaceKey,
		Method: "connection_start", Params: challengeParams,
	})
	if err != nil {
		return nil, err
	}
	var challenge auth.ConnectionChallenge
	if err := json.Unmarshal(challengeJSON, &challenge); err != nil || challenge.ConnectionID == "" || challenge.ProofAlgorithm != auth.Algorithm {
		return nil, api.Reject("principalProofRejected")
	}
	nonce := make([]byte, 32)
	if _, err := rand.Read(nonce); err != nil {
		return nil, api.Reject("principalProofRejected")
	}
	clientNonce := base64.RawURLEncoding.EncodeToString(nonce)
	connectionProof := auth.ConnectionProof{
		ConnectionID: challenge.ConnectionID, ClientNonce: clientNonce,
		WorkspaceKey: identity.WorkspaceKey, SessionID: identity.SessionID,
		Role: identity.Role, PrincipalGeneration: identity.PrincipalGeneration,
		KeyID: identity.KeyID, ProofAlgorithm: auth.Algorithm,
	}
	serverNonce, err := delegationNonce(challenge.ServerNonce)
	if err != nil {
		return nil, err
	}
	connectionProof.Signature, err = auth.SignConnectionProof(privateKey, connectionProof, serverNonce)
	if err != nil {
		return nil, err
	}
	proofJSON, _ := json.Marshal(connectionProof)
	acceptedJSON, err := backend.Dispatch(ctx, api.Request{
		ProtocolVersion: api.ProtocolVersion, WorkspaceKey: identity.WorkspaceKey,
		Method: "connection_proof", Params: proofJSON,
	})
	if err != nil {
		return nil, err
	}
	var accepted auth.ConnectionProofResult
	if err := json.Unmarshal(acceptedJSON, &accepted); err != nil || !accepted.OK ||
		accepted.ConnectionID != challenge.ConnectionID || accepted.PrincipalGeneration != identity.PrincipalGeneration ||
		accepted.ProofGeneration == 0 || accepted.PrincipalState != auth.PrincipalStarting && accepted.PrincipalState != auth.PrincipalOwned && accepted.PrincipalState != auth.PrincipalReady {
		return nil, api.RejectDetail("delegationRejected", "parent proof state is not owned")
	}
	request, _, err := bootstrap.ParseDelegationRequest(canonical)
	if err != nil {
		return nil, err
	}
	message := auth.RequestProofMessage{
		SchemaVersion: auth.SchemaVersion, Method: bootstrap.DelegationMethod,
		RequestID: auth.OperationRPCID(request.DelegationID), ConnectionID: challenge.ConnectionID,
		RequestSequence: 1, ProofGeneration: accepted.ProofGeneration,
		ClientNonce: clientNonce, TimestampMS: time.Now().UnixMilli(),
		Identity: identity, Params: canonical,
	}
	proof, err := auth.SignToolProof(privateKey, message)
	if err != nil {
		return nil, err
	}
	var envelope map[string]json.RawMessage
	if err := json.Unmarshal(canonical, &envelope); err != nil {
		return nil, api.Reject("delegationRejected")
	}
	envelope["proof"], _ = json.Marshal(proof)
	params, err := json.Marshal(envelope)
	if err != nil {
		return nil, api.Reject("delegationRejected")
	}
	rpcID, _ := json.Marshal(request.DelegationID)
	return backend.Dispatch(ctx, api.Request{
		ProtocolVersion: api.ProtocolVersion, WorkspaceKey: identity.WorkspaceKey,
		Method: bootstrap.DelegationMethod, RPCID: rpcID, Params: params,
	})
}

func delegationNonce(value string) ([]byte, error) {
	decoded, err := base64.URLEncoding.DecodeString(value)
	if err == nil && len(decoded) == 32 {
		return decoded, nil
	}
	decoded, err = base64.RawURLEncoding.DecodeString(value)
	if err != nil || len(decoded) != 32 {
		return nil, api.Reject("principalProofRejected")
	}
	return decoded, nil
}

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"time"

	"github.com/legioncodeinc/interstellar-supervisor/internal/api"
	"github.com/legioncodeinc/interstellar-supervisor/internal/auth"
	"github.com/legioncodeinc/interstellar-supervisor/internal/bootstrap"
	"github.com/legioncodeinc/interstellar-supervisor/internal/ipc"
	"github.com/legioncodeinc/interstellar-supervisor/internal/nativeprotocol"
	supervisorRuntime "github.com/legioncodeinc/interstellar-supervisor/internal/runtime"
	"github.com/legioncodeinc/interstellar-supervisor/internal/setup"
	"github.com/legioncodeinc/interstellar-supervisor/internal/store"
	"github.com/legioncodeinc/interstellar-supervisor/internal/workspace"
)

import supervisorOperator "github.com/legioncodeinc/interstellar-supervisor/internal/operator"

const nativeSourceServer = "zcode-desktop"

var setupVerificationHostFactory = func(options setupOptions) setup.VerificationHost {
	return newNativeSetupVerificationHost(options, nil)
}

type setupOptions struct {
	stateRoot, workspace, hostWorkspaceKey, projectID, displayName string
	zcodeCommand, sessionID, role                                  string
	packageApprovalPath, packageMetadataPath                       string
	modelProvider, modelID, reasoningLevel                         string
	interactiveCompatible, historyProven, apply                    bool
	registerMCP, launchAgent, enableLifecycle                      bool
	protocolVersion, intentionalTurns                              int
	zcodeVersion, capabilities, recoveryEvidence                   string
	desktopEvidence, historyEvidence                               string
}

func newFlagSet(name string) *flag.FlagSet {
	flags := flag.NewFlagSet(name, flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	return flags
}

func openWorkspaceManager(stateRoot string) (*store.Store, *workspace.Manager, error) {
	state, err := store.Open(stateRoot)
	if err != nil {
		return nil, nil, api.Reject("storageRejected")
	}
	manager, err := workspace.NewManager(state, workspace.NewMemoryCounter(), workspace.DefaultLimits())
	if err != nil {
		return nil, nil, api.Reject("invalidConfiguration")
	}
	return state, manager, nil
}

func canonicalWorkspace(path string) (string, error) {
	if path == "" || !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return "", api.Reject("invalidArguments")
	}
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", api.Reject("invalidArguments")
	}
	info, err := os.Stat(resolved)
	if err != nil || !info.IsDir() {
		return "", api.Reject("invalidArguments")
	}
	return filepath.Clean(resolved), nil
}

type setupCheck struct {
	Name  string `json:"name"`
	State string `json:"state"`
	Code  string `json:"code"`
}

type seedReceipt struct {
	SchemaVersion        int             `json:"schemaVersion"`
	WorkspaceKey         string          `json:"workspaceKey"`
	ProtocolVersion      int             `json:"protocolVersion"`
	ZCodeVersion         string          `json:"zcodeVersion"`
	RequiredCapabilities map[string]bool `json:"requiredCapabilities"`
	NativeRecovery       string          `json:"nativeRecovery"`
	DesktopAttachment    string          `json:"desktopAttachment"`
	BidirectionalHistory string          `json:"bidirectionalHistory"`
	IntentionalTestTurns int             `json:"intentionalTestTurns"`
	RegisteredMCP        bool            `json:"registeredMCP"`
	RegisteredService    bool            `json:"registeredService"`
	LifecycleEnabled     bool            `json:"lifecycleEnabled"`
	EvidenceSource       string          `json:"evidenceSource"`
	LiveVerification     string          `json:"liveVerification"`
	Checks               []setupCheck    `json:"checks"`
	FailureCode          string          `json:"failureCode"`
	CreatedAt            string          `json:"createdAt"`
}

func setupEvidence(options *setupOptions) ([]setupCheck, map[string]bool, string) {
	return verifySetup(options, setupVerificationHostFactory(*options))
}
func verifySetup(options *setupOptions, host setup.VerificationHost) ([]setupCheck, map[string]bool, string) {
	verificationContext, cancelVerification := context.WithTimeout(context.Background(), 75*time.Second)
	defer cancelVerification()
	verified, err := setup.Verify(verificationContext, host)
	if err != nil {
		return []setupCheck{{Name: "protocol", State: "fail", Code: "verificationHostRequired"}}, verified.Capabilities, "verificationHostRequired"
	}
	checks := make([]setupCheck, 0, len(verified.Checks))
	for _, check := range verified.Checks {
		checks = append(checks, setupCheck{Name: check.Name, State: check.State, Code: check.Code})
	}
	options.protocolVersion, options.zcodeVersion = verified.Protocol, verified.ZCodeVersion
	if verified.FailureCode == "" {
		options.recoveryEvidence, options.desktopEvidence = "pass", "pass"
		options.interactiveCompatible, options.historyProven = verified.InteractiveCompatible, verified.InteractiveCompatible
		if verified.InteractiveCompatible {
			options.historyEvidence = "pass"
		} else {
			options.historyEvidence = "NOT_RUN"
		}
	}
	return checks, verified.Capabilities, verified.FailureCode
}

func RunSetup(args []string) error { return runSetup(args, nil) }
func runSetup(args []string, live *nativeSetupVerificationHost) error {
	flags := newFlagSet("setup")
	var options setupOptions
	flags.StringVar(&options.stateRoot, "state-root", "", "private supervisor state root")
	flags.StringVar(&options.workspace, "workspace", "", "canonical host workspace")
	flags.StringVar(&options.hostWorkspaceKey, "host-workspace-key", "", "native workspace key")
	flags.StringVar(&options.projectID, "project-id", "", "desktop project identifier")
	flags.StringVar(&options.displayName, "display-name", "", "workspace display name")
	flags.StringVar(&options.zcodeCommand, "zcode-command", "", "approved ZCode executable")
	flags.StringVar(&options.packageApprovalPath, "package-approval", "", "explicit package approval JSON")
	flags.StringVar(&options.packageMetadataPath, "package-metadata", "", "explicit package provenance JSON")
	flags.StringVar(&options.sessionID, "session-id", "", "native session identifier")
	flags.StringVar(&options.role, "role", "", "crew role")
	flags.StringVar(&options.modelProvider, "model-provider", "", "model provider")
	flags.StringVar(&options.modelID, "model-id", "", "model identifier")
	flags.StringVar(&options.reasoningLevel, "reasoning-level", "", "reasoning level")
	flags.BoolVar(&options.interactiveCompatible, "interactive-compatible", false, "operator verified interactive compatibility")
	flags.BoolVar(&options.historyProven, "history-proven", false, "operator verified bidirectional history")
	flags.BoolVar(&options.apply, "apply", false, "apply verified setup")
	flags.BoolVar(&options.registerMCP, "register-mcp", false, "update project MCP and hook registration")
	flags.BoolVar(&options.launchAgent, "launch-agent", false, "write the user launch agent without activation")
	flags.BoolVar(&options.enableLifecycle, "enable-lifecycle", false, "record separate lifecycle enable choice")
	flags.IntVar(&options.protocolVersion, "protocol-version", 1, "observed native protocol version")
	flags.IntVar(&options.intentionalTurns, "intentional-turns", 0, "operator-authorized test turn count")
	flags.StringVar(&options.zcodeVersion, "zcode-version", "", "observed ZCode version")
	flags.StringVar(&options.capabilities, "capabilities", "", "required capability booleans")
	flags.StringVar(&options.recoveryEvidence, "recovery-evidence", "NOT_RUN", "recorded native recovery evidence")
	flags.StringVar(&options.desktopEvidence, "desktop-evidence", "NOT_RUN", "recorded Desktop attachment evidence")
	flags.StringVar(&options.historyEvidence, "history-evidence", "NOT_RUN", "recorded bidirectional history evidence")
	if err := flags.Parse(args); err != nil || flags.NArg() != 0 || options.stateRoot == "" || options.zcodeCommand == "" || options.sessionID == "" || options.intentionalTurns < 0 || options.intentionalTurns > maxNativeSetupIntentionalTurns || (options.packageApprovalPath == "") != (options.packageMetadataPath == "") {
		return api.Reject("invalidArguments")
	}
	if options.role != "TARS" {
		return api.Reject("invalidArguments")
	}
	workspacePath, err := canonicalWorkspace(options.workspace)
	if err != nil {
		return err
	}
	identity := workspace.IdentityInput{SourceServerID: nativeSourceServer}
	if options.projectID != "" {
		identity.ProjectID = options.projectID
	} else {
		identity.WorkspacePath = workspacePath
	}
	canonical, err := workspace.NewCanonicalIdentity(identity)
	if err != nil {
		return err
	}
	previewBinding, err := workspace.NewBindingForIdentity(canonical, workspacePath, options.hostWorkspaceKey, options.displayName, time.Now().UTC())
	if err != nil {
		return err
	}
	var checks []setupCheck
	var capabilities map[string]bool
	var failureCode string
	if live == nil {
		checks, capabilities, failureCode = setupEvidence(&options)
	} else {
		live.options = options
		checks, capabilities, failureCode = verifySetup(&options, live)
		if failureCode != "" {
			return api.Reject(failureCode)
		}
	}
	if !options.apply {
		return printPublicJSON(map[string]any{"schemaVersion": 1, "operation": "setup", "state": "preview", "applied": false, "binding": previewBinding, "checks": checks, "failureCode": failureCode, "liveVerification": "NOT_RUN", "writes": "NOT_RUN"})
	}
	state, manager, err := openWorkspaceManager(options.stateRoot)
	if err != nil {
		return err
	}
	binding, err := manager.Bind(workspace.BindInput{Identity: identity, WorkspacePath: workspacePath, HostWorkspaceKey: options.hostWorkspaceKey, DisplayName: options.displayName})
	if err != nil {
		return err
	}
	receipt := seedReceipt{SchemaVersion: 1, WorkspaceKey: binding.WorkspaceKey, ProtocolVersion: options.protocolVersion, ZCodeVersion: options.zcodeVersion, RequiredCapabilities: capabilities, NativeRecovery: options.recoveryEvidence, DesktopAttachment: options.desktopEvidence, BidirectionalHistory: options.historyEvidence, IntentionalTestTurns: options.intentionalTurns, EvidenceSource: "nativeHostVerified", LiveVerification: "VERIFIED", Checks: checks, FailureCode: failureCode, CreatedAt: time.Now().UTC().Format(time.RFC3339Nano)}
	if failureCode != "" {
		receipt.EvidenceSource, receipt.LiveVerification = "NOT_VERIFIED", "NOT_RUN"
	} else if !options.interactiveCompatible {
		receipt.LiveVerification = "NATIVE_VERIFIED_INTERACTIVE_NOT_RUN"
	}
	writeReceipt := func() error {
		if err := state.WriteJSON("projects/"+binding.WorkspaceKey+"/receipts/seed.json", receipt); err != nil {
			return api.Reject("storageRejected")
		}
		return nil
	}
	if failureCode != "" {
		if err := writeReceipt(); err != nil {
			return err
		}
		return api.Reject(failureCode)
	}
	enabled := binding
	if !options.interactiveCompatible && (binding.Enabled || binding.InteractiveCompatible) {
		actor, err := manager.Workspace(binding.WorkspaceKey)
		if err != nil {
			return err
		}
		enabled, err = actor.DemoteInteractive(binding.ConnectionGeneration)
		if err != nil {
			return err
		}
	}
	if options.interactiveCompatible {
		actor, err := manager.Workspace(binding.WorkspaceKey)
		if err != nil {
			return err
		}
		generation := binding.ConnectionGeneration
		if generation == 0 {
			generation = 1
		}
		enabled, err = actor.Enable(workspace.ActivationEvidence{TrustPassed: failureCode == "", LifecyclePassed: len(checks) > 2 && checks[2].State == "pass", BidirectionalHistoryPassed: options.historyProven && len(checks) > 4 && checks[4].State == "pass", InteractiveCompatible: options.interactiveCompatible && len(checks) > 4 && checks[4].State == "pass", ConnectionGeneration: generation})
		if err != nil {
			return err
		}
	}
	selection := nativeprotocol.ModelSelection{ProviderID: options.modelProvider, ModelID: options.modelID, Options: nativeprotocol.ModelOptions{ReasoningLevel: options.reasoningLevel}}
	if err := state.WriteJSON("projects/"+binding.WorkspaceKey+"/model.json", selection); err != nil {
		return api.Reject("storageRejected")
	}
	approvalPath := options.packageApprovalPath
	if approvalPath == "" {
		approvalPath = options.zcodeCommand + ".supervisor-approval.json"
	}
	durable := durableHostPackage{ExecutablePath: options.zcodeCommand, PackageApprovalPath: approvalPath, PackageMetadataPath: options.packageMetadataPath}
	if err := state.WriteJSON("projects/"+binding.WorkspaceKey+"/host.json", durable); err != nil {
		return api.Reject("storageRejected")
	}
	if options.registerMCP || options.launchAgent {
		executable, err := os.Executable()
		if err != nil {
			return api.Reject("invalidConfiguration")
		}
		if options.registerMCP {
			paths, err := setup.UserInstallationPaths()
			if err != nil {
				return api.Reject("invalidConfiguration")
			}
			_, err = setup.ApplyProjectConfig(workspacePath, setup.ProjectRegistration{WorkspaceKey: binding.WorkspaceKey, SupervisorExecutable: executable, StateRoot: state.Root(), ConfigFile: paths.ConfigFile, IdentitiesRoot: filepath.Join(paths.Home, "Library", "Application Support", "Interstellar", "identities")})
			if err != nil {
				return api.Reject("invalidConfiguration")
			}
			receipt.RegisteredMCP = true
		}
		if options.launchAgent {
			home, err := os.UserHomeDir()
			if err != nil {
				return api.Reject("invalidConfiguration")
			}
			if _, _, err := setup.WriteLaunchAgent(home, executable, state.Root()); err != nil {
				return api.Reject("invalidConfiguration")
			}
			receipt.RegisteredService = true
		}
	}
	receipt.LifecycleEnabled = options.enableLifecycle
	if err := writeReceipt(); err != nil {
		return err
	}
	if live != nil {
		return nil
	}
	return printPublicJSON(map[string]any{"binding": enabled, "seedReceipt": receipt})
}

func observeNativeSession(ctx context.Context, factory supervisorRuntime.HostFactory, binding workspace.Binding, sessionID string) (bootstrap.HostObservation, error) {
	host, err := factory(ctx, binding)
	if err != nil {
		return bootstrap.HostObservation{}, err
	}
	if host == nil {
		return bootstrap.HostObservation{}, api.Reject("runtimeNotReady")
	}
	defer host.Close(ctx)
	native := nativeprotocol.WorkspaceBinding{WorkspacePath: binding.Workspace.WorkspacePath, WorkspaceKey: binding.Workspace.WorkspaceKey}
	sessions, err := host.ListSessions(ctx, native, 10)
	if err != nil {
		return bootstrap.HostObservation{}, err
	}
	found := false
	for _, session := range sessions {
		if session.SessionID == sessionID && session.Workspace == native {
			if found {
				return bootstrap.HostObservation{}, api.Reject("invalidResponse")
			}
			found = true
		}
	}
	if !found {
		return bootstrap.HostObservation{}, api.Reject("targetUnknown")
	}
	state, err := host.LifecycleState(ctx, sessionID)
	if err != nil {
		return bootstrap.HostObservation{}, err
	}
	fresh := func(value nativeprotocol.LifecycleState) bool {
		return value.SessionID == sessionID && value.State == "ready" && value.LastError == nil && value.Generation > 0 && value.Revision > 0
	}
	if !fresh(state) {
		if err := host.EnsureReady(ctx, sessionID); err != nil {
			return bootstrap.HostObservation{}, err
		}
		state, err = host.LifecycleState(ctx, sessionID)
		if err != nil {
			return bootstrap.HostObservation{}, err
		}
	}
	if !fresh(state) {
		return bootstrap.HostObservation{}, api.Reject("runtimeNotReady")
	}
	return bootstrap.HostObservation{SessionRegistered: true, WorkspaceMatchesBinding: true, ActivationEvidence: "nativeActivationObserved"}, nil
}

func readJSONFile(path string, destination any) ([]byte, error) {
	if path == "" || !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return nil, api.Reject("invalidArguments")
	}
	info, statErr := os.Lstat(path)
	if statErr != nil || info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() || info.Size() > 65536 {
		return nil, api.Reject("principalProofRejected")
	}
	data, err := os.ReadFile(path)
	if err != nil || len(data) > 65536 {
		return nil, api.Reject("principalProofRejected")
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(destination); err != nil {
		return nil, api.Reject("principalProofRejected")
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return nil, api.Reject("principalProofRejected")
	}
	return data, nil
}

type approvedRootFlags []string

func (roots *approvedRootFlags) String() string { return strings.Join(*roots, ",") }
func (roots *approvedRootFlags) Set(value string) error {
	*roots = append(*roots, value)
	return nil
}

func commandLiveRevoke(stateRoot string) (func(string, uint64) error, error) {
	generation, err := ipc.CurrentGeneration(stateRoot)
	if err != nil {
		return nil, err
	}
	client := &ipc.Client{Root: stateRoot, Generation: generation}
	return func(principalID string, principalGeneration uint64) error {
		params, _ := json.Marshal(map[string]any{"principalId": principalID, "generation": principalGeneration})
		encoded, err := client.Dispatch(context.Background(), api.Request{Method: "operator_revoke", Params: params})
		if err != nil {
			return err
		}
		var revocation auth.Revocation
		if err := json.Unmarshal(encoded, &revocation); err != nil || revocation.PrincipalID != principalID || revocation.Generation != principalGeneration || revocation.Evidence != "principalRevoked" || revocation.RevokedAt.IsZero() {
			return api.Reject("principalRevocationFailed")
		}
		return nil
	}, nil
}

func RunIdentity(args []string) error {
	if len(args) == 0 {
		return api.Reject("invalidArguments")
	}
	switch args[0] {
	case "generate", "enroll", "activate", "activate-delegation", "revoke":
	default:
		return api.Reject("invalidArguments")
	}
	operation := args[0]
	flags := newFlagSet("identity " + operation)
	var stateRoot, identitiesRoot, bindingPath, requestPath, sessionID, role string
	var zcodeCommand, workspaceInput, hostWorkspaceKey string
	var delegationID, principalID string
	var generation uint64
	var apply bool
	flags.StringVar(&stateRoot, "state-root", "", "private supervisor state root")
	flags.StringVar(&identitiesRoot, "identities-root", "", "private principal identity root")
	flags.StringVar(&bindingPath, "binding", "", "workspace binding JSON")
	flags.StringVar(&requestPath, "request", "", "principal registration or activation proof JSON")
	flags.StringVar(&requestPath, "child-proof", "", "delegated activation proof JSON")
	flags.StringVar(&delegationID, "delegation", "", "pending delegation identifier")
	flags.StringVar(&principalID, "principal", "", "principal identifier")
	flags.StringVar(&sessionID, "session-id", "", "native session identifier")
	flags.StringVar(&role, "role", "", "crew role")
	flags.StringVar(&zcodeCommand, "zcode-command", "", "ZCode executable")
	flags.StringVar(&workspaceInput, "workspace", "", "canonical host workspace")
	flags.StringVar(&hostWorkspaceKey, "host-workspace-key", "", "native workspace key")
	flags.Uint64Var(&generation, "generation", 0, "principal generation")
	flags.BoolVar(&apply, "apply", false, "apply principal enrollment")
	if err := flags.Parse(args[1:]); err != nil {
		return api.Reject("invalidArguments")
	}
	if flags.NArg() != 0 {
		return api.Reject("invalidArguments")
	}
	var err error
	if stateRoot == "" {
		stateRoot, err = defaultStateRoot()
		if err != nil {
			return err
		}
	}
	if identitiesRoot == "" {
		home, homeErr := os.UserHomeDir()
		if homeErr != nil {
			return api.Reject("principalProofRequired")
		}
		identitiesRoot = filepath.Join(home, "Library", "Application Support", "Interstellar", "identities")
	}
	if operation == "activate" || operation == "activate-delegation" {
		if operation == "activate-delegation" && delegationID == "" {
			return api.Reject("invalidArguments")
		}
		result, err := supervisorOperator.Activate(supervisorOperator.IdentityOptions{StateRoot: stateRoot, ProofPath: requestPath, DelegationID: delegationID, Apply: apply})
		if err != nil {
			return err
		}
		return printPublicJSON(result)
	}
	if operation == "revoke" {
		options := supervisorOperator.IdentityOptions{StateRoot: stateRoot, PrincipalID: principalID, Generation: generation, Apply: apply}
		if apply {
			options.LiveRevoke, err = commandLiveRevoke(stateRoot)
			if err != nil {
				return err
			}
		}
		result, err := supervisorOperator.Revoke(options)
		if err != nil {
			return err
		}
		return printPublicJSON(result)
	}
	state, manager, err := openWorkspaceManager(stateRoot)
	if err != nil {
		return err
	}
	if !apply {
		return previewIdentity(operation, manager, bindingPath, requestPath, sessionID, role, generation)
	}
	if operation == "generate" {
		if sessionID == "" || role != "TARS" && role != "COOP" || generation != 1 {
			return api.Reject("invalidArguments")
		}
		var supplied workspace.Binding
		if _, err := readJSONFile(bindingPath, &supplied); err != nil {
			return err
		}
		binding, err := manager.Binding(supplied.WorkspaceKey)
		if err != nil || !reflect.DeepEqual(binding, supplied) {
			return api.Reject("principalProofRejected")
		}
		result, err := bootstrap.Generate(state, identitiesRoot, binding, sessionID, auth.Role(role), generation)
		if err != nil {
			return err
		}
		if err := state.WriteJSON("projects/"+result.Registration.WorkspaceKey+"/receipts/generate-"+result.PrincipalID+".json", result.Registration); err != nil {
			return api.Reject("storageRejected")
		}
		return printPublicJSON(map[string]string{
			"principalId": result.PrincipalID, "identityFile": result.IdentityFile,
			"registrationFile": filepath.Join(state.Root(), filepath.FromSlash(bootstrap.RegistrationPath(result.Registration.WorkspaceKey, result.PrincipalID))),
		})
	}
	var supplied bootstrap.Registration
	data, err := readJSONFile(requestPath, &supplied)
	if err != nil {
		return err
	}
	registration, err := bootstrap.ReadRegistration(state, data)
	if err != nil || !reflect.DeepEqual(registration, supplied) {
		return api.Reject("principalProofRejected")
	}
	workspacePath, err := canonicalWorkspace(workspaceInput)
	if err != nil || zcodeCommand == "" {
		return api.Reject("invalidArguments")
	}
	binding, err := manager.Binding(registration.WorkspaceKey)
	if err != nil {
		return err
	}
	if binding.Workspace.WorkspacePath != workspacePath || binding.Workspace.WorkspaceKey != hostWorkspaceKey {
		return api.Reject("principalProofRejected")
	}
	observation, err := observeNativeSession(context.Background(), hostFactory(zcodeCommand), binding, registration.SessionID)
	if err != nil {
		return err
	}
	confirmed, err := bootstrap.Confirm(state, registration, observation)
	if err != nil {
		return err
	}
	pending, err := supervisorOperator.IssueProof(stateRoot, confirmed)
	if err != nil {
		return err
	}
	return printPublicJSON(pending)
}

func previewIdentity(operation string, manager *workspace.Manager, bindingPath, requestPath, sessionID, role string, generation uint64) error {
	result := map[string]any{"schemaVersion": 1, "operation": operation, "applied": false, "state": "preview", "desktopObservation": "NOT_RUN", "writes": "NOT_RUN"}
	switch operation {
	case "generate":
		if sessionID == "" || role != "TARS" && role != "COOP" || generation != 1 {
			return api.Reject("invalidArguments")
		}
		var supplied workspace.Binding
		if _, err := readJSONFile(bindingPath, &supplied); err != nil {
			return err
		}
		binding, err := manager.Binding(supplied.WorkspaceKey)
		if err != nil || !reflect.DeepEqual(binding, supplied) || !binding.Enabled || !binding.InteractiveCompatible {
			return api.Reject("principalProofRejected")
		}
		result["workspaceKey"] = binding.WorkspaceKey
		result["sessionId"] = sessionID
		result["role"] = role
	case "enroll":
		var supplied bootstrap.Registration
		data, err := readJSONFile(requestPath, &supplied)
		if err != nil {
			return err
		}
		registration, err := bootstrap.ReadRegistration(nil, data)
		if err != nil || !reflect.DeepEqual(registration, supplied) {
			return api.Reject("principalProofRejected")
		}
		binding, err := manager.Binding(registration.WorkspaceKey)
		if err != nil || !binding.Enabled || !binding.InteractiveCompatible {
			return api.Reject("workspaceVerificationRequired")
		}
		result["principalId"] = registration.PrincipalID
		result["workspaceKey"] = registration.WorkspaceKey
	default:
		return api.Reject("invalidArguments")
	}
	return printPublicJSON(result)
}

func RunMigrate(args []string) error {
	flags := newFlagSet("migrate")
	var options supervisorOperator.MigrationOptions
	var check, shadow, cutover, rollback bool
	flags.StringVar(&options.Source, "source", "", "legacy source root")
	flags.StringVar(&options.Archive, "archive", "", "verified migration archive")
	flags.StringVar(&options.Destination, "destination", "", "new private destination")
	flags.Var((*approvedRootFlags)(&options.ApprovedRoots), "approved-root", "existing approved external destination root; repeat as needed")
	flags.StringVar(&options.StateRoot, "state-root", "", "supervisor state root")
	flags.BoolVar(&check, "check", false, "validate without writing")
	flags.BoolVar(&shadow, "shadow", false, "verify shadow state without sends")
	flags.BoolVar(&cutover, "cutover", false, "stage verified cutover")
	flags.BoolVar(&rollback, "rollback", false, "stage a rollback copy")
	flags.BoolVar(&options.Apply, "apply", false, "apply local migration operation")
	if len(args) > 0 {
		switch args[0] {
		case "archive", "check", "shadow", "cutover", "rollback":
			options.Mode = args[0]
			args = args[1:]
		}
	}
	if err := flags.Parse(args); err != nil || flags.NArg() != 0 {
		return api.Reject("invalidArguments")
	}
	selected := 0
	for name, selectedFlag := range map[string]bool{"check": check, "shadow": shadow, "cutover": cutover, "rollback": rollback} {
		if selectedFlag {
			options.Mode = name
			selected++
		}
	}
	if options.Mode == "" {
		options.Mode = "archive"
	}
	if selected > 1 {
		return api.Reject("invalidArguments")
	}
	if options.Mode == "check" {
		options.Apply = false
	}
	result, err := supervisorOperator.RunMigration(options)
	if err != nil {
		return err
	}
	return printPublicJSON(result)
}

func RunReconcile(args []string) error {
	if len(args) < 2 || args[0] != "inspect" && args[0] != "resolve" {
		return api.Reject("invalidArguments")
	}
	operation, messageID := args[0], args[1]
	flags := newFlagSet("reconcile " + operation)
	var stateRoot, workspaceKey, receiptPath string
	var includeBody, apply bool
	flags.StringVar(&stateRoot, "state-root", "", "supervisor state root")
	flags.StringVar(&workspaceKey, "workspace", "", "workspace key")
	flags.StringVar(&receiptPath, "receipt", "", "resolution receipt JSON")
	flags.BoolVar(&includeBody, "include-body", false, "include selected message body")
	flags.BoolVar(&apply, "apply", false, "apply durable reconciliation")
	if err := flags.Parse(args[2:]); err != nil || flags.NArg() != 0 || stateRoot == "" || workspaceKey == "" {
		return api.Reject("invalidArguments")
	}
	if operation == "inspect" {
		result, err := supervisorOperator.Inspect(supervisorOperator.InspectOptions{StateRoot: stateRoot, WorkspaceKey: workspaceKey, MessageID: messageID, IncludeBody: includeBody})
		if err != nil {
			return err
		}
		return printPublicJSON(result)
	}
	result, err := supervisorOperator.Resolve(supervisorOperator.ResolveOptions{StateRoot: stateRoot, WorkspaceKey: workspaceKey, MessageID: messageID, ReceiptPath: receiptPath, Apply: apply})
	if err != nil {
		return err
	}
	return printPublicJSON(result)
}

type exportRequest struct {
	SchemaVersion int      `json:"schemaVersion"`
	WorkspaceKey  string   `json:"workspaceKey"`
	States        []string `json:"states"`
	Destination   string   `json:"destination"`
	MaxBytes      int64    `json:"maxBytes"`
}

func RunMailbox(args []string) error {
	if len(args) == 0 {
		return api.Reject("invalidArguments")
	}
	operation := args[0]
	var messageID string
	if operation == "retry" {
		if len(args) < 2 {
			return api.Reject("invalidArguments")
		}
		messageID = args[1]
		args = append(args[:1], args[2:]...)
	}
	flags := newFlagSet("mailbox " + operation)
	var stateRoot, workspaceKey, requestPath, destination, after, exportDir, stateList string
	var approvedRoots approvedRootFlags
	var maxBytes int64
	var apply bool
	flags.StringVar(&stateRoot, "state-root", "", "supervisor state root")
	flags.StringVar(&workspaceKey, "workspace", "", "workspace key")
	flags.StringVar(&requestPath, "request", "", "retention export request JSON")
	flags.StringVar(&destination, "destination", "", "new private export destination")
	flags.Var(&approvedRoots, "approved-root", "existing approved external destination root; repeat as needed")
	flags.StringVar(&after, "after", "", "prior resolution receipt JSON")
	flags.StringVar(&exportDir, "export", "", "verified export directory")
	flags.StringVar(&stateList, "states", "deadLetter", "comma-separated delivered,deadLetter states")
	flags.Int64Var(&maxBytes, "max-bytes", 8<<20, "maximum export bytes")
	flags.BoolVar(&apply, "apply", false, "apply local retention operation")
	if err := flags.Parse(args[1:]); err != nil || flags.NArg() != 0 || stateRoot == "" {
		return api.Reject("invalidArguments")
	}
	switch operation {
	case "export":
		if requestPath != "" {
			var request exportRequest
			if _, err := readJSONFile(requestPath, &request); err != nil || request.SchemaVersion != 1 {
				return api.Reject("invalidArguments")
			}
			workspaceKey, destination, maxBytes = request.WorkspaceKey, request.Destination, request.MaxBytes
			stateList = strings.Join(request.States, ",")
		}
		states := []workspace.MessageState{}
		for _, state := range strings.Split(stateList, ",") {
			states = append(states, workspace.MessageState(state))
		}
		result, _, err := supervisorOperator.Export(supervisorOperator.ExportOptions{StateRoot: stateRoot, WorkspaceKey: workspaceKey, States: states, Destination: destination, ApprovedRoots: []string(approvedRoots), MaxBytes: maxBytes, Apply: apply})
		if err != nil {
			return err
		}
		return printPublicJSON(result)
	case "retry":
		result, err := supervisorOperator.Retry(supervisorOperator.RetryOptions{StateRoot: stateRoot, WorkspaceKey: workspaceKey, MessageID: messageID, AfterReceipt: after, Apply: apply})
		if err != nil {
			return err
		}
		return printPublicJSON(result)
	case "clear-dead-letters":
		result, err := supervisorOperator.ClearDeadLetters(supervisorOperator.ClearOptions{StateRoot: stateRoot, WorkspaceKey: workspaceKey, ExportDir: exportDir, Apply: apply})
		if err != nil {
			return err
		}
		return printPublicJSON(result)
	default:
		return api.Reject("invalidArguments")
	}
}

func printPublicJSON(value any) error {
	data, err := json.Marshal(value)
	if err != nil {
		return fmt.Errorf("marshal public result: %w", err)
	}
	_, err = fmt.Fprintln(os.Stdout, string(data))
	return err
}

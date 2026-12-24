package nativeprotocol

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// TestLiveAcceptanceNative is opt-in and binds the installed signed Desktop app
// to a separately approved synthetic workspace. The baseline submits no model
// work. Only an explicit one-turn setup may submit a verification prompt.
func TestLiveAcceptanceNative(t *testing.T) {
	root := os.Getenv("SUPERVISOR_LIVE_ACCEPTANCE_ROOT")
	workspace := os.Getenv("SUPERVISOR_LIVE_ACCEPTANCE_WORKSPACE")
	if root == "" || workspace == "" {
		t.Skip("explicit synthetic live acceptance inputs not supplied")
	}
	root, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	workspace, err = filepath.EvalSymlinks(workspace)
	if err != nil || !filepath.IsAbs(workspace) || filepath.Clean(workspace) != workspace {
		t.Fatal("acceptance workspace is not canonical")
	}
	if info, err := os.Stat(workspace); err != nil || !info.IsDir() {
		t.Fatal("acceptance workspace is not a directory")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal("acceptance home is unavailable")
	}
	documents, err := filepath.EvalSymlinks(filepath.Join(home, "Documents"))
	if err != nil {
		t.Fatal("acceptance Documents root is unavailable")
	}
	relativeWorkspace, err := filepath.Rel(documents, workspace)
	workspaceNameMatches, matchErr := filepath.Match("*Live Acceptance*", filepath.Base(workspace))
	if err != nil || matchErr != nil || relativeWorkspace == "." || relativeWorkspace == ".." || strings.HasPrefix(relativeWorkspace, ".."+string(filepath.Separator)) || !workspaceNameMatches {
		t.Fatal("acceptance workspace is outside the approved Documents name scope")
	}
	approvalRoot := filepath.Join(workspace, "approval")
	if root != approvalRoot {
		t.Fatal("acceptance root is not the workspace approval directory")
	}
	for _, name := range []string{"zcode-package.json", "approval.json"} {
		if info, err := os.Stat(filepath.Join(approvalRoot, name)); err != nil || !info.Mode().IsRegular() {
			t.Fatal("required workspace approval file is absent")
		}
	}
	fmt.Printf("LIVE_WORKSPACE_APPROVAL_FILES=true\n")
	var provenance PackageProvenance
	packageData, err := os.ReadFile(filepath.Join(root, "zcode-package.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := decodeStrict(packageData, &provenance); err != nil {
		t.Fatal(err)
	}
	approval, err := LoadPackageApproval(filepath.Join(root, "approval.json"))
	if err != nil {
		t.Fatal(err)
	}
	config := ConnectConfig{
		ExecutablePath:      filepath.Join(provenance.PackagePath, "Contents", "Resources", "glm", "zcode.cjs"),
		PackageMetadataPath: filepath.Join(root, "zcode-package.json"),
		PackageApproval:     approval,
		Generation:          1,
		ResumeSessionID:     "",
		MaxFrameBytes:       8 << 20,
		RuntimePreferences:  RuntimePreferences{NativeSearchEnhancementsEnabled: false},
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	connect := func() (*Connection, context.CancelFunc, error) {
		connection, err := Connect(ctx, config)
		if err != nil {
			return nil, func() {}, err
		}
		return connection, func() {
			closeCtx, closeCancel := context.WithTimeout(context.Background(), closeTimeout)
			defer closeCancel()
			_ = connection.Close(closeCtx)
		}, nil
	}
	if info, err := os.Stat(provenance.PackagePath); err != nil || !info.IsDir() || info.Mode().Perm()&0o022 != 0 {
		t.Fatal("acceptance package root is not safe")
	}
	config.Workspace = WorkspaceBinding{WorkspacePath: workspace, WorkspaceKey: "acceptance-discovery"}
	observedIdentity, signingErr := codesignSigningIdentity(provenance.PackagePath, config.ExecutablePath)
	fmt.Printf("LIVE_PLATFORM_SIGNATURE=error=%v,identity_match=%t\n", signingErr, signingErr == nil && observedIdentity == provenance.SigningIdentity)
	if signingErr != nil || observedIdentity != provenance.SigningIdentity {
		t.Fatal("production bundle signing proof rejected before provider admission")
	}
	discovery, closeDiscovery, err := connect()
	if err != nil {
		t.Fatalf("signed installed host connection rejected: %v", err)
	}
	defer closeDiscovery()
	var capabilities Capabilities
	if capabilities, err = discovery.Capabilities(ctx); err != nil {
		t.Fatalf("installed host capabilities rejected: %v", err)
	}
	if !capabilities.SessionLifecycleWorkspace || !capabilities.SessionWorkspaceRouting {
		t.Fatal("required native capability is absent")
	}
	raw, _, err := discovery.call(ctx, "session/list", struct {
		Limit int `json:"limit"`
	}{Limit: 200}, metadataReadTimeout)
	if err != nil {
		t.Fatal(err)
	}
	var envelope struct {
		Sessions []wireSession `json:"sessions"`
	}
	if bytes.HasPrefix(bytes.TrimSpace(raw), []byte("[")) {
		if err := decodeStrict(raw, &envelope.Sessions); err != nil {
			t.Fatal(err)
		}
	} else if err := decodeStrict(raw, &envelope); err != nil {
		t.Fatal(err)
	}
	var sessionID, hostWorkspaceKey string
	var newestCreatedAt int64
	workspaceCandidates := 0
	seenSessions := make(map[string]struct{})
	ambiguousNewest := false
	for _, session := range envelope.Sessions {
		canonical, pathErr := filepath.EvalSymlinks(session.Workspace.WorkspacePath)
		if pathErr != nil || canonical != workspace {
			continue
		}
		workspaceCandidates++
		if session.SessionID == "" || session.Workspace.WorkspaceKey == "" || validateSessionID(session.SessionID) != nil {
			t.Fatal("native session identity is invalid")
		}
		if session.CreatedAt <= 0 || session.UpdatedAt <= 0 {
			t.Fatal("native session ordering is invalid")
		}
		if _, duplicate := seenSessions[session.SessionID]; duplicate {
			t.Fatal("duplicate native session identity in acceptance workspace")
		}
		seenSessions[session.SessionID] = struct{}{}
		switch {
		case sessionID == "" || session.CreatedAt > newestCreatedAt:
			sessionID = session.SessionID
			hostWorkspaceKey = session.Workspace.WorkspaceKey
			newestCreatedAt = session.CreatedAt
			ambiguousNewest = false
		case session.CreatedAt == newestCreatedAt:
			ambiguousNewest = true
		}
	}
	closeDiscovery()
	if sessionID == "" || hostWorkspaceKey == "" {
		t.Fatal("synthetic provider session is not discoverable in approved workspace")
	}
	if ambiguousNewest {
		t.Fatal("new Desktop session is not uniquely established by native creation metadata")
	}
	fmt.Printf("LIVE_UI_SESSION_SELECTION=unique_latest_created=true,workspace_candidates=%d\n", workspaceCandidates)
	type baselineObservation struct {
		messages   []VisibleMessage
		rawHistory json.RawMessage
		generation uint64
		revision   uint64
	}
	readBaseline := func() (baselineObservation, error) {
		config.Workspace = WorkspaceBinding{WorkspacePath: workspace, WorkspaceKey: hostWorkspaceKey}
		connection, closeConnection, err := connect()
		if err != nil {
			return baselineObservation{}, err
		}
		defer closeConnection()
		before, err := connection.LifecycleState(ctx, sessionID)
		if err != nil || before.SessionID != sessionID {
			return baselineObservation{}, errors.New("native lifecycle observation rejected")
		}
		if err := connection.EnsureReady(ctx, sessionID); err != nil {
			return baselineObservation{}, err
		}
		after, err := connection.LifecycleState(ctx, sessionID)
		if err != nil || after.SessionID != sessionID || after.State != "ready" || after.LastError != nil || after.Generation == 0 || after.Revision == 0 || after.Generation < before.Generation || after.Revision < before.Revision {
			return baselineObservation{}, errors.New("native recovery did not confirm a fresh ready state")
		}
		rawHistory, err := liveReadCorrelationHistory(ctx, connection, sessionID)
		if err != nil {
			return baselineObservation{}, err
		}
		messages, err := decodeMessageHistory(rawHistory, sessionID, 200)
		if err != nil {
			logLiveMessageShape(t, ctx, connection, sessionID)
			return baselineObservation{}, err
		}
		events, err := connection.Events(ctx, EventQuery{SessionID: sessionID, Limit: 200})
		if err != nil {
			if errorCode(err) == CodeInvalidEvent {
				logLiveEventTypes(t, ctx, connection, sessionID)
			}
			return baselineObservation{}, err
		}
		for _, event := range events {
			if event.SessionID != sessionID {
				return baselineObservation{}, errors.New("native event escaped acceptance session scope")
			}
		}
		return baselineObservation{messages: messages, rawHistory: rawHistory, generation: after.Generation, revision: after.Revision}, nil
	}
	primary, err := readBaseline()
	fmt.Printf("LIVE_PRIMARY_READ_ERROR_CODE=%s\n", errorCode(err))
	if err != nil {
		t.Fatal(err)
	}
	mirror, err := readBaseline()
	fmt.Printf("LIVE_MIRROR_READ_ERROR_CODE=%s\n", errorCode(err))
	if err != nil {
		t.Fatal(err)
	}
	if len(primary.messages) == 0 || len(mirror.messages) == 0 || primary.generation == 0 || primary.revision == 0 || mirror.generation < primary.generation || mirror.revision < primary.revision || !reflect.DeepEqual(primary.messages, mirror.messages) {
		t.Fatal("two native clients returned different visible history or invalid recovery fences")
	}
	primaryProjection, err := projectLiveCorrelationHistory(primary.rawHistory, sessionID, 200)
	if err != nil {
		t.Fatal("primary bounded correlation projection rejected")
	}
	mirrorProjection, err := projectLiveCorrelationHistory(mirror.rawHistory, sessionID, 200)
	if err != nil {
		t.Fatal("mirror bounded correlation projection rejected")
	}
	mirrorsIdentical := reflect.DeepEqual(primaryProjection, mirrorProjection)
	parentLinkProven, stopReason := classifyLiveMessageParentTurn(primaryProjection, "Synthetic Supervisor correlation probe. Reply exactly: CORRELATION_OK")
	fmt.Printf("PARENT_LINK_PROVEN=%t\n", parentLinkProven)
	fmt.Printf("MIRRORS_IDENTICAL=%t\n", mirrorsIdentical)
	fmt.Printf("READ_ONLY_CORRELATION_STOP_REASON=%s\n", stopReason)
	if !mirrorsIdentical || !parentLinkProven {
		t.Fatalf("read-only Desktop correlation stopped: %s", stopReason)
	}
	if os.Getenv("SUPERVISOR_LIVE_CORRELATION_CANARY") != "" {
		t.Fatal("optional provider canaries are forbidden during read-only correlation observation")
	}
	users, assistants := 0, 0
	for _, message := range primary.messages {
		switch message.Role {
		case "user":
			users++
		case "assistant":
			assistants++
		}
	}
	if users == 0 || assistants == 0 {
		t.Fatal("synthetic provider session lacks visible request and response evidence")
	}
	fmt.Printf("LIVE_SIGNED_HOST_CONNECTION=true\n")
	fmt.Printf("LIVE_REQUIRED_CAPABILITIES=true\n")
	fmt.Printf("LIVE_NATIVE_SESSION_DISCOVERY=exact_workspace=true\n")
	fmt.Printf("LIVE_NATIVE_RECOVERY=ready_without_new_turn=true\n")
	fmt.Printf("LIVE_TWO_CLIENT_VISIBLE_HISTORY=identical=true\n")
	fmt.Printf("LIVE_VISIBLE_MESSAGE_COUNT=%d\n", len(primary.messages))
	fmt.Printf("LIVE_ADDITIONAL_PROVIDER_TURNS=0\n")
	fmt.Printf("CORRELATION_PROVEN=%t\n", parentLinkProven && mirrorsIdentical)
	if os.Getenv("SUPERVISOR_LIVE_SETUP_BINARY") != "" || os.Getenv("SUPERVISOR_LIVE_SETUP_STATE_ROOT") != "" {
		runLiveSetupApply(t, ctx, config, workspace, hostWorkspaceKey, sessionID, workspaceCandidates)
	} else {
		fmt.Printf("LIVE_SETUP_APPLY=NOT_RUN\n")
	}
}

func runLiveSetupApply(t *testing.T, ctx context.Context, config ConnectConfig, workspace, hostWorkspaceKey, sessionID string, workspaceCandidates int) {
	t.Helper()
	binary := os.Getenv("SUPERVISOR_LIVE_SETUP_BINARY")
	stateRoot := os.Getenv("SUPERVISOR_LIVE_SETUP_STATE_ROOT")
	if binary == "" || stateRoot == "" {
		t.Fatal("live setup requires both binary and disposable state root")
	}
	stateRoot, err := filepath.EvalSymlinks(stateRoot)
	if err != nil || !filepath.IsAbs(stateRoot) || filepath.Clean(stateRoot) != stateRoot {
		t.Fatal("live setup state root is not canonical")
	}
	binary, err = filepath.EvalSymlinks(binary)
	if err != nil || !filepath.IsAbs(binary) || filepath.Clean(binary) != binary {
		t.Fatal("live setup wrapper is not canonical")
	}
	relativeBinary, err := filepath.Rel(stateRoot, binary)
	if err != nil || relativeBinary == "." || relativeBinary == ".." || strings.HasPrefix(relativeBinary, ".."+string(filepath.Separator)) {
		t.Fatal("live setup wrapper escapes disposable state root")
	}
	intentionalTurns, err := liveSetupTurns(os.Getenv("SUPERVISOR_LIVE_SETUP_INTENTIONAL_TURNS"))
	if err != nil {
		t.Fatal(err)
	}
	approvalRoot := filepath.Dir(config.PackageMetadataPath)
	config.Workspace = WorkspaceBinding{WorkspacePath: workspace, WorkspaceKey: hostWorkspaceKey}
	var selection ModelSelection
	var selectionErr error
	listModels := os.Getenv("SUPERVISOR_LIVE_SETUP_LIST_MODELS") == "1"
	if intentionalTurns > 0 || listModels {
		modelHost, err := Connect(ctx, config)
		if err != nil {
			t.Fatalf("live setup model connection failed: %s", errorCode(err))
		}
		_, directProtocolErr := modelHost.Capabilities(ctx)
		fmt.Printf("LIVE_SETUP_PROTOCOL_DIRECT=version_present=%t,capabilities_valid=%t,error=%s\n", modelHost.PackageVersion() != "", directProtocolErr == nil, errorCode(directProtocolErr))
		if os.Getenv("SUPERVISOR_LIVE_SETUP_PROTOCOL_ONLY") != "" {
			closeCtx, closeCancel := context.WithTimeout(context.Background(), closeTimeout)
			_ = modelHost.Close(closeCtx)
			closeCancel()
			t.Skip("direct protocol inspection requested")
		}
		ready, readyErr := modelHost.EnsureReadyAndGetState(ctx, sessionID)
		if readyErr != nil || ready.SessionID != sessionID || ready.Generation == 0 {
			closeCtx, closeCancel := context.WithTimeout(context.Background(), closeTimeout)
			_ = modelHost.Close(closeCtx)
			closeCancel()
			t.Fatal("live setup current model observation failed")
		}
		refreshErr := modelHost.ProviderRefresh(ctx, "supervisor-live-setup-model-observation")
		snapshot, readErr := modelHost.modelSnapshot(ctx, sessionID)
		selection, selectionErr = liveCurrentModelSelection(snapshot)
		inventory, inventoryErr := modelHost.availableModelsForSession(ctx, sessionID)
		closeCtx, closeCancel := context.WithTimeout(context.Background(), closeTimeout)
		_ = modelHost.Close(closeCtx)
		closeCancel()
		if listModels {
			if refreshErr != nil || readErr != nil || inventoryErr != nil {
				t.Fatal("model inventory unavailable")
			}
			for _, model := range inventory {
				fmt.Printf("LIVE_OPTION=model=%s,reasoning=%s\n", model.ModelID, model.Options.ReasoningLevel)
			}
			fmt.Println("LIVE_SETUP_APPLY=NOT_RUN,provider_turns=0")
			return
		}
		if id := os.Getenv("SUPERVISOR_LIVE_SETUP_MODEL"); id != "" {
			selection, selectionErr = liveExplicitModel(inventory, id, os.Getenv("SUPERVISOR_LIVE_SETUP_REASONING"))
		}
		registryRows := -1
		registryMatches := 0
		if inventoryErr == nil {
			registryRows = len(inventory)
			for _, candidate := range inventory {
				if candidate == selection {
					registryMatches++
				}
			}
		}
		snapshotInventoryMatch := selectionErr == nil && liveModelInventoryConfirms(snapshot, selection)
		logLiveModelSelectionShape(snapshot, selection, selectionErr, snapshotInventoryMatch)
		fmt.Printf("LIVE_SETUP_MODEL_REGISTRY=refresh_confirmed=%t,read_valid=%t,inventory_valid=%t,inventory_error=%s,rows=%d,exact_matches=%d\n", refreshErr == nil, readErr == nil, inventoryErr == nil, errorCode(inventoryErr), registryRows, registryMatches)
		logLiveJSONPaths("LIVE_SETUP_SNAPSHOT_SCHEMA", snapshot)
		if refreshErr != nil || readErr != nil || selectionErr != nil || inventoryErr != nil || registryMatches != 1 || !snapshotInventoryMatch {
			t.Fatal("LIVE_SETUP_STOP=MODEL_SELECTION_UNPROVEN;provider_turns=0")
		}
	}
	displayName := os.Getenv("SUPERVISOR_LIVE_SETUP_DISPLAY_NAME")
	if displayName == "" {
		displayName = "Synthetic Live Acceptance"
	}
	args := []string{"setup", "--apply",
		"--state-root", stateRoot,
		"--workspace", workspace,
		"--host-workspace-key", hostWorkspaceKey,
		"--display-name", displayName,
		"--zcode-command", config.ExecutablePath,
		"--package-approval", filepath.Join(approvalRoot, "approval.json"),
		"--package-metadata", filepath.Join(approvalRoot, "zcode-package.json"),
	}
	args = append(args, "--session-id", sessionID, "--role", "TARS")
	if intentionalTurns > 0 {
		args = append(args, "--model-provider", selection.ProviderID, "--model-id", selection.ModelID)
		if selection.Options.ReasoningLevel != "" {
			args = append(args, "--reasoning-level", selection.Options.ReasoningLevel)
		}
	}
	args = append(args, "--intentional-turns", fmt.Sprintf("%d", intentionalTurns))
	var stdout bytes.Buffer
	var stderr bytes.Buffer
	command := exec.CommandContext(ctx, binary, args...)
	command.Stdout = &stdout
	command.Stderr = &stderr
	runErr := command.Run()
	var public struct {
		Binding struct {
			Enabled               bool `json:"enabled"`
			InteractiveCompatible bool `json:"interactiveCompatible"`
		} `json:"binding"`
		SeedReceipt struct {
			WorkspaceKey         string `json:"workspaceKey"`
			LiveVerification     string `json:"liveVerification"`
			FailureCode          string `json:"failureCode"`
			IntentionalTestTurns int    `json:"intentionalTestTurns"`
		} `json:"seedReceipt"`
	}
	decodeErr := json.Unmarshal(stdout.Bytes(), &public)
	if runErr != nil || decodeErr != nil {
		t.Fatalf("LIVE_SETUP_APPLY=REJECTED_NO_REPLAY;provider_turns<=1;public_error=%s", strings.TrimSpace(stderr.String()))
	}
	expectedVerification := "VERIFIED"
	expectedEnabled := intentionalTurns > 0
	if !expectedEnabled {
		expectedVerification = "NATIVE_VERIFIED_INTERACTIVE_NOT_RUN"
	}
	if public.SeedReceipt.WorkspaceKey == "" || public.SeedReceipt.LiveVerification != expectedVerification || public.SeedReceipt.FailureCode != "" || public.SeedReceipt.IntentionalTestTurns != intentionalTurns {
		t.Fatal("LIVE_SETUP_APPLY=PENDING_VERIFICATION_NO_REPLAY")
	}
	durableRecords := 0
	for _, name := range []string{"binding.json", "receipts/seed.json", "model.json", "host.json"} {
		info, statErr := os.Stat(filepath.Join(stateRoot, "projects", public.SeedReceipt.WorkspaceKey, filepath.FromSlash(name)))
		if statErr == nil && info.Mode().IsRegular() {
			durableRecords++
		}
	}
	if public.Binding.Enabled != expectedEnabled || public.Binding.InteractiveCompatible != expectedEnabled || durableRecords != 4 {
		t.Fatal("live setup durable binding is incomplete")
	}
	fmt.Printf("LIVE_SETUP_APPLY=APPLIED\n")
	fmt.Printf("LIVE_SETUP_BINDING_STATE=enabled=%t,interactiveCompatible=%t,failureCode=NONE\n", public.Binding.Enabled, public.Binding.InteractiveCompatible)
	fmt.Printf("LIVE_SETUP_DURABLE_RECORDS=%d\n", durableRecords)
	fmt.Printf("LIVE_SETUP_PROVIDER_TURNS=%d\n", intentionalTurns)
	fmt.Printf("LIVE_SETUP_WORKSPACE_CANDIDATES=%d\n", workspaceCandidates)
}

func liveExplicitModel(inventory []ModelSelection, id, level string) (ModelSelection, error) {
	var selected ModelSelection
	matches := 0
	for _, option := range inventory {
		if option.ModelID == id && option.Options.ReasoningLevel == level && liveModelSelectionValid(option) {
			selected = option
			matches++
		}
	}
	if matches != 1 {
		return ModelSelection{}, errors.New("explicit probe model is missing or ambiguous")
	}
	return selected, nil
}

func TestLiveExplicitModelRequiresUniqueInventoryMatch(t *testing.T) {
	option := ModelSelection{ProviderID: "test", ModelID: "probe", Options: ModelOptions{ReasoningLevel: "low"}}
	if got, err := liveExplicitModel([]ModelSelection{option}, "probe", "low"); err != nil || got != option {
		t.Fatal("exact selection rejected")
	}
	other := option
	other.ProviderID = "another"
	if _, err := liveExplicitModel([]ModelSelection{option, other}, "probe", "low"); err == nil {
		t.Fatal("ambiguous provider accepted")
	}
	if _, err := liveExplicitModel([]ModelSelection{option}, "probe", "high"); err == nil {
		t.Fatal("other reasoning level accepted")
	}
}

func TestLiveSetupRequiresExplicitTurn(t *testing.T) {
	for _, value := range []string{"", "0", "1", "2", "-1", "true", " 1"} {
		turns, err := liveSetupTurns(value)
		valid := value == "" || value == "0" || value == "1"
		if (err == nil) != valid || (turns == 1) != (value == "1") {
			t.Fatalf("setup turns for %q = %d, %v", value, turns, err)
		}
	}
}

func liveSetupTurns(value string) (int, error) {
	switch value {
	case "", "0":
		return 0, nil
	case "1":
		return 1, nil
	default:
		return 0, errors.New("live setup requires zero or one intentional turn")
	}
}

type liveCorrelationProjection struct {
	MessageID       string
	Role            string
	Parts           []MessagePart
	Metadata        MessageMetadata
	ParentMessageID string
	Completed       bool
	Failed          bool
}

type liveCorrelationReceipt struct {
	Accepted      bool   `json:"accepted"`
	SessionID     string `json:"sessionId"`
	StateRevision uint64 `json:"stateRevision"`
	OperationID   string `json:"operationId,omitempty"`
}

type liveCorrelationResult struct {
	Turns              int
	ReceiptOperationID bool
	MirrorsIdentical   bool
	CorrelationProven  bool
	StopReason         string
}

type liveConnectFunc func() (*Connection, context.CancelFunc, error)

func runLiveCorrelationCanary(ctx context.Context, config *ConnectConfig, connect liveConnectFunc, workspace, hostWorkspaceKey, sessionID string) liveCorrelationResult {
	result := liveCorrelationResult{StopReason: "MODEL_SELECTION_UNPROVEN"}
	config.Workspace = WorkspaceBinding{WorkspacePath: workspace, WorkspaceKey: hostWorkspaceKey}
	primary, closePrimary, err := connect()
	if err != nil {
		result.StopReason = "PRIMARY_CONNECTION_REJECTED"
		return result
	}
	defer closePrimary()
	ready, err := primary.EnsureReadyAndGetState(ctx, sessionID)
	if err != nil || ready.SessionID != sessionID || ready.Generation == 0 || ready.Revision == 0 {
		result.StopReason = "PRIMARY_SESSION_NOT_READY"
		return result
	}
	rawSnapshot, _, err := primary.call(ctx, "session/read", struct {
		SessionID string `json:"sessionId"`
	}{SessionID: sessionID}, metadataReadTimeout)
	if err != nil {
		result.StopReason = "CURRENT_MODEL_SNAPSHOT_UNAVAILABLE"
		return result
	}
	selection, selectionErr := liveCurrentModelSelection(rawSnapshot)
	inventoryMatch := selectionErr == nil && liveModelInventoryConfirms(rawSnapshot, selection)
	logLiveModelSelectionShape(rawSnapshot, selection, selectionErr, inventoryMatch)
	if selectionErr != nil || !inventoryMatch {
		return result
	}
	if err := primary.ProviderRefresh(ctx, "supervisor-live-correlation-canary"); err != nil {
		result.StopReason = "MODEL_REGISTRY_REFRESH_REJECTED"
		return result
	}
	rawRegistrySnapshot, _, err := primary.call(ctx, "session/read", struct {
		SessionID string `json:"sessionId"`
	}{SessionID: sessionID}, metadataReadTimeout)
	if err != nil {
		result.StopReason = "MODEL_REGISTRY_READ_REJECTED"
		return result
	}
	refreshedSelection, refreshedErr := liveCurrentModelSelection(rawRegistrySnapshot)
	registryMatches := 0
	if refreshedErr == nil && refreshedSelection == selection && liveModelInventoryConfirms(rawRegistrySnapshot, selection) {
		registryMatches = 1
	}
	fmt.Printf("LIVE_MODEL_REGISTRY_EXACT_MATCHES=%d\n", registryMatches)
	if registryMatches != 1 {
		result.StopReason = "MODEL_REGISTRY_EXACT_MATCH_UNPROVEN"
		return result
	}
	expectedReceiptRevision, err := nextSnapshotRevision(rawRegistrySnapshot)
	if err != nil {
		result.StopReason = "CURRENT_MODEL_SNAPSHOT_REVISION_INVALID"
		return result
	}
	inputID, err := liveCorrelationInputID()
	if err != nil {
		result.StopReason = "INPUT_ID_GENERATION_FAILED"
		return result
	}
	rawReceipt, sent, err := primary.call(ctx, "session/send", struct {
		SessionID      string         `json:"sessionId"`
		InputID        string         `json:"inputId"`
		Content        string         `json:"content"`
		ToolDenylist   []string       `json:"toolDenylist"`
		ModelSelection ModelSelection `json:"modelSelection"`
	}{
		SessionID: sessionID, InputID: inputID,
		Content:      "Synthetic Supervisor correlation probe. Reply exactly: CORRELATION_OK",
		ToolDenylist: []string{}, ModelSelection: selection,
	}, sendTimeout)
	if err != nil {
		if sent && (errorCode(err) == CodeTimeout || errorCode(err) == CodeConnectionClosed || errorCode(err) == CodeReconcileRequired) {
			result.StopReason = "UNCERTAIN_ADMISSION_NO_REPLAY"
		} else {
			result.StopReason = "SEND_REFUSED_NO_REPLAY"
		}
		return result
	}
	receipt, receiptDecoded, acceptedSessionMatch, receiptContractMatch := liveCorrelationReceiptMatches(rawReceipt, sessionID, expectedReceiptRevision)
	fmt.Printf("LIVE_PROVIDER_CANARY_RECEIPT_SHAPE=decode_valid=%t,accepted_session_match=%t,revision_contract_match=%t\n", receiptDecoded, acceptedSessionMatch, receiptContractMatch)
	if acceptedSessionMatch {
		result.Turns = 1
		result.ReceiptOperationID = receipt.OperationID != ""
	}
	if !receiptContractMatch {
		result.StopReason = "SEND_ACKNOWLEDGEMENT_REJECTED_NO_REPLAY"
		return result
	}

	var primaryProjection []liveCorrelationProjection
	classification := "ASSISTANT_COMPLETION_TIMEOUT"
	deadline := time.NewTimer(45 * time.Second)
	defer deadline.Stop()
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	for {
		rawHistory, err := liveReadCorrelationHistory(ctx, primary, sessionID)
		if err != nil {
			result.StopReason = "PRIMARY_HISTORY_REJECTED"
			return result
		}
		primaryProjection, err = projectLiveCorrelationHistory(rawHistory, sessionID, 200)
		if err != nil {
			result.StopReason = "PRIMARY_PROJECTION_REJECTED"
			return result
		}
		proven, currentClassification := classifyLiveCorrelationObservation(primaryProjection, inputID, "Synthetic Supervisor correlation probe. Reply exactly: CORRELATION_OK")
		classification = currentClassification
		if proven || currentClassification != "ASSISTANT_COMPLETION_PENDING" {
			break
		}
		select {
		case <-ctx.Done():
			result.StopReason = classification
			return result
		case <-deadline.C:
			result.StopReason = "ASSISTANT_COMPLETION_TIMEOUT"
			if classification == "MARKED_USER_INPUT_PENDING" {
				result.StopReason = "MARKED_USER_INPUT_MISSING"
			}
			return result
		case <-ticker.C:
		}
	}

	mirror, closeMirror, err := connect()
	if err != nil {
		result.StopReason = "MIRROR_CONNECTION_REJECTED"
		return result
	}
	defer closeMirror()
	rawMirror, err := liveReadCorrelationHistory(ctx, mirror, sessionID)
	if err != nil {
		result.StopReason = "MIRROR_HISTORY_REJECTED"
		return result
	}
	mirrorProjection, err := projectLiveCorrelationHistory(rawMirror, sessionID, 200)
	if err != nil {
		result.StopReason = "MIRROR_PROJECTION_REJECTED"
		return result
	}
	result.MirrorsIdentical = reflect.DeepEqual(primaryProjection, mirrorProjection)
	result.CorrelationProven, result.StopReason = proveLiveCorrelation(primaryProjection, mirrorProjection, inputID, "Synthetic Supervisor correlation probe. Reply exactly: CORRELATION_OK")
	return result
}

func liveCorrelationReceiptMatches(raw json.RawMessage, sessionID string, expectedRevision uint64) (liveCorrelationReceipt, bool, bool, bool) {
	var receipt liveCorrelationReceipt
	decoded := decodeStrict(raw, &receipt) == nil
	acceptedSessionMatch := decoded && receipt.Accepted && receipt.SessionID == sessionID
	contractMatch := acceptedSessionMatch && receipt.StateRevision == expectedRevision && (receipt.OperationID == "" || validateIdentifier(receipt.OperationID, 256))
	return receipt, decoded, acceptedSessionMatch, contractMatch
}

func liveReadCorrelationHistory(ctx context.Context, connection *Connection, sessionID string) (json.RawMessage, error) {
	raw, _, err := connection.call(ctx, "session/messages", struct {
		SessionID string `json:"sessionId"`
		Limit     int    `json:"limit"`
	}{SessionID: sessionID, Limit: 100}, metadataReadTimeout)
	return raw, err
}

func liveCorrelationInputID() (string, error) {
	data := make([]byte, 16)
	if _, err := rand.Read(data); err != nil {
		return "", err
	}
	data[6] = data[6]&0x0f | 0x40
	data[8] = data[8]&0x3f | 0x80
	encoded := hex.EncodeToString(data)
	return strings.Join([]string{encoded[0:8], encoded[8:12], encoded[12:16], encoded[16:20], encoded[20:32]}, "-"), nil
}

var liveJSONDiagnosticFields = map[string]bool{
	"$":          true,
	"$.settings": true, "$.settings.mode": true, "$.settings.mode.current": true,
	"$.settings.model": true, "$.settings.model.available": true,
	"$.settings.model.current": true, "$.settings.model.current.providerId": true,
	"$.settings.model.current.modelId": true, "$.settings.model.current.options": true,
	"$.settings.model.lastUsed": true, "$.settings.model.lastUsed.providerId": true,
	"$.settings.model.lastUsed.modelId": true,
	"$.settings.permission":             true, "$.settings.permission.mode": true,
	"$.settings.thoughtLevel": true, "$.settings.thoughtLevel.available": true,
	"$.settings.thoughtLevel.current": true, "$.settings.thoughtLevel.enabled": true,
	"$.session": true, "$.session.sessionId": true, "$.session.status": true,
	"$.session.createdAt": true, "$.session.updatedAt": true,
	"$.session.workspace": true, "$.session.workspace.workspacePath": true,
	"$.session.workspace.workspaceKey": true,
	"$.protocol":                       true, "$.protocol.version": true, "$.protocol.name": true,
	"$.projection": true, "$.projection.sessionId": true, "$.projection.status": true,
	"$.projection.turnCount": true, "$.runtime": true, "$.runtime.stateRevision": true,
}

func logLiveJSONPaths(label string, raw json.RawMessage) {
	var value any
	if json.Unmarshal(raw, &value) != nil {
		fmt.Printf("%s=invalid_json\n", label)
		return
	}
	visited := 0
	var walk func(string, any, int)
	walk = func(path string, current any, depth int) {
		if visited >= 128 || !liveJSONDiagnosticFields[path] {
			return
		}
		visited++
		switch typed := current.(type) {
		case map[string]any:
			fmt.Printf("%s=path=%s,type=object,fields=%d\n", label, path, len(typed))
			if depth < 4 {
				for name, child := range typed {
					walk(path+"."+name, child, depth+1)
				}
			}
		case []any:
			fmt.Printf("%s=path=%s,type=array,rows=%d\n", label, path, len(typed))
		default:
			fmt.Printf("%s=path=%s,type=%T\n", label, path, current)
		}
	}
	walk("$", value, 0)
}

func logLiveModelSelectionShape(snapshot json.RawMessage, selection ModelSelection, selectionErr error, inventoryMatch bool) {
	root := make(map[string]json.RawMessage)
	settings := make(map[string]json.RawMessage)
	model := make(map[string]json.RawMessage)
	_ = json.Unmarshal(snapshot, &root)
	_ = json.Unmarshal(root["settings"], &settings)
	_ = json.Unmarshal(settings["model"], &model)
	availableRows := -1
	var available []json.RawMessage
	if json.Unmarshal(model["available"], &available) == nil {
		availableRows = len(available)
	}
	var decoded ModelSelection
	decodeValid := decodeStrict(model["current"], &decoded) == nil
	fmt.Printf("LIVE_MODEL_SELECTION_SHAPE=settings=%s,model=%s,current=%s,available=%s,available_rows=%d,decode_valid=%t,provider_rule=%t,model_rule=%t,reasoning_rule=%t,selection_valid=%t,inventory_match=%t\n",
		liveJSONKind(root["settings"]), liveJSONKind(settings["model"]), liveJSONKind(model["current"]), liveJSONKind(model["available"]), availableRows,
		decodeValid, modelIDPattern.MatchString(decoded.ProviderID), modelIDPattern.MatchString(decoded.ModelID), liveReasoningRuleValid(decoded), selectionErr == nil, inventoryMatch)
}

func liveReasoningRuleValid(selection ModelSelection) bool {
	return selection.Options.ReasoningLevel == "" || validateIdentifier(selection.Options.ReasoningLevel, 128)
}

func liveModelSelectionValid(selection ModelSelection) bool {
	return modelIDPattern.MatchString(selection.ProviderID) && modelIDPattern.MatchString(selection.ModelID) && liveReasoningRuleValid(selection)
}

func liveJSONKind(raw json.RawMessage) string {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return "missing"
	}
	switch trimmed[0] {
	case '{':
		return "object"
	case '[':
		return "array"
	case '"':
		return "string"
	case 't', 'f':
		return "boolean"
	case 'n':
		return "null"
	default:
		return "number_or_invalid"
	}
}

func liveCurrentModelSelection(snapshot json.RawMessage) (ModelSelection, error) {
	current := make(map[string]json.RawMessage)
	if json.Unmarshal(snapshot, &current) != nil || current == nil {
		return ModelSelection{}, errors.New("invalid runtime snapshot")
	}
	for _, name := range []string{"settings", "model"} {
		encoded, found := current[name]
		if !found || json.Unmarshal(encoded, &current) != nil || current == nil {
			return ModelSelection{}, errors.New("current model path invalid")
		}
	}
	if encoded, found := current["current"]; found {
		var selection ModelSelection
		if decodeStrict(encoded, &selection) != nil || !liveModelSelectionValid(selection) {
			return ModelSelection{}, errors.New("current model invalid")
		}
		return selection, nil
	}
	encoded, found := current["lastUsed"]
	if !found {
		return ModelSelection{}, errors.New("current and restored model absent")
	}
	var restored ModelSelection
	if decodeStrict(encoded, &restored) != nil || !liveModelSelectionValid(restored) || restored.Options != (ModelOptions{}) {
		return ModelSelection{}, errors.New("restored model invalid")
	}
	return liveRestoredModelSelection(snapshot, restored)
}

func liveRestoredModelSelection(snapshot json.RawMessage, restored ModelSelection) (ModelSelection, error) {
	current := make(map[string]json.RawMessage)
	if json.Unmarshal(snapshot, &current) != nil {
		return ModelSelection{}, errors.New("invalid runtime snapshot")
	}
	for _, name := range []string{"settings", "model"} {
		if json.Unmarshal(current[name], &current) != nil || current == nil {
			return ModelSelection{}, errors.New("restored model inventory path invalid")
		}
	}
	var available []map[string]json.RawMessage
	if json.Unmarshal(current["available"], &available) != nil || len(available) == 0 || len(available) > maxMessages {
		return ModelSelection{}, errors.New("restored model inventory absent")
	}
	matches := 0
	var selection ModelSelection
	for _, row := range available {
		var ref ModelSelection
		if decodeStrict(row["ref"], &ref) != nil {
			return ModelSelection{}, errors.New("restored model inventory ref invalid")
		}
		if ref.ProviderID != restored.ProviderID || ref.ModelID != restored.ModelID {
			continue
		}
		var reasoning map[string]json.RawMessage
		if json.Unmarshal(row["reasoning"], &reasoning) != nil {
			return ModelSelection{}, errors.New("restored model reasoning invalid")
		}
		var defaultLevel string
		if encoded, found := reasoning["defaultLevel"]; found && json.Unmarshal(encoded, &defaultLevel) != nil {
			return ModelSelection{}, errors.New("restored model default reasoning invalid")
		}
		selection = restored
		selection.Options.ReasoningLevel = defaultLevel
		if liveModelInventoryConfirms(snapshot, selection) {
			matches++
		}
	}
	if matches != 1 {
		return ModelSelection{}, errors.New("restored model inventory association unproven")
	}
	return selection, nil
}

func liveModelInventoryConfirms(snapshot json.RawMessage, selection ModelSelection) bool {
	var current map[string]json.RawMessage
	if json.Unmarshal(snapshot, &current) != nil || current == nil {
		return false
	}
	for _, name := range []string{"settings", "model"} {
		encoded, found := current[name]
		if !found || json.Unmarshal(encoded, &current) != nil || current == nil {
			return false
		}
	}
	encoded, found := current["available"]
	if !found {
		return false
	}
	var available []map[string]json.RawMessage
	if json.Unmarshal(encoded, &available) != nil || len(available) == 0 || len(available) > maxMessages {
		return false
	}
	matches := 0
	for _, row := range available {
		encodedRef, found := row["ref"]
		if !found {
			return false
		}
		var ref ModelSelection
		if decodeStrict(encodedRef, &ref) != nil || !liveModelSelectionValid(ref) {
			return false
		}
		if ref.ProviderID != selection.ProviderID || ref.ModelID != selection.ModelID {
			continue
		}
		encodedReasoning, found := row["reasoning"]
		if !found {
			return false
		}
		var reasoning map[string]json.RawMessage
		if json.Unmarshal(encodedReasoning, &reasoning) != nil || reasoning == nil {
			return false
		}
		encodedLevels, found := reasoning["levels"]
		if !found {
			return false
		}
		var levels []map[string]json.RawMessage
		if json.Unmarshal(encodedLevels, &levels) != nil || len(levels) > maxMessages {
			return false
		}
		levelMatched := selection.Options.ReasoningLevel == "" && len(levels) == 0
		seen := make(map[string]struct{}, len(levels))
		for _, level := range levels {
			encodedValue, valueFound := level["value"]
			encodedLabel, labelFound := level["label"]
			var value, label string
			if !valueFound || !labelFound || json.Unmarshal(encodedValue, &value) != nil || json.Unmarshal(encodedLabel, &label) != nil || value != label || !validateIdentifier(value, 128) {
				return false
			}
			if _, duplicate := seen[value]; duplicate {
				return false
			}
			seen[value] = struct{}{}
			if value == selection.Options.ReasoningLevel {
				levelMatched = true
			}
		}
		if levelMatched {
			matches++
		}
	}
	return matches == 1
}

func classifyLiveMessageParentTurn(history []liveCorrelationProjection, marker string) (bool, string) {
	matchingUsers := make([]liveCorrelationProjection, 0, 1)
	matchingResponses := make([]liveCorrelationProjection, 0, 1)
	markerParts := []MessagePart{{Type: "text", Text: marker}}
	responseParts := []MessagePart{{Type: "text", Text: "CORRELATION_OK"}}
	for _, message := range history {
		if message.Role == "user" && reflect.DeepEqual(message.Parts, markerParts) {
			matchingUsers = append(matchingUsers, message)
		}
		if message.Role == "assistant" && reflect.DeepEqual(message.Parts, responseParts) {
			matchingResponses = append(matchingResponses, message)
		}
	}
	if len(matchingUsers) != 1 {
		if len(matchingUsers) == 0 {
			return false, "MARKED_USER_MESSAGE_MISSING"
		}
		return false, "DUPLICATE_MARKED_USER_MESSAGE"
	}
	if len(matchingResponses) != 1 {
		if len(matchingResponses) == 0 {
			return false, "CORRELATION_RESPONSE_MISSING"
		}
		return false, "DUPLICATE_CORRELATION_RESPONSE"
	}
	if matchingResponses[0].Failed {
		return false, "ASSISTANT_TURN_FAILED"
	}
	if !matchingResponses[0].Completed {
		return false, "ASSISTANT_COMPLETION_PENDING"
	}
	linked := make([]liveCorrelationProjection, 0, 1)
	for _, message := range history {
		if message.Role == "assistant" && message.ParentMessageID == matchingUsers[0].MessageID {
			linked = append(linked, message)
		}
	}
	if len(linked) != 1 || linked[0].MessageID != matchingResponses[0].MessageID {
		if len(linked) == 0 {
			return false, "ASSISTANT_PARENT_MESSAGE_ID_MISMATCH"
		}
		if len(linked) > 1 {
			return false, "DUPLICATE_ASSISTANT_PARENT_LINK"
		}
		return false, "UNRELATED_ASSISTANT_ACCEPTANCE"
	}
	return true, "CORRELATION_PROVEN"
}

func classifyLiveCorrelationObservation(history []liveCorrelationProjection, inputID, marker string) (bool, string) {
	proven, reason := classifyLiveCorrelationTurn(history, inputID, marker)
	switch reason {
	case "MARKED_USER_INPUT_MISSING":
		return false, "MARKED_USER_INPUT_PENDING"
	case "ASSISTANT_PARENT_MESSAGE_ID_MISMATCH":
		for _, message := range history {
			if message.Role != "user" || message.Metadata.InputID != inputID {
				continue
			}
			for _, assistant := range history {
				if assistant.Role != "assistant" || assistant.ParentMessageID != message.MessageID {
					continue
				}
				if assistant.Failed {
					return false, "ASSISTANT_TURN_FAILED"
				}
				if assistant.Completed {
					return false, reason
				}
				return false, "ASSISTANT_COMPLETION_PENDING"
			}
		}
		return false, "ASSISTANT_COMPLETION_PENDING"
	default:
		return proven, reason
	}
}

func projectLiveCorrelationHistory(raw json.RawMessage, sessionID string, limit int) ([]liveCorrelationProjection, error) {
	visible, err := decodeMessageHistory(raw, sessionID, limit)
	if err != nil {
		return nil, err
	}
	var envelope struct {
		Messages []wireMessage `json:"messages"`
	}
	if decodeStrict(raw, &envelope) != nil {
		return nil, errors.New("invalid correlation history")
	}
	projection := make([]liveCorrelationProjection, 0, len(visible))
	for _, row := range envelope.Messages {
		if len(projection) >= len(visible) || visible[len(projection)].MessageID != row.Info.MessageID {
			continue
		}
		message := visible[len(projection)]
		item := liveCorrelationProjection{MessageID: message.MessageID, Role: message.Role, Parts: message.Parts, Metadata: message.Metadata}
		if row.Info.Role == "assistant" {
			if json.Unmarshal(row.Info.ParentMessageID, &item.ParentMessageID) != nil || !validateIdentifier(item.ParentMessageID, 256) {
				return nil, errors.New("invalid assistant parent identity")
			}
			var times struct {
				Created   int64 `json:"created"`
				Completed int64 `json:"completed"`
			}
			if decodeStrict(row.Info.Time, &times) != nil || times.Created < 0 || times.Completed < 0 {
				return nil, errors.New("invalid assistant completion metadata")
			}
			item.Completed = times.Completed > 0
			item.Failed = len(row.Info.Error) > 0 && !bytes.Equal(bytes.TrimSpace(row.Info.Error), []byte("null"))
		}
		projection = append(projection, item)
	}
	if len(projection) != len(visible) {
		return nil, errors.New("correlation projection mismatch")
	}
	return projection, nil
}

func classifyLiveCorrelationTurn(history []liveCorrelationProjection, inputID, marker string) (bool, string) {
	matchingUsers := make([]liveCorrelationProjection, 0, 1)
	for _, message := range history {
		if message.Role == "user" && message.Metadata.InputID == inputID {
			matchingUsers = append(matchingUsers, message)
		}
	}
	if len(matchingUsers) == 0 {
		return false, "MARKED_USER_INPUT_MISSING"
	}
	if len(matchingUsers) != 1 {
		return false, "DUPLICATE_MARKED_USER_INPUT"
	}
	if !reflect.DeepEqual(matchingUsers[0].Parts, []MessagePart{{Type: "text", Text: marker}}) {
		return false, "MARKED_USER_CONTENT_CHANGED"
	}
	linked := make([]liveCorrelationProjection, 0, 1)
	for _, message := range history {
		if message.Role == "assistant" && message.ParentMessageID == matchingUsers[0].MessageID {
			linked = append(linked, message)
		}
	}
	if len(linked) == 0 {
		return false, "ASSISTANT_PARENT_MESSAGE_ID_MISMATCH"
	}
	if len(linked) != 1 {
		return false, "DUPLICATE_ASSISTANT_PARENT_LINK"
	}
	if linked[0].Failed {
		return false, "ASSISTANT_TURN_FAILED"
	}
	if !linked[0].Completed {
		return false, "ASSISTANT_COMPLETION_PENDING"
	}
	if !reflect.DeepEqual(linked[0].Parts, []MessagePart{{Type: "text", Text: "CORRELATION_OK"}}) {
		return false, "ASSISTANT_CONTENT_CHANGED"
	}
	return true, "CORRELATION_PROVEN"
}

func proveLiveCorrelation(primary, mirror []liveCorrelationProjection, inputID, marker string) (bool, string) {
	primaryProven, reason := classifyLiveCorrelationTurn(primary, inputID, marker)
	if !primaryProven {
		return false, reason
	}
	if !reflect.DeepEqual(primary, mirror) {
		return false, "MIRROR_PROJECTION_MISMATCH"
	}
	return true, "CORRELATION_PROVEN"
}

func TestLiveCorrelationCurrentModelMustMatchSnapshotInventory(t *testing.T) {
	snapshot := json.RawMessage(`{"messages":[{"private":"not projected"}],"settings":{"model":{"current":{"providerId":"provider/fixture","modelId":"model/fixture","options":{"reasoningLevel":"high"}},"available":[{"ref":{"providerId":"provider/fixture","modelId":"model/fixture"},"reasoning":{"levels":[{"value":"medium","label":"medium"},{"value":"high","label":"high"}],"defaultLevel":"high"},"private":"not projected"}]}}}`)
	selection, err := liveCurrentModelSelection(snapshot)
	if err != nil || selection.ProviderID != "provider/fixture" || selection.ModelID != "model/fixture" || selection.Options.ReasoningLevel != "high" || !liveModelInventoryConfirms(snapshot, selection) {
		t.Fatalf("current model proof = %#v, %v", selection, err)
	}
	selection.ModelID = "model/other"
	if liveModelInventoryConfirms(snapshot, selection) {
		t.Fatal("substituted a model outside the current runtime selection")
	}
}

func TestLiveCorrelationCurrentModelAcceptsExactPublicReasoningLevel(t *testing.T) {
	snapshot := json.RawMessage(`{"settings":{"model":{"current":{"providerId":"provider/fixture","modelId":"model/fixture","options":{"reasoningLevel":"max"}},"available":[{"ref":{"providerId":"provider/fixture","modelId":"model/fixture"},"reasoning":{"levels":[{"value":"max","label":"max"}]}}]}}}`)
	selection, err := liveCurrentModelSelection(snapshot)
	if err != nil || selection.Options.ReasoningLevel != "max" || selection.validate() == nil || !liveModelInventoryConfirms(snapshot, selection) {
		t.Fatalf("exact public reasoning proof = %#v, %v", selection, err)
	}
	selection.Options.ReasoningLevel = "high"
	if liveModelInventoryConfirms(snapshot, selection) {
		t.Fatal("substituted a reasoning level outside the current runtime selection")
	}
}

func liveCorrelationFixture(inputID, parentID, response string) []liveCorrelationProjection {
	return []liveCorrelationProjection{
		{MessageID: "msg_fixture_user", Role: "user", Parts: []MessagePart{{Type: "text", Text: "Synthetic Supervisor correlation probe. Reply exactly: CORRELATION_OK"}}, Metadata: MessageMetadata{InputID: inputID, QueryID: "query_fixture"}},
		{MessageID: "msg_fixture_assistant", Role: "assistant", Parts: []MessagePart{{Type: "text", Text: response}}, ParentMessageID: parentID, Completed: true},
	}
}

func TestLiveCorrelationReceiptUsesSnapshotRevisionWithoutOperationID(t *testing.T) {
	next, err := nextSnapshotRevision(json.RawMessage(`{"runtime":{"stateRevision":41}}`))
	if err != nil || next != 42 {
		t.Fatalf("snapshot revision proof = %d, %v", next, err)
	}
	if _, err := nextSnapshotRevision(json.RawMessage(`{"runtime":{"stateRevision":18446744073709551615}}`)); err == nil {
		t.Fatal("snapshot revision overflow was accepted")
	}
	raw := json.RawMessage(`{"accepted":true,"sessionId":"sess_fixture","stateRevision":42}`)
	_, decoded, accepted, matched := liveCorrelationReceiptMatches(raw, "sess_fixture", next)
	if !decoded || !accepted || !matched {
		t.Fatalf("valid operation-ID-free receipt = %t, %t, %t", decoded, accepted, matched)
	}
	_, decoded, accepted, matched = liveCorrelationReceiptMatches(raw, "sess_fixture", next+1)
	if !decoded || !accepted || matched {
		t.Fatalf("receipt revision mismatch = %t, %t, %t", decoded, accepted, matched)
	}
}

func TestLiveCorrelationProjectionUsesOnlyBoundedParentAndCompletionFields(t *testing.T) {
	user := nestedInfo("user")
	user["messageId"] = "msg_fixture_user"
	user["metadata"] = map[string]any{"inputId": "input_fixture", "queryId": "query_fixture", "operationId": "op_fixture_independent", "privateDetail": "not projected"}
	assistant := nestedInfo("assistant")
	assistant["messageId"] = "msg_assistant"
	assistant["parentMessageId"] = "msg_fixture_user"
	assistant["time"] = map[string]any{"created": 1, "completed": 2}
	assistant["error"] = nil
	history := nestedHistory(t, []any{
		nestedRow(user, []any{map[string]any{"type": "text", "text": "Synthetic Supervisor correlation probe. Reply exactly: CORRELATION_OK"}}),
		nestedRow(assistant, []any{map[string]any{"type": "text", "text": "CORRELATION_OK"}}),
	})
	projection, err := projectLiveCorrelationHistory(history, "sess_fixture", 2)
	if err != nil || len(projection) != 2 || projection[1].ParentMessageID != "msg_fixture_user" || !projection[1].Completed || projection[1].Failed {
		t.Fatalf("bounded parent projection = %#v, %v", projection, err)
	}
	proven, reason := proveLiveCorrelation(projection, projection, "input_fixture", "Synthetic Supervisor correlation probe. Reply exactly: CORRELATION_OK")
	if !proven || reason != "CORRELATION_PROVEN" {
		t.Fatalf("matching projection proof = %t, %s", proven, reason)
	}
}

func TestLiveCorrelationProofRejectsNonExactOrDivergentObservations(t *testing.T) {
	const marker = "Synthetic Supervisor correlation probe. Reply exactly: CORRELATION_OK"
	t.Run("independent operation does not correlate", func(t *testing.T) {
		primary := liveCorrelationFixture("input_fixture", "msg_user_for_another_operation", "CORRELATION_OK")
		if proven, reason := proveLiveCorrelation(primary, primary, "input_fixture", marker); proven || reason != "ASSISTANT_PARENT_MESSAGE_ID_MISMATCH" {
			t.Fatalf("independent operation = %t, %s", proven, reason)
		}
	})
	t.Run("missing user input identity", func(t *testing.T) {
		primary := liveCorrelationFixture("input_fixture", "msg_fixture_user", "CORRELATION_OK")
		if proven, reason := proveLiveCorrelation(primary, primary, "input_missing", marker); proven || reason != "MARKED_USER_INPUT_MISSING" {
			t.Fatalf("missing identity = %t, %s", proven, reason)
		}
	})
	t.Run("duplicate marked user", func(t *testing.T) {
		primary := liveCorrelationFixture("input_fixture", "msg_fixture_user", "CORRELATION_OK")
		duplicate := primary[0]
		duplicate.MessageID = "msg_duplicate"
		primary = append(primary, duplicate)
		if proven, reason := proveLiveCorrelation(primary, primary, "input_fixture", marker); proven || reason != "DUPLICATE_MARKED_USER_INPUT" {
			t.Fatalf("duplicate user = %t, %s", proven, reason)
		}
	})
	t.Run("duplicate assistant link", func(t *testing.T) {
		primary := liveCorrelationFixture("input_fixture", "msg_fixture_user", "CORRELATION_OK")
		duplicate := primary[1]
		duplicate.MessageID = "msg_duplicate"
		primary = append(primary, duplicate)
		if proven, reason := proveLiveCorrelation(primary, primary, "input_fixture", marker); proven || reason != "DUPLICATE_ASSISTANT_PARENT_LINK" {
			t.Fatalf("duplicate assistant = %t, %s", proven, reason)
		}
	})
	t.Run("changed assistant content", func(t *testing.T) {
		primary := liveCorrelationFixture("input_fixture", "msg_fixture_user", "CORRELATION_CHANGED")
		if proven, reason := proveLiveCorrelation(primary, primary, "input_fixture", marker); proven || reason != "ASSISTANT_CONTENT_CHANGED" {
			t.Fatalf("changed assistant = %t, %s", proven, reason)
		}
	})
	t.Run("divergent mirror", func(t *testing.T) {
		primary := liveCorrelationFixture("input_fixture", "msg_fixture_user", "CORRELATION_OK")
		mirror := liveCorrelationFixture("input_fixture", "msg_fixture_user", "CORRELATION_CHANGED")
		if proven, reason := proveLiveCorrelation(primary, mirror, "input_fixture", marker); proven || reason != "MIRROR_PROJECTION_MISMATCH" {
			t.Fatalf("divergent mirror = %t, %s", proven, reason)
		}
	})
	t.Run("incomplete assistant", func(t *testing.T) {
		primary := liveCorrelationFixture("input_fixture", "msg_fixture_user", "CORRELATION_OK")
		primary[1].Completed = false
		if proven, reason := proveLiveCorrelation(primary, primary, "input_fixture", marker); proven || reason != "ASSISTANT_COMPLETION_PENDING" {
			t.Fatalf("incomplete assistant = %t, %s", proven, reason)
		}
	})
}

func TestLiveReadOnlyMessageParentProof(t *testing.T) {
	const marker = "Synthetic Supervisor correlation probe. Reply exactly: CORRELATION_OK"
	primary := liveCorrelationFixture("input_fixture", "msg_fixture_user", "CORRELATION_OK")
	proven, reason := classifyLiveMessageParentTurn(primary, marker)
	if !proven || reason != "CORRELATION_PROVEN" {
		t.Fatalf("message-parent proof = %t, %s", proven, reason)
	}
	tests := []struct {
		name   string
		mutate func([]liveCorrelationProjection)
		reason string
	}{
		{name: "independent parent", mutate: func(history []liveCorrelationProjection) { history[1].ParentMessageID = "msg_independent" }, reason: "ASSISTANT_PARENT_MESSAGE_ID_MISMATCH"},
		{name: "missing parent", mutate: func(history []liveCorrelationProjection) { history[1].ParentMessageID = "" }, reason: "ASSISTANT_PARENT_MESSAGE_ID_MISMATCH"},
		{name: "different response text", mutate: func(history []liveCorrelationProjection) { history[1].Parts[0].Text = "CORRELATION_CHANGED" }, reason: "CORRELATION_RESPONSE_MISSING"},
		{name: "different role", mutate: func(history []liveCorrelationProjection) { history[1].Role = "user" }, reason: "CORRELATION_RESPONSE_MISSING"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			history := liveCorrelationFixture("input_fixture", "msg_fixture_user", "CORRELATION_OK")
			test.mutate(history)
			if proven, reason := classifyLiveMessageParentTurn(history, marker); proven || reason != test.reason {
				t.Fatalf("rejection = %t, %s", proven, reason)
			}
		})
	}
	t.Run("different metadata breaks mirror equality", func(t *testing.T) {
		mirror := liveCorrelationFixture("input_fixture", "msg_fixture_user", "CORRELATION_OK")
		mirror[0].Metadata.QueryID = "query_different"
		proven, _ := classifyLiveMessageParentTurn(primary, marker)
		if !proven || reflect.DeepEqual(primary, mirror) {
			t.Fatal("metadata divergence was not independent of the parent link")
		}
	})
	t.Run("missing raw parent is rejected", func(t *testing.T) {
		assistant := nestedInfo("assistant")
		assistant["messageId"] = "msg_assistant"
		assistant["time"] = map[string]any{"created": 2, "completed": 3}
		assistant["error"] = nil
		raw := nestedHistory(t, []any{nestedRow(assistant, []any{map[string]any{"type": "text", "text": "CORRELATION_OK"}})})
		if projection, err := projectLiveCorrelationHistory(raw, "sess_fixture", 1); err == nil || projection != nil {
			t.Fatal("missing native parent identity was accepted")
		}
	})
}

func logLiveEventTypes(t *testing.T, ctx context.Context, connection *Connection, sessionID string) {
	t.Helper()
	raw, _, err := connection.call(ctx, "session/events", struct {
		SessionID string `json:"sessionId"`
		Limit     int    `json:"limit"`
	}{SessionID: sessionID, Limit: 200}, metadataReadTimeout)
	if err != nil {
		t.Log("NATIVE_EVENT_TYPES=unavailable")
		return
	}
	var envelope struct {
		Events []json.RawMessage `json:"events"`
	}
	if json.Unmarshal(raw, &envelope) != nil || envelope.Events == nil {
		t.Log("NATIVE_EVENT_TYPES=invalid_json")
		return
	}
	unique := make(map[string]struct{})
	invalid := 0
	for _, rawEvent := range envelope.Events {
		var fields map[string]json.RawMessage
		var eventType string
		if json.Unmarshal(rawEvent, &fields) != nil {
			invalid++
			continue
		}
		encoded, found := fields["type"]
		if !found || json.Unmarshal(encoded, &eventType) != nil || !validateIdentifier(eventType, 128) {
			invalid++
			continue
		}
		unique[eventType] = struct{}{}
	}
	t.Logf("NATIVE_EVENT_TYPES=rows=%d,distinct=%d,invalid=%d", len(envelope.Events), len(unique), invalid)
}

func logLiveMessageShape(t *testing.T, ctx context.Context, connection *Connection, sessionID string) {
	t.Helper()
	raw, _, err := connection.call(ctx, "session/messages", struct {
		SessionID string `json:"sessionId"`
		Limit     int    `json:"limit"`
	}{SessionID: sessionID, Limit: 200}, metadataReadTimeout)
	if err != nil {
		t.Logf("NATIVE_MESSAGE_SHAPE=unavailable")
		return
	}
	var generic any
	if err := json.Unmarshal(raw, &generic); err != nil {
		t.Logf("NATIVE_MESSAGE_SHAPE=invalid_json")
		return
	}
	switch value := generic.(type) {
	case []any:
		t.Logf("NATIVE_MESSAGE_SHAPE=array,count=%d", len(value))
	case map[string]any:
		messages, hasMessages := value["messages"]
		rows, array := messages.([]any)
		t.Logf("NATIVE_MESSAGE_SHAPE=object,fields=%d,has_messages=%t,is_array=%t,count=%d", len(value), hasMessages, array, len(rows))
		logLiveMessageRows(messages)
		logLiveMessageRows(messages)
	default:
		t.Logf("NATIVE_MESSAGE_SHAPE=%T", value)
	}
}

func logLiveMessageRows(messages any) {
	rows, ok := messages.([]any)
	if !ok {
		return
	}
	for index, row := range rows {
		fields, ok := row.(map[string]any)
		if !ok {
			continue
		}
		logLiveInfoVisibility(index, fields["info"])
		unknown := 0
		for name := range fields {
			switch name {
			case "messageId", "role", "parts", "synthetic", "visibility", "metadata":
			default:
				unknown++
			}
		}
		logLiveKnownMessageFields(index, fields)
		t := fmt.Sprintf("index=%d,id=%s,role=%s,parts=%s,metadata=%s,visibility=%s,synthetic=%s,unknown=%d", index, liveJSONFieldType(fields["messageId"]), liveJSONFieldType(fields["role"]), liveJSONFieldType(fields["parts"]), liveJSONFieldType(fields["metadata"]), liveJSONFieldType(fields["visibility"]), liveJSONFieldType(fields["synthetic"]), unknown)
		fmt.Printf("NATIVE_ROW_SCHEMA=%s\n", t)
		parts, ok := fields["parts"].([]any)
		if ok && len(parts) > 0 {
			fmt.Printf("NATIVE_PART_SCHEMA=index=%d,type=%T\n", index, parts[0])
			if part, ok := parts[0].(map[string]any); ok {
				fmt.Printf("NATIVE_PART_FIELDS=index=%d,type=%s,text=%s,count=%d\n", index, liveJSONFieldType(part["type"]), liveJSONFieldType(part["text"]), len(part))
			}
		}
	}
}

func liveJSONFieldType(value any) string {
	if value == nil {
		return "null"
	}
	return fmt.Sprintf("%T", value)
}

func logLiveKnownMessageFields(index int, fields map[string]any) {
	for _, name := range []string{"id", "message_id", "messageId", "messageID", "type", "kind", "role", "author", "actor", "sender", "source", "sessionId", "createdAt", "timestamp", "content", "visible", "isVisible", "synthetic", "isSynthetic", "visibility", "metadata"} {
		value, present := fields[name]
		if !present {
			continue
		}
		role := "not_known_role"
		if name == "type" || name == "role" || name == "kind" {
			switch value {
			case "user", "assistant", "human", "model":
				role = "known_role"
			}
		}
		fmt.Printf("NATIVE_KNOWN_FIELD=index=%d,name=%s,type=%s,role=%s\n", index, name, liveJSONFieldType(value), role)
	}
}

func logLiveInfoVisibility(index int, info any) {
	fields, ok := info.(map[string]any)
	if !ok {
		return
	}
	value, present := fields["visibility"]
	fmt.Printf("NATIVE_INFO_VISIBILITY=index=%d,present=%t,type=%T\n", index, present, value)
}

package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"time"

	"github.com/legioncodeinc/interstellar-supervisor/internal/nativeprotocol"
	"github.com/legioncodeinc/interstellar-supervisor/internal/workspace"
)

var (
	errNativeSetupObservation = errors.New("native setup observation rejected")
	errNativeSetupHistory     = errors.New("zero-turn history cannot prove bidirectional Desktop interaction")
)

type nativeSetupConnector func(context.Context, setupOptions) (nativeSetupConnection, error)

type nativeSetupConnection interface {
	Generation() uint64
	Workspace() nativeprotocol.WorkspaceBinding
	Capabilities(context.Context) (nativeprotocol.Capabilities, error)
	ListSessions(context.Context, nativeprotocol.WorkspaceBinding, int) ([]nativeprotocol.SessionSummary, error)
	LifecycleState(context.Context, string) (nativeprotocol.LifecycleState, error)
	EnsureReady(context.Context, string) error
	Messages(context.Context, string, int) ([]nativeprotocol.VisibleMessage, error)
	Events(context.Context, nativeprotocol.EventQuery) ([]nativeprotocol.ProtocolEvent, error)
	Send(context.Context, nativeprotocol.SendRequest) (nativeprotocol.SendReceipt, error)
	Close(context.Context) error
}

type nativeSetupVerificationHost struct {
	challenge  *desktopChallenge
	options    setupOptions
	connect    nativeSetupConnector
	connectErr error
	host       nativeSetupConnection
}

func newNativeSetupVerificationHost(options setupOptions, connect nativeSetupConnector) *nativeSetupVerificationHost {
	host := &nativeSetupVerificationHost{options: options, connect: connect}
	if connect == nil {
		host.options.workspace, host.connectErr = canonicalWorkspace(options.workspace)
		host.connect = connectNativeSetupHost
	}
	return host
}

func connectNativeSetupHost(ctx context.Context, options setupOptions) (nativeSetupConnection, error) {
	workspacePath := options.workspace
	binding := workspace.Binding{
		WorkspaceKey: options.hostWorkspaceKey,
		Workspace: workspace.Workspace{
			WorkspacePath: workspacePath,
			WorkspaceKey:  options.hostWorkspaceKey,
		},
		ConnectionGeneration: 1,
	}
	approvalPath := options.packageApprovalPath
	if approvalPath == "" {
		approvalPath = options.zcodeCommand + ".supervisor-approval.json"
	}
	host, err := hostFactoryWithPackage(options.zcodeCommand, approvalPath, options.packageMetadataPath)(ctx, binding)
	if err != nil {
		return nil, err
	}
	connection, ok := host.(nativeSetupConnection)
	if !ok {
		_ = host.Close(context.WithoutCancel(ctx))
		return nil, errNativeSetupObservation
	}
	if connection.Generation() != binding.ConnectionGeneration || connection.Workspace() != (nativeprotocol.WorkspaceBinding{WorkspacePath: workspacePath, WorkspaceKey: options.hostWorkspaceKey}) {
		_ = connection.Close(context.WithoutCancel(ctx))
		return nil, errNativeSetupObservation
	}
	return connection, nil
}

func (h *nativeSetupVerificationHost) binding() nativeprotocol.WorkspaceBinding {
	return nativeprotocol.WorkspaceBinding{WorkspacePath: h.options.workspace, WorkspaceKey: h.options.hostWorkspaceKey}
}

func (h *nativeSetupVerificationHost) connection(ctx context.Context) (nativeSetupConnection, error) {
	if h.host != nil {
		return h.host, nil
	}
	if h.connectErr != nil {
		return nil, h.connectErr
	}
	host, err := h.connect(ctx, h.options)
	if err != nil {
		if host != nil {
			_ = host.Close(context.WithoutCancel(ctx))
		}
		return nil, err
	}
	if host == nil {
		return nil, errNativeSetupObservation
	}
	h.host = host
	return host, nil
}

func (h *nativeSetupVerificationHost) VerifyProtocol(ctx context.Context) (int, string, map[string]bool, error) {
	host, err := h.connection(ctx)
	if err != nil {
		return 0, "", nil, err
	}
	versioned, ok := host.(interface{ PackageVersion() string })
	if !ok || versioned.PackageVersion() == "" {
		return 0, "", nil, errNativeSetupObservation
	}
	capabilities, err := host.Capabilities(ctx)
	if err != nil {
		return 0, "", nil, err
	}
	return 1, versioned.PackageVersion(), capabilities.Values, nil
}

func (h *nativeSetupVerificationHost) VerifyRecovery(ctx context.Context) error {
	host, err := h.connection(ctx)
	if err != nil {
		return err
	}
	before, err := host.LifecycleState(ctx, h.options.sessionID)
	if err != nil {
		return err
	}
	if before.SessionID != h.options.sessionID {
		return errNativeSetupObservation
	}
	if err := host.EnsureReady(ctx, h.options.sessionID); err != nil {
		return err
	}
	after, err := host.LifecycleState(ctx, h.options.sessionID)
	if err != nil {
		return err
	}
	if after.SessionID != h.options.sessionID || after.State != "ready" || after.LastError != nil || after.Generation == 0 || after.Revision == 0 || after.Generation < before.Generation || after.Revision < before.Revision {
		return errNativeSetupObservation
	}
	return nil
}

func (h *nativeSetupVerificationHost) VerifyDesktopAttachment(ctx context.Context) error {
	host, err := h.connection(ctx)
	if err != nil {
		return err
	}
	sessions, err := host.ListSessions(ctx, h.binding(), 200)
	if err != nil {
		return err
	}
	found := false
	for _, session := range sessions {
		if session.SessionID != h.options.sessionID || session.Workspace != h.binding() {
			continue
		}
		if found {
			return errNativeSetupObservation
		}
		found = true
	}
	if !found {
		return errNativeSetupObservation
	}
	return nil
}

const (
	maxNativeSetupIntentionalTurns = 2
	maxNativeSetupHistoryMessages  = 100
)

type nativeSetupTurn struct {
	user      nativeprotocol.VisibleMessage
	assistant nativeprotocol.VisibleMessage
}

func (h *nativeSetupVerificationHost) VerifyBidirectionalHistory(ctx context.Context) (bool, error) {
	host, err := h.connection(ctx)
	if err != nil {
		return false, err
	}
	if _, err := host.Messages(ctx, h.options.sessionID, maxNativeSetupHistoryMessages); err != nil {
		return false, err
	}
	if err := observeNativeSetupEvents(ctx, host, h.options.sessionID); err != nil {
		return false, err
	}
	if h.options.intentionalTurns < 0 || h.options.intentionalTurns > maxNativeSetupIntentionalTurns {
		return false, errNativeSetupHistory
	}
	if h.options.intentionalTurns == 0 {
		return false, nil
	}
	if h.challenge != nil {
		return h.checkDesktopProof(ctx, host)
	}
	for turn := 0; turn < h.options.intentionalTurns; turn++ {
		if err := h.verifyIntentionalTurn(ctx, host, turn); err != nil {
			return false, err
		}
	}
	return true, nil
}

func (h *nativeSetupVerificationHost) verifyIntentionalTurn(ctx context.Context, host nativeSetupConnection, turn int) error {
	state, err := host.LifecycleState(ctx, h.options.sessionID)
	if err != nil {
		return err
	}
	if state.SessionID != h.options.sessionID || state.State != "ready" || state.LastError != nil {
		return errNativeSetupObservation
	}
	nonce := make([]byte, 24)
	if _, err := rand.Read(nonce); err != nil {
		return errNativeSetupHistory
	}
	marker := fmt.Sprintf("Interstellar setup verification %d %s. Do not use any tools. Reply only with SETUP_OK.", turn+1, hex.EncodeToString(nonce))
	inputBytes := append([]byte(nil), nonce[:16]...)
	inputBytes[6] = inputBytes[6]&0x0f | 0x40
	inputBytes[8] = inputBytes[8]&0x3f | 0x80
	encodedInput := hex.EncodeToString(inputBytes)
	inputID := strings.Join([]string{encodedInput[0:8], encodedInput[8:12], encodedInput[12:16], encodedInput[16:20], encodedInput[20:32]}, "-")
	receipt, err := host.Send(ctx, nativeprotocol.SendRequest{
		RequireNextStateRevision: true,
		SessionID:                h.options.sessionID,
		InputID:                  inputID,
		Content:                  marker,
		ModelSelection:           nativeprotocol.ModelSelection{ProviderID: h.options.modelProvider, ModelID: h.options.modelID, Options: nativeprotocol.ModelOptions{ReasoningLevel: h.options.reasoningLevel}},
		ProviderRefreshReason:    "Interstellar setup bidirectional verification",
	})
	if err != nil {
		// An uncertain accepted-but-unconfirmed request must be reconciled, never replayed.
		return err
	}
	if !receipt.Accepted || receipt.SessionID != h.options.sessionID || receipt.StateRevision == 0 {
		return errNativeSetupHistory
	}
	afterReceipt, err := host.LifecycleState(ctx, h.options.sessionID)
	if err != nil {
		return err
	}
	// session/send acknowledges session state. Lifecycle revisions advance independently.
	if afterReceipt.SessionID != h.options.sessionID || (afterReceipt.State != "ready" && afterReceipt.State != "busy") || afterReceipt.LastError != nil || afterReceipt.Generation != state.Generation || afterReceipt.Revision < state.Revision {
		return errNativeSetupHistory
	}
	primary, err := awaitNativeSetupTurn(ctx, host, h.options.sessionID, marker, receipt.NativeOperationID, inputID)
	if err != nil {
		return err
	}
	if err := observeNativeSetupEvents(ctx, host, h.options.sessionID); err != nil {
		return err
	}
	secondary, err := h.connect(ctx, h.options)
	if err != nil {
		if secondary != nil && secondary != host {
			_ = secondary.Close(context.WithoutCancel(ctx))
		}
		return err
	}
	if secondary == nil || secondary == host {
		if secondary != nil && secondary != host {
			_ = secondary.Close(context.WithoutCancel(ctx))
		}
		return errNativeSetupHistory
	}
	defer func() { _ = secondary.Close(context.WithoutCancel(ctx)) }()
	if err := secondary.EnsureReady(ctx, h.options.sessionID); err != nil {
		return err
	}
	mirrored, err := awaitNativeSetupTurn(ctx, secondary, h.options.sessionID, marker, receipt.NativeOperationID, inputID)
	if err != nil {
		return err
	}
	if err := observeNativeSetupEvents(ctx, secondary, h.options.sessionID); err != nil {
		return err
	}
	if !reflect.DeepEqual(primary, mirrored) {
		return errNativeSetupHistory
	}
	return nil
}

func observeNativeSetupEvents(ctx context.Context, host nativeSetupConnection, sessionID string) error {
	query := nativeprotocol.EventQuery{SessionID: sessionID, Limit: 200}
	if source, ok := host.(interface {
		EventCursor(string) (nativeprotocol.EventCursor, bool)
	}); ok {
		if cursor, exists := source.EventCursor(sessionID); exists {
			query.AfterSeq = &cursor.Seq
		}
	}
	events, err := host.Events(ctx, query)
	if err != nil {
		return err
	}
	for _, event := range events {
		if event.SessionID != sessionID {
			return errNativeSetupObservation
		}
	}
	return nil
}

func awaitNativeSetupTurn(ctx context.Context, host nativeSetupConnection, sessionID, marker, operationID, inputID string) (nativeSetupTurn, error) {
	for {
		select {
		case <-ctx.Done():
			return nativeSetupTurn{}, errNativeSetupHistory
		default:
		}
		messages, err := host.Messages(ctx, sessionID, maxNativeSetupHistoryMessages)
		if err != nil {
			return nativeSetupTurn{}, err
		}
		turn, complete, err := observeNativeSetupTurnWithInput(messages, marker, operationID, inputID)
		if err != nil {
			return nativeSetupTurn{}, err
		}
		if complete {
			return turn, nil
		}
		select {
		case <-ctx.Done():
			return nativeSetupTurn{}, errNativeSetupHistory
		case <-time.After(250 * time.Millisecond):
		}
	}
}

func observeNativeSetupTurn(messages []nativeprotocol.VisibleMessage, marker, operationID string) (nativeSetupTurn, bool, error) {
	return observeNativeSetupTurnWithInput(messages, marker, operationID, "")
}

func observeNativeSetupTurnWithInput(messages []nativeprotocol.VisibleMessage, marker, operationID, inputID string) (nativeSetupTurn, bool, error) {
	var turn nativeSetupTurn
	markerFound := false
	users, assistants := 0, 0
	for _, message := range messages {
		text := nativeSetupMessageText(message)
		if text == marker {
			users++
			if message.Role != "user" || operationID == "" && message.Metadata.InputID != inputID {
				return nativeSetupTurn{}, false, errNativeSetupHistory
			}
			markerFound = true
			turn.user = message
		} else if markerFound && message.Role == "assistant" {
			correlated := message.Metadata.OperationID == operationID && operationID != ""
			if operationID == "" {
				correlated = message.ParentMessageID != "" && message.ParentMessageID == turn.user.MessageID
			}
			if correlated {
				if message.Failed {
					return nativeSetupTurn{}, false, errNativeSetupHistory
				}
				assistants++
				turn.assistant = message
			}
		}
	}
	if users > 1 || assistants > 1 {
		return nativeSetupTurn{}, false, errNativeSetupHistory
	}
	if users != 1 {
		return nativeSetupTurn{}, false, nil
	}
	if assistants == 1 && (turn.user.MessageID == "" || turn.assistant.MessageID == "") {
		return nativeSetupTurn{}, false, errNativeSetupHistory
	}
	return turn, assistants == 1 && turn.assistant.Completed && strings.TrimSpace(nativeSetupMessageText(turn.assistant)) != "", nil
}

func nativeSetupMessageText(message nativeprotocol.VisibleMessage) string {
	var text strings.Builder
	for _, part := range message.Parts {
		if part.Type == "text" {
			text.WriteString(part.Text)
		}
	}
	return text.String()
}

func (h *nativeSetupVerificationHost) Close(ctx context.Context) error {
	if h.host == nil {
		return nil
	}
	host := h.host
	h.host = nil
	return host.Close(ctx)
}

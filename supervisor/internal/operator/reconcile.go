package operator

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/legioncodeinc/interstellar-supervisor/internal/api"
	"github.com/legioncodeinc/interstellar-supervisor/internal/store"
	"github.com/legioncodeinc/interstellar-supervisor/internal/workspace"
)

type InspectOptions struct {
	StateRoot    string
	WorkspaceKey string
	MessageID    string
	IncludeBody  bool
}

type Inspection struct {
	SchemaVersion int                       `json:"schemaVersion"`
	Message       workspace.MessageMetadata `json:"message"`
	Body          *string                   `json:"body,omitempty"`
	NativeProof   string                    `json:"nativeProof"`
}

type ResolutionReceipt struct {
	SchemaVersion     int    `json:"schemaVersion"`
	Operation         string `json:"operation"`
	ReceiptID         string `json:"receiptId"`
	MessageID         string `json:"messageId"`
	WorkspaceKey      string `json:"workspaceKey"`
	Resolution        string `json:"resolution"`
	NativeOperationID string `json:"nativeOperationId"`
	NativeSessionID   string `json:"nativeSessionId"`
	NativeGeneration  uint64 `json:"nativeGeneration"`
	NativeRevision    uint64 `json:"nativeRevision"`
	HistoryObserved   bool   `json:"historyObserved"`
	HistorySHA256     string `json:"historySha256"`
	ReceiptHash       string `json:"receiptHash"`
}

type ResolveOptions struct {
	StateRoot    string
	WorkspaceKey string
	MessageID    string
	ReceiptPath  string
	Apply        bool
}

type OperationResult struct {
	SchemaVersion int       `json:"schemaVersion"`
	Operation     string    `json:"operation"`
	State         string    `json:"state"`
	Applied       bool      `json:"applied"`
	MessageID     string    `json:"messageId"`
	WorkspaceKey  string    `json:"workspaceKey"`
	CreatedAt     time.Time `json:"createdAt"`
	NativeAction  Effect    `json:"nativeAction"`
}

func openState(root string) (*store.Store, error) {
	info, err := os.Lstat(root)
	if err != nil || info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return nil, api.Reject("storageRejected")
	}
	state, err := store.Open(root)
	if err != nil {
		return nil, api.Reject("storageRejected")
	}
	return state, nil
}

func loadMessage(state *store.Store, workspaceKey, messageID string) (workspace.Message, string, error) {
	var empty workspace.Message
	if workspaceKey == "" || messageID == "" || !strings.HasPrefix(messageID, "msg_") {
		return empty, "", api.Reject("invalidArguments")
	}
	root := "projects/" + workspaceKey + "/mailboxes"
	sessions, err := state.List(root)
	if err != nil {
		return empty, "", api.Reject("targetUnknown")
	}
	found := false
	var selected workspace.Message
	var selectedPath string
	for _, session := range sessions {
		if !session.Directory {
			continue
		}
		path := root + "/" + session.Name + "/" + messageID + ".json"
		var message workspace.Message
		if err := state.ReadJSON(path, &message); err != nil {
			if store.IsNotFound(err) {
				continue
			}
			return empty, "", api.Reject("storageRejected")
		}
		if found || message.SchemaVersion != 1 || message.MessageID != messageID || message.WorkspaceKey != workspaceKey {
			return empty, "", api.Reject("messageConflict")
		}
		selected, selectedPath, found = message, path, true
	}
	if !found {
		return empty, "", api.Reject("targetUnknown")
	}
	return selected, selectedPath, nil
}

func Inspect(options InspectOptions) (Inspection, error) {
	state, err := openState(options.StateRoot)
	if err != nil {
		return Inspection{}, err
	}
	message, _, err := loadMessage(state, options.WorkspaceKey, options.MessageID)
	if err != nil {
		return Inspection{}, err
	}
	result := Inspection{SchemaVersion: 1, Message: workspace.Metadata(message), NativeProof: "NOT_RUN"}
	if options.IncludeBody {
		body := message.Text
		result.Body = &body
	}
	return result, nil
}

func validResolution(receipt ResolutionReceipt) bool {
	if receipt.SchemaVersion != 1 || receipt.Operation != "resolve-delivery" || receipt.ReceiptID == "" || receipt.MessageID == "" || receipt.WorkspaceKey == "" || receipt.ReceiptHash == "" {
		return false
	}
	switch receipt.Resolution {
	case "confirmed-delivered", "retry-now", "unresolved":
	default:
		return false
	}
	copy := receipt
	copy.ReceiptHash = ""
	data, _ := json.Marshal(copy)
	digest := sha256.Sum256(data)
	return hex.EncodeToString(digest[:]) == receipt.ReceiptHash
}

func Resolve(options ResolveOptions) (OperationResult, error) {
	result := OperationResult{SchemaVersion: 1, Operation: "resolve-delivery", Applied: options.Apply, MessageID: options.MessageID, WorkspaceKey: options.WorkspaceKey, CreatedAt: time.Now().UTC(), NativeAction: Effect{Action: "nativeSend", State: "NOT_RUN", Reason: "operator resolution never submits work"}}
	state, err := openState(options.StateRoot)
	if err != nil {
		return OperationResult{}, err
	}
	message, messagePath, err := loadMessage(state, options.WorkspaceKey, options.MessageID)
	if err != nil {
		return OperationResult{}, err
	}
	var receipt ResolutionReceipt
	if err := decodeStrictFile(options.ReceiptPath, 65536, &receipt); err != nil {
		return OperationResult{}, api.Reject("retryRejected")
	}
	if !validResolution(receipt) || receipt.MessageID != message.MessageID || receipt.WorkspaceKey != message.WorkspaceKey || message.State != workspace.ReconcileRequired {
		return OperationResult{}, api.Reject("retryRejected")
	}
	result.State = "preview:" + receipt.Resolution
	if !options.Apply {
		return result, nil
	}
	var binding workspace.Binding
	if err := state.ReadJSON("projects/"+message.WorkspaceKey+"/binding.json", &binding); err != nil || binding.ConnectionGeneration != receipt.NativeGeneration || receipt.NativeRevision == 0 {
		return OperationResult{}, api.Reject("retryRejected")
	}
	if message.Receipt != nil && message.Receipt.NativeOperationID != "" && message.Receipt.NativeOperationID != receipt.NativeOperationID {
		return OperationResult{}, api.Reject("retryRejected")
	}
	switch receipt.Resolution {
	case "confirmed-delivered":
		if receipt.NativeOperationID == "" || !receipt.HistoryObserved {
			return OperationResult{}, api.Reject("retryRejected")
		}
		var health workspace.Health
		if err := state.ReadJSON("projects/"+message.WorkspaceKey+"/health.json", &health); err != nil {
			return OperationResult{}, api.Reject("retryRejected")
		}
		matched := false
		for _, session := range health.Sessions {
			if session.SessionID == message.TargetSessionID && session.Generation == receipt.NativeGeneration && session.Revision == receipt.NativeRevision {
				matched = true
				break
			}
		}
		if !matched {
			return OperationResult{}, api.Reject("retryRejected")
		}
		if err := verifyNativeHistoryEvidence(options.ReceiptPath, receipt, message); err != nil {
			return OperationResult{}, err
		}
		message.State = workspace.Delivered
		message.LastErrorCode = nil
		message.NextAttemptAt = nil
		message.Receipt = &workspace.DeliveryReceipt{NativeOperationID: receipt.NativeOperationID, AcknowledgedAt: result.CreatedAt.Format(time.RFC3339Nano), Confirmed: true, Reconciled: true}
	case "retry-now":
		if message.Attempts == ^uint64(0) {
			return OperationResult{}, api.Reject("retryRejected")
		}
		message.Attempts++
		message.State = workspace.ReadyToSend
		message.NextAttemptAt = nil
		message.LastErrorCode = nil
	case "unresolved":
		code := "unresolvedDelivery"
		message.State = workspace.DeadLetter
		message.LastErrorCode = &code
		message.NextAttemptAt = nil
	}
	if err := state.WriteJSON(messagePath, message); err != nil {
		return OperationResult{}, api.Reject("storageRejected")
	}
	if err := state.WriteJSON("projects/"+message.WorkspaceKey+"/receipts/"+receipt.ReceiptID+".json", receipt); err != nil {
		return OperationResult{}, api.Reject("storageRejected")
	}
	result.State = string(message.State)
	return result, nil
}

type RetryOptions struct {
	StateRoot    string
	WorkspaceKey string
	MessageID    string
	AfterReceipt string
	Apply        bool
}

func Retry(options RetryOptions) (OperationResult, error) {
	result := OperationResult{SchemaVersion: 1, Operation: "retry-dead-letter", Applied: options.Apply, MessageID: options.MessageID, WorkspaceKey: options.WorkspaceKey, CreatedAt: time.Now().UTC(), NativeAction: Effect{Action: "nativeSend", State: "NOT_RUN", Reason: "administrative retry only re-enqueues"}}
	state, err := openState(options.StateRoot)
	if err != nil {
		return OperationResult{}, err
	}
	message, path, err := loadMessage(state, options.WorkspaceKey, options.MessageID)
	if err != nil {
		return OperationResult{}, err
	}
	var receipt ResolutionReceipt
	if err := decodeStrictFile(options.AfterReceipt, 65536, &receipt); err != nil || !validResolution(receipt) {
		return OperationResult{}, api.Reject("retryRejected")
	}
	if receipt.Resolution != "unresolved" || receipt.MessageID != message.MessageID || receipt.WorkspaceKey != message.WorkspaceKey || message.State != workspace.DeadLetter || message.LastErrorCode == nil || *message.LastErrorCode != "unresolvedDelivery" || message.Attempts == ^uint64(0) {
		return OperationResult{}, api.Reject("retryRejected")
	}
	var stored ResolutionReceipt
	if err := state.ReadJSON("projects/"+message.WorkspaceKey+"/receipts/"+receipt.ReceiptID+".json", &stored); err != nil || stored != receipt {
		return OperationResult{}, api.Reject("retryRejected")
	}
	retryReceiptPath := "projects/" + message.WorkspaceKey + "/receipts/retry-" + receipt.ReceiptID + ".json"
	var existingRetry OperationResult
	if err := state.ReadJSON(retryReceiptPath, &existingRetry); err == nil || !store.IsNotFound(err) {
		return OperationResult{}, api.Reject("retryRejected")
	}
	result.State = "preview:readyToSend"
	if !options.Apply {
		return result, nil
	}
	message.Attempts++
	message.State = workspace.ReadyToSend
	message.NextAttemptAt = nil
	message.LastErrorCode = nil
	result.State = string(message.State)
	if err := state.WriteJSON(path, message); err != nil {
		return OperationResult{}, api.Reject("storageRejected")
	}
	if err := state.WriteJSON("projects/"+message.WorkspaceKey+"/receipts/retry-"+receipt.ReceiptID+".json", result); err != nil {
		return OperationResult{}, api.Reject("storageRejected")
	}
	return result, nil
}

type ExportOptions struct {
	StateRoot     string
	WorkspaceKey  string
	States        []workspace.MessageState
	Destination   string
	ApprovedRoots []string
	MaxBytes      int64
	Apply         bool
}

type ExportReceipt struct {
	SchemaVersion int         `json:"schemaVersion"`
	ExportID      string      `json:"exportId"`
	WorkspaceKey  string      `json:"workspaceKey"`
	State         string      `json:"state"`
	ManifestHash  string      `json:"manifestHash"`
	EntryCount    int         `json:"entryCount"`
	ByteCount     int64       `json:"byteCount"`
	Entries       []FileEntry `json:"entries"`
	CreatedAt     time.Time   `json:"createdAt"`
}

type ExportResult struct {
	SchemaVersion int    `json:"schemaVersion"`
	Operation     string `json:"operation"`
	State         string `json:"state"`
	Applied       bool   `json:"applied"`
	ExportID      string `json:"exportId"`
	EntryCount    int    `json:"entryCount"`
	ByteCount     int64  `json:"byteCount"`
	Effect        Effect `json:"effect"`
}

func allMessages(state *store.Store, workspaceKey string) ([]workspace.Message, error) {
	root := "projects/" + workspaceKey + "/mailboxes"
	sessions, err := state.List(root)
	if store.IsNotFound(err) {
		return []workspace.Message{}, nil
	}
	if err != nil {
		return nil, api.Reject("storageRejected")
	}
	result := []workspace.Message{}
	for _, session := range sessions {
		if !session.Directory {
			continue
		}
		entries, err := state.List(root + "/" + session.Name)
		if err != nil {
			return nil, api.Reject("storageRejected")
		}
		for _, entry := range entries {
			if entry.Directory || !strings.HasSuffix(entry.Name, ".json") {
				continue
			}
			var message workspace.Message
			if err := state.ReadJSON(root+"/"+session.Name+"/"+entry.Name, &message); err != nil || message.WorkspaceKey != workspaceKey || message.MessageID+".json" != entry.Name {
				return nil, api.Reject("archiveMismatch")
			}
			result = append(result, message)
		}
	}
	sort.Slice(result, func(i, j int) bool { return result[i].MessageID < result[j].MessageID })
	return result, nil
}

func Export(options ExportOptions) (ExportResult, ExportReceipt, error) {
	result := ExportResult{SchemaVersion: 1, Operation: "mailbox-export", Applied: options.Apply, State: "preview", Effect: Effect{Action: "sourceDelete", State: "NOT_RUN", Reason: "export never clears source"}}
	state, err := openState(options.StateRoot)
	if err != nil {
		return result, ExportReceipt{}, err
	}
	messages, err := allMessages(state, options.WorkspaceKey)
	if err != nil {
		return result, ExportReceipt{}, err
	}
	allowed := map[workspace.MessageState]bool{}
	for _, state := range options.States {
		if state != workspace.DeadLetter && state != workspace.Delivered {
			return result, ExportReceipt{}, api.Reject("invalidArguments")
		}
		allowed[state] = true
	}
	entries := []FileEntry{}
	encoded := map[string][]byte{}
	var total int64
	for _, message := range messages {
		if !allowed[message.State] {
			continue
		}
		data, _ := json.Marshal(message)
		digest := sha256.Sum256(data)
		total += int64(len(data))
		if len(entries) >= maxMigrationFiles || total > options.MaxBytes || total > maxMigrationBytes {
			return result, ExportReceipt{}, api.Reject("archiveByteBudgetExceeded")
		}
		entries = append(entries, FileEntry{Path: message.MessageID + ".json", SHA256: hex.EncodeToString(digest[:]), Bytes: int64(len(data))})
		encoded[message.MessageID+".json"] = data
	}
	manifestHash := hashEntries(entries)
	idDigest := sha256.Sum256([]byte(options.WorkspaceKey + "\x00" + manifestHash))
	receipt := ExportReceipt{SchemaVersion: 1, ExportID: "export_" + hex.EncodeToString(idDigest[:16]), WorkspaceKey: options.WorkspaceKey, State: "verified", ManifestHash: manifestHash, EntryCount: len(entries), ByteCount: total, Entries: entries, CreatedAt: time.Now().UTC()}
	result.ExportID, result.EntryCount, result.ByteCount = receipt.ExportID, len(entries), total
	if !options.Apply {
		return result, ExportReceipt{}, nil
	}
	if err := ValidateApprovedRoots(options.ApprovedRoots); err != nil {
		return result, ExportReceipt{}, err
	}
	if options.Destination == "" {
		return result, ExportReceipt{}, api.Reject("invalidArguments")
	}
	if err := approvedBodyDestination(options.Destination, options.ApprovedRoots); err != nil {
		return result, ExportReceipt{}, err
	}
	if err := newDestination(options.Destination, ""); err != nil {
		return result, ExportReceipt{}, err
	}
	for _, entry := range entries {
		if err := writePrivateBytes(filepath.Join(options.Destination, entry.Path), encoded[entry.Path]); err != nil {
			return result, ExportReceipt{}, err
		}
	}
	manifest := Manifest{SchemaVersion: 1, Entries: entries, ManifestHash: manifestHash, Bytes: total}
	if err := writePrivateJSON(filepath.Join(options.Destination, "manifest.json"), manifest); err != nil {
		return result, ExportReceipt{}, err
	}
	if err := writePrivateJSON(filepath.Join(options.Destination, "receipt.json"), receipt); err != nil {
		return result, ExportReceipt{}, err
	}
	result.State = "verified"
	return result, receipt, nil
}

func writePrivateBytes(path string, data []byte) error {
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return api.Reject("destinationConflict")
	}
	_, writeErr := file.Write(data)
	syncErr := file.Sync()
	closeErr := file.Close()
	if writeErr != nil || syncErr != nil || closeErr != nil {
		return api.Reject("storageRejected")
	}
	return nil
}

type ClearOptions struct {
	StateRoot    string
	WorkspaceKey string
	ExportDir    string
	Apply        bool
}

func ClearDeadLetters(options ClearOptions) (ExportResult, error) {
	result := ExportResult{SchemaVersion: 1, Operation: "mailbox-clear-dead-letters", Applied: options.Apply, State: "preview", Effect: Effect{Action: "sourceDelete", State: "NOT_RUN", Reason: "default preview"}}
	state, err := openState(options.StateRoot)
	if err != nil {
		return result, err
	}
	var receipt ExportReceipt
	if err := decodeStrictFile(filepath.Join(options.ExportDir, "receipt.json"), 4<<20, &receipt); err != nil {
		return result, api.Reject("archiveMismatch")
	}
	if receipt.SchemaVersion != 1 || receipt.WorkspaceKey != options.WorkspaceKey || receipt.State != "verified" || receipt.EntryCount != len(receipt.Entries) || receipt.EntryCount > maxMigrationFiles || receipt.ManifestHash != hashEntries(receipt.Entries) {
		return result, api.Reject("archiveMismatch")
	}
	manager, err := workspace.NewManager(state, workspace.NewMemoryCounter(), workspace.DefaultLimits())
	if err != nil {
		return result, api.Reject("storageRejected")
	}
	actor, err := manager.Workspace(options.WorkspaceKey)
	if err != nil {
		return result, api.Reject("archiveMismatch")
	}
	type pendingClear struct {
		path    string
		message workspace.Message
		digest  string
	}
	pending := []pendingClear{}
	var total int64
	seen := map[string]bool{}
	for _, entry := range receipt.Entries {
		if !safeRelative(entry.Path) || seen[entry.Path] || !strings.HasPrefix(entry.Path, "msg_") || !strings.HasSuffix(entry.Path, ".json") || entry.Bytes < 0 {
			return result, api.Reject("archiveMismatch")
		}
		seen[entry.Path] = true
		info, err := os.Lstat(filepath.Join(options.ExportDir, entry.Path))
		if err != nil || !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 || info.Size() != entry.Bytes {
			return result, api.Reject("archiveMismatch")
		}
		data, err := os.ReadFile(filepath.Join(options.ExportDir, entry.Path))
		if err != nil {
			return result, api.Reject("archiveMismatch")
		}
		digest := sha256.Sum256(data)
		if hex.EncodeToString(digest[:]) != entry.SHA256 {
			return result, api.Reject("archiveMismatch")
		}
		var exported workspace.Message
		if json.Unmarshal(data, &exported) != nil || exported.WorkspaceKey != options.WorkspaceKey || exported.State != workspace.DeadLetter || exported.MessageID+".json" != entry.Path {
			return result, api.Reject("archiveMismatch")
		}
		message, _, err := loadMessage(state, options.WorkspaceKey, exported.MessageID)
		if err != nil || message.State != workspace.DeadLetter {
			return result, api.Reject("archiveMismatch")
		}
		currentData, _ := json.Marshal(message)
		currentDigest := sha256.Sum256(currentData)
		if hex.EncodeToString(currentDigest[:]) != entry.SHA256 {
			return result, api.Reject("archiveMismatch")
		}
		pending = append(pending, pendingClear{message: message, digest: entry.SHA256})
		total += entry.Bytes
	}
	if total != receipt.ByteCount {
		return result, api.Reject("archiveMismatch")
	}
	result.ExportID, result.EntryCount, result.ByteCount = receipt.ExportID, len(pending), total
	if !options.Apply {
		result.Effect = Effect{Action: "sourceDelete", State: "NOT_RUN", Reason: "clear requires --apply"}
		return result, nil
	}
	for _, item := range pending {
		if err := actor.ExportAndClear(workspace.ExportReceipt{MessageID: item.message.MessageID, SourceSHA256: item.digest, ArchiveApproved: true, Inspected: true}); err != nil {
			return result, api.Reject("archiveMismatch")
		}
	}
	result.State = "cleared"
	result.Effect = Effect{Action: "sourceDelete", State: "APPLIED", Reason: "all exported dead-letter rows verified"}
	if err := state.WriteJSON("projects/"+options.WorkspaceKey+"/receipts/clear-"+result.ExportID+".json", result); err != nil {
		return result, api.Reject("storageRejected")
	}
	return result, nil
}

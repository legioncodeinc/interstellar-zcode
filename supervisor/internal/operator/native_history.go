package operator

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"

	"github.com/legioncodeinc/interstellar-supervisor/internal/api"
	"github.com/legioncodeinc/interstellar-supervisor/internal/nativeprotocol"
	"github.com/legioncodeinc/interstellar-supervisor/internal/workspace"
)

// NativeHistoryEvidence is an independently written native observation, not a
// delivery assertion. It retains correlation metadata and native fences only.
type NativeHistoryEvidence struct {
	SchemaVersion    int                             `json:"schemaVersion"`
	Observer         string                          `json:"observer"`
	WorkspaceKey     string                          `json:"workspaceKey"`
	SessionID        string                          `json:"sessionId"`
	NativeGeneration uint64                          `json:"nativeGeneration"`
	NativeRevision   uint64                          `json:"nativeRevision"`
	Messages         []nativeprotocol.VisibleMessage `json:"messages"`
}

func verifyNativeHistoryEvidence(receiptPath string, receipt ResolutionReceipt, message workspace.Message) error {
	if receipt.NativeSessionID != message.TargetSessionID || receipt.NativeOperationID == "" || receipt.HistorySHA256 == "" {
		return api.Reject("retryRejected")
	}
	path := receiptPath + ".history.json"
	info, err := os.Lstat(path)
	if err != nil || info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > 4<<20 {
		return api.Reject("retryRejected")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return api.Reject("retryRejected")
	}
	digest := sha256.Sum256(data)
	if hex.EncodeToString(digest[:]) != receipt.HistorySHA256 {
		return api.Reject("retryRejected")
	}
	var evidence NativeHistoryEvidence
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&evidence); err != nil {
		return api.Reject("retryRejected")
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return api.Reject("retryRejected")
	}
	if evidence.SchemaVersion != 1 || evidence.Observer != "native-session-history" || evidence.WorkspaceKey != message.WorkspaceKey || evidence.SessionID != message.TargetSessionID || evidence.NativeGeneration != receipt.NativeGeneration || evidence.NativeRevision != receipt.NativeRevision {
		return api.Reject("retryRejected")
	}
	matched := 0
	for _, observed := range evidence.Messages {
		if observed.Metadata.OperationID == receipt.NativeOperationID && observed.Metadata.OperationID != "" {
			matched++
		}
	}
	if matched != 1 {
		return api.Reject("retryRejected")
	}
	return nil
}

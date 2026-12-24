package operator

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/legioncodeinc/interstellar-supervisor/internal/nativeprotocol"
	"github.com/legioncodeinc/interstellar-supervisor/internal/workspace"
)

func TestNativeHistoryEvidenceRequiresExactIndependentCorrelation(t *testing.T) {
	root := t.TempDir()
	receiptPath := filepath.Join(root, "receipt.json")
	message := workspace.Message{WorkspaceKey: "ws1_0123456789abcdef0123", TargetSessionID: "sess_coop"}
	receipt := ResolutionReceipt{NativeOperationID: "op_exact", NativeSessionID: message.TargetSessionID, NativeGeneration: 4, NativeRevision: 9}
	evidence := NativeHistoryEvidence{SchemaVersion: 1, Observer: "native-session-history", WorkspaceKey: message.WorkspaceKey, SessionID: message.TargetSessionID, NativeGeneration: 4, NativeRevision: 9, Messages: []nativeprotocol.VisibleMessage{{MessageID: "msg_native", Role: "user", Parts: []nativeprotocol.MessagePart{}, Metadata: nativeprotocol.MessageMetadata{OperationID: "op_exact"}}}}
	write := func(value NativeHistoryEvidence) string {
		data, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(receiptPath+".history.json", data, 0o600); err != nil {
			t.Fatal(err)
		}
		digest := sha256.Sum256(data)
		return hex.EncodeToString(digest[:])
	}
	receipt.HistorySHA256 = write(evidence)
	if err := verifyNativeHistoryEvidence(receiptPath, receipt, message); err != nil {
		t.Fatalf("valid native history rejected: %v", err)
	}
	if err := os.Remove(receiptPath + ".history.json"); err != nil {
		t.Fatal(err)
	}
	if err := verifyNativeHistoryEvidence(receiptPath, receipt, message); err == nil {
		t.Fatal("missing native history accepted")
	}
	tampered := evidence
	tampered.NativeRevision++
	receipt.HistorySHA256 = write(tampered)
	if err := verifyNativeHistoryEvidence(receiptPath, receipt, message); err == nil {
		t.Fatal("stale native revision accepted")
	}
	tampered = evidence
	tampered.Messages = append(tampered.Messages, evidence.Messages[0])
	receipt.HistorySHA256 = write(tampered)
	if err := verifyNativeHistoryEvidence(receiptPath, receipt, message); err == nil {
		t.Fatal("duplicate native operation identity accepted")
	}
}

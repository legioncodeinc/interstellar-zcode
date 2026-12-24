package operator

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/legioncodeinc/interstellar-supervisor/internal/api"
	"github.com/legioncodeinc/interstellar-supervisor/internal/store"
	"github.com/legioncodeinc/interstellar-supervisor/internal/workspace"
)

func sealRetryResolution(t *testing.T, receipt ResolutionReceipt) ResolutionReceipt {
	t.Helper()
	canonical := receipt
	canonical.ReceiptHash = ""
	data, err := json.Marshal(canonical)
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(data)
	receipt.ReceiptHash = hex.EncodeToString(digest[:])
	return receipt
}

func writeRetryFixture(t *testing.T, resolution, lastError string) (RetryOptions, *store.Store, workspace.Message, ResolutionReceipt) {
	t.Helper()
	root := t.TempDir()
	stateRoot := filepath.Join(root, "state")
	state, err := store.Open(stateRoot)
	if err != nil {
		t.Fatal(err)
	}
	workspaceKey := "ws1_0123456789abcdef0123"
	message := workspace.Message{
		SchemaVersion: 1, MessageID: "msg_retry", WorkspaceKey: workspaceKey,
		TargetSessionID: "sess_coop", State: workspace.DeadLetter, Attempts: 3,
		LastErrorCode: &lastError,
	}
	messagePath := "projects/" + workspaceKey + "/mailboxes/sess_coop/msg_retry.json"
	if err := state.WriteJSON(messagePath, message); err != nil {
		t.Fatal(err)
	}
	receipt := sealRetryResolution(t, ResolutionReceipt{
		SchemaVersion: 1, Operation: "resolve-delivery", ReceiptID: "receipt_retry",
		MessageID: message.MessageID, WorkspaceKey: workspaceKey, Resolution: resolution,
		NativeGeneration: 1, NativeRevision: 1,
	})
	data, err := json.Marshal(receipt)
	if err != nil {
		t.Fatal(err)
	}
	receiptPath := filepath.Join(root, "resolution.json")
	if err := os.WriteFile(receiptPath, data, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := state.WriteJSON("projects/"+workspaceKey+"/receipts/"+receipt.ReceiptID+".json", receipt); err != nil {
		t.Fatal(err)
	}
	return RetryOptions{StateRoot: stateRoot, WorkspaceKey: workspaceKey, MessageID: message.MessageID, AfterReceipt: receiptPath, Apply: true}, state, message, receipt
}

func TestRetryRequiresUnresolvedResolutionAndMessage(t *testing.T) {
	for _, test := range []struct {
		name       string
		resolution string
		lastError  string
	}{
		{name: "confirmed delivered resolution", resolution: "confirmed-delivered", lastError: "unresolvedDelivery"},
		{name: "retry now resolution", resolution: "retry-now", lastError: "unresolvedDelivery"},
		{name: "message from another dead letter path", resolution: "unresolved", lastError: "targetUnknown"},
	} {
		t.Run(test.name, func(t *testing.T) {
			options, state, before, _ := writeRetryFixture(t, test.resolution, test.lastError)
			if _, err := Retry(options); api.ErrorCode(err) != "retryRejected" {
				t.Fatalf("retry error = %v", err)
			}
			var after workspace.Message
			if err := state.ReadJSON("projects/"+options.WorkspaceKey+"/mailboxes/sess_coop/msg_retry.json", &after); err != nil {
				t.Fatal(err)
			}
			if after.State != before.State || after.Attempts != before.Attempts {
				t.Fatalf("rejected retry mutated message: before=%+v after=%+v", before, after)
			}
		})
	}
}

func TestRetryReceiptIsOneShot(t *testing.T) {
	options, state, message, receipt := writeRetryFixture(t, "unresolved", "unresolvedDelivery")
	result, err := Retry(options)
	if err != nil || result.State != string(workspace.ReadyToSend) {
		t.Fatalf("first retry = %+v, %v", result, err)
	}
	retryReceiptPath := "projects/" + options.WorkspaceKey + "/receipts/retry-" + receipt.ReceiptID + ".json"
	var retryReceipt OperationResult
	if err := state.ReadJSON(retryReceiptPath, &retryReceipt); err != nil {
		t.Fatalf("retry receipt missing: %v", err)
	}
	if retryReceipt.State != string(workspace.ReadyToSend) {
		t.Fatalf("durable retry receipt kept preview state: %s", retryReceipt.State)
	}
	message.Attempts++
	if err := state.WriteJSON("projects/"+options.WorkspaceKey+"/mailboxes/sess_coop/msg_retry.json", message); err != nil {
		t.Fatal(err)
	}
	if _, err := Retry(options); api.ErrorCode(err) != "retryRejected" {
		t.Fatalf("replayed retry error = %v", err)
	}
	var after workspace.Message
	if err := state.ReadJSON("projects/"+options.WorkspaceKey+"/mailboxes/sess_coop/msg_retry.json", &after); err != nil {
		t.Fatal(err)
	}
	if after.State != workspace.DeadLetter || after.Attempts != message.Attempts {
		t.Fatalf("replayed retry mutated message: %+v", after)
	}
}

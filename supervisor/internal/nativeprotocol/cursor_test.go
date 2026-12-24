package nativeprotocol

import (
	"context"
	"testing"
)

func TestEventsRejectsCursorRewindBeforeNativeCall(t *testing.T) {
	connection, _, serverSide := connectionPair(t, testConfig())
	connection.eventMu.Lock()
	connection.cursors["sess_test"] = EventCursor{Seq: 10, EventID: "evt_10"}
	connection.eventMu.Unlock()
	stale := uint64(9)
	if _, err := connection.Events(context.Background(), EventQuery{SessionID: "sess_test", AfterSeq: &stale}); errorCode(err) != CodeInvalidEvent {
		t.Fatalf("cursor rewind error = %v", err)
	}
	if _, err := connection.Events(context.Background(), EventQuery{SessionID: "sess_test"}); errorCode(err) != CodeInvalidEvent {
		t.Fatalf("missing cursor continuation error = %v", err)
	}
	_ = connection.Close(context.Background())
	_ = serverSide.Close()
}

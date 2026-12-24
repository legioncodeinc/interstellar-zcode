package nativeprotocol

import (
	"context"
	"fmt"
	"strings"
	"testing"
)

func operationalEventFixture(eventID, eventType string, seq uint64, privateText string) map[string]any {
	return map[string]any{
		"eventId": eventID, "type": eventType, "sessionId": "sess_test",
		"timestamp": seq, "seq": seq, "traceId": "trace-operational",
		"payload": map[string]any{"title": privateText, "content": privateText},
	}
}

func TestDefaultOperationalEventTypesRedactPayload(t *testing.T) {
	config := testConfig()
	config.SupportedEventTypes = nil
	connection, server, serverSide := connectionPair(t, config)
	done := make(chan error, 1)
	go func() {
		request, err := readMethod(server, "session/events")
		if err != nil {
			done <- err
			return
		}
		var rows []any
		for index, kind := range []string{"session.resumed", "session.titleUpdated", "session.updated", "turn.started", "turn.completed", "turn.failed", "message.upserted", "model.streaming", "checkpoint.created"} {
			row := operationalEventFixture(fmt.Sprintf("evt_default_%d", index+1), kind, uint64(index+1), eventRedactionFixtureText)
			row["turnId"], row["deliveryKind"] = "turn_fixture", "interactive"
			rows = append(rows, row)
		}
		if err := respond(server, request, map[string]any{"events": rows}); err != nil {
			done <- err
			return
		}
		request, err = readMethod(server, "session/events")
		if err != nil {
			done <- err
			return
		}
		done <- respond(server, request, map[string]any{"events": []any{
			operationalEventFixture("evt_future", "session.future", 10, eventRedactionFixtureText),
		}})
	}()

	events, err := connection.Events(context.Background(), EventQuery{SessionID: "sess_test", Limit: 20})
	if err != nil || len(events) != len(defaultSupportedEventTypes) {
		t.Fatalf("default operational events failed: count=%d, err=%v", len(events), err)
	}
	for index, event := range events {
		if event.Type != defaultSupportedEventTypes[index] {
			t.Fatalf("event type at index %d = %q", index, event.Type)
		}
		if string(event.Payload) != `{}` {
			t.Fatalf("event payload at index %d was not redacted", index)
		}
	}
	connection.eventMu.Lock()
	for _, fingerprint := range connection.eventIDs {
		if strings.Contains(fingerprint, eventRedactionFixtureText) {
			connection.eventMu.Unlock()
			t.Fatal("private fixture text was retained in an event fingerprint")
		}
	}
	connection.eventMu.Unlock()

	cursor, found := connection.EventCursor("sess_test")
	if !found || cursor.Seq != 9 {
		t.Fatalf("accepted event cursor = %#v", cursor)
	}
	after := cursor.Seq
	if _, err := connection.Events(context.Background(), EventQuery{SessionID: "sess_test", AfterSeq: &after, Limit: 20}); errorCode(err) != CodeInvalidEvent {
		t.Fatalf("unrecognized event type error = %v", err)
	}
	unchanged, found := connection.EventCursor("sess_test")
	if !found || unchanged != cursor {
		t.Fatalf("rejected event changed cursor: %#v", unchanged)
	}
	_ = connection.Close(context.Background())
	waitServer(t, done)
	_ = serverSide.Close()
}

const eventRedactionFixtureText = "private operational fixture text"

func TestCallerEventTypeRestrictionIsPreserved(t *testing.T) {
	config := testConfig()
	config.SupportedEventTypes = []string{"session.resumed"}
	connection, server, serverSide := connectionPair(t, config)
	done := make(chan error, 1)
	go func() {
		for _, eventType := range []string{"session.updated", "session.resumed"} {
			request, err := readMethod(server, "session/events")
			if err != nil {
				done <- err
				return
			}
			if err := respond(server, request, map[string]any{"events": []any{
				operationalEventFixture("evt_override", eventType, 1, "override fixture"),
			}}); err != nil {
				done <- err
				return
			}
		}
		done <- nil
	}()
	if _, err := connection.Events(context.Background(), EventQuery{SessionID: "sess_test"}); errorCode(err) != CodeInvalidEvent {
		t.Fatalf("caller-excluded default event error = %v", err)
	}
	if _, found := connection.EventCursor("sess_test"); found {
		t.Fatal("caller-excluded event advanced cursor")
	}
	events, err := connection.Events(context.Background(), EventQuery{SessionID: "sess_test"})
	if err != nil || len(events) != 1 || events[0].Type != "session.resumed" {
		t.Fatalf("caller-included event failed: count=%d, err=%v", len(events), err)
	}
	_ = connection.Close(context.Background())
	waitServer(t, done)
	_ = serverSide.Close()
}

func TestExplicitEmptyEventRestrictionStaysClosed(t *testing.T) {
	config := testConfig()
	config.SupportedEventTypes = []string{}
	connection, server, serverSide := connectionPair(t, config)
	done := make(chan error, 1)
	go func() {
		request, err := readMethod(server, "session/events")
		if err != nil {
			done <- err
			return
		}
		done <- respond(server, request, map[string]any{"events": []any{
			operationalEventFixture("evt_explicit_empty", "session.resumed", 1, "explicit empty fixture"),
		}})
	}()
	if _, err := connection.Events(context.Background(), EventQuery{SessionID: "sess_test"}); errorCode(err) != CodeInvalidEvent {
		t.Fatalf("explicit empty restriction error = %v", err)
	}
	if _, found := connection.EventCursor("sess_test"); found {
		t.Fatal("explicit empty restriction advanced cursor")
	}
	_ = connection.Close(context.Background())
	waitServer(t, done)
	_ = serverSide.Close()
}

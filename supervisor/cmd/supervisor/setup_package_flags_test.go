package main

import (
	"testing"

	"github.com/legioncodeinc/interstellar-supervisor/internal/api"
	"github.com/legioncodeinc/interstellar-supervisor/internal/nativeprotocol"
)

func TestNativeSetupPackageFlagsRequireExplicitPair(t *testing.T) {
	workspace := t.TempDir()
	base := []string{"--state-root", t.TempDir(), "--workspace", workspace, "--host-workspace-key", "host-fixture", "--zcode-command", "/fixture/zcode", "--session-id", "sess_fixture", "--role", "TARS"}
	for _, extra := range [][]string{{"--package-approval", "/fixture/approval.json"}, {"--package-metadata", "/fixture/package.json"}} {
		if err := RunSetup(append(append([]string{}, base...), extra...)); api.ErrorCode(err) != "invalidArguments" {
			t.Fatalf("unpaired package flags error = %v", err)
		}
	}
}

func TestNativeSetupTurnCorrelatesInputThroughParentMessage(t *testing.T) {
	const marker = "synthetic setup marker"
	const inputID = "01234567-89ab-4cde-8fab-0123456789ab"
	user := nativeprotocol.VisibleMessage{MessageID: "msg_fixture_user", Role: "user", Parts: []nativeprotocol.MessagePart{{Type: "text", Text: marker}}, Metadata: nativeprotocol.MessageMetadata{InputID: inputID}}
	assistant := nativeprotocol.VisibleMessage{MessageID: "msg_fixture_assistant", Role: "assistant", Completed: true, ParentMessageID: user.MessageID, Parts: []nativeprotocol.MessagePart{{Type: "text", Text: "synthetic completion"}}}
	turn, complete, err := observeNativeSetupTurnWithInput([]nativeprotocol.VisibleMessage{user, assistant}, marker, "", inputID)
	if err != nil || !complete || turn.assistant.MessageID != assistant.MessageID {
		t.Fatalf("input parent correlation = %#v, %t, %v", turn, complete, err)
	}
	assistant.Completed = false
	if _, complete, err := observeNativeSetupTurnWithInput([]nativeprotocol.VisibleMessage{user, assistant}, marker, "", inputID); err != nil || complete {
		t.Fatal("partial assistant response counted as completed")
	}
	assistant.Completed, assistant.Failed = true, true
	if _, complete, err := observeNativeSetupTurnWithInput([]nativeprotocol.VisibleMessage{user, assistant}, marker, "", inputID); err == nil || complete {
		t.Fatal("failed assistant response accepted")
	}
	assistant.Failed = false
	assistant.ParentMessageID = "msg_other_fixture"
	if _, complete, err = observeNativeSetupTurnWithInput([]nativeprotocol.VisibleMessage{user, assistant}, marker, "", inputID); complete || err != nil {
		t.Fatalf("unrelated assistant correlation = %t, %v", complete, err)
	}
	user.Metadata.InputID = "ffffffff-ffff-4fff-8fff-ffffffffffff"
	if _, _, err = observeNativeSetupTurnWithInput([]nativeprotocol.VisibleMessage{user, assistant}, marker, "", inputID); err == nil {
		t.Fatal("wrong supplied input identity was accepted")
	}
}

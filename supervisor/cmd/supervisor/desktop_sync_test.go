package main

import (
	"github.com/legioncodeinc/interstellar-supervisor/internal/nativeprotocol"
	"testing"
)

func TestNewDesktopChallengeBindsExactMarkedTurn(t *testing.T) {
	challenge, err := newDesktopChallenge("COOP")
	if err != nil {
		t.Fatal(err)
	}
	makeTurn := func() []nativeprotocol.VisibleMessage {
		return []nativeprotocol.VisibleMessage{
			{Role: "user", MessageID: "user1", Parts: []nativeprotocol.MessagePart{{Type: "text", Text: challenge.Prompt}}},
			{Role: "assistant", MessageID: "assistant1", Completed: true, ParentMessageID: "user1", Parts: []nativeprotocol.MessagePart{{Type: "text", Text: challenge.Answer}}},
		}
	}
	if _, ok := challenge.proof(makeTurn()); !ok {
		t.Fatal("exact pair rejected")
	}
	for _, mutate := range []func([]nativeprotocol.VisibleMessage){
		func(m []nativeprotocol.VisibleMessage) { m[1].ParentMessageID = "other" },
		func(m []nativeprotocol.VisibleMessage) { m[0].Parts[0].Text = "other" },
		func(m []nativeprotocol.VisibleMessage) { m[1].Parts[0].Text = "other" },
		func(m []nativeprotocol.VisibleMessage) { m[1].Completed = false },
		func(m []nativeprotocol.VisibleMessage) { m[1].Failed = true },
	} {
		rows := makeTurn()
		mutate(rows)
		if _, ok := challenge.proof(rows); ok {
			t.Fatal("unverified pair accepted")
		}
	}
	if _, ok := challenge.proof(append(makeTurn(), makeTurn()...)); ok {
		t.Fatal("duplicate turn counted")
	}
}

package workspace

import (
	"errors"
	"math"
	"testing"
)

func TestWorkspaceRoutineAndPriorityByteBoundaries(t *testing.T) {
	fixture := newFixture(t, Limits{})
	routeFixture(t, fixture.a, "COOP", "bytes-normal-a001", "first")
	fixture.a.limits.MaxBytesPerWorkspace = fixture.a.MailboxStatus().RoutineBytes
	if _, err := fixture.a.Route(RouteInput{WorkspaceKey: fixture.keyA, TargetRole: "COOP", Sender: "TARS", Kind: "notice", Text: "full", IdempotencyKey: "bytes-normal-a002"}); !errors.Is(err, ErrMailboxFull) {
		t.Fatalf("local routine byte boundary = %v", err)
	}
	routeFixture(t, fixture.b, "COOP", "bytes-normal-b001", "independent")
	if _, err := fixture.a.Route(RouteInput{WorkspaceKey: fixture.keyA, TargetRole: "COOP", Sender: "TARS", Kind: "correction", Priority: "urgent", Text: "priority", IdempotencyKey: "bytes-urgent-a001"}); err != nil {
		t.Fatalf("priority used routine allocation: %v", err)
	}
	fixture.a.limits.ReservedPriorityBytesPerWorkspace = fixture.a.MailboxStatus().PriorityBytes
	if _, err := fixture.a.Route(RouteInput{WorkspaceKey: fixture.keyA, TargetRole: "COOP", Sender: "TARS", Kind: "correction", Priority: "urgent", Text: "full", IdempotencyKey: "bytes-urgent-a002"}); !errors.Is(err, ErrPriorityCapacityExhausted) {
		t.Fatalf("local priority byte boundary = %v", err)
	}
	if _, err := fixture.b.Route(RouteInput{WorkspaceKey: fixture.keyB, TargetRole: "COOP", Sender: "TARS", Kind: "correction", Priority: "urgent", Text: "independent", IdempotencyKey: "bytes-urgent-b001"}); err != nil {
		t.Fatalf("workspace B blocked by A reserve: %v", err)
	}
}

func TestMemoryCounterRejectsOverflowWithoutChangingCharges(t *testing.T) {
	counter := NewMemoryCounter()
	first := "ws1_aaaaaaaaaaaaaaaaaaaa"
	second := "ws1_bbbbbbbbbbbbbbbbbbbb"
	if _, err := counter.Charge(first, Usage{RoutineBytes: math.MaxInt64}, GlobalLimits{}); err != nil {
		t.Fatal(err)
	}
	if _, err := counter.Charge(second, Usage{RoutineBytes: 1}, GlobalLimits{}); !errors.Is(err, ErrStoreFull) {
		t.Fatalf("routine overflow = %v", err)
	}
	if got := counter.Snapshot()[second].RoutineBytes; got != 0 {
		t.Fatalf("failed overflow inserted charge = %d", got)
	}
	if _, err := counter.Charge(first, Usage{PriorityBytes: math.MaxInt64}, GlobalLimits{}); err != nil {
		t.Fatal(err)
	}
	if _, err := counter.Charge(second, Usage{PriorityBytes: 1}, GlobalLimits{}); !errors.Is(err, ErrPriorityCapacityExhausted) {
		t.Fatalf("priority overflow = %v", err)
	}
}

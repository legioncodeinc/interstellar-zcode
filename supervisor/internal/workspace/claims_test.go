package workspace

import (
	"errors"
	"os"
	"strings"
	"sync"
	"testing"
)

func TestAllRoleNamesAreWorkspaceNamespaced(t *testing.T) {
	fixture := newFixture(t, Limits{})
	if same, err := fixture.manager.Workspace(fixture.keyA); err != nil || same != fixture.a {
		t.Fatalf("manager returned a second actor: %p %p %v", same, fixture.a, err)
	}
	var wait sync.WaitGroup
	errorsChannel := make(chan error, 2)
	for _, actor := range []*Actor{fixture.a, fixture.b} {
		wait.Add(1)
		go func(actor *Actor) {
			defer wait.Done()
			generation := uint64(3)
			for _, role := range Roles() {
				if role == "COOP" || role == "TARS" {
					continue
				}
				_, err := actor.Claim(ClaimEvidence{WorkspaceKey: actor.binding.WorkspaceKey, Role: role, SessionID: "sess_" + strings.ToLower(role), ClaimGeneration: generation, ConnectionGeneration: 1, HookVerified: true})
				if err != nil {
					errorsChannel <- err
					return
				}
				generation++
			}
			errorsChannel <- nil
		}(actor)
	}
	wait.Wait()
	close(errorsChannel)
	for err := range errorsChannel {
		if err != nil {
			t.Fatal(err)
		}
	}
	rosterA, rosterB := fixture.a.Roster(), fixture.b.Roster()
	if len(rosterA.Claims) != 10 || len(rosterB.Claims) != 10 {
		t.Fatalf("claim counts = %d %d", len(rosterA.Claims), len(rosterB.Claims))
	}
	for _, role := range Roles() {
		claimA, okA := findClaim(rosterA, role)
		claimB, okB := findClaim(rosterB, role)
		if !okA || !okB || claimA.SessionID != claimB.SessionID {
			t.Fatalf("role namespace %s = %+v %+v", role, claimA, claimB)
		}
	}
}

func TestAmbiguousDurableRoleClaimsRemainVisibleWithoutAuthority(t *testing.T) {
	for _, test := range []struct {
		name      string
		duplicate string
		role      string
		sessionID string
	}{
		{name: "duplicate role", duplicate: "COOP", role: "COOP", sessionID: "sess_impostor"},
		{name: "duplicate session", duplicate: "COOP", role: "OWEL", sessionID: "sess_coop"},
	} {
		t.Run(test.name, func(t *testing.T) {
			fixture := newFixture(t, Limits{})
			roster := fixture.a.Roster()
			var duplicate Claim
			for _, claim := range roster.Claims {
				if claim.Role == test.duplicate {
					duplicate = claim
				}
			}
			duplicate.Role = test.role
			duplicate.SessionID = test.sessionID
			duplicate.ClaimGeneration = roster.Generation + 1
			roster.Generation = duplicate.ClaimGeneration
			roster.Claims = append(roster.Claims, duplicate)
			if err := fixture.state.WriteJSON(rosterPath(fixture.keyA), roster); err != nil {
				t.Fatal(err)
			}
			manager, err := NewManager(fixture.state, NewMemoryCounter(), Limits{})
			if err != nil {
				t.Fatal(err)
			}
			actor, err := manager.Workspace(fixture.keyA)
			if err != nil {
				t.Fatal(err)
			}
			observed := actor.Roster()
			ambiguous := 0
			for _, claim := range observed.Claims {
				if claim.State == "ambiguous" {
					ambiguous++
					if claim.EvidenceCode != "roleClaimAmbiguous" {
						t.Fatalf("ambiguous claim has wrong evidence: %+v", claim)
					}
				} else if claim.Role == test.role && claim.SessionID == test.sessionID {
					t.Fatalf("ambiguous claim became authoritative: %+v", claim)
				}
				if test.name == "duplicate session" && claim.SessionID == "sess_coop" && claim.State != "ambiguous" {
					t.Fatalf("duplicate session has authority: %+v", claim)
				}
			}
			if ambiguous != 2 {
				t.Fatalf("ambiguous observations = %d, roster = %+v", ambiguous, observed.Claims)
			}
			if _, found := rosterClaimForTest(observed, test.role, test.sessionID); found {
				t.Fatal("ambiguous observation selected an authoritative claimant")
			}
			raw, err := os.ReadFile(fixture.state.Root() + "/" + rosterPath(fixture.keyA))
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(string(raw), test.sessionID) {
				t.Fatal("durable ambiguity evidence was rewritten")
			}
		})
	}
}

func rosterClaimForTest(roster Roster, role, sessionID string) (Claim, bool) {
	for _, claim := range roster.Claims {
		if claim.Role == role && claim.SessionID == sessionID && (claim.State == "starting" || claim.State == "owned") {
			return claim, true
		}
	}
	return Claim{}, false
}

func TestConflictingClaimAndFreshConnectionFence(t *testing.T) {
	fixture := newFixture(t, Limits{})
	receipt := routeFixture(t, fixture.a, "COOP", "connection-key-001", "private")
	if _, err := fixture.a.Claim(ClaimEvidence{WorkspaceKey: fixture.keyA, Role: "COOP", SessionID: "sess_other", ClaimGeneration: 3, ConnectionGeneration: 1}); !errors.Is(err, ErrRoleClaimConflict) {
		t.Fatalf("active role replacement = %v", err)
	}
	if err := fixture.a.AdvanceConnectionGeneration(2); err != nil {
		t.Fatal(err)
	}
	oldRecipient := recipientFor(fixture.a, "COOP")
	if _, err := fixture.a.MailboxRead(oldRecipient, ReadQuery{}); !errors.Is(err, ErrMailboxConsumerRejected) {
		t.Fatalf("old connection read = %v", err)
	}
	confirmed, err := fixture.a.ConfirmClaim(ClaimEvidence{WorkspaceKey: fixture.keyA, Role: "COOP", SessionID: "sess_coop", ClaimGeneration: 1, ConnectionGeneration: 2, HookVerified: true})
	if err != nil || confirmed.ConnectionGeneration != 2 {
		t.Fatalf("fresh claim confirmation = %+v, %v", confirmed, err)
	}
	freshRecipient := recipientFor(fixture.a, "COOP")
	messages, err := fixture.a.MailboxRead(freshRecipient, ReadQuery{})
	if err != nil || len(messages) != 1 || messages[0].MessageID != receipt.Message.MessageID {
		t.Fatalf("fresh recipient read = %+v, %v", messages, err)
	}
}

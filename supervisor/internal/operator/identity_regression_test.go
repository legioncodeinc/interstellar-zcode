package operator

import (
	"crypto/ed25519"
	"encoding/base64"
	"testing"

	"github.com/legioncodeinc/interstellar-supervisor/internal/api"
	"github.com/legioncodeinc/interstellar-supervisor/internal/auth"
	"github.com/legioncodeinc/interstellar-supervisor/internal/bootstrap"
	"github.com/legioncodeinc/interstellar-supervisor/internal/store"
)

func TestRevokeWithoutLiveFenceHasNoDurableEffects(t *testing.T) {
	state, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	registration := bootstrap.Registration{
		PrincipalID: "prin_revocation_guard", WorkspaceKey: "ws1_aaaaaaaaaaaaaaaaaaaa",
		SessionID: "sess_revocation_guard", Role: auth.RoleTARS, PrincipalGeneration: 1,
		KeyID: "ed25519_revocation_guard", State: auth.PrincipalStarting,
	}
	if err := state.WriteJSON(bootstrap.RegistrationPath(registration.WorkspaceKey, registration.PrincipalID), registration); err != nil {
		t.Fatal(err)
	}
	_, err = Revoke(IdentityOptions{StateRoot: state.Root(), PrincipalID: registration.PrincipalID, Generation: 1, Apply: true})
	if api.ErrorCode(err) != "principalRevocationFailed" {
		t.Fatalf("Revoke error = %v", err)
	}
	var after bootstrap.Registration
	if err := state.ReadJSON(bootstrap.RegistrationPath(registration.WorkspaceKey, registration.PrincipalID), &after); err != nil {
		t.Fatal(err)
	}
	if after.State != registration.State || after.EvidenceCode != registration.EvidenceCode {
		t.Fatalf("failed revocation changed registration: before=%+v after=%+v", registration, after)
	}
	var revocation auth.Revocation
	if err := state.ReadJSON("projects/"+registration.WorkspaceKey+"/principals/"+registration.PrincipalID+"/revocation.json", &revocation); !store.IsNotFound(err) {
		t.Fatalf("failed revocation wrote durable tombstone: %+v, %v", revocation, err)
	}
}

func TestRegistrationForProofSkipsCorruptRegistration(t *testing.T) {
	state, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	publicKey, _, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	keyID, err := auth.PublicKeyID(publicKey)
	if err != nil {
		t.Fatal(err)
	}
	identity := auth.Identity{WorkspaceKey: "ws1_aaaaaaaaaaaaaaaaaaaa", SessionID: "sess_valid_proof", Role: auth.RoleTARS, PrincipalGeneration: 1, KeyID: keyID}
	principalID, err := auth.PrincipalID(identity)
	if err != nil {
		t.Fatal(err)
	}
	valid := bootstrap.Registration{
		SchemaVersion: 1, PrincipalID: principalID, WorkspaceKey: identity.WorkspaceKey,
		SessionID: identity.SessionID, Role: identity.Role, PrincipalGeneration: identity.PrincipalGeneration,
		KeyID: identity.KeyID, PublicKey: base64.RawURLEncoding.EncodeToString(publicKey), State: auth.PrincipalPendingProof,
	}
	if err := state.WriteJSON(bootstrap.RegistrationPath(valid.WorkspaceKey, valid.PrincipalID), valid); err != nil {
		t.Fatal(err)
	}
	corrupt := bootstrap.Registration{SchemaVersion: 1, PrincipalID: "not-a-derived-principal"}
	if err := state.WriteJSON(bootstrap.RegistrationPath(valid.WorkspaceKey, "prin_!"), corrupt); err != nil {
		t.Fatal(err)
	}
	proof := auth.ConnectionProof{WorkspaceKey: identity.WorkspaceKey, SessionID: identity.SessionID, Role: identity.Role, PrincipalGeneration: identity.PrincipalGeneration, KeyID: identity.KeyID}
	selected, err := registrationForProof(state, proof)
	if err != nil || selected.PrincipalID != valid.PrincipalID {
		t.Fatalf("valid proof candidate was blocked by corrupt entry: %+v, %v", selected, err)
	}
}

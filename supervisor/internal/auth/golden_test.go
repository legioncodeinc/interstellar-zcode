package auth

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"testing"
)

const (
	goldenPublicKey = "A6EHv_POEL4dcN0Y50vAmWfk1jCbpQ1fHdyGZBJVMbg"
	goldenKeyID     = "ed25519_Vkdap1RjR0wChd9dvyvKtw"
	goldenNonce     = "AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8="
	goldenSignature = "Slbwr7hQO6EYZtLnA-2H5IivmJKEliCS0BGA5ZsRxpRdjvIWhPTe6htujlXcyyyEiV6VHwD-QOYS58n8wfwqCw"
	goldenParams    = `{"idempotencyKey":"fixture_key_000001","kind":"handoff","sender":"TARS","targetRole":"TARS","text":"Test signed privileged envelope","workspaceKey":"ws1_0123456789abcdef0123"}`
)

func goldenMessage() RequestProofMessage {
	return RequestProofMessage{
		SchemaVersion: 1, Method: "route", RequestID: IntegerRPCID(1),
		ConnectionID: "conn_golden_001", RequestSequence: 1, ProofGeneration: 4,
		ClientNonce: goldenNonce, TimestampMS: 1797238445314,
		Identity: Identity{
			WorkspaceKey: "ws1_0123456789abcdef0123", SessionID: "sess_golden000001",
			Role: RoleTARS, PrincipalGeneration: 4, KeyID: goldenKeyID,
		},
		Params: []byte(goldenParams),
	}
}

func goldenProof() ToolProof {
	return ToolProof{
		SchemaVersion: 1, ConnectionID: "conn_golden_001", RequestSequence: 1,
		ClientNonce: goldenNonce, TimestampMS: 1797238445314, ProofGeneration: 4,
		KeyID: goldenKeyID, Algorithm: Algorithm, Signature: goldenSignature,
	}
}

func TestGoldenRequestSignature(t *testing.T) {
	publicKey := decodeTestBase64(t, goldenPublicKey, ed25519.PublicKeySize)
	message := goldenMessage()
	canonical, err := message.Bytes()
	if err != nil {
		t.Fatalf("canonicalize golden message: %v", err)
	}
	digest := sha256.Sum256(canonical)
	if got, want := hex.EncodeToString(digest[:]), "0ac9c6335a587e2dae0221274d8625be1498681f0935579a04718f5e37a81dae"; got != want {
		t.Fatalf("golden digest mismatch\n got: %s\nwant: %s\nmessage:\n%s", got, want, canonical)
	}
	proof := goldenProof()
	if err := VerifyRequestSignature(publicKey, message, proof); err != nil {
		t.Fatalf("golden signature rejected: %v", err)
	}
}

func TestGoldenRejectsEverySignedFieldMutation(t *testing.T) {
	publicKey := decodeTestBase64(t, goldenPublicKey, ed25519.PublicKeySize)
	tests := []struct {
		name      string
		mutateMsg func(*RequestProofMessage)
		mutatePrf func(*ToolProof)
	}{
		{name: "schema", mutateMsg: func(m *RequestProofMessage) { m.SchemaVersion = 2 }},
		{name: "method", mutateMsg: func(m *RequestProofMessage) { m.Method = "route_" }},
		{name: "request ID type", mutateMsg: func(m *RequestProofMessage) { m.RequestID = StringRPCID("1") }},
		{name: "integer request ID", mutateMsg: func(m *RequestProofMessage) { m.RequestID = IntegerRPCID(2) }},
		{name: "connection", mutateMsg: func(m *RequestProofMessage) { m.ConnectionID = "conn_golden_002" }},
		{name: "sequence", mutateMsg: func(m *RequestProofMessage) { m.RequestSequence = 2 }},
		{name: "proof generation", mutateMsg: func(m *RequestProofMessage) { m.ProofGeneration = 5 }},
		{name: "nonce", mutateMsg: func(m *RequestProofMessage) { m.ClientNonce = "AQECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8=" }},
		{name: "timestamp", mutateMsg: func(m *RequestProofMessage) { m.TimestampMS++ }},
		{name: "workspace", mutateMsg: func(m *RequestProofMessage) { m.Identity.WorkspaceKey = "ws1_1123456789abcdef0123" }},
		{name: "session", mutateMsg: func(m *RequestProofMessage) { m.Identity.SessionID = "sess_golden000002" }},
		{name: "role", mutateMsg: func(m *RequestProofMessage) { m.Identity.Role = RoleCOOP }},
		{name: "principal generation", mutateMsg: func(m *RequestProofMessage) { m.Identity.PrincipalGeneration = 5 }},
		{name: "key ID", mutateMsg: func(m *RequestProofMessage) { m.Identity.KeyID = "ed25519_AAAAAAAAAAAAAAAAAAAAAA" }},
		{name: "params", mutateMsg: func(m *RequestProofMessage) {
			m.Params = []byte(`{"idempotencyKey":"fixture_key_000002","kind":"handoff","sender":"TARS","targetRole":"TARS","text":"Test signed privileged envelope","workspaceKey":"ws1_0123456789abcdef0123"}`)
		}},
		{name: "signature", mutatePrf: func(p *ToolProof) {
			p.Signature = "S1bwr7hQO6EYZtLnA-2H5IivmJKEliCS0BGA5ZsRxpRdjvIWhPTe6hptujlXcyyyEiV6VHwD-QOYS58n8wfwqCw"
		}},
		{name: "proof schema mismatch", mutatePrf: func(p *ToolProof) { p.SchemaVersion = 2 }},
		{name: "proof connection mismatch", mutatePrf: func(p *ToolProof) { p.ConnectionID = "other" }},
		{name: "proof sequence mismatch", mutatePrf: func(p *ToolProof) { p.RequestSequence = 2 }},
		{name: "proof generation mismatch", mutatePrf: func(p *ToolProof) { p.ProofGeneration = 5 }},
		{name: "proof nonce mismatch", mutatePrf: func(p *ToolProof) { p.ClientNonce = "AQECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8=" }},
		{name: "proof timestamp mismatch", mutatePrf: func(p *ToolProof) { p.TimestampMS++ }},
		{name: "proof key mismatch", mutatePrf: func(p *ToolProof) { p.KeyID = "ed25519_AAAAAAAAAAAAAAAAAAAAAA" }},
		{name: "algorithm", mutatePrf: func(p *ToolProof) { p.Algorithm = "EdDSA" }},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			message := goldenMessage()
			proof := goldenProof()
			if test.mutateMsg != nil {
				test.mutateMsg(&message)
			}
			if test.mutatePrf != nil {
				test.mutatePrf(&proof)
			}
			if err := VerifyRequestSignature(publicKey, message, proof); err == nil {
				t.Fatal("mutated golden vector was accepted")
			}
		})
	}
}

func TestGoldenRPCIDTypesDiffer(t *testing.T) {
	integer := goldenMessage()
	integerBytes, err := integer.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	stringID := goldenMessage()
	stringID.RequestID = StringRPCID("1")
	stringBytes, err := stringID.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	if string(integerBytes) == string(stringBytes) {
		t.Fatal("integer and string request IDs produced identical signature bytes")
	}
	operation := goldenMessage()
	operation.Method = "operator.identity.delegate"
	operation.RequestID = OperationRPCID("deleg_1")
	if _, err := operation.Bytes(); err != nil {
		t.Fatalf("restricted operation request ID rejected: %v", err)
	}
	operation.Method = "route"
	if _, err := operation.Bytes(); err == nil {
		t.Fatal("operation request ID accepted for MCP method")
	}
}

func decodeTestBase64(t *testing.T, encoded string, length int) []byte {
	t.Helper()
	decoded, err := decodeBase64URL(encoded, length)
	if err != nil {
		t.Fatalf("decode fixture: %v", err)
	}
	return decoded
}

func TestFixtureFingerprint(t *testing.T) {
	publicKey := ed25519.PublicKey(decodeTestBase64(t, goldenPublicKey, ed25519.PublicKeySize))
	keyID, err := PublicKeyID(publicKey)
	if err != nil {
		t.Fatal(err)
	}
	if keyID != goldenKeyID {
		t.Fatalf("got key ID %q, want %q", keyID, goldenKeyID)
	}
	if decoded := base64.RawURLEncoding.EncodeToString(publicKey); decoded != goldenPublicKey {
		t.Fatal("public key fixture did not round trip")
	}
}

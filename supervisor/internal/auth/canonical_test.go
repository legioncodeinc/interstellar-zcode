package auth

import (
	"bytes"
	"encoding/binary"
	"strings"
	"testing"
	"time"
)

func TestRFC8785CanonicalNumbersAndStrings(t *testing.T) {
	input := `{"html":"<tag>&value","numbers":[0.000001,0.0000001,1e20,1e21,-0,333333333.33333329,4.50],"unicode":"\u20ac\ud83d\ude00"}`
	expected := `{"html":"<tag>&value","numbers":[0.000001,1e-7,100000000000000000000,1e+21,0,333333333.3333333,4.5],"unicode":"€😀"}`
	actual, err := CanonicalizeJSON([]byte(input))
	if err != nil {
		t.Fatal(err)
	}
	if string(actual) != expected {
		t.Fatalf("got canonical JSON %s, want %s", actual, expected)
	}
}

func TestRFC8785RejectsAmbiguousJSON(t *testing.T) {
	invalid := []string{
		`{"duplicate":1,"duplicate":2}`,
		`{"unpaired":"\ud800"}`,
		`{"low":"\udc00"}`,
		`{"trailing":1} null`,
		`{"nan":NaN}`,
		`{"number":01}`,
		`{"number":1.}`,
		`{"number":1e}`,
		`{"number":1e9999}`,
	}
	for _, input := range invalid {
		t.Run(input, func(t *testing.T) {
			if _, err := CanonicalizeJSON([]byte(input)); err == nil {
				t.Fatal("ambiguous or invalid JSON accepted")
			}
		})
	}
	deep := strings.Repeat("[", maxJSONDepth+1) + "0" + strings.Repeat("]", maxJSONDepth+1)
	if _, err := CanonicalizeJSON([]byte(deep)); err == nil {
		t.Fatal("excessive JSON depth accepted")
	}
}

func TestRFC8785UsesUTF16PropertyOrder(t *testing.T) {
	actual, err := CanonicalizeJSON([]byte(`{"\ue000":1,"\ud800\udc00":2}`))
	if err != nil {
		t.Fatal(err)
	}
	expected := "{\"\U00010000\":2,\"\uE000\":1}"
	if string(actual) != expected {
		t.Fatalf("got %s, want %s", actual, expected)
	}
}

func TestTypedRequestIDParser(t *testing.T) {
	for _, valid := range []string{"0", "-1", "1", "9223372036854775807", `"id-1"`} {
		if _, err := ParseRPCID([]byte(valid)); err != nil {
			t.Errorf("valid request ID %s rejected: %v", valid, err)
		}
	}
	for _, invalid := range []string{"-0", "01", "1.0", "1e0", "null", "true", `"1`} {
		if _, err := ParseRPCID([]byte(invalid)); err == nil {
			t.Errorf("invalid request ID %s accepted", invalid)
		}
	}
}

func TestConnectionProofBinaryRoundTripAndStrictLength(t *testing.T) {
	message := ConnectionProofMessage{
		ConnectionID: "conn_binary_001", ServerNonce: stringOfByte(1), ClientNonce: stringOfByte(2),
		WorkspaceKey: "ws1_0123456789abcdef0123", SessionID: "sess_binary_001", Role: RoleRANGER,
		PrincipalGeneration: 7, KeyID: "ed25519_AAAAAAAAAAAAAAAAAAAAAA", ProofAlgorithm: Algorithm,
	}
	canonical, err := message.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := ParseConnectionProofMessage(canonical)
	if err != nil {
		t.Fatalf("valid binary message rejected: %v", err)
	}
	roundTrip, err := parsed.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(canonical, roundTrip) {
		t.Fatal("binary connection proof did not round trip")
	}
	for length := 0; length < len(canonical); length++ {
		if _, err := ParseConnectionProofMessage(canonical[:length]); err == nil {
			t.Fatalf("truncated connection proof of length %d accepted", length)
		}
	}
	for _, suffix := range [][]byte{{0}, {'\n'}, []byte("extra")} {
		if _, err := ParseConnectionProofMessage(append(append([]byte(nil), canonical...), suffix...)); err == nil {
			t.Fatal("trailing binary proof content accepted")
		}
	}
	invalidVersion := append([]byte(nil), canonical...)
	binary.BigEndian.PutUint32(invalidVersion[len(connectionProofDomain)+1:], 2)
	if _, err := ParseConnectionProofMessage(invalidVersion); err == nil {
		t.Fatal("unknown connection proof schema accepted")
	}
	connectionLengthOffset := len(connectionProofDomain) + 1 + 4
	invalidConnectionLength := append([]byte(nil), canonical...)
	binary.BigEndian.PutUint16(invalidConnectionLength[connectionLengthOffset:], 129)
	if _, err := ParseConnectionProofMessage(invalidConnectionLength); err == nil {
		t.Fatal("oversized connection ID accepted")
	}
	invalidUTF8 := append([]byte(nil), canonical...)
	invalidUTF8[connectionLengthOffset+2] = 0xff
	if _, err := ParseConnectionProofMessage(invalidUTF8); err == nil {
		t.Fatal("invalid UTF-8 accepted")
	}
	embeddedNUL := append([]byte(nil), canonical...)
	embeddedNUL[connectionLengthOffset+2] = 0
	if _, err := ParseConnectionProofMessage(embeddedNUL); err == nil {
		t.Fatal("embedded NUL accepted")
	}
}

func TestConnectionProofJSONRejectsUnknownAndDuplicateFields(t *testing.T) {
	now := fixedTestTime()
	engine := newTestEngine(t, func() time.Time { return now })
	client := newTestClient(t, engine, "ws1_0123456789abcdef0123", RoleTARS, 1, 77)
	confirmed, err := engine.ConfirmPrincipal(client.principal.ID, 1)
	if err != nil {
		t.Fatal(err)
	}
	client.principal = confirmed
	challenge, err := engine.StartConnection(t.Context(), client.principal.KeyID)
	if err != nil {
		t.Fatal(err)
	}
	serverNonce, _ := decodeBase64URL(challenge.ServerNonce, 32)
	proof := ConnectionProof{ConnectionID: challenge.ConnectionID, ClientNonce: client.clientNonce, WorkspaceKey: client.principal.WorkspaceKey, SessionID: client.principal.SessionID, Role: client.principal.Role, PrincipalGeneration: 1, KeyID: client.principal.KeyID, ProofAlgorithm: Algorithm}
	proof.Signature, err = SignConnectionProof(client.privateKey, proof, serverNonce)
	if err != nil {
		t.Fatal(err)
	}
	validJSON, err := CanonicalJSON(proof)
	if err != nil {
		t.Fatal(err)
	}
	unknown := append(append([]byte(nil), validJSON[:len(validJSON)-1]...), []byte(`,"unknown":true}`)...)
	if _, err := engine.VerifyConnectionProofJSON(t.Context(), unknown); err == nil {
		t.Fatal("unknown connection proof field accepted")
	}
	incorrectCase := bytes.Replace(validJSON, []byte(`"connectionId"`), []byte(`"ConnectionId"`), 1)
	if _, err := engine.VerifyConnectionProofJSON(t.Context(), incorrectCase); err == nil {
		t.Fatal("incorrectly cased connection proof field accepted")
	}
	duplicate := append(append([]byte(nil), validJSON[:len(validJSON)-1]...), []byte(`,"role":"COOP"}`)...)
	if _, err := engine.VerifyConnectionProofJSON(t.Context(), duplicate); err == nil {
		t.Fatal("duplicate connection proof field accepted")
	}
	if _, err := engine.VerifyConnectionProofJSON(t.Context(), validJSON); err != nil {
		t.Fatalf("valid proof rejected after adversarial attempts: %v", err)
	}
}

func fixedTestTime() (result time.Time) {
	return time.UnixMilli(1797238445314)
}

func TestCanonicalJSONRejectsInvalidStructuredUTF8(t *testing.T) {
	invalidValues := []any{
		string([]byte{0xff}),
		map[string]string{"valid": string([]byte{0xff})},
		map[string]string{string([]byte{0xff}): "valid"},
		struct {
			Value string `json:"value"`
		}{Value: string([]byte{0xff})},
	}
	for _, value := range invalidValues {
		if _, err := CanonicalJSON(value); err == nil {
			t.Fatalf("invalid structured UTF-8 accepted for %T", value)
		}
	}
}

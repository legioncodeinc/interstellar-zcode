package clientauth

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/legioncodeinc/interstellar-supervisor/internal/api"
	"github.com/legioncodeinc/interstellar-supervisor/internal/auth"
)

type authBackend struct {
	engine      *auth.Engine
	routeParams []byte
}

func (b *authBackend) Dispatch(ctx context.Context, req api.Request) (json.RawMessage, error) {
	switch req.Method {
	case "connection_start":
		var params struct {
			KeyID string `json:"keyId"`
		}
		if err := json.Unmarshal(req.Params, &params); err != nil {
			return nil, err
		}
		challenge, err := b.engine.StartConnection(ctx, params.KeyID)
		if err != nil {
			return nil, err
		}
		return api.JSON(challenge)
	case "connection_proof":
		result, err := b.engine.VerifyConnectionProofJSON(ctx, req.Params)
		if err != nil {
			return nil, err
		}
		return api.JSON(result)
	default:
		rpcID, err := auth.ParseRPCID(req.RPCID)
		if err != nil {
			return nil, err
		}
		principal, err := b.engine.VerifyRequest(ctx, req.Method, rpcID, req.Params, nil)
		if err != nil {
			return nil, err
		}
		b.routeParams = append([]byte(nil), req.Params...)
		return api.JSON(map[string]any{"ok": true, "sender": principal.Role})
	}
}

func TestSignerProducesVerifiableProofWithoutLeakingSeed(t *testing.T) {
	publicKey, privateKey, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	keyID, err := auth.PublicKeyID(publicKey)
	if err != nil {
		t.Fatal(err)
	}
	identity := auth.Identity{WorkspaceKey: "ws1_0123456789abcdef0123", SessionID: "sess_fixture-1", Role: auth.RoleTARS, PrincipalGeneration: 1, KeyID: keyID}
	engine, err := auth.NewEngine(auth.Config{})
	if err != nil {
		t.Fatal(err)
	}
	principal, err := engine.RegisterPrincipal(auth.Principal{WorkspaceKey: identity.WorkspaceKey, Role: identity.Role, SessionID: identity.SessionID, PrincipalGeneration: identity.PrincipalGeneration, KeyID: identity.KeyID, PublicKey: publicKey})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = engine.ConfirmPrincipal(principal.ID, 1); err != nil {
		t.Fatal(err)
	}
	backend := &authBackend{engine: engine}
	signer := NewSigner(backend, identity, privateKey)
	result, err := signer.Dispatch(context.Background(), api.Request{ProtocolVersion: 1, Method: "route", RPCID: json.RawMessage("1"), Params: json.RawMessage(`{"kind":"handoff","text":"test","idempotencyKey":"fixture_000003"}`)})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(result), `"sender":"TARS"`) {
		t.Fatalf("unexpected result %s", result)
	}
	encoded := base64.RawURLEncoding.EncodeToString(privateKey.Seed())
	if strings.Contains(string(backend.routeParams), encoded) {
		t.Fatal("private key seed leaked into request")
	}
	var proof struct {
		Signature       string `json:"signature"`
		RequestSequence uint64 `json:"requestSequence"`
	}
	var envelope map[string]json.RawMessage
	if err := json.Unmarshal(backend.routeParams, &envelope); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(envelope["proof"], &proof); err != nil {
		t.Fatal(err)
	}
	if proof.Signature == "" || proof.RequestSequence != 1 {
		t.Fatalf("missing proof %#v", proof)
	}
}

func TestLoadIdentityRequiresPrivateFile(t *testing.T) {
	publicKey, privateKey, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	keyID, _ := auth.PublicKeyID(publicKey)
	identity := IdentityFile{SchemaVersion: 1, Identity: auth.Identity{WorkspaceKey: "ws1_0123456789abcdef0123", SessionID: "sess_fixture-2", Role: auth.RoleCOOP, PrincipalGeneration: 2, KeyID: keyID}, PrivateKey: base64.RawURLEncoding.EncodeToString(privateKey.Seed())}
	data, _ := json.Marshal(identity)
	directory := filepath.Join(t.TempDir(), "identities", "fixture")
	if err := os.MkdirAll(directory, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(directory, "identity.json")
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := LoadIdentity(path); api.ErrorCode(err) != "principalProofRequired" {
		t.Fatalf("insecure key accepted: %v", err)
	}
	if err := os.Chmod(path, 0o600); err != nil {
		t.Fatal(err)
	}
	loaded, key, err := LoadIdentity(path)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.PrivateKey != "" || !key.Equal(privateKey) {
		t.Fatal("identity load did not erase serialized key")
	}
}

// Package clientauth keeps private keys in the crew-facing client process.
package clientauth

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/legioncodeinc/interstellar-supervisor/internal/api"
	"github.com/legioncodeinc/interstellar-supervisor/internal/auth"
)

type IdentityFile struct {
	SchemaVersion int `json:"schemaVersion"`
	auth.Identity
	PrivateKey string `json:"privateKey"`
}

func LoadIdentity(path string) (IdentityFile, ed25519.PrivateKey, error) {
	var identity IdentityFile
	clean := filepath.Clean(path)
	if path == "" || !filepath.IsAbs(clean) {
		return identity, nil, api.Reject("principalProofRequired")
	}
	for current := clean; ; current = filepath.Dir(current) {
		info, err := os.Lstat(current)
		if err != nil || info.Mode()&os.ModeSymlink != 0 {
			return identity, nil, api.Reject("principalProofRequired")
		}
		parent := filepath.Dir(current)
		if parent == current || filepath.Base(parent) == "identities" {
			break
		}
	}
	info, err := os.Lstat(clean)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0o600 {
		return identity, nil, api.Reject("principalProofRequired")
	}
	data, err := os.ReadFile(clean)
	if err != nil || len(data) > 4096 {
		return identity, nil, api.Reject("principalProofRequired")
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&identity); err != nil || identity.SchemaVersion != 1 || identity.Identity.Validate() != nil {
		return IdentityFile{}, nil, api.Reject("principalProofRequired")
	}
	seed, err := base64.RawURLEncoding.DecodeString(identity.PrivateKey)
	if err != nil || len(seed) != ed25519.SeedSize {
		return IdentityFile{}, nil, api.Reject("principalProofRequired")
	}
	privateKey := ed25519.NewKeyFromSeed(seed)
	keyID, err := auth.PublicKeyID(privateKey.Public().(ed25519.PublicKey))
	if err != nil || keyID != identity.KeyID {
		return IdentityFile{}, nil, api.Reject("principalProofRequired")
	}
	identity.PrivateKey = ""
	return identity, privateKey, nil
}

type Dispatcher interface {
	Dispatch(context.Context, api.Request) (json.RawMessage, error)
}

type Signer struct {
	backend    Dispatcher
	identity   auth.Identity
	workspace  string
	privateKey ed25519.PrivateKey

	mu              sync.Mutex
	connectionID    string
	clientNonce     string
	proofGeneration uint64
	expiresAt       time.Time
	sequence        uint64
	lastTimestamp   int64
}

func NewSigner(backend Dispatcher, identity auth.Identity, privateKey ed25519.PrivateKey) *Signer {
	return &Signer{backend: backend, identity: identity, workspace: identity.WorkspaceKey, privateKey: append(ed25519.PrivateKey(nil), privateKey...)}
}

func (s *Signer) WorkspaceKey() string { return s.workspace }

func (s *Signer) Dispatch(ctx context.Context, req api.Request) (json.RawMessage, error) {
	if req.Method == "connectionInfo" || req.Method == "connection_start" || req.Method == "connection_proof" {
		return s.backend.Dispatch(ctx, req)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.connectionID == "" || !time.Now().Before(s.expiresAt.Add(-5*time.Second)) {
		s.connectionID = ""
		if err := s.authenticate(ctx); err != nil {
			return nil, err
		}
	}
	if len(req.Params) == 0 {
		req.Params = json.RawMessage("{}")
	}
	var envelope map[string]json.RawMessage
	if err := json.Unmarshal(req.Params, &envelope); err != nil {
		return nil, api.Reject("principalProofRejected")
	}
	delete(envelope, "proof")
	application, err := json.Marshal(envelope)
	if err != nil {
		return nil, api.Reject("principalProofRejected")
	}
	canonical, err := auth.CanonicalizeJSON(application)
	if err != nil {
		return nil, api.Reject("principalProofRejected")
	}
	rpcID, err := auth.ParseRPCID(req.RPCID)
	if err != nil {
		return nil, api.Reject("principalProofRejected")
	}
	s.sequence++
	s.lastTimestamp = maxInt64(time.Now().UnixMilli(), s.lastTimestamp+1)
	message := auth.RequestProofMessage{
		SchemaVersion: auth.SchemaVersion, Method: req.Method, RequestID: rpcID,
		ConnectionID: s.connectionID, RequestSequence: s.sequence,
		ProofGeneration: s.proofGeneration, ClientNonce: s.clientNonce,
		TimestampMS: s.lastTimestamp, Identity: s.identity, Params: canonical,
	}
	proof, err := auth.SignToolProof(s.privateKey, message)
	if err != nil {
		return nil, safeError(err)
	}
	proofJSON, _ := json.Marshal(proof)
	envelope["proof"] = proofJSON
	req.Params, err = json.Marshal(envelope)
	if err != nil {
		return nil, api.Reject("principalProofRejected")
	}
	return s.backend.Dispatch(ctx, req)
}

func (s *Signer) authenticate(ctx context.Context) error {
	params, _ := json.Marshal(map[string]string{"keyId": s.identity.KeyID})
	result, err := s.backend.Dispatch(ctx, api.Request{ProtocolVersion: api.ProtocolVersion, Method: "connection_start", Params: params})
	if err != nil {
		return err
	}
	var challenge auth.ConnectionChallenge
	if err := json.Unmarshal(result, &challenge); err != nil || challenge.ConnectionID == "" {
		return api.Reject("principalProofRejected")
	}
	nonce := make([]byte, 32)
	if _, err := rand.Read(nonce); err != nil {
		return api.Reject("principalProofRejected")
	}
	clientNonce := base64.RawURLEncoding.EncodeToString(nonce)
	proof := auth.ConnectionProof{
		ConnectionID: challenge.ConnectionID, ClientNonce: clientNonce,
		WorkspaceKey: s.identity.WorkspaceKey, SessionID: s.identity.SessionID,
		Role: s.identity.Role, PrincipalGeneration: s.identity.PrincipalGeneration,
		KeyID: s.identity.KeyID, ProofAlgorithm: auth.Algorithm,
	}
	serverNonce, err := decodeNonce(challenge.ServerNonce)
	if err != nil {
		return api.Reject("principalProofRejected")
	}
	proof.Signature, err = auth.SignConnectionProof(s.privateKey, proof, serverNonce)
	if err != nil {
		return safeError(err)
	}
	proofJSON, _ := json.Marshal(proof)
	result, err = s.backend.Dispatch(ctx, api.Request{ProtocolVersion: api.ProtocolVersion, Method: "connection_proof", Params: proofJSON})
	if err != nil {
		return err
	}
	var accepted auth.ConnectionProofResult
	if err := json.Unmarshal(result, &accepted); err != nil || !accepted.OK || accepted.ConnectionID != challenge.ConnectionID {
		return api.Reject("principalProofRejected")
	}
	s.connectionID = accepted.ConnectionID
	s.clientNonce = clientNonce
	s.proofGeneration = accepted.ProofGeneration
	s.expiresAt = accepted.ExpiresAt
	s.sequence = 0
	s.lastTimestamp = 0
	return nil
}

func safeError(err error) error {
	if code := auth.CodeOf(err); code != "" {
		return api.Reject(string(code))
	}
	return api.Reject("principalProofRejected")
}

func decodeNonce(value string) ([]byte, error) {
	decoded, err := base64.URLEncoding.DecodeString(value)
	if err == nil && len(decoded) == 32 {
		return decoded, nil
	}
	decoded, err = base64.RawURLEncoding.DecodeString(value)
	if err != nil || len(decoded) != 32 {
		return nil, api.Reject("principalProofRejected")
	}
	return decoded, nil
}

func maxInt64(left, right int64) int64 {
	if left > right {
		return left
	}
	return right
}

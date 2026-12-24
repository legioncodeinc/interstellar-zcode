// Package bootstrap implements explicit local principal enrollment and restoration.
package bootstrap

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"time"

	"github.com/legioncodeinc/interstellar-supervisor/internal/api"
	"github.com/legioncodeinc/interstellar-supervisor/internal/auth"
	"github.com/legioncodeinc/interstellar-supervisor/internal/clientauth"
	"github.com/legioncodeinc/interstellar-supervisor/internal/store"
	"github.com/legioncodeinc/interstellar-supervisor/internal/workspace"
)

type Registration struct {
	SchemaVersion       int                 `json:"schemaVersion"`
	PrincipalID         string              `json:"principalId"`
	WorkspaceKey        string              `json:"workspaceKey"`
	SessionID           string              `json:"sessionId"`
	Role                auth.Role           `json:"role"`
	PrincipalGeneration uint64              `json:"principalGeneration"`
	KeyID               string              `json:"keyId"`
	PublicKey           string              `json:"publicKey"`
	State               auth.PrincipalState `json:"state"`
	RegisteredAt        time.Time           `json:"registeredAt"`
	VerifiedAt          *time.Time          `json:"verifiedAt"`
	EvidenceCode        string              `json:"evidenceCode"`
}

type GenerateResult struct {
	PrincipalID  string       `json:"principalId"`
	IdentityFile string       `json:"identityFile"`
	Registration Registration `json:"registration"`
}

func RegistrationPath(workspaceKey, principalID string) string {
	return "projects/" + workspaceKey + "/principals/" + principalID + "/registration.json"
}

func Generate(state *store.Store, clientRoot string, binding workspace.Binding, sessionID string, role auth.Role, generation uint64) (GenerateResult, error) {
	return generate(state, clientRoot, binding, sessionID, role, generation, state.WriteJSON)
}

func generate(state *store.Store, clientRoot string, binding workspace.Binding, sessionID string, role auth.Role, generation uint64, writeJSON func(string, any) error) (GenerateResult, error) {
	if state == nil || !binding.InteractiveCompatible || !binding.Enabled {
		return GenerateResult{}, api.Reject("workspaceVerificationRequired")
	}
	publicKey, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return GenerateResult{}, api.Reject("principalProofRejected")
	}
	keyID, err := auth.PublicKeyID(publicKey)
	if err != nil {
		return GenerateResult{}, api.Reject("principalProofRejected")
	}
	identity := auth.Identity{WorkspaceKey: binding.WorkspaceKey, SessionID: sessionID, Role: role, PrincipalGeneration: generation, KeyID: keyID}
	if err := identity.Validate(); err != nil {
		return GenerateResult{}, api.Reject("principalProofRejected")
	}
	principalID, err := auth.PrincipalID(identity)
	if err != nil {
		return GenerateResult{}, api.Reject("principalProofRejected")
	}
	now := time.Now().UTC()
	registration := Registration{
		SchemaVersion: 1, PrincipalID: principalID, WorkspaceKey: identity.WorkspaceKey,
		SessionID: identity.SessionID, Role: identity.Role, PrincipalGeneration: identity.PrincipalGeneration,
		KeyID: identity.KeyID, PublicKey: base64.RawURLEncoding.EncodeToString(publicKey),
		State: auth.PrincipalPendingVerification, RegisteredAt: now, EvidenceCode: "principalPendingVerification",
	}
	var existing Registration
	if err := state.ReadJSON(RegistrationPath(identity.WorkspaceKey, principalID), &existing); err == nil {
		return GenerateResult{}, api.Reject("principalConflict")
	} else if !store.IsNotFound(err) {
		return GenerateResult{}, api.Reject("storageRejected")
	}
	private := clientauth.IdentityFile{SchemaVersion: 1, Identity: identity, PrivateKey: base64.RawURLEncoding.EncodeToString(privateKey.Seed())}
	data, _ := json.Marshal(private)
	privatePath := filepath.Join(clientRoot, principalID, "identity.json")
	if err := writeNewPrivateFile(privatePath, append(data, '\n')); err != nil {
		return GenerateResult{}, err
	}
	if err := writeJSON(RegistrationPath(identity.WorkspaceKey, principalID), registration); err != nil {
		_ = os.Remove(privatePath)
		_ = os.Remove(filepath.Dir(privatePath))
		return GenerateResult{}, api.Reject("storageRejected")
	}
	return GenerateResult{PrincipalID: principalID, IdentityFile: privatePath, Registration: registration}, nil
}

type HostObservation struct {
	SessionRegistered       bool   `json:"sessionRegistered"`
	WorkspaceMatchesBinding bool   `json:"workspaceMatchesBinding"`
	ActivationEvidence      string `json:"activationEvidence"`
}

func Confirm(state *store.Store, registration Registration, observation HostObservation) (Registration, error) {
	if !observation.SessionRegistered || !observation.WorkspaceMatchesBinding || observation.ActivationEvidence != "nativeActivationObserved" {
		return Registration{}, api.Reject("principalPendingVerification")
	}
	path := RegistrationPath(registration.WorkspaceKey, registration.PrincipalID)
	var current Registration
	if err := state.ReadJSON(path, &current); err != nil {
		return Registration{}, api.Reject("principalProofRequired")
	}
	if current.PrincipalID != registration.PrincipalID || current.KeyID != registration.KeyID || current.PublicKey != registration.PublicKey || current.State != auth.PrincipalPendingVerification {
		return Registration{}, api.Reject("principalProofRejected")
	}
	now := time.Now().UTC()
	current.State = auth.PrincipalPendingProof
	current.VerifiedAt = &now
	current.EvidenceCode = "principalActivationObserved"
	if err := state.WriteJSON(path, current); err != nil {
		return Registration{}, api.Reject("storageRejected")
	}
	return current, nil
}

func ReadRegistration(state *store.Store, data []byte) (Registration, error) {
	var registration Registration
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&registration); err != nil || registration.SchemaVersion != 1 || registration.PrincipalID == "" {
		return Registration{}, api.Reject("principalProofRejected")
	}
	identity := auth.Identity{WorkspaceKey: registration.WorkspaceKey, SessionID: registration.SessionID, Role: registration.Role, PrincipalGeneration: registration.PrincipalGeneration, KeyID: registration.KeyID}
	if identity.Validate() != nil {
		return Registration{}, api.Reject("principalProofRejected")
	}
	principalID, _ := auth.PrincipalID(identity)
	if principalID != registration.PrincipalID {
		return Registration{}, api.Reject("principalProofRejected")
	}
	key, err := base64.RawURLEncoding.DecodeString(registration.PublicKey)
	if err != nil || len(key) != ed25519.PublicKeySize {
		return Registration{}, api.Reject("principalProofRejected")
	}
	keyID, _ := auth.PublicKeyID(key)
	if keyID != registration.KeyID {
		return Registration{}, api.Reject("principalProofRejected")
	}
	return registration, nil
}

func Restore(state *store.Store, engine *auth.Engine) error {
	projects, err := state.List("projects")
	if store.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return api.Reject("storageRejected")
	}
	for _, project := range projects {
		if !project.Directory {
			continue
		}
		rows, err := state.List("projects/" + project.Name + "/principals")
		if store.IsNotFound(err) {
			continue
		}
		if err != nil {
			return api.Reject("storageRejected")
		}
		for _, row := range rows {
			if !row.Directory {
				continue
			}
			data, err := readRegistrationFile(state, project.Name, row.Name)
			if err != nil {
				return err
			}
			registration, err := ReadRegistration(state, data)
			if err != nil {
				return err
			}
			completedProof := false
			switch registration.State {
			case auth.PrincipalRevoked:
				continue
			case auth.PrincipalPendingVerification, auth.PrincipalPendingProof:
			case auth.PrincipalStarting, auth.PrincipalOwned, auth.PrincipalReady:
				completedProof = true
			default:
				return api.Reject("principalProofRejected")
			}
			key, _ := base64.RawURLEncoding.DecodeString(registration.PublicKey)
			principal, err := engine.RegisterPrincipal(auth.Principal{WorkspaceKey: registration.WorkspaceKey, SessionID: registration.SessionID, Role: registration.Role, PrincipalGeneration: registration.PrincipalGeneration, KeyID: registration.KeyID, PublicKey: key})
			if err != nil {
				return api.Reject("principalProofRejected")
			}
			if completedProof {
				if _, err := engine.ConfirmPrincipal(principal.ID, registration.PrincipalGeneration); err != nil {
					return api.Reject("principalProofRejected")
				}
			}
		}
	}
	return nil
}

func readRegistrationFile(state *store.Store, workspaceKey, principalID string) ([]byte, error) {
	var registration Registration
	if err := state.ReadJSON(RegistrationPath(workspaceKey, principalID), &registration); err != nil {
		return nil, api.Reject("principalProofRequired")
	}
	data, _ := json.Marshal(registration)
	return data, nil
}

func writeNewPrivateFile(path string, data []byte) error {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return api.Reject("principalProofRejected")
	}
	root := filepath.Dir(filepath.Dir(path))
	if err := os.MkdirAll(root, 0o700); err != nil {
		return api.Reject("principalProofRejected")
	}
	for current := root; ; current = filepath.Dir(current) {
		info, err := os.Lstat(current)
		if err != nil || info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
			return api.Reject("principalProofRejected")
		}
		parent := filepath.Dir(current)
		if parent == current || filepath.Base(parent) == "identities" {
			break
		}
	}
	if err := os.Mkdir(filepath.Dir(path), 0o700); err != nil {
		return api.Reject("principalConflict")
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return api.Reject("principalConflict")
	}
	ok := false
	defer func() {
		file.Close()
		if !ok {
			_ = os.Remove(path)
			_ = os.Remove(filepath.Dir(path))
		}
	}()
	if _, err := file.Write(data); err != nil {
		return api.Reject("principalProofRejected")
	}
	if err := file.Sync(); err != nil {
		return api.Reject("principalProofRejected")
	}
	ok = true
	return nil
}

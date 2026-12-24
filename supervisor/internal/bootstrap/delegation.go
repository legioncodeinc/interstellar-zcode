package bootstrap

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/legioncodeinc/interstellar-supervisor/internal/api"
	"github.com/legioncodeinc/interstellar-supervisor/internal/auth"
	"github.com/legioncodeinc/interstellar-supervisor/internal/store"
	"github.com/legioncodeinc/interstellar-supervisor/internal/workspace"
)

const DelegationMethod = "operator.identity.delegate"
const DelegationPendingChildObservation = "pending-child-observation"

type DelegationParent struct {
	PrincipalID     string    `json:"principalId"`
	Role            auth.Role `json:"role"`
	SessionID       string    `json:"sessionId"`
	ClaimGeneration uint64    `json:"claimGeneration"`
}

type DelegationChild struct {
	SessionID           string    `json:"sessionId"`
	Role                auth.Role `json:"role"`
	PrincipalGeneration uint64    `json:"principalGeneration"`
	PublicKey           string    `json:"publicKey"`
	ProofAlgorithm      string    `json:"proofAlgorithm"`
	Scope               string    `json:"scope"`
}

type DelegationFixChipBinding struct {
	IncidentID   string `json:"incidentId"`
	WorkspaceKey string `json:"workspaceKey"`
	ChipID       string `json:"chipId"`
}

type DelegationRequest struct {
	SchemaVersion  int                       `json:"schemaVersion"`
	Operation      string                    `json:"operation"`
	DelegationID   string                    `json:"delegationId"`
	WorkspaceKey   string                    `json:"workspaceKey"`
	Parent         DelegationParent          `json:"parent"`
	Child          DelegationChild           `json:"child"`
	IncidentID     string                    `json:"incidentId,omitempty"`
	IncidentState  string                    `json:"incidentState,omitempty"`
	FixChipBinding *DelegationFixChipBinding `json:"fixChipBinding,omitempty"`
}

type DelegationRecord struct {
	SchemaVersion    int               `json:"schemaVersion"`
	DelegationID     string            `json:"delegationId"`
	WorkspaceKey     string            `json:"workspaceKey"`
	Request          DelegationRequest `json:"request"`
	RequestHash      string            `json:"requestHash"`
	ChildPrincipalID string            `json:"childPrincipalId"`
	RosterGeneration uint64            `json:"rosterGeneration"`
	State            string            `json:"state"`
	CreatedAt        time.Time         `json:"createdAt"`
}

type DelegationResult struct {
	DelegationID        string `json:"delegationId"`
	State               string `json:"state"`
	PrincipalGeneration uint64 `json:"principalGeneration"`
	EvidenceCode        string `json:"evidenceCode"`
}

type DelegationReceipt struct {
	SchemaVersion int       `json:"schemaVersion"`
	DelegationID  string    `json:"delegationId"`
	WorkspaceKey  string    `json:"workspaceKey"`
	RequestHash   string    `json:"requestHash"`
	State         string    `json:"state"`
	CreatedAt     time.Time `json:"createdAt"`
}

func (request DelegationRequest) ChildIdentity() (auth.Identity, ed25519.PublicKey, error) {
	publicKey, err := base64.RawURLEncoding.DecodeString(request.Child.PublicKey)
	if err != nil || len(publicKey) != ed25519.PublicKeySize || base64.RawURLEncoding.EncodeToString(publicKey) != request.Child.PublicKey {
		return auth.Identity{}, nil, api.Reject("delegationRejected")
	}
	keyID, err := auth.PublicKeyID(publicKey)
	if err != nil {
		return auth.Identity{}, nil, api.Reject("delegationRejected")
	}
	identity := auth.Identity{
		WorkspaceKey: request.WorkspaceKey, SessionID: request.Child.SessionID,
		Role: request.Child.Role, PrincipalGeneration: request.Child.PrincipalGeneration, KeyID: keyID,
	}
	if identity.Validate() != nil {
		return auth.Identity{}, nil, api.Reject("delegationRejected")
	}
	return identity, publicKey, nil
}

func (request DelegationRequest) Validate() error {
	identity, _, err := request.ChildIdentity()
	if err != nil {
		return err
	}
	if request.SchemaVersion != 1 || request.Operation != "delegate-principal" || request.WorkspaceKey != identity.WorkspaceKey ||
		!validDelegationID(request.DelegationID) || request.Parent.Role != auth.RoleTARS && request.Parent.Role != auth.RoleBRAND ||
		request.Parent.SessionID == "" || request.Parent.ClaimGeneration == 0 || request.Parent.PrincipalID == "" ||
		request.Child.Role == auth.RoleTARS || !request.Child.Role.Valid() || request.Child.ProofAlgorithm != auth.Algorithm ||
		request.Child.SessionID == request.Parent.SessionID || strings.TrimSpace(request.Child.Scope) == "" || len(request.Child.Scope) > 1024 {
		return api.Reject("delegationRejected")
	}
	if request.Parent.Role == auth.RoleTARS {
		if request.IncidentID != "" || request.IncidentState != "" || request.FixChipBinding != nil {
			return api.Reject("delegationRejected")
		}
	} else if request.Child.Role != auth.RoleCOOP || request.IncidentState != "open" ||
		!validIncidentID(request.IncidentID) || request.FixChipBinding == nil ||
		request.FixChipBinding.IncidentID != request.IncidentID || request.FixChipBinding.WorkspaceKey != request.WorkspaceKey ||
		request.FixChipBinding.ChipID != request.Child.Scope {
		return api.Reject("delegationRejected")
	}
	parentIdentity := auth.Identity{
		WorkspaceKey: request.WorkspaceKey, SessionID: request.Parent.SessionID,
		Role: request.Parent.Role, PrincipalGeneration: 1, KeyID: "ed25519_parent",
	}
	if parentIdentity.Validate() != nil {
		return api.Reject("delegationRejected")
	}
	return nil
}

func validIncidentID(value string) bool {
	if len(value) < 8 || len(value) > 140 || strings.TrimSpace(value) != value {
		return false
	}
	for _, char := range value {
		if char >= 'a' && char <= 'z' || char >= 'A' && char <= 'Z' || char >= '0' && char <= '9' || char == '_' || char == '-' {
			continue
		}
		return false
	}
	return true
}

func validDelegationID(value string) bool {
	if len(value) < len("deleg_")+8 || len(value) > 140 || !strings.HasPrefix(value, "deleg_") {
		return false
	}
	for _, char := range value[len("deleg_"):] {
		if char >= 'a' && char <= 'z' || char >= 'A' && char <= 'Z' || char >= '0' && char <= '9' || char == '_' || char == '-' {
			continue
		}
		return false
	}
	return true
}

func ParseDelegationRequest(data []byte) (DelegationRequest, []byte, error) {
	var request DelegationRequest
	if len(data) == 0 || len(data) > 65536 {
		return request, nil, api.Reject("delegationRejected")
	}
	canonical, err := auth.CanonicalizeJSON(data)
	if err != nil {
		return request, nil, api.Reject("delegationRejected")
	}
	decoder := json.NewDecoder(bytes.NewReader(canonical))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&request); err != nil {
		return DelegationRequest{}, nil, api.Reject("delegationRejected")
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return DelegationRequest{}, nil, api.Reject("delegationRejected")
	}
	if err := request.Validate(); err != nil {
		return DelegationRequest{}, nil, err
	}
	canonical, err = auth.CanonicalJSON(request)
	if err != nil {
		return DelegationRequest{}, nil, api.Reject("delegationRejected")
	}
	return request, canonical, nil
}

func RequestHash(canonical []byte) string {
	digest := sha256.Sum256(canonical)
	return hex.EncodeToString(digest[:])
}

func DelegationPath(workspaceKey, delegationID string) string {
	return "projects/" + workspaceKey + "/delegations/" + delegationID + ".json"
}

func delegationReceiptPath(workspaceKey, delegationID string) string {
	return "projects/" + workspaceKey + "/delegations/" + delegationID + ".receipt.json"
}

func NewDelegationRegistration(request DelegationRequest) (Registration, error) {
	identity, publicKey, err := request.ChildIdentity()
	if err != nil {
		return Registration{}, err
	}
	principalID, err := auth.PrincipalID(identity)
	if err != nil {
		return Registration{}, api.Reject("delegationRejected")
	}
	return Registration{
		SchemaVersion: 1, PrincipalID: principalID, WorkspaceKey: identity.WorkspaceKey,
		SessionID: identity.SessionID, Role: identity.Role, PrincipalGeneration: identity.PrincipalGeneration,
		KeyID: identity.KeyID, PublicKey: base64.RawURLEncoding.EncodeToString(publicKey),
		State: auth.PrincipalPendingProof, RegisteredAt: time.Now().UTC(), EvidenceCode: "delegationPendingChildObservation",
	}, nil
}

func PendingDelegationResult(request DelegationRequest) DelegationResult {
	return DelegationResult{
		DelegationID: request.DelegationID, State: DelegationPendingChildObservation,
		PrincipalGeneration: request.Child.PrincipalGeneration, EvidenceCode: "delegationPendingChildObservation",
	}
}

func CheckDelegation(state *store.Store, request DelegationRequest) (bool, error) {
	if state == nil || request.Validate() != nil {
		return false, api.Reject("delegationRejected")
	}
	canonical, _ := auth.CanonicalJSON(request)
	_, found, err := readMatchingDelegation(state, request.WorkspaceKey, request.DelegationID, RequestHash(canonical))
	if err != nil {
		return false, err
	}
	if found {
		return true, nil
	}
	registration, err := NewDelegationRegistration(request)
	if err != nil {
		return false, err
	}
	var existing Registration
	if err := state.ReadJSON(RegistrationPath(registration.WorkspaceKey, registration.PrincipalID), &existing); err == nil {
		if existing.State != auth.PrincipalPendingVerification && existing.State != auth.PrincipalPendingProof || existing.WorkspaceKey != registration.WorkspaceKey || existing.SessionID != registration.SessionID || existing.Role != registration.Role || existing.PrincipalGeneration != registration.PrincipalGeneration || existing.KeyID != registration.KeyID || existing.PublicKey != registration.PublicKey {
			return false, api.Reject("delegationRejected")
		}
		if existing.State == auth.PrincipalPendingProof && !hasDelegationRuntimeAcceptance(state, request) {
			return false, api.Reject("delegationRejected")
		}
		return false, nil
	} else if !store.IsNotFound(err) {
		return false, api.Reject("storageRejected")
	}
	return false, nil
}

func SaveDelegation(state *store.Store, request DelegationRequest) (DelegationRecord, bool, error) {
	if state == nil || request.Validate() != nil {
		return DelegationRecord{}, false, api.Reject("delegationRejected")
	}
	canonical, _ := auth.CanonicalJSON(request)
	hash := RequestHash(canonical)
	if existing, found, err := readMatchingDelegation(state, request.WorkspaceKey, request.DelegationID, hash); err != nil {
		return DelegationRecord{}, false, err
	} else if found {
		if err := writeMissingDelegationReceipt(state, existing); err != nil {
			return DelegationRecord{}, false, err
		}
		return existing, true, nil
	}
	roster, err := readDelegationRoster(state, request.WorkspaceKey)
	if err != nil || !currentDelegationParent(roster, request) {
		return DelegationRecord{}, false, api.Reject("delegationRejected")
	}
	if err := verifyCurrentIncidentDelegation(state, request, roster); err != nil {
		return DelegationRecord{}, false, err
	}
	registration, err := NewDelegationRegistration(request)
	if err != nil {
		return DelegationRecord{}, false, err
	}
	registrationPath := RegistrationPath(registration.WorkspaceKey, registration.PrincipalID)
	var existingRegistration Registration
	if err := state.ReadJSON(registrationPath, &existingRegistration); err == nil {
		if existingRegistration.State != auth.PrincipalPendingVerification && existingRegistration.State != auth.PrincipalPendingProof || existingRegistration.WorkspaceKey != registration.WorkspaceKey || existingRegistration.SessionID != registration.SessionID || existingRegistration.Role != registration.Role || existingRegistration.PrincipalGeneration != registration.PrincipalGeneration || existingRegistration.KeyID != registration.KeyID || existingRegistration.PublicKey != registration.PublicKey {
			return DelegationRecord{}, false, api.Reject("delegationRejected")
		}
	} else if !store.IsNotFound(err) {
		return DelegationRecord{}, false, api.Reject("storageRejected")
	}
	now := time.Now().UTC()
	registration.RegisteredAt = now
	record := DelegationRecord{
		SchemaVersion: 1, DelegationID: request.DelegationID, WorkspaceKey: request.WorkspaceKey,
		Request: request, RequestHash: hash, ChildPrincipalID: registration.PrincipalID,
		RosterGeneration: roster.Generation, State: DelegationPendingChildObservation, CreatedAt: now,
	}
	if err := state.WriteJSON(registrationPath, registration); err != nil {
		return DelegationRecord{}, false, api.Reject("storageRejected")
	}
	if err := state.WriteJSON(DelegationPath(request.WorkspaceKey, request.DelegationID), record); err != nil {
		return DelegationRecord{}, false, api.Reject("storageRejected")
	}
	receipt := DelegationReceipt{
		SchemaVersion: 1, DelegationID: request.DelegationID, WorkspaceKey: request.WorkspaceKey,
		RequestHash: hash, State: record.State, CreatedAt: now,
	}
	if err := state.WriteJSON(delegationReceiptPath(request.WorkspaceKey, request.DelegationID), receipt); err != nil {
		return DelegationRecord{}, false, api.Reject("storageRejected")
	}
	return record, false, nil
}

func writeMissingDelegationReceipt(state *store.Store, record DelegationRecord) error {
	path := delegationReceiptPath(record.WorkspaceKey, record.DelegationID)
	var existing DelegationReceipt
	if err := state.ReadJSON(path, &existing); err == nil {
		return nil
	} else if !store.IsNotFound(err) {
		return api.Reject("storageRejected")
	}
	receipt := DelegationReceipt{
		SchemaVersion: 1, DelegationID: record.DelegationID, WorkspaceKey: record.WorkspaceKey,
		RequestHash: record.RequestHash, State: record.State, CreatedAt: record.CreatedAt,
	}
	if err := state.WriteJSON(path, receipt); err != nil {
		return api.Reject("storageRejected")
	}
	return nil
}

func readMatchingDelegation(state *store.Store, workspaceKey, delegationID, hash string) (DelegationRecord, bool, error) {
	var record DelegationRecord
	if err := state.ReadJSON(DelegationPath(workspaceKey, delegationID), &record); err != nil {
		if store.IsNotFound(err) {
			return DelegationRecord{}, false, nil
		}
		return DelegationRecord{}, false, api.Reject("storageRejected")
	}
	canonical, err := auth.CanonicalJSON(record.Request)
	if err != nil || record.SchemaVersion != 1 || record.DelegationID != delegationID ||
		record.WorkspaceKey != workspaceKey || record.RequestHash != RequestHash(canonical) {
		return DelegationRecord{}, false, api.Reject("delegationRejected")
	}
	if record.RequestHash != hash {
		return DelegationRecord{}, false, api.Reject("delegationRejected")
	}
	if err := validateDelegationRecord(state, record); err != nil {
		return DelegationRecord{}, false, err
	}
	return record, true, nil
}

func validateDelegationRecord(state *store.Store, record DelegationRecord) error {
	if record.SchemaVersion != 1 || record.Request.Validate() != nil || record.Request.DelegationID != record.DelegationID ||
		record.Request.WorkspaceKey != record.WorkspaceKey || record.State != DelegationPendingChildObservation || record.CreatedAt.IsZero() {
		return api.Reject("delegationRejected")
	}
	canonical, _ := auth.CanonicalJSON(record.Request)
	identity, _, _ := record.Request.ChildIdentity()
	principalID, _ := auth.PrincipalID(identity)
	if record.RequestHash != RequestHash(canonical) || record.ChildPrincipalID != principalID {
		return api.Reject("delegationRejected")
	}
	expected, err := NewDelegationRegistration(record.Request)
	if err != nil {
		return err
	}
	var registration Registration
	if err := state.ReadJSON(RegistrationPath(record.WorkspaceKey, principalID), &registration); err != nil {
		return api.Reject("delegationRejected")
	}
	if registration.PrincipalID != expected.PrincipalID || registration.WorkspaceKey != expected.WorkspaceKey ||
		registration.SessionID != expected.SessionID || registration.Role != expected.Role ||
		registration.PrincipalGeneration != expected.PrincipalGeneration || registration.KeyID != expected.KeyID ||
		registration.PublicKey != expected.PublicKey {
		return api.Reject("delegationRejected")
	}
	if registration.State != auth.PrincipalPendingProof && registration.State != auth.PrincipalStarting &&
		registration.State != auth.PrincipalOwned && registration.State != auth.PrincipalReady {
		return api.Reject("delegationRejected")
	}
	return nil
}

func readDelegationRoster(state *store.Store, workspaceKey string) (workspace.Roster, error) {
	roster := workspace.Roster{SchemaVersion: 1, WorkspaceKey: workspaceKey, Claims: []workspace.Claim{}, ReleaseTombstones: []workspace.ClaimTombstone{}}
	if err := state.ReadJSON("projects/"+workspaceKey+"/roster.json", &roster); err != nil && !store.IsNotFound(err) {
		return workspace.Roster{}, err
	}
	if roster.SchemaVersion != 1 || roster.WorkspaceKey != workspaceKey {
		return workspace.Roster{}, fmt.Errorf("invalid roster")
	}
	return roster, nil
}

func currentDelegationParent(roster workspace.Roster, request DelegationRequest) bool {
	for _, claim := range roster.Claims {
		if claim.Role == string(request.Parent.Role) && claim.SessionID == request.Parent.SessionID &&
			claim.State == "owned" && claim.ClaimGeneration == request.Parent.ClaimGeneration {
			return true
		}
	}
	return false
}

func verifyCurrentIncidentDelegation(state *store.Store, request DelegationRequest, roster workspace.Roster) error {
	if request.Parent.Role != auth.RoleBRAND {
		return nil
	}
	var storedParent Registration
	if err := state.ReadJSON(RegistrationPath(request.WorkspaceKey, request.Parent.PrincipalID), &storedParent); err != nil {
		return api.Reject("delegationRejected")
	}
	parent := auth.Principal{ID: storedParent.PrincipalID, WorkspaceKey: storedParent.WorkspaceKey, SessionID: storedParent.SessionID, Role: storedParent.Role, PrincipalGeneration: storedParent.PrincipalGeneration, KeyID: storedParent.KeyID, State: storedParent.State}
	return VerifyIncidentDelegation(state, request, parent, roster)
}

func DelegationForIdentity(state *store.Store, identity auth.Identity) (DelegationRecord, error) {
	if state == nil || identity.Validate() != nil {
		return DelegationRecord{}, api.Reject("delegationRejected")
	}
	records, err := pendingDelegations(state, identity.WorkspaceKey)
	if err != nil {
		return DelegationRecord{}, err
	}
	roster, err := readDelegationRoster(state, identity.WorkspaceKey)
	if err != nil {
		return DelegationRecord{}, api.Reject("delegationRejected")
	}
	var selected DelegationRecord
	found := false
	for _, record := range records {
		child, _, _ := record.Request.ChildIdentity()
		if child != identity {
			continue
		}
		if !currentDelegationParent(roster, record.Request) || found {
			return DelegationRecord{}, api.Reject("delegationRejected")
		}
		if err := verifyCurrentIncidentDelegation(state, record.Request, roster); err != nil {
			return DelegationRecord{}, err
		}
		selected, found = record, true
	}
	if !found {
		return DelegationRecord{}, api.Reject("delegationRejected")
	}
	return selected, nil
}

func verifyDelegatedClaim(state *store.Store, roster workspace.Roster, evidence workspace.ClaimEvidence) error {
	records, err := pendingDelegations(state, evidence.WorkspaceKey)
	if err != nil {
		return err
	}
	found := false
	for _, record := range records {
		if record.Request.Child.SessionID != evidence.SessionID || record.Request.Child.Role != auth.Role(evidence.Role) {
			continue
		}
		if !currentDelegationParent(roster, record.Request) || found {
			return api.Reject("delegationRejected")
		}
		if err := verifyCurrentIncidentDelegation(state, record.Request, roster); err != nil {
			return api.Reject("delegationRejected")
		}
		found = true
	}
	if !found {
		return api.Reject("delegationRejected")
	}
	return nil
}

func pendingDelegations(state *store.Store, workspaceKey string) ([]DelegationRecord, error) {
	root := "projects/" + workspaceKey + "/delegations"
	entries, err := state.List(root)
	if err != nil {
		return nil, api.Reject("delegationRejected")
	}
	if len(entries) > 256 {
		return nil, api.Reject("delegationRejected")
	}
	records := make([]DelegationRecord, 0, len(entries))
	for _, entry := range entries {
		if entry.Directory || !strings.HasSuffix(entry.Name, ".json") || strings.HasSuffix(entry.Name, ".receipt.json") || strings.HasSuffix(entry.Name, ".accepted.json") {
			continue
		}
		var record DelegationRecord
		if err := state.ReadJSON(root+"/"+entry.Name, &record); err != nil {
			return nil, api.Reject("delegationRejected")
		}
		if !validDelegationID(record.DelegationID) || entry.Name != record.DelegationID+".json" {
			return nil, api.Reject("delegationRejected")
		}
		canonical, err := auth.CanonicalJSON(record.Request)
		if err != nil || record.RequestHash != RequestHash(canonical) {
			return nil, api.Reject("delegationRejected")
		}
		if err := validateDelegationRecord(state, record); err != nil {
			return nil, err
		}
		records = append(records, record)
	}
	return records, nil
}

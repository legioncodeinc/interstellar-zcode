package auth

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	SchemaVersion   uint32 = 1
	Algorithm              = "Ed25519"
	ProtocolVersion        = "1"
)

type Code string

const (
	CodePrincipalUnknown             Code = "principalUnknown"
	CodePrincipalPendingVerification Code = "principalPendingVerification"
	CodePrincipalProofRequired       Code = "principalProofRequired"
	CodePrincipalProofRejected       Code = "principalProofRejected"
	CodePrincipalRevoked             Code = "principalRevoked"
	CodePrincipalGenerationStale     Code = "principalGenerationStale"
	CodeConnectionNonceRejected      Code = "connectionNonceRejected"
	CodeRequestReplayRejected        Code = "requestReplayRejected"
	CodeWorkspaceScopeRejected       Code = "workspaceScopeRejected"
	CodeMailboxConsumerRejected      Code = "mailboxConsumerRejected"
	CodeDelegationRejected           Code = "delegationRejected"
)

type Error struct {
	Code   Code
	Reason string
	cause  error
}

func (e *Error) Error() string {
	if e.Reason != "" {
		return string(e.Code) + ": " + e.Reason
	}
	return string(e.Code)
}

func (e *Error) Unwrap() error { return e.cause }

func (e *Error) Is(target error) bool {
	var other *Error
	return errors.As(target, &other) && other.Code == e.Code
}

func reject(code Code, reason string) error {
	return &Error{Code: code, Reason: reason}
}

func CodeOf(err error) Code {
	var authErr *Error
	if errors.As(err, &authErr) {
		return authErr.Code
	}
	return ""
}

type Role string

const (
	RoleTARS   Role = "TARS"
	RoleKIPP   Role = "KIPP"
	RoleCASE   Role = "CASE"
	RoleLADY   Role = "LADY"
	RoleMOON   Role = "MOON"
	RoleOWEL   Role = "OWEL"
	RoleCOOP   Role = "COOP"
	RoleMURPH  Role = "MURPH"
	RoleRANGER Role = "RANGER"
	RoleBRAND  Role = "BRAND"
)

var validRoles = map[Role]struct{}{
	RoleTARS: {}, RoleKIPP: {}, RoleCASE: {}, RoleLADY: {}, RoleMOON: {},
	RoleOWEL: {}, RoleCOOP: {}, RoleMURPH: {}, RoleRANGER: {}, RoleBRAND: {},
}

func (r Role) Valid() bool {
	_, ok := validRoles[r]
	return ok
}

func Roles() []Role {
	return []Role{RoleTARS, RoleKIPP, RoleCASE, RoleLADY, RoleMOON, RoleOWEL, RoleCOOP, RoleMURPH, RoleRANGER, RoleBRAND}
}

type Identity struct {
	WorkspaceKey        string `json:"workspaceKey"`
	SessionID           string `json:"sessionId"`
	Role                Role   `json:"role"`
	PrincipalGeneration uint64 `json:"principalGeneration"`
	KeyID               string `json:"keyId"`
}

func (i Identity) Validate() error {
	if !workspaceKeyPattern.MatchString(i.WorkspaceKey) || len(i.WorkspaceKey) > 256 {
		return reject(CodePrincipalProofRejected, "invalid workspace key")
	}
	if err := validateText(i.SessionID, 140, 140, false); err != nil || !strings.HasPrefix(i.SessionID, "sess_") || len(i.SessionID) == len("sess_") {
		return reject(CodePrincipalProofRejected, "invalid session ID")
	}
	if !i.Role.Valid() || len(i.Role) > 32 {
		return reject(CodePrincipalProofRejected, "invalid role")
	}
	if i.PrincipalGeneration == 0 {
		return reject(CodePrincipalProofRejected, "invalid principal generation")
	}
	if !keyIDPattern.MatchString(i.KeyID) || len(i.KeyID) > 128 {
		return reject(CodePrincipalProofRejected, "invalid key ID")
	}
	return nil
}

type PrincipalState string

const (
	PrincipalPendingVerification PrincipalState = "pending-verification"
	PrincipalPendingProof        PrincipalState = "pending-proof"
	PrincipalStarting            PrincipalState = "starting"
	PrincipalOwned               PrincipalState = "owned"
	PrincipalReady               PrincipalState = "ready"
	PrincipalRevoked             PrincipalState = "revoked"
)

type Principal struct {
	ID                  string            `json:"principalId"`
	WorkspaceKey        string            `json:"workspaceKey"`
	SessionID           string            `json:"sessionId"`
	Role                Role              `json:"role"`
	PrincipalGeneration uint64            `json:"principalGeneration"`
	KeyID               string            `json:"keyId"`
	PublicKey           ed25519.PublicKey `json:"publicKey"`
	State               PrincipalState    `json:"state"`
	RegisteredAt        time.Time         `json:"registeredAt"`
	VerifiedAt          *time.Time        `json:"verifiedAt"`
}

func (p Principal) Identity() Identity {
	return Identity{
		WorkspaceKey: p.WorkspaceKey, SessionID: p.SessionID, Role: p.Role,
		PrincipalGeneration: p.PrincipalGeneration, KeyID: p.KeyID,
	}
}

type Revocation struct {
	PrincipalID string    `json:"principalId"`
	Identity    Identity  `json:"identity"`
	Generation  uint64    `json:"effectiveGeneration"`
	RevokedAt   time.Time `json:"revokedAt"`
	Evidence    string    `json:"evidenceCode"`
}

type ConnectionChallenge struct {
	ConnectionID    string    `json:"connectionId"`
	ServerNonce     string    `json:"serverNonce"`
	ProtocolVersion string    `json:"protocolVersion"`
	ProofAlgorithm  string    `json:"proofAlgorithm"`
	ExpiresAt       time.Time `json:"expiresAt"`
}

type ConnectionProof struct {
	ConnectionID        string `json:"connectionId"`
	ClientNonce         string `json:"clientNonce"`
	WorkspaceKey        string `json:"workspaceKey"`
	SessionID           string `json:"sessionId"`
	Role                Role   `json:"role"`
	PrincipalGeneration uint64 `json:"principalGeneration"`
	KeyID               string `json:"keyId"`
	ProofAlgorithm      string `json:"proofAlgorithm"`
	Signature           string `json:"signature"`
}

type ConnectionProofResult struct {
	OK                  bool           `json:"ok"`
	ConnectionID        string         `json:"connectionId"`
	PrincipalGeneration uint64         `json:"principalGeneration"`
	ProofGeneration     uint64         `json:"proofGeneration"`
	PrincipalState      PrincipalState `json:"principalState"`
	IssuedAt            time.Time      `json:"issuedAt"`
	ExpiresAt           time.Time      `json:"expiresAt"`
	EvidenceCode        string         `json:"evidenceCode"`
}

type ToolProof struct {
	SchemaVersion   uint32 `json:"schemaVersion"`
	ConnectionID    string `json:"connectionId"`
	RequestSequence uint64 `json:"requestSequence"`
	ClientNonce     string `json:"clientNonce"`
	TimestampMS     int64  `json:"timestampMs"`
	ProofGeneration uint64 `json:"proofGeneration"`
	KeyID           string `json:"keyId"`
	Algorithm       string `json:"algorithm"`
	Signature       string `json:"signature"`
}

type AuthenticatedContext struct {
	PrincipalID         string    `json:"principalId"`
	WorkspaceKey        string    `json:"workspaceKey"`
	SessionID           string    `json:"sessionId"`
	Role                Role      `json:"role"`
	PrincipalGeneration uint64    `json:"principalGeneration"`
	KeyID               string    `json:"keyId"`
	ConnectionID        string    `json:"connectionId"`
	ProofGeneration     uint64    `json:"proofGeneration"`
	ClientNonce         string    `json:"clientNonce"`
	IssuedAt            time.Time `json:"issuedAt"`
	ExpiresAt           time.Time `json:"expiresAt"`
	RequestSequence     uint64    `json:"requestSequence"`
	TimestampMS         int64     `json:"timestampMs"`
}

func (c AuthenticatedContext) Identity() Identity {
	return Identity{WorkspaceKey: c.WorkspaceKey, SessionID: c.SessionID, Role: c.Role, PrincipalGeneration: c.PrincipalGeneration, KeyID: c.KeyID}
}

type contextKey struct{}

func WithAuthenticatedContext(ctx context.Context, authenticated AuthenticatedContext) context.Context {
	return context.WithValue(ctx, contextKey{}, authenticated)
}

func FromContext(ctx context.Context) (AuthenticatedContext, bool) {
	authenticated, ok := ctx.Value(contextKey{}).(AuthenticatedContext)
	return authenticated, ok
}

func RequireContext(ctx context.Context) (AuthenticatedContext, error) {
	authenticated, ok := FromContext(ctx)
	if !ok {
		return AuthenticatedContext{}, reject(CodePrincipalProofRequired, "authenticated context is required")
	}
	return authenticated, nil
}

func PublicKeyID(publicKey ed25519.PublicKey) (string, error) {
	if len(publicKey) != ed25519.PublicKeySize {
		return "", reject(CodePrincipalProofRejected, "Ed25519 public key must be 32 bytes")
	}
	digest := sha256.Sum256(publicKey)
	return "ed25519_" + base64.RawURLEncoding.EncodeToString(digest[:16]), nil
}

func PrincipalID(identity Identity) (string, error) {
	if err := identity.Validate(); err != nil {
		return "", err
	}
	canonical := identity.WorkspaceKey + "\x00" + identity.SessionID + "\x00" + string(identity.Role) + "\x00" + fmt.Sprintf("%d", identity.PrincipalGeneration) + "\x00" + identity.KeyID
	digest := sha256.Sum256([]byte(canonical))
	return "prin_" + base64.RawURLEncoding.EncodeToString(digest[:]), nil
}

var workspaceKeyPattern = regexp.MustCompile(`^ws1_[0-9a-f]{20}$`)
var keyIDPattern = regret("ed25519")

func regret(prefix string) *regexp.Regexp {
	return regexp.MustCompile(`^` + prefix + `_[A-Za-z0-9_-]+$`)
}

func validateText(value string, maxBytes int, encodingLimit int, asciiOnly bool) error {
	if value == "" || len(value) > maxBytes || len(value) > encodingLimit || !utf8.ValidString(value) || strings.ContainsRune(value, 0) || strings.ContainsAny(value, "\r\n") {
		return reject(CodePrincipalProofRejected, "invalid text field")
	}
	for _, r := range value {
		if r < 0x20 || r == 0x7f || (asciiOnly && r > 127) {
			return reject(CodePrincipalProofRejected, "invalid control or non-ASCII character")
		}
	}
	return nil
}

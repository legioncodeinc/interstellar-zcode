package auth

import (
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

const connectionProofDomain = "INTERSTELLAR-SUPERVISOR/CONNECTION-PROOF-V1"
const requestProofDomain = "INTERSTELLAR-SUPERVISOR/REQUEST-PROOF-V1"

type RPCIDType string

const (
	RPCIDInteger   RPCIDType = "integer"
	RPCIDString    RPCIDType = "string"
	RPCIDOperation RPCIDType = "operation"
)

type RPCID struct {
	Type    RPCIDType
	Integer int64
	Text    string
}

func IntegerRPCID(value int64) RPCID { return RPCID{Type: RPCIDInteger, Integer: value} }
func StringRPCID(value string) RPCID { return RPCID{Type: RPCIDString, Text: value} }
func OperationRPCID(value string) RPCID {
	return RPCID{Type: RPCIDOperation, Text: value}
}

func (id RPCID) Validate(method string) error {
	if err := validateText(method, 128, 128, true); err != nil {
		return err
	}
	switch id.Type {
	case RPCIDInteger:
		if id.Text != "" {
			return reject(CodePrincipalProofRejected, "invalid integer request ID")
		}
		return nil
	case RPCIDString, RPCIDOperation:
		if id.Integer != 0 || validateText(id.Text, 1024, 1024, false) != nil {
			return reject(CodePrincipalProofRejected, "invalid typed request ID")
		}
		if id.Type == RPCIDOperation && method != "operator.identity.delegate" {
			return reject(CodePrincipalProofRejected, "operation request ID is not allowed for this method")
		}
		return nil
	default:
		return reject(CodePrincipalProofRejected, "unknown request ID type")
	}
}

func ParseRPCID(raw json.RawMessage) (RPCID, error) {
	if len(raw) == 0 || !utf8.Valid(raw) {
		return RPCID{}, reject(CodePrincipalProofRejected, "missing request ID")
	}
	if raw[0] == '"' {
		var value string
		if err := json.Unmarshal(raw, &value); err != nil {
			return RPCID{}, reject(CodePrincipalProofRejected, "invalid string request ID")
		}
		if _, err := CanonicalizeJSON(raw); err != nil {
			return RPCID{}, err
		}
		return StringRPCID(value), nil
	}
	text := string(raw)
	if !jsonIntegerPattern.MatchString(text) || text == "-0" {
		return RPCID{}, reject(CodePrincipalProofRejected, "request ID must be an integer or string")
	}
	value, err := strconv.ParseInt(text, 10, 64)
	if err != nil {
		return RPCID{}, reject(CodePrincipalProofRejected, "integer request ID is out of range")
	}
	return IntegerRPCID(value), nil
}

func (id RPCID) lexical() string {
	if id.Type == RPCIDInteger {
		return strconv.FormatInt(id.Integer, 10)
	}
	return id.Text
}

type ConnectionProofMessage struct {
	ConnectionID        string
	ServerNonce         []byte
	ClientNonce         []byte
	WorkspaceKey        string
	SessionID           string
	Role                Role
	PrincipalGeneration uint64
	KeyID               string
	ProofAlgorithm      string
}

func (m ConnectionProofMessage) Bytes() ([]byte, error) {
	identity := Identity{WorkspaceKey: m.WorkspaceKey, SessionID: m.SessionID, Role: m.Role, PrincipalGeneration: m.PrincipalGeneration, KeyID: m.KeyID}
	if err := identity.Validate(); err != nil {
		return nil, err
	}
	if err := validateText(m.ConnectionID, 128, 128, false); err != nil {
		return nil, err
	}
	if len(m.ServerNonce) != 32 || len(m.ClientNonce) != 32 {
		return nil, reject(CodeConnectionNonceRejected, "connection nonces must be 32 bytes")
	}
	if m.ProofAlgorithm != Algorithm {
		return nil, reject(CodePrincipalProofRejected, "unsupported proof algorithm")
	}
	var out bytes.Buffer
	out.Grow(256)
	out.WriteString(connectionProofDomain)
	out.WriteByte('\n')
	writeUint32(&out, SchemaVersion)
	writeLP16(&out, m.ConnectionID)
	out.Write(m.ServerNonce)
	out.Write(m.ClientNonce)
	writeLP16(&out, m.WorkspaceKey)
	writeLP16(&out, m.SessionID)
	writeLP8(&out, string(m.Role))
	writeUint64(&out, m.PrincipalGeneration)
	writeLP16(&out, m.KeyID)
	writeLP8(&out, m.ProofAlgorithm)
	return out.Bytes(), nil
}

func ConnectionProofBytes(proof ConnectionProof, serverNonce []byte) ([]byte, error) {
	clientNonce, err := decodeBase64URL(proof.ClientNonce, 32)
	if err != nil {
		return nil, reject(CodeConnectionNonceRejected, "invalid client nonce")
	}
	return (ConnectionProofMessage{
		ConnectionID: proof.ConnectionID, ServerNonce: serverNonce, ClientNonce: clientNonce,
		WorkspaceKey: proof.WorkspaceKey, SessionID: proof.SessionID, Role: proof.Role,
		PrincipalGeneration: proof.PrincipalGeneration, KeyID: proof.KeyID, ProofAlgorithm: proof.ProofAlgorithm,
	}).Bytes()
}

func SignConnectionProof(privateKey ed25519.PrivateKey, proof ConnectionProof, serverNonce []byte) (string, error) {
	if len(privateKey) != ed25519.PrivateKeySize {
		return "", reject(CodePrincipalProofRejected, "invalid Ed25519 private key")
	}
	message, err := ConnectionProofBytes(proof, serverNonce)
	if err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(ed25519.Sign(privateKey, message)), nil
}

type RequestProofMessage struct {
	SchemaVersion   uint32
	Method          string
	RequestID       RPCID
	ConnectionID    string
	RequestSequence uint64
	ProofGeneration uint64
	ClientNonce     string
	TimestampMS     int64
	Identity        Identity
	Params          []byte
}

func (m RequestProofMessage) Bytes() ([]byte, error) {
	if m.SchemaVersion != SchemaVersion {
		return nil, reject(CodePrincipalProofRejected, "unsupported request proof schema")
	}
	if m.RequestSequence == 0 || m.ProofGeneration == 0 {
		return nil, reject(CodePrincipalProofRejected, "request sequence and proof generation must be positive")
	}
	if err := m.RequestID.Validate(m.Method); err != nil {
		return nil, err
	}
	if err := validateText(m.ConnectionID, 128, 128, false); err != nil {
		return nil, err
	}
	if err := m.Identity.Validate(); err != nil {
		return nil, err
	}
	if validateText(m.ClientNonce, 128, 128, true) != nil {
		return nil, reject(CodeConnectionNonceRejected, "invalid client nonce encoding")
	}
	nonce, err := decodeBase64URL(m.ClientNonce, 32)
	if err != nil || len(nonce) != 32 {
		return nil, reject(CodeConnectionNonceRejected, "invalid client nonce encoding")
	}
	params, err := CanonicalizeJSON(m.Params)
	if err != nil {
		return nil, err
	}
	trimmed := bytes.TrimSpace(params)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return nil, reject(CodePrincipalProofRejected, "request params must be a JSON object")
	}
	var out bytes.Buffer
	out.Grow(len(params) + 512)
	fields := []string{
		requestProofDomain,
		"schemaVersion=" + strconv.FormatUint(uint64(m.SchemaVersion), 10),
		"method=" + m.Method,
		"rpcIdType=" + string(m.RequestID.Type),
		"rpcId=" + m.RequestID.lexical(),
		"connectionId=" + m.ConnectionID,
		"requestSequence=" + strconv.FormatUint(m.RequestSequence, 10),
		"proofGeneration=" + strconv.FormatUint(m.ProofGeneration, 10),
		"clientNonce=" + m.ClientNonce,
		"timestampMs=" + strconv.FormatInt(m.TimestampMS, 10),
		"workspaceKey=" + m.Identity.WorkspaceKey,
		"sessionId=" + m.Identity.SessionID,
		"role=" + string(m.Identity.Role),
		"principalGeneration=" + strconv.FormatUint(m.Identity.PrincipalGeneration, 10),
		"keyId=" + m.Identity.KeyID,
	}
	for _, field := range fields {
		out.WriteString(field)
		out.WriteByte('\n')
	}
	out.WriteString("params=")
	out.Write(params)
	out.WriteByte('\n')
	return out.Bytes(), nil
}

func SignToolProof(privateKey ed25519.PrivateKey, message RequestProofMessage) (ToolProof, error) {
	if len(privateKey) != ed25519.PrivateKeySize {
		return ToolProof{}, reject(CodePrincipalProofRejected, "invalid Ed25519 private key")
	}
	canonical, err := message.Bytes()
	if err != nil {
		return ToolProof{}, err
	}
	return ToolProof{
		SchemaVersion: message.SchemaVersion, ConnectionID: message.ConnectionID,
		RequestSequence: message.RequestSequence, ClientNonce: message.ClientNonce,
		TimestampMS: message.TimestampMS, ProofGeneration: message.ProofGeneration,
		KeyID: message.Identity.KeyID, Algorithm: Algorithm,
		Signature: base64.RawURLEncoding.EncodeToString(ed25519.Sign(privateKey, canonical)),
	}, nil
}

func VerifyRequestSignature(publicKey ed25519.PublicKey, message RequestProofMessage, proof ToolProof) error {
	if len(publicKey) != ed25519.PublicKeySize || len(proof.Signature) == 0 || proof.Algorithm != Algorithm {
		return reject(CodePrincipalProofRejected, "invalid request proof")
	}
	if proof.SchemaVersion != message.SchemaVersion || proof.ConnectionID != message.ConnectionID ||
		proof.RequestSequence != message.RequestSequence || proof.ProofGeneration != message.ProofGeneration ||
		proof.ClientNonce != message.ClientNonce || proof.TimestampMS != message.TimestampMS ||
		proof.KeyID != message.Identity.KeyID {
		return reject(CodePrincipalProofRejected, "request proof fields do not match signed message")
	}
	canonical, err := message.Bytes()
	if err != nil {
		return err
	}
	signature, err := decodeBase64URL(proof.Signature, ed25519.SignatureSize)
	if err != nil || !ed25519.Verify(publicKey, canonical, signature) {
		return reject(CodePrincipalProofRejected, "request signature mismatch")
	}
	return nil
}

func writeUint32(out *bytes.Buffer, value uint32) {
	var encoded [4]byte
	binary.BigEndian.PutUint32(encoded[:], value)
	out.Write(encoded[:])
}

func writeUint64(out *bytes.Buffer, value uint64) {
	var encoded [8]byte
	binary.BigEndian.PutUint64(encoded[:], value)
	out.Write(encoded[:])
}

func writeLP16(out *bytes.Buffer, value string) {
	if len(value) > 65535 {
		panic("length checked by validation")
	}
	var length [2]byte
	binary.BigEndian.PutUint16(length[:], uint16(len(value)))
	out.Write(length[:])
	out.WriteString(value)
}

func writeLP8(out *bytes.Buffer, value string) {
	if len(value) > 255 {
		panic("length checked by validation")
	}
	out.WriteByte(byte(len(value)))
	out.WriteString(value)
}

func decodeBase64URL(value string, expectedLength int) ([]byte, error) {
	if value == "" || strings.ContainsAny(value, "+/\r\n") {
		return nil, fmt.Errorf("not base64url")
	}
	var decoded []byte
	var err error
	if strings.Contains(value, "=") {
		decoded, err = base64.URLEncoding.DecodeString(value)
		if err == nil && base64.URLEncoding.EncodeToString(decoded) != value {
			err = fmt.Errorf("noncanonical base64url")
		}
	} else {
		decoded, err = base64.RawURLEncoding.DecodeString(value)
		if err == nil && base64.RawURLEncoding.EncodeToString(decoded) != value {
			err = fmt.Errorf("noncanonical base64url")
		}
	}
	if err != nil || len(decoded) != expectedLength {
		return nil, fmt.Errorf("invalid base64url length or encoding")
	}
	return decoded, nil
}

var jsonIntegerPattern = regexp.MustCompile(`^-?(0|[1-9][0-9]*)$`)

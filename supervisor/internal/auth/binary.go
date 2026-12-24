package auth

import (
	"bytes"
	"encoding/binary"
)

func ParseConnectionProofMessage(encoded []byte) (ConnectionProofMessage, error) {
	parser := connectionBinaryParser{input: encoded}
	prefix := append([]byte(connectionProofDomain), '\n')
	parserField, ok := parser.take(len(prefix))
	if !ok || !bytes.Equal(parserField, prefix) {
		return ConnectionProofMessage{}, reject(CodePrincipalProofRejected, "invalid connection proof domain")
	}
	version, ok := parser.uint32()
	if !ok || version != SchemaVersion {
		return ConnectionProofMessage{}, reject(CodePrincipalProofRejected, "invalid connection proof schema")
	}
	connectionID, ok := parser.lp16(128)
	if !ok {
		return ConnectionProofMessage{}, parserError()
	}
	serverNonce, ok := parser.take(32)
	if !ok {
		return ConnectionProofMessage{}, reject(CodeConnectionNonceRejected, "truncated server nonce")
	}
	clientNonce, ok := parser.take(32)
	if !ok {
		return ConnectionProofMessage{}, reject(CodeConnectionNonceRejected, "truncated client nonce")
	}
	workspaceKey, ok := parser.lp16(256)
	if !ok {
		return ConnectionProofMessage{}, parserError()
	}
	sessionID, ok := parser.lp16(140)
	if !ok {
		return ConnectionProofMessage{}, parserError()
	}
	role, ok := parser.lp8(32)
	if !ok {
		return ConnectionProofMessage{}, parserError()
	}
	generation, ok := parser.uint64()
	if !ok {
		return ConnectionProofMessage{}, parserError()
	}
	keyID, ok := parser.lp16(128)
	if !ok {
		return ConnectionProofMessage{}, parserError()
	}
	algorithm, ok := parser.lp8(32)
	if !ok || algorithm != Algorithm {
		return ConnectionProofMessage{}, reject(CodePrincipalProofRejected, "invalid connection proof algorithm")
	}
	if parser.offset != len(parser.input) {
		return ConnectionProofMessage{}, reject(CodePrincipalProofRejected, "trailing connection proof bytes")
	}
	message := ConnectionProofMessage{
		ConnectionID: connectionID, ServerNonce: append([]byte(nil), serverNonce...),
		ClientNonce: append([]byte(nil), clientNonce...), WorkspaceKey: workspaceKey,
		SessionID: sessionID, Role: Role(role), PrincipalGeneration: generation,
		KeyID: keyID, ProofAlgorithm: algorithm,
	}
	if err := validateText(message.ConnectionID, 128, 128, false); err != nil {
		return ConnectionProofMessage{}, err
	}
	if err := message.IdentityForValidation().Validate(); err != nil {
		return ConnectionProofMessage{}, err
	}
	return message, nil
}

func (m ConnectionProofMessage) IdentityForValidation() Identity {
	return Identity{WorkspaceKey: m.WorkspaceKey, SessionID: m.SessionID, Role: m.Role, PrincipalGeneration: m.PrincipalGeneration, KeyID: m.KeyID}
}

func parserError() error {
	return reject(CodePrincipalProofRejected, "invalid or truncated connection proof encoding")
}

type connectionBinaryParser struct {
	input  []byte
	offset int
}

func (p *connectionBinaryParser) take(length int) ([]byte, bool) {
	if length < 0 || p.offset > len(p.input)-length {
		return nil, false
	}
	value := p.input[p.offset : p.offset+length]
	p.offset += length
	return value, true
}

func (p *connectionBinaryParser) uint32() (uint32, bool) {
	encoded, ok := p.take(4)
	if !ok {
		return 0, false
	}
	return binary.BigEndian.Uint32(encoded), true
}

func (p *connectionBinaryParser) uint64() (uint64, bool) {
	encoded, ok := p.take(8)
	if !ok {
		return 0, false
	}
	return binary.BigEndian.Uint64(encoded), true
}

func (p *connectionBinaryParser) lp16(maximum int) (string, bool) {
	length, ok := p.take(2)
	if !ok {
		return "", false
	}
	size := int(binary.BigEndian.Uint16(length))
	if size > maximum {
		return "", false
	}
	value, ok := p.take(size)
	return string(value), ok
}

func (p *connectionBinaryParser) lp8(maximum int) (string, bool) {
	length, ok := p.take(1)
	if !ok {
		return "", false
	}
	size := int(length[0])
	if size > maximum {
		return "", false
	}
	value, ok := p.take(size)
	return string(value), ok
}

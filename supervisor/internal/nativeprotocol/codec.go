package nativeprotocol

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"sync"
)

var (
	errFrameTooLarge  = errors.New("native frame too large")
	errFrameMalformed = errors.New("malformed native frame")
)

type requestID struct {
	raw string
	key string
}

func parseRequestID(raw json.RawMessage) (requestID, error) {
	if len(raw) == 0 || len(raw) > 300 || bytes.Equal(raw, []byte("null")) {
		return requestID{}, errFrameMalformed
	}
	if raw[0] == '"' {
		var value string
		if err := json.Unmarshal(raw, &value); err != nil || !validateIdentifier(value, 256) {
			return requestID{}, errFrameMalformed
		}
		return requestID{raw: string(raw), key: "s:" + value}, nil
	}
	var number json.Number
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	if err := decoder.Decode(&number); err != nil {
		return requestID{}, errFrameMalformed
	}
	value, err := strconv.ParseInt(number.String(), 10, 64)
	if err != nil || value < 0 {
		return requestID{}, errFrameMalformed
	}
	canonical := strconv.FormatInt(value, 10)
	if number.String() != canonical {
		return requestID{}, errFrameMalformed
	}
	return requestID{raw: canonical, key: "n:" + canonical}, nil
}

func (id requestID) MarshalJSON() ([]byte, error) {
	if id.raw == "" {
		return nil, errFrameMalformed
	}
	return []byte(id.raw), nil
}

type wireError struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data,omitempty"`
}

type message struct {
	id          requestID
	hasID       bool
	method      string
	hasMethod   bool
	params      json.RawMessage
	result      json.RawMessage
	nativeError *wireError
}

type codec struct {
	reader   *bufio.Reader
	writer   io.Writer
	maxFrame int
	writeMu  sync.Mutex
}

func newCodec(reader io.Reader, writer io.Writer, maxFrame int) (*codec, error) {
	if reader == nil || writer == nil {
		return nil, errorf(CodeInvalidInput, "missing transport")
	}
	if maxFrame == 0 {
		maxFrame = DefaultMaxFrameBytes
	}
	if maxFrame < 128 || maxFrame > maxMaxFrameBytes {
		return nil, errorf(CodeInvalidInput, "invalid frame cap")
	}
	return &codec{
		reader:   bufio.NewReaderSize(reader, maxFrame+1),
		writer:   writer,
		maxFrame: maxFrame,
	}, nil
}

func (c *codec) readMessage() (message, error) {
	line, err := c.reader.ReadSlice('\n')
	if errors.Is(err, bufio.ErrBufferFull) {
		return message{}, errFrameTooLarge
	}
	if errors.Is(err, io.EOF) {
		if len(line) == 0 {
			return message{}, io.EOF
		}
		return message{}, io.ErrUnexpectedEOF
	}
	if err != nil {
		return message{}, err
	}
	line = line[:len(line)-1]
	if len(line) > 0 && line[len(line)-1] == '\r' {
		line = line[:len(line)-1]
	}
	if len(line) == 0 || len(line) > c.maxFrame {
		return message{}, errFrameMalformed
	}
	return decodeMessage(line)
}

func (c *codec) writeMessage(value any) error {
	encoded, err := json.Marshal(value)
	if err != nil {
		return errFrameMalformed
	}
	if len(encoded) == 0 || len(encoded) > c.maxFrame {
		return errFrameTooLarge
	}
	encoded = append(encoded, '\n')
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	for len(encoded) > 0 {
		written, writeErr := c.writer.Write(encoded)
		if writeErr != nil {
			return writeErr
		}
		if written <= 0 || written > len(encoded) {
			return io.ErrShortWrite
		}
		encoded = encoded[written:]
	}
	return nil
}

func decodeMessage(line []byte) (message, error) {
	if err := rejectDuplicateKeys(line); err != nil {
		return message{}, err
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(line, &fields); err != nil || fields == nil {
		return message{}, errFrameMalformed
	}
	for name := range fields {
		switch name {
		case "id", "method", "params", "result", "error", "trace":
		default:
			return message{}, errFrameMalformed
		}
	}

	var decoded message
	if raw, ok := fields["id"]; ok {
		id, err := parseRequestID(raw)
		if err != nil {
			return message{}, err
		}
		decoded.id, decoded.hasID = id, true
	}
	if raw, ok := fields["method"]; ok {
		if err := json.Unmarshal(raw, &decoded.method); err != nil || !validateIdentifier(decoded.method, 128) {
			return message{}, errFrameMalformed
		}
		decoded.hasMethod = true
		if !decoded.hasID {
			// Notification IDs are optional, host request IDs are not.
		}
		if _, exists := fields["result"]; exists {
			return message{}, errFrameMalformed
		}
		if _, exists := fields["error"]; exists {
			return message{}, errFrameMalformed
		}
		if rawParams, exists := fields["params"]; exists {
			if !isJSONObject(rawParams) {
				return message{}, errFrameMalformed
			}
			decoded.params = rawParams
		}
		return decoded, nil
	}

	if !decoded.hasID {
		return message{}, errFrameMalformed
	}
	_, hasParams := fields["params"]
	result, hasResult := fields["result"]
	nativeError, hasError := fields["error"]
	if hasParams || hasResult == hasError {
		return message{}, errFrameMalformed
	}
	if hasResult {
		decoded.result = result
		return decoded, nil
	}
	var parsed wireError
	if err := decodeStrict(nativeError, &parsed); err != nil || parsed.Message == "" || len(parsed.Message) > 4096 {
		return message{}, errFrameMalformed
	}
	decoded.nativeError = &parsed
	return decoded, nil
}

func isJSONObject(raw json.RawMessage) bool {
	trimmed := bytes.TrimSpace(raw)
	return len(trimmed) >= 2 && trimmed[0] == '{' && !bytes.Equal(trimmed, []byte("null"))
}

func decodeStrict(raw []byte, destination any) error {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	decoder.UseNumber()
	if err := decoder.Decode(destination); err != nil {
		return err
	}
	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		return errFrameMalformed
	}
	return nil
}

func rejectDuplicateKeys(raw []byte) error {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	if err := consumeJSONValue(decoder); err != nil {
		return err
	}
	if token, err := decoder.Token(); !errors.Is(err, io.EOF) {
		if err == nil {
			_ = token
		}
		return errFrameMalformed
	}
	return nil
}

func consumeJSONValue(decoder *json.Decoder) error {
	token, err := decoder.Token()
	if err != nil {
		return err
	}
	delimiter, ok := token.(json.Delim)
	if !ok {
		return nil
	}
	switch delimiter {
	case '{':
		seen := make(map[string]struct{})
		for decoder.More() {
			keyToken, keyErr := decoder.Token()
			if keyErr != nil {
				return keyErr
			}
			key, ok := keyToken.(string)
			if !ok {
				return errFrameMalformed
			}
			if _, duplicate := seen[key]; duplicate {
				return errFrameMalformed
			}
			seen[key] = struct{}{}
			if err := consumeJSONValue(decoder); err != nil {
				return err
			}
		}
		end, endErr := decoder.Token()
		if endErr != nil || end != json.Delim('}') {
			return errFrameMalformed
		}
	case '[':
		for decoder.More() {
			if err := consumeJSONValue(decoder); err != nil {
				return err
			}
		}
		end, endErr := decoder.Token()
		if endErr != nil || end != json.Delim(']') {
			return errFrameMalformed
		}
	default:
		return fmt.Errorf("unexpected JSON delimiter")
	}
	return nil
}

func stringIDKey(value string) string {
	var builder strings.Builder
	builder.WriteString("s:")
	builder.WriteString(value)
	return builder.String()
}

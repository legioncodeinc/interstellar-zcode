package auth

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

const maxJSONDepth = 256

func CanonicalJSON(value any) ([]byte, error) {
	if err := validateStructuredStrings(reflect.ValueOf(value), 0); err != nil {
		return nil, reject(CodePrincipalProofRejected, "params contain invalid UTF-8")
	}
	encoded, err := json.Marshal(value)
	if err != nil {
		return nil, reject(CodePrincipalProofRejected, "params cannot be encoded as JSON")
	}
	return CanonicalizeJSON(encoded)
}

func CanonicalizeJSON(encoded []byte) ([]byte, error) {
	if len(encoded) == 0 || !utf8.Valid(encoded) {
		return nil, reject(CodePrincipalProofRejected, "params are not valid UTF-8 JSON")
	}
	parser := jsonParser{input: encoded}
	value, err := parser.parseValue(0)
	if err != nil {
		return nil, reject(CodePrincipalProofRejected, "invalid canonical JSON input")
	}
	parser.skipSpace()
	if parser.offset != len(parser.input) {
		return nil, reject(CodePrincipalProofRejected, "trailing JSON content")
	}
	var canonical []byte
	canonical, err = appendCanonicalJSON(canonical, value)
	if err != nil {
		return nil, reject(CodePrincipalProofRejected, "params cannot be canonicalized")
	}
	return canonical, nil
}

func validateStructuredStrings(value reflect.Value, depth int) error {
	if depth > maxJSONDepth || !value.IsValid() {
		if depth > maxJSONDepth {
			return fmt.Errorf("structured value nesting limit exceeded")
		}
		return nil
	}
	switch value.Kind() {
	case reflect.Interface, reflect.Pointer:
		if value.IsNil() {
			return nil
		}
		return validateStructuredStrings(value.Elem(), depth+1)
	case reflect.String:
		if !utf8.ValidString(value.String()) {
			return fmt.Errorf("invalid UTF-8 string")
		}
	case reflect.Map:
		iterator := value.MapRange()
		for iterator.Next() {
			if err := validateStructuredStrings(iterator.Key(), depth+1); err != nil {
				return err
			}
			if err := validateStructuredStrings(iterator.Value(), depth+1); err != nil {
				return err
			}
		}
	case reflect.Slice, reflect.Array:
		for index := 0; index < value.Len(); index++ {
			if err := validateStructuredStrings(value.Index(index), depth+1); err != nil {
				return err
			}
		}
	case reflect.Struct:
		typeInfo := value.Type()
		for index := 0; index < value.NumField(); index++ {
			if typeInfo.Field(index).PkgPath == "" {
				if err := validateStructuredStrings(value.Field(index), depth+1); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

type jsonParser struct {
	input  []byte
	offset int
}

func (p *jsonParser) skipSpace() {
	for p.offset < len(p.input) {
		switch p.input[p.offset] {
		case ' ', '\t', '\r', '\n':
			p.offset++
		default:
			return
		}
	}
}

func (p *jsonParser) parseValue(depth int) (any, error) {
	if depth > maxJSONDepth {
		return nil, fmt.Errorf("JSON nesting limit exceeded")
	}
	p.skipSpace()
	if p.offset >= len(p.input) {
		return nil, fmt.Errorf("missing JSON value")
	}
	switch p.input[p.offset] {
	case '{':
		return p.parseObject(depth + 1)
	case '[':
		return p.parseArray(depth + 1)
	case '"':
		return p.parseString()
	case 't':
		return p.parseLiteral("true", true)
	case 'f':
		return p.parseLiteral("false", false)
	case 'n':
		return p.parseLiteral("null", nil)
	default:
		return p.parseNumber()
	}
}

func (p *jsonParser) parseLiteral(literal string, value any) (any, error) {
	if len(p.input)-p.offset < len(literal) || string(p.input[p.offset:p.offset+len(literal)]) != literal {
		return nil, fmt.Errorf("invalid JSON literal")
	}
	p.offset += len(literal)
	return value, nil
}

func (p *jsonParser) parseObject(depth int) (map[string]any, error) {
	p.offset++
	result := make(map[string]any)
	p.skipSpace()
	if p.consume('}') {
		return result, nil
	}
	for {
		p.skipSpace()
		if p.offset >= len(p.input) || p.input[p.offset] != '"' {
			return nil, fmt.Errorf("object key must be a string")
		}
		key, err := p.parseString()
		if err != nil {
			return nil, err
		}
		if _, duplicate := result[key]; duplicate {
			return nil, fmt.Errorf("duplicate object key")
		}
		p.skipSpace()
		if !p.consume(':') {
			return nil, fmt.Errorf("missing object colon")
		}
		value, err := p.parseValue(depth)
		if err != nil {
			return nil, err
		}
		result[key] = value
		p.skipSpace()
		if p.consume('}') {
			return result, nil
		}
		if !p.consume(',') {
			return nil, fmt.Errorf("missing object comma")
		}
	}
}

func (p *jsonParser) parseArray(depth int) ([]any, error) {
	p.offset++
	var result []any
	p.skipSpace()
	if p.consume(']') {
		return result, nil
	}
	for {
		value, err := p.parseValue(depth)
		if err != nil {
			return nil, err
		}
		result = append(result, value)
		p.skipSpace()
		if p.consume(']') {
			return result, nil
		}
		if !p.consume(',') {
			return nil, fmt.Errorf("missing array comma")
		}
	}
}

func (p *jsonParser) parseString() (string, error) {
	start := p.offset
	p.offset++
	for p.offset < len(p.input) {
		current := p.input[p.offset]
		switch {
		case current == '"':
			p.offset++
			raw := p.input[start:p.offset]
			if err := validateStringEscapes(raw); err != nil {
				return "", err
			}
			var value string
			if err := json.Unmarshal(raw, &value); err != nil || !utf8.ValidString(value) {
				return "", fmt.Errorf("invalid JSON string")
			}
			return value, nil
		case current == '\\':
			p.offset += 2
			if p.offset > len(p.input) {
				return "", fmt.Errorf("truncated JSON escape")
			}
		case current < 0x20:
			return "", fmt.Errorf("unescaped control character")
		default:
			p.offset++
		}
	}
	return "", fmt.Errorf("unterminated JSON string")
}

func validateStringEscapes(raw []byte) error {
	for index := 0; index < len(raw); index++ {
		if raw[index] != '\\' {
			continue
		}
		index++
		if index >= len(raw) {
			return fmt.Errorf("truncated escape")
		}
		if raw[index] != 'u' {
			switch raw[index] {
			case '"', '\\', '/', 'b', 'f', 'n', 'r', 't':
				continue
			default:
				return fmt.Errorf("unknown escape")
			}
		}
		if index+4 >= len(raw) {
			return fmt.Errorf("truncated Unicode escape")
		}
		first, err := strconv.ParseUint(string(raw[index+1:index+5]), 16, 16)
		if err != nil {
			return fmt.Errorf("invalid Unicode escape")
		}
		index += 4
		switch {
		case first >= 0xDC00 && first <= 0xDFFF:
			return fmt.Errorf("unpaired low surrogate")
		case first >= 0xD800 && first <= 0xDBFF:
			if index+6 >= len(raw) || raw[index+1] != '\\' || raw[index+2] != 'u' {
				return fmt.Errorf("unpaired high surrogate")
			}
			second, err := strconv.ParseUint(string(raw[index+3:index+7]), 16, 16)
			if err != nil || second < 0xDC00 || second > 0xDFFF {
				return fmt.Errorf("invalid low surrogate")
			}
			index += 6
		}
	}
	return nil
}

func (p *jsonParser) parseNumber() (json.Number, error) {
	start := p.offset
	if p.consume('-') && p.offset >= len(p.input) {
		return "", fmt.Errorf("truncated number")
	}
	if p.consume('0') {
		if p.offset < len(p.input) && p.input[p.offset] >= '0' && p.input[p.offset] <= '9' {
			return "", fmt.Errorf("leading zero")
		}
	} else {
		if p.offset >= len(p.input) || p.input[p.offset] < '1' || p.input[p.offset] > '9' {
			return "", fmt.Errorf("invalid number")
		}
		for p.offset < len(p.input) && p.input[p.offset] >= '0' && p.input[p.offset] <= '9' {
			p.offset++
		}
	}
	if p.consume('.') {
		fractionStart := p.offset
		for p.offset < len(p.input) && p.input[p.offset] >= '0' && p.input[p.offset] <= '9' {
			p.offset++
		}
		if fractionStart == p.offset {
			return "", fmt.Errorf("empty fraction")
		}
	}
	if p.offset < len(p.input) && (p.input[p.offset] == 'e' || p.input[p.offset] == 'E') {
		p.offset++
		if p.offset < len(p.input) && (p.input[p.offset] == '+' || p.input[p.offset] == '-') {
			p.offset++
		}
		exponentStart := p.offset
		for p.offset < len(p.input) && p.input[p.offset] >= '0' && p.input[p.offset] <= '9' {
			p.offset++
		}
		if exponentStart == p.offset {
			return "", fmt.Errorf("empty exponent")
		}
	}
	return json.Number(string(p.input[start:p.offset])), nil
}

func (p *jsonParser) consume(expected byte) bool {
	if p.offset < len(p.input) && p.input[p.offset] == expected {
		p.offset++
		return true
	}
	return false
}

func appendCanonicalJSON(out []byte, value any) ([]byte, error) {
	switch typed := value.(type) {
	case nil:
		return append(out, "null"...), nil
	case bool:
		return strconv.AppendBool(out, typed), nil
	case string:
		return appendJSONString(out, typed), nil
	case json.Number:
		number, err := canonicalNumber(typed.String())
		if err != nil {
			return nil, err
		}
		return append(out, number...), nil
	case []any:
		out = append(out, '[')
		for index, item := range typed {
			if index != 0 {
				out = append(out, ',')
			}
			var err error
			out, err = appendCanonicalJSON(out, item)
			if err != nil {
				return nil, err
			}
		}
		return append(out, ']'), nil
	case map[string]any:
		keys := make([]string, 0, len(typed))
		for key := range typed {
			keys = append(keys, key)
		}
		sort.Slice(keys, func(left, right int) bool {
			return compareUTF16(keys[left], keys[right]) < 0
		})
		out = append(out, '{')
		for index, key := range keys {
			if index != 0 {
				out = append(out, ',')
			}
			out = appendJSONString(out, key)
			out = append(out, ':')
			var err error
			out, err = appendCanonicalJSON(out, typed[key])
			if err != nil {
				return nil, err
			}
		}
		return append(out, '}'), nil
	default:
		return nil, fmt.Errorf("unsupported JSON value %T", value)
	}
}

func appendJSONString(out []byte, value string) []byte {
	const hexadecimal = "0123456789abcdef"
	out = append(out, '"')
	for _, r := range value {
		switch r {
		case '"', '\\':
			out = append(out, '\\', byte(r))
		case '\b':
			out = append(out, `\b`...)
		case '\f':
			out = append(out, `\f`...)
		case '\n':
			out = append(out, `\n`...)
		case '\r':
			out = append(out, `\r`...)
		case '\t':
			out = append(out, `\t`...)
		default:
			if r < 0x20 {
				out = append(out, '\\', 'u', '0', '0', hexadecimal[(r>>4)&0xF], hexadecimal[r&0xF])
			} else {
				out = utf8.AppendRune(out, r)
			}
		}
	}
	return append(out, '"')
}

func compareUTF16(left, right string) int {
	leftUnits := utf16.Encode([]rune(left))
	rightUnits := utf16.Encode([]rune(right))
	for index := 0; index < len(leftUnits) && index < len(rightUnits); index++ {
		if leftUnits[index] < rightUnits[index] {
			return -1
		}
		if leftUnits[index] > rightUnits[index] {
			return 1
		}
	}
	return len(leftUnits) - len(rightUnits)
}

func canonicalNumber(number string) (string, error) {
	value, err := strconv.ParseFloat(number, 64)
	if err != nil || math.IsInf(value, 0) || math.IsNaN(value) {
		return "", fmt.Errorf("number is not finite IEEE 754")
	}
	if value == 0 {
		return "0", nil
	}
	sign := ""
	if value < 0 {
		sign = "-"
		value = -value
	}
	scientific := strconv.FormatFloat(value, 'e', -1, 64)
	parts := strings.SplitN(scientific, "e", 2)
	if len(parts) != 2 {
		return "", fmt.Errorf("invalid floating point representation")
	}
	digits := strings.ReplaceAll(parts[0], ".", "")
	exponent, err := strconv.Atoi(parts[1])
	if err != nil {
		return "", fmt.Errorf("invalid floating point exponent")
	}
	if exponent >= -6 && exponent < 21 {
		decimalPosition := exponent + 1
		switch {
		case decimalPosition <= 0:
			return sign + "0." + strings.Repeat("0", -decimalPosition) + digits, nil
		case decimalPosition >= len(digits):
			return sign + digits + strings.Repeat("0", decimalPosition-len(digits)), nil
		default:
			return sign + digits[:decimalPosition] + "." + digits[decimalPosition:], nil
		}
	}
	mantissa := digits[:1]
	if len(digits) > 1 {
		mantissa += "." + digits[1:]
	}
	exponentSign := "+"
	if exponent < 0 {
		exponentSign = "-"
		exponent = -exponent
	}
	return sign + mantissa + "e" + exponentSign + strconv.Itoa(exponent), nil
}

func compactRawObject(encoded []byte) (map[string]json.RawMessage, error) {
	var object map[string]json.RawMessage
	decoder := json.NewDecoder(bytes.NewReader(encoded))
	if err := decoder.Decode(&object); err != nil || object == nil {
		return nil, reject(CodePrincipalProofRejected, "arguments must be a JSON object")
	}
	if decoder.More() {
		return nil, reject(CodePrincipalProofRejected, "trailing JSON content")
	}
	return object, nil
}

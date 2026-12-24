package auth

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"reflect"
	"strings"
)

var errStrictJSONKey = fmt.Errorf("unknown or incorrectly cased JSON field")

func decodeStrictJSON(encoded []byte, destination any) error {
	decoder := json.NewDecoder(bytes.NewReader(encoded))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(destination); err != nil {
		return err
	}
	if object, ok := destinationObjectKeys(destination); ok {
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(encoded, &fields); err != nil {
			return err
		}
		for key := range fields {
			if _, allowed := object[key]; !allowed {
				return errStrictJSONKey
			}
		}
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		if err == nil {
			return io.ErrUnexpectedEOF
		}
		return err
	}
	return nil
}

func parseCanonicalObject(canonical []byte) (map[string]any, error) {
	parser := jsonParser{input: canonical}
	value, err := parser.parseValue(0)
	if err != nil {
		return nil, reject(CodePrincipalProofRejected, "invalid request object")
	}
	object, ok := value.(map[string]any)
	if !ok {
		return nil, reject(CodePrincipalProofRejected, "arguments must be a JSON object")
	}
	return object, nil
}

func destinationObjectKeys(destination any) (map[string]struct{}, bool) {
	typeInfo := reflect.TypeOf(destination)
	if typeInfo == nil || typeInfo.Kind() != reflect.Pointer || typeInfo.Elem().Kind() != reflect.Struct {
		return nil, false
	}
	typeInfo = typeInfo.Elem()
	fields := make(map[string]struct{})
	for index := 0; index < typeInfo.NumField(); index++ {
		field := typeInfo.Field(index)
		if field.PkgPath != "" {
			continue
		}
		name := strings.Split(field.Tag.Get("json"), ",")[0]
		if name == "-" {
			continue
		}
		if name == "" {
			name = field.Name
		}
		fields[name] = struct{}{}
	}
	return fields, true
}

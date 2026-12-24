package main

import (
	"errors"

	"github.com/legioncodeinc/interstellar-supervisor/internal/api"
	"github.com/legioncodeinc/interstellar-supervisor/internal/auth"
	"github.com/legioncodeinc/interstellar-supervisor/internal/nativeprotocol"
)

func publicErrorCode(err error) string {
	var nativeError *nativeprotocol.Error
	if errors.As(err, &nativeError) {
		return nativeError.Error()
	}
	if code := auth.CodeOf(err); code != "" {
		return string(code)
	}
	code := api.ErrorCode(err)
	if code == "" {
		return "internalError"
	}
	return err.Error()
}

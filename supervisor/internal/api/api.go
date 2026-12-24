// Package api defines the private, metadata-safe supervisor IPC contract.
package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
)

const ProtocolVersion = 1

const MaxRequestBytes = 1 << 20
const MaxResponseBytes = 4 << 20

// Request is forwarded by stdio and tray front ends to the single core.
type Request struct {
	ProtocolVersion int             `json:"protocolVersion"`
	Generation      uint64          `json:"generation"`
	WorkspaceKey    string          `json:"workspaceKey,omitempty"`
	Method          string          `json:"method"`
	RPCID           json.RawMessage `json:"rpcId,omitempty"`
	Params          json.RawMessage `json:"params,omitempty"`
}

// Response deliberately contains only a fixed error code and safe result data.
type Response struct {
	ProtocolVersion int             `json:"protocolVersion"`
	Generation      uint64          `json:"generation"`
	Result          json.RawMessage `json:"result,omitempty"`
	Error           *Error          `json:"error,omitempty"`
}

type Error struct {
	Code   string `json:"code"`
	Detail string `json:"detail,omitempty"`
}

func (e *Error) Error() string {
	if e.Detail != "" {
		return e.Code + ": " + e.Detail
	}
	return e.Code
}

func RejectDetail(code string, detail string) error {
	if code == "" {
		code = "internalError"
	}
	return &Error{Code: code, Detail: detail}
}

func ErrorCode(err error) string {
	var domain *Error
	if errors.As(err, &domain) {
		return domain.Code
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "timeout"
	}
	if errors.Is(err, context.Canceled) {
		return "canceled"
	}
	return "internalError"
}

func Reject(code string) error {
	if code == "" {
		code = "internalError"
	}
	return &Error{Code: code}
}

type Handler interface {
	Handle(context.Context, Request) (json.RawMessage, error)
	Generation() uint64
}

type HandlerFunc func(context.Context, Request) (json.RawMessage, error)

func (f HandlerFunc) Handle(ctx context.Context, req Request) (json.RawMessage, error) {
	return f(ctx, req)
}

func JSON(v any) (json.RawMessage, error) {
	data, err := json.Marshal(v)
	if err != nil {
		return nil, fmt.Errorf("marshal safe result: %w", err)
	}
	if len(data) > MaxResponseBytes {
		return nil, Reject("responseTooLarge")
	}
	return data, nil
}

func OK(v any) (Response, error) {
	result, err := JSON(v)
	if err != nil {
		return Response{}, err
	}
	return Response{ProtocolVersion: ProtocolVersion, Result: result}, nil
}

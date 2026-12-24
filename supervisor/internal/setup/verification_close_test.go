package setup

import (
	"context"
	"errors"
	"testing"
)

type closingVerificationHost struct {
	failAt string
	closed int
}

func (h *closingVerificationHost) VerifyProtocol(context.Context) (int, string, map[string]bool, error) {
	if h.failAt == "protocol" {
		return 0, "", nil, errors.New("protocol failed")
	}
	return 1, "package-7", map[string]bool{"sessionLifecycleWorkspace": true, "sessionWorkspaceRouting": true}, nil
}

func (h *closingVerificationHost) VerifyRecovery(context.Context) error {
	if h.failAt == "recovery" {
		return errors.New("recovery failed")
	}
	return nil
}

func (h *closingVerificationHost) VerifyDesktopAttachment(context.Context) error {
	if h.failAt == "desktop" {
		return errors.New("desktop failed")
	}
	return nil
}

func (h *closingVerificationHost) VerifyBidirectionalHistory(context.Context) (bool, error) {
	if h.failAt == "history" {
		return false, errors.New("history failed")
	}
	return true, nil
}

func (h *closingVerificationHost) Close(context.Context) error {
	h.closed++
	return nil
}

func TestVerifyClosesOptionalHostOnSuccessAndFailure(t *testing.T) {
	tests := []struct {
		failAt string
		code   string
	}{
		{failAt: "protocol", code: "protocolVersionUnsupported"},
		{failAt: "recovery", code: "nativeRecoveryRequired"},
		{failAt: "desktop", code: "desktopAttachmentRequired"},
		{failAt: "history", code: "workspaceVerificationRequired"},
		{},
	}
	for _, test := range tests {
		t.Run(test.failAt+" cleanup", func(t *testing.T) {
			host := &closingVerificationHost{failAt: test.failAt}
			verified, err := Verify(context.Background(), host)
			if err != nil || verified.FailureCode != test.code {
				t.Fatalf("verification = %#v, %v", verified, err)
			}
			if host.closed != 1 {
				t.Fatalf("close count = %d", host.closed)
			}
		})
	}
}

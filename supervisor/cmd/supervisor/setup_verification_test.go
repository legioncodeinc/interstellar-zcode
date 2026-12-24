package main

import (
	"context"
	"testing"

	"github.com/legioncodeinc/interstellar-supervisor/internal/setup"
)

type honestSetupHost struct {
	calls        []string
	historyFails bool
}

func (h *honestSetupHost) VerifyProtocol(context.Context) (int, string, map[string]bool, error) {
	h.calls = append(h.calls, "protocol")
	return 1, "fixture-1", map[string]bool{"sessionLifecycleWorkspace": true, "sessionWorkspaceRouting": true}, nil
}
func (h *honestSetupHost) VerifyRecovery(context.Context) error {
	h.calls = append(h.calls, "recovery")
	return nil
}
func (h *honestSetupHost) VerifyDesktopAttachment(context.Context) error {
	h.calls = append(h.calls, "desktop")
	return nil
}
func (h *honestSetupHost) VerifyBidirectionalHistory(context.Context) (bool, error) {
	h.calls = append(h.calls, "history")
	if h.historyFails {
		return false, context.Canceled
	}
	return true, nil
}

type readOnlySetupHost struct{ honestSetupHost }

func (h *readOnlySetupHost) VerifyBidirectionalHistory(context.Context) (bool, error) {
	return false, nil
}

func init() {
	setupVerificationHostFactory = func(setupOptions) setup.VerificationHost { return &honestSetupHost{} }
}

func TestSetupHostIsRequiredEvenWhenFlagsAssertSuccess(t *testing.T) {
	result, err := setup.Verify(context.Background(), nil)
	if err != nil || result.FailureCode != "verificationHostRequired" {
		t.Fatalf("missing host verification = %#v, %v", result, err)
	}
	for index, check := range result.Checks {
		if check.State != "NOT_RUN" {
			t.Fatalf("check %d ran without host: %#v", index, check)
		}
	}
}

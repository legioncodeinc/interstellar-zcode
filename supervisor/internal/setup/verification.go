package setup

import "context"

// VerificationHost is the bounded native and Desktop evidence boundary. Each
// method must perform its own observation; setup never promotes flag values to
// trusted evidence.
type VerificationHost interface {
	VerifyProtocol(context.Context) (version int, zcodeVersion string, capabilities map[string]bool, err error)
	VerifyRecovery(context.Context) error
	VerifyDesktopAttachment(context.Context) error
	VerifyBidirectionalHistory(context.Context) (interactiveCompatible bool, err error)
}

type verificationHostCloser interface {
	Close(context.Context) error
}

type VerificationCheck struct {
	Name  string `json:"name"`
	State string `json:"state"`
	Code  string `json:"code"`
}

type Verification struct {
	Checks                []VerificationCheck
	Capabilities          map[string]bool
	Protocol              int
	ZCodeVersion          string
	InteractiveCompatible bool
	FailureCode           string
}

// Verify runs native checks before Desktop checks and stops after the first
// failure. A missing host is unverified, never operator-supplied success.
func Verify(ctx context.Context, host VerificationHost) (Verification, error) {
	result := Verification{Capabilities: map[string]bool{"sessionLifecycleWorkspace": false, "sessionWorkspaceRouting": false}}
	result.Checks = []VerificationCheck{
		{Name: "protocol", State: "NOT_RUN", Code: "verificationHostRequired"},
		{Name: "capabilities", State: "NOT_RUN", Code: "prerequisiteFailed"},
		{Name: "recovery", State: "NOT_RUN", Code: "prerequisiteFailed"},
		{Name: "desktopAttachment", State: "NOT_RUN", Code: "prerequisiteFailed"},
		{Name: "bidirectionalHistory", State: "NOT_RUN", Code: "prerequisiteFailed"},
		{Name: "registrationChoices", State: "NOT_RUN", Code: "prerequisiteFailed"},
	}
	if host == nil {
		result.FailureCode = "verificationHostRequired"
		return result, nil
	}
	if closer, ok := host.(verificationHostCloser); ok {
		defer func() { _ = closer.Close(context.WithoutCancel(ctx)) }()
	}
	for index := range result.Checks {
		result.Checks[index].Code = ""
	}
	fail := func(index int, code string) {
		result.FailureCode = code
		result.Checks[index].State = "fail"
		result.Checks[index].Code = code
		for next := index + 1; next < len(result.Checks); next++ {
			result.Checks[next].State = "NOT_RUN"
			result.Checks[next].Code = "prerequisiteFailed"
		}
	}
	protocol, version, capabilities, err := host.VerifyProtocol(ctx)
	if err != nil || protocol != 1 || version == "" {
		fail(0, "protocolVersionUnsupported")
		return result, nil
	}
	result.Protocol, result.ZCodeVersion = protocol, version
	result.Checks[0].State = "pass"
	for _, name := range []string{"sessionLifecycleWorkspace", "sessionWorkspaceRouting"} {
		available, found := capabilities[name]
		if !found || !available {
			fail(1, "capabilityUnavailable")
			return result, nil
		}
		result.Capabilities[name] = true
	}
	result.Checks[1].State = "pass"
	if err := host.VerifyRecovery(ctx); err != nil {
		fail(2, "nativeRecoveryRequired")
		return result, nil
	}
	result.Checks[2].State = "pass"
	if err := host.VerifyDesktopAttachment(ctx); err != nil {
		fail(3, "desktopAttachmentRequired")
		return result, nil
	}
	result.Checks[3].State = "pass"
	interactive, err := host.VerifyBidirectionalHistory(ctx)
	if err != nil {
		fail(4, "workspaceVerificationRequired")
		return result, nil
	}
	result.InteractiveCompatible = interactive
	if interactive {
		result.Checks[4].State = "pass"
	} else {
		result.Checks[4].State = "NOT_RUN"
		result.Checks[4].Code = "intentionalTurnsNotRequested"
	}
	result.Checks[5].State = "pass"
	return result, nil
}

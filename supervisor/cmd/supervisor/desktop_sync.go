package main

import (
	"context"
	"reflect"
	"strings"
	"time"

	"github.com/legioncodeinc/interstellar-supervisor/internal/api"
	"github.com/legioncodeinc/interstellar-supervisor/internal/auth"
	"github.com/legioncodeinc/interstellar-supervisor/internal/ipc"
	"github.com/legioncodeinc/interstellar-supervisor/internal/nativeprotocol"
)

// A Desktop challenge identifies work created after a local confirmation.
// Never promote an existing task by its title, nor submit a second prompt.
type desktopChallenge struct {
	Prompt string `json:"prompt"`
	Answer string `json:"-"`
}

func newDesktopChallenge(role string) (desktopChallenge, error) {
	nonce, err := nativeprotocol.NewInputID()
	if err != nil {
		return desktopChallenge{}, err
	}
	if !auth.Role(role).Valid() && role != "VERIFY" {
		return desktopChallenge{}, api.Reject("invalidArguments")
	}
	answer := role + "_READY_" + nonce[:8]
	text := "Interstellar " + role + " · " + nonce + ". "
	if role != "VERIFY" {
		text += "You are " + role + " for this workspace. Your duty is to " + crewDuty(auth.Role(role)) + ". Follow your crew-" + strings.ToLower(role) + " skill. Wait for explicit authority before any external action. Route crew handoffs through the signed Interstellar client and ZCode Desktop. "
	}
	return desktopChallenge{Prompt: text + "No tools or edits for this check. Reply exactly " + answer + ".", Answer: answer}, nil
}
func (q desktopChallenge) proof(messages []nativeprotocol.VisibleMessage) (nativeSetupTurn, bool) {
	var t nativeSetupTurn
	if q.Prompt == "" || q.Answer == "" || len(messages) != 2 {
		return t, false
	}
	user, assistant := messages[0], messages[1]
	if user.Role != "user" || user.MessageID == "" || nativeSetupMessageText(user) != q.Prompt ||
		assistant.Role != "assistant" || assistant.MessageID == "" || assistant.ParentMessageID != user.MessageID ||
		!assistant.Completed || assistant.Failed || strings.TrimSpace(nativeSetupMessageText(assistant)) != q.Answer {
		return t, false
	}
	return nativeSetupTurn{user: user, assistant: assistant}, true
}

func (h *nativeSetupVerificationHost) checkDesktopProof(ctx context.Context, host nativeSetupConnection) (bool, error) {
	first, err := host.Messages(ctx, h.options.sessionID, 100)
	if err != nil {
		return false, err
	}
	a, ok := h.challenge.proof(first)
	if !ok {
		return false, errNativeSetupHistory
	}
	other, err := h.connect(ctx, h.options)
	if err != nil {
		return false, err
	}
	if other == nil || other == host {
		return false, errNativeSetupHistory
	}
	defer other.Close(context.WithoutCancel(ctx))
	if err := other.EnsureReady(ctx, h.options.sessionID); err != nil {
		return false, err
	}
	second, err := other.Messages(ctx, h.options.sessionID, 100)
	if err != nil {
		return false, err
	}
	b, ok := h.challenge.proof(second)
	if !ok || !reflect.DeepEqual(a, b) {
		return false, errNativeSetupHistory
	}
	return true, nil
}

func (d *desktopController) createInDesktop(ctx context.Context, path, anchor, role string, model nativeprotocol.ModelSelection) (string, *desktopChallenge, error) {
	q, err := newDesktopChallenge(role)
	if err != nil {
		return "", nil, err
	}
	ref := model.ProviderID + "/" + model.ModelID
	if model.Options.ReasoningLevel != "" {
		ref += "$" + model.Options.ReasoningLevel
	}
	id, err := nativeprotocol.NewInputID()
	if err != nil {
		return "", nil, err
	}
	outcome, err := d.bridge.Call(ctx, ipc.DesktopRequest{Action: "create", Path: path, AnchorID: anchor, RequestID: id, Model: ref, Prompt: q.Prompt})
	if err != nil {
		return "", nil, err
	}
	bounded, cancel := context.WithTimeout(ctx, 100*time.Second)
	defer cancel()
	if err = d.bridge.WaitForOperation(bounded, path, outcome.SessionID, outcome.CommandID, q.Answer); err != nil {
		return "", nil, err
	}
	return outcome.SessionID, &q, nil
}

func crewDuty(role auth.Role) string {
	switch role {
	case auth.RoleTARS:
		return "coordinate work and delegate scoped tasks"
	case auth.RoleKIPP:
		return "record product requirements and manage the library"
	case auth.RoleCASE:
		return "challenge assumptions and advise on decisions"
	case auth.RoleLADY:
		return "investigate causes and report evidence"
	case auth.RoleMOON:
		return "monitor progress and report blocked work"
	case auth.RoleOWEL:
		return "document decisions and maintain the crew ledger"
	case auth.RoleCOOP:
		return "implement and test assigned changes"
	case auth.RoleMURPH:
		return "verify the exact candidate against its acceptance criteria"
	case auth.RoleRANGER:
		return "coordinate approved releases without assuming deployment authority"
	case auth.RoleBRAND:
		return "coordinate incident response within explicitly assigned scope"
	}
	return ""
}

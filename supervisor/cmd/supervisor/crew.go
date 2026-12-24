package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/legioncodeinc/interstellar-supervisor/internal/api"
	"github.com/legioncodeinc/interstellar-supervisor/internal/auth"
	"github.com/legioncodeinc/interstellar-supervisor/internal/bootstrap"
	"github.com/legioncodeinc/interstellar-supervisor/internal/nativeprotocol"
	"github.com/legioncodeinc/interstellar-supervisor/internal/store"
	"github.com/legioncodeinc/interstellar-supervisor/internal/tray"
	"github.com/legioncodeinc/interstellar-supervisor/internal/workspace"
)

// The supervisor only handles public registration records. Signing stays in
// the per-role client subprocess, including when the tray initiates a check.
type crewMember struct {
	Role       string `json:"role"`
	Session    string `json:"session"`
	Principal  string `json:"principal"`
	Generation uint64 `json:"generation"`
}

func memberFile(key, role string) string { return "projects/" + key + "/crew/" + role + ".json" }

func (d *desktopController) member(key, role string) (crewMember, error) {
	var m crewMember
	if err := d.state.ReadJSON(memberFile(key, role), &m); err != nil {
		return crewMember{}, err
	}
	if m.Role != role || m.Principal == "" || filepath.Base(m.Principal) != m.Principal || m.Generation == 0 {
		return crewMember{}, api.Reject("principalProofRejected")
	}
	var reg bootstrap.Registration
	if err := d.state.ReadJSON(bootstrap.RegistrationPath(key, m.Principal), &reg); err != nil || reg.WorkspaceKey != key || reg.SessionID != m.Session || string(reg.Role) != role || reg.PrincipalID != m.Principal || reg.State == auth.PrincipalRevoked {
		return crewMember{}, api.Reject("principalProofRejected")
	}
	return m, nil
}

func memberIdentity(id string) string {
	return filepath.Join(identitiesRootOrDefault(""), id, "identity.json")
}

func (d *desktopController) crewCall(ctx context.Context, key string, m crewMember, method string, params any) (json.RawMessage, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	command := exec.CommandContext(ctx, exe, "mcp", "--state-root", d.state.Root())
	command.Env = append(os.Environ(), "INTERSTELLAR_WORKSPACE_KEY="+key, "INTERSTELLAR_PRINCIPAL_KEY_FILE="+memberIdentity(m.Principal))
	var in bytes.Buffer
	enc := json.NewEncoder(&in)
	if err := enc.Encode(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "initialize", "params": map[string]any{"protocolVersion": "2025-11-25", "capabilities": map[string]any{}, "clientInfo": map[string]string{"name": "Interstellar Desktop", "version": version}}}); err != nil {
		return nil, err
	}
	if err := enc.Encode(map[string]any{"jsonrpc": "2.0", "id": 2, "method": "tools/call", "params": map[string]any{"name": method, "arguments": params}}); err != nil {
		return nil, err
	}
	command.Stdin = &in
	out, err := command.Output()
	if err != nil {
		return nil, api.Reject("crewClientUnavailable")
	}
	dec := json.NewDecoder(bytes.NewReader(out))
	var init struct {
		ID     int
		Result json.RawMessage
	}
	if dec.Decode(&init) != nil || init.ID != 1 || len(init.Result) == 0 {
		return nil, api.Reject("crewHandshakeFailed")
	}
	var reply struct {
		ID     int
		Result struct {
			IsError           bool
			StructuredContent json.RawMessage
			Content           []struct{ Text string }
		}
	}
	if dec.Decode(&reply) != nil || reply.ID != 2 || len(reply.Result.Content) != 1 {
		return nil, api.Reject("crewRequestRejected")
	}
	if reply.Result.IsError {
		return nil, api.Reject(reply.Result.Content[0].Text)
	}
	return reply.Result.StructuredContent, nil
}

func (d *desktopController) startCrew(ctx context.Context, key string) (string, error) {
	b, err := d.manager.Binding(key)
	if err != nil || !b.Enabled || !b.InteractiveCompatible {
		return "This workspace needs verification before starting a crew.", api.Reject("workspaceVerificationRequired")
	}
	model := modelSelection(d.state, key)
	actor, err := d.manager.Workspace(key)
	if err != nil {
		return "Cannot read workspace.", err
	}
	missing := []string{}
	for _, role := range []string{"TARS", "COOP"} {
		exists := false
		for _, claim := range actor.Roster().Claims {
			if claim.Role == role {
				if claim.State != "owned" {
					return "A role is awaiting verification.", api.Reject("roleClaimConflict")
				}
				exists = true
			}
		}
		if !exists {
			missing = append(missing, role)
		}
	}
	if len(missing) == 0 {
		return "TARS and COOP already own sessions. No new tasks or model turns were created.", nil
	}
	prompt := fmt.Sprintf("%s\n%s\n\nStart %s in dedicated ZCode tasks. Each new role gets a local identity and one billable welcome turn. Existing conversations will stay untouched.", b.Workspace.WorkspacePath, modelLabel(model), strings.Join(missing, " and "))
	if tray.Choose("Start Crew", prompt, "Start Crew", nil) < 0 {
		return "", nil
	}
	for _, role := range missing {
		step, err := d.startMember(ctx, b, actor, role, model)
		if err != nil {
			return role + " stopped during " + step + ".", err
		}
	}
	_, err = d.service.Handle(ctx, api.Request{Method: "operator_check"})
	if err != nil {
		return "Roles were claimed. Recovery is paused.", err
	}
	return b.DisplayName + "\nTARS and COOP are enrolled. Check Workspaces for readiness. Open the dedicated tasks in ZCode. If the sidebar is stale, reopen ZCode after active work finishes.", nil
}

func (d *desktopController) startMember(ctx context.Context, b workspace.Binding, actor *workspace.Actor, role string, model nativeprotocol.ModelSelection) (string, error) {
	key := b.WorkspaceKey
	pack, err := d.packageFor(key)
	if err != nil {
		return "package lookup", err
	}
	factory := hostFactoryWithPackage(pack.ExecutablePath, pack.PackageApprovalPath, pack.PackageMetadataPath)
	member, err := d.member(key, role)
	if err != nil && !store.IsNotFound(err) {
		return "existing member lookup", err
	}
	if store.IsNotFound(err) {
		host, err := factory(ctx, b)
		if err != nil {
			return "connecting to ZCode", err
		}
		conn, ok := host.(*nativeprotocol.Connection)
		if !ok {
			return "host check", api.Reject("nativeHostUnavailable")
		}
		defer closeDesktop(conn)
		id, _, err := conn.CreateDesktopSession(ctx, &model)
		if err != nil {
			return "task creation", err
		}
		input, err := nativeprotocol.NewInputID()
		if err != nil {
			return "input creation", err
		}
		content := fmt.Sprintf("Interstellar %s · %s. You are the %s role in this ZCode workspace. TARS coordinates work and COOP implements delegated tasks. Use only the authenticated interstellar-supervisor route tool for crew messages. Do not call tools or edit files during this welcome check. Reply exactly %s_READY.", role, b.DisplayName, role, role)
		receipt, err := conn.Send(ctx, nativeprotocol.SendRequest{SessionID: id, InputID: input, Content: content, ModelSelection: model, ProviderRefreshReason: "Interstellar crew start", RequireNextStateRevision: true})
		if err != nil || !receipt.Accepted || receipt.InputID != input {
			return "welcome admission", api.Reject("crewWelcomeUnconfirmed")
		}
		reply, err := conn.WaitForReply(ctx, id, input)
		if err != nil {
			return "welcome response", err
		}
		if strings.TrimSpace(reply) != role+"_READY" {
			return "role confirmation", api.Reject("unexpectedCrewReply")
		}
		exe, err := os.Executable()
		if err != nil {
			return "identity helper", err
		}
		result, err := exec.CommandContext(ctx, exe, "identity", "generate", "--apply", "--state-root", d.state.Root(), "--session-id", id, "--role", role, "--generation", "1", "--binding", filepath.Join(d.state.Root(), "projects", key, "binding.json")).Output()
		if err != nil {
			return "identity generation", api.Reject("crewIdentityFailed")
		}
		var gen struct {
			PrincipalID string `json:"principalId"`
		}
		if json.Unmarshal(result, &gen) != nil || gen.PrincipalID == "" {
			return "identity receipt", api.Reject("crewIdentityFailed")
		}
		member = crewMember{role, id, gen.PrincipalID, actor.Roster().Generation + 1}
		if err := d.state.WriteJSON(memberFile(key, role), member); err != nil {
			return "saving role", err
		}
	}
	if member.Generation != actor.Roster().Generation+1 {
		return "roster check", api.Reject("staleClaim")
	}
	regPath := bootstrap.RegistrationPath(key, member.Principal)
	var reg bootstrap.Registration
	if err := d.state.ReadJSON(regPath, &reg); err != nil {
		return "registration lookup", err
	}
	if role == "COOP" {
		if _, err := bootstrap.DelegationForIdentity(d.state, auth.Identity{WorkspaceKey: key, SessionID: member.Session, Role: reg.Role, PrincipalGeneration: reg.PrincipalGeneration, KeyID: reg.KeyID}); err != nil {
			if err := d.delegateCoop(ctx, b, reg); err != nil {
				return "signed TARS delegation", err
			}
			if err := d.state.ReadJSON(regPath, &reg); err != nil {
				return "child registration", err
			}
		}
	}
	observation, err := observeNativeSession(ctx, factory, b, member.Session)
	if err != nil {
		return "independent Desktop observation", err
	}
	if reg.State == auth.PrincipalPendingVerification {
		reg, err = bootstrap.Confirm(d.state, reg, observation)
		if err != nil {
			return "host confirmation", err
		}
	}
	if reg.State != auth.PrincipalPendingProof {
		return "proof prerequisites", api.Reject("principalProofRequired")
	}
	principal, found := d.engine.Principal(reg.PrincipalID)
	if !found {
		if role != "TARS" {
			return "child delegation", api.Reject("delegationRejected")
		}
		pub, err := base64.RawURLEncoding.DecodeString(reg.PublicKey)
		if err != nil {
			return "public identity", err
		}
		principal, err = d.engine.RegisterPrincipal(auth.Principal{WorkspaceKey: key, SessionID: member.Session, Role: reg.Role, PrincipalGeneration: reg.PrincipalGeneration, KeyID: reg.KeyID, PublicKey: ed25519.PublicKey(pub)})
		if err != nil {
			return "principal registration", err
		}
	}
	if principal.ID != member.Principal || principal.SessionID != member.Session || principal.WorkspaceKey != key || principal.Role != reg.Role {
		return "identity match", api.Reject("principalProofRejected")
	}
	if principal.State == auth.PrincipalPendingVerification {
		if _, err = d.engine.ConfirmPrincipal(principal.ID, reg.PrincipalGeneration); err != nil {
			return "identity confirmation", err
		}
	}
	// This is the native activation callback for operator-created tasks. It runs
	// only after independent exact host discovery, readiness and model reply.
	now := time.Now().UTC()
	if err := bootstrap.Record(d.state, key)(ctx, bootstrap.HostRecord{SchemaVersion: 1, WorkspaceKey: key, SessionID: member.Session, Role: role, ClaimGeneration: member.Generation, CWD: b.Workspace.WorkspacePath, WorkspacePathHash: b.WorkspacePathHash, ObservedAt: now}); err != nil {
		return "native activation", err
	}
	raw, err := d.crewCall(ctx, key, member, "role_claim", map[string]any{"role": role, "sessionId": member.Session, "claimGeneration": member.Generation})
	if err != nil {
		return "signed role claim", err
	}
	var claim workspace.Claim
	if json.Unmarshal(raw, &claim) != nil || claim.SessionID != member.Session || claim.State != "owned" || claim.ClaimGeneration != member.Generation {
		return "role receipt", api.Reject("roleClaimConflict")
	}
	live, ok := d.engine.Principal(member.Principal)
	if !ok || live.State != auth.PrincipalOwned || live.VerifiedAt == nil {
		return "proof verification", api.Reject("principalProofRequired")
	}
	reg.State = live.State
	reg.VerifiedAt = live.VerifiedAt
	reg.EvidenceCode = "principalProofVerified"
	return "saving verification", d.state.WriteJSON(regPath, reg)
}

func (d *desktopController) delegateCoop(ctx context.Context, b workspace.Binding, reg bootstrap.Registration) error {
	parent, err := d.member(b.WorkspaceKey, "TARS")
	if err != nil {
		return err
	}
	req := bootstrap.DelegationRequest{SchemaVersion: 1, Operation: "delegate-principal", WorkspaceKey: b.WorkspaceKey, DelegationID: "deleg_" + reg.PrincipalID,
		Parent: bootstrap.DelegationParent{PrincipalID: parent.Principal, Role: auth.RoleTARS, SessionID: parent.Session, ClaimGeneration: parent.Generation},
		Child:  bootstrap.DelegationChild{SessionID: reg.SessionID, Role: auth.RoleCOOP, PrincipalGeneration: reg.PrincipalGeneration, PublicKey: reg.PublicKey, ProofAlgorithm: auth.Algorithm, Scope: "COOP implementation work in this verified project"}}
	name := "projects/" + b.WorkspaceKey + "/crew/delegate-COOP.json"
	if err := d.state.WriteJSON(name, req); err != nil {
		return err
	}
	pack, err := d.packageFor(b.WorkspaceKey)
	if err != nil {
		return err
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, exe, "identity", "delegate", "--state-root", d.state.Root(), "--request", filepath.Join(d.state.Root(), name), "--parent-proof", memberIdentity(parent.Principal), "--workspace", b.Workspace.WorkspacePath, "--host-workspace-key", b.Workspace.WorkspaceKey, "--zcode-command", pack.ExecutablePath)
	if err := cmd.Run(); err != nil {
		return api.Reject("delegationRejected")
	}
	return nil
}

// checkCrew is an explicit, two-turn operator check. A new nonce identifies
// each run. The return leg only runs after the first model's exact response.
func (d *desktopController) checkCrew(ctx context.Context, key string) (string, error) {
	actor, err := d.manager.Workspace(key)
	if err != nil {
		return "Cannot read the project.", err
	}
	b := actor.Binding()
	if !b.Enabled || !b.InteractiveCompatible {
		return "Bind this workspace first.", nil
	}
	members := make([]crewMember, 2)
	for i, role := range []string{"TARS", "COOP"} {
		m, err := d.member(key, role)
		if err != nil {
			return "Start Crew before running this check.", nil
		}
		owned := false
		for _, claim := range actor.Roster().Claims {
			if claim.SessionID == m.Session && claim.Role == role && claim.ClaimGeneration == m.Generation && claim.State == "owned" {
				owned = true
			}
		}
		if !owned {
			return role + " needs an active claim.", nil
		}
		members[i] = m
	}
	if tray.Choose("Test Crew", b.Workspace.WorkspacePath+"\n\nSend two billable test messages, first from TARS to COOP and then back to TARS. Both sessions must be idle. No files will be requested.", "Run Test", nil) < 0 {
		return "", nil
	}
	for _, m := range members {
		if _, err := d.crewCall(ctx, key, m, "role_list", map[string]any{}); err != nil {
			return m.Role + " authentication failed.", err
		}
	}
	nonce, err := nativeprotocol.NewInputID()
	if err != nil {
		return "Test ID unavailable.", err
	}
	marker := nonce[:8]
	reply := ""
	for i, from := range members {
		to := members[1-i]
		expected := to.Role + "_OK_" + marker
		request := fmt.Sprintf("Interstellar crew verification from %s to %s. %s Do not use tools or edit files. Reply only with %s", from.Role, to.Role, reply, expected)
		result, err := d.crewCall(ctx, key, from, "route", map[string]any{"targetRole": to.Role, "kind": "handoff", "idempotencyKey": "check-" + nonce + "-" + from.Role, "text": request})
		if err != nil {
			return from.Role + " could not confirm delivery to " + to.Role + ".", err
		}
		var receipt workspace.RouteReceipt
		if json.Unmarshal(result, &receipt) != nil || !receipt.OK || receipt.Duplicate || receipt.Message.Sender != from.Role || receipt.Message.State != workspace.Delivered || receipt.Message.TargetSessionID != to.Session {
			return "Unexpected delivery receipt.", api.Reject("reconcileRequired")
		}
		body, err := d.crewCall(ctx, key, to, "mailbox_read", map[string]any{"messageId": receipt.Message.MessageID})
		if err != nil {
			return to.Role + " could not verify the mailbox.", err
		}
		var box struct {
			Messages []workspace.Message `json:"messages"`
		}
		if json.Unmarshal(body, &box) != nil || len(box.Messages) != 1 {
			return "Expected one mailbox record.", api.Reject("reconcileRequired")
		}
		item := box.Messages[0]
		if item.MessageID != receipt.Message.MessageID || item.Text != request || item.TargetSessionID != to.Session || item.Receipt == nil || !item.Receipt.Confirmed || !strings.HasPrefix(item.Receipt.NativeOperationID, "input:") {
			return "Message evidence mismatch.", api.Reject("reconcileRequired")
		}
		bounded, cancel := context.WithTimeout(ctx, 90*time.Second)
		err = d.service.CheckCrewReply(bounded, key, to.Session, strings.TrimPrefix(item.Receipt.NativeOperationID, "input:"), expected)
		cancel()
		if err != nil {
			return to.Role + " reply unconfirmed.", err
		}
		reply = expected
	}
	if err := d.state.WriteJSON("projects/"+key+"/receipts/crew-check.json", map[string]any{"schemaVersion": 1, "observedAt": time.Now().UTC(), "marker": marker, "confirmedReplies": 2, "confirmedMailboxReads": 2, "confirmedDeliveries": 2}); err != nil {
		return "Crew replied but the result could not be saved.", err
	}
	return b.DisplayName + "\n\nTARS → COOP → TARS\nTwo signed deliveries, two mailbox reads and two completed replies.\nTest " + marker, nil
}

// On a service restart each owned role needs a new signed proof. No prompt
// is sent and only members that still match the persisted roster are used.
func (d *desktopController) reconnectCrew(ctx context.Context) {
	rows, err := d.state.List("projects")
	if err != nil {
		return
	}
	for _, row := range rows {
		if !row.Directory || ctx.Err() != nil {
			continue
		}
		actor, err := d.manager.Workspace(row.Name)
		if err != nil || !actor.Binding().Enabled {
			continue
		}
		for _, claim := range actor.Roster().Claims {
			if claim.State != "owned" || (claim.Role != "TARS" && claim.Role != "COOP") {
				continue
			}
			member, err := d.member(row.Name, claim.Role)
			if err != nil || member.Session != claim.SessionID || member.Generation != claim.ClaimGeneration {
				continue
			}
			proofCtx, cancel := context.WithTimeout(ctx, 12*time.Second)
			_, err = d.crewCall(proofCtx, row.Name, member, "role_list", map[string]any{})
			cancel()
			if err != nil && ctx.Err() == nil {
				tray.ShowDetails("Crew connection", claim.Role+" could not reconnect. Check the registered identity before routing work.")
			}
		}
	}
	if d.service.LifecycleEnabled() {
		_, _ = d.service.Handle(ctx, api.Request{Method: "operator_check"})
	}
}

func (d *desktopController) crewSummary(key string) string {
	actor, err := d.manager.Workspace(key)
	if err != nil {
		return "Roster unavailable"
	}
	lines := []string{}
	for _, claim := range actor.Roster().Claims {
		if workspace.ValidRole(claim.Role) {
			lines = append(lines, claim.Role+" · "+claim.State)
		}
	}
	if len(lines) == 0 {
		return "No roles claimed"
	}
	return strings.Join(lines, "\n")
}

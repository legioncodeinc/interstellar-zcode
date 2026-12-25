package workspace

import (
	"encoding/json"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/legioncodeinc/interstellar-supervisor/internal/store"
)

// StateStore returns the supervisor-owned durable authority backing this manager.
// Authorization checks use this rather than caller-authored incident evidence.
func (manager *Manager) StateStore() *store.Store { return manager.store }

// Actor serializes durable mutations for exactly one workspace.
type Actor struct {
	mu      sync.Mutex
	store   *store.Store
	counter GlobalCounter
	limits  Limits
	now     func() time.Time

	binding        Binding
	roster         Roster
	ambiguousRoles []Claim
	health         Health

	messages    map[string]Message
	messagePath map[string]string
	messageSize map[string]int64
	idempotency map[string]string
	usage       Usage
	sequence    uint64
	eventSeq    uint64
}

func mailboxRoot(key string) string { return "projects/" + key + "/mailboxes" }
func eventsRoot(key string) string  { return "projects/" + key + "/events" }
func messagePath(key, sessionID, messageID string) string {
	return mailboxRoot(key) + "/" + sessionID + "/" + messageID + ".json"
}

func openActor(state *store.Store, binding Binding, counter GlobalCounter, limits Limits, clock func() time.Time) (*Actor, error) {
	actor := &Actor{
		store: state, counter: counter, limits: limits, now: clock, binding: binding,
		roster:   Roster{SchemaVersion: SchemaVersion, WorkspaceKey: binding.WorkspaceKey, Claims: []Claim{}, ReleaseTombstones: []ClaimTombstone{}},
		messages: make(map[string]Message), messagePath: make(map[string]string),
		messageSize: make(map[string]int64), idempotency: make(map[string]string),
	}
	if err := actor.loadRoster(); err != nil {
		return nil, err
	}
	actor.preserveAmbiguousRoleClaims()
	if err := actor.loadMessages(); err != nil {
		return nil, err
	}
	if err := actor.loadHealth(); err != nil {
		return nil, err
	}
	if err := actor.loadEventSequence(); err != nil {
		return nil, err
	}
	if _, err := actor.counter.Charge(binding.WorkspaceKey, actor.usage, GlobalLimits{}); err != nil {
		return nil, err
	}
	return actor, nil
}

func (actor *Actor) loadRoster() error {
	key := actor.binding.WorkspaceKey
	err := actor.store.ReadJSON(rosterPath(key), &actor.roster)
	if store.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}
	return actor.validateRoster(actor.roster)
}

func (actor *Actor) preserveAmbiguousRoleClaims() {
	roles := make(map[string]int, len(actor.roster.Claims))
	sessions := make(map[string]int, len(actor.roster.Claims))
	for _, claim := range actor.roster.Claims {
		roles[claim.Role]++
		sessions[claim.SessionID]++
	}
	authoritative := make([]Claim, 0, len(actor.roster.Claims))
	ambiguous := make([]Claim, 0, len(actor.roster.Claims))
	for _, claim := range actor.roster.Claims {
		if claim.State == "ambiguous" || roles[claim.Role] > 1 || sessions[claim.SessionID] > 1 {
			claim.State = "ambiguous"
			claim.EvidenceCode = "roleClaimAmbiguous"
			ambiguous = append(ambiguous, claimCopy(claim))
			continue
		}
		authoritative = append(authoritative, claim)
	}
	actor.roster.Claims = authoritative
	actor.ambiguousRoles = ambiguous
}

func (actor *Actor) validateRoster(roster Roster) error {
	if roster.SchemaVersion != SchemaVersion || roster.WorkspaceKey != actor.binding.WorkspaceKey || len(roster.ReleaseTombstones) > len(roleSet) {
		return storageCorrupt(ErrInvalidInput)
	}
	authoritativeClaims, ambiguousClaims := 0, 0
	for _, claim := range roster.Claims {
		if claim.State == "ambiguous" {
			ambiguousClaims++
		} else {
			authoritativeClaims++
		}
	}
	if authoritativeClaims > len(roleSet) || ambiguousClaims > len(roleSet) {
		return storageCorrupt(ErrInvalidInput)
	}
	for _, claim := range roster.Claims {
		if !ValidRole(claim.Role) || !sessionIDPattern.MatchString(claim.SessionID) ||
			(claim.State != "starting" && claim.State != "owned" && claim.State != "ambiguous") || claim.ClaimGeneration == 0 ||
			claim.ClaimGeneration > roster.Generation || !validMetadataCode(claim.EvidenceCode) ||
			!validMetadataCode(claim.Lifecycle.State) {
			return storageCorrupt(ErrInvalidInput)
		}
		if _, err := time.Parse(time.RFC3339Nano, claim.ClaimedAt); err != nil {
			return storageCorrupt(ErrInvalidInput)
		}
		if _, err := time.Parse(time.RFC3339Nano, claim.LastObservedAt); err != nil {
			return storageCorrupt(ErrInvalidInput)
		}
		if claim.Lifecycle.LastError != nil && !validMetadataCode(*claim.Lifecycle.LastError) {
			return storageCorrupt(ErrInvalidInput)
		}
	}
	tombstoneRoles := make(map[string]uint64)
	for _, tombstone := range roster.ReleaseTombstones {
		if !ValidRole(tombstone.Role) || !sessionIDPattern.MatchString(tombstone.SessionID) || tombstone.ClaimGeneration == 0 || tombstone.ClaimGeneration > roster.Generation || !validMetadataCode(tombstone.EvidenceCode) {
			return storageCorrupt(ErrInvalidInput)
		}
		if _, err := time.Parse(time.RFC3339Nano, tombstone.ReleasedAt); err != nil {
			return storageCorrupt(ErrInvalidInput)
		}
		if previous, exists := tombstoneRoles[tombstone.Role]; exists && previous != tombstone.ClaimGeneration {
			return storageCorrupt(ErrInvalidInput)
		}
		tombstoneRoles[tombstone.Role] = tombstone.ClaimGeneration
	}
	return nil
}

func (actor *Actor) loadMessages() error {
	key := actor.binding.WorkspaceKey
	directories, err := actor.store.List(mailboxRoot(key))
	if store.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, directory := range directories {
		if !directory.Directory {
			return storageCorrupt(ErrInvalidInput)
		}
		if !sessionIDPattern.MatchString(directory.Name) {
			return storageCorrupt(ErrInvalidInput)
		}
		folder := mailboxRoot(key) + "/" + directory.Name
		entries, listErr := actor.store.List(folder)
		if listErr != nil {
			return listErr
		}
		for _, entry := range entries {
			if entry.Directory || !strings.HasSuffix(entry.Name, ".json") {
				return storageCorrupt(ErrInvalidInput)
			}
			relative := folder + "/" + entry.Name
			var message Message
			if readErr := actor.store.ReadJSON(relative, &message); readErr != nil {
				return readErr
			}
			if err := actor.validateLoadedMessage(message, relative); err != nil {
				return err
			}
			if previous, duplicate := actor.idempotency[message.IdempotencyKey]; duplicate && previous != message.MessageID {
				return storageCorrupt(ErrMessageConflict)
			}
			actor.messages[message.MessageID] = message
			actor.messagePath[message.MessageID] = relative
			data, marshalErr := json.Marshal(message)
			if marshalErr != nil {
				return storageCorrupt(marshalErr)
			}
			size := int64(len(data))
			actor.messageSize[message.MessageID] = size
			var usageOK bool
			if message.Priority == "urgent" {
				actor.usage.PriorityBytes, usageOK = safeAdd(actor.usage.PriorityBytes, size)
			} else {
				actor.usage.RoutineBytes, usageOK = safeAdd(actor.usage.RoutineBytes, size)
			}
			if !usageOK {
				return storageCorrupt(ErrStoreFull)
			}
			actor.idempotency[message.IdempotencyKey] = message.MessageID
			if message.Sequence > actor.sequence {
				actor.sequence = message.Sequence
			}
		}
	}
	return nil
}

var messageIDPattern = regexp.MustCompile(`^msg_[0-9a-f]{64}$`)

func (actor *Actor) validateLoadedMessage(message Message, relative string) error {
	if message.SchemaVersion != SchemaVersion || message.WorkspaceKey != actor.binding.WorkspaceKey ||
		!messageIDPattern.MatchString(message.MessageID) || !sessionIDPattern.MatchString(message.TargetSessionID) ||
		!ValidRole(message.TargetRole) || !ValidRole(message.Sender) || !ValidKind(message.Kind) ||
		!validPriority(message.Priority) || !validMessageState(message.State) || message.Sequence == 0 ||
		!boundedOpaque(message.IdempotencyKey, 8, 128) || utf8.RuneCountInString(message.Text) == 0 || utf8.RuneCountInString(message.Text) > 4000 ||
		!utf8.ValidString(message.Text) || messagePayloadHash(message) != message.PayloadHash ||
		message.MessageID != messageIDFor(message.WorkspaceKey, message.IdempotencyKey) ||
		message.Kind == "interruption" && message.Priority != "urgent" ||
		relative != messagePath(message.WorkspaceKey, message.TargetSessionID, message.MessageID) {
		return storageCorrupt(ErrInvalidInput)
	}
	if _, err := time.Parse(time.RFC3339Nano, message.CreatedAt); err != nil {
		return storageCorrupt(ErrInvalidInput)
	}
	if message.NextAttemptAt != nil {
		if _, err := time.Parse(time.RFC3339Nano, *message.NextAttemptAt); err != nil {
			return storageCorrupt(ErrInvalidInput)
		}
	}
	if message.LastErrorCode != nil && !validMetadataCode(*message.LastErrorCode) {
		return storageCorrupt(ErrInvalidInput)
	}
	if message.Receipt != nil && !validReceipt(message.Receipt) {
		return storageCorrupt(ErrInvalidInput)
	}
	if message.State == Delivered && (message.Receipt == nil || !message.Receipt.Confirmed) {
		return storageCorrupt(ErrInvalidInput)
	}
	return nil
}

func (actor *Actor) loadHealth() error {
	key := actor.binding.WorkspaceKey
	actor.health = Health{SchemaVersion: SchemaVersion, WorkspaceKey: key, ConnectionGeneration: actor.binding.ConnectionGeneration, Sessions: []SessionHealth{}}
	err := actor.store.ReadJSON(healthPath(key), &actor.health)
	if store.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := actor.validateHealth(actor.health); err != nil {
		return storageCorrupt(err)
	}
	return nil
}

func (actor *Actor) Binding() Binding {
	actor.mu.Lock()
	defer actor.mu.Unlock()
	return actor.binding
}

func (actor *Actor) Enable(evidence ActivationEvidence) (Binding, error) {
	actor.mu.Lock()
	defer actor.mu.Unlock()
	if actor.binding.UnmanagedAt != "" || !evidence.TrustPassed || !evidence.LifecyclePassed || !evidence.BidirectionalHistoryPassed || !evidence.InteractiveCompatible {
		return Binding{}, ErrWorkspaceVerification
	}
	if evidence.ConnectionGeneration == 0 || evidence.ConnectionGeneration < actor.binding.ConnectionGeneration {
		return Binding{}, ErrStaleGeneration
	}
	binding := actor.binding
	binding.Enabled = true
	binding.InteractiveCompatible = true
	binding.ConnectionGeneration = evidence.ConnectionGeneration
	binding.UpdatedAt = actor.now().UTC().Format(time.RFC3339Nano)
	if err := actor.store.WriteJSON(bindingPath(binding.WorkspaceKey), binding); err != nil {
		return Binding{}, err
	}
	actor.binding = binding
	actor.recordEventLocked("workspaceEnabled", "", binding.ConnectionGeneration, EventDetails{})
	return binding, nil
}

func (actor *Actor) AdvanceConnectionGeneration(generation uint64) error {
	actor.mu.Lock()
	defer actor.mu.Unlock()
	if generation <= actor.binding.ConnectionGeneration {
		return ErrStaleGeneration
	}
	binding := actor.binding
	binding.ConnectionGeneration = generation
	binding.UpdatedAt = actor.now().UTC().Format(time.RFC3339Nano)
	if err := actor.store.WriteJSON(bindingPath(binding.WorkspaceKey), binding); err != nil {
		return err
	}
	actor.binding = binding
	actor.recordEventLocked("connectionGenerationAdvanced", "", generation, EventDetails{})
	return nil
}

func (actor *Actor) Disable(generation uint64) error {
	actor.mu.Lock()
	defer actor.mu.Unlock()
	if generation != actor.binding.ConnectionGeneration {
		return ErrStaleGeneration
	}
	binding := actor.binding
	binding.Enabled = false
	binding.UpdatedAt = actor.now().UTC().Format(time.RFC3339Nano)
	if err := actor.store.WriteJSON(bindingPath(binding.WorkspaceKey), binding); err != nil {
		return err
	}
	actor.binding = binding
	actor.recordEventLocked("workspaceDisabled", "", binding.ConnectionGeneration, EventDetails{})
	return nil
}

// DemoteInteractive revokes enabled interactive authority before trusted host or model reconfiguration.
func (actor *Actor) DemoteInteractive(generation uint64) (Binding, error) {
	actor.mu.Lock()
	defer actor.mu.Unlock()
	if generation != actor.binding.ConnectionGeneration {
		return Binding{}, ErrStaleGeneration
	}
	binding := actor.binding
	binding.Enabled = false
	binding.InteractiveCompatible = false
	binding.UpdatedAt = actor.now().UTC().Format(time.RFC3339Nano)
	if err := actor.store.WriteJSON(bindingPath(binding.WorkspaceKey), binding); err != nil {
		return Binding{}, err
	}
	actor.binding = binding
	actor.recordEventLocked("interactiveVerificationDemoted", "", binding.ConnectionGeneration, EventDetails{})
	return binding, nil
}

func (actor *Actor) Roster() Roster {
	actor.mu.Lock()
	defer actor.mu.Unlock()
	roster := cloneRoster(actor.roster)
	for _, claim := range actor.ambiguousRoles {
		roster.Claims = append(roster.Claims, claimCopy(claim))
	}
	sort.SliceStable(roster.Claims, func(i, j int) bool {
		if roster.Claims[i].Role == roster.Claims[j].Role {
			return roster.Claims[i].SessionID < roster.Claims[j].SessionID
		}
		return roster.Claims[i].Role < roster.Claims[j].Role
	})
	return roster
}

func cloneRoster(roster Roster) Roster {
	roster.Claims = append([]Claim(nil), roster.Claims...)
	roster.ReleaseTombstones = append([]ClaimTombstone(nil), roster.ReleaseTombstones...)
	return roster
}

func rosterForWrite(roster Roster, ambiguous []Claim) Roster {
	roster = cloneRoster(roster)
	for _, claim := range ambiguous {
		roster.Claims = append(roster.Claims, claimCopy(claim))
	}
	return roster
}

func findClaim(roster Roster, role string) (Claim, bool) {
	for _, claim := range roster.Claims {
		if claim.Role == role {
			return claim, true
		}
	}
	return Claim{}, false
}

func (actor *Actor) enabledLocked(key string) error {
	if key != actor.binding.WorkspaceKey {
		return ErrWorkspaceScopeRejected
	}
	if !actor.binding.Enabled {
		return ErrWorkspaceDisabled
	}
	return nil
}

func (actor *Actor) Claim(evidence ClaimEvidence) (Claim, error) {
	actor.mu.Lock()
	defer actor.mu.Unlock()
	if err := actor.enabledLocked(evidence.WorkspaceKey); err != nil {
		return Claim{}, err
	}
	if !ValidRole(evidence.Role) || !sessionIDPattern.MatchString(evidence.SessionID) || evidence.ClaimGeneration == 0 {
		return Claim{}, ErrInvalidInput
	}
	if evidence.ConnectionGeneration != actor.binding.ConnectionGeneration {
		return Claim{}, ErrStaleGeneration
	}
	for _, claim := range actor.ambiguousRoles {
		if claim.Role == evidence.Role || claim.SessionID == evidence.SessionID {
			return Claim{}, ErrRoleClaimConflict
		}
	}
	if current, exists := findClaim(actor.roster, evidence.Role); exists {
		if current.SessionID == evidence.SessionID && current.ClaimGeneration == evidence.ClaimGeneration {
			return claimCopy(current), nil
		}
		if evidence.ClaimGeneration <= actor.roster.Generation {
			return Claim{}, ErrStaleClaim
		}
		return Claim{}, ErrRoleClaimConflict
	}
	if evidence.ClaimGeneration <= actor.roster.Generation || evidence.ClaimGeneration != actor.roster.Generation+1 {
		return Claim{}, ErrStaleClaim
	}
	for _, claim := range actor.roster.Claims {
		if claim.SessionID == evidence.SessionID {
			return Claim{}, ErrRoleClaimConflict
		}
	}
	observed := evidence.ObservedAt
	if observed.IsZero() {
		observed = actor.now()
	}
	code := "roleClaimAccepted"
	if evidence.HookVerified {
		code = "roleClaimObserved"
	}
	claim := Claim{
		Role: evidence.Role, SessionID: evidence.SessionID, State: "starting",
		ClaimGeneration: evidence.ClaimGeneration, ClaimedAt: observed.UTC().Format(time.RFC3339Nano),
		LastObservedAt: observed.UTC().Format(time.RFC3339Nano), ConnectionGeneration: evidence.ConnectionGeneration,
		Lifecycle: Lifecycle{State: "unloaded", LastError: nil}, EvidenceCode: code,
	}
	roster := cloneRoster(actor.roster)
	roster.Generation = evidence.ClaimGeneration
	roster.Claims = append(roster.Claims, claim)
	sort.Slice(roster.Claims, func(i, j int) bool { return roster.Claims[i].Role < roster.Claims[j].Role })
	if err := actor.store.WriteJSON(rosterPath(actor.binding.WorkspaceKey), rosterForWrite(roster, actor.ambiguousRoles)); err != nil {
		return Claim{}, err
	}
	actor.roster = roster
	actor.recordEventLocked("roleClaimed", evidence.SessionID, evidence.ConnectionGeneration, EventDetails{State: claim.State})
	return claimCopy(claim), nil
}

func claimCopy(claim Claim) Claim {
	claim.Lifecycle.LastError = cloneString(claim.Lifecycle.LastError)
	return claim
}

func (actor *Actor) ConfirmClaim(evidence ClaimEvidence) (Claim, error) {
	actor.mu.Lock()
	defer actor.mu.Unlock()
	if err := actor.enabledLocked(evidence.WorkspaceKey); err != nil {
		return Claim{}, ErrStaleObservation
	}
	current, exists := findClaim(actor.roster, evidence.Role)
	if !exists {
		for _, tombstone := range actor.roster.ReleaseTombstones {
			if tombstone.Role == evidence.Role && evidence.ClaimGeneration <= tombstone.ClaimGeneration {
				actor.recordEventLocked("staleObservation", evidence.SessionID, evidence.ConnectionGeneration, EventDetails{ErrorCode: ErrStaleObservation.Error()})
				return Claim{}, ErrStaleObservation
			}
		}
		return Claim{}, ErrRoleNotClaimed
	}
	if !evidence.HookVerified {
		return Claim{}, ErrInvalidInput
	}
	if current.SessionID != evidence.SessionID || current.ClaimGeneration != evidence.ClaimGeneration || evidence.ConnectionGeneration < current.ConnectionGeneration || evidence.ConnectionGeneration != actor.binding.ConnectionGeneration {
		actor.recordEventLocked("staleObservation", evidence.SessionID, evidence.ConnectionGeneration, EventDetails{ErrorCode: ErrStaleObservation.Error()})
		return Claim{}, ErrStaleObservation
	}
	roster := cloneRoster(actor.roster)
	for index := range roster.Claims {
		if roster.Claims[index].Role == evidence.Role {
			roster.Claims[index].State = "owned"
			roster.Claims[index].ConnectionGeneration = evidence.ConnectionGeneration
			roster.Claims[index].LastObservedAt = actor.now().UTC().Format(time.RFC3339Nano)
			roster.Claims[index].EvidenceCode = "roleClaimObserved"
			current = roster.Claims[index]
			break
		}
	}
	if err := actor.store.WriteJSON(rosterPath(actor.binding.WorkspaceKey), rosterForWrite(roster, actor.ambiguousRoles)); err != nil {
		return Claim{}, err
	}
	actor.roster = roster
	return claimCopy(current), nil
}

func (actor *Actor) Release(request ReleaseRequest) error {
	actor.mu.Lock()
	defer actor.mu.Unlock()
	if request.WorkspaceKey != actor.binding.WorkspaceKey {
		return ErrWorkspaceScopeRejected
	}
	current, exists := findClaim(actor.roster, request.Role)
	if !exists {
		for _, tombstone := range actor.roster.ReleaseTombstones {
			if tombstone.Role == request.Role && tombstone.SessionID == request.SessionID && tombstone.ClaimGeneration == request.ClaimGeneration {
				return nil
			}
		}
		return ErrRoleNotClaimed
	}
	if current.SessionID != request.SessionID {
		return ErrRoleClaimConflict
	}
	if current.ClaimGeneration != request.ClaimGeneration {
		return ErrStaleClaim
	}
	roster := cloneRoster(actor.roster)
	claims := roster.Claims[:0]
	for _, claim := range roster.Claims {
		if claim.Role != request.Role {
			claims = append(claims, claim)
		}
	}
	roster.Claims = claims
	tombstone := ClaimTombstone{Role: request.Role, SessionID: request.SessionID, ClaimGeneration: request.ClaimGeneration, ReleasedAt: actor.now().UTC().Format(time.RFC3339Nano), EvidenceCode: "roleReleased"}
	updated := false
	for index := range roster.ReleaseTombstones {
		if roster.ReleaseTombstones[index].Role == request.Role {
			if request.ClaimGeneration < roster.ReleaseTombstones[index].ClaimGeneration {
				return ErrStaleClaim
			}
			roster.ReleaseTombstones[index] = tombstone
			updated = true
		}
	}
	if !updated {
		roster.ReleaseTombstones = append(roster.ReleaseTombstones, tombstone)
	}
	if err := actor.store.WriteJSON(rosterPath(roster.WorkspaceKey), rosterForWrite(roster, actor.ambiguousRoles)); err != nil {
		return err
	}
	actor.roster = roster
	actor.recordEventLocked("roleReleased", request.SessionID, current.ConnectionGeneration, EventDetails{State: "released"})
	return nil
}

func (actor *Actor) recipientClaimLocked(recipient Recipient) (Claim, error) {
	if recipient.WorkspaceKey != actor.binding.WorkspaceKey {
		return Claim{}, ErrMailboxConsumerRejected
	}
	claim, exists := findClaim(actor.roster, recipient.Role)
	if !exists || claim.SessionID != recipient.SessionID || claim.ClaimGeneration != recipient.ClaimGeneration || claim.ConnectionGeneration != recipient.ConnectionGeneration || claim.ConnectionGeneration != actor.binding.ConnectionGeneration {
		return Claim{}, ErrMailboxConsumerRejected
	}
	return claim, nil
}

func isRetryableCode(code *string) bool {
	if code == nil {
		return false
	}
	switch *code {
	case "sessionBusy", "busy", "staleGeneration", "staleBinding", "modelUnavailable", "runtimeNotReady", "rebindUnconfirmed":
		return true
	default:
		return false
	}
}

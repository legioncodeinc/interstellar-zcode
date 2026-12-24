package workspace

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"time"
	"unicode/utf8"
)

type routePayload struct {
	Schema          string `json:"schema"`
	WorkspaceKey    string `json:"workspaceKey"`
	TargetRole      string `json:"targetRole"`
	TargetSessionID string `json:"targetSessionId"`
	Sender          string `json:"sender"`
	Kind            string `json:"kind"`
	Priority        string `json:"priority"`
	Text            string `json:"text"`
	IdempotencyKey  string `json:"idempotencyKey"`
}

func hashPayload(payload routePayload) string {
	data, _ := json.Marshal(payload)
	digest := sha256.Sum256(data)
	return hex.EncodeToString(digest[:])
}

func routePayloadHash(input RouteInput, effectiveRole, effectiveSession string) string {
	return hashPayload(routePayload{
		Schema: "interstellar.route.payload.v1", WorkspaceKey: input.WorkspaceKey,
		TargetRole: effectiveRole, TargetSessionID: effectiveSession, Sender: input.Sender,
		Kind: input.Kind, Priority: input.Priority, Text: input.Text, IdempotencyKey: input.IdempotencyKey,
	})
}

func messagePayloadHash(message Message) string {
	return hashPayload(routePayload{
		Schema: "interstellar.route.payload.v1", WorkspaceKey: message.WorkspaceKey,
		TargetRole: message.TargetRole, TargetSessionID: message.TargetSessionID,
		Sender: message.Sender, Kind: message.Kind, Priority: message.Priority,
		Text: message.Text, IdempotencyKey: message.IdempotencyKey,
	})
}

func normalizeRouteInput(input RouteInput) error {
	if !ValidRole(input.Sender) || !ValidKind(input.Kind) || !boundedOpaque(input.IdempotencyKey, 8, 128) {
		return ErrInvalidInput
	}
	if (input.TargetRole == "") == (input.TargetSessionID == "") {
		return ErrInvalidInput
	}
	if input.TargetRole != "" && !ValidRole(input.TargetRole) {
		return ErrTargetUnknown
	}
	if input.TargetSessionID != "" && !sessionIDPattern.MatchString(input.TargetSessionID) {
		return ErrTargetUnknown
	}
	if input.Priority == "" {
		input.Priority = "normal"
	}
	if input.Kind == "interruption" {
		input.Priority = "urgent"
	}
	if !validPriority(input.Priority) || !utf8.ValidString(input.Text) {
		return ErrInvalidInput
	}
	return nil
}

func (actor *Actor) resolveTargetLocked(input RouteInput) (string, string, error) {
	if input.TargetRole != "" {
		claim, exists := findClaim(actor.roster, input.TargetRole)
		if !exists || (claim.State != "starting" && claim.State != "owned") {
			return "", "", ErrRoleNotClaimed
		}
		return claim.Role, claim.SessionID, nil
	}
	for _, claim := range actor.roster.Claims {
		if claim.SessionID == input.TargetSessionID && (claim.State == "starting" || claim.State == "owned") {
			return claim.Role, claim.SessionID, nil
		}
	}
	return "", "", ErrTargetUnknown
}

func messageIDFor(workspaceKey, idempotencyKey string) string {
	identity := "interstellar.message.id.v1\x00" + workspaceKey + "\x00" + idempotencyKey
	digest := sha256.Sum256([]byte(identity))
	return "msg_" + hex.EncodeToString(digest[:])
}

func eventPersistenceError(err error) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("%w: %v", ErrEventPersistenceFailed, err)
}

func (actor *Actor) Route(input RouteInput) (RouteReceipt, error) {
	actor.mu.Lock()
	defer actor.mu.Unlock()
	if err := actor.enabledLocked(input.WorkspaceKey); err != nil {
		return RouteReceipt{}, err
	}
	if input.Priority == "" {
		input.Priority = "normal"
	}
	if input.Kind == "interruption" {
		input.Priority = "urgent"
	}
	if err := normalizeRouteInput(input); err != nil {
		return RouteReceipt{}, err
	}
	if utf8.RuneCountInString(input.Text) == 0 || utf8.RuneCountInString(input.Text) > actor.limits.MaxBodyChars {
		return RouteReceipt{}, ErrInvalidInput
	}
	if existingID, exists := actor.idempotency[input.IdempotencyKey]; exists {
		existing := actor.messages[existingID]
		effectiveRole := input.TargetRole
		effectiveSession := input.TargetSessionID
		if input.TargetRole != "" {
			if effectiveRole != existing.TargetRole {
				return RouteReceipt{}, ErrMessageConflict
			}
			effectiveSession = existing.TargetSessionID
		} else {
			effectiveRole = existing.TargetRole
		}
		if routePayloadHash(input, effectiveRole, effectiveSession) != existing.PayloadHash {
			return RouteReceipt{}, ErrMessageConflict
		}
		via := "session"
		if input.TargetRole != "" {
			via = "role"
		}
		return RouteReceipt{OK: true, Duplicate: true, Via: via, Message: Metadata(existing)}, nil
	}
	effectiveRole, effectiveSession, err := actor.resolveTargetLocked(input)
	if err != nil {
		return RouteReceipt{}, err
	}
	payloadHash := routePayloadHash(input, effectiveRole, effectiveSession)
	messageID := messageIDFor(input.WorkspaceKey, input.IdempotencyKey)
	if _, collision := actor.messages[messageID]; collision {
		return RouteReceipt{}, ErrMessageConflict
	}
	if actor.sequence == ^uint64(0) {
		return RouteReceipt{}, ErrStoreFull
	}
	message := Message{
		SchemaVersion: SchemaVersion, MessageID: messageID, WorkspaceKey: input.WorkspaceKey,
		TargetSessionID: effectiveSession, TargetRole: effectiveRole, Sender: input.Sender,
		Kind: input.Kind, Priority: input.Priority, Text: input.Text,
		IdempotencyKey: input.IdempotencyKey, PayloadHash: payloadHash,
		Sequence: actor.sequence + 1, State: Pending, CreatedAt: actor.now().UTC().Format(time.RFC3339Nano),
		Attempts: 0, NextAttemptAt: nil, LastErrorCode: nil,
	}
	if err := actor.writeMessageLocked(message, ""); err != nil {
		return RouteReceipt{}, err
	}
	via := "session"
	if input.TargetRole != "" {
		via = "role"
	}
	if err := actor.recordEventLocked("messageRouted", effectiveSession, actor.binding.ConnectionGeneration, EventDetails{MessageSequence: message.Sequence, State: string(message.State)}); err != nil {
		return RouteReceipt{}, eventPersistenceError(err)
	}
	return RouteReceipt{OK: true, Duplicate: false, Via: via, Message: Metadata(message)}, nil
}

func checkedAddition(value, delta int64) (int64, error) {
	result, ok := safeAdd(value, delta)
	if !ok {
		return 0, ErrStoreFull
	}
	return result, nil
}

func addRecordUsage(usage Usage, priority string, size int64) (Usage, error) {
	var err error
	if priority == "urgent" {
		usage.PriorityBytes, err = checkedAddition(usage.PriorityBytes, size)
	} else {
		usage.RoutineBytes, err = checkedAddition(usage.RoutineBytes, size)
	}
	return usage, err
}

func subtractRecordUsage(usage Usage, priority string, size int64) (Usage, error) {
	if priority == "urgent" {
		if size > usage.PriorityBytes {
			return usage, storageCorrupt(ErrInvalidInput)
		}
		usage.PriorityBytes -= size
	} else {
		if size > usage.RoutineBytes {
			return usage, storageCorrupt(ErrInvalidInput)
		}
		usage.RoutineBytes -= size
	}
	return usage, nil
}

func (actor *Actor) projectedUsageLocked(message Message, size int64, previousID string) (Usage, error) {
	usage := actor.usage
	if previousID != "" {
		previous := actor.messages[previousID]
		var err error
		usage, err = subtractRecordUsage(usage, previous.Priority, actor.messageSize[previousID])
		if err != nil {
			return usage, err
		}
	}
	return addRecordUsage(usage, message.Priority, size)
}

func (actor *Actor) countStatesLocked(excludeID string) (routinePending, priorityPending, delivered, dead int) {
	for id, message := range actor.messages {
		if id == excludeID {
			continue
		}
		if activeState(message.State) {
			if message.Priority == "urgent" {
				priorityPending++
			} else {
				routinePending++
			}
		}
		switch message.State {
		case Delivered:
			delivered++
		case DeadLetter:
			dead++
		}
	}
	return
}

func (actor *Actor) checkMessageCapacityLocked(message Message, size int64, previousID string, nextUsage Usage) error {
	oldMessage, replacing := actor.messages[previousID]
	oldSize := int64(0)
	if replacing {
		oldSize = actor.messageSize[previousID]
	}
	if size > actor.limits.MaxMessageBytes && size > oldSize {
		if message.Priority == "urgent" {
			return ErrPriorityCapacityExhausted
		}
		return ErrMailboxFull
	}
	routinePending, priorityPending, delivered, dead := actor.countStatesLocked(previousID)
	if activeState(message.State) {
		if message.Priority == "urgent" {
			priorityPending++
		} else {
			routinePending++
		}
	}
	if message.State == Delivered {
		delivered++
	}
	if message.State == DeadLetter {
		dead++
	}
	if !replacing {
		if message.Priority == "urgent" && priorityPending > actor.limits.MaxPriorityPendingPerWorkspace {
			return ErrPriorityCapacityExhausted
		}
		if message.Priority == "normal" && routinePending > actor.limits.MaxPendingPerWorkspace {
			return ErrMailboxFull
		}
	}
	if (!replacing || oldMessage.State != Delivered) && delivered > actor.limits.MaxDeliveredRetainedPerWorkspace {
		return ErrRetentionFull
	}
	if (!replacing || oldMessage.State != DeadLetter) && dead > actor.limits.MaxDeadLetterRetainedPerWorkspace {
		return ErrRetentionFull
	}
	if message.Priority == "urgent" {
		if nextUsage.PriorityBytes > actor.limits.ReservedPriorityBytesPerWorkspace && nextUsage.PriorityBytes > actor.usage.PriorityBytes {
			return ErrPriorityCapacityExhausted
		}
	} else if nextUsage.RoutineBytes > actor.limits.MaxBytesPerWorkspace && nextUsage.RoutineBytes > actor.usage.RoutineBytes {
		return ErrMailboxFull
	}
	return nil
}

// writeMessageLocked durably writes candidate and only then publishes it in memory.
func (actor *Actor) writeMessageLocked(candidate Message, previousID string) error {
	data, err := json.Marshal(candidate)
	if err != nil {
		return storageCorrupt(err)
	}
	size := int64(len(data))
	nextUsage, err := actor.projectedUsageLocked(candidate, size, previousID)
	if err != nil {
		return err
	}
	if err := actor.checkMessageCapacityLocked(candidate, size, previousID, nextUsage); err != nil {
		return err
	}
	rollback, err := actor.counter.Charge(candidate.WorkspaceKey, nextUsage, actor.limits.Global)
	if err != nil {
		return err
	}
	relative := messagePath(candidate.WorkspaceKey, candidate.TargetSessionID, candidate.MessageID)
	if previousID != "" && actor.messagePath[previousID] != relative {
		rollback()
		return ErrMessageConflict
	}
	if err := actor.store.WriteJSON(relative, candidate); err != nil {
		rollback()
		return err
	}
	if previousID == "" {
		actor.idempotency[candidate.IdempotencyKey] = candidate.MessageID
	}
	actor.messages[candidate.MessageID] = candidate
	actor.messagePath[candidate.MessageID] = relative
	actor.messageSize[candidate.MessageID] = size
	actor.usage = nextUsage
	if previousID == "" {
		actor.sequence = candidate.Sequence
	}
	return nil
}

func copyMessage(message Message) Message {
	message.NextAttemptAt = cloneString(message.NextAttemptAt)
	message.LastErrorCode = cloneString(message.LastErrorCode)
	if message.Receipt != nil {
		receipt := *message.Receipt
		message.Receipt = &receipt
	}
	return message
}

func normalizeReadQuery(query ReadQuery) (ReadQuery, error) {
	if query.Limit == 0 {
		query.Limit = 50
	}
	if query.Limit < 0 || query.Limit > 200 {
		return query, ErrInvalidInput
	}
	for _, state := range query.States {
		if !validMessageState(state) {
			return query, ErrInvalidInput
		}
	}
	return query, nil
}

func (actor *Actor) matchingMessagesLocked(recipient Recipient, query ReadQuery) ([]Message, error) {
	if _, err := actor.recipientClaimLocked(recipient); err != nil {
		return nil, err
	}
	query, err := normalizeReadQuery(query)
	if err != nil {
		return nil, err
	}
	stateFilter := make(map[MessageState]bool, len(query.States))
	for _, state := range query.States {
		stateFilter[state] = true
	}
	messages := make([]Message, 0)
	for _, message := range actor.messages {
		if message.TargetSessionID != recipient.SessionID || message.TargetRole != recipient.Role {
			continue
		}
		if message.Sequence <= query.AfterSequence || (len(stateFilter) > 0 && !stateFilter[message.State]) {
			continue
		}
		messages = append(messages, copyMessage(message))
	}
	sort.Slice(messages, func(i, j int) bool { return messages[i].Sequence < messages[j].Sequence })
	if len(messages) > query.Limit {
		messages = messages[:query.Limit]
	}
	return messages, nil
}

// MailboxRead returns bodies only after exact recipient, claim, and connection checks.
func (actor *Actor) MailboxRead(recipient Recipient, query ReadQuery) ([]Message, error) {
	actor.mu.Lock()
	defer actor.mu.Unlock()
	return actor.matchingMessagesLocked(recipient, query)
}

func (actor *Actor) MailboxMetadata(recipient Recipient, query ReadQuery) ([]MessageMetadata, error) {
	actor.mu.Lock()
	defer actor.mu.Unlock()
	messages, err := actor.matchingMessagesLocked(recipient, query)
	if err != nil {
		return nil, err
	}
	result := make([]MessageMetadata, 0, len(messages))
	for _, message := range messages {
		result = append(result, Metadata(message))
	}
	return result, nil
}

func (actor *Actor) MailboxStatus() MailboxStatus {
	actor.mu.Lock()
	defer actor.mu.Unlock()
	status := MailboxStatus{RoutineBytes: actor.usage.RoutineBytes, PriorityBytes: actor.usage.PriorityBytes}
	for _, message := range actor.messages {
		if activeState(message.State) {
			if message.Priority == "urgent" {
				status.PriorityPending++
			} else {
				status.Pending++
			}
			if status.OldestPendingSequence == nil || message.Sequence < *status.OldestPendingSequence {
				sequence := message.Sequence
				status.OldestPendingSequence = &sequence
			}
		}
		switch message.State {
		case Delivered:
			status.Delivered++
		case DeadLetter:
			status.DeadLetter++
		}
		if message.LastErrorCode != nil {
			status.LastErrorCode = cloneString(message.LastErrorCode)
		}
	}
	return status
}

func allowedTransition(from, to MessageState) bool {
	switch from {
	case Pending:
		return to == ReadyToSend || to == DeadLetter
	case ReadyToSend:
		return to == Sending || to == DeadLetter
	case Sending:
		return to == Delivered || to == PendingRetry || to == ReconcileRequired || to == DeadLetter
	case PendingRetry:
		return to == ReadyToSend || to == DeadLetter
	case ReconcileRequired:
		return to == Delivered || to == PendingRetry || to == DeadLetter
	default:
		return false
	}
}

func validReceipt(receipt *DeliveryReceipt) bool {
	if receipt == nil || !receipt.Confirmed {
		return false
	}
	_, err := time.Parse(time.RFC3339Nano, receipt.AcknowledgedAt)
	return err == nil && len(receipt.NativeOperationID) <= 256 && utf8.ValidString(receipt.NativeOperationID)
}

func (actor *Actor) Transition(request TransitionRequest) (Message, error) {
	actor.mu.Lock()
	defer actor.mu.Unlock()
	message, exists := actor.messages[request.MessageID]
	if !exists {
		return Message{}, ErrTargetUnknown
	}
	if message.Sequence != request.ExpectedSequence || message.State != request.From || !allowedTransition(request.From, request.To) {
		return Message{}, ErrInvalidTransition
	}
	operatorReconciliation := request.From == ReconcileRequired && request.OperatorApproved
	if !operatorReconciliation {
		if _, err := actor.recipientClaimLocked(request.Recipient); err != nil {
			return Message{}, err
		}
		if message.TargetSessionID != request.Recipient.SessionID || message.TargetRole != request.Recipient.Role {
			return Message{}, ErrMailboxConsumerRejected
		}
	}
	if request.From == ReconcileRequired && !request.OperatorApproved {
		return Message{}, ErrOperatorResolutionRequired
	}
	if request.To == PendingRetry && request.From == Sending && !isRetryableCode(request.LastErrorCode) {
		return Message{}, ErrInvalidTransition
	}
	if request.LastErrorCode != nil && !validMetadataCode(*request.LastErrorCode) {
		return Message{}, ErrInvalidTransition
	}
	if (request.To == PendingRetry || request.To == DeadLetter) && request.LastErrorCode == nil {
		return Message{}, ErrInvalidTransition
	}
	if request.To == PendingRetry && request.NextAttemptAt == nil {
		return Message{}, ErrInvalidTransition
	}
	if request.From == PendingRetry && request.To == ReadyToSend && message.NextAttemptAt != nil {
		when, err := time.Parse(time.RFC3339Nano, *message.NextAttemptAt)
		if err != nil || when.After(actor.now()) {
			return Message{}, ErrInvalidTransition
		}
	}
	if request.To == Delivered {
		if !validReceipt(request.Receipt) || (request.From == ReconcileRequired && !request.Receipt.Reconciled) {
			return Message{}, ErrInvalidTransition
		}
	}
	candidate := copyMessage(message)
	candidate.State = request.To
	candidate.LastErrorCode = cloneString(request.LastErrorCode)
	if request.From == ReadyToSend && request.To == Sending && candidate.Attempts == ^uint64(0) {
		return Message{}, ErrStoreFull
	}
	if request.From == ReadyToSend && request.To == Sending {
		candidate.Attempts++
	}
	if request.To == Sending {
		candidate.NextAttemptAt = nil
	}
	if request.To == PendingRetry {
		if request.From == ReconcileRequired && candidate.Attempts == message.Attempts {
			// An ordered operator retry keeps the same idempotency identity and attempt history.
		}
		when := request.NextAttemptAt.UTC().Format(time.RFC3339Nano)
		candidate.NextAttemptAt = &when
	}
	if request.To == ReadyToSend || request.To == Delivered {
		candidate.NextAttemptAt = nil
	}
	if request.To == Delivered {
		receipt := *request.Receipt
		candidate.Receipt = &receipt
		candidate.LastErrorCode = nil
	}
	if err := actor.writeMessageLocked(candidate, candidate.MessageID); err != nil {
		return Message{}, err
	}
	if err := actor.recordEventLocked("messageTransition", message.TargetSessionID, actor.binding.ConnectionGeneration, EventDetails{MessageSequence: message.Sequence, State: string(candidate.State), Attempts: candidate.Attempts, ErrorCode: stringValue(candidate.LastErrorCode)}); err != nil {
		return Message{}, eventPersistenceError(err)
	}
	return copyMessage(candidate), nil
}

func stringValue(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

func (actor *Actor) ExportAndClear(receipt ExportReceipt) error {
	actor.mu.Lock()
	defer actor.mu.Unlock()
	message, exists := actor.messages[receipt.MessageID]
	if !exists || !receipt.ArchiveApproved {
		return ErrInvalidInput
	}
	if message.State == Delivered {
		if message.Receipt == nil || !message.Receipt.Confirmed {
			return ErrRetentionFull
		}
	} else if message.State == DeadLetter {
		if !receipt.Inspected {
			return ErrRetentionFull
		}
	} else {
		return ErrInvalidTransition
	}
	data, err := json.Marshal(message)
	if err != nil {
		return storageCorrupt(err)
	}
	digest := sha256.Sum256(data)
	if receipt.SourceSHA256 != hex.EncodeToString(digest[:]) {
		return ErrMessageConflict
	}
	nextUsage, err := subtractRecordUsage(actor.usage, message.Priority, actor.messageSize[message.MessageID])
	if err != nil {
		return err
	}
	rollback, err := actor.counter.Charge(message.WorkspaceKey, nextUsage, actor.limits.Global)
	if err != nil {
		return err
	}
	if err := actor.store.Remove(actor.messagePath[message.MessageID]); err != nil {
		rollback()
		return err
	}
	delete(actor.messages, message.MessageID)
	delete(actor.messagePath, message.MessageID)
	delete(actor.messageSize, message.MessageID)
	delete(actor.idempotency, message.IdempotencyKey)
	actor.usage = nextUsage
	actor.recordEventLocked("messageRetentionCleared", message.TargetSessionID, actor.binding.ConnectionGeneration, EventDetails{MessageSequence: message.Sequence, State: string(message.State)})
	return nil
}

func (actor *Actor) MessageMetadata(messageID string) (MessageMetadata, error) {
	actor.mu.Lock()
	defer actor.mu.Unlock()
	message, exists := actor.messages[messageID]
	if !exists {
		return MessageMetadata{}, ErrTargetUnknown
	}
	return Metadata(message), nil
}

// Handoff exposes only confirmed routing metadata. The caller never gets an
// operation ID, session ID, prompt or transcript.
type Handoff struct {
	From, To string
	At       time.Time
}

func (actor *Actor) RecentHandoffs() []Handoff {
	actor.mu.Lock()
	defer actor.mu.Unlock()
	recent := make([]Handoff, 0, 2)
	for _, m := range actor.messages {
		if m.State != Delivered || m.Receipt == nil || !m.Receipt.Confirmed || !ValidRole(m.Sender) || !ValidRole(m.TargetRole) {
			continue
		}
		at, err := time.Parse(time.RFC3339Nano, m.Receipt.AcknowledgedAt)
		if err != nil {
			continue
		}
		row := Handoff{m.Sender, m.TargetRole, at}
		idx := sort.Search(len(recent), func(i int) bool {
			x := recent[i]
			if x.At.Equal(at) {
				return x.From+x.To >= row.From+row.To
			}
			return x.At.Before(at)
		})
		if idx >= 2 {
			continue
		}
		if len(recent) < 2 {
			recent = append(recent, Handoff{})
		}
		copy(recent[idx+1:], recent[idx:])
		recent[idx] = row
	}
	return recent
}

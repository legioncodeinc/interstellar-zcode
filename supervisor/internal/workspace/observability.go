package workspace

import (
	"bytes"
	"encoding/json"
	"io"
	"regexp"
	"sort"
	"time"

	"github.com/legioncodeinc/interstellar-supervisor/internal/store"
)

var metadataCodePattern = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9]{0,63}$`)

func validMetadataCode(code string) bool { return metadataCodePattern.MatchString(code) }

func (actor *Actor) validateHealth(health Health) error {
	if health.SchemaVersion != SchemaVersion || health.WorkspaceKey != actor.binding.WorkspaceKey ||
		health.ConnectionGeneration != actor.binding.ConnectionGeneration ||
		!validMetadataCode(health.State) || len(health.Sessions) > actor.limits.MaxSessionsPerHealthSnapshot {
		return ErrInvalidInput
	}
	if health.ObservedAt != "" {
		if _, err := time.Parse(time.RFC3339Nano, health.ObservedAt); err != nil {
			return ErrInvalidInput
		}
	}
	seen := make(map[string]struct{})
	for _, session := range health.Sessions {
		if !sessionIDPattern.MatchString(session.SessionID) || !validMetadataCode(session.State) ||
			!validMetadataCode(session.EvidenceCode) || session.WakeSucceeded && !session.WakeAttempted ||
			session.LastErrorCode != nil && !validMetadataCode(*session.LastErrorCode) {
			return ErrInvalidInput
		}
		if _, duplicate := seen[session.SessionID]; duplicate {
			return ErrInvalidInput
		}
		seen[session.SessionID] = struct{}{}
	}
	return nil
}

// ObserveHealth replaces only this workspace's latest bounded snapshot.
func (actor *Actor) ObserveHealth(health Health) error {
	actor.mu.Lock()
	defer actor.mu.Unlock()
	if health.ConnectionGeneration < actor.binding.ConnectionGeneration {
		return ErrStaleObservation
	}
	if health.ObservedAt == "" {
		health.ObservedAt = actor.now().UTC().Format(time.RFC3339Nano)
	}
	health.SchemaVersion = SchemaVersion
	health.WorkspaceKey = actor.binding.WorkspaceKey
	sort.Slice(health.Sessions, func(i, j int) bool { return health.Sessions[i].SessionID < health.Sessions[j].SessionID })
	if err := actor.validateHealth(health); err != nil {
		return err
	}
	if err := actor.store.WriteJSON(healthPath(actor.binding.WorkspaceKey), health); err != nil {
		return err
	}
	actor.health = cloneHealth(health)
	return nil
}

func cloneHealth(health Health) Health {
	health.Sessions = append([]SessionHealth(nil), health.Sessions...)
	for index := range health.Sessions {
		health.Sessions[index].LastErrorCode = cloneString(health.Sessions[index].LastErrorCode)
	}
	return health
}

func (actor *Actor) Health() Health {
	actor.mu.Lock()
	defer actor.mu.Unlock()
	return cloneHealth(actor.health)
}

func decodeStrictEvent(data []byte) (Event, error) {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	var event Event
	if err := decoder.Decode(&event); err != nil {
		return Event{}, storageCorrupt(err)
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return Event{}, storageCorrupt(ErrInvalidInput)
	}
	return event, nil
}

func validEvent(event Event, workspaceKey string) bool {
	if event.WorkspaceKey != workspaceKey || event.Sequence == 0 || !validMetadataCode(event.Code) {
		return false
	}
	if event.SessionIDHash != "" && !metadataHashPattern.MatchString(event.SessionIDHash) {
		return false
	}
	if event.Details.State != "" && !validMetadataCode(event.Details.State) {
		return false
	}
	if event.Details.ErrorCode != "" && !validMetadataCode(event.Details.ErrorCode) {
		return false
	}
	_, err := time.Parse(time.RFC3339Nano, event.At)
	return err == nil
}

var metadataHashPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)

func (actor *Actor) loadEventSequence() error {
	entries, err := actor.store.List(eventsRoot(actor.binding.WorkspaceKey))
	if store.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if entry.Directory || !metadataJSONLPattern.MatchString(entry.Name) {
			return storageCorrupt(ErrInvalidInput)
		}
		relative := eventsRoot(actor.binding.WorkspaceKey) + "/" + entry.Name
		if err := actor.store.ReadJSONL(relative, func(data []byte) error {
			event, err := decodeStrictEvent(data)
			if err != nil {
				return err
			}
			if !validEvent(event, actor.binding.WorkspaceKey) {
				return storageCorrupt(ErrInvalidInput)
			}
			if event.Sequence > actor.eventSeq {
				actor.eventSeq = event.Sequence
			}
			return nil
		}); err != nil {
			return err
		}
	}
	return nil
}

var metadataJSONLPattern = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}(\.[0-9]+)?\.jsonl$`)

func (actor *Actor) recordEventLocked(code, sessionID string, generation uint64, details EventDetails) error {
	if !validMetadataCode(code) || details.ErrorCode != "" && !validMetadataCode(details.ErrorCode) || details.State != "" && !validMetadataCode(details.State) {
		return ErrInvalidInput
	}
	if actor.eventSeq == ^uint64(0) {
		return store.ErrStoreFull
	}
	event := Event{
		At: actor.now().UTC().Format(time.RFC3339Nano), WorkspaceKey: actor.binding.WorkspaceKey,
		Code: code, ConnectionGeneration: generation, Sequence: actor.eventSeq + 1, Details: details,
	}
	if sessionID != "" {
		if !sessionIDPattern.MatchString(sessionID) {
			return ErrInvalidInput
		}
		event.SessionIDHash = HashString(sessionID)
	}
	data, err := json.Marshal(event)
	if err != nil {
		return storageCorrupt(err)
	}
	base := eventsRoot(actor.binding.WorkspaceKey) + "/" + actor.now().UTC().Format("2006-01-02") + ".jsonl"
	if err := actor.store.AppendJSONL(base, data, store.RotateOptions{MaxFileBytes: actor.limits.MaxEventFileBytes, MaxTotalBytes: actor.limits.MaxEventBytesPerWorkspace}); err != nil {
		return err
	}
	actor.eventSeq = event.Sequence
	return nil
}

// RecordEvent appends one field-allowlisted metadata event without message bodies.
func (actor *Actor) RecordEvent(code, sessionID string, generation uint64, details EventDetails) error {
	actor.mu.Lock()
	defer actor.mu.Unlock()
	return actor.recordEventLocked(code, sessionID, generation, details)
}

func (actor *Actor) Events(query EventQuery) ([]Event, error) {
	actor.mu.Lock()
	defer actor.mu.Unlock()
	if query.Limit == 0 {
		query.Limit = 50
	}
	if query.Limit < 0 || query.Limit > 200 || query.Code != "" && !validMetadataCode(query.Code) || query.SessionID != "" && !sessionIDPattern.MatchString(query.SessionID) {
		return nil, ErrInvalidInput
	}
	entries, err := actor.store.List(eventsRoot(actor.binding.WorkspaceKey))
	if store.IsNotFound(err) {
		return []Event{}, nil
	}
	if err != nil {
		return nil, err
	}
	sessionHash := ""
	if query.SessionID != "" {
		sessionHash = HashString(query.SessionID)
	}
	events := make([]Event, 0)
	for _, entry := range entries {
		relative := eventsRoot(actor.binding.WorkspaceKey) + "/" + entry.Name
		if err := actor.store.ReadJSONL(relative, func(data []byte) error {
			event, err := decodeStrictEvent(data)
			if err != nil {
				return err
			}
			if !validEvent(event, actor.binding.WorkspaceKey) {
				return storageCorrupt(ErrInvalidInput)
			}
			if event.Sequence <= query.AfterSequence || query.Code != "" && event.Code != query.Code || sessionHash != "" && event.SessionIDHash != sessionHash {
				return nil
			}
			observed, _ := time.Parse(time.RFC3339Nano, event.At)
			if query.From != nil && observed.Before(*query.From) || query.To != nil && observed.After(*query.To) {
				return nil
			}
			events = append(events, event)
			return nil
		}); err != nil {
			return nil, err
		}
	}
	sort.Slice(events, func(i, j int) bool { return events[i].Sequence < events[j].Sequence })
	if len(events) > query.Limit {
		events = events[:query.Limit]
	}
	return events, nil
}

type WorkspaceStatus struct {
	WorkspaceKey          string        `json:"workspaceKey"`
	DisplayName           string        `json:"displayName"`
	State                 string        `json:"state"`
	Enabled               bool          `json:"enabled"`
	InteractiveCompatible bool          `json:"interactiveCompatible"`
	ConnectionGeneration  uint64        `json:"connectionGeneration"`
	Mailbox               MailboxStatus `json:"mailbox"`
	LastObservedAt        string        `json:"lastObservedAt,omitempty"`
}

func (actor *Actor) Status() WorkspaceStatus {
	actor.mu.Lock()
	defer actor.mu.Unlock()
	status := WorkspaceStatus{
		WorkspaceKey: actor.binding.WorkspaceKey, DisplayName: actor.binding.DisplayName,
		Enabled: actor.binding.Enabled, InteractiveCompatible: actor.binding.InteractiveCompatible,
		ConnectionGeneration: actor.binding.ConnectionGeneration, LastObservedAt: actor.health.ObservedAt,
	}
	status.State = actor.health.State
	if status.State == "" {
		status.State = "starting"
	}
	for _, message := range actor.messages {
		if activeState(message.State) {
			if message.Priority == "urgent" {
				status.Mailbox.PriorityPending++
			} else {
				status.Mailbox.Pending++
			}
			if status.Mailbox.OldestPendingSequence == nil || message.Sequence < *status.Mailbox.OldestPendingSequence {
				sequence := message.Sequence
				status.Mailbox.OldestPendingSequence = &sequence
			}
		}
		switch message.State {
		case Delivered:
			status.Mailbox.Delivered++
		case DeadLetter:
			status.Mailbox.DeadLetter++
		}
	}
	status.Mailbox.RoutineBytes = actor.usage.RoutineBytes
	status.Mailbox.PriorityBytes = actor.usage.PriorityBytes
	return status
}

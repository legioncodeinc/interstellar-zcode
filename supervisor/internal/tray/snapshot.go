// Package tray presents bounded supervisor metadata without exposing work content.
package tray

import (
	"strings"
	"time"
	"unicode/utf8"
)

// State is the monochrome status shown by the tray icon.
type State string

const (
	StateStarting State = "starting"
	StateIdle     State = "idle"
	StateHealthy  State = "healthy"
	StateDegraded State = "degraded"
	StatePaused   State = "paused"
	StateOffline  State = "offline"
)

// Readiness is a workspace's native readiness summary.
type Readiness string

const (
	ReadinessUnknown     Readiness = "unknown"
	ReadinessStarting    Readiness = "starting"
	ReadinessIdle        Readiness = "waiting for a crew role"
	ReadinessReady       Readiness = "ready"
	ReadinessRecovering  Readiness = "recovering"
	ReadinessUnavailable Readiness = "unavailable"
)

// Lifecycle is a workspace's lifecycle summary.
type Lifecycle string

const (
	LifecycleUnknown  Lifecycle = "unknown"
	LifecycleStarting Lifecycle = "starting"
	LifecycleRunning  Lifecycle = "running"
	LifecyclePaused   Lifecycle = "paused"
	LifecycleStopped  Lifecycle = "stopped"
)

// Compatibility describes observed Desktop interactive compatibility.
type Compatibility string

const (
	CompatibilityUnknown      Compatibility = "unknown"
	CompatibilityCompatible   Compatibility = "compatible"
	CompatibilityIncompatible Compatibility = "incompatible"
)

const (
	maxWorkspaces = 128
	maxLabelRunes = 80
	maxKeyRunes   = 80
	maxCodeRunes  = 64
	maxCount      = 1_000_000_000
	maxAge        = 365 * 24 * time.Hour
)

// Snapshot is an immutable, metadata-only view of the supervisor. A sender must
// not modify a Snapshot or its Workspaces slice after publishing it.
type Snapshot struct {
	Connected          bool
	Working            bool
	Progress           string
	State              State
	Workspaces         []WorkspaceSnapshot
	ReadySessions      int
	RecoveringSessions int
	PendingMail        int
	PriorityMail       int
	LastErrorCode      string
}

// WorkspaceSnapshot contains no project paths, message text, logs, or model data.
type WorkspaceSnapshot struct {
	Crew                     []Member
	Recent                   []Handoff
	Ready, Recovering, Owned int
	Key                      string
	Label                    string
	State                    State
	Readiness                Readiness
	Lifecycle                Lifecycle
	Compatibility            Compatibility
	PendingMail              int
	PriorityMail             int
	OldestPending            time.Duration
	LastDeliveryResult       string
	LastErrorCode            string
	DeadLetters              int
	Delivered                int
}

type Member struct {
	Role, State string
	Generation  uint64
	Owned       bool
}

type Handoff struct {
	From, To, Age string
}

// Clone returns a deep copy suitable for handing across an immutable boundary.
func (s Snapshot) Clone() Snapshot {
	s.Workspaces = append([]WorkspaceSnapshot(nil), s.Workspaces...)
	for i := range s.Workspaces {
		w := &s.Workspaces[i]
		w.Crew = append([]Member(nil), w.Crew...)
		w.Recent = append([]Handoff(nil), w.Recent...)
	}
	return s
}

func normalizeSnapshot(s Snapshot) Snapshot {
	s = s.Clone()
	s.State = validState(s.State)
	s.ReadySessions = boundedCount(s.ReadySessions)
	s.RecoveringSessions = boundedCount(s.RecoveringSessions)
	s.PendingMail = boundedCount(s.PendingMail)
	s.PriorityMail = boundedCount(s.PriorityMail)
	s.LastErrorCode = boundedCode(s.LastErrorCode)
	for i := range s.Workspaces {
		w := &s.Workspaces[i]
		w.Key = boundedText(w.Key, maxKeyRunes)
		w.Label = boundedText(w.Label, maxLabelRunes)
		if w.Label == "" {
			w.Label = "Unnamed workspace"
		}
		w.State = validState(w.State)
		w.Readiness = validReadiness(w.Readiness)
		w.Lifecycle = validLifecycle(w.Lifecycle)
		w.Compatibility = validCompatibility(w.Compatibility)
		w.PendingMail = boundedCount(w.PendingMail)
		w.PriorityMail = boundedCount(w.PriorityMail)
		w.DeadLetters = boundedCount(w.DeadLetters)
		w.Delivered = boundedCount(w.Delivered)
		w.OldestPending = boundedAge(w.OldestPending)
		w.LastDeliveryResult = boundedCode(w.LastDeliveryResult)
		w.LastErrorCode = boundedCode(w.LastErrorCode)
	}
	return s
}

func validState(s State) State {
	switch s {
	case StateHealthy, StateIdle, StateDegraded, StatePaused, StateOffline:
		return s
	default:
		// Unknown and missing state must never look healthy.
		return StateStarting
	}
}

func validReadiness(r Readiness) Readiness {
	switch r {
	case ReadinessStarting, ReadinessIdle, ReadinessReady, ReadinessRecovering, ReadinessUnavailable:
		return r
	default:
		return ReadinessUnknown
	}
}

func validLifecycle(l Lifecycle) Lifecycle {
	switch l {
	case LifecycleStarting, LifecycleRunning, LifecyclePaused, LifecycleStopped:
		return l
	default:
		return LifecycleUnknown
	}
}

func validCompatibility(c Compatibility) Compatibility {
	switch c {
	case CompatibilityCompatible, CompatibilityIncompatible:
		return c
	default:
		return CompatibilityUnknown
	}
}

func boundedCount(n int) int {
	if n < 0 {
		return 0
	}
	if n > maxCount {
		return maxCount
	}
	return n
}

func boundedAge(d time.Duration) time.Duration {
	if d < 0 {
		return 0
	}
	if d > maxAge {
		return maxAge
	}
	return d
}

func boundedText(s string, limit int) string {
	s = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return ' '
		}
		return r
	}, s)
	s = strings.Join(strings.Fields(s), " ")
	if utf8.RuneCountInString(s) <= limit {
		return s
	}
	r := []rune(s)
	return string(r[:limit])
}

func boundedCode(s string) string {
	s = boundedText(s, maxCodeRunes)
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') ||
			(r >= '0' && r <= '9') || r == '_' || r == '-' || r == '.' {
			continue
		}
		return "invalidErrorCode"
	}
	return s
}

func orbitState(s Snapshot) string {
	if s.State == StatePaused {
		return "paused"
	}
	if !s.Connected || s.State == StateOffline || s.LastErrorCode != "" {
		return "error"
	}
	for _, w := range s.Workspaces {
		if w.DeadLetters > 0 {
			return "error"
		}
		for _, m := range w.Crew {
			if m.State == "error" {
				return "error"
			}
		}
	}
	if s.RecoveringSessions > 0 {
		return "recovering"
	}
	if s.State == StateDegraded {
		return "error"
	}
	if s.Working || s.Progress != "" || s.PendingMail > 0 {
		return "working"
	}
	return "healthy"
}

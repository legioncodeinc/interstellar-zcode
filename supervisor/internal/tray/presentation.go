package tray

import (
	"fmt"
	"time"
)

// Actions contains only the operator actions allowed by the basic tray.
// Implementations should enqueue work and return promptly rather than blocking
// a menu event. CheckConnections must not send a prompt or create a model turn.
type Actions struct {
	RemoveWorkspace  func(string)
	OpenMember       func(workspaceKey, role string, generation uint64)
	BindWorkspace    func()
	StartCrew        func(string)
	TestCrew         func(string)
	ShowSummary      func()
	ShowWorkspace    func(workspaceKey string)
	ShowMailbox      func()
	OpenLogs         func()
	CheckConnections func()
	PauseRecovery    func()
	ResumeRecovery   func()
	Quit             func()
}

// Presentation is a headlessly testable rendering of a Snapshot.
type Presentation struct {
	State                 State
	Tooltip               string
	SummaryTitle          string
	ProjectSummary        string
	SessionSummary        string
	MailSummary           string
	LastError             string
	PauseTitle            string
	PauseTooltip          string
	Workspaces            []WorkspacePresentation
	OmittedWorkspaceCount int
}

// WorkspacePresentation is bounded display text plus the immutable callback key.
type WorkspacePresentation struct {
	Key           string
	Title         string
	Readiness     string
	Lifecycle     string
	Compatibility string
	Mail          string
	OldestPending string
	LastDelivery  string
	LastError     string
}

// Present normalizes and formats a snapshot without using native UI APIs.
func Present(snapshot Snapshot) Presentation {
	s := normalizeSnapshot(snapshot)
	p := Presentation{
		State:          s.State,
		Tooltip:        "Interstellar Supervisor: " + displayState(s.State),
		SummaryTitle:   "Supervisor: " + displayState(s.State),
		SessionSummary: fmt.Sprintf("Sessions: %d ready, %d recovering", s.ReadySessions, s.RecoveringSessions),
		MailSummary:    fmt.Sprintf("Mail: %d pending, %d priority", s.PendingMail, s.PriorityMail),
		LastError:      "Last error: " + displayCode(s.LastErrorCode),
		PauseTitle:     "Pause lifecycle recovery",
		PauseTooltip:   "Stop future lifecycle probes and wakes",
	}
	if s.Progress != "" {
		p.SummaryTitle = boundedText(s.Progress, maxLabelRunes)
	}
	if s.State == StatePaused {
		p.PauseTitle = "Resume lifecycle recovery"
		p.PauseTooltip = "Resume future lifecycle probes and wakes"
	}

	active := 0
	for _, w := range s.Workspaces {
		if w.State != StateOffline {
			active++
		}
	}
	p.ProjectSummary = fmt.Sprintf("Projects: %d active", active)

	shown := len(s.Workspaces)
	if shown > maxWorkspaces {
		shown = maxWorkspaces
		p.OmittedWorkspaceCount = len(s.Workspaces) - shown
	}
	p.Workspaces = make([]WorkspacePresentation, 0, shown)
	for _, w := range s.Workspaces[:shown] {
		delivery := "Last delivery: " + displayCode(w.LastDeliveryResult)
		if w.Delivered > 0 {
			delivery = fmt.Sprintf("Delivered: %d", w.Delivered)
		}
		p.Workspaces = append(p.Workspaces, WorkspacePresentation{
			Key:           w.Key,
			Title:         w.Label + ": " + displayState(w.State),
			Readiness:     "Readiness: " + displayString(string(w.Readiness)),
			Lifecycle:     "Lifecycle: " + displayString(string(w.Lifecycle)),
			Compatibility: "Interactive: " + displayString(string(w.Compatibility)),
			Mail: fmt.Sprintf(
				"Mail: %d pending, %d priority, %d dead letters",
				w.PendingMail,
				w.PriorityMail,
				w.DeadLetters,
			),
			OldestPending: "Oldest pending: " + displayAge(w.OldestPending),
			LastDelivery:  delivery,
			LastError:     "Last error: " + displayCode(w.LastErrorCode),
		})
	}
	return p
}

func displayState(s State) string {
	return displayString(string(s))
}

func displayString(s string) string {
	if s == "" {
		return "Unknown"
	}
	r := []rune(s)
	if r[0] >= 'a' && r[0] <= 'z' {
		r[0] -= 'a' - 'A'
	}
	return string(r)
}

func displayCode(code string) string {
	if code == "" {
		return "none"
	}
	return code
}

func displayAge(age time.Duration) string {
	if age == 0 {
		return "none"
	}
	if age < time.Second {
		return "less than 1s"
	}
	return age.Round(time.Second).String()
}

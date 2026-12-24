//go:build darwin

package tray

import (
	"fmt"
	"sync"

	"github.com/getlantern/systray"
)

// Run blocks while presenting immutable snapshots. Returning from Run does not
// stop Desktop sessions or delete supervisor state. Snapshot senders must close
// the channel only after their final update; a nil channel disables updates.
func Run(snapshots <-chan Snapshot, actions Actions) error {
	m := &nativeMenu{
		snapshots:      snapshots,
		actions:        actions,
		done:           make(chan struct{}),
		state:          StateStarting,
		workspaceMenus: make(map[string]*workspaceMenu),
	}
	systray.Run(m.ready, m.stop)
	return nil
}

type nativeMenu struct {
	snapshots <-chan Snapshot
	actions   Actions
	done      chan struct{}
	stopOnce  sync.Once

	stateMu sync.RWMutex
	state   State

	summary    *systray.MenuItem
	projects   *systray.MenuItem
	sessions   *systray.MenuItem
	mail       *systray.MenuItem
	lastError  *systray.MenuItem
	workspaces *systray.MenuItem
	omitted    *systray.MenuItem
	pause      *systray.MenuItem
	quit       *systray.MenuItem

	workspaceMenus map[string]*workspaceMenu
}

type workspaceMenu struct {
	root          *systray.MenuItem
	readiness     *systray.MenuItem
	lifecycle     *systray.MenuItem
	compatibility *systray.MenuItem
	mail          *systray.MenuItem
	oldestPending *systray.MenuItem
	lastDelivery  *systray.MenuItem
}

func (m *nativeMenu) ready() {
	m.summary = systray.AddMenuItem("Supervisor: Starting", "Open supervisor summary")
	m.projects = disabledItem("Projects: 0 active")
	m.sessions = disabledItem("Sessions: 0 ready, 0 recovering")
	m.mail = disabledItem("Mail: 0 pending, 0 priority")
	m.lastError = disabledItem("Last error: none")
	systray.AddSeparator()

	bind := systray.AddMenuItem("Bind Workspace…", "Verify a ZCode project and model")
	go m.dispatch(bind.ClickedCh, m.actions.BindWorkspace)
	m.workspaces = systray.AddMenuItem("Workspaces", "Bounded workspace metadata and status actions")
	m.omitted = m.workspaces.AddSubMenuItem("", "Workspaces beyond the bounded display limit")
	m.omitted.Disable()
	m.omitted.Hide()
	systray.AddSeparator()

	mailbox := systray.AddMenuItem("Mailbox status...", "Open metadata-only mailbox status")
	logs := systray.AddMenuItem("Logs...", "Open the supervisor logs folder")
	check := systray.AddMenuItem("Check connections", "Run safe capability, metadata, and recovery checks; never sends a prompt")
	m.pause = systray.AddMenuItem("Pause lifecycle recovery", "Stop future lifecycle probes and wakes")
	systray.AddSeparator()
	m.quit = systray.AddMenuItem("Quit supervisor", "Stop the supervisor without ending Desktop sessions")

	m.apply(Present(Snapshot{State: StateStarting}))
	go m.consume()
	go m.dispatch(m.summary.ClickedCh, m.actions.ShowSummary)
	go m.dispatch(mailbox.ClickedCh, m.actions.ShowMailbox)
	go m.dispatch(logs.ClickedCh, m.actions.OpenLogs)
	go m.dispatch(check.ClickedCh, m.actions.CheckConnections)
	go m.dispatch(m.pause.ClickedCh, m.pauseOrResume)
	go m.dispatch(m.quit.ClickedCh, m.quitSupervisor)
}

func disabledItem(title string) *systray.MenuItem {
	item := systray.AddMenuItem(title, "")
	item.Disable()
	return item
}

func disabledSubItem(parent *systray.MenuItem, title string) *systray.MenuItem {
	item := parent.AddSubMenuItem(title, "")
	item.Disable()
	return item
}

func (m *nativeMenu) consume() {
	snapshots := m.snapshots
	for {
		select {
		case <-m.done:
			return
		case snapshot, ok := <-snapshots:
			if !ok {
				snapshots = nil
				continue
			}
			m.apply(Present(snapshot.Clone()))
		}
	}
}

func (m *nativeMenu) apply(p Presentation) {
	systray.SetTemplateIcon(iconPNG(p.State), iconPNG(p.State))
	m.summary.SetTitle(p.SummaryTitle)
	m.projects.SetTitle(p.ProjectSummary)
	m.sessions.SetTitle(p.SessionSummary)
	m.mail.SetTitle(p.MailSummary)
	m.lastError.SetTitle(p.LastError)
	m.pause.SetTitle(p.PauseTitle)
	m.pause.SetTooltip(p.PauseTooltip)
	systray.SetTooltip(p.Tooltip)

	m.stateMu.Lock()
	m.state = p.State
	m.stateMu.Unlock()

	if p.OmittedWorkspaceCount > 0 {
		m.omitted.SetTitle(fmt.Sprintf("%d workspaces not shown", p.OmittedWorkspaceCount))
		m.omitted.Show()
	} else {
		m.omitted.Hide()
	}

	visible := make(map[string]struct{}, len(p.Workspaces))
	for _, workspace := range p.Workspaces {
		visible[workspace.Key] = struct{}{}
		m.applyWorkspace(workspace)
	}
	for key, workspace := range m.workspaceMenus {
		if _, ok := visible[key]; !ok {
			workspace.root.Hide()
		}
	}
}

func (m *nativeMenu) applyWorkspace(w WorkspacePresentation) {
	workspace, ok := m.workspaceMenus[w.Key]
	if !ok {
		root := m.workspaces.AddSubMenuItem(w.Title, "Workspace metadata")
		open := root.AddSubMenuItem("Workspace status...", "Open metadata-only workspace status")
		workspace = &workspaceMenu{
			root:          root,
			readiness:     disabledSubItem(root, w.Readiness),
			lifecycle:     disabledSubItem(root, w.Lifecycle),
			compatibility: disabledSubItem(root, w.Compatibility),
			mail:          disabledSubItem(root, w.Mail),
			oldestPending: disabledSubItem(root, w.OldestPending),
			lastDelivery:  disabledSubItem(root, w.LastDelivery),
		}
		m.workspaceMenus[w.Key] = workspace
		key := w.Key
		start := root.AddSubMenuItem("Start Crew…", "Start the missing roles in the ten-person crew")
		go m.dispatch(start.ClickedCh, func() {
			if m.actions.StartCrew != nil {
				m.actions.StartCrew(key)
			}
		})
		test := root.AddSubMenuItem("Test Crew…", "Verify each signed role with ten model replies")
		go m.dispatch(test.ClickedCh, func() {
			if m.actions.TestCrew != nil {
				m.actions.TestCrew(key)
			}
		})
		go m.dispatch(open.ClickedCh, func() {
			if m.actions.ShowWorkspace != nil {
				m.actions.ShowWorkspace(key)
			}
		})
	}
	workspace.root.SetTitle(w.Title)
	workspace.root.Show()
	workspace.readiness.SetTitle(w.Readiness)
	workspace.lifecycle.SetTitle(w.Lifecycle)
	workspace.compatibility.SetTitle(w.Compatibility)
	workspace.mail.SetTitle(w.Mail)
	workspace.oldestPending.SetTitle(w.OldestPending)
	workspace.lastDelivery.SetTitle(w.LastDelivery)
}

func (m *nativeMenu) dispatch(clicks <-chan struct{}, action func()) {
	if action == nil {
		return
	}
	for {
		select {
		case <-m.done:
			return
		case <-clicks:
			action()
		}
	}
}

func (m *nativeMenu) pauseOrResume() {
	m.stateMu.RLock()
	paused := m.state == StatePaused
	m.stateMu.RUnlock()
	if paused {
		if m.actions.ResumeRecovery != nil {
			m.actions.ResumeRecovery()
		}
		return
	}
	if m.actions.PauseRecovery != nil {
		m.actions.PauseRecovery()
	}
}

func (m *nativeMenu) quitSupervisor() {
	m.quit.Disable()
	if m.actions.Quit != nil {
		m.actions.Quit()
	}
	systray.Quit()
}

func (m *nativeMenu) stop() {
	m.stopOnce.Do(func() {
		close(m.done)
	})
}

//go:build darwin

package tray

/*
#include <stdlib.h>
void ISRun(void);
void ISUpdate(const char *);
void ISQuit(void);
*/
import "C"

import (
	"encoding/json"
	"runtime"
	"sync"
	"unsafe"
)

// AppKit must run on the initial OS thread.
func init() { runtime.LockOSThread() }

var handlers struct {
	sync.RWMutex
	Actions
}

// Run keeps blocking actions, including modal confirmations, off the main
// event loop. Only bounded presentation data is sent across the native bridge.
func Run(snapshots <-chan Snapshot, actions Actions) error {
	handlers.Lock()
	handlers.Actions = actions
	handlers.Unlock()
	done := make(chan struct{})
	defer close(done)
	go func() {
		for {
			select {
			case <-done:
				return
			case snapshot, ok := <-snapshots:
				if !ok {
					return
				}
				data, err := panelData(snapshot)
				if err != nil {
					continue
				}
				raw := C.CString(string(data))
				C.ISUpdate(raw)
				C.free(unsafe.Pointer(raw))
			}
		}
	}()
	C.ISRun()
	handlers.Lock()
	handlers.Actions = Actions{}
	handlers.Unlock()
	return nil
}

func Quit() { C.ISQuit() }

//export ISAction
func ISAction(action, key, role *C.char, generation C.ulonglong) {
	handlers.RLock()
	a := handlers.Actions
	handlers.RUnlock()
	op, workspace, member := C.GoString(action), C.GoString(key), C.GoString(role)
	switch op {
	case "open":
		if a.OpenMember != nil && workspace != "" && member != "" && generation > 0 {
			go a.OpenMember(workspace, member, uint64(generation))
		}
	case "start", "test", "workspace", "remove":
		f := map[string]func(string){"start": a.StartCrew, "test": a.TestCrew, "workspace": a.ShowWorkspace, "remove": a.RemoveWorkspace}[op]
		if f != nil && workspace != "" {
			go f(workspace)
		}
	default:
		f := map[string]func(){"bind": a.BindWorkspace, "pause": a.PauseRecovery, "resume": a.ResumeRecovery, "logs": a.OpenLogs, "summary": a.ShowSummary, "mail": a.ShowMailbox, "check": a.CheckConnections, "quit": a.Quit}[op]
		if f != nil {
			go f()
		}
	}
}

func panelData(snapshot Snapshot) ([]byte, error) {
	s := normalizeSnapshot(snapshot)
	if len(s.Workspaces) > maxWorkspaces {
		s.Workspaces = s.Workspaces[:maxWorkspaces]
	}
	s.Progress = boundedText(s.Progress, maxLabelRunes)
	return json.Marshal(struct {
		Snapshot
		Glyph string
	}{s, orbitState(s)})
}

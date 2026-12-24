package tray

import "testing"

func TestOrbitPrioritiesAndPanelCopy(t *testing.T) {
	s := Snapshot{State: StateHealthy, Connected: true, Workspaces: []WorkspaceSnapshot{{Crew: []Member{{Role: "TARS", State: "ready"}}, Recent: []Handoff{{From: "KIPP", To: "CASE", Age: "Just now"}}}}}
	copy := s.Clone()
	check := func(want string) {
		t.Helper()
		if got := orbitState(s); got != want {
			t.Fatalf("mode %q, expected %q", got, want)
		}
	}
	check("healthy")
	s.Working = true
	check("working")
	s.RecoveringSessions = 1
	check("recovering")
	s.Workspaces[0].Crew[0].State = "error"
	s.Workspaces[0].Recent[0].To = "MOON"
	check("error")
	s.State = StatePaused
	check("paused")
	if copy.Workspaces[0].Recent[0].To != "CASE" || copy.Workspaces[0].Crew[0].State != "ready" {
		t.Fatal("panel shares mutable data")
	}
	s = copy
	s.Connected = false
	check("error")
}

package cully

import (
	"sync"
	"sync/atomic"
	"testing"
)

// A setting changed while a save is in flight must leave the agent unsaved.
func TestEditDuringSaveLeavesAgentUnsynced(t *testing.T) {
	m, repo, _ := uiTestManager(t, uiWriteScript(t, fakeClaude), "tok-aaa1")
	savedCall, savedConn := uiCullyToolCall, uiCullyMCPConnected
	t.Cleanup(func() { uiCullyToolCall, uiCullyMCPConnected = savedCall, savedConn })
	uiCullyMCPConnected = func(*uiManager) bool { return true }
	in := uiIdentityInputFor(repo)
	a, _ := m.identityCreate(in)
	edited := false
	uiCullyToolCall = func(*uiManager, string, string, string) error {
		if !edited {
			edited = true
			upd := in
			upd.Mode = "plan" // a setting that is not name, role or instructions
			if _, err := m.identityUpdate(a.ID, upd); err != nil {
				t.Error(err)
			}
		}
		return nil
	}
	m.syncAgents()
	if l := m.identityList(); l[0].Synced {
		t.Fatalf("the agent is marked saved although its mode changed during the save: %+v", l[0])
	}
}

// Approving twice (a double click) must not make an unchanged agent unsaved again.
func TestApprovingAnApprovedAgentChangesNothing(t *testing.T) {
	m, repo, _ := uiTestManager(t, uiWriteScript(t, fakeClaude), "tok-aaa1")
	savedCall, savedConn := uiCullyToolCall, uiCullyMCPConnected
	t.Cleanup(func() { uiCullyToolCall, uiCullyMCPConnected = savedCall, savedConn })
	uiCullyToolCall = func(*uiManager, string, string, string) error { return nil }
	uiCullyMCPConnected = func(*uiManager) bool { return true }
	a, _ := m.identityCreate(uiIdentityInputFor(repo))
	m.syncAgents()
	if _, err := m.identityApprove(a.ID); err != nil {
		t.Fatal(err)
	}
	if l := m.identityList(); !l[0].Synced {
		t.Fatal("approving an already approved agent marked it unsaved")
	}
}

// Two simultaneous run requests (a double click) must start one run.
func TestSimultaneousRunRequestsStartOneRun(t *testing.T) {
	m, repo, _ := uiTestManager(t, uiWriteScript(t, fakeClaude), "tok-aaa1")
	a, _ := m.identityCreate(uiIdentityInputFor(repo))
	var ok int32
	var wg sync.WaitGroup
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := m.identityRun(a.ID); err == nil {
				atomic.AddInt32(&ok, 1)
			}
		}()
	}
	wg.Wait()
	if ok != 1 {
		t.Fatalf("%d runs started from simultaneous requests", ok)
	}
	m.bg.Wait()
}

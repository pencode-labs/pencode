package workbench

import (
	"strings"
	"testing"

	"github.com/pencode-labs/pencode/extensions"
	"github.com/pencode-labs/pencode/peb"
)

func TestExtensionCloseFinishesAfterReplyAndDisconnect(t *testing.T) {
	replies := make(chan extensions.ActionResult, 1)
	disconnected := make(chan extensions.ActionResult)
	one := &extensions.ActionSession{Results: replies}
	two := &extensions.ActionSession{Results: disconnected}
	m := &workspaceModel{session: &Session{updates: &pencodeUpdates{requested: true}}}
	m.actions.sessions = map[string]*extensions.ActionSession{"busy": one, "disconnecting": two}
	m.actions.closeToken = 7
	m.closing = pencodeCloseRequest{action: pencodeCloseWindow, lifecyclePending: map[*extensions.ActionSession]bool{one: true, two: true}}
	reply := &peb.LifecycleReply{Message: "Still running"}
	replies <- extensions.ActionResult{Token: 6, Lifecycle: reply}
	m.pollActions()
	if len(m.closing.lifecyclePending) != 2 {
		t.Fatal("stale reply resolved current request")
	}
	replies <- extensions.ActionResult{Token: 7, Lifecycle: reply}
	m.pollActions()
	if len(m.closing.lifecyclePending) != 1 || m.closing.needsFocus || m.closing.message != "" {
		t.Fatal("pending close prompted for background work")
	}
	close(disconnected)
	m.pollActions()
	if m.closing.action != pencodeCloseNone || !m.session.updates.approved {
		t.Fatal("window closure did not finish automatically")
	}
}

func TestExtensionClosePromptsForEditsMadeBeforeReply(t *testing.T) {
	for _, action := range []pencodeCloseAction{pencodeCloseWindow, pencodeCloseProject} {
		file := &openFile{Path: "edited.go"}
		p := &pencodeProject{Path: "/project", Name: "project", Tabs: []string{file.Path}, Files: map[string]*openFile{file.Path: file}}
		m := &workspaceModel{projects: []*pencodeProject{p}}
		replies := make(chan extensions.ActionResult, 1)
		session := &extensions.ActionSession{Results: replies}
		m.actions.sessions = map[string]*extensions.ActionSession{"busy": session}
		m.actions.closeToken = 1
		m.closing = pencodeCloseRequest{action: action, lifecyclePending: map[*extensions.ActionSession]bool{session: true}}
		if action == pencodeCloseProject {
			m.closing.project = p
		}
		file.Dirty = true
		replies <- extensions.ActionResult{Token: 1, Lifecycle: &peb.LifecycleReply{Message: "Still running"}}
		m.pollActions()
		if len(m.closing.targets) != 1 || m.closing.targets[0].file != file || !strings.Contains(m.closing.message, file.Path) {
			t.Fatalf("close %d skipped unsaved edits: %+v", action, m.closing)
		}
		m.clearCloseRequest()
		if len(m.projects) != 1 || !file.Dirty {
			t.Fatal("cancelling the save prompt lost the edit")
		}
	}
}

func TestExtensionCloseSkipsUnavailableSession(t *testing.T) {
	m := &workspaceModel{}
	m.actions.sessions = map[string]*extensions.ActionSession{"unavailable": {}}
	if !m.requestWindowClose() {
		t.Fatal("unavailable extension blocked window closure")
	}
}

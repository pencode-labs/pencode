package workbench

import (
	"github.com/pencode-labs/pencode/extensions"
	"github.com/pencode-labs/pencode/peb"
)

func (m *workspaceModel) beginExtensionClose(action pencodeCloseAction, project *pencodeProject, path string) bool {
	if action < pencodeCloseProject {
		return false
	}
	m.actions.closeToken++
	r := &m.closing
	event := peb.LifecycleEvent{Kind: peb.WindowClosing}
	if project != nil {
		event.Kind, event.ProjectPath = peb.ProjectClosing, project.Path
	}
	for p, group := range m.actionGroups {
		if project != nil && p != project {
			continue
		}
		for _, session := range group.sessions {
			if session == nil || !session.SubmitLifecycle(event, m.actions.closeToken) {
				continue
			}
			if r.lifecyclePending == nil {
				r.lifecyclePending = make(map[*extensions.ActionSession]bool)
			}
			r.lifecyclePending[session] = true
		}
	}
	if len(r.lifecyclePending) == 0 {
		return false
	}
	r.action, r.project, r.path = action, project, path
	return true
}

func (m *workspaceModel) notifyProjectClosed(project *pencodeProject) {
	for _, session := range m.projectActions(project).sessions {
		if session != nil {
			session.SubmitLifecycle(peb.LifecycleEvent{Kind: peb.ProjectClosed, ProjectPath: project.Path}, 0)
		}
	}
}

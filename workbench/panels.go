package workbench

import (
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/onix-engine/onix/html/markup"
	"github.com/onix-engine/onix/module"
	htmlui "github.com/onix-engine/onix/ui/html"
	"github.com/pencode-labs/pencode/lsp"
	"github.com/pencode-labs/pencode/output"
)

type pencodePanel uint8

const (
	pencodePanelClosed pencodePanel = iota
	pencodePanelProblems
	pencodePanelOutput
	pencodePanelSourceControl
	pencodePanelTerminal
	pencodePanelExtension
	pencodePanelPorts
	pencodePanelDebug
)

type pencodeDiagnosticKey struct {
	session *pencodeLanguageSession
	uri     lsp.URI
}

type pencodeProblemFile struct{ root, path string }

type pencodeProblem struct {
	session  *pencodeLanguageSession
	path     string
	label    string
	location lsp.Location
	severity int
}

var pencodeProblemSeverities = [...]struct {
	icon  pencodeIconKey
	label string
}{
	{pencodeIconKey{"icons/info.svg", "problemsInfoIcon.foreground"}, "信息"},
	{pencodeIconKey{"icons/error.svg", "problemsErrorIcon.foreground"}, "错误"},
	{pencodeIconKey{"icons/warning.svg", "problemsWarningIcon.foreground"}, "警告"},
	{pencodeIconKey{"icons/info.svg", "problemsInfoIcon.foreground"}, "信息"},
	{pencodeIconKey{"icons/lightbulb.svg", "editorHint.foreground"}, "提示"},
}

type pencodeProblemProps struct {
	Model   *workspaceModel
	Theme   *pencodeTheme
	Problem pencodeProblem
}

type pencodeProblemGroup struct {
	uri         lsp.URI
	path, count string
	start, end  int
	expanded    bool
	hasErrors   bool
	revision    uint64
}

type pencodeProblemGroupProps struct {
	Model *workspaceModel
	Theme *pencodeTheme
	Icons *pencodeFileIcons
	Group pencodeProblemGroup
}

type pencodeProblemGroupState struct {
	rendered pencodeProblemGroupProps
}

type pencodeBottomPanel struct {
	problemGroupByURI                map[lsp.URI]*pencodeProblemGroup
	cachedSource                     *output.Channel
	source                           *output.Channel
	diagnostics                      map[pencodeDiagnosticKey][]lsp.Diagnostic
	errorFiles                       map[pencodeProblemFile]bool
	filter, cachedFilter, outputText string
	lastStatus                       string
	count                            string
	heightStyle                      string
	problems                         []pencodeProblem
	problemGroups                    []*pencodeProblemGroup
	channels, windowChannels         []*output.Channel
	options                          []htmlui.VNode
	logs                             outputView
	storeRevision                    uint64
	problemRevision                  uint64
	diagnosticRevision               uint64
	problemsDirty                    bool
	problemGroupsInitialized         bool
	active                           pencodePanel
}

func (model *workspaceModel) outputStore() *output.Store {
	return model.projectOutput(model.activeProjectState())
}
func (model *workspaceModel) projectOutput(project *pencodeProject) *output.Store {
	if project != nil {
		if project.output == nil {
			project.output = &output.Store{}
			project.output.SetWake(model.backgroundWake())
		}
		return project.output
	}

	if model.output == nil {
		model.output = &output.Store{}
	}
	return model.output
}

func (model *workspaceModel) logOutput(source, message string) {
	model.logProjectOutput(model.activeProjectState(), source, message)
}
func (model *workspaceModel) logProjectOutput(project *pencodeProject, source, message string) {
	if message == "" {
		return
	}
	c := model.projectOutput(project).Channel(source)
	_, _ = c.Write([]byte(message + "\n"))
}

func (model *workspaceModel) captureOutputStatus() {
	if model.bottom.lastStatus == model.status {
		return
	}
	model.bottom.lastStatus = model.status
	model.logOutput("pencode", model.status)
}

func (model *workspaceModel) pollOutput() bool {
	model.captureOutputStatus()
	var revision uint64
	if model.output != nil {
		revision = model.output.Revision()
	}
	if p := model.activeProjectState(); p != nil && p.output != nil {
		revision += p.output.Revision()
	}
	if model.bottom.storeRevision == revision {
		return false
	}
	model.bottom.storeRevision = revision
	return model.bottom.active == pencodePanelOutput
}

func languageMessageLevel(level int) output.Level {
	switch level {
	case 1:
		return output.Error
	case 2:
		return output.Warn
	case 4, 5:
		return output.Debug
	default:
		return output.Info
	}
}

func (model *workspaceModel) setProblems(session *pencodeLanguageSession, uri lsp.URI, items []lsp.Diagnostic) bool {
	p := &model.bottom
	key := pencodeDiagnosticKey{session, uri}
	previous := p.diagnostics[key]
	if len(items) == 0 {
		if len(previous) == 0 {
			return false
		}
		delete(p.diagnostics, key)
	} else {
		if p.diagnostics == nil {
			p.diagnostics = make(map[pencodeDiagnosticKey][]lsp.Diagnostic)
		}
		p.diagnostics[key] = items
	}
	if !slices.EqualFunc(previous, items, equalProblemDiagnostic) {
		p.problemsDirty = true
	} else if slices.EqualFunc(previous, items, func(a, b lsp.Diagnostic) bool {
		return slices.Contains(a.Tags, lsp.DiagnosticTagUnnecessary) == slices.Contains(b.Tags, lsp.DiagnosticTagUnnecessary)
	}) {
		return false
	}
	p.diagnosticRevision++
	return true
}

func equalProblemDiagnostic(a, b lsp.Diagnostic) bool {
	return a.Range == b.Range && a.Severity == b.Severity && a.Source == b.Source && a.Message == b.Message
}

func (model *workspaceModel) clearSessionProblems(session *pencodeLanguageSession) {
	for key := range model.bottom.diagnostics {
		if key.session == session {
			delete(model.bottom.diagnostics, key)
			model.bottom.diagnosticRevision++
			model.bottom.problemsDirty = true
		}
	}
}

// Rebuild only on a diagnostic change; counting and row preparation share a pass.
func (model *workspaceModel) syncProblems() {
	p := &model.bottom
	if !p.problemsDirty {
		if p.count == "" {
			p.count = "0"
		}
		return
	}
	clear(p.problems)
	clear(p.errorFiles)
	p.problems = p.problems[:0]
	for key, items := range p.diagnostics {
		if model.projectPath != "" && key.session.key.root != model.projectPath {
			continue
		}
		path := string(key.uri)
		if absolute, err := key.uri.Path(); err == nil {
			path = absolute
			if relative, err := filepath.Rel(key.session.key.root, absolute); err == nil {
				path = filepath.ToSlash(relative)
			}
		}
		for _, item := range items {
			severity := item.Severity
			if severity == 1 {
				if p.errorFiles == nil {
					p.errorFiles = make(map[pencodeProblemFile]bool)
				}
				p.errorFiles[pencodeProblemFile{key.session.key.root, path}] = true
			}
			if severity < 0 || severity >= len(pencodeProblemSeverities) {
				severity = 0
			}
			source := item.Source
			if source == "" && key.session.server != nil {
				source = key.session.server.Label
			}
			label := fmt.Sprintf("%d:%d · %s · %s", item.Range.Start.Line+1, item.Range.Start.Character+1, item.Message, source)
			p.problems = append(p.problems, pencodeProblem{session: key.session, location: lsp.Location{URI: key.uri, Range: item.Range}, path: path, label: label, severity: severity})
		}
	}
	slices.SortFunc(p.problems, func(a, b pencodeProblem) int {
		if c := strings.Compare(string(a.location.URI), string(b.location.URI)); c != 0 {
			return c
		}
		if c := a.location.Range.Start.Line - b.location.Range.Start.Line; c != 0 {
			return c
		}
		if c := a.location.Range.Start.Character - b.location.Range.Start.Character; c != 0 {
			return c
		}
		return strings.Compare(a.label, b.label)
	})
	p.problemRevision++
	clear(p.problemGroups)
	p.problemGroups = p.problemGroups[:0]
	for start := 0; start < len(p.problems); {
		problem := p.problems[start]
		hasErrors := problem.severity == 1
		end := start + 1
		for end < len(p.problems) && p.problems[end].location.URI == problem.location.URI {
			hasErrors = hasErrors || p.problems[end].severity == 1
			end++
		}
		group := p.problemGroupByURI[problem.location.URI]
		if group == nil {
			if p.problemGroupByURI == nil {
				p.problemGroupByURI = make(map[lsp.URI]*pencodeProblemGroup)
			}
			group = &pencodeProblemGroup{uri: problem.location.URI}
			p.problemGroupByURI[group.uri] = group
		}
		group.path, group.count = problem.path, strconv.Itoa(end-start)
		group.start, group.end, group.revision = start, end, p.problemRevision
		group.hasErrors = hasErrors
		p.problemGroups = append(p.problemGroups, group)
		start = end
	}
	for uri, group := range p.problemGroupByURI {
		if group.revision != p.problemRevision {
			delete(p.problemGroupByURI, uri)
		}
	}
	p.count = strconv.Itoa(len(p.problems))
	if len(p.problemGroups) == 0 {
		p.problemGroupsInitialized = false
	}
	p.problemsDirty = false
}

func (model *workspaceModel) fileHasErrors(project *pencodeProject, path string) bool {
	root := model.projectPath
	if project != nil {
		root = project.Path
	}
	return model.bottom.errorFiles[pencodeProblemFile{root, path}]
}

func newProblemGroupDefinition(content *module.Content) (*htmlui.Definition[pencodeProblemGroupProps, pencodeProblemGroupState], error) {
	problemDefinition, err := newProblemDefinition(content)
	if err != nil {
		return nil, err
	}
	template, err := htmlui.BuildTemplate(func(b *markup.Builder) {
		b.Open("div", "class", "pencode-problem-group", "role", "listitem")
		b.Open("button", "data-ref", "toggle", "type", "button", "class", "pencode-problem-row pencode-problem-group-toggle")
		b.Element("img", "data-ref", "arrow", "class", "pencode-problem-group-arrow", "alt", "")
		b.Element("img", "data-ref", "icon", "class", "pencode-problem-file-icon", "alt", "")
		b.Element("span", "data-ref", "path")
		b.Element("span", "data-ref", "count", "class", "pencode-problem-count")
		b.End()
		b.Element("div", "data-ref", "items", "class", "pencode-problem-group-items", "role", "list")
		b.End()
	})
	if err != nil {
		return nil, err
	}
	return content.Define[pencodeProblemGroupProps, pencodeProblemGroupState](
		template, "",
		module.ContentBehavior[pencodeProblemGroupProps, pencodeProblemGroupState]{
			Render: func(c module.ContentRenderContext[pencodeProblemGroupProps, pencodeProblemGroupState], view *htmlui.View) {
				// Navigation can redraw the workbench without changing this file's problems.
				if c.State.rendered == *c.Props {
					view.PatchBindings()
					return
				}
				c.State.rendered = *c.Props
				model, group := c.Props.Model, c.Props.Group
				view.Text("path", group.path)
				class := ""
				if group.hasErrors {
					class = "pencode-error-name"
				}
				view.Attr("path", "class", class)
				view.Text("count", group.count)
				source := model.fileIcons.source(filepath.Base(group.path), false)
				if source == "" {
					source = "icons/file-text.svg"
				}
				view.Attr("icon", "src", model.themedIcon(source, "icon.foreground"))
				arrow := "icons/chevron-right.svg"
				if group.expanded {
					arrow = "icons/chevron-down.svg"
				}
				view.Attr("arrow", "src", model.themedIcon(arrow, "icon.foreground"))
				view.Attr("toggle", "aria-expanded", boolAttribute(group.expanded))
				view.Attr("items", "aria-label", group.path)
				view.Event("toggle", htmlui.EventClick)
				setPanelVisible(view, "items", group.expanded)
				if group.expanded {
					for i := group.start; i < group.end; i++ {
						view.AppendComponentChild("items", uint64(i-group.start+1), problemDefinition, pencodeProblemProps{Model: model, Theme: c.Props.Theme, Problem: model.bottom.problems[i]}, struct{}{})
					}
				}
			},
			HandleEvent: handleProblemGroupEvent,
		})
}

func handleProblemGroupEvent(c *module.ContentEventContext[pencodeProblemGroupProps, pencodeProblemGroupState]) {
	if c.Ref != "toggle" {
		return
	}
	model := c.Props.Model
	if group := model.bottom.problemGroupByURI[c.Props.Group.uri]; group != nil {
		group.expanded = !group.expanded
		markPencodeRootDirtyByModel(c.World, model)
	}
}

func newProblemDefinition(content *module.Content) (*htmlui.Definition[pencodeProblemProps, struct{}], error) {
	template, err := htmlui.BuildTemplate(func(b *markup.Builder) {
		b.Open("div", "class", "pencode-problem-item", "role", "listitem")
		b.Open("button", "data-ref", "problem", "type", "button", "class", "pencode-problem-row")
		b.Element("img", "data-ref", "severity", "class", "pencode-problem-severity-icon")
		b.Element("span", "data-ref", "label")
		b.End()
		b.End()
	})
	if err != nil {
		return nil, err
	}
	return content.Define[pencodeProblemProps, struct{}](
		template, "",
		module.ContentBehavior[pencodeProblemProps, struct{}]{
			Render: func(c module.ContentRenderContext[pencodeProblemProps, struct{}], view *htmlui.View) {
				severity := pencodeProblemSeverities[c.Props.Problem.severity]
				view.Attr("severity", "src", c.Props.Model.themedIcon(severity.icon.source, severity.icon.foreground))
				view.Attr("severity", "alt", severity.label)
				view.Text("label", c.Props.Problem.label)
				view.Event("problem", htmlui.EventClick)
			},
			HandleEvent: handleProblemEvent,
		})
}

func handleProblemEvent(c *module.ContentEventContext[pencodeProblemProps, struct{}]) {
	if c.Ref != "problem" {
		return
	}
	model, problem := c.Props.Model, c.Props.Problem
	if model.languages == nil {
		return
	}
	model.languages.panel.session = problem.session
	model.navigateLanguageLocation(c.World, problem.location, nil)
	markPencodeRootDirtyByModel(c.World, model)
}

func (model *workspaceModel) renderBottomPanel(view *htmlui.View, definition *htmlui.Definition[pencodeProblemGroupProps, pencodeProblemGroupState]) {
	model.captureOutputStatus()
	model.renderTerminal(view)
	model.syncProblems()
	p := &model.bottom
	setPanelVisible(view, "status-problem-count", p.count != "" && p.count != "0")
	view.Text("status-problem-count", p.count)
	for _, ref := range [...]string{"status-problems", "status-output", "panel-close", "output-clear", "output-errors", "output-warnings", "output-wrap", "output-raw"} {
		view.Event(ref, htmlui.EventClick)
	}
	view.Event("output-source", htmlui.EventChange)
	view.Event("output-filter", htmlui.EventInput)
	problems, out, source := p.active == pencodePanelProblems, p.active == pencodePanelOutput, p.active == pencodePanelSourceControl
	if problems || out {
		view.Attr("bottom-panel", "class", "pencode-bottom-panel pencode-titled-panel")
	}
	view.Attr("status-problems", "aria-expanded", boolAttribute(problems))
	view.Attr("status-output", "aria-expanded", boolAttribute(out))
	setPanelVisible(view, "bottom-panel", p.active != pencodePanelClosed)
	setPanelVisible(view, "panel-resize", !model.drawer.narrow && p.active != pencodePanelClosed)
	setPanelVisible(view, "problems-pane", problems)
	setPanelVisible(view, "problems-title", problems)
	setPanelVisible(view, "output-pane", out)
	setPanelVisible(view, "output-tools", out)
	setPanelVisible(view, "source-pane", source)
	setPanelVisible(view, "panel-toolbar", !source)
	setPanelVisible(view, "problems-empty", len(p.problems) == 0)
	if problems {
		if !p.problemGroupsInitialized && len(p.problemGroups) > 0 {
			p.problemGroups[0].expanded = true
			p.problemGroupsInitialized = true
		}
		for _, group := range p.problemGroups {
			view.AppendComponentChild("problem-list", componentKey(string(group.uri)), definition, pencodeProblemGroupProps{Model: model, Theme: model.workbenchTheme, Icons: model.fileIcons, Group: *group}, pencodeProblemGroupState{})
		}
	}
	if out {
		model.syncOutput()
		view.Keyed("output-source", p.options)
		view.Attr("output-filter", "value", p.filter)
		model.renderOutput(view)
	} else {
		p.logs.bind = true
	}
}

func setPanelVisible(view *htmlui.View, ref string, visible bool) {
	if visible {
		view.RemoveAttr(ref, "hidden")
	} else {
		view.Attr(ref, "hidden", "")
	}
}

func (model *workspaceModel) syncOutputChannels() {
	p := &model.bottom
	store := model.outputStore()
	store.Channel("pencode")
	p.channels = store.Channels(p.channels)
	if model.output != nil && model.output != store {
		p.windowChannels = model.output.Channels(p.windowChannels)
		for _, channel := range p.windowChannels {
			if !slices.ContainsFunc(p.channels, func(c *output.Channel) bool { return c.Name == channel.Name }) {
				p.channels = append(p.channels, channel)
			}
		}
	}
}

func (model *workspaceModel) syncOutput() {
	p := &model.bottom
	model.syncOutputChannels()
	if p.source == nil {
		p.source = model.outputStore().Channel("pencode")
	}
	if len(p.options) != len(p.channels) || p.source != p.cachedSource {
		p.options = p.options[:0]
		for i, c := range p.channels {
			p.options = append(p.options, appearanceOption(uint64(i+1), c.Name, c.Name, c == p.source))
		}
	}
	v := &p.logs
	if p.cachedSource != p.source {
		v.level, v.expanded, v.paused = "", 0, false
	}
	changed := v.stream.Read(p.source)
	reset := p.cachedSource != p.source || p.cachedFilter != p.filter || v.cachedLevel != v.level
	if !changed && !reset {
		return
	}
	p.cachedSource, p.cachedFilter, v.cachedLevel = p.source, p.filter, v.level
	p.outputText = v.filter(p.filter, reset)
}

func (model *workspaceModel) handleBottomPanelEvent(world *module.Content, ref, value string) bool {
	if model.debugEvent(world, ref, value) {
		return true
	}
	if model.portEvent(ref, value) {
		return true
	}
	if model.handleTerminalContextEvent(world, ref) || model.terminalEvent(ref) {
		return true
	}
	if strings.HasPrefix(ref, "panel-find-") {
		if t := model.panelFindTarget(); t != nil {
			switch ref {
			case "panel-find-query":
				t.search(value)
			case "panel-find-next":
				t.find.advance(1)
			case "panel-find-previous":
				t.find.advance(-1)
			case "panel-find-close":
				t.closeFind()
			}
		}
		return true
	}
	p := &model.bottom
	switch ref {
	case "status-problems":
		if p.active == pencodePanelProblems {
			p.active = pencodePanelClosed
		} else {
			model.showLanguageProblems()
		}
	case "status-output":
		if p.active == pencodePanelOutput {
			p.active = pencodePanelClosed
		} else {
			p.active = pencodePanelOutput
		}
	case "panel-close":
		if p.active == pencodePanelExtension && model.actions.ui.panel != nil {
			model.closeExtensionSurface(model.actions.ui.panel, "button", true)
		}
		p.active = pencodePanelClosed
		if world != nil {
			model.editor.restoreFocus = true
		}
	case "output-source":
		for _, c := range p.channels {
			if c.Name == value {
				p.source = c
				p.options = p.options[:0]
				break
			}
		}
	case "output-filter":
		p.filter = value
	case "output-errors", "output-warnings":
		level := output.Error
		if ref == "output-warnings" {
			level = output.Warn
		}
		if p.logs.level == level {
			level = ""
		}
		p.logs.level = level
	case "output-wrap":
		p.logs.noWrap = !p.logs.noWrap
		p.logs.bind, p.logs.tail = true, !p.logs.paused
	case "output-raw":
		p.logs.raw = !p.logs.raw
		p.logs.dirty, p.logs.tail = true, !p.logs.paused
	case "output-clear":
		if p.source != nil {
			p.source.Clear()
		}
	default:
		return false
	}
	return true
}

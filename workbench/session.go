package workbench

import (
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"github.com/onix-engine/onix"
	"github.com/onix-engine/onix/ecs"
	"github.com/onix-engine/onix/input"
	"github.com/onix-engine/onix/module"
	"github.com/onix-engine/onix/scene"
	engineui "github.com/onix-engine/onix/ui"
	"github.com/pencode-labs/pencode/actions"
	"github.com/pencode-labs/pencode/client"
	"github.com/pencode-labs/pencode/connection"
	"github.com/pencode-labs/pencode/extensions"
	"github.com/pencode-labs/pencode/internal/remotelisten"
	"github.com/pencode-labs/pencode/output"
)

// Session keeps the foreground model available while preloaded views own their
// HTML, editor entities and resource readers independently.
type Session struct {
	externalJob       *fileIOJob
	updates           *pencodeUpdates
	quickHistory      *pencodeQuickHistory
	localBackend      *client.Client
	connection        *pencodeConnection
	active            *Mod
	extensions        *extensions.Host
	views             map[*Mod]struct{}
	market            *pencodeMarketplace
	backend           *client.Client
	recentProjects    *RecentProjects
	fonts             map[string]pencodeFont
	settingsWriters   map[*client.Client]*pencodeSettingsWriter
	window            *pencodeWindow
	remoteListeners   *remotelisten.Controller
	focusOtherProject func(*Session, connection.Profile, string) bool
	openWindow        func([]string, connection.Profile) error
	remoteProjects    []string
	externalPaths     []string
	treeDrops         []treeDrop
	stateDirectory    string
	// Actions accepts native registrations before or after the session starts.
	Actions      actions.Registry
	Output       output.Store
	visualHeight float32
}

func (s *Session) SetRemoteListeners(listeners *remotelisten.Controller) {
	s.remoteListeners = listeners
}

func NewSession(backend *client.Client, recentProjects *RecentProjects) *Session {
	if runtime.GOOS == "js" {
		session := newSession(backend, "", ".", recentProjects)
		session.market.cacheDirectory = "."
		return session
	}
	cacheDirectory := ""
	if home, err := os.UserHomeDir(); err == nil {
		cacheDirectory = filepath.Join(home, ".pencode", "cache")
	}
	configDirectory, _ := os.UserConfigDir()
	if configDirectory != "" {
		configDirectory = filepath.Join(configDirectory, "pencode")
	}
	return newSession(backend, cacheDirectory, configDirectory, recentProjects)
}

func newSession(backend *client.Client, cacheDirectory, configDirectory string, recentProjects *RecentProjects) *Session {
	if recentProjects == nil {
		recentProjects = LoadRecentProjects(configDirectory)
	}
	return &Session{backend: backend, localBackend: backend, views: make(map[*Mod]struct{}), fonts: make(map[string]pencodeFont), market: &pencodeMarketplace{cacheDirectory: cacheDirectory}, quickHistory: loadPencodeQuickHistory(cacheDirectory), recentProjects: recentProjects, stateDirectory: configDirectory}
}

func (s *Session) Close() {
	if s.window != nil {
		defer s.window.store.Release()
	}
	if s.active != nil {
		if s.window != nil {
			s.window.due = time.Now()
			s.checkpointWindow(s.active.model)
		}
		s.active.model.saveProjectStates()
	}
	s.closeSettingsWriters()
	if s.active != nil {
		s.active.model.closePorts()
		s.active.model.stopFileIO()
	}
	if s.connection != nil {
		s.connection.stop()
	}
	s.market.stop()
	if s.backend != nil {
		_ = s.backend.Close()
	}
	if s.localBackend != nil {
		_ = s.localBackend.Close()
	}
}

// InstallFrameSystems keeps workbench input and layout in the same stages as
// the Onix UI, even on frames with zero or multiple fixed updates.
func (s *Session) InstallFrameSystems(app *onix.App) error {
	if err := app.AddSystem(onix.StageFrameStart, s.tabDragSystem()); err != nil {
		return err
	}
	return app.AddSystems(onix.StageFrameEnd, s.scrollSystem(), s.layoutSystem())
}

// scrollSystem synchronizes virtual views after wheel/drag input and before
// HTML culling and native control layout consume their scroll positions.
func (s *Session) scrollSystem() ecs.SystemConfig {
	return ecs.SystemConfig{
		Name: "sync_pencode_source_scroll", After: []string{"ui_scroll"}, Before: []string{"sync_ui"},
		System: func(*ecs.SystemContext) error {
			if s.active != nil && s.active.screen == pencodeWorkspace {
				model := s.active.model
				model.syncSourceScroll(model.fontResources)
				previousY := model.sourceState().GraphScrollY
				if model.syncSourcePanelScroll(model.fontResources) {
					// A moving graph needs the new clip even during a full refresh.
					// Otherwise let that refresh apply pending form edits first.
					if !model.fullRefresh || model.sourceState().GraphScrollY != previousY {
						if err := model.fontResources.SyncHTML(); err != nil {
							return err
						}
					}
					model.refreshRegion(model.fontResources, pencodeRefreshSourcePanel)
				}
				model.syncTreeScroll(model.fontResources)
				model.syncOutputScroll(model.fontResources)
				model.syncCustomGrid(model.fontResources)
			}
			return nil
		},
	}
}

// layoutSystem aligns decorations with the final native textarea scroll and
// HTML bounds in the same frame, including when the next frame is far away.
func (s *Session) layoutSystem() ecs.SystemConfig {
	return ecs.SystemConfig{
		Name: "sync_pencode_editor_layout", After: []string{"sync_ui_text_input"},
		System: func(context *ecs.SystemContext) error {
			state, _ := context.World.GetResource[*input.State]()
			previousRevision := state.TextInputConfig().Revision
			diagnosticLayoutChanged := false
			if s.active != nil && s.active.screen == pencodeWorkspace {
				model := s.active.model
				world, editor := model.fontResources, &model.editor
				diagnosticLayoutChanged = editor.syncDiagnosticLayout(world, model, world.Mut[scene.Text2D](editor.text))
				if diagnosticLayoutChanged {
					if err := engineui.SyncAfterLayout(context.World); err != nil {
						return err
					}
				}
			}
			changed := s.syncLayout(state, engineui.CaretVisible(context.World))
			if s.active != nil && s.active.model.syncImagePreview(s.active.model.fontResources) {
				if err := s.active.model.fontResources.SyncHTML(); err != nil {
					return err
				}
				changed = true
			}
			if changed {
				// Scroll restoration and selection changes can run after layout.
				// Update native controls before this frame reaches paint.
				if err := engineui.SyncAfterLayout(context.World); err != nil {
					return err
				}
			}
			if s.active != nil {
				model := s.active.model
				world := model.fontResources
				if err := model.editor.bindGitAnnotationWheel(context.World); err != nil {
					return err
				}
				// A focus change after the regular IME pass resets the candidate
				// rectangle. Publish the final caret before the window reads it.
				if config := state.TextInputConfig(); config.Active && (changed || diagnosticLayoutChanged || config.Revision != previousRevision) {
					if changed || diagnosticLayoutChanged {
						if err := scene.SyncUIGlobalTransformSystem("").System(context); err != nil {
							return err
						}
					}
					if err := engineui.SyncTextInputSystem("").System(context); err != nil {
						return err
					}
				}
				model.syncInputContextSelection(world)
				model.syncTerminalIME(world, state)
				syncVerticalScrollbars(context.World)
			}
			return nil
		},
	}
}

func (s *Session) syncLayout(state *input.State, caretVisible bool) (scrollChanged bool) {
	if s.active == nil {
		return
	}
	model := s.active.model
	// Only checkpoint the settled pane sizes. The close path still saves immediately.
	if g := model.editorGroups(); model.resize.target == pencodeResizeNone && (g == nil || g.resize == nil) {
		defer s.checkpointWindow(model)
	}
	defer s.active.icons.trimImages()
	model.focusQuickControls(model.fontResources, model.surface)
	model.focusProjectMenu(model.fontResources)
	model.focusConnectionPassword(model.fontResources)
	defer model.syncInputContext(model.fontResources)
	defer model.syncTooltip(model.fontResources, time.Now())
	model.syncProjectTabScroll(model.fontResources)
	if s.active.screen != pencodeWorkspace {
		model.focusRecentFilter(model.fontResources)
		return
	}
	model.bindSourceControls(model.fontResources)
	sourceChanged := model.syncSourcePanelScroll(model.fontResources)
	if sourceChanged {
		model.refreshRegion(model.fontResources, pencodeRefreshSourcePanel)
	}
	model.bindTerminal(model.fontResources, caretVisible)
	scrollChanged = model.syncTerminalSelection(model.fontResources) || scrollChanged
	model.focusPorts(model.fontResources)
	model.syncTabScroll(model.fontResources)
	centered := model.centerRevealedTreeRow(model.fontResources)
	outputChanged := model.bindOutput(model.fontResources)
	if model.syncTreeScroll(model.fontResources) || centered || sourceChanged || outputChanged {
		if err := model.fontResources.SyncHTML(); err != nil {
			model.setActiveStatus(err.Error())
		}
		scrollChanged = true
	}
	model.syncFileDragPreview(model.fontResources)
	model.projectTabDrag.syncPreview(model, model.fontResources, state.Pointer(), "project-tab-preview")
	model.editorTabDrag.syncPreview(model, model.fontResources, state.Pointer(), "editor-tab-preview")
	if doc := model.customDocuments[model.activeFile()]; doc != nil {
		scrollChanged = doc.draft.restoreFocused(model.fontResources) || scrollChanged
	}
	customScrollChanged := model.restoreCustomTabScroll(model.fontResources)
	scrollChanged = model.syncExtensionUI(model.fontResources) || scrollChanged
	scrollChanged = model.actions.ui.selection.sync(model.fontResources, model) || scrollChanged
	scrollChanged = model.syncRenderedFind(model.fontResources) || scrollChanged
	scrollChanged = model.syncCustomGrid(model.fontResources) || scrollChanged
	if customScrollChanged {
		// Paint the restored viewport and its virtual rows in the same frame.
		if err := model.fontResources.SyncHTML(); err != nil {
			model.setActiveStatus(err.Error())
		}
		scrollChanged = true
	}
	model.focusFileContext(model.fontResources)
	model.focusFindInput(model.fontResources, model.surface)
	model.focusFolderSearch(model.fontResources)
	model.constrainFileContext(model.fontResources)
	scrollChanged = model.focusLanguageControls(model.fontResources, state) || scrollChanged
	model.restoreEditorFocus(model.fontResources, state)
	// HTML/native reconciliation may replace text spans after FrameUpdate.
	// Publish paint against the final field value and focus state.
	model.syncEditorPanes(model.fontResources)
	var editorText *scene.Text2D
	if field, ok := model.fontResources.Get[engineui.TextField](model.editor.control); ok {
		editorText = model.fontResources.Mut[scene.Text2D](model.editor.text)
		if editorText != nil {
			model.editor.syncHighlight(editorText, field, model)
		}
	}
	model.editor.syncBracketBackground(model.fontResources, model, editorText)
	model.editor.syncCaretStatus(model.fontResources, model.surface, model)
	model.editor.syncGutter(model.fontResources, model.surface, model)
	model.editor.syncWidthGuide(model.fontResources, model.settings.EditorWidth, model.workbenchTheme.guide)
	model.editor.navigationPaint.sync(model.fontResources, model)
	model.editor.debugPaint.sync(model.fontResources, model)
	model.editor.diagnostics.sync(model.fontResources, model)
	model.editor.findPaint.sync(model.fontResources, model)
	model.syncDiffFind(model.fontResources)
	model.constrainLanguagePopups(model.fontResources)
	scrollChanged = model.syncDockDrag(model.fontResources) || scrollChanged
	model.editor.saveView(model.fontResources, model)
	return
}

func (s *Session) Register(registry *module.Registry, source fs.FS) error {
	return registry.RegisterMod("resources/workbench", func() Mod { return Mod{session: s} }, module.Lifecycle[Mod]{
		Install:     func(c *module.Context, m *Mod) error { return m.Install(c, source) },
		Enter:       func(c *module.Context, m *Mod, v module.SceneStartup) error { return m.Enter(c, v) },
		Resume:      func(c *module.Context, m *Mod, v module.SceneStartup) error { return m.Resume(c, v) },
		FrameUpdate: func(c *module.Context, m *Mod, v module.Tick) error { return m.Update(c, v) },
		OnMessage:   func(c *module.Context, m *Mod, v module.Message) error { return m.OnMessage(c, v) },
		Destroy:     func(c *module.Context, m *Mod) error { return m.Destroy(c) },
	})
}

package workbench

import (
	"context"
	"runtime"
	"strings"
	"time"

	"github.com/onix-engine/onix/html/markup"
	"github.com/onix-engine/onix/mgl32"
	"github.com/onix-engine/onix/module"
	"github.com/onix-engine/onix/scene"
	htmlui "github.com/onix-engine/onix/ui/html"
	"github.com/pencode-labs/pencode/client"
	"github.com/pencode-labs/pencode/configuration"
	"github.com/pencode-labs/pencode/connection"
)

type pencodeProjectDirectory struct {
	err           error
	backend       *client.Client
	configuration *configuration.Snapshot
	directory     string
	path, parent  string
	names         []string
}

type pencodeProjectPicker struct {
	configurationBackend *client.Client
	configuration        *configuration.Snapshot
	done                 chan struct{}
	cancel               context.CancelFunc
	results              chan pencodeProjectDirectory
	profile              connection.Profile
	parent               string
	path, input          string
	directory, listed    string
	filter               string
	visibleFilter        string
	message              string
	names                []string
	showNames            bool
	connectionOpen       bool
	failed               bool
	autoOpen             bool
	open, busy           bool
}

func (p *pencodeProjectPicker) stop() {
	if p.cancel != nil {
		p.cancel()
		<-p.done
		p.cancel, p.done = nil, nil
		select {
		case <-p.results:
		default:
		}
	}
	p.busy = false
}

func (model *workspaceModel) browseProjectDirectory(directory string) {
	p := &model.session.connection.picker
	if !p.open {
		return
	}
	directory = strings.TrimSpace(directory)
	if directory == "" {
		return
	}
	model.setProjectPickerInput(directory)
	p.directory, p.filter = directory, ""
	model.readProjectDirectory()
}

func (model *workspaceModel) setProjectPickerInput(value string) {
	model.session.connection.picker.input = value
	if world := model.fontResources; world != nil {
		if field, ok := world.HTMLControl(model.surface, "connection-project-path"); ok {
			world.SetControlValue(field, value)
		}
	}
}

func (model *workspaceModel) filterProjectDirectory(value string) {
	p := &model.session.connection.picker
	p.input = value
	directory, filter := ".", value
	if index := strings.LastIndexByte(value, '/'); index >= 0 {
		directory, filter = value[:index+1], value[index+1:]
		if index > 0 {
			directory = directory[:index]
		}
	}
	if value == "~" || value == p.path {
		directory, filter = value, ""
	}
	if directory == p.path && p.listed != "" {
		directory = p.listed
	}
	if value == "" {
		directory, filter = "", ""
	}
	p.directory, p.filter = directory, filter
	model.readProjectDirectory()
}

func (p *pencodeProjectPicker) matches(name string) bool {
	return p.showNames && strings.HasPrefix(name, p.visibleFilter)
}

func (p *pencodeProjectPicker) selected() bool {
	return !p.busy && !p.failed && p.path != "" && p.directory == p.listed && p.filter == ""
}

func (model *workspaceModel) readProjectDirectory() {
	p := &model.session.connection.picker
	if p.busy {
		return
	}
	p.message, p.failed = model.tr("选择项目目录后，点击“打开此目录”"), false
	if p.directory == "" || p.directory == p.listed {
		p.visibleFilter, p.showNames = p.filter, p.directory != ""
		return
	}
	if !model.connectionConnected(p.profile) {
		p.showNames = false
		p.message, p.failed = model.tr("远程服务已断开，请重新连接后选择项目"), true
		return
	}
	directory := p.directory
	if p.results == nil {
		p.results = make(chan pencodeProjectDirectory, 1)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	p.cancel, p.done, p.busy = cancel, make(chan struct{}), true
	p.message, p.failed = model.tr("正在读取目录…"), false
	backend := model.session.connection.links[p.profile.Endpoint()].backend
	results, done, wake := p.results, p.done, model.backgroundWake()
	readConfiguration := runtime.GOOS != "js" && model.backend != backend && p.configurationBackend != backend
	go func() {
		defer close(done)
		current, parent, names, err := backend.BrowseDirectory(ctx, directory)
		var snapshot *configuration.Snapshot
		if err == nil && readConfiguration {
			value, readErr := backend.ReadConfiguration(ctx)
			err, snapshot = readErr, &value
		}
		results <- pencodeProjectDirectory{backend: backend, configuration: snapshot, directory: directory, path: current, parent: parent, names: names, err: err}
		if wake != nil {
			wake()
		}
	}()
}

func (model *workspaceModel) pollProjectPicker() bool {
	p := &model.session.connection.picker
	select {
	case result := <-p.results:
		<-p.done
		p.cancel()
		p.cancel, p.done, p.busy = nil, nil, false
		if result.directory != p.directory {
			model.readProjectDirectory()
			return true
		}
		if result.err != nil {
			p.autoOpen, p.showNames = false, false
			p.message, p.failed = model.tr("读取目录失败：")+result.err.Error(), true
			return true
		}
		if world := model.fontResources; world != nil && p.path != result.path {
			list, _ := world.HTMLNode(model.surface, "connection-project-list")
			if area, ok := list.ScrollContainer(); ok {
				if scroll := world.Mut[scene.UIScroll](area); scroll != nil {
					scroll.Position, scroll.Momentum = mgl32.Vec2{}, mgl32.Vec2{}
				}
			}
		}
		p.path, p.parent, p.names, p.listed = result.path, result.parent, result.names, result.directory
		p.visibleFilter, p.showNames = p.filter, true
		if p.filter == "" && p.input == result.directory {
			model.setProjectPickerInput(result.path)
		}
		if result.configuration != nil {
			p.configuration = result.configuration
			p.configurationBackend = result.backend
		}
		p.message, p.failed = model.tr("选择项目目录后，点击“打开此目录”"), false
		if p.autoOpen {
			p.autoOpen = false
			model.projectPickerEvent("connection-project-open", "")
		}
		return true
	default:
		return false
	}
}

type pencodeProjectDirectoryProps struct {
	Model *workspaceModel
	Name  string
}

func newProjectDirectoryDefinition(content *module.Content) (*htmlui.Definition[pencodeProjectDirectoryProps, struct{}], error) {
	template, err := htmlui.BuildTemplate(func(b *markup.Builder) {
		b.Open("button", "data-ref", "directory", "class", "pencode-project-directory", "type", "button")
		b.TextElement("span", "›", "aria-hidden", "true")
		b.Element("span", "data-ref", "name")
		b.End()
	})
	if err != nil {
		return nil, err
	}
	return content.Define[pencodeProjectDirectoryProps, struct{}](
		template, "",
		module.ContentBehavior[pencodeProjectDirectoryProps, struct{}]{
			Render: func(c module.ContentRenderContext[pencodeProjectDirectoryProps, struct{}], view *htmlui.View) {
				view.Text("name", c.Props.Name)
				view.Event("directory", htmlui.EventClick)
			},
			HandleEvent: func(c *module.ContentEventContext[pencodeProjectDirectoryProps, struct{}]) {
				model := c.Props.Model
				p := &model.session.connection.picker
				if p.busy || !p.matches(c.Props.Name) {
					return
				}
				model.browseProjectDirectory(strings.TrimSuffix(p.path, "/") + "/" + c.Props.Name)
				markPencodeRootDirtyByModel(c.World, model)
			},
		})
}

func (model *workspaceModel) renderProjectPicker(view *htmlui.View, definition *htmlui.Definition[pencodeProjectDirectoryProps, struct{}]) {
	if model.session == nil || model.session.connection == nil || !model.session.connection.picker.open {
		view.Attr("connection-project-overlay", "hidden", "")
		return
	}
	p := &model.session.connection.picker
	view.RemoveAttr("connection-project-overlay", "hidden")
	view.Attr("content", "disabled", "")
	view.Attr("connection-project-close-icon", "src", model.themedIcon("icons/close.svg", "icon.foreground"))
	view.Attr("connection-project-up-icon", "src", model.themedIcon("icons/arrow-up.svg", "icon.foreground"))
	view.Attr("connection-project-picker", "aria-busy", boolAttribute(p.busy))
	view.Text("connection-project-host", p.profile.Label())
	view.Attr("connection-project-path", "value", p.input)
	class := "pencode-connection-feedback"
	if p.failed {
		class += " error"
	}
	view.Attr("connection-project-feedback", "class", class)
	view.Event("connection-project-path", htmlui.EventInput)
	for _, ref := range [...]string{"connection-project-close", "connection-project-cancel", "connection-project-up", "connection-project-open"} {
		view.Event(ref, htmlui.EventClick)
		disabled := p.busy && (ref == "connection-project-up" || ref == "connection-project-open")
		disabled = disabled || ref == "connection-project-up" && (p.path == "" || p.parent == p.path) || ref == "connection-project-open" && !p.selected()
		if disabled {
			view.Attr(ref, "disabled", "")
		} else {
			view.RemoveAttr(ref, "disabled")
		}
	}
	count := 0
	for _, name := range p.names {
		if !p.matches(name) {
			continue
		}
		view.AppendComponentChild("connection-project-list", componentKey(p.path+"/"+name), definition, pencodeProjectDirectoryProps{Model: model, Name: name}, struct{}{})
		count++
	}
	message := p.message
	if !p.busy && !p.failed && count == 0 {
		switch {
		case p.directory == "":
			message = model.tr("请输入目录路径")
		case p.filter != "":
			message = model.tr("没有匹配的子文件夹")
		default:
			message = model.tr("此目录没有子文件夹，可以直接打开此目录")
		}
	}
	view.Text("connection-project-feedback", message)
}

func (model *workspaceModel) projectPickerEvent(ref, value string) {
	c := model.session.connection
	p := &c.picker
	if !p.open {
		return
	}
	p.autoOpen = false
	switch ref {
	case "connection-project-path":
		model.filterProjectDirectory(value)
	case "connection-project-close", "connection-project-cancel":
		p.stop()
		p.open, c.open = false, p.connectionOpen
	case "connection-project-go":
		model.browseProjectDirectory(p.input)
	case "connection-project-up":
		if p.parent != "" {
			model.browseProjectDirectory(p.parent)
		}
	case "connection-project-open":
		if !p.selected() {
			return
		}
		if model.focusOpenProject(p.profile, p.path) {
			p.open, c.open = false, false
			return
		}
		if model.needsProjectWindow(p.profile) {
			profile := p.profile
			profile.Directory = p.path
			if err := model.session.openWindowWithProfile(nil, profile); err != nil {
				p.message, p.failed = model.tr("新建窗口失败：")+err.Error(), true
				return
			}
			p.open, c.open = false, false
			return
		}
		if !model.connectionConnected(p.profile) {
			p.message, p.failed = model.tr("远程服务已断开，请重新连接后选择项目"), true
			return
		}
		backend := c.links[p.profile.Endpoint()].backend
		if model.session.backend != backend && !c.workspaceProfile.SameHost(p.profile) {
			result := pencodeConnectionResult{backend: backend, profile: p.profile}
			if runtime.GOOS != "js" {
				if p.configuration == nil || p.configurationBackend != backend {
					p.message, p.failed = model.tr("尚未读取远程配置，请重新选择目录"), true
					return
				}
				result.configuration = *p.configuration
			}
			if c.watchCancel != nil {
				c.watchCancel()
				c.watchCancel = nil
			}
			model.retireConnection(false)
			model.acceptConnection(result)
		}
		if err := model.loadProject(p.path); err != nil {
			p.message, p.failed, c.open = err.Error(), true, true
			return
		}
		p.open, c.open = false, false
	}
}

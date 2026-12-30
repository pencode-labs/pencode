package main

import (
	"io/fs"

	"github.com/onix-engine/onix"
	"github.com/onix-engine/onix/project"
	"github.com/pencode-labs/pencode/workbench"
)

func loadWorkbench(app *onix.App, session *workbench.Session, compiled *project.CompiledProject, source fs.FS) error {
	registry, err := OnixRegistry()
	if err != nil {
		return err
	}
	if err := session.Register(&registry, source); err != nil {
		return err
	}
	app.SetRenderMode(onix.RenderOnDemand)
	app.SetIdleEnabled(true)
	if err := OnixInstallSystems(app); err != nil {
		return err
	}
	if err := session.InstallFrameSystems(app); err != nil {
		return err
	}
	if err := OnixOpenWindow(app, compiled.Spec, source); err != nil {
		return err
	}
	_, err = app.LoadModules[OnixContentProfile](compiled, registry, OnixModuleOptions(source))
	return err
}

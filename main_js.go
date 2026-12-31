package main

import (
	"context"
	"errors"

	"github.com/onix-engine/onix"
	"github.com/pencode-labs/pencode/client"
	"github.com/pencode-labs/pencode/connection"
	"github.com/pencode-labs/pencode/remote"
	"github.com/pencode-labs/pencode/workbench"
)

func main() {
	if err := runBrowser(); err != nil {
		panic(err)
	}
}

func runBrowser() error {
	compiled, source, err := onix.OpenModuleProject()
	if err != nil {
		return err
	}
	session := workbench.NewSession(nil, nil)
	defer session.Close()
	if err := session.LoadBrowserFont(); err != nil {
		return err
	}
	session.ConfigureConnection(dialBrowser, connection.Profile{})
	app := onix.NewApp()
	if err := loadWorkbench(app, session, compiled, source); err != nil {
		app.Destroy()
		return err
	}
	unbind := session.BindBrowserViewport(app.GetLogicalXY)
	defer unbind()
	return app.Run()
}

func dialBrowser(ctx context.Context, profile connection.Profile, progress func(string)) (*client.Client, error) {
	if profile.WebSocket.Address == "" {
		return nil, errors.New("Pencode in the browser requires a WebSocket workspace")
	}
	stream, err := remote.ConnectWebSocket(ctx, profile.WebSocket, progress)
	if err != nil {
		return nil, err
	}
	return client.New(ctx, stream)
}

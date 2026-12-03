// Package remotelisten manages the desktop application's incoming workspace connections.
package remotelisten

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"sync"

	"github.com/pencode-labs/pencode/internal/localstate"
	"github.com/pencode-labs/pencode/internal/secrets"
	"github.com/pencode-labs/pencode/remote"
	"github.com/pencode-labs/pencode/server"
)

const (
	WebSocket = iota
	TCP
)

var names = [...]string{"WebSocket", "TCP"}

type ListenerSettings struct {
	Port    uint16 `json:"port"`
	Enabled bool   `json:"enabled"`
}

type Settings struct {
	WebSocket ListenerSettings `json:"websocket"`
	TCP       ListenerSettings `json:"tcp"`
}

func (s Settings) listeners() [2]ListenerSettings { return [2]ListenerSettings{s.WebSocket, s.TCP} }

type storedSettings struct {
	EncryptedToken string `json:"tokenEncrypted,omitempty"`
	Settings
}

const tokenPurpose = "pencode desktop listener"

type listenerRun struct {
	listener net.Listener
	err      error
	cancel   context.CancelFunc
	done     chan struct{}
}

func (r *listenerRun) stop() {
	r.cancel()
	_ = r.listener.Close()
}

// Controller is shared by all windows and called from the desktop UI thread.
type Controller struct {
	loadError error
	problems  [2]error
	runs      [2]*listenerRun
	path      string
	token     string
	workers   sync.WaitGroup
	settings  Settings
}

func Open(directory string) *Controller {
	c := &Controller{
		path: filepath.Join(directory, "remote-listeners.json"),
		settings: Settings{
			WebSocket: ListenerSettings{Port: 8080},
			TCP:       ListenerSettings{Port: 8081},
		},
	}
	stored := storedSettings{Settings: c.settings}
	data, err := os.ReadFile(c.path)
	if errors.Is(err, os.ErrNotExist) {
		return c
	}
	if err == nil {
		err = json.Unmarshal(data, &stored)
	}
	var token string
	if err == nil {
		token, err = secrets.OpenDesktop(stored.EncryptedToken, tokenPurpose)
	}
	if err == nil {
		err = stored.Settings.validate()
	}
	if err == nil && (token != "" || stored.WebSocket.Enabled || stored.TCP.Enabled) {
		err = remote.ValidateToken(token)
	}
	if err != nil {
		c.loadError = err
		return c
	}
	c.settings, c.token = stored.Settings, token
	for kind, setting := range c.settings.listeners() {
		if setting.Enabled {
			listener, err := bind(kind, setting.Port)
			c.problems[kind] = err
			if err == nil {
				c.runs[kind] = c.serve(kind, listener)
			}
		}
	}
	return c
}

func (c *Controller) Settings() Settings { return c.settings }
func (c *Controller) Token() string      { return c.token }
func (c *Controller) LoadError() error   { return c.loadError }

func (c *Controller) Status(kind int) (bool, error) {
	if r := c.runs[kind]; r != nil {
		select {
		case <-r.done:
			return false, r.err
		default:
			return true, nil
		}
	}
	return false, c.problems[kind]
}

func (s Settings) validate() error {
	if s.WebSocket.Port == 0 || s.TCP.Port == 0 {
		return errors.New("监听端口必须在 1–65535 之间")
	}
	if s.WebSocket.Enabled && s.TCP.Enabled && s.WebSocket.Port == s.TCP.Port {
		return errors.New("WebSocket 和 TCP 监听端口必须不同")
	}
	return nil
}

func bind(kind int, port uint16) (net.Listener, error) {
	listener, err := net.Listen("tcp", ":"+strconv.Itoa(int(port)))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", names[kind], err)
	}
	return listener, nil
}

// Apply binds replacement ports and saves the configuration before retiring
// current listeners. A failed bind or save leaves the current setup in use.
func (c *Controller) Apply(settings Settings) error {
	if err := settings.validate(); err != nil {
		return err
	}
	current, next := c.settings.listeners(), settings.listeners()
	retry := settings == c.settings
	var pending [2]net.Listener
	defer func() {
		for _, listener := range pending {
			if listener != nil {
				_ = listener.Close()
			}
		}
	}()
	for kind, setting := range next {
		if !setting.Enabled {
			continue
		}
		active, _ := c.Status(kind)
		if setting == current[kind] && (!retry || active) {
			continue
		}
		listener, err := bind(kind, setting.Port)
		if err != nil {
			return err
		}
		pending[kind] = listener
	}
	token := c.token
	if token == "" && (settings.WebSocket.Enabled || settings.TCP.Enabled) {
		token = rand.Text()
	}
	if settings != c.settings || token != c.token || c.loadError != nil {
		if err := save(c.path, settings, token); err != nil {
			return err
		}
	}
	c.settings, c.token, c.loadError = settings, token, nil
	for kind, setting := range next {
		if setting.Enabled && pending[kind] == nil {
			continue
		}
		if r := c.runs[kind]; r != nil {
			r.stop()
		}
		c.runs[kind], c.problems[kind] = nil, nil
		if listener := pending[kind]; listener != nil {
			c.runs[kind] = c.serve(kind, listener)
			pending[kind] = nil
		}
	}
	return nil
}

func (c *Controller) serve(kind int, listener net.Listener) *listenerRun {
	ctx, cancel := context.WithCancel(context.Background())
	r := &listenerRun{listener: listener, cancel: cancel, done: make(chan struct{})}
	token := c.token
	c.workers.Go(func() {
		defer close(r.done)
		serve := server.ServeWebSocket
		if kind == TCP {
			serve = server.ServeTCP
		}
		r.err = serve(ctx, listener, token, server.Options{})
	})
	return r
}

func (c *Controller) Close() {
	for kind, run := range c.runs {
		if run != nil {
			run.stop()
			c.runs[kind] = nil
		}
	}
	c.workers.Wait()
}

func save(path string, settings Settings, token string) error {
	encrypted, err := secrets.SealDesktop(token, tokenPurpose)
	if err != nil {
		return err
	}
	data, err := json.MarshalIndent(storedSettings{EncryptedToken: encrypted, Settings: settings}, "", "  ")
	if err != nil {
		return err
	}
	return localstate.Write(path, data)
}

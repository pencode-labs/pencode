package server

import (
	"context"
	"net"
	"sync"

	"github.com/pencode-labs/pencode/remote"
	"github.com/pencode-labs/pencode/transport"
)

// ServeTCP owns listener and serves one authenticated workspace session per connection.
func ServeTCP(parent context.Context, listener net.Listener, token string, options Options) error {
	defer listener.Close()
	if err := remote.ValidateToken(token); err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(parent)
	stop := context.AfterFunc(ctx, func() { _ = listener.Close() })
	defer stop()
	var sessions sync.WaitGroup
	defer func() {
		cancel()
		sessions.Wait()
	}()
	for {
		conn, err := listener.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		sessions.Go(func() {
			stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
			defer stop()
			if transport.AuthenticateTCP(conn, token, true) != nil {
				_ = conn.Close()
				return
			}
			_ = Serve(ctx, conn, options)
		})
	}
}

package remote

import (
	"context"
	"io"

	"github.com/coder/websocket"
	"github.com/pencode-labs/pencode/transport"
)

func dialWebSocket(ctx context.Context, target WebSocketTarget) (io.ReadWriteCloser, error) {
	conn, _, err := websocket.Dial(ctx, target.Address, &websocket.DialOptions{
		Subprotocols: []string{WebSocketProtocol, WebSocketTokenProtocol(target.Token)},
	})
	if err != nil {
		return nil, err
	}
	return transport.NewWebSocket(conn), nil
}

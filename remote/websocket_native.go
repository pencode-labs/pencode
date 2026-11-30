//go:build !js

package remote

import (
	"context"
	"fmt"
	"io"
	"net/http"

	"github.com/coder/websocket"
	"github.com/pencode-labs/pencode/transport"
)

func dialWebSocket(ctx context.Context, target WebSocketTarget) (io.ReadWriteCloser, error) {
	conn, response, err := websocket.Dial(ctx, target.Address, &websocket.DialOptions{
		HTTPClient: webSocketHTTPClient,
		HTTPHeader: http.Header{"Authorization": {"Bearer " + target.Token}},
	})
	if err != nil {
		if response != nil && response.StatusCode == http.StatusUnauthorized {
			return nil, fmt.Errorf("WebSocket 握手被拒绝，请检查服务地址和 token")
		}
		return nil, err
	}
	return transport.NewWebSocket(conn), nil
}

// Credentials belong only to the configured endpoint, never a redirect target.
var webSocketHTTPClient = &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error {
	return http.ErrUseLastResponse
}}

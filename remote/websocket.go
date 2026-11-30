package remote

import (
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"net/url"
)

type WebSocketTarget struct {
	Address string `json:"address"`
	Token   string `json:"token,omitempty"`
}

func (t WebSocketTarget) Validate() error {
	u, err := url.Parse(t.Address)
	if err != nil || (u.Scheme != "ws" && u.Scheme != "wss") || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return fmt.Errorf("请输入有效的 ws:// 或 wss:// 地址（不包含凭据、查询参数或片段）")
	}
	return ValidateToken(t.Token)
}

// ValidateToken restricts tokens to visible ASCII so they travel unchanged in
// the Authorization header. Tokens are never included in URLs or diagnostics.
func ValidateToken(token string) error {
	if token == "" {
		return fmt.Errorf("请输入连接 token")
	}
	for i := range len(token) {
		if token[i] < '!' || token[i] > '~' {
			return fmt.Errorf("token 只能包含不带空格的可见 ASCII 字符")
		}
	}
	return nil
}

func ConnectWebSocket(ctx context.Context, target WebSocketTarget, progress func(string)) (io.ReadWriteCloser, error) {
	if err := target.Validate(); err != nil {
		return nil, err
	}
	if progress != nil {
		progress("正在连接 WebSocket 服务…")
	}
	return dialWebSocket(ctx, target)
}

const WebSocketProtocol = "pencode"

// WebSocketTokenProtocol encodes a browser credential in a subprotocol offer.
func WebSocketTokenProtocol(token string) string {
	return "pencode.token." + base64.RawURLEncoding.EncodeToString([]byte(token))
}

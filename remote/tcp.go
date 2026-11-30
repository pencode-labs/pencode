package remote

import (
	"context"
	"errors"
	"net"
	"net/url"
	"strconv"

	"github.com/pencode-labs/pencode/transport"
)

type TCPTarget struct {
	Address string `json:"address"`
	Token   string `json:"token,omitempty"`
}

func (t TCPTarget) endpoint() (string, error) {
	u, err := url.Parse(t.Address)
	if err == nil && u.Scheme == "tcp" && u.User == nil && u.Path == "" && u.RawQuery == "" && !u.ForceQuery && u.Fragment == "" {
		host, port, splitErr := net.SplitHostPort(u.Host)
		if number, parseErr := strconv.ParseUint(port, 10, 16); splitErr == nil && host != "" && parseErr == nil && number != 0 {
			return u.Host, ValidateToken(t.Token)
		}
	}
	return "", errors.New("请输入有效的 tcp://主机:端口 地址")
}

func (t TCPTarget) Validate() error {
	_, err := t.endpoint()
	return err
}

func ConnectTCP(ctx context.Context, target TCPTarget, progress func(string)) (net.Conn, error) {
	address, err := target.endpoint()
	if err != nil {
		return nil, err
	}
	if progress != nil {
		progress("正在连接 TCP 服务…")
	}
	var dialer net.Dialer
	conn, err := dialer.DialContext(ctx, "tcp", address)
	if err != nil {
		return nil, err
	}
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	if err := transport.AuthenticateTCP(conn, target.Token, false); err != nil {
		_ = conn.Close()
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if errors.Is(err, transport.ErrTCPAuthentication) {
			return nil, errors.New("TCP 认证失败，请检查连接 token")
		}
		return nil, err
	}
	return conn, nil
}

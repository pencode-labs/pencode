package transport

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"io"
	"net"
	"time"
)

var ErrTCPAuthentication = errors.New("TCP authentication failed")

// AuthenticateTCP uses a fresh challenge to keep the token out of the TCP stream.
func AuthenticateTCP(conn net.Conn, token string, server bool) error {
	if err := conn.SetDeadline(time.Now().Add(10 * time.Second)); err != nil {
		return err
	}
	var challenge, response [sha256.Size]byte
	var result [1]byte
	if server {
		rand.Read(challenge[:])
		if _, err := conn.Write(challenge[:]); err != nil {
			return err
		}
	} else if _, err := io.ReadFull(conn, challenge[:]); err != nil {
		return err
	}
	mac := hmac.New(sha256.New, []byte(token))
	mac.Write(challenge[:])
	expected := mac.Sum(nil)
	if server {
		if _, err := io.ReadFull(conn, response[:]); err != nil {
			return err
		}
		if hmac.Equal(response[:], expected) {
			result[0] = 1
		}
		if _, err := conn.Write(result[:]); err != nil {
			return err
		}
	} else {
		if _, err := conn.Write(expected); err != nil {
			return err
		}
		if _, err := io.ReadFull(conn, result[:]); err != nil {
			return err
		}
	}
	if result[0] != 1 {
		return ErrTCPAuthentication
	}
	return conn.SetDeadline(time.Time{})
}

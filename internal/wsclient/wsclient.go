// Package wsclient is a small RFC 6455 WebSocket client for text messages. It
// sends the bearer token in the upgrade header, never in the address.
package wsclient

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/sha1"
	"crypto/tls"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"
)

const wsGUID = "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"

const (
	wsOpContinuation byte = 0x0
	wsOpText         byte = 0x1
	wsOpBinary       byte = 0x2
	wsOpClose        byte = 0x8
	wsOpPing         byte = 0x9
	wsOpPong         byte = 0xA
)

// testHooksMu guards test-only hooks for race-free -race test runs.
var (
	testHooksMu       sync.RWMutex
	testTLSConfigHook func() *tls.Config
)

func getTestTLSConfig() *tls.Config {
	testHooksMu.RLock()
	fn := testTLSConfigHook
	testHooksMu.RUnlock()
	if fn == nil {
		return nil
	}
	return fn()
}

// SetTestTLSConfig overrides the TLS configuration of wss:// dials in tests and
// returns a function that restores it.
func SetTestTLSConfig(fn func() *tls.Config) func() {
	testHooksMu.Lock()
	prev := testTLSConfigHook
	testTLSConfigHook = fn
	testHooksMu.Unlock()
	return func() {
		testHooksMu.Lock()
		testTLSConfigHook = prev
		testHooksMu.Unlock()
	}
}

// HandshakeError is an upgrade the server answered with another HTTP status.
type HandshakeError struct {
	StatusCode int
	err        error
}

func (e *HandshakeError) Error() string {
	if e.err != nil {
		return e.err.Error()
	}
	return fmt.Sprintf("websocket: websocket handshake HTTP %d", e.StatusCode)
}

// Conn is one open WebSocket. Writes may come from several goroutines, reads
// from one.
type Conn struct {
	conn          net.Conn
	br            *bufio.Reader
	maxFrameBytes int
	wmu           sync.Mutex
	closedMu      sync.Mutex
	closed        bool
	pongs         atomic.Int64
}

// Ping asks the server for a pong. Pongs tells whether one came.
func (c *Conn) Ping() error { return c.writeFrame(wsOpPing, nil) }

// Pongs is how many pongs the reader has seen.
func (c *Conn) Pongs() int64 { return c.pongs.Load() }

func computeWSAcceptKey(secKey string) string {
	sum := sha1.Sum([]byte(secKey + wsGUID))
	return base64.StdEncoding.EncodeToString(sum[:])
}

func headerHasToken(values []string, want string) bool {
	for _, v := range values {
		for _, part := range strings.Split(v, ",") {
			if strings.EqualFold(strings.TrimSpace(part), want) {
				return true
			}
		}
	}
	return false
}

// Dial opens rawURL (ws or wss) and refuses messages above maxFrameBytes.
func Dial(ctx context.Context, rawURL, authToken string, maxFrameBytes int) (*Conn, error) {
	parsed, err := url.Parse(rawURL)
	if err != nil {
		return nil, err
	}
	scheme := strings.ToLower(parsed.Scheme)
	hostname := parsed.Hostname()
	port := parsed.Port()
	if port == "" {
		if scheme == "wss" {
			port = "443"
		} else {
			port = "80"
		}
	}
	addr := net.JoinHostPort(hostname, port)

	dialer := &net.Dialer{Timeout: 10 * time.Second}
	rawConn, err := dialer.DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, err
	}

	var conn net.Conn = rawConn
	if scheme == "wss" {
		var tlsCfg *tls.Config
		if custom := getTestTLSConfig(); custom != nil {
			tlsCfg = custom.Clone()
		} else {
			tlsCfg = &tls.Config{MinVersion: tls.VersionTLS12}
		}
		if tlsCfg.ServerName == "" {
			tlsCfg.ServerName = hostname
		}
		tlsConn := tls.Client(rawConn, tlsCfg)
		if err := tlsConn.HandshakeContext(ctx); err != nil {
			_ = rawConn.Close()
			return nil, err
		}
		conn = tlsConn
	}

	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		_ = conn.Close()
		return nil, err
	}
	secKey := base64.StdEncoding.EncodeToString(nonce[:])

	reqURI := parsed.RequestURI()
	if reqURI == "" {
		reqURI = "/"
	}
	var reqBuf strings.Builder
	fmt.Fprintf(&reqBuf, "GET %s HTTP/1.1\r\n", reqURI)
	fmt.Fprintf(&reqBuf, "Host: %s\r\n", parsed.Host)
	reqBuf.WriteString("Upgrade: websocket\r\n")
	reqBuf.WriteString("Connection: Upgrade\r\n")
	fmt.Fprintf(&reqBuf, "Sec-WebSocket-Key: %s\r\n", secKey)
	reqBuf.WriteString("Sec-WebSocket-Version: 13\r\n")
	if authToken != "" {
		fmt.Fprintf(&reqBuf, "Authorization: Bearer %s\r\n", authToken)
	}
	reqBuf.WriteString("\r\n")

	deadline := time.Now().Add(10 * time.Second)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	_ = conn.SetDeadline(deadline)

	if _, err := io.WriteString(conn, reqBuf.String()); err != nil {
		_ = conn.Close()
		return nil, err
	}

	br := bufio.NewReaderSize(conn, 8192)
	dummyReq := &http.Request{Method: http.MethodGet, URL: parsed}
	resp, err := http.ReadResponse(br, dummyReq)
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	_ = resp.Body.Close()

	if resp.StatusCode != http.StatusSwitchingProtocols {
		_ = conn.Close()
		return nil, &HandshakeError{StatusCode: resp.StatusCode}
	}
	if !strings.EqualFold(strings.TrimSpace(resp.Header.Get("Upgrade")), "websocket") ||
		!headerHasToken(resp.Header.Values("Connection"), "upgrade") ||
		strings.TrimSpace(resp.Header.Get("Sec-WebSocket-Accept")) != computeWSAcceptKey(secKey) {
		_ = conn.Close()
		return nil, errors.New("websocket: invalid websocket upgrade response")
	}

	_ = conn.SetDeadline(time.Time{})
	return &Conn{
		conn:          conn,
		br:            br,
		maxFrameBytes: maxFrameBytes,
	}, nil
}

func (c *Conn) writeFrame(opcode byte, payload []byte) error {
	c.wmu.Lock()
	defer c.wmu.Unlock()

	c.closedMu.Lock()
	isClosed := c.closed
	c.closedMu.Unlock()
	if isClosed {
		return net.ErrClosed
	}

	var maskKey [4]byte
	if _, err := rand.Read(maskKey[:]); err != nil {
		return err
	}

	n := len(payload)
	header := make([]byte, 0, 14)
	header = append(header, 0x80|(opcode&0x0F))
	switch {
	case n < 126:
		header = append(header, 0x80|byte(n))
	case n <= 65535:
		header = append(header, 0x80|126, byte(n>>8), byte(n))
	default:
		header = append(header, 0x80|127,
			byte(uint64(n)>>56), byte(uint64(n)>>48), byte(uint64(n)>>40), byte(uint64(n)>>32),
			byte(uint64(n)>>24), byte(uint64(n)>>16), byte(uint64(n)>>8), byte(uint64(n)))
	}
	header = append(header, maskKey[:]...)

	frame := make([]byte, len(header)+n)
	copy(frame, header)
	for i := 0; i < n; i++ {
		frame[len(header)+i] = payload[i] ^ maskKey[i%4]
	}

	_ = c.conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
	_, err := c.conn.Write(frame)
	_ = c.conn.SetWriteDeadline(time.Time{})
	return err
}

// WriteText sends one text message.
func (c *Conn) WriteText(text string) error {
	if len(text) > c.maxFrameBytes {
		return errors.New("websocket: outbound signaling message exceeds limit")
	}
	return c.writeFrame(wsOpText, []byte(text))
}

func isWireValidCloseCode(code uint16) bool {
	if code < 1000 || code == 1005 || code == 1006 || code == 1015 {
		return false
	}
	return true
}

// CloseImmediate closes the connection without a close frame.
func (c *Conn) CloseImmediate() {
	c.closedMu.Lock()
	if c.closed {
		c.closedMu.Unlock()
		return
	}
	c.closed = true
	c.closedMu.Unlock()
	_ = c.conn.Close()
}

// CloseWithCode sends a close frame and closes the connection.
func (c *Conn) CloseWithCode(code uint16, reason string) {
	c.closedMu.Lock()
	if c.closed {
		c.closedMu.Unlock()
		return
	}
	c.closed = true
	c.closedMu.Unlock()

	if !isWireValidCloseCode(code) {
		_ = c.conn.Close()
		return
	}

	if len(reason) > 123 {
		reason = reason[:123]
	}
	payload := make([]byte, 2+len(reason))
	binary.BigEndian.PutUint16(payload[:2], code)
	copy(payload[2:], reason)

	c.wmu.Lock()
	var maskKey [4]byte
	_, _ = rand.Read(maskKey[:])
	frame := make([]byte, 6+len(payload))
	frame[0] = 0x80 | wsOpClose
	frame[1] = 0x80 | byte(len(payload))
	copy(frame[2:6], maskKey[:])
	for i := 0; i < len(payload); i++ {
		frame[6+i] = payload[i] ^ maskKey[i%4]
	}
	_ = c.conn.SetWriteDeadline(time.Now().Add(2 * time.Second))
	_, _ = c.conn.Write(frame)
	c.wmu.Unlock()

	_ = c.conn.Close()
}

// ReadText returns the next text message, or the close code and an error.
func (c *Conn) ReadText() (string, int, error) {
	var msgBuf []byte
	inFragment := false

	for {
		var hdr [2]byte
		if _, err := io.ReadFull(c.br, hdr[:]); err != nil {
			return "", 1006, err
		}
		fin := (hdr[0] & 0x80) != 0
		rsv := hdr[0] & 0x70
		opcode := hdr[0] & 0x0F
		masked := (hdr[1] & 0x80) != 0
		length := uint64(hdr[1] & 0x7F)

		if rsv != 0 || masked {
			c.CloseWithCode(1002, "protocol error")
			return "", 1002, errors.New("websocket: invalid server websocket frame")
		}

		switch length {
		case 126:
			var ext [2]byte
			if _, err := io.ReadFull(c.br, ext[:]); err != nil {
				return "", 1006, err
			}
			length = uint64(binary.BigEndian.Uint16(ext[:]))
		case 127:
			var ext [8]byte
			if _, err := io.ReadFull(c.br, ext[:]); err != nil {
				return "", 1006, err
			}
			length = binary.BigEndian.Uint64(ext[:])
		}

		isControl := (opcode & 0x08) != 0
		if isControl {
			if !fin || length > 125 {
				c.CloseWithCode(1002, "invalid control frame")
				return "", 1002, errors.New("websocket: invalid websocket control frame")
			}
			ctrl := make([]byte, int(length))
			if length > 0 {
				if _, err := io.ReadFull(c.br, ctrl); err != nil {
					return "", 1006, err
				}
			}
			switch opcode {
			case wsOpPing:
				_ = c.writeFrame(wsOpPong, ctrl)
			case wsOpPong:
				c.pongs.Add(1)
			case wsOpClose:
				code := 1000
				if len(ctrl) >= 2 {
					code = int(binary.BigEndian.Uint16(ctrl[:2]))
				}
				c.CloseWithCode(uint16(code), "")
				return "", code, io.EOF
			default:
				c.CloseWithCode(1002, "unknown control opcode")
				return "", 1002, errors.New("websocket: unknown control opcode")
			}
			continue
		}

		if length > uint64(c.maxFrameBytes) || uint64(len(msgBuf))+length > uint64(c.maxFrameBytes) {
			c.CloseWithCode(1009, "message too big")
			return "", 1009, errors.New("websocket: signaling frame exceeds maximum size")
		}

		payload := make([]byte, int(length))
		if length > 0 {
			if _, err := io.ReadFull(c.br, payload); err != nil {
				return "", 1006, err
			}
		}

		switch opcode {
		case wsOpText:
			if inFragment {
				c.CloseWithCode(1002, "unexpected text frame")
				return "", 1002, errors.New("websocket: unexpected text frame during fragmentation")
			}
			msgBuf = append(msgBuf[:0], payload...)
			inFragment = !fin
		case wsOpContinuation:
			if !inFragment {
				c.CloseWithCode(1002, "unexpected continuation frame")
				return "", 1002, errors.New("websocket: unexpected continuation frame")
			}
			msgBuf = append(msgBuf, payload...)
			if fin {
				inFragment = false
			}
		case wsOpBinary:
			c.CloseWithCode(1003, "binary unsupported")
			return "", 1003, errors.New("websocket: binary signaling frame unsupported")
		default:
			c.CloseWithCode(1002, "unknown opcode")
			return "", 1002, errors.New("websocket: unknown websocket opcode")
		}

		if !inFragment {
			if !utf8.Valid(msgBuf) {
				c.CloseWithCode(1007, "invalid utf8")
				return "", 1007, errors.New("websocket: invalid utf8 signaling message")
			}
			return string(msgBuf), 0, nil
		}
	}
}

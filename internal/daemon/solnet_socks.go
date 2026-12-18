package daemon

import (
	"bufio"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/apv022/sol/sdk/go/sol"
)

// The Solnet SOCKS5 proxy (RFC 1928, CONNECT only) on 127.0.0.1: how programs without
// ProxyCommand support (curl --socks5-hostname, browsers, git) reach my devices in user mode.
//
// Who may use it: only the daemon's own OS user, decided per connection from the kernel's
// socket table exactly as browser auto-login is (peercred.go). That is how the daemon already
// tells its user's local clients from other users' without a secret to paste anywhere (the CLI
// uses admin.token, which a SOCKS client cannot send). A connection from anyone else, or where
// the OS cannot tell (macOS for now), is closed before a byte is sent (rule 7); there `sol nc`,
// gated by admin.token, still works.
//
// What it reaches: only Solnet destinations (solnetDial): .sol names of my listed devices and
// addresses in my /48. IPv4 and every other name are refused with "not allowed by ruleset", so
// it never becomes an open proxy to the internet. The reserved home.sol shortcut
// writes a fixed redirect to the local UI and is never dialed over Solnet.

// socksHandshakeTimeout bounds the SOCKS negotiation (not the connection after it).
const socksHandshakeTimeout = 30 * time.Second

// SOCKS5 reply codes.
const (
	socksOK          = 0x00
	socksFailure     = 0x01
	socksNotAllowed  = 0x02
	socksUnreachable = 0x04
	socksRefused     = 0x05
	socksBadCommand  = 0x07
	socksBadAddrType = 0x08
)

// serveProxy accepts proxy clients until the listener closes.
func (sn *solnetNet) serveProxy(ln net.Listener) {
	defer sn.wg.Done()
	for {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		sn.wg.Add(1)
		go func() {
			defer sn.wg.Done()
			sn.socks(c)
		}()
	}
}

// socks serves one proxy client.
func (sn *solnetNet) socks(c net.Conn) {
	defer c.Close()
	if !sn.d.sameUserConn(c) {
		sn.d.log.Info("solnet: refused a proxy client of another OS user (or the OS cannot tell)")
		return
	}
	_ = c.SetDeadline(time.Now().Add(socksHandshakeTimeout))
	// Greeting: VER NMETHODS METHODS...; only "no authentication" (the OS user is the gate).
	var hdr [2]byte
	if _, err := io.ReadFull(c, hdr[:]); err != nil || hdr[0] != 5 {
		return
	}
	methods := make([]byte, hdr[1])
	if _, err := io.ReadFull(c, methods); err != nil {
		return
	}
	noAuth := false
	for _, m := range methods {
		noAuth = noAuth || m == 0
	}
	if !noAuth {
		_, _ = c.Write([]byte{5, 0xff})
		return
	}
	if _, err := c.Write([]byte{5, 0}); err != nil {
		return
	}
	// Request: VER CMD RSV ATYP DST.ADDR DST.PORT.
	var req [4]byte
	if _, err := io.ReadFull(c, req[:]); err != nil || req[0] != 5 {
		return
	}
	var host string
	switch req[3] {
	case 1: // IPv4: never on Solnet
		_, _ = io.ReadFull(c, make([]byte, 6))
		socksReply(c, socksNotAllowed)
		return
	case 3:
		var n [1]byte
		if _, err := io.ReadFull(c, n[:]); err != nil {
			return
		}
		name := make([]byte, n[0])
		if _, err := io.ReadFull(c, name); err != nil {
			return
		}
		host = string(name)
	case 4:
		var a [16]byte
		if _, err := io.ReadFull(c, a[:]); err != nil {
			return
		}
		host = net.IP(a[:]).String()
	default:
		socksReply(c, socksBadAddrType)
		return
	}
	var pb [2]byte
	if _, err := io.ReadFull(c, pb[:]); err != nil {
		return
	}
	if req[1] != 1 { // CONNECT only
		socksReply(c, socksBadCommand)
		return
	}
	port := int(binary.BigEndian.Uint16(pb[:]))
	if strings.EqualFold(strings.TrimSuffix(host, "."), solnetHomeHost) {
		if port != 80 || sn.d.UIPort() <= 0 {
			socksReply(c, socksNotAllowed)
			return
		}
		if socksReply(c, socksOK) == nil {
			serveSolnetHome(c, sn.d.UIURL())
		}
		return
	}
	ctx, cancel := context.WithTimeout(sn.d.ctx, solnetDialTimeout)
	up, err := sn.d.solnetDial(ctx, host, port)
	cancel()
	if err != nil {
		code := byte(socksFailure)
		var se *sol.Error
		if errors.As(err, &se) {
			switch se.Code {
			case "bad_request":
				code = socksNotAllowed
			case "not_found":
				code = socksUnreachable
			case "unavailable":
				code = socksUnreachable
				if strings.HasPrefix(se.Message, "connection refused") {
					code = socksRefused
				}
			}
		}
		socksReply(c, code)
		return
	}
	defer up.Close()
	if socksReply(c, socksOK) != nil {
		return
	}
	_ = c.SetDeadline(time.Time{})
	halfSplice(c, up)
}

// socksReply sends a reply with an empty IPv6 bound address.
func socksReply(c net.Conn, code byte) error {
	b := make([]byte, 4+16+2)
	b[0], b[1], b[3] = 5, code, 4
	_, err := c.Write(b)
	return err
}

// solnetHomeHost is a reserved local shortcut, never a device alias.
const solnetHomeHost = "home.sol"

// serveSolnetHome sends a one-shot redirect, not an admin reverse proxy. The
// browser reconnects to the real localhost UI as itself, keeping its session,
// origin and OS-user checks intact. The caller has gated the SOCKS connection.
func serveSolnetHome(c net.Conn, localUI string) {
	servePrivateLanding(c, localUI, nil)
}

func servePrivateLanding(c net.Conn, localUI string, service func(string) string) {
	req, err := http.ReadRequest(bufio.NewReader(io.LimitReader(c, 8192)))
	if err != nil {
		return
	}
	host := strings.TrimSuffix(strings.ToLower(req.Host), ":80")
	if (host != solnetHomeHost && service == nil) ||
		(req.Method != http.MethodGet && req.Method != http.MethodHead) ||
		req.RequestURI != "/" || req.ContentLength != 0 || len(req.TransferEncoding) != 0 ||
		req.Header.Get("Upgrade") != "" || req.Header.Get("Sec-Fetch-Site") == "cross-site" ||
		(req.Header.Get("Origin") != "" && req.Header.Get("Origin") != "http://"+host) {
		return
	}
	if host != solnetHomeHost {
		localUI = service(host)
		if localUI == "" {
			return
		}
	}
	_, _ = io.WriteString(c, "HTTP/1.1 302 Found\r\nLocation: "+localUI+"\r\nCache-Control: no-store\r\nContent-Length: 0\r\nConnection: close\r\n\r\n")
}

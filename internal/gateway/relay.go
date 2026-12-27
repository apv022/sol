package gateway

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha1" // RFC 6455 handshake challenge, never authentication.
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// Relay is a distinct exact-path route. Neither HTTP mode accepts upgrades.
// Only the edge may provide a dial function, bound to a single peer stream.
// At home and on overlays the only possible target is a fixed loopback port.
type Relay struct {
	Policy
	AccessHash string
	Port       int
	Overlay    bool
	Peer       func(context.Context) (net.Conn, error)
}

// Validate checks the exact route and requires a verifier for private relays.
// Overlay access has already been checked against the local credential file.
func (s Relay) Validate() error {
	p := s.Policy
	p.Mode = "read"
	if s.Overlay {
		if !overlayHost.MatchString(p.Domain) || s.Mode != "nostr" || s.AccessHash != "" || s.Peer != nil {
			return fmt.Errorf("invalid local relay policy")
		}
		return p.ValidateRoute()
	}
	if err := p.Validate(); err != nil {
		return err
	}
	switch s.Mode {
	case "nostr-private":
		if b, err := hex.DecodeString(s.AccessHash); err == nil && len(b) == 32 && hex.EncodeToString(b) == s.AccessHash {
			return nil
		}
	case "nostr-public":
		if s.AccessHash == "" {
			return nil
		}
	}
	return fmt.Errorf("private relay requires the exact SHA-256 access hash, public relay takes none")
}

func single(h http.Header, k string) string {
	v := h.Values(k)
	if len(v) != 1 {
		return ""
	}
	return v[0]
}
func upgrade(h http.Header) bool {
	return strings.EqualFold(single(h, "Upgrade"), "websocket") && strings.EqualFold(single(h, "Connection"), "upgrade")
}

const nip11 = "application/nostr+json"

func metadata(h http.Header) bool {
	if single(h, "Accept") != nip11 || len(h.Values("Upgrade")) != 0 {
		return false
	}
	for k := range h {
		if strings.HasPrefix(strings.ToLower(k), "sec-websocket-") {
			return false
		}
	}
	return true
}
func (s Relay) accepts(r *http.Request) bool {
	h := r.Header
	if s.Validate() != nil || r.Method != "GET" || r.Proto != "HTTP/1.1" || r.RequestURI != s.Prefix || r.URL.Path != s.Prefix || r.URL.RawPath != "" || r.URL.RawQuery != "" || r.URL.ForceQuery || r.URL.IsAbs() || r.URL.Host != "" || r.ContentLength != 0 || len(r.TransferEncoding) > 0 || len(r.Trailer) > 0 {
		return false
	}
	scheme := "https"
	if s.Overlay {
		scheme = "http"
		if r.Host != s.Domain && r.Host != s.Domain+":80" {
			return false
		}
	} else if !s.authority(r, s.Peer != nil) {
		return false
	}
	if origins := h.Values("Origin"); len(origins) > 0 && (len(origins) != 1 || origins[0] != scheme+"://"+r.Host) {
		return false
	}
	if sites := h.Values("Sec-Fetch-Site"); len(sites) > 0 && (len(sites) != 1 || sites[0] != "same-origin" && sites[0] != "none") {
		return false
	}
	for _, k := range []string{"Content-Length", "Expect", "Authorization", "Proxy-Authorization", "Sec-WebSocket-Protocol", "Sec-WebSocket-Accept", "Trailer"} {
		if len(h.Values(k)) > 0 {
			return false
		}
	}
	if !metadata(h) {
		if !upgrade(h) || single(h, "Sec-WebSocket-Version") != "13" {
			return false
		}
		key := single(h, "Sec-WebSocket-Key")
		if b, err := base64.StdEncoding.DecodeString(key); err != nil || len(b) != 16 || base64.StdEncoding.EncodeToString(b) != key {
			return false
		}
	}
	if s.AccessHash == "" {
		return len(h.Values("X-Sol-Access")) == 0
	}
	token := single(h, "X-Sol-Access")
	b, err := hex.DecodeString(token)
	if err != nil || len(b) != 32 || hex.EncodeToString(b) != token {
		return false
	}
	sum := sha256.Sum256([]byte(token))
	return subtle.ConstantTimeCompare([]byte(hex.EncodeToString(sum[:])), []byte(s.AccessHash)) == 1
}

func acceptKey(key string) string {
	sum := sha1.Sum([]byte(key + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"))
	return base64.StdEncoding.EncodeToString(sum[:])
}

func (s Relay) request(r *http.Request) *http.Request {
	req := &http.Request{Method: "GET", Host: r.Host, URL: &url.URL{Path: s.Prefix}, Header: make(http.Header)}
	if origin := r.Header.Get("Origin"); origin != "" {
		req.Header.Set("Origin", origin)
	}
	if s.Peer != nil && s.AccessHash != "" {
		req.Header.Set("X-Sol-Access", r.Header.Get("X-Sol-Access"))
	}
	return req
}

// NIP-11 uses the identical grant and path. Return only a bounded JSON object,
// never an HTML page, redirect, cookies, response headers or upstream error.
func (s Relay) info(c net.Conn, r *http.Request) []byte {
	req := s.request(r)
	req.Header.Set("Accept", nip11)
	req.Close = true
	if req.Write(c) != nil {
		return nil
	}
	limit := &io.LimitedReader{R: c, N: 16 << 10}
	resp, err := http.ReadResponse(bufio.NewReader(limit), req)
	if err != nil || resp.StatusCode != 200 || single(resp.Header, "Content-Type") != nip11 {
		return nil
	}
	limit.N = 65537
	data, err := io.ReadAll(io.LimitReader(resp.Body, 65537))
	if err != nil || len(data) > 65536 || !utf8.Valid(data) || !json.Valid(data) || !bytes.HasPrefix(bytes.TrimSpace(data), []byte("{")) {
		return nil
	}
	return data
}

// Rebuild each handshake. No cookies, extension negotiation, forwarded
// identity, redirects, error bodies or server headers cross this boundary.
func (s Relay) handshake(c net.Conn, r *http.Request) (*bufio.Reader, bool) {
	nonce := make([]byte, 16)
	rand.Read(nonce)
	key := base64.StdEncoding.EncodeToString(nonce)
	req := s.request(r)
	req.Header.Set("Connection", "Upgrade")
	req.Header.Set("Upgrade", "websocket")
	req.Header.Set("Sec-WebSocket-Key", key)
	req.Header.Set("Sec-WebSocket-Version", "13")
	if req.Write(c) != nil {
		return nil, false
	}
	limit := &io.LimitedReader{R: c, N: 16 << 10}
	br := bufio.NewReader(limit)
	resp, err := http.ReadResponse(br, req)
	if err != nil || resp.Proto != "HTTP/1.1" || resp.StatusCode != 101 || !upgrade(resp.Header) || single(resp.Header, "Sec-WebSocket-Accept") != acceptKey(key) || len(resp.TransferEncoding) > 0 {
		return nil, false
	}
	for _, k := range []string{"Content-Length", "Sec-WebSocket-Extensions", "Sec-WebSocket-Protocol", "Trailer"} {
		if len(resp.Header.Values(k)) != 0 {
			return nil, false
		}
	}
	limit.N = 1 << 62
	return br, true
}

// ServeHTTP reserves a finite session and closes both hijacked connections
// on revocation, timeout or either direction exiting.
func (s Relay) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !s.accepts(r) {
		http.Error(w, "relay request denied", 403)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), maxStream)
	defer cancel()
	setup, stop := context.WithTimeout(ctx, 10*time.Second)
	defer stop()
	var up net.Conn
	var err error
	if s.Peer != nil {
		up, err = s.Peer(setup)
	} else if s.Port > 0 && s.Port <= 65535 {
		up, err = (&net.Dialer{}).DialContext(setup, "tcp4", "127.0.0.1:"+strconv.Itoa(s.Port))
	}
	if err != nil || up == nil {
		http.Error(w, "relay unavailable", 502)
		return
	}
	defer up.Close()
	release := context.AfterFunc(ctx, func() { up.Close() })
	defer release()
	deadline, _ := setup.Deadline()
	up.SetDeadline(deadline)
	if metadata(r.Header) {
		data := s.info(up, r)
		if data == nil || setup.Err() != nil {
			http.Error(w, "relay information unavailable", 502)
			return
		}
		w.Header().Set("Content-Type", nip11)
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Write(data)
		return
	}
	br, ok := s.handshake(up, r)
	if !ok || setup.Err() != nil {
		http.Error(w, "relay unavailable", 502)
		return
	}
	client, rw, err := http.NewResponseController(w).Hijack()
	if err != nil {
		return
	}
	if record, ok := w.(interface{ RecordUpgrade() }); ok {
		record.RecordUpgrade()
	}
	defer client.Close()
	disconnect := context.AfterFunc(ctx, func() { client.Close() })
	defer disconnect()
	client.SetDeadline(deadline)
	if _, err = fmt.Fprintf(rw, "HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: websocket\r\nSec-WebSocket-Accept: %s\r\n\r\n", acceptKey(r.Header.Get("Sec-WebSocket-Key"))); err != nil || rw.Flush() != nil {
		return
	}
	finished := make(chan struct{}, 2)
	go func() { relayFrames(client, rw.Reader, up, true); finished <- struct{}{} }()
	go func() { relayFrames(up, br, client, false); finished <- struct{}{} }()
	<-finished
	cancel()
	<-finished
}

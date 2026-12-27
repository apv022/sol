package gateway

import (
	"bufio"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func securityUpgrade() *http.Request {
	r := httptest.NewRequest(http.MethodGet, "/relay", nil)
	r.Host = "relay.example.org"
	r.TLS = &tls.ConnectionState{ServerName: r.Host}
	r.Header.Set("Origin", "https://"+r.Host)
	r.Header.Set("Upgrade", "websocket")
	r.Header.Set("Connection", "Upgrade")
	r.Header.Set("Sec-WebSocket-Version", "13")
	r.Header.Set("Sec-WebSocket-Key", "dGhlIHNhbXBsZSBub25jZQ==")
	return r
}

type earlyDisconnect struct {
	*httptest.ResponseRecorder
	conn    net.Conn
	counted int
}

func (w *earlyDisconnect) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	return w.conn, bufio.NewReadWriter(bufio.NewReader(w.conn), bufio.NewWriter(w.conn)), nil
}
func (w *earlyDisconnect) RecordUpgrade() { w.counted++ }

// Once Hijack succeeds, net/http will never send StateClosed. Losing the
// downstream before Flush must still release the console's occupied slot.
func TestRelayCountsHijackOnFailedFlush(t *testing.T) {
	incoming, closed := net.Pipe()
	closed.Close()
	defer incoming.Close()
	w := &earlyDisconnect{ResponseRecorder: httptest.NewRecorder(), conn: incoming}
	up, backend := net.Pipe()
	defer up.Close()
	defer backend.Close()
	backend.SetDeadline(time.Now().Add(3 * time.Second))
	defer func() {
		if w.counted != 1 {
			t.Errorf("counted %d hijacks, want exactly one", w.counted)
		}
	}()
	r := securityUpgrade()
	for _, k := range []string{"Cookie", "X-Forwarded-For", "X-Sol-User", "Sec-WebSocket-Extensions"} {
		r.Header.Set(k, "private")
	}
	relay := Relay{Policy: Policy{Domain: r.Host, Prefix: r.URL.Path, Mode: "nostr-public"}, Peer: func(context.Context) (net.Conn, error) { return up, nil }}
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		defer backend.Close()
		req, err := http.ReadRequest(bufio.NewReader(backend))
		if err != nil {
			t.Error("missing outbound handshake")
			return
		}
		for _, fields := range req.Header {
			if strings.Contains(strings.Join(fields, " "), "private") {
				t.Error("client-only header reached relay")
			}
		}
		key := req.Header.Get("Sec-WebSocket-Key")
		if key == "" || key == r.Header.Get("Sec-WebSocket-Key") {
			t.Error("missing fresh challenge")
		}
		_, err = fmt.Fprintf(backend, "HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: websocket\r\nSec-WebSocket-Accept: %s\r\n\r\n", acceptKey(key))
		if err != nil {
			t.Error("handshake failed")
			return
		}
		if _, err = backend.Read(make([]byte, 1)); err != io.EOF {
			t.Error("peer survived failed flush")
		}
	}()
	relay.ServeHTTP(w, r)
	<-finished
}

func TestRelayPrivateBoundaryBeforeDial(t *testing.T) {
	const token = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	relay := Relay{Policy: Policy{Domain: "relay.example.org", Prefix: "/relay", Mode: "nostr-private"}, AccessHash: fmt.Sprintf("%x", sha256.Sum256([]byte(token))), Peer: func(context.Context) (net.Conn, error) { t.Fatal("dialed on denial"); return nil, nil }}
	valid := func() *http.Request {
		r := securityUpgrade()
		r.Header.Set("X-Sol-Access", token)
		return r
	}
	if !relay.accepts(valid()) {
		t.Fatal("valid private handshake rejected")
	}
	for name, change := range map[string]func(*http.Request){
		"anonymous":           func(r *http.Request) { r.Header.Del("X-Sol-Access") },
		"duplicate":           func(r *http.Request) { r.Header.Add("X-Sol-Access", token) },
		"digest":              func(r *http.Request) { r.Header.Set("X-Sol-Access", relay.AccessHash) },
		"sni":                 func(r *http.Request) { r.TLS.ServerName = "other.example.org" },
		"ambiguous origin":    func(r *http.Request) { r.Header.Add("Origin", "null") },
		"cross site":          func(r *http.Request) { r.Header.Set("Sec-Fetch-Site", "cross-site") },
		"nested":              func(r *http.Request) { r.RequestURI = "/relay/sub"; r.URL.Path = r.RequestURI },
		"query":               func(r *http.Request) { r.URL.ForceQuery = true; r.RequestURI += "?" },
		"auth":                func(r *http.Request) { r.Header.Set("Authorization", "Bearer application") },
		"protocol":            func(r *http.Request) { r.Header.Set("Sec-WebSocket-Protocol", "private") },
		"mixed":               func(r *http.Request) { r.Header.Set("Connection", "upgrade,keep-alive") },
		"framing":             func(r *http.Request) { r.TransferEncoding = []string{"chunked"} },
		"duplicate challenge": func(r *http.Request) { r.Header.Add("Sec-WebSocket-Key", r.Header.Get("Sec-WebSocket-Key")) },
	} {
		t.Run(name, func(t *testing.T) {
			r := valid()
			change(r)
			w := httptest.NewRecorder()
			relay.ServeHTTP(w, r)
			if w.Code != 403 || strings.Contains(w.Body.String(), token) {
				t.Fatal("unsafe denial")
			}
		})
	}
}

// The local application receives neither the access token nor a browser
// identity. Reject negotiation of protocols or compression by the backend.
func TestRelayOriginRefusesUpstreamExtensions(t *testing.T) {
	r := securityUpgrade()
	r.TLS = nil
	r.Header.Set("X-Sol-Access", "synthetic")
	r.Header.Set("Cookie", "sol_session=synthetic")
	for _, unsupported := range []string{"Sec-WebSocket-Protocol: test", "Sec-WebSocket-Extensions: permessage-deflate", "Content-Length: 1"} {
		local, backend := net.Pipe()
		backend.SetDeadline(time.Now().Add(3 * time.Second))
		local.SetDeadline(time.Now().Add(3 * time.Second))
		finished := make(chan struct{})
		go func() {
			defer close(finished)
			defer backend.Close()
			req, err := http.ReadRequest(bufio.NewReader(backend))
			if err != nil {
				t.Error("missing handshake")
				return
			}
			if req.Header.Get("X-Sol-Access") != "" || req.Header.Get("Cookie") != "" {
				t.Error("application received credential")
			}
			if _, err := fmt.Fprintf(backend, "HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: websocket\r\nSec-WebSocket-Accept: %s\r\n%s\r\n\r\n", acceptKey(req.Header.Get("Sec-WebSocket-Key")), unsupported); err != nil {
				t.Error("backend response failed")
			}
		}()
		relay := Relay{Policy: Policy{Domain: r.Host, Prefix: r.URL.Path, Mode: "nostr-private"}}
		_, ok := relay.handshake(local, r)
		local.Close()
		<-finished
		if ok {
			t.Errorf("accepted %s", unsupported)
		}
	}
}

// An invalid final fragment must never leak the valid-looking first bytes.
// Exercise the frame parser independently from the network handshake.
func TestRelayCompleteMessageBeforeForward(t *testing.T) {
	for name, tc := range map[string]struct{ input, want string }{
		"valid continuation":      {"\x01\x01[\x80\x01]", "\x81\x02[]"},
		"interleaved ping":        {"\x01\x01[\x89\x01?\x80\x01]", "\x89\x01?\x81\x02[]"},
		"unfinished":              {"\x01\x02[]", ""},
		"bad utf8":                {"\x01\x02[\"\x80\x03\xff\"]", ""},
		"trailing payload":        {"\x01\x02[]\x80\x01!", ""},
		"object":                  {"\x81\x02{}", ""},
		"binary":                  {"\x82\x02[]", ""},
		"compressed":              {"\xc1\x02[]", ""},
		"masked server":           {"\x81\x82\x00\x00\x00\x00[]", ""},
		"noncanonical":            {"\x81\x7e\x00\x02[]", ""},
		"unexpected continuation": {"\x80\x02[]", ""},
		"fragmented control":      {"\x09\x01?", ""},
		"invalid close":           {"\x88\x02\x03\xed", ""},
	} {
		t.Run(name, func(t *testing.T) {
			local, other := net.Pipe()
			defer local.Close()
			defer other.Close()
			var out securitySink
			relayFrames(local, strings.NewReader(tc.input), &out, false)
			if out.buf.String() != tc.want {
				t.Fatal("unexpected forwarded bytes")
			}
		})
	}
}

type securitySink struct {
	net.Conn
	buf strings.Builder
}

func (w *securitySink) Write(b []byte) (int, error)      { return w.buf.Write(b) }
func (w *securitySink) SetWriteDeadline(time.Time) error { return nil }

func TestRelayBounds(t *testing.T) {
	for name, body := range map[string]string{
		"over":              "\x81\x7f\x00\x00\x00\x00\x00\x04\x00\x01",
		"fragment overflow": "\x01\x7f\x00\x00\x00\x00\x00\x04\x00\x00" + strings.Repeat(" ", maxMessage) + "\x80\x01!",
		"excess frames":     strings.Repeat("\x89\x00", 129),
	} {
		t.Run(name, func(t *testing.T) {
			c, other := net.Pipe()
			defer c.Close()
			defer other.Close()
			var out securitySink
			relayFrames(c, strings.NewReader(body), &out, false)
			want := 0
			if name == "excess frames" {
				want = 128 * 2
			}
			if out.buf.Len() != want {
				t.Fatal(out.buf.Len(), "bytes through")
			}
		})
	}
}

func TestRelayInfoExactGrant(t *testing.T) {
	s := Relay{Policy: Policy{"relay.example.org", "/relay", "nostr-private"}, AccessHash: fmt.Sprintf("%x", sha256.Sum256([]byte(strings.Repeat("a", 64)))), Port: 80}
	r := httptest.NewRequest("GET", "/relay", nil)
	r.Host = s.Domain
	r.Header.Set("Accept", nip11)
	if s.accepts(r) {
		t.Fatal("anonymous metadata")
	}
	r.Header.Set("X-Sol-Access", strings.Repeat("a", 64))
	if !s.accepts(r) {
		t.Fatal("authorized metadata refused")
	}
	r.Header.Set("Sec-WebSocket-Key", "invalid")
	if s.accepts(r) {
		t.Fatal("ambiguous handshake")
	}
	r.Header.Del("Sec-WebSocket-Key")
	for _, tc := range []struct {
		status, kind, data string
		ok                 bool
	}{
		{"200 OK", nip11, `{"name":"fixture"}`, true},
		{"301 Moved", nip11, "{}", false},
		{"200 OK", "text/html", "{}", false},
		{"200 OK", nip11, "[]", false},
		{"200 OK", nip11, "{}" + strings.Repeat(" ", 65535), false},
	} {
		c, back := net.Pipe()
		c.SetDeadline(time.Now().Add(3 * time.Second))
		go func() {
			defer back.Close()
			req, err := http.ReadRequest(bufio.NewReader(back))
			if err != nil || req.Header.Get("X-Sol-Access") != "" || req.Header.Get("Accept") != nip11 {
				return
			}
			fmt.Fprintf(back, "HTTP/1.1 %s\r\nContent-Type: %s\r\nContent-Length: %d\r\n\r\n%s", tc.status, tc.kind, len(tc.data), tc.data)
		}()
		b := s.info(c, r)
		c.Close()
		if (b != nil) != tc.ok {
			t.Fatal(tc.status, tc.kind, len(tc.data))
		}
	}
}

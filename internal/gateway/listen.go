package gateway

import (
	"crypto/tls"
	"errors"
	"io"
	"log"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"os"
	"strings"
	"sync"
	"time"
)

const (
	maxBody   = 2 << 30
	maxHeader = 32 << 10
	maxStream = 15 * time.Minute
)

var badCert = errors.New("check the certificate name, dates, PEM pair and owner-only private key permissions")

// Read fresh files on handshake so an atomic renewal needs no restart.
// Session tickets are disabled to recheck route and certificate on reconnect.
func readPEM(file string, key bool) ([]byte, error) {
	const maxPEM = 1 << 20
	st, err := os.Stat(file)
	if err != nil || !st.Mode().IsRegular() {
		return nil, badCert
	}
	f, err := os.Open(file)
	if err != nil {
		return nil, badCert
	}
	defer f.Close()
	st, err = f.Stat()
	if err != nil || !st.Mode().IsRegular() || st.Size() > maxPEM || st.Mode().Perm()&0022 != 0 || key && st.Mode().Perm()&0077 != 0 {
		return nil, badCert
	}
	data, err := io.ReadAll(io.LimitReader(f, maxPEM+1))
	if err != nil || len(data) > maxPEM {
		return nil, badCert
	}
	return data, nil
}
func certificate(name, certFile, keyFile string) (*tls.Certificate, error) {
	cert, err := readPEM(certFile, false)
	if err != nil {
		return nil, err
	}
	key, err := readPEM(keyFile, true)
	if err != nil {
		return nil, err
	}
	pair, err := tls.X509KeyPair(cert, key)
	if err != nil || pair.Leaf == nil {
		return nil, badCert
	}
	now := time.Now()
	if now.Before(pair.Leaf.NotBefore) || !now.Before(pair.Leaf.NotAfter) || name != "" && pair.Leaf.VerifyHostname(name) != nil {
		return nil, badCert
	}
	return &pair, nil
}

// ValidateCertificate checks the local PEM pair and returns leaf expiration.
// Public clients still need to trust the issuer and verify the complete chain.
func ValidateCertificate(domain, certFile, keyFile string) (time.Time, error) {
	if !domainOK(domain) {
		return time.Time{}, badCert
	}
	pair, err := certificate(domain, certFile, keyFile)
	if err != nil {
		return time.Time{}, err
	}
	return pair.Leaf.NotAfter, nil
}

// Listen prepares a TLS server for a static certificate path. The caller owns
// the listener and calls srv.Serve(ln). Use Policy.Wrap(handler,true) at the edge.
func Listen(addr, certFile, keyFile string, handler http.Handler) (*http.Server, net.Listener, error) {
	if _, err := certificate("", certFile, keyFile); err != nil {
		return nil, nil, err
	}
	return ListenRoutes(addr, func(string) (string, string, bool) { return certFile, keyFile, true }, handler)
}

// ListenRoutes creates a bounded HTTPS listener. Lookup must return only an
// enabled route's configured files for the exact lowercase SNI name. The HTTP
// handler must recheck route liveness and apply Policy.Wrap on every request.
func ListenRoutes(addr string, lookup func(sni string) (cert, key string, ok bool), handler http.Handler) (*http.Server, net.Listener, error) {
	if lookup == nil || handler == nil {
		return nil, nil, errors.New("missing gateway routes")
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, nil, err
	}
	lim := &limitedListener{Listener: ln, clients: map[netip.Addr]*client{}}
	cfg := &tls.Config{
		MinVersion:             tls.VersionTLS12,
		SessionTicketsDisabled: true,
		NextProtos:             []string{"http/1.1"},
		GetCertificate: func(hello *tls.ClientHelloInfo) (*tls.Certificate, error) {
			name := strings.ToLower(hello.ServerName)
			if !domainOK(name) {
				return nil, badCert
			}
			cert, key, ok := lookup(name)
			if !ok {
				return nil, badCert
			}
			return certificate(name, cert, key)
		},
	}
	srv := &http.Server{
		Handler: lim.access(handler), TLSConfig: cfg, DisableGeneralOptionsHandler: true,
		ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 45 * time.Second,
		ReadTimeout: maxStream, WriteTimeout: maxStream, MaxHeaderBytes: maxHeader,
		ErrorLog: log.New(io.Discard, "", 0),
	}
	return srv, tls.NewListener(lim, cfg), nil
}

// Bound live sockets before TLS work, including clients that never handshake.
// A token bucket charges separate rates for TLS connections and HTTP requests.
type limitedListener struct {
	net.Listener
	mu      sync.Mutex
	clients map[netip.Addr]*client
	sweep   time.Time
	active  int
}
type client struct {
	active             int
	seen               time.Time
	connects, requests float64
}

func source(remote string) netip.Addr {
	p, err := netip.ParseAddrPort(remote)
	if err != nil {
		return netip.Addr{}
	}
	a := p.Addr().Unmap()
	if a.Is6() {
		return netip.PrefixFrom(a, 64).Masked().Addr()
	}
	return a
}

func (l *limitedListener) admit(ip netip.Addr, connect bool, now time.Time) *client {
	l.mu.Lock()
	defer l.mu.Unlock()
	if !ip.IsValid() || connect && l.active >= 96 {
		return nil
	}
	if !now.Before(l.sweep) {
		for k, c := range l.clients {
			if c.active == 0 && now.Sub(c.seen) > time.Minute {
				delete(l.clients, k)
			}
		}
		l.sweep = now.Add(10 * time.Second)
	}
	c := l.clients[ip]
	if c == nil {
		if len(l.clients) >= 4096 {
			return nil
		}
		c = &client{seen: now, connects: 24, requests: 60}
		l.clients[ip] = c
	}
	elapsed := max(0, now.Sub(c.seen).Seconds())
	c.seen = now
	c.connects = min(24, c.connects+elapsed*4)
	c.requests = min(60, c.requests+elapsed*20)
	if connect {
		if c.connects < 1 || c.active >= 24 {
			return nil
		}
		c.connects--
		l.active++
		c.active++
	} else {
		if c.requests < 1 {
			return nil
		}
		c.requests--
	}
	return c
}

type limitedConn struct {
	net.Conn
	release func()
}

func (c *limitedConn) Close() error {
	err := c.Conn.Close()
	c.release()
	return err
}
func (l *limitedListener) Accept() (net.Conn, error) {
	for {
		conn, err := l.Listener.Accept()
		if err != nil {
			return nil, err
		}
		c := l.admit(source(conn.RemoteAddr().String()), true, time.Now())
		if c == nil {
			conn.Close()
			continue
		}
		return &limitedConn{conn, sync.OnceFunc(func() {
			l.mu.Lock()
			l.active--
			c.active--
			l.mu.Unlock()
		})}, nil
	}
}

type result struct {
	http.ResponseWriter
	status int
	bytes  int64
}

func (r *result) WriteHeader(n int) {
	if r.status == 0 && n >= 200 {
		r.status = n
	}
	r.ResponseWriter.WriteHeader(n)
}
func (r *result) Write(p []byte) (int, error) {
	if r.status == 0 {
		r.status = http.StatusOK
	}
	n, e := r.ResponseWriter.Write(p)
	r.bytes += int64(n)
	return n, e
}
func (r *result) RecordUpgrade()              { r.status = 101 }
func (r *result) Unwrap() http.ResponseWriter { return r.ResponseWriter }

func (l *limitedListener) access(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		if l.admit(source(r.RemoteAddr), false, start) == nil {
			w.Header().Set("Retry-After", "1")
			http.Error(w, "too many requests", 429)
			return
		}
		res := &result{ResponseWriter: w}
		defer func() {
			// Neither method, Host, URL, headers nor upstream errors are log-safe.
			slog.Info("gateway request", "status", res.status, "bytes", res.bytes, "ms", time.Since(start).Milliseconds())
		}()
		next.ServeHTTP(res, r)
	})
}

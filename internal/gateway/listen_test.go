package gateway

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func writeCert(t *testing.T, dir, name string, serial int64, expires time.Time) (string, string, *x509.CertPool) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	leaf := &x509.Certificate{SerialNumber: big.NewInt(serial), DNSNames: []string{name}, Subject: pkix.Name{CommonName: name}, NotBefore: expires.Add(-2 * time.Hour), NotAfter: expires, IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	cert, err := x509.CreateCertificate(rand.Reader, leaf, leaf, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	a, b := filepath.Join(dir, "chain.pem"), filepath.Join(dir, "key.pem")
	data := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert})
	if err = os.WriteFile(a, data, 0600); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(b, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: der}), 0600); err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(data) {
		t.Fatal("invalid test root")
	}
	return a, b, roots
}

func edgeServer(t *testing.T, p Policy, backend *httptest.Server) (*http.Client, string) {
	t.Helper()
	a, b, roots := writeCert(t, t.TempDir(), p.Domain, 1, time.Now().Add(time.Hour))
	h := p.Wrap(p.Wrap(Origin(backend.Listener.Addr().(*net.TCPAddr).Port), false), true)
	srv, ln, err := Listen("127.0.0.1:0", a, b, h)
	if err != nil {
		t.Fatal(err)
	}
	go srv.Serve(ln)
	t.Cleanup(func() { srv.Close() })
	tr := &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots}, DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "tcp", ln.Addr().String())
	}}
	t.Cleanup(tr.CloseIdleConnections)
	return &http.Client{Transport: tr, Timeout: 20 * time.Second}, "https://" + net.JoinHostPort(p.Domain, portString(ln))
}

func portString(ln net.Listener) string {
	_, port, _ := net.SplitHostPort(ln.Addr().String())
	return port
}

func TestTLS(t *testing.T) {
	dir := t.TempDir()
	expiry := time.Now().Add(time.Hour)
	a, b, roots := writeCert(t, dir, read.Domain, 1, expiry)
	if _, err := ValidateCertificate("wrong.test", a, b); err == nil {
		t.Fatal("wrong certificate")
	}
	if got, err := ValidateCertificate(read.Domain, a, b); err != nil || got.Unix() != expiry.Unix() {
		t.Fatal("certificate dates")
	}
	lookup := func(domain string) (string, string, bool) { return a, b, domain == read.Domain }
	srv, ln, err := ListenRoutes("127.0.0.1:0", lookup, read.Wrap(http.NotFoundHandler(), true))
	if err != nil {
		t.Fatal(err)
	}
	go srv.Serve(ln)
	defer srv.Close()
	dial := func(domain string, want int64) {
		c, e := tls.DialWithDialer(&net.Dialer{Timeout: 3 * time.Second}, "tcp", ln.Addr().String(), &tls.Config{RootCAs: roots, ServerName: domain})
		if e != nil {
			if want != 0 {
				t.Fatal(e)
			}
			return
		}
		defer c.Close()
		if want == 0 || c.ConnectionState().PeerCertificates[0].SerialNumber.Int64() != want {
			t.Error("unexpected serving certificate")
		}
	}
	dial(read.Domain, 1)
	dial("wrong.test", 0)
	_, _, roots = writeCert(t, dir, read.Domain, 2, expiry)
	dial(read.Domain, 2)
	if err = os.Chmod(b, 0644); err != nil {
		t.Fatal(err)
	}
	dial(read.Domain, 0)
	if err = os.Chmod(b, 0600); err != nil {
		t.Fatal(err)
	}
	_, _, roots = writeCert(t, dir, read.Domain, 3, time.Now().Add(-time.Minute))
	if _, err = ValidateCertificate(read.Domain, a, b); err == nil {
		t.Fatal("expired certificate")
	}
	dial(read.Domain, 0)
	if err = os.Remove(b); err != nil {
		t.Fatal(err)
	}
	dial(read.Domain, 0)
}

func TestRateLimits(t *testing.T) {
	l := &limitedListener{clients: map[netip.Addr]*client{}}
	ip := source("[2001:db8::1]:1234")
	if ip != source("[2001:db8::2]:443") {
		t.Fatal("IPv6 source bypass")
	}
	now := time.Now()
	for i := 0; i < 60; i++ {
		if l.admit(ip, false, now) == nil {
			t.Fatal("unexpected limit")
		}
	}
	if l.admit(ip, false, now) != nil || l.admit(ip, false, now.Add(time.Second)) == nil {
		t.Fatal("request budget")
	}
	for i := 0; i < 24; i++ {
		if l.admit(ip, true, now) == nil {
			t.Fatal("unexpected connection limit")
		}
	}
	if l.admit(ip, true, now) != nil || l.admit(source("127.0.0.1:1"), true, now) == nil {
		t.Fatal("connection budget")
	}
}

// A new request on a TLS connection must not select another grant by Host,
// even if both hostnames are valid and share a socket.
func TestVirtualHosts(t *testing.T) {
	second := Policy{"other.example.test", "/docs", "read"}
	a, b, roots := writeCert(t, t.TempDir(), read.Domain, 1, time.Now().Add(time.Hour))
	c, d, _ := writeCert(t, t.TempDir(), second.Domain, 2, time.Now().Add(time.Hour))
	other, err := os.ReadFile(c)
	if err != nil || !roots.AppendCertsFromPEM(other) {
		t.Fatal("test root")
	}
	lookup := func(name string) (string, string, bool) {
		switch name {
		case read.Domain:
			return a, b, true
		case second.Domain:
			return c, d, true
		}
		return "", "", false
	}
	edge, ln, err := ListenRoutes("127.0.0.1:0", lookup, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := read
		if r.TLS.ServerName == second.Domain {
			p = second
		}
		p.Wrap(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) }), true).ServeHTTP(w, r)
	}))
	if err != nil {
		t.Fatal(err)
	}
	go edge.Serve(ln)
	defer edge.Close()
	for _, tc := range []struct {
		domain, host, path string
		want               int
	}{
		{read.Domain, read.Domain, "/team", 204},
		{second.Domain, second.Domain, "/docs", 204},
		{read.Domain, second.Domain, "/team", 421},
		{second.Domain, second.Domain + ":1", "/docs", 421},
		{second.Domain, second.Domain, "/team", 400},
	} {
		tr := &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots, ServerName: tc.domain}}
		client := &http.Client{Transport: tr, Timeout: 5 * time.Second}
		req, _ := http.NewRequest("GET", "https://"+ln.Addr().String()+tc.path, nil)
		req.Host = tc.host
		res, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		tr.CloseIdleConnections()
		if res.StatusCode != tc.want {
			t.Errorf("%+v got %d", tc, res.StatusCode)
		}
	}
}

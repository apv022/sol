//go:build linux

package e2e

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	sold "github.com/apv022/sol/internal/daemon"
	"github.com/apv022/sol/internal/identity"
)

func gatewayCert(t *testing.T, dir, domain string) *x509.CertPool {
	t.Helper()
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	c := &x509.Certificate{SerialNumber: big.NewInt(17), DNSNames: []string{domain}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, err := x509.CreateCertificate(rand.Reader, c, c, pub, key)
	if err != nil {
		t.Fatal(err)
	}
	k, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	cert := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	dir = filepath.Join(dir, "gateway-certs", domain)
	if err = os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	for f, b := range map[string][]byte{"fullchain.pem": cert, "privkey.pem": pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: k})} {
		if err = os.WriteFile(filepath.Join(dir, f), b, 0600); err != nil {
			t.Fatal(err)
		}
	}
	pool := x509.NewCertPool()
	pool.AppendCertsFromPEM(cert)
	return pool
}

func TestPublicGateway(t *testing.T) {
	home := startNode(t, sold.InitOptions{Name: "Origin", Device: "Desk"}, nil)
	edge := startNode(t, sold.InitOptions{Name: "Gateway", Device: "Cloud"}, nil)
	pairNodes(t, edge, home)
	waitSession(t, edge, home)
	domain := "code.example.test"
	closed := make(chan struct{})
	data := bytes.Repeat([]byte("test-body"), 1<<19)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer synthetic" {
			w.WriteHeader(401)
			return
		}
		if !strings.HasPrefix(r.Host, domain+":") || r.Header.Get("X-Forwarded-Proto") != "https" || r.Header.Get("X-Forwarded-For") != "" || r.Header.Get("X-Sol-Person") != "" {
			w.WriteHeader(418)
			return
		}
		switch r.URL.Path {
		case "/site/hold":
			w.Write([]byte("start"))
			w.(http.Flusher).Flush()
			select {
			case <-r.Context().Done():
				close(closed)
			case <-time.After(15 * time.Second):
			}
		case "/site/large":
			w.Write(data)
		default:
			io.WriteString(w, "public page")
		}
	}))
	defer upstream.Close()
	port := upstream.Listener.Addr().(*net.TCPAddr).Port
	name := "site"
	register := func() {
		c, err := sold.Connect(home.Dir())
		if err != nil {
			t.Fatal(err)
		}
		if err = c.Do(t.Context(), "POST", "/admin/v1/services", sold.Service{Name: name, Port: port, HTTP: true}, nil); err != nil {
			t.Fatal(err)
		}
	}
	register()
	must := func(d *sold.Daemon, op string, args any) string {
		t.Helper()
		raw, err := act(d, "sol.gateway."+op, args)
		if err != nil {
			t.Fatalf("%s: %v", op, err)
		}
		return string(raw)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close()
	origin := map[string]string{"role": "origin", "domain": domain, "confirm": domain, "service": name, "prefix": "/site", "mode": "read", "peer": edge.PersonID(), "device": edge.DeviceID()}
	gw := map[string]string{"role": "edge", "domain": domain, "confirm": domain, "service": name, "prefix": "/site", "mode": "read", "peer": home.PersonID(), "device": home.DeviceID(), "listen": addr}
	arg := map[string]string{"domain": domain}
	if !strings.Contains(must(home, "status", nil), edge.DeviceID()) {
		t.Fatal("missing contact")
	}
	must(home, "set", origin)
	must(edge, "set", gw)
	if _, err = act(edge, "sol.gateway.resume", arg); err == nil {
		t.Fatal("started without certificate")
	}
	roots := gatewayCert(t, edge.Dir(), domain)
	must(edge, "resume", arg)
	tr := &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots, ServerName: domain}, DisableKeepAlives: true}
	client := &http.Client{Transport: tr, Timeout: 10 * time.Second}
	fetch := func(method, path string, auth bool) *http.Response {
		t.Helper()
		r, err := http.NewRequest(method, "https://"+addr+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		r.Host = domain + ":" + strconv.Itoa(ln.Addr().(*net.TCPAddr).Port)
		if auth {
			r.Header.Set("Authorization", "Bearer synthetic")
		}
		r.Header.Set("X-Forwarded-For", "127.0.0.1")
		r.Header.Set("X-Sol-Person", "spoof")
		resp, err := client.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		return resp
	}
	test := func(method, path string, auth bool, code int, want []byte) {
		t.Helper()
		resp := fetch(method, path, auth)
		defer resp.Body.Close()
		b, err := io.ReadAll(resp.Body)
		if err != nil || resp.StatusCode != code || want != nil && !bytes.Equal(b, want) {
			t.Fatalf("%s %s: %d size %d %v", method, path, resp.StatusCode, len(b), err)
		}
	}
	test("GET", "/site", true, 502, nil)
	must(home, "resume", arg)
	if !strings.Contains(must(edge, "check", arg), "verified") {
		t.Fatal("service not verified")
	}
	test("GET", "/site", false, 401, nil)
	test("GET", "/site", true, 200, []byte("public page"))
	test("GET", "/site/large", true, 200, data)
	test("GET", "/site2", true, 400, nil)
	test("POST", "/site", true, 403, nil)
	hold := fetch("GET", "/site/hold", true)
	buf := make([]byte, 5)
	if _, err = io.ReadFull(hold.Body, buf); err != nil || string(buf) != "start" {
		t.Fatal("stream", err)
	}
	must(home, "pause", arg)
	select {
	case <-closed:
	case <-time.After(4 * time.Second):
		t.Fatal("active stream survived pause")
	}
	hold.Body.Close()
	test("GET", "/site", true, 502, nil)
	origin["mode"] = "full"
	must(home, "set", origin)
	must(home, "resume", arg)
	test("GET", "/site", true, 502, nil)
	must(edge, "pause", arg)
	gw["mode"] = "full"
	must(edge, "set", gw)
	must(edge, "resume", arg)
	test("POST", "/site", true, 200, []byte("public page"))
	c, _ := sold.Connect(home.Dir())
	if err = c.Do(context.Background(), "DELETE", "/admin/v1/services/"+name, nil, nil); err != nil {
		t.Fatal(err)
	}
	register()
	test("GET", "/site", true, 502, nil)
	if _, err = act(home, "sol.gateway.resume", arg); err == nil {
		t.Fatal("same name restored grant")
	}
	must(home, "remove", arg)
	must(edge, "remove", arg)
	var list struct{ Routes []json.RawMessage }
	if json.Unmarshal([]byte(must(edge, "status", nil)), &list) != nil || len(list.Routes) != 0 {
		t.Fatal("route survived remove")
	}
}

// Even a contact bypassing the edge web server gets no unrestricted TCP
// stream. A second device of the same contact does not inherit the grant.
func TestGatewayPeerBoundary(t *testing.T) {
	home := startNode(t, sold.InitOptions{Name: "Origin", Device: "Private"}, nil)
	edge := startNode(t, sold.InitOptions{Name: "Edge", Device: "Gateway"}, nil)
	sibling := joinNode(t, edge, nil)
	pairNodes(t, edge, home)
	waitSession(t, edge, home)
	waitSession(t, sibling, home)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) }))
	defer srv.Close()
	port := srv.Listener.Addr().(*net.TCPAddr).Port
	c, _ := sold.Connect(home.Dir())
	register := func(name string, people ...string) {
		t.Helper()
		if err := c.Do(t.Context(), "POST", "/admin/v1/services", sold.Service{Name: name, Port: port, HTTP: true, People: people}, nil); err != nil {
			t.Fatal(err)
		}
	}
	register("public")
	domain := "one.example.test"
	grant := map[string]string{"role": "origin", "domain": domain, "confirm": domain, "service": "public", "prefix": "/team", "mode": "read", "peer": edge.PersonID(), "device": edge.DeviceID()}
	arg := map[string]string{"domain": domain}
	if _, err := act(home, "sol.gateway.set", grant); err != nil {
		t.Fatal(err)
	}
	if _, err := act(home, "sol.gateway.resume", arg); err != nil {
		t.Fatal(err)
	}
	ref, _ := identity.ParseID(home.DeviceID())
	binding := fmt.Sprintf("%x", sha256.Sum256([]byte(domain+"\x00public\x00/team\x00read")))
	open := func(d *sold.Daemon, method, path, host string, want int) {
		t.Helper()
		ss, ok := d.Sessions.Session(ref)
		if !ok {
			t.Fatal("peer disconnected")
		}
		conn, err := ss.Open(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		conn.SetDeadline(time.Now().Add(4 * time.Second))
		br := bufio.NewReader(conn)
		fmt.Fprintf(conn, "GET /p/gateway/v1/%s/%s HTTP/1.1\r\nHost: peer\r\nConnection: Upgrade\r\nUpgrade: sol-stream\r\n\r\n", domain, binding)
		resp, err := http.ReadResponse(br, nil)
		if want == 0 {
			if err == nil || !errors.Is(err, io.ErrUnexpectedEOF) && !errors.Is(err, io.EOF) {
				t.Fatalf("expected silent rejection, got %v %v", resp, err)
			}
			return
		}
		if err != nil || resp.StatusCode != 101 {
			t.Fatalf("upgrade: %v %v", resp, err)
		}
		fmt.Fprintf(conn, "%s %s HTTP/1.1\r\nHost: %s\r\nConnection: close\r\n\r\n", method, path, host)
		resp, err = http.ReadResponse(br, nil)
		if err != nil || resp.StatusCode != want {
			t.Fatalf("origin %s %s: %v %v", method, path, resp, err)
		}
		resp.Body.Close()
	}
	open(sibling, "GET", "/team", domain, 0)
	open(edge, "GET", "/team", domain, 204)
	open(edge, "GET", "/private", domain, 400)
	open(edge, "POST", "/team", domain, 403)
	open(edge, "GET", "/team", "localhost:7777", 421)
	register("alias", edge.PersonID())
	open(edge, "GET", "/team", domain, 0)
	if _, err := act(home, "sol.gateway.resume", arg); err == nil {
		t.Fatal("raw share alias enabled")
	}
	if err := c.Do(t.Context(), "DELETE", "/admin/v1/services/alias", nil, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := act(home, "sol.gateway.resume", arg); err != nil {
		t.Fatal(err)
	}
	if err := home.Unpair(t.Context(), edge.PersonID()); err != nil {
		t.Fatal(err)
	}
	if _, err := act(home, "sol.gateway.resume", arg); err == nil {
		t.Fatal("unpaired contact enabled")
	}
}

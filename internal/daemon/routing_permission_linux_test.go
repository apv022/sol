//go:build linux

package daemon

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestLocalRoutingRequest(t *testing.T) {
	auth, err := openBrowserAuth(filepath.Join(t.TempDir(), "sessions"))
	if err != nil {
		t.Fatal(err)
	}
	tok, s, ok := auth.start("local", false)
	if !ok {
		t.Fatal("session")
	}
	same := true
	d := &Daemon{browser: auth, opt: Options{SameUser: func(netip.AddrPort, netip.AddrPort) (bool, error) { return same, nil }}}
	req := httptest.NewRequest("POST", "http://localhost:7777/admin/v1/solnet/check-route", nil)
	req.RemoteAddr = "127.0.0.1:54321"
	req.Header.Set("Origin", "http://localhost:7777")
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	req.AddCookie(&http.Cookie{Name: SessionCookie, Value: tok})
	ctx := context.WithValue(req.Context(), http.LocalAddrContextKey, &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 7777})
	req = req.WithContext(context.WithValue(ctx, browserKey{}, s.ID))
	if !d.localRoutingRequest(req) {
		t.Fatal("local session refused")
	}
	for _, mutate := range []func(*http.Request){
		func(r *http.Request) { r.Header.Set("Origin", "http://files.localhost:7777") },
		func(r *http.Request) { r.Header.Del("Sec-Fetch-Site") },
		func(r *http.Request) { r.Method = "GET" },
		func(r *http.Request) { r.RemoteAddr = "192.0.2.1:1234" },
		func(r *http.Request) { r.Header.Del("Cookie") },
	} {
		r := req.Clone(req.Context())
		mutate(r)
		if d.localRoutingRequest(r) {
			t.Fatal("non-local or unauthenticated request accepted")
		}
	}
	if d.localRoutingRequest(req.WithContext(ctx)) {
		t.Fatal("token-only request")
	}
	same = false
	if d.localRoutingRequest(req) {
		t.Fatal("another OS user")
	}
	same = true
	auth.revoke(s.ID)
	if d.localRoutingRequest(req) {
		t.Fatal("revoked browser")
	}
}

func TestRoutingNoGrant(t *testing.T) {
	file, err := os.CreateTemp(t.TempDir(), "test")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if err = file.Chmod(0755); err != nil {
		t.Fatal(err)
	}
	for _, result := range []error{errors.New("canceled"), nil} {
		called := false
		err := grantRouting(t.Context(), file, file.Name(), func(context.Context, string) error { called = true; return result })
		if !called || err == nil {
			t.Fatalf("unexpected grant: %v", err)
		}
		info, _ := file.Stat()
		if info.Mode().Perm() != 0755 {
			t.Fatal("mode not restored")
		}
	}
}

func TestSplitReapply(t *testing.T) {
	var calls []string
	inactive := true
	helper := func(args ...string) (string, error) {
		calls = append(calls, strings.Join(args, " "))
		if inactive {
			return "", errors.New("resolved inactive")
		}
		return "", nil
	}
	dns := netip.MustParseAddr("fd12:3456::53")
	if configureSplit("sol0", dns, helper) == "systemd-resolved" || calls[len(calls)-1] != "resolvectl revert sol0" {
		t.Fatal(calls)
	}
	inactive = false
	for range 2 {
		calls = nil
		if configureSplit("sol0", dns, helper) != "systemd-resolved" || !reflect.DeepEqual(calls, []string{"resolvectl default-route sol0 false", "resolvectl domain sol0 ~sol", "resolvectl dns sol0 fd12:3456::53"}) {
			t.Fatal(calls)
		}
	}
}

func TestVerifySplit(t *testing.T) {
	const dns = "fd00::53"
	for _, tc := range []struct {
		resolved, nss string
		ok            bool
	}{
		{"home.sol IN AAAA " + dns, dns + " STREAM home.sol\n" + dns + " DGRAM", true},
		{"fd00::530", dns, false},
		{dns, "", false},
		{dns, dns + " STREAM\nfd00::54 STREAM", false},
	} {
		var calls []string
		got := verifySplit(dns, func(tool string, args ...string) (string, error) {
			calls = append(calls, tool+" "+strings.Join(args, " "))
			if tool == "resolvectl" {
				return tc.resolved, nil
			}
			return tc.nss, nil
		})
		want := []string{"resolvectl query --interface=sol0 --type=AAAA home.sol."}
		if hasWord(tc.resolved, dns) {
			want = append(want, "getent ahostsv6 home.sol.")
		}
		if (got == "systemd-resolved") != tc.ok || !reflect.DeepEqual(calls, want) {
			t.Fatal(got, calls)
		}
	}
}

func TestHomeRoutingRequiresVerifiedRequest(t *testing.T) {
	auth, err := openBrowserAuth(filepath.Join(t.TempDir(), "sessions"))
	if err != nil {
		t.Fatal(err)
	}
	d := &Daemon{browser: auth}
	tok, session, ok := auth.start("home", true)
	if !ok {
		t.Fatal("session")
	}
	r := httptest.NewRequest("POST", homeOrigin+"/admin/v1/actions/call", nil)
	r.TLS = &tls.ConnectionState{ServerName: solnetHomeHost}
	r.Header.Set("Origin", homeOrigin)
	r.Header.Set("Sec-Fetch-Site", "same-origin")
	ctx := context.WithValue(r.Context(), browserKey{}, session.ID)
	r = r.WithContext(context.WithValue(ctx, homeRequest{}, true))
	r.AddCookie(&http.Cookie{Name: browserCookieName(r, SessionCookie), Value: tok})
	if !d.localRoutingRequest(r) || d.localRoutingRequest(r.WithContext(ctx)) {
		t.Fatal("request provenance")
	}
	for _, mutate := range []func(*http.Request){
		func(q *http.Request) { q.Header.Set("Origin", "http://localhost:7777") },
		func(q *http.Request) { q.Header.Set("Sec-Fetch-Site", "same-site") },
		func(q *http.Request) { q.Host = "other.sol" },
		func(q *http.Request) { q.TLS = nil },
		func(q *http.Request) { q.Header.Del("Cookie") },
		func(q *http.Request) {
			local, _, _ := auth.start("loopback", false)
			q.Header.Del("Cookie")
			q.AddCookie(&http.Cookie{Name: browserCookieName(q, SessionCookie), Value: local})
		},
	} {
		q := r.Clone(r.Context())
		mutate(q)
		if d.localRoutingRequest(q) {
			t.Fatal("invalid Home routing consent")
		}
	}
	auth.revoke(session.ID)
	if d.localRoutingRequest(r) {
		t.Fatal("revoked")
	}
}

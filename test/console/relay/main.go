// Test-only, compiled outside the Sol module by relay.sh.
package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"fiatjaf.com/nostr"
	"fiatjaf.com/nostr/eventstore/slicestore"
	"fiatjaf.com/nostr/khatru"
)

func check(ok bool, stage string) {
	if !ok {
		fmt.Fprintln(os.Stderr, stage)
		os.Exit(1)
	}
}

func serve(authority string) {
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	check(err == nil, "listen")
	relay := khatru.NewRelay()
	relay.ServiceURL = "https://" + authority
	relay.Log = log.New(io.Discard, "", 0)
	relay.Info.Name = "Offline interoperability"
	store := &slicestore.SliceStore{}
	check(store.Init() == nil, "init")
	relay.UseEventstore(store, 64)
	fmt.Println(ln.Addr().(*net.TCPAddr).Port)
	http.Serve(ln, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// A route credential must never become an upstream bearer grant.
		if r.Header.Get("X-Sol-Access") != "" || r.URL.RequestURI() != "/" || r.Host != authority {
			http.Error(w, "unexpected upstream request", 500)
			return
		}
		relay.ServeHTTP(w, r)
	}))
}

type recording struct {
	*http.Transport
	status int
}

func (r *recording) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := r.Transport.RoundTrip(req)
	if resp != nil {
		r.status = resp.StatusCode
	}
	return resp, err
}

func main() {
	op, port := os.Args[1], os.Args[2]
	_, err := strconv.ParseUint(port, 10, 16)
	check(err == nil, "port")
	authority := "gateway.example.test:" + port
	if op == "serve" {
		serve(authority)
		return
	}
	cert, err := os.ReadFile(os.Args[3])
	ca := x509.NewCertPool()
	check(err == nil && ca.AppendCertsFromPEM(cert), "local CA")
	rt := &recording{Transport: &http.Transport{
		TLSClientConfig: &tls.Config{RootCAs: ca, MinVersion: tls.VersionTLS12},
		DialContext: func(ctx context.Context, _, addr string) (net.Conn, error) {
			check(addr == authority, "unexpected target")
			return (&net.Dialer{}).DialContext(ctx, "tcp4", "127.0.0.1:"+port)
		},
	}}
	client := &http.Client{Transport: rt, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	token, err := io.ReadAll(io.LimitReader(os.Stdin, 65))
	check(err == nil && (len(token) == 0 || len(token) == 64), "access input")
	h := http.Header{}
	if len(token) != 0 {
		h.Set("X-Sol-Access", string(token))
	}
	ctx, cancel := context.WithTimeout(context.Background(), 18*time.Second)
	defer cancel()
	if op == "info" || op == "denied-info" {
		req, _ := http.NewRequestWithContext(ctx, "GET", "https://"+authority+"/", nil)
		req.Header = h
		req.Header.Set("Accept", "application/nostr+json")
		resp, err := client.Do(req)
		check(err == nil, "NIP-11 request")
		defer resp.Body.Close()
		if op == "denied-info" {
			check(resp.StatusCode == 401 || resp.StatusCode == 403, "NIP-11 private access")
			return
		}
		var info struct{ Name string }
		check(resp.StatusCode == 200 && json.NewDecoder(io.LimitReader(resp.Body, 65536)).Decode(&info) == nil && info.Name == "Offline interoperability", "relay metadata")
		return
	}
	target := "wss://" + authority + "/"
	if op == "deny-path" {
		target += "unapproved"
	}
	r := nostr.NewRelay(ctx, target, nostr.RelayOptions{RequestHeader: h})
	defer r.Close()
	err = r.ConnectWithClient(ctx, client)
	if op == "deny" || op == "deny-path" || op == "offline" {
		check(err != nil, "upgrade unexpectedly accepted")
		check(rt.status == 401 || rt.status == 403 || op == "offline" && (rt.status == 502 || rt.status == 503), "expected explicit upgrade denial, status "+strconv.Itoa(rt.status))
		return
	}
	check(err == nil, "WSS connection, status "+strconv.Itoa(rt.status))
	if op == "hold" {
		fmt.Println("connected")
		<-r.Context().Done()
		check(ctx.Err() == nil, "active session survived revocation")
		return
	}
	if op == "solcrypt" || op == "read" {
		var note nostr.Event
		data, err := os.ReadFile(os.Args[4])
		check(err == nil && json.Unmarshal(data, &note) == nil && note.Kind == 1 && note.Content == "Disposable public event" && note.CheckID() && note.VerifySignature(), "SolCrypt signature")
		if op == "solcrypt" {
			check(r.Publish(ctx, note) == nil, "SolCrypt EVENT acknowledgement")
		}
		readBack(r, note)
		return
	}
	check(op == "publish", "unknown operation")
	sk := nostr.Generate()
	note := nostr.Event{CreatedAt: nostr.Now(), Kind: 1, Content: "Disposable protected event", Tags: nostr.Tags{{"-"}}}
	check(note.Sign(sk) == nil, "temporary signer")
	// NIP-70 forces a real challenge even after the transport grant succeeds.
	err = r.Publish(ctx, note)
	check(err != nil && strings.Contains(err.Error(), "auth-required:"), "NIP-42 challenge required")
	err = r.Auth(ctx, func(_ context.Context, e *nostr.Event) error {
		check(e.Kind == 22242 && e.Tags.Find("challenge") != nil && e.Tags.FindWithValue("relay", r.URL) != nil, "unexpected auth event")
		return e.Sign(sk)
	})
	check(err == nil, "NIP-42 auth")
	check(r.Publish(ctx, note) == nil, "EVENT acknowledgement")
	readBack(r, note)
}

func readBack(r *nostr.Relay, note nostr.Event) {
	for got := range r.QueryEvents(nostr.Filter{IDs: []nostr.ID{note.ID}}) {
		check(got.ID == note.ID && got.PubKey == note.PubKey && got.Content == note.Content && got.CheckID() && got.VerifySignature(), "read-back mismatch")
		return
	}
	check(false, "missing signed note")
}

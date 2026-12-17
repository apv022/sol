package appapi

import (
	"crypto/sha256"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestRevokedAppTokenClosesStreams(t *testing.T) {
	s := &Server{tokens: map[[32]byte]principal{}, events: newEventLog()}
	token, sibling := s.Issue("notes"), s.Issue("notes")
	incoming := httptest.NewRequest("GET", "/v1/events", nil)
	incoming.Header.Set("Authorization", "Bearer "+token)
	p, ok := s.principal(incoming)
	if !ok {
		t.Fatal("issued token missing")
	}

	ready := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(ready)
		s.eventStream(req{app: p.app, revoked: p.revoked}, w, r)
	}))
	defer server.Close()
	client := &http.Client{Timeout: 3 * time.Second}
	resp, err := client.Get(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	<-ready

	a, left := net.Pipe()
	b, right := net.Pipe()
	defer left.Close()
	defer right.Close()
	ended := make(chan struct{})
	go func() { pipeRevocable(a, b, p.revoked); close(ended) }()
	if err := left.SetWriteDeadline(time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if err := right.SetReadDeadline(time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	sent := make(chan error, 1)
	go func() { _, err := left.Write([]byte("x")); sent <- err }()
	if _, err := io.ReadFull(right, make([]byte, 1)); err != nil {
		t.Fatal(err)
	}
	if err := <-sent; err != nil {
		t.Fatal(err)
	}

	s.RevokeToken(token)
	s.RevokeToken(token)
	if _, ok := s.principal(incoming); ok {
		t.Fatal("retired token authenticated")
	}
	if _, err := io.ReadAll(resp.Body); err != nil {
		t.Fatalf("stream not closed cleanly: %v", err)
	}
	select {
	case <-ended:
	case <-time.After(time.Second):
		t.Fatal("upgraded stream stayed open")
	}
	if _, ok := s.tokens[sha256.Sum256([]byte(sibling))]; !ok {
		t.Fatal("unrelated credential retired")
	}
}

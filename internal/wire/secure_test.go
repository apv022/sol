package wire

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"sync"
	"testing"
)

func validOffer(t *testing.T) []byte {
	t.Helper()
	_, pub, err := newOffer()
	if err != nil {
		t.Fatal(err)
	}
	return pub
}

// recConn records every byte written through it.
type recConn struct {
	net.Conn
	mu  sync.Mutex
	out bytes.Buffer
}

func (r *recConn) Write(p []byte) (int, error) {
	r.mu.Lock()
	r.out.Write(p)
	r.mu.Unlock()
	return r.Conn.Write(p)
}

// After the handshake both sides talk through Conn, the bytes on the transport are not the
// plaintext, and both sides agree on the keys.
func TestSessionIsEncryptedEndToEnd(t *testing.T) {
	alice, bob := newKeyring(t, "alice"), newKeyring(t, "bob")
	a, b := net.Pipe()
	ra := &recConn{Conn: a}
	reqc := make(chan *Request, 1)
	go func() {
		r, err := Answer(b, bob, acceptAll(bob))
		if err != nil {
			t.Error(err)
		}
		reqc <- r
	}()
	res, err := Dial(ra, alice, Call{Op: OpSession, Want: bob.DevicePublic(), Bundle: bundleOf(t, alice)})
	if err != nil {
		t.Fatal(err)
	}
	req := <-reqc
	if req == nil {
		t.FailNow()
	}
	secret := bytes.Repeat([]byte("quantum-safe hello "), 2000) // several records
	go func() {
		res.Conn.Write(secret)
	}()
	got := make([]byte, len(secret))
	if _, err := io.ReadFull(req.Conn, got); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, secret) {
		t.Fatal("callee read different bytes")
	}
	go req.Conn.Write([]byte("reply"))
	r := make([]byte, 5)
	if _, err := io.ReadFull(res.Conn, r); err != nil || string(r) != "reply" {
		t.Fatalf("reply %q %v", r, err)
	}
	ra.mu.Lock()
	wire := ra.out.Bytes()
	ra.mu.Unlock()
	if bytes.Contains(wire, []byte("quantum-safe hello")) {
		t.Fatal("plaintext on the transport")
	}
	res.Conn.Close()
}

// A flipped bit in a record is an error and closes the connection, never wrong data.
func TestTamperedRecordCloses(t *testing.T) {
	ssX, ssK, tr := bytes.Repeat([]byte{1}, 32), bytes.Repeat([]byte{2}, 32), []byte("t")
	a, b := net.Pipe()
	ca, _ := secure(a, true, ssX, ssK, tr)
	go func() {
		var buf bytes.Buffer
		sc, _ := secure(&bufConn2{Conn: a, w: &buf}, true, ssX, ssK, tr)
		sc.Write([]byte("hello"))
		raw := buf.Bytes()
		raw[len(raw)-1] ^= 1
		b.Write(raw)
	}()
	_ = ca
	cb, _ := secure(b, false, ssX, ssK, tr)
	// b reads what it wrote itself? No: feed the tampered record from the other end.
	_ = cb
	x, y := net.Pipe()
	cy, _ := secure(y, false, ssX, ssK, tr)
	go func() {
		var buf bytes.Buffer
		sc, _ := secure(&bufConn2{Conn: x, w: &buf}, true, ssX, ssK, tr)
		sc.Write([]byte("hello"))
		raw := buf.Bytes()
		raw[len(raw)-1] ^= 1
		x.Write(raw)
	}()
	if _, err := cy.Read(make([]byte, 16)); !errors.Is(err, errRecord) {
		t.Fatalf("tampered record: %v", err)
	}
	a.Close()
	b.Close()
}

// Different shared secrets never decrypt each other's records.
func TestWrongKeysFail(t *testing.T) {
	x, y := net.Pipe()
	cx, _ := secure(x, true, bytes.Repeat([]byte{1}, 32), bytes.Repeat([]byte{2}, 32), []byte("t"))
	cy, _ := secure(y, false, bytes.Repeat([]byte{1}, 32), bytes.Repeat([]byte{3}, 32), []byte("t"))
	go cx.Write([]byte("hello"))
	if _, err := cy.Read(make([]byte, 16)); !errors.Is(err, errRecord) {
		t.Fatalf("wrong ML-KEM secret decrypted: %v", err)
	}
}

// A record with nothing in it is refused: no sender makes one, and a reader must not spin on them.
func TestEmptyRecord(t *testing.T) {
	x, y := net.Pipe()
	k := bytes.Repeat([]byte{1}, 32)
	cx, _ := secure(x, true, k, k, []byte("t"))
	cy, _ := secure(y, false, k, k, []byte("t"))
	go func() {
		c := cx.(*secureConn)
		rec := binary.BigEndian.AppendUint16(nil, tagSize)
		x.Write(c.wr.Seal(rec, nonce(0), nil, rec[:2]))
	}()
	if _, err := cy.Read(make([]byte, 16)); !errors.Is(err, errRecord) {
		t.Fatalf("an empty record: %v", err)
	}
}

type bufConn2 struct {
	net.Conn
	w *bytes.Buffer
}

func (b *bufConn2) Write(p []byte) (int, error) { return b.w.Write(p) }

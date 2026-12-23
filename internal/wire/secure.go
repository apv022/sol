package wire

// The post-quantum session layer (protocol version 3). Confidentiality used to come from the
// transport alone (WireGuard, TLS, Tor), all of which rest on elliptic curves a quantum computer
// breaks, so recorded traffic could be read later. Now every connection carries its own
// end-to-end encryption, independent of the transport underneath:
//
//   - The callee's Hello carries a fresh X25519 public key and a fresh ML-KEM-768 encapsulation
//     key. The caller answers (in the Request) with its own X25519 public key and an ML-KEM
//     ciphertext to the callee's key. Both sides get two shared secrets: one classical and one
//     post-quantum. The session keys need BOTH to be broken, so the exchange is as strong as the
//     stronger of the two (the "hybrid" construction).
//   - Both key-exchange messages are part of the transcript T that each side signs with its
//     device key, so a man in the middle can neither swap them nor learn who is on the other end.
//   - The keys come from HKDF-SHA256 over both secrets, salted with the hash of T, so they are
//     bound to exactly this connection between exactly these two devices.
//   - After the handshake every byte is an AES-256-GCM record with a counter nonce, one key per
//     direction. A record that fails authentication closes the connection.
//
// What this does not do: the device signatures (Ed25519) are still classical. A quantum
// attacker needs to break them during the handshake itself, in real time, to impersonate a
// device; recorded traffic stays unreadable. Moving the signatures to ML-DSA is tracked in
// design/PROTOCOL.md.

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/hkdf"
	"crypto/mlkem"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
)

const (
	x25519Size = 32
	// kexHelloSize is what the callee's Hello adds: X25519 public key | ML-KEM-768 encapsulation key.
	kexHelloSize = x25519Size + mlkem.EncapsulationKeySize768
	// kexCallerSize is what the caller's Request carries: X25519 public key | ML-KEM-768 ciphertext.
	kexCallerSize = x25519Size + mlkem.CiphertextSize768
	// maxRecord is the largest plaintext in one record.
	maxRecord = 16384
	tagSize   = 16
)

// kexOffer is the callee's half of the key exchange, made once per connection.
type kexOffer struct {
	x  *ecdh.PrivateKey
	dk *mlkem.DecapsulationKey768
}

func newOffer() (*kexOffer, []byte, error) {
	x, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return nil, nil, err
	}
	dk, err := mlkem.GenerateKey768()
	if err != nil {
		return nil, nil, err
	}
	pub := append(x.PublicKey().Bytes(), dk.EncapsulationKey().Bytes()...)
	return &kexOffer{x: x, dk: dk}, pub, nil
}

// respond is the caller's side: from the callee's offer it makes the Request's key-exchange
// bytes and the two shared secrets.
func respond(offer []byte) (kex []byte, ssX, ssK []byte, err error) {
	if len(offer) != kexHelloSize {
		return nil, nil, nil, fmt.Errorf("%w: key exchange offer", ErrMalformed)
	}
	peer, err := ecdh.X25519().NewPublicKey(offer[:x25519Size])
	if err != nil {
		return nil, nil, nil, fmt.Errorf("%w: key exchange offer: %v", ErrMalformed, err)
	}
	ek, err := mlkem.NewEncapsulationKey768(offer[x25519Size:])
	if err != nil {
		return nil, nil, nil, fmt.Errorf("%w: key exchange offer: %v", ErrMalformed, err)
	}
	mine, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return nil, nil, nil, err
	}
	if ssX, err = mine.ECDH(peer); err != nil {
		return nil, nil, nil, fmt.Errorf("%w: key exchange offer: %v", ErrMalformed, err)
	}
	var ct []byte
	ssK, ct = ek.Encapsulate()
	return append(mine.PublicKey().Bytes(), ct...), ssX, ssK, nil
}

// finish is the callee's side: the shared secrets from the caller's Request bytes.
func (o *kexOffer) finish(kex []byte) (ssX, ssK []byte, err error) {
	if len(kex) != kexCallerSize {
		return nil, nil, fmt.Errorf("%w: key exchange answer", ErrMalformed)
	}
	peer, err := ecdh.X25519().NewPublicKey(kex[:x25519Size])
	if err != nil {
		return nil, nil, fmt.Errorf("%w: key exchange answer: %v", ErrMalformed, err)
	}
	if ssX, err = o.x.ECDH(peer); err != nil {
		return nil, nil, fmt.Errorf("%w: key exchange answer: %v", ErrMalformed, err)
	}
	if ssK, err = o.dk.Decapsulate(kex[x25519Size:]); err != nil {
		return nil, nil, fmt.Errorf("%w: key exchange answer: %v", ErrMalformed, err)
	}
	return ssX, ssK, nil
}

// PlaintextTapper is implemented by a connection that wants to see the decrypted bytes read
// through the encrypted layer on top of it. Only test wrappers implement it (the e2e tests
// check what a peer actually received); real transports never do.
type PlaintextTapper interface{ TapPlaintext(p []byte) }

// secureConn is a net.Conn whose bytes travel as AES-256-GCM records: u16 length | ciphertext.
type secureConn struct {
	net.Conn
	rmu, wmu sync.Mutex
	rd, wr   cipher.AEAD
	rn, wn   uint64
	buf      []byte // decrypted bytes not yet read
	hdr      [2]byte
	tap      PlaintextTapper
}

// secure derives the two directional keys from both shared secrets and the transcript, and
// wraps conn. caller says which side this is (its sending key is the first one).
func secure(conn net.Conn, caller bool, ssX, ssK, t []byte) (net.Conn, error) {
	salt := sha256.Sum256(t)
	ikm := append(append([]byte(nil), ssX...), ssK...)
	key := func(label string) (cipher.AEAD, error) {
		k, err := hkdf.Key(sha256.New, ikm, salt[:], label, 32)
		if err != nil {
			return nil, err
		}
		b, err := aes.NewCipher(k)
		if err != nil {
			return nil, err
		}
		return cipher.NewGCM(b)
	}
	c2s, err := key("sol v3 caller to callee")
	if err != nil {
		return nil, err
	}
	s2c, err := key("sol v3 callee to caller")
	if err != nil {
		return nil, err
	}
	sc := &secureConn{Conn: conn}
	sc.tap, _ = conn.(PlaintextTapper)
	if caller {
		sc.wr, sc.rd = c2s, s2c
	} else {
		sc.wr, sc.rd = s2c, c2s
	}
	return sc, nil
}

func nonce(n uint64) []byte {
	var b [12]byte
	binary.BigEndian.PutUint64(b[4:], n)
	return b[:]
}

var errRecord = errors.New("wire: bad encrypted record")

// Read returns decrypted bytes; a record that fails authentication closes the connection.
func (c *secureConn) Read(p []byte) (int, error) {
	c.rmu.Lock()
	defer c.rmu.Unlock()
	for len(c.buf) == 0 {
		if _, err := io.ReadFull(c.Conn, c.hdr[:]); err != nil {
			return 0, err
		}
		n := int(binary.BigEndian.Uint16(c.hdr[:]))
		if n <= tagSize || n > maxRecord+tagSize { // Write never sends an empty record
			c.Conn.Close()
			return 0, errRecord
		}
		ct := make([]byte, n)
		if _, err := io.ReadFull(c.Conn, ct); err != nil {
			if errors.Is(err, io.EOF) {
				err = io.ErrUnexpectedEOF
			}
			return 0, err
		}
		pt, err := c.rd.Open(ct[:0], nonce(c.rn), ct, c.hdr[:])
		if err != nil {
			c.Conn.Close()
			return 0, errRecord
		}
		c.rn++
		c.buf = pt
		if c.tap != nil {
			c.tap.TapPlaintext(pt)
		}
	}
	n := copy(p, c.buf)
	c.buf = c.buf[n:]
	return n, nil
}

// Write encrypts p in records of at most maxRecord bytes.
func (c *secureConn) Write(p []byte) (int, error) {
	c.wmu.Lock()
	defer c.wmu.Unlock()
	sent := 0
	for len(p) > 0 {
		chunk := p[:min(len(p), maxRecord)]
		rec := make([]byte, 2, 2+len(chunk)+tagSize)
		binary.BigEndian.PutUint16(rec, uint16(len(chunk)+tagSize))
		rec = c.wr.Seal(rec, nonce(c.wn), chunk, rec[:2])
		c.wn++
		if _, err := c.Conn.Write(rec); err != nil {
			return sent, err
		}
		sent += len(chunk)
		p = p[len(chunk):]
	}
	return sent, nil
}

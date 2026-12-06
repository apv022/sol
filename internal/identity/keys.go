package identity

import (
	"bytes"
	"crypto"
	"crypto/mldsa"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"io"
)

// Every key that signs in Sol is ML-DSA-87 (FIPS 204, design/PQ_IDENTITY.md): device keys D,
// the person key P, the recovery key R, agent keys G and channel keys. There is no other
// signature algorithm. A key is named by its Ref, the SHA-256 of its public key, and IDs are
// a Ref in base32; the full public key travels only where a signature is checked.

// Sizes.
const (
	// PublicKeySize is the size of an ML-DSA-87 public key.
	PublicKeySize = mldsa.MLDSA87PublicKeySize
	// SignatureSize is the size of an ML-DSA-87 signature.
	SignatureSize = mldsa.MLDSA87SignatureSize
	// SeedSize is the size of a private key's seed, the only form ever stored.
	SeedSize = mldsa.PrivateKeySize
	// RefSize is the size of a Ref.
	RefSize = sha256.Size
)

const refContext = "sol key v2"

var params = mldsa.MLDSA87()

// Ref names a public key: SHA-256("sol key v2" | public key). It is what the rest of Sol uses
// to say "this person" or "this device"; IDs are its base32 form.
type Ref []byte

// Equal reports whether r and o name the same key.
func (r Ref) Equal(o Ref) bool { return bytes.Equal(r, o) }

// PublicKey is an ML-DSA-87 public key in its standard encoding.
type PublicKey []byte

// Ref returns the key's Ref.
func (p PublicKey) Ref() Ref {
	h := sha256.New()
	h.Write([]byte(refContext))
	h.Write(p)
	return Ref(h.Sum(nil))
}

// Verify reports whether sig is p's signature of msg.
func (p PublicKey) Verify(msg, sig []byte) bool {
	if len(p) != PublicKeySize || len(sig) != SignatureSize {
		return false
	}
	pk, err := mldsa.NewPublicKey(params, p)
	if err != nil {
		return false
	}
	return mldsa.Verify(pk, msg, sig, nil) == nil
}

// PrivateKey is an ML-DSA-87 private key. It implements crypto.Signer (the handshake signs
// through that interface). Its seed is never logged or formatted.
type PrivateKey struct {
	k    *mldsa.PrivateKey
	seed []byte
	pub  PublicKey
}

// NewKey generates a private key.
func NewKey() (PrivateKey, error) {
	seed := make([]byte, SeedSize)
	if _, err := rand.Read(seed); err != nil {
		return PrivateKey{}, err
	}
	return KeyFromSeed(seed)
}

// KeyFromSeed returns the private key with this seed.
func KeyFromSeed(seed []byte) (PrivateKey, error) {
	if len(seed) != SeedSize {
		return PrivateKey{}, errors.New("identity: a key seed is 32 bytes")
	}
	k, err := mldsa.NewPrivateKey(params, seed)
	if err != nil {
		return PrivateKey{}, err
	}
	return PrivateKey{k: k, seed: bytes.Clone(seed), pub: PublicKey(k.PublicKey().Bytes())}, nil
}

// IsZero reports whether k holds no key.
func (k PrivateKey) IsZero() bool { return k.k == nil }

// Seed returns a copy of the seed, for storing the key.
func (k PrivateKey) Seed() []byte { return bytes.Clone(k.seed) }

// PublicKey returns the public key.
func (k PrivateKey) PublicKey() PublicKey { return k.pub }

// Ref returns the public key's Ref.
func (k PrivateKey) Ref() Ref { return k.pub.Ref() }

// SignMsg signs msg, deterministically: Sol compares signed objects byte for byte (the same
// record signed twice must be the same bytes, or a peer sees two objects with one seq), as it
// could with Ed25519. FIPS 204 allows the deterministic variant.
func (k PrivateKey) SignMsg(msg []byte) ([]byte, error) {
	if k.k == nil {
		return nil, errors.New("identity: no key")
	}
	return k.k.SignDeterministic(msg, crypto.Hash(0))
}

// Public implements crypto.Signer; it returns the PublicKey.
func (k PrivateKey) Public() crypto.PublicKey { return k.pub }

// Sign implements crypto.Signer: a plain ML-DSA signature of msg (opts must hash nothing).
func (k PrivateKey) Sign(_ io.Reader, msg []byte, opts crypto.SignerOpts) ([]byte, error) {
	if opts != nil && opts.HashFunc() != 0 {
		return nil, errors.New("identity: ML-DSA signs the message itself")
	}
	return k.SignMsg(msg)
}

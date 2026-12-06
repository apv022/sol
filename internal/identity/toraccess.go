package identity

import (
	"crypto/ecdh"
	"crypto/sha256"
	"errors"
)

// TorAccessV1 is the Access value of a Tor endpoint whose onion requires client authorization
// with keys derived as in TorAccess (design/PROTOCOL.md §Transports, "Tor client
// authorization"). Nothing secret travels in the record: both sides compute the key.
const TorAccessV1 = "x25519-dh1"

// pairShared is the X25519 shared secret of this device's pair key and a peer's (from the
// peer's signed endpoint record).
func pairShared(mine *ecdh.PrivateKey, peerPair []byte) ([]byte, error) {
	theirs, err := ecdh.X25519().NewPublicKey(peerPair)
	if err != nil {
		return nil, errors.New("identity: bad pair key")
	}
	return mine.ECDH(theirs) // refuses an all-zero result (a low-order key)
}

// torAccess derives the client-authorization keypair for client reaching owner's onion
// from the X25519 shared secret of the two devices' pair keys, mine being pair.
func torAccess(pair *ecdh.PrivateKey, me, owner, client Ref, peerPair []byte) (X25519Key, error) {
	if !owner.Equal(me) && !client.Equal(me) {
		return X25519Key{}, errors.New("identity: tor access needs this device on one side")
	}
	shared, err := pairShared(pair, peerPair)
	if err != nil {
		return X25519Key{}, err
	}
	h := sha256.New()
	h.Write([]byte("sol tor access v2"))
	h.Write(owner)
	h.Write(client)
	h.Write(shared)
	return X25519FromSeed(h.Sum(nil))
}

// X25519FromSeed turns 32 secret bytes into a client-authorization keypair.
func X25519FromSeed(seed []byte) (X25519Key, error) {
	k, err := ecdh.X25519().NewPrivateKey(seed)
	if err != nil {
		return X25519Key{}, err
	}
	return X25519Key{Public: k.PublicKey().Bytes(), Private: k.Bytes()}, nil
}

// TorAccess derives the Tor client-authorization keypair that lets device client reach the
// onion of device owner; this device must be one of the two, and peerPair is the other's pair
// key (from its endpoint record; this device's own for owner == client). Each side computes
// the same key from its own pair key and the other's public one, so the owner lists the public
// half on its onion and the client installs the private half, and the key never travels.
// Owner and client may be the same device (the key that keeps an onion with nobody else on it
// closed).
func (k *Keyring) TorAccess(owner, client Ref, peerPair []byte) (X25519Key, error) {
	k.mu.Lock()
	pair, me := k.st.pair, k.st.device.Ref()
	k.mu.Unlock()
	return torAccess(pair, me, owner, client, peerPair)
}

// PairKey returns this device's pair public key (as its endpoint record carries it).
func (k *Keyring) PairKey() []byte {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.st.pair.PublicKey().Bytes()
}

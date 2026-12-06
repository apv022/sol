package identity

import (
	"bytes"
	"crypto/ecdh"
	"crypto/sha256"
	"errors"
)

// nearbyKey derives the key two devices share for LAN beacons (design/PROTOCOL.md §Nearby):
// SHA-256("sol nearby v2" | lo | hi | X25519(pair_me, pair_peer)), lo and hi being the two
// device Refs sorted bytewise, so both sides get the same key and nobody else can. It is
// never sent: like the Tor client-auth keys it is derived from the pair keys alone, so a
// removed contact's key needs no revocation (its entry is simply no longer sent).
func nearbyKey(pair *ecdh.PrivateKey, me, peer Ref, peerPair []byte) ([32]byte, error) {
	var out [32]byte
	if me.Equal(peer) {
		return out, errors.New("identity: a nearby key needs another device")
	}
	shared, err := pairShared(pair, peerPair)
	if err != nil {
		return out, err
	}
	lo, hi := me, peer
	if bytes.Compare(lo, hi) > 0 {
		lo, hi = hi, lo
	}
	h := sha256.New()
	h.Write([]byte("sol nearby v2"))
	h.Write(lo)
	h.Write(hi)
	h.Write(shared)
	copy(out[:], h.Sum(nil))
	return out, nil
}

// NearbyKey returns the key this device and peer share for nearby beacons (internal/nearby);
// peerPair is the peer's pair key from its endpoint record. Both devices compute the same key.
func (k *Keyring) NearbyKey(peer Ref, peerPair []byte) ([32]byte, error) {
	k.mu.Lock()
	pair, me := k.st.pair, k.st.device.Ref()
	k.mu.Unlock()
	return nearbyKey(pair, me, peer, peerPair)
}

package identity

import (
	"bytes"
	"testing"
	"time"
)

// Both sides derive the same client-auth key, distinct per pair and per direction; a third
// device cannot derive it for others.
func TestTorAccess(t *testing.T) {
	mk := func() *Keyring {
		k, err := NewDevice(t.TempDir(), time.Now())
		if err != nil {
			t.Fatal(err)
		}
		return k
	}
	a, b, c := mk(), mk(), mk()
	ab, err := a.TorAccess(a.DevicePublic(), b.DevicePublic(), b.PairKey())
	if err != nil {
		t.Fatal(err)
	}
	ba, err := b.TorAccess(a.DevicePublic(), b.DevicePublic(), a.PairKey())
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(ab.Private, ba.Private) || !bytes.Equal(ab.Public, ba.Public) {
		t.Fatal("the two sides derived different keys")
	}
	rev, _ := b.TorAccess(b.DevicePublic(), a.DevicePublic(), a.PairKey())
	ac, _ := a.TorAccess(a.DevicePublic(), c.DevicePublic(), c.PairKey())
	self, err := a.TorAccess(a.DevicePublic(), a.DevicePublic(), a.PairKey())
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range []X25519Key{rev, ac, self} {
		if bytes.Equal(k.Public, ab.Public) {
			t.Fatal("keys collide across pairs or directions")
		}
	}
	if _, err := c.TorAccess(a.DevicePublic(), b.DevicePublic(), b.PairKey()); err == nil {
		t.Fatal("a third device derived someone else's key")
	}
	if len(ab.TorPublic()) != 52 || len(ab.TorPrivate()) != 44 {
		t.Fatalf("tor formats: %q", ab.TorPublic())
	}
}

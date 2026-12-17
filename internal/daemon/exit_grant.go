package daemon

import (
	"github.com/apv022/sol/internal/identity"
	"github.com/apv022/sol/internal/session"
)

// exitGrant is local to the serving device. An Anchor flag alone never grants
// transit. Re-evaluate against the current keyring on each session/list change.
type exitGrant struct {
	Enabled  bool
	ClientID string
}

func (g exitGrant) permits(k *identity.Keyring, p session.Peer) bool {
	if !g.Enabled || p.Relation != session.Self || !k.Person().Equal(p.Person) ||
		p.Device.Equal(k.DevicePublic()) || g.ClientID != identity.ID(p.Device) {
		return false
	}
	b, err := k.Bundle()
	if err != nil {
		return false
	}
	me, listed := b.Devices.Find(k.DevicePublic())
	_, paired := b.Devices.Find(p.Device)
	return listed && me.Anchor() && paired
}

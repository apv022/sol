package memsol

import (
	"context"
	"sort"

	"github.com/apv022/sol/sdk/go/sol"
)

// Offloading (API.md §4 "Offloading") on the fake: every device of a person has every blob the
// person has, except the ones it offloaded. The rules are the daemon's: a copy goes only while
// the other device has the bytes and nobody relies on this copy.

// SetOnline takes one device off its person's network or back. It affects what others see
// (Device.Online), offloading, and reading what only that device keeps; feeds still replicate
// at once.
func (d *Device) SetOnline(on bool) {
	d.p.n.mu.Lock()
	defer d.p.n.mu.Unlock()
	d.offline = !on
	d.p.n.emitPerson(d.p, d.p)
}

// RefuseOffload makes the device answer requests to keep blobs with reason and message ("" takes
// them again): sol.OffloadFull, sol.OffloadOldVersion and so on.
func (d *Device) RefuseOffload(reason, message string) {
	d.p.n.mu.Lock()
	defer d.p.n.mu.Unlock()
	d.refuse = [2]string{reason, message}
}

// BeforeOffload runs fn on every blob this device is about to be asked to keep, without locks:
// a place for a test to change something in the middle of an offload.
func (d *Device) BeforeOffload(fn func(hash string)) {
	d.p.n.mu.Lock()
	defer d.p.n.mu.Unlock()
	d.before = fn
}

// HasBlob reports whether the device has a copy of its own.
func (d *Device) HasBlob(hash string) bool {
	d.p.n.mu.Lock()
	defer d.p.n.mu.Unlock()
	return d.has(hash)
}

// KeepsFor reports whether the device promised to keep the blob for other.
func (d *Device) KeepsFor(hash string, other *Device) bool {
	d.p.n.mu.Lock()
	defer d.p.n.mu.Unlock()
	return d.holds[hash][other.ID]
}

func (d *Device) up() bool { return d.p.online && !d.offline }

func (d *Device) has(hash string) bool {
	return d.p.n.holders[hash][d.p.ID] && d.away[hash] == ""
}

func kept(hash string, size int, reason, message string) sol.OffloadUpdate {
	return sol.OffloadUpdate{Hash: hash, State: sol.OffloadKept, Size: int64(size), Reason: reason, Message: message}
}

// OffloadBlobs implements sol.API.
func (c *Client) OffloadBlobs(ctx context.Context, req sol.OffloadRequest, report func(sol.OffloadUpdate)) ([]sol.OffloadUpdate, error) {
	n, me := c.n, c.device
	n.mu.Lock()
	to := c.person.device(req.Device)
	n.mu.Unlock()
	if req.Device == me.ID {
		return nil, sol.Errorf("bad_request", "that is this device: choose another one")
	}
	if to == nil {
		return nil, sol.Errorf("not_found", "unknown device")
	}
	return each(req.Hashes, report, func(h string) sol.OffloadUpdate {
		n.mu.Lock()
		before, size := to.before, len(n.blobs[h])
		n.mu.Unlock()
		if ctx.Err() != nil {
			return kept(h, size, sol.OffloadCancelled, "cancelled")
		}
		if report != nil {
			report(sol.OffloadUpdate{Hash: h, State: sol.OffloadChecking, Size: int64(size)})
		}
		if before != nil {
			before(h)
		}
		n.mu.Lock()
		defer n.mu.Unlock()
		switch {
		case len(me.holds[h]) > 0:
			return kept(h, size, sol.OffloadReliedOn, "another of your devices relies on this device's copy")
		case !me.up() || !to.up():
			return kept(h, size, sol.OffloadOffline, "the device is not connected")
		case to.refuse[0] != "":
			return kept(h, size, to.refuse[0], to.refuse[1])
		case !me.has(h) && !to.has(h):
			return kept(h, size, sol.OffloadMissing, "no connected device has it")
		}
		delete(to.away, h) // it fetched the bytes again
		if to.holds[h] == nil {
			to.holds[h] = map[string]bool{}
		}
		to.holds[h][me.ID] = true
		freed := 0
		if me.has(h) {
			freed = size
		}
		if old := c.person.device(me.away[h]); old != nil && old != to {
			delete(old.holds[h], me.ID)
		}
		me.away[h] = to.ID
		return sol.OffloadUpdate{Hash: h, State: sol.OffloadDone, Size: int64(size), Freed: int64(freed)}
	})
}

func each(hashes []string, report func(sol.OffloadUpdate), fn func(string) sol.OffloadUpdate) ([]sol.OffloadUpdate, error) {
	for _, h := range hashes {
		if !sol.ValidHash(h) {
			return nil, sol.Errorf("bad_request", "bad blob hash")
		}
	}
	var out []sol.OffloadUpdate
	seen := map[string]bool{}
	for _, h := range hashes {
		if seen[h] {
			continue
		}
		seen[h] = true
		u := fn(h)
		out = append(out, u)
		if report != nil {
			report(u)
		}
	}
	return out, nil
}

// source returns a connected device of the person that has the blob. n.mu held.
func (c *Client) source(hash string) *Device {
	if c.device.has(hash) {
		return c.device
	}
	for _, d := range c.person.Devices {
		if d != c.device && d.up() && c.device.up() && d.has(hash) {
			return d
		}
	}
	return nil
}

// RestoreBlobs implements sol.API.
func (c *Client) RestoreBlobs(ctx context.Context, hashes []string, report func(sol.OffloadUpdate)) ([]sol.OffloadUpdate, error) {
	return each(hashes, report, func(h string) sol.OffloadUpdate {
		n, me := c.n, c.device
		n.mu.Lock()
		defer n.mu.Unlock()
		size := len(n.blobs[h])
		if ctx.Err() != nil {
			return kept(h, size, sol.OffloadCancelled, "cancelled")
		}
		if n.holders[h][c.person.ID] && c.source(h) == nil {
			return kept(h, size, sol.OffloadMissing, "no connected device has it")
		}
		if data, _, err := c.locate(h, ""); err != nil {
			return kept(h, 0, sol.OffloadMissing, "no connected device has it")
		} else {
			size = len(data)
		}
		n.holders[h][c.person.ID] = true
		if old := c.person.device(me.away[h]); old != nil {
			delete(old.holds[h], me.ID)
		}
		delete(me.away, h)
		return sol.OffloadUpdate{Hash: h, State: sol.OffloadRestored, Size: int64(size)}
	})
}

// CheckBlobs implements sol.API.
func (c *Client) CheckBlobs(_ context.Context, req sol.OffloadRequest, report func(sol.OffloadUpdate)) ([]sol.OffloadUpdate, error) {
	return each(req.Hashes, report, func(h string) sol.OffloadUpdate {
		n := c.n
		n.mu.Lock()
		defer n.mu.Unlock()
		id, size := req.Device, len(n.blobs[h])
		if id == "" {
			id = c.device.away[h]
		}
		to := c.person.device(id)
		switch {
		case to == nil:
			return kept(h, size, sol.OffloadMissing, "no device keeps it for this one")
		case !to.up() || !c.device.up():
			return kept(h, size, sol.OffloadOffline, "the device is not connected")
		case !to.has(h):
			return kept(h, size, sol.OffloadMissing, "the device does not have it")
		}
		return sol.OffloadUpdate{Hash: h, State: sol.OffloadConfirmed, Size: int64(size)}
	})
}

// OffloadTargets implements sol.API.
func (c *Client) OffloadTargets(context.Context) ([]sol.OffloadDevice, error) {
	c.n.mu.Lock()
	defer c.n.mu.Unlock()
	out := []sol.OffloadDevice{}
	for _, d := range c.person.Devices {
		if d == c.device {
			continue
		}
		o := sol.OffloadDevice{ID: d.ID, Name: d.Name, Anchor: d.Anchor, Online: d.up() && c.device.up()}
		switch {
		case !o.Online:
			o.Reason, o.Message = sol.OffloadOffline, "the device is not connected"
		case d.refuse[0] != "":
			o.Reason, o.Message = d.refuse[0], d.refuse[1]
		default:
			o.OK, o.Free = true, 1<<40
		}
		out = append(out, o)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Anchor != out[j].Anchor {
			return out[i].Anchor
		}
		return out[i].Name < out[j].Name
	})
	return out, nil
}

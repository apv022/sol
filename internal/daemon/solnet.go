package daemon

import (
	"crypto/sha256"
	"encoding/hex"
	"net/netip"
	"strings"

	"github.com/apv022/sol/internal/identity"
	"github.com/apv022/sol/sdk/go/sol"
)

// Solnet (design/SOLNET.md) is the personal network directory: every device on my signed list
// gets a stable IPv6 ULA address in a /48 derived from my person reference and a stable .sol
// name. It is opt-in per device. This first slice only reports the directory: no interface,
// route or resolver is installed, and status says routing is not_implemented.

// solnetDevice is one listed device in the directory.
type solnetDevice struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Host    string `json:"host"`
	Address string `json:"address"`
	This    bool   `json:"this"`
	Online  bool   `json:"online"`
	Path    string `json:"path,omitempty"`
}

// solnetStatus is sol.solnet.status: whether this device opted in, and the directory.
type solnetStatus struct {
	Enabled bool           `json:"enabled"`
	Routing string         `json:"routing"`
	Prefix  string         `json:"prefix,omitempty"`
	Devices []solnetDevice `json:"devices"`
}

// solnetPrefix is the personal /48: fd + 40 bits of a domain-separated hash of the person.
func solnetPrefix(person identity.Ref) [16]byte {
	sum := sha256.Sum256(append([]byte("solnet/v1/personal\x00"), person...))
	var addr [16]byte
	addr[0] = 0xfd
	copy(addr[1:6], sum[:5])
	return addr
}

// solnetHost is a DNS-safe label from the device name (at most 45 chars) plus the hex address
// suffix, so two devices with the same name never share a host name.
func solnetHost(name string, suffix []byte) string {
	var label strings.Builder
	dash := false
	for _, r := range strings.ToLower(name) {
		if label.Len() >= 45 {
			break
		}
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
			if dash && label.Len() > 0 {
				label.WriteByte('-')
			}
			dash = false
			label.WriteByte(byte(r))
		} else {
			dash = true
		}
	}
	slug := label.String()
	if slug == "" {
		slug = "device"
	}
	return slug + "-" + hex.EncodeToString(suffix) + ".sol"
}

// solnetStatus lists the signed device list as directory entries (empty while off).
func (d *Daemon) solnetStatus() solnetStatus {
	d.trMu.Lock()
	enabled := d.cfg.Solnet
	d.trMu.Unlock()
	status := solnetStatus{Enabled: enabled, Routing: "not_implemented", Devices: []solnetDevice{}}
	if !enabled {
		return status
	}
	bundle, err := d.Keyring.Bundle()
	if err != nil {
		return status
	}
	prefix := solnetPrefix(bundle.Person.Person)
	status.Prefix = netip.PrefixFrom(netip.AddrFrom16(prefix), 48).String()
	local := d.Keyring.DevicePublic()
	for _, member := range bundle.Devices.Devices {
		ref := member.Ref()
		addr := prefix
		sum := sha256.Sum256(append([]byte("solnet/v1/device\x00"), ref...))
		copy(addr[8:], sum[:8])
		row := solnetDevice{ID: identity.ID(ref), Name: member.Name, Host: solnetHost(member.Name, addr[8:]),
			Address: netip.AddrFrom16(addr).String(), This: ref.Equal(local)}
		row.Online = row.This
		if s, ok := d.Sessions.Session(ref); ok {
			row.Online = true
			path := s.Path()
			row.Path = path.Transport
			if row.Path == "" {
				row.Path = path.Via
			}
		}
		status.Devices = append(status.Devices, row)
	}
	return status
}

// setSolnet turns this device's directory on or off and persists it in config.json.
func (d *Daemon) setSolnet(on, dry bool) (any, error) {
	if on && len(d.Keyring.Person()) == 0 {
		return nil, sol.Errorf("bad_request", "join a Sol identity before enabling Solnet")
	}
	if dry {
		return map[string]bool{"dry_run": true, "enabled": on}, nil
	}
	d.trMu.Lock()
	changed := d.cfg.Solnet != on
	if changed {
		cfg := d.cfg
		cfg.Solnet = on
		if err := writeConfig(d.dir, cfg); err != nil {
			d.trMu.Unlock()
			return nil, err
		}
		d.cfg.Solnet = on
	}
	d.trMu.Unlock()
	status := d.solnetStatus()
	if changed {
		d.emitStatus()
	}
	return status, nil
}

// resolveSolnet finds a listed device by host name (case and a trailing dot ignored),
// address or device ID.
func (d *Daemon) resolveSolnet(target string) (solnetDevice, error) {
	status := d.solnetStatus()
	if !status.Enabled {
		return solnetDevice{}, sol.Errorf("unavailable", "Solnet is off on this device")
	}
	name := strings.TrimSuffix(strings.ToLower(target), ".")
	addr, _ := netip.ParseAddr(target)
	for _, row := range status.Devices {
		if row.ID == target || row.Host == name || addr.IsValid() && row.Address == addr.String() {
			return row, nil
		}
	}
	return solnetDevice{}, sol.Errorf("not_found", "device is not in the personal Solnet directory")
}

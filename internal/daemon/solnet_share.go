package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"time"

	"github.com/apv022/sol/internal/identity"
	"github.com/apv022/sol/internal/session"
	"github.com/apv022/sol/sdk/go/sol"
)

// No target host, contacts, credentials or arbitrary command on this endpoint.
type serviceChange struct {
	Device    string `json:"device"`
	Name      string `json:"name"`
	Port      int    `json:"port"`
	Protocol  string `json:"protocol"`
	Operation string `json:"operation"`
}

func (c serviceChange) valid() bool {
	return serviceNameRe.MatchString(c.Name) && c.Port > 0 && c.Port <= 65535 && (c.Protocol == "http" || c.Protocol == "tcp") && (c.Operation == "add" || c.Operation == "remove")
}

// Use the receiver's current signed membership, even on a long-lived session.
func (d *Daemon) serviceAdmin(ref identity.Ref) bool {
	b, err := d.Keyring.Bundle()
	if err != nil {
		return false
	}
	for _, m := range b.Devices.Devices {
		if m.Ref().Equal(ref) {
			return m.Admin()
		}
	}
	return false
}

func (d *Daemon) applyService(c serviceChange, dry bool) error {
	if !c.valid() || c.Device != d.DeviceID() {
		return sol.Errorf("bad_request", "check device, name, port and protocol")
	}
	s := Service{Name: c.Name, Port: c.Port, HTTP: c.Protocol == "http"}
	if err := d.ports.checkService(&s); err != nil {
		return err
	}
	if dry {
		return nil
	}
	if c.Operation == "remove" {
		return d.ports.removeChecked(c.Name, &s)
	}
	if sn, _ := d.solnetNow(); sn != nil {
		sn.mu.Lock()
		proxy := sn.proxyPort
		sn.mu.Unlock()
		if proxy == c.Port {
			return sol.Errorf("bad_request", "cannot share the Solnet proxy")
		}
	}
	for _, t := range d.ports.Tunnels() {
		if t.Port == c.Port {
			return sol.Errorf("bad_request", "cannot share a Sol tunnel")
		}
	}
	_, err := d.ports.AddService(s)
	return err
}

func (d *Daemon) peerEditService(w http.ResponseWriter, r *http.Request) {
	p, ok := session.PeerFrom(r.Context())
	if !ok || p.Relation != session.Self || !p.Person.Equal(d.Keyring.Person()) || !d.serviceAdmin(p.Device) || p.Device.Equal(d.Keyring.DevicePublic()) {
		panic(http.ErrAbortHandler)
	}
	var c serviceChange
	body, err := io.ReadAll(io.LimitReader(r.Body, 2049))
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.DisallowUnknownFields()
	if err != nil || len(body) > 2048 || dec.Decode(&c) != nil || dec.Decode(new(any)) != io.EOF || !c.valid() || c.Device != d.DeviceID() {
		w.WriteHeader(400)
		return
	}
	sn, _ := d.solnetNow()
	if sn == nil || !d.serviceAdmin(p.Device) {
		w.WriteHeader(403)
		return
	}
	if err := d.applyService(c, false); err != nil {
		w.WriteHeader(409)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (d *Daemon) changeService(ctx context.Context, c serviceChange, dry bool) error {
	if !c.valid() {
		return sol.Errorf("bad_request", "use a lowercase service name, port 1–65535 and HTTP or TCP")
	}
	if c.Device == d.DeviceID() {
		return d.applyService(c, dry)
	}
	ref, err := identity.ParseID(c.Device)
	sn, _ := d.solnetNow()
	if err != nil || sn == nil || !d.listedSibling(c.Device) || !d.serviceAdmin(d.Keyring.DevicePublic()) {
		return sol.Errorf("forbidden", "use a paired admin device with Solnet enabled")
	}
	ss, ok := d.Sessions.Session(ref)
	if !ok {
		return sol.Errorf("unavailable", "device offline")
	}
	p := ss.Peer()
	if p.Relation != session.Self || !p.Person.Equal(d.Keyring.Person()) || !p.Device.Equal(ref) {
		return sol.Errorf("forbidden", "not your paired device")
	}
	if dry {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	data, _ := json.Marshal(c)
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, "http://peer"+SolnetPath+"/services", bytes.NewReader(data))
	req.Header.Set("Content-Type", "application/json")
	client := *ss.HTTPClient()
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := client.Do(req)
	if err != nil {
		return sol.Errorf("unavailable", "could not confirm change; check the device's services")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		return sol.Errorf("conflict", "device refused the change; check the name, reserved ports and current sharing")
	}
	return nil
}

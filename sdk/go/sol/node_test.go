package sol

import (
	"encoding/json"
	"strings"
	"testing"
)

const nodeManifest = `{
 "id":"gallery","name":"Gallery","version":"1.0.0","exec":"gallery",
 "operator":{"service":"photos-2","description":"Published albums","node":{
 "port":8721,"capacity":8,"storage_bytes":1073741824,"bandwidth_bytes_per_second":65536,
 "identity_volume":"signer","data_volume":"albums",
 "status":"gallery.view_state","start":"gallery.node.on","stop":"gallery.node.off","health":"gallery.check"}},
 "actions":[
 {"name":"gallery.view_state","effect":"read"},
 {"name":"gallery.node.on","effect":"write","input":{"type":"object"}},
 {"name":"gallery.node.off","effect":"write"},
 {"name":"gallery.check","effect":"read"},
 {"name":"gallery.browse","effect":"read"}]
}`

func TestOperatorNode(t *testing.T) {
	m, err := ParseManifest([]byte(nodeManifest))
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	got, err := ParseManifest(b)
	if err != nil || got.Operator == nil || got.Operator.Node == nil || *got.Operator.Node != *m.Operator.Node || got.PairedUI || len(got.Scopes) != 0 || got.Updates != nil {
		t.Fatal("node changed metadata or granted authority")
	}
	for _, a := range m.Actions {
		if m.IsNodeAction(a.Name) != (a.Name != "gallery.browse") {
			t.Errorf("incorrect reservation for %s", a.Name)
		}
	}
	for _, name := range []string{"", "gallery.node", "gallery.node.on.extra", "other.node.on", "GALLERY.CHECK"} {
		if m.IsNodeAction(name) {
			t.Error("inexact match")
		}
	}
	m.Operator.Node = nil
	if m.IsNodeAction("gallery.check") || m.Validate() != nil {
		t.Fatal("display hint reserved an action")
	}
	m.Operator = nil
	if m.IsNodeAction("gallery.node.on") {
		t.Fatal("legacy app reserved an action")
	}
}

func TestOperatorNodeValidation(t *testing.T) {
	for _, bad := range []string{
		`"port":0`, `"port":65536`, `"port":1.2`, `"port":"8721"`, `"port":null`,
		`"port":8721,"port":80`, `"Port":8721`, `"host":"localhost"`,
		`"port":8721,"url":"https://other"`, `"port":8721,"exec":"run"`,
		`"port":8721,"updates":{}`, `"port":8721,"grant":true`,
	} {
		if _, err := ParseManifest([]byte(strings.Replace(nodeManifest, `"port":8721`, bad, 1))); err == nil {
			t.Errorf("accepted %s", bad)
		}
	}
	for name, change := range map[string]func(*Manifest){
		"unknown":       func(m *Manifest) { m.Operator.Node.Status = "gallery.missing" },
		"delegated":     func(m *Manifest) { m.Operator.Node.Health = "other.check" },
		"alias":         func(m *Manifest) { m.Operator.Node.Start = m.Operator.Node.Stop },
		"unsafe":        func(m *Manifest) { m.Actions[3].Name = "gallery.a;cmd"; m.Operator.Node.Health = m.Actions[3].Name },
		"wrong effect":  func(m *Manifest) { m.Operator.Node.Start = "gallery.browse" },
		"destructive":   func(m *Manifest) { m.Actions[2].Effect = EffectDestructive },
		"secret":        func(m *Manifest) { m.Actions[3].OutputSecret = true },
		"parameters":    func(m *Manifest) { m.Actions[1].Input.Properties = map[string]*Schema{"command": {Type: "string"}} },
		"capacity":      func(m *Manifest) { m.Operator.Node.Capacity = -1 },
		"storage":       func(m *Manifest) { m.Operator.Node.StorageBytes = 1 << 53 },
		"bandwidth":     func(m *Manifest) { m.Operator.Node.BandwidthBytesPerSecond = -1 },
		"identity path": func(m *Manifest) { m.Operator.Node.IdentityVolume = "/home" },
		"data path":     func(m *Manifest) { m.Operator.Node.DataVolume = "../keys" },
	} {
		t.Run(name, func(t *testing.T) {
			m, err := ParseManifest([]byte(nodeManifest))
			if err != nil {
				t.Fatal(err)
			}
			change(m)
			if m.Validate() == nil {
				t.Fatal("accepted invalid node")
			}
		})
	}
}

func TestNodeStatus(t *testing.T) {
	var status NodeStatus
	if err := json.Unmarshal([]byte(`{"running":true,"healthy":false}`), &status); err != nil || !status.Running || status.Healthy {
		t.Fatal("bad status")
	}
	for _, bad := range []string{`{}`, `null`, `{"running":true}`, `{"running":true,"Healthy":false}`, `{"running":"true","healthy":true}`, `{"running":null,"healthy":true}`, `{"running":true,"healthy":true,"healthy":false}`, `{"running":false,"healthy":false,"message":"untrusted"}`} {
		if json.Unmarshal([]byte(bad), &status) == nil {
			t.Fatal("invalid node response accepted")
		}
	}
}

func TestOperatorPreservesApprovalPolicy(t *testing.T) {
	if _, err := ParseManifest([]byte(strings.Replace(nodeManifest, `"effect":"write"`, `"effect":"write","approval":"always"`, 1))); err == nil {
		t.Fatal("node must not bypass Inbox-only approval")
	}
}

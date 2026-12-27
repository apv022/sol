package sol

import (
	"encoding/json"
	"errors"
	"regexp"
	"strings"
)

// NodeSpec identifies a separately managed HTTP listener on 127.0.0.1.
// The app implements four distinct owner-only actions with empty inputs.
// The port is a hint, never permission to register, route or contact it.
// Capacity (concurrent clients), storage and egress are app-enforced hints.
// Zero means unspecified. Volume names describe persistent app-owned state,
// never filesystem paths. Updates remain governed by Manifest.Updates.
type NodeSpec struct {
	Status                  string `json:"status"`
	Start                   string `json:"start"`
	Stop                    string `json:"stop"`
	Health                  string `json:"health"`
	Port                    int    `json:"port"`
	Capacity                int64  `json:"capacity,omitempty"`
	StorageBytes            int64  `json:"storage_bytes,omitempty"`
	BandwidthBytesPerSecond int64  `json:"bandwidth_bytes_per_second,omitempty"`
	IdentityVolume          string `json:"identity_volume,omitempty"`
	DataVolume              string `json:"data_volume,omitempty"`
}

// NodeStatus is the complete response of every node action. Its contents
// are app-reported and cannot establish reachability or authorize routing.
type NodeStatus struct {
	Running bool `json:"running"`
	Healthy bool `json:"healthy"`
}

// UnmarshalJSON requires both flags and rejects additional output.
func (s *NodeStatus) UnmarshalJSON(raw []byte) error {
	if err := uniqueFields(raw, "node status"); err != nil {
		return err
	}
	var flags map[string]bool
	if err := json.Unmarshal(raw, &flags); err != nil {
		return err
	}
	if len(flags) != 2 {
		return errors.New("expected running and healthy")
	}
	*s = NodeStatus{Running: flags["running"], Healthy: flags["healthy"]}
	return nil
}

// UnmarshalJSON rejects ambiguous declarations and extra directives.
func (n *NodeSpec) UnmarshalJSON(raw []byte) error {
	if err := uniqueFields(raw, "node"); err != nil {
		return err
	}
	type spec NodeSpec
	var fields spec
	if err := json.Unmarshal(raw, &fields); err != nil {
		return err
	}
	*n = NodeSpec(fields)
	return nil
}

// IsNodeAction reports whether an exact action name is reserved for the
// local operator. Dispatchers must exclude these actions from delegation.
func (m *Manifest) IsNodeAction(name string) bool {
	if m == nil || m.Operator == nil || m.Operator.Node == nil || name == "" {
		return false
	}
	n := m.Operator.Node
	return name == n.Status || name == n.Start || name == n.Stop || name == n.Health
}

var nodeVerb = regexp.MustCompile(`^[a-z][a-z0-9_-]*(\.[a-z][a-z0-9_-]*)*$`)

func (n *NodeSpec) validate(m *Manifest) error {
	if n.Port < 1 || n.Port > 65535 {
		return errors.New("app.json: expected an HTTP port in 1–65535")
	}
	const maxExact = 1<<53 - 1 // clients also consume these numbers in JavaScript
	for _, limit := range []int64{n.Capacity, n.StorageBytes, n.BandwidthBytesPerSecond} {
		if limit < 0 || limit > maxExact {
			return errors.New("app.json: invalid node limit")
		}
	}
	for _, label := range []string{n.IdentityVolume, n.DataVolume} {
		if label != "" && !operatorService.MatchString(label) {
			return errors.New("app.json: invalid logical node volume")
		}
	}
	seen := map[string]bool{}
	for i, name := range []string{n.Status, n.Health, n.Start, n.Stop} {
		verb, own := strings.CutPrefix(name, m.ID+".")
		a, ok := m.Action(name)
		if !own || len(name) > 128 || !nodeVerb.MatchString(verb) || seen[name] || !ok {
			return errors.New("app.json: expected four distinct declared node actions owned by the app")
		}
		seen[name] = true
		effect := EffectRead
		if i >= 2 {
			effect = EffectWrite
		}
		if a.Approval == ApprovalAlways || a.Effect != effect || a.OutputSecret || a.Within != "" {
			return errors.New("app.json: invalid node action effect or access")
		}
		if s := a.Input; s != nil && (s.Type != "object" || len(s.Required) != 0 || len(s.Properties) != 0 || s.Items != nil || len(s.Enum) != 0 || s.Secret) {
			return errors.New("app.json: node action input must be an empty object")
		}
	}
	return nil
}

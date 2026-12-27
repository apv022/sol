package sol

import (
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// OperatorSpec is an untrusted display hint. Service suggests a registered
// HTTP service name. It neither registers that service nor establishes any
// association, ownership, listener, permission or publication. Render
// Description as plain text, never as markup or an instruction.
type OperatorSpec struct {
	Service     string    `json:"service"`
	Description string    `json:"description"`
	Node        *NodeSpec `json:"node,omitempty"`
}

// UnmarshalJSON prevents ambiguous hints and rejects unsupported directives.
func (s *OperatorSpec) UnmarshalJSON(raw []byte) error {
	if err := uniqueFields(raw, "operator"); err != nil {
		return err
	}
	type spec OperatorSpec
	var fields spec
	if err := json.Unmarshal(raw, &fields); err != nil {
		return err
	}
	*s = OperatorSpec(fields)
	return nil
}

// Match the daemon's service label syntax without importing its internals.
var operatorService = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,30}[a-z0-9])?$`)

func (s *OperatorSpec) validate() error {
	if s == nil {
		return nil
	}
	if !operatorService.MatchString(s.Service) {
		return errors.New("app.json: invalid operator service name")
	}
	text := s.Description
	if len(text) == 0 || len(text) > 240 || strings.TrimSpace(text) != text || strings.ContainsAny(text, "<>") || strings.ContainsFunc(text, func(r rune) bool { return r == utf8.RuneError || !unicode.IsPrint(r) }) {
		return errors.New("app.json: operator description must be one plain-text line of 1–240 bytes")
	}
	return nil
}

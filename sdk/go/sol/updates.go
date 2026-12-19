package sol

import (
	"bytes"
	"encoding/base32"
	"encoding/json"
	"errors"
	"strings"
)

// UpdateSource declares a signed channel format, never a command or download URL.
type UpdateSource struct {
	Method    string `json:"method"`
	Format    string `json:"format"`
	Publisher string `json:"publisher"`
}

// UnmarshalJSON refuses extra instructions, including URL and command fields.
func (s *UpdateSource) UnmarshalJSON(raw []byte) error {
	type source UpdateSource
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	return dec.Decode((*source)(s))
}

func (s *UpdateSource) validate(exec string) error {
	if s == nil {
		return nil
	}
	external := strings.HasPrefix(exec, "external:android:")
	if s.Method != "sol-channel" || strings.HasPrefix(exec, "builtin:") || exec == "external" ||
		(external && s.Format != "apk") || (!external && s.Format != "sol-app") {
		return errors.New("app.json: unsupported update method or artifact format")
	}
	if s.Publisher == "install" && !external {
		return nil
	}
	encoding := base32.StdEncoding.WithPadding(base32.NoPadding)
	key, err := encoding.DecodeString(strings.ToUpper(s.Publisher))
	if err != nil || len(key) != 32 || strings.ToLower(encoding.EncodeToString(key)) != s.Publisher {
		return errors.New("app.json: expected a signing channel ID")
	}
	return nil
}

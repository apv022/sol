package sol

import (
	"bytes"
	"encoding/base32"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
)

// UpdateSource declares a signed channel format, never a command or download URL.
type UpdateSource struct {
	Package    string `json:"package,omitempty"`
	Cert       string `json:"cert,omitempty"`
	Repository string `json:"repository,omitempty"`
	Method     string `json:"method"`
	Format     string `json:"format"`
	Publisher  string `json:"publisher"`
}

// json.Unmarshal otherwise merges duplicate objects, including case aliases.
// Check the keys before decoding into any registration or installed manifest.
// Preserve unrelated extension fields on the enclosing object.
func uniqueFields(raw []byte, section string) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
		return errors.New("expected JSON object")
	}
	seen := map[string]bool{}
	for dec.More() {
		token, err := dec.Token()
		if err != nil {
			return err
		}
		key := token.(string)
		switch section {
		case "updates":
			switch key {
			case "method", "format", "publisher", "repository", "package", "cert":
			default:
				return errors.New("unknown update source field")
			}
		case "operator":
			if key != "service" && key != "description" && key != "node" {
				return errors.New("unknown operator field")
			}
		case "node":
			switch key {
			case "status", "start", "stop", "health", "port", "capacity", "storage_bytes", "bandwidth_bytes_per_second", "identity_volume", "data_volume":
			default:
				return errors.New("unknown node field")
			}
		case "node status":
			if key != "running" && key != "healthy" {
				return errors.New("unknown node status field")
			}
		default:
			for _, reserved := range []string{"id", "version", "exec", "updates", "operator"} {
				if strings.EqualFold(key, reserved) && key != reserved {
					return errors.New("invalid case for reserved manifest field")
				}
			}
		}
		if seen[key] {
			return errors.New("duplicate manifest field")
		}
		seen[key] = true
		var value json.RawMessage
		if err := dec.Decode(&value); err != nil {
			return err
		}
		if (section != "manifest" || key == "updates" || key == "operator") && string(value) == "null" {
			return errors.New("empty manifest declaration")
		}
	}
	return nil
}

func (m *Manifest) UnmarshalJSON(raw []byte) error {
	if err := uniqueFields(raw, "manifest"); err != nil {
		return err
	}
	type manifest Manifest
	return json.Unmarshal(raw, (*manifest)(m))
}

func (s *UpdateSource) UnmarshalJSON(raw []byte) error {
	if err := uniqueFields(raw, "updates"); err != nil {
		return err
	}
	type source UpdateSource
	var fields source
	if err := json.Unmarshal(raw, &fields); err != nil {
		return err
	}
	*s = UpdateSource(fields)
	return nil
}

var updateCert = regexp.MustCompile(`^[a-f0-9]{64}$`)
var releaseRepo = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9-]{0,38}/[a-zA-Z0-9][a-zA-Z0-9._-]{0,99}$`)

func (s *UpdateSource) validate(exec string) error {
	if s == nil {
		return nil
	}
	external := strings.HasPrefix(exec, "external:android:")
	if (s.Package != "" || s.Cert != "") && (s.Package == "" || exec != "external:android:"+s.Package || !updateCert.MatchString(s.Cert)) {
		return errors.New("app.json: expected the Android package and SHA-256 certificate fingerprint")
	}
	if s.Method == "github-channel" {
		if (external && s.Package == "") || !releaseRepo.MatchString(s.Repository) || s.Publisher == "install" {
			return errors.New("app.json: expected a GitHub repository, exact publisher and APK identity if applicable")
		}
	} else if s.Method != "sol-channel" || s.Repository != "" {
		return errors.New("app.json: unsupported update source")
	}
	if strings.HasPrefix(exec, "builtin:") || exec == "external" ||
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

// ValidateDesktop checks the declaration for a packaged computer app before
// using any part of it in a release request.
func (s UpdateSource) ValidateDesktop() error { return s.validate("run") }

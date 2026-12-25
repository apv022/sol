package sol

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
)

// AuditVersion marks records generated under the current data-minimizing audit policy.
const AuditVersion = 2

// AuditDigest records a fingerprint only for actions that do not declare sensitive inputs
// or outputs. A schema with secret fields is sensitive even if the fields were omitted.
func (a ActionSpec) AuditDigest(args json.RawMessage) string {
	if a.SecretArgs() || a.OutputSecret {
		return ""
	}
	sum := sha256.Sum256(args)
	return "sha256:" + hex.EncodeToString(sum[:])
}

// AuditResult returns an action's outcome, excluding details for sensitive actions.
func (a ActionSpec) AuditResult(err error) string {
	if err == nil {
		return "ok"
	}
	if a.SecretArgs() || a.OutputSecret {
		return "error: action failed"
	}
	return "error: " + err.Error()
}

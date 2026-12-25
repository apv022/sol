package sol_test

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/apv022/sol/sdk/go/sol"
)

func TestAuditSummary(t *testing.T) {
	args := json.RawMessage(`{"value":"fixture"}`)
	plain := sol.ActionSpec{}
	sensitive := sol.ActionSpec{Input: &sol.Schema{Properties: map[string]*sol.Schema{"value": {Secret: true}}}}
	if !strings.HasPrefix(plain.AuditDigest(args), "sha256:") || plain.AuditResult(nil) != "ok" {
		t.Fatal("ordinary audit summary missing")
	}
	for _, spec := range []sol.ActionSpec{sensitive, {OutputSecret: true}} {
		if spec.AuditDigest(args) != "" || spec.AuditResult(errors.New("fixture")) != "error: action failed" || spec.AuditResult(nil) != "ok" {
			t.Fatal("sensitive action retained details")
		}
	}
}

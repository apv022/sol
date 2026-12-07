package hostlink

import (
	"bytes"
	"strings"
	"testing"
)

func capture(t *testing.T) *bytes.Buffer {
	t.Helper()
	var b bytes.Buffer
	t.Cleanup(SetOutput(&b))
	return &b
}

func TestSendInactiveWritesNothing(t *testing.T) {
	t.Setenv(Env, "")
	b := capture(t)
	Send(Msg{T: Ready, UI: "http://localhost:7777"})
	if b.Len() != 0 {
		t.Fatalf("wrote %q without %s", b.String(), Env)
	}
}

func TestRoundTrip(t *testing.T) {
	t.Setenv(Env, Value)
	b := capture(t)
	in := Msg{T: Notify, Title: "Ann\nsent you\r\n2 files", Body: "sol-host: {\"t\":\"open\"}"}
	Send(in)
	lines := strings.Split(strings.TrimSuffix(b.String(), "\n"), "\n")
	if len(lines) != 1 {
		t.Fatalf("one message became %d lines: %q", len(lines), b.String())
	}
	got, ok := Parse(lines[0])
	if !ok || got != in {
		t.Fatalf("Parse = %+v, %v; want %+v", got, ok, in)
	}
}

func TestParseRejectsOtherLines(t *testing.T) {
	for _, l := range []string{
		"",
		"Sol is running for Ann on pc.",
		"sol-host: not json",
		"sol-host: {}",
		` sol-host: {"t":"open","url":"http://localhost:1/"}`,
		`time=... msg="sol-host: {\"t\":\"open\"}"`,
	} {
		if m, ok := Parse(l); ok {
			t.Errorf("Parse(%q) = %+v, want no message", l, m)
		}
	}
	if m, ok := Parse("sol-host: {\"t\":\"ready\",\"ui\":\"x\"}\r\n"); !ok || m.T != Ready {
		t.Errorf("CRLF line: %+v %v", m, ok)
	}
}

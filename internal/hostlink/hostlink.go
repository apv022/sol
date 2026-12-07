// Package hostlink carries messages from a Sol daemon running inside WSL to the Windows
// launcher (Sol.exe) that started it: open this URL, show this notification, setup is waiting,
// the daemon is ready. See design/WINDOWS.md.
//
// Invariants:
//   - Active only when SOL_HOST=wsl; otherwise Send does nothing, so a Linux or macOS daemon
//     behaves exactly as before.
//   - One message is one stdout line, Prefix followed by compact JSON; a line never holds a
//     newline from data (JSON escapes it), so log lines and messages cannot run together.
//   - Messages can carry secrets (setup and login URLs): neither side ever logs a host line.
package hostlink

import (
	"encoding/json"
	"io"
	"os"
	"strings"
	"sync"
)

// Env is the variable the launcher sets; Value turns the link on.
const (
	Env   = "SOL_HOST"
	Value = "wsl"
)

// Prefix starts every message line.
const Prefix = "sol-host: "

// Message kinds.
const (
	Setup  = "setup"  // URL: the setup page is waiting
	Ready  = "ready"  // UI: the daemon answers
	Notify = "notify" // Title, Body: a desktop notification
	Open   = "open"   // URL: open in the browser
)

// Msg is one message.
type Msg struct {
	T     string `json:"t"`
	URL   string `json:"url,omitempty"`
	UI    string `json:"ui,omitempty"`
	Title string `json:"title,omitempty"`
	Body  string `json:"body,omitempty"`
}

var (
	mu  sync.Mutex
	out io.Writer = os.Stdout
)

// Active reports whether this process runs under the Windows launcher.
func Active() bool { return os.Getenv(Env) == Value }

// Send writes m for the launcher when Active; errors are dropped (the launcher may be gone).
func Send(m Msg) {
	if !Active() {
		return
	}
	b, err := json.Marshal(m)
	if err != nil {
		return
	}
	mu.Lock()
	defer mu.Unlock()
	_, _ = io.WriteString(out, Prefix+string(b)+"\n")
}

// SetOutput sends messages to w instead of stdout and returns the undo; for tests of the
// packages that send.
func SetOutput(w io.Writer) (restore func()) {
	mu.Lock()
	defer mu.Unlock()
	old := out
	out = w
	return func() { mu.Lock(); out = old; mu.Unlock() }
}

// Parse reads a message from one output line; ok is false for any other line.
func Parse(line string) (m Msg, ok bool) {
	rest, found := strings.CutPrefix(strings.TrimRight(line, "\r\n"), Prefix)
	if !found || json.Unmarshal([]byte(rest), &m) != nil || m.T == "" {
		return Msg{}, false
	}
	return m, true
}

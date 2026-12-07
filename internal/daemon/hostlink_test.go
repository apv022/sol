package daemon

import (
	"bytes"
	"io"
	"log/slog"
	"strings"
	"testing"

	"github.com/apv022/sol/internal/hostlink"
)

// Under the Windows launcher the daemon runs no notifier or browser of its own: it asks
// Sol.exe, one host line each (design/WINDOWS.md).
func TestHostLinkNotifyAndOpen(t *testing.T) {
	t.Setenv(hostlink.Env, hostlink.Value)
	t.Setenv("SOL_NOTIFY", "")
	t.Setenv("SOL_NO_BROWSER", "")
	var b bytes.Buffer
	t.Cleanup(hostlink.SetOutput(&b))
	if !osNotifierAvailable() {
		t.Fatal("no notifier under the launcher")
	}
	osNotify(slog.New(slog.NewTextHandler(io.Discard, nil)))(Notification{Title: "Ann", Body: "sent you a file"})
	if !openURL("http://localhost:7777/x") {
		t.Fatal("openURL refused")
	}
	var got []hostlink.Msg
	for _, l := range strings.Split(strings.TrimSpace(b.String()), "\n") {
		m, ok := hostlink.Parse(l)
		if !ok {
			t.Fatalf("not a host line: %q", l)
		}
		got = append(got, m)
	}
	want := []hostlink.Msg{{T: hostlink.Notify, Title: "Ann", Body: "sent you a file"}, {T: hostlink.Open, URL: "http://localhost:7777/x"}}
	if len(got) != 2 || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

// SOL_NOTIFY=off still wins under the launcher.
func TestHostLinkNotifyOff(t *testing.T) {
	t.Setenv(hostlink.Env, hostlink.Value)
	t.Setenv("SOL_NOTIFY", "off")
	if osNotifierAvailable() {
		t.Fatal("SOL_NOTIFY=off ignored")
	}
}

func TestDefaultFiles(t *testing.T) {
	env := map[string]string{}
	get := func(k string) string { return env[k] }
	if got := defaultFiles(get); !strings.HasSuffix(got, "SolDrive") {
		t.Fatalf("default %q", got)
	}
	env[DefaultFilesEnv] = "/mnt/c/Users/Ann/SolDrive/"
	if got := defaultFiles(get); got != "/mnt/c/Users/Ann/SolDrive" {
		t.Fatalf("from env %q", got)
	}
	env[DefaultFilesEnv] = "relative/dir"
	if got := defaultFiles(get); got == "relative/dir" {
		t.Fatal("a relative SOL_DEFAULT_FILES was used")
	}
}

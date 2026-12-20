package e2e

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/apv022/sol/internal/builtins"
	sold "github.com/apv022/sol/internal/daemon"
	"github.com/apv022/sol/internal/feeds"
)

func TestRetainedFiles(t *testing.T) {
	bi := builtins.All()
	gate := newGate()
	old := startGated(t, sold.InitOptions{Name: "Owner", Device: "founder"}, bi, gate)
	src := joinNode(t, old, bi)
	waitSession(t, old, src)
	on := true
	if _, err := old.UpdateDevice(t.Context(), src.DeviceID(), sold.DevicePatch{Admin: &on}); err != nil {
		t.Fatal(err)
	}
	listed := func(d *sold.Daemon, path, name string) bool {
		code, b := call(t, d, "files.list", fmt.Sprintf(`{"path":"%s"}`, path))
		return code == 200 && strings.Contains(b, `"name":"`+name+`"`)
	}
	ready := func(d *sold.Daemon) {
		eventually(t, "files ready", func() bool { c, _ := call(t, d, "files.status", "{}"); return c == 200 })
	}
	ready(old)
	ready(src)
	for _, dir := range []string{"Retired", "Empty", "Online", "Deleted", "Gone"} {
		historyCall(t, old, "files.mkdir", fmt.Sprintf(`{"path":"%s"}`, dir))
	}
	historyCall(t, old, "files.write", `{"path":"Retired/item","text":"held bytes"}`)
	historyCall(t, old, "files.write", `{"path":"Online/item","text":"remote bytes"}`)
	historyCall(t, old, "files.delete", `{"paths":["Deleted"]}`)
	historyCall(t, old, "files.move", `{"from":"Gone","to":"Moved"}`)
	historyCall(t, src, "files.write", `{"path":"Online/live","text":"current"}`)
	path := func(d *sold.Daemon, p string) string { return filepath.Join(d.Dir(), "SolDrive", p) }
	eventually(t, "retained source", func() bool {
		b, e := os.ReadFile(path(src, "Online/item"))
		return e == nil && string(b) == "remote bytes" && listed(src, "Retired", "item") && listed(src, "/", "Empty") && listed(src, "/", "Moved") && !listed(src, "/", "Gone") && !listed(src, "/", "Deleted")
	})
	gate.set(false)
	if err := src.RemoveDevice(old.DeviceID()); err != nil {
		t.Fatal(err)
	}
	fresh := joinNode(t, src, bi)
	ready(fresh)
	waitSession(t, fresh, src)
	eventually(t, "current path", func() bool { return listed(fresh, "Online", "live") })
	historyCall(t, fresh, "files.ondemand", `{"path":"Online"}`)
	if _, err := fresh.Blobs.Put(bytes.NewBufferString("held bytes")); err != nil {
		t.Fatal(err)
	}
	if listed(fresh, "/", "Retired") || listed(fresh, "Online", "item") {
		t.Fatal("unexpected retired metadata")
	}
	const route = "/admin/v1/history/files"
	cl, err := sold.ConnectLocal(src.Dir())
	if err != nil {
		t.Fatal(err)
	}
	other, err := sold.ConnectLocal(fresh.Dir())
	if err != nil {
		t.Fatal(err)
	}
	var report sold.HistoryReport
	if other.Do(t.Context(), "GET", route, nil, &report) == nil {
		t.Fatal("non-manager admitted")
	}
	preview := func() sold.HistoryReport {
		var r sold.HistoryReport
		if e := cl.Do(t.Context(), "GET", route, nil, &r); e != nil {
			t.Fatal(e)
		}
		return r
	}
	stale := preview()
	if stale.Review == "" {
		t.Fatalf("empty plan %+v", stale)
	}
	historyCall(t, src, "files.mkdir", `{"path":"Active"}`)
	if cl.Do(t.Context(), "POST", route+"/"+stale.Review, nil, &report) == nil {
		t.Fatal("accepted stale review")
	}
	plan := preview()
	if err := cl.Do(t.Context(), "POST", route+"/"+plan.Review, nil, &report); err != nil || report.Appended < 3 {
		t.Fatalf("apply %+v %v", report, err)
	}
	eventually(t, "recovered Files index", func() bool {
		return listed(fresh, "/", "Empty") && listed(fresh, "Retired", "item") && listed(fresh, "Online", "item") && listed(fresh, "/", "Active")
	})
	eventually(t, "kept file", func() bool {
		b, e := os.ReadFile(path(fresh, "Retired/item"))
		return e == nil && string(b) == "held bytes"
	})
	if _, err := os.Stat(path(fresh, "Online/item")); !os.IsNotExist(err) {
		t.Fatal("on demand downloaded")
	}
	h := strings.TrimPrefix(historyCall(t, fresh, "files.read", `{"path":"Online/item"}`)["blob"].(string), "sha256:")
	if fresh.Blobs.Has(h) {
		t.Fatal("resident before open")
	}
	if code, b := ui(t, fresh, "files", "GET", "/raw?path=Online%2Fitem", "", "", nil); code != 200 || b != "remote bytes" {
		t.Fatalf("open %d %q", code, b)
	}
	if listed(fresh, "/", "Gone") || listed(fresh, "/", "Deleted") || !listed(fresh, "Online", "live") {
		t.Fatal("changed live or deleted path")
	}
	addr := feeds.Address(src.PersonID(), "files", "tree")
	if fresh.Store.Heads(addr)[old.DeviceID()] != 0 {
		t.Fatal("retired chain admitted")
	}
	if again := preview(); again.Fields != 0 || again.Review != "" {
		t.Fatalf("retry %+v", again)
	}
	t.Logf("recovered %d paths, retired head absent, on-demand bytes read through Files", report.Appended)
}

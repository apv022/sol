package e2e

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/netip"
	"testing"

	"github.com/apv022/sol/internal/builtins"
	sold "github.com/apv022/sol/internal/daemon"
	"github.com/apv022/sol/internal/feeds"
	"github.com/apv022/sol/internal/identity"
	"github.com/apv022/sol/internal/replicate"
	"github.com/apv022/sol/sdk/go/crdt"
)

func historyCall(t *testing.T, d *sold.Daemon, action, args string) map[string]any {
	t.Helper()
	code, body := call(t, d, action, args)
	var result map[string]any
	if code != 200 || json.Unmarshal([]byte(body), &result) != nil {
		t.Fatalf("%s: %d %s", action, code, body)
	}
	return result
}

func historyCounts(t *testing.T, d *sold.Daemon) [5]int {
	var counts [5]int
	for i, q := range [][3]string{
		{"tasks.list_lists", "{}", "lists"},
		{"tasks.list", `{"smart":"all"}`, "tasks"},
		{"tasks.list", `{"smart":"completed"}`, "tasks"},
		{"calendar.list_calendars", "{}", "calendars"},
		{"calendar.agenda", `{"from":"2024-01-15","to":"2024-01-19","zone":"UTC"}`, "occurrences"},
	} {
		a, _ := historyCall(t, d, q[0], q[1])[q[2]].([]any)
		counts[i] = len(a)
	}
	return counts
}

// TestRetainedHistory exercises real daemons. A removed laptop created both
// collections. A phone still on the device list wrote into the missing list.
func TestRetainedHistory(t *testing.T) {
	bi := builtins.All()
	gate := newGate()
	old := startGated(t, sold.InitOptions{Name: "Owner", Device: "founder"}, bi, gate)
	src := joinNode(t, old, bi)
	waitSession(t, old, src)
	on := true
	if _, err := old.UpdateDevice(t.Context(), src.DeviceID(), sold.DevicePatch{Admin: &on}); err != nil {
		t.Fatal(err)
	}
	phone := joinNode(t, src, bi)
	waitSession(t, phone, src)
	ready := func(d *sold.Daemon) {
		eventually(t, "apps ready", func() bool {
			a, _ := call(t, d, "tasks.list_lists", "{}")
			b, _ := call(t, d, "calendar.list_calendars", "{}")
			return a == 200 && b == 200
		})
	}
	for _, d := range []*sold.Daemon{old, src, phone} {
		ready(d)
	}
	list := historyCall(t, old, "tasks.create_list", `{"name":"Original"}`)["list"].(map[string]any)["id"].(string)
	cid := historyCall(t, old, "calendar.create_calendar", `{"name":"Past"}`)["calendar"].(map[string]any)["id"].(string)
	series := historyCall(t, old, "calendar.add", fmt.Sprintf(`{"calendar":"%s","title":"Visit","start":"2024-01-15T18:00","zone":"UTC","repeat":"daily"}`, cid))["event"].(map[string]any)["id"].(string)
	historyCall(t, old, "calendar.delete", fmt.Sprintf(`{"id":"%s","at":"20240117T180000Z","span":"this"}`, series))
	historyCall(t, old, "calendar.update", fmt.Sprintf(`{"id":"%s@20240116T180000Z","title":"Exception"}`, series))
	eventually(t, "phone has owner records", func() bool { return historyCounts(t, phone) == [5]int{1, 0, 0, 1, 3} })
	var original string
	for j := 0; j < 41; j++ {
		writer := phone
		if j == 40 {
			writer = old
		}
		id := historyCall(t, writer, "tasks.add", fmt.Sprintf(`{"list":"%s","title":"Sample%d"}`, list, j))["task"].(map[string]any)["id"].(string)
		if j < 34 {
			historyCall(t, phone, "tasks.complete", fmt.Sprintf(`{"id":"%s"}`, id))
		}
		original = id
	}
	full := [5]int{1, 7, 34, 1, 3}
	eventually(t, "manager and phone have all fields", func() bool { return historyCounts(t, src) == full && historyCounts(t, phone) == full })
	addr := feeds.Address(src.PersonID(), "tasks", "list."+list)
	// Compare the local app writer, the manager's durable copy, a third-party
	// relay within the same person, and the receiver. Never infer it from owner.
	first := func(d *sold.Daemon) feeds.Entry {
		entries, err := d.Store.Read(addr, 1, 200)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range entries {
			if e.Device == phone.DeviceID() && e.Seq == 1 {
				return e
			}
		}
		t.Fatal("missing first phone write")
		return feeds.Entry{}
	}
	local := first(phone)
	var batch struct {
		Ops []crdt.MapOp `json:"ops"`
	}
	if err := json.Unmarshal(local.Body, &batch); err != nil || len(batch.Ops) == 0 {
		t.Fatal("no phone fields")
	}
	for _, op := range batch.Ops {
		if op.Stamp.Device != phone.DeviceID() {
			t.Fatal("phone operation misattributed")
		}
	}
	if first(src).Hash != local.Hash {
		t.Fatal("forwarder rewrote phone entry")
	}
	manager, _ := identity.ParseID(src.DeviceID())
	s, ok := phone.Sessions.Session(manager)
	if !ok {
		t.Fatal("manager session lost")
	}
	resp, err := s.HTTPClient().Get("http://peer/p/paired-app-ui/tasks/")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode/100 == 2 {
		t.Fatal("unexpected hosted builtin")
	}
	t.Logf("phone action, embedded op stamps, local chain and manager copy agree; hosted Tasks status %d", resp.StatusCode)
	gate.set(false)
	if err := src.RemoveDevice(old.DeviceID()); err != nil {
		t.Fatal(err)
	}
	eventually(t, "phone sees removal", func() bool { return len(phone.Devices()) == 2 })
	fresh := joinNode(t, src, bi)
	ready(fresh)
	waitSession(t, fresh, src)
	relay, ok := fresh.Sessions.Session(manager)
	if !ok {
		t.Fatal("missing forwarding session")
	}
	forwarded := false
	for _, m := range rawSync(t, relay, replicate.Request{All: true, Feeds: map[string]map[string]uint64{}}) {
		if e := m.Entry; e != nil && e.Feed == addr && e.Device == local.Device && e.Seq == local.Seq {
			forwarded = bytes.Equal(e.Sig, local.Sig) && bytes.Equal(e.Body, local.Body)
		}
	}
	if !forwarded {
		t.Fatal("phone write not relayed intact")
	}
	eventually(t, "phone entries without list", func() bool { return fresh.Store.Heads(addr)[phone.DeviceID()] == 74 })
	if first(fresh).Hash != local.Hash {
		t.Fatal("receiver rewrote phone entry")
	}
	if got := historyCounts(t, fresh); got != ([5]int{}) {
		t.Fatalf("before recovery: %v", got)
	}
	t.Log("late join has all 74 phone entries but no owner records or visible collections")
	client, err := sold.ConnectLocal(src.Dir())
	if err != nil {
		t.Fatal(err)
	}
	nonadmin, err := sold.ConnectLocal(fresh.Dir())
	if err != nil {
		t.Fatal(err)
	}
	var out sold.HistoryReport
	route := "/admin/v1/history/"
	if nonadmin.Do(t.Context(), "GET", route+"tasks", nil, &out) == nil {
		t.Fatal("non-manager admitted")
	}
	for _, app := range []string{"files", "sol", "notes", "external"} {
		if client.Do(t.Context(), "GET", route+app, nil, &out) == nil {
			t.Fatal("unregistered app admitted")
		}
	}
	preview := func(app string) sold.HistoryReport {
		var r sold.HistoryReport
		if err := client.Do(t.Context(), "GET", route+app, nil, &r); err != nil {
			t.Fatal(err)
		}
		return r
	}
	stale := preview("tasks")
	if stale.Review == "" || stale.Appended != 0 {
		t.Fatalf("bad preview %+v", stale)
	}
	if client.Do(t.Context(), "POST", route+"calendar/"+stale.Review, nil, &out) == nil {
		t.Fatal("accepted wrong app review")
	}
	if client.Do(t.Context(), "POST", route+"tasks/"+stale.Review, map[string]string{"body": "supplied"}, &out) == nil {
		t.Fatal("accepted external input")
	}
	historyCall(t, phone, "tasks.update", fmt.Sprintf(`{"id":"%s","title":"Phone edit"}`, original))
	eventually(t, "manager sees phone edit", func() bool { return src.Store.Heads(addr)[phone.DeviceID()] == 75 })
	if client.Do(t.Context(), "POST", route+"tasks/"+stale.Review, nil, &out) == nil {
		t.Fatal("accepted stale review")
	}
	for _, app := range []string{"tasks", "calendar"} {
		r := preview(app)
		if r.Collections != 1 || r.Fields == 0 || r.Review == "" {
			t.Fatalf("empty preview: %+v", r)
		}
		var apply, again sold.HistoryReport
		if err := client.Do(t.Context(), "POST", route+app+"/"+r.Review, nil, &apply); err != nil || apply.Appended == 0 {
			t.Fatalf("apply %+v: %v", apply, err)
		}
		t.Logf("%s: retained fields %d, new entries %d", app, r.Fields, apply.Appended)
		if err := client.Do(t.Context(), "POST", route+app+"/"+r.Review, nil, &again); err != nil || again.Appended != 0 || preview(app).Fields != 0 {
			t.Fatalf("retry %+v: %v", again, err)
		}
	}
	verify := func(d *sold.Daemon) {
		eventually(t, "recovered history", func() bool { return historyCounts(t, d) == full })
		task := historyCall(t, d, "tasks.get", fmt.Sprintf(`{"id":"%s"}`, original))["task"].(map[string]any)
		if task["title"] != "Phone edit" || task["list"] != list {
			t.Fatal("lost newer edit or link")
		}
		occ := historyCall(t, d, "calendar.get", fmt.Sprintf(`{"id":"%s@20240116T180000Z"}`, series))["occurrence"].(map[string]any)
		if occ["title"] != "Exception" || occ["calendar"] != cid || occ["override"] != true {
			t.Fatal("lost recurring exception")
		}
	}
	for _, d := range []*sold.Daemon{src, phone, fresh} {
		verify(d)
	}
	unauthorized, err := old.Store.Append("tasks", "list."+list, []byte(`{"ops":[]}`))
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range []*sold.Daemon{src, fresh} {
		if _, err := d.Store.Accept(unauthorized.Wire()); !errors.Is(err, feeds.ErrRemovedDevice) && !errors.Is(err, feeds.ErrUnknownDevice) {
			t.Fatal("removed author admitted")
		}
	}
	if err := fresh.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := sold.Start(sold.Options{Dir: fresh.Dir(), Builtins: bi, InProcessApps: true, Log: slog.New(slog.DiscardHandler), SameUser: func(_, _ netip.AddrPort) (bool, error) { return true, nil }})
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	ready(reopened)
	verify(reopened)
	if first(reopened).Hash != local.Hash {
		t.Fatal("phone identity changed after reopening the stored chain")
	}
	t.Log("restart retained 7 open, 34 completed, original IDs, edited occurrence and cancellation")
}

// A fully retired writer needs more than the collection header. Preserve
// completion and deletion fields across checkpoint boundaries.
func TestRetiredCollection(t *testing.T) {
	bi := builtins.All()
	src := startNode(t, sold.InitOptions{Name: "Owner", Device: "manager"}, bi)
	g := newGate()
	old := joinGated(t, src, bi, g)
	waitSession(t, src, old)
	eventually(t, "ready", func() bool { code, _ := call(t, old, "tasks.list_lists", "{}"); return code == 200 })
	list := historyCall(t, old, "tasks.create_list", `{"name":"Only"}`)["list"].(map[string]any)["id"].(string)
	for j := 0; j < 42; j++ {
		id := historyCall(t, old, "tasks.add", fmt.Sprintf(`{"list":"%s","title":"Item%d"}`, list, j))["task"].(map[string]any)["id"].(string)
		if j < 34 {
			historyCall(t, old, "tasks.complete", fmt.Sprintf(`{"id":"%s"}`, id))
		}
		if j == 41 {
			historyCall(t, old, "tasks.delete", fmt.Sprintf(`{"ids":["%s"]}`, id))
		}
	}
	addr := feeds.Address(src.PersonID(), "tasks", "list."+list)
	want := [5]int{1, 7, 34}
	eventually(t, "retained deletion", func() bool { return src.Store.Heads(addr)[old.DeviceID()] == 78 && historyCounts(t, src) == want })
	g.set(false)
	if err := src.RemoveDevice(old.DeviceID()); err != nil {
		t.Fatal(err)
	}
	client, err := sold.ConnectLocal(src.Dir())
	if err != nil {
		t.Fatal(err)
	}
	const path = "/admin/v1/history/tasks"
	var r sold.HistoryReport
	if err := client.Do(t.Context(), "GET", path, nil, &r); err != nil || r.Fields <= 128 {
		t.Fatalf("preview: %+v %v", r, err)
	}
	var result sold.HistoryReport
	if err := client.Do(t.Context(), "POST", path+"/"+r.Review, nil, &result); err != nil || result.Appended < 2 {
		t.Fatalf("apply: %+v %v", result, err)
	}
	fresh := joinNode(t, src, bi)
	eventually(t, "recovered all fields", func() bool {
		if fresh.Store.Heads(addr)[src.DeviceID()] != uint64(result.Appended) {
			return false
		}
		return historyCounts(t, fresh) == want && historyCounts(t, src) == want
	})
	t.Logf("restored %d fields across %d entries with deletion intact", r.Fields, result.Appended)
}

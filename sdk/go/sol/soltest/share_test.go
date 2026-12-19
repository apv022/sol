package soltest

import (
	"github.com/apv022/sol/sdk/go/sol"
	"testing"
)

func TestShareCatchUpOrder(t *testing.T) {
	e := sol.Entry{Feed: "alice/docs/tree", Hash: "first", Device: "laptop", Pos: 1}
	entry := sol.Event{Type: sol.EventEntry, Entry: &e}
	feed := sol.Event{Type: sol.EventFeed, Feed: &sol.FeedChange{Feed: e.Feed, Readable: true}}
	person := sol.Event{Type: sol.EventPerson, Person: &sol.Contact{ID: "alice", SharesWithMe: []string{"docs/tree"}}}
	presence := sol.Event{Type: sol.EventPerson, Person: &sol.Contact{ID: "alice"}}
	for _, events := range [][]sol.Event{{entry, feed, person}, {person, entry, feed}, {feed, presence, entry, person}, {person, feed}} {
		var p shareProgress
		for i, ev := range events {
			if !p.accept(ev, "alice", e) || (p.feed && p.person) != (i == len(events)-1) {
				t.Fatalf("step %d: %+v", i, p)
			}
		}
	}
	var p shareProgress
	wrong := e
	wrong.Hash = "other"
	if p.accept(sol.Event{Type: sol.EventEntry, Entry: &wrong}, "alice", e) || p.accept(person, "bob", e) || !p.accept(entry, "alice", e) || p.accept(entry, "alice", e) {
		t.Fatal("wrong or repeated entry, or wrong owner accepted")
	}
}

func TestLateCatchUpOnLiveStream(t *testing.T) {
	initial := sol.Entry{Feed: "alice/docs/tree", Pos: 1, Device: "laptop", Hash: "old"}
	wrong := initial
	wrong.Hash = "unexpected"
	old := sol.Event{Type: sol.EventEntry, Entry: &initial}
	other := sol.Event{Type: sol.EventEntry, Entry: &wrong}
	next := sol.Event{Type: sol.EventEntry, Entry: &sol.Entry{Pos: 2, Hash: "new"}}
	for _, c := range []struct {
		events []sol.Event
		want   sol.Event
	}{
		{[]sol.Event{old, next}, next}, {[]sol.Event{next}, next}, {[]sol.Event{other, next}, other}, {[]sol.Event{old, old, next}, old},
	} {
		ch := make(chan sol.Event, len(c.events))
		for _, ev := range c.events {
			ch <- ev
		}
		close(ch)
		if got := firstLive(t, ch, initial); got != c.want {
			t.Fatalf("got %+v, want %+v", got, c.want)
		}
	}
}

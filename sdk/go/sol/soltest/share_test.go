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

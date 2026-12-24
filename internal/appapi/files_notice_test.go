package appapi

import (
	"testing"

	"github.com/apv022/sol/sdk/go/sol"
)

func TestFilesNotice(t *testing.T) {
	q := req{app: "photos", m: &sol.Manifest{Scopes: []string{"actions", "feeds"}}}
	ev := rec{kind: sol.EventEntry, app: "files", entry: &sol.Entry{Feed: "me/files/tree"}}
	if !filesNotice(q, "me", ev) || filesNotice(q, "them", ev) {
		t.Fatal("wrong owner")
	}
	ev.entry.Feed = "me/files/send"
	if filesNotice(q, "me", ev) {
		t.Fatal("other feed")
	}
	ev.entry.Feed = "me/files/tree"
	q.app = "other"
	if filesNotice(q, "me", ev) {
		t.Fatal("other app")
	}
	q.app = "photos"
	q.m.Scopes = []string{"feeds"}
	if filesNotice(q, "me", ev) {
		t.Fatal("missing scope")
	}
}

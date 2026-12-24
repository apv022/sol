package appapi

import (
	"errors"
	"net/http/httptest"
	"testing"

	"github.com/apv022/sol/sdk/go/sol"
)

func TestFilesNotice(t *testing.T) {
	ev := rec{kind: sol.EventEntry, app: "files", entry: &sol.Entry{Feed: "me/files/tree"}}
	if !filesNotice("me", ev) || filesNotice("them", ev) {
		t.Fatal("wrong owner")
	}
	ev.entry.Feed = "me/files/send"
	if filesNotice("me", ev) {
		t.Fatal("other feed")
	}
}

func TestFilesNoticeRejectsUnauthorizedSubscription(t *testing.T) {
	for _, q := range []req{
		{app: "other", m: &sol.Manifest{Scopes: []string{"actions", "feeds"}}},
		{app: "photos", m: &sol.Manifest{Scopes: []string{"feeds"}}},
		{app: "photos", m: &sol.Manifest{Scopes: []string{"actions"}}},
	} {
		s := &Server{events: newEventLog()}
		w := httptest.NewRecorder()
		r := httptest.NewRequest("GET", "/v1/events?files=1", nil)
		_, err := s.eventStream(q, w, r)
		if !errors.Is(err, sol.ErrForbidden) || w.Flushed || w.Body.Len() != 0 {
			t.Fatalf("%s %v opened stream or returned wrong error: %v", q.app, q.m.Scopes, err)
		}
	}
}

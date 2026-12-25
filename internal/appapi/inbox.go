package appapi

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/apv022/sol/internal/feeds"
	"github.com/apv022/sol/internal/fsutil"
	"github.com/apv022/sol/internal/identity"
	"github.com/apv022/sol/internal/session"
	"github.com/apv022/sol/sdk/go/sol"
)

// maxInbox bounds the stored items; the oldest answered ones go first. maxOpen bounds the open
// approvals of one requester, which only the person can clear.
const (
	maxInbox = 1000
	maxOpen  = 100
)

// resultTTL is how long an approved action's output waits in memory for its requester
// (API.md section 8). A variable so tests can shorten it.
var resultTTL = 10 * time.Minute

// item is one inbox item (API.md §8), as stored and as GET /v1/inbox shows it.
type item = sol.InboxItem

// inbox is the list of items, oldest first, persisted to inbox.json. What it persists never
// holds a secret or a result: an answered approval keeps only the action's name, the args
// digest, the answer and the outcome; an open one keeps its args with secret values redacted.
// The secret values and the outputs waiting for their requester live in memory only, so a
// restart drops them (and expires the open approvals whose args they were).
type inbox struct {
	path  string
	mu    sync.Mutex
	items []item
	// secrets holds the unredacted args of open approvals whose calls have secret values.
	secrets map[string]json.RawMessage
	// results holds approved actions' outputs until their requester takes them, or resultTTL.
	results map[string]heldResult
}

// heldResult is an output waiting for its requester.
type heldResult struct {
	out   json.RawMessage
	timer *time.Timer
}

// expiredErr answers an approval whose secret args a restart lost.
func expiredErr() *sol.Error {
	return sol.Errorf("unavailable", "Sol restarted before this approval was answered; its secret arguments were kept only in memory, so make the call again")
}

func openInbox(dir string) (*inbox, error) {
	in := &inbox{secrets: map[string]json.RawMessage{}, results: map[string]heldResult{}}
	if dir == "" {
		return in, nil
	}
	in.path = filepath.Join(dir, "inbox.json")
	b, err := os.ReadFile(in.path)
	switch {
	case errors.Is(err, os.ErrNotExist):
		return in, nil
	case err != nil:
		return nil, err
	}
	if err := json.Unmarshal(b, &in.items); err != nil {
		return nil, errors.New("appapi: inbox.json is corrupt")
	}
	if in.scrubLocked() {
		if err := in.saveLocked(); err != nil {
			return nil, err
		}
	}
	return in, nil
}

// scrubLocked removes what must not outlive memory from the loaded items, and reports whether
// it changed anything: it expires open approvals whose secret args a restart lost, and drops
// the args and results that older versions kept on answered approvals (issue #4).
func (in *inbox) scrubLocked() bool {
	changed := false
	for i := range in.items {
		it := &in.items[i]
		if it.Kind != "approval" {
			continue
		}
		legacy := it.AuditVersion != sol.AuditVersion
		if legacy || it.SecretArgs && it.ArgsDigest != "" {
			it.ArgsDigest = ""
			it.AuditVersion = sol.AuditVersion
			if it.Error != nil && it.Answer != "expired" {
				it.Error = auditError(it.Error)
			}
			changed = true
		}
		if it.Answer == "" && it.SecretArgs {
			it.Answer, it.Error = "expired", expiredErr()
			changed = true
		}
		if it.Answer == "" {
			continue
		}
		if it.Action != nil && it.Action.Args != nil {
			it.Action = &sol.ActionCall{Action: it.Action.Action, Person: it.Action.Person}
			changed = true
		}
		if it.Result != nil {
			it.Result, changed = nil, true
		}
		if it.Answer == "approved" && it.Outcome == "" && it.Action != nil {
			it.Outcome, changed = "ok", true
			if it.Error != nil {
				it.Outcome = "error"
			}
		}
	}
	return changed
}

// saveLocked writes the inbox atomically (0600). in.mu held.
func (in *inbox) saveLocked() error {
	if in.path == "" {
		return nil
	}
	b, err := json.Marshal(in.items)
	if err != nil {
		return err
	}
	return fsutil.WriteFileAtomic(in.path, b, 0o600)
}

// post adds an item. secretArgs, if set, are the unredacted args of an approval whose stored
// Action carries them redacted: they stay in memory until it is answered.
func (in *inbox) post(it item, secretArgs json.RawMessage) (string, error) {
	id, _, err := in.insert(it, secretArgs)
	return id, err
}
func (in *inbox) insert(it item, secretArgs json.RawMessage) (string, bool, error) {
	if it.SecretArgs {
		it.ArgsDigest = ""
	}
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	it.ID, it.Time = "in-"+hex.EncodeToString(b), time.Now().UTC()
	in.mu.Lock()
	defer in.mu.Unlock()
	if it.Event != "" {
		for _, old := range in.items {
			if old.App == it.App && old.Device == it.Device && old.Event == it.Event {
				if old.Thread != it.Thread || old.Title != it.Title || old.Body != it.Body {
					return "", false, sol.Errorf("bad_request", "event reused")
				}
				return old.ID, false, nil
			}
		}
	}
	if it.Kind == "approval" {
		open := 0
		for _, x := range in.items {
			if x.Kind == "approval" && x.Answer == "" && x.App == it.App && x.Agent == it.Agent {
				open++
			}
		}
		if open >= maxOpen {
			return "", false, sol.Errorf("unavailable", "too many approvals are waiting for an answer")
		}
	}
	before := in.items
	if it.Device != "" {
		in.items = slices.Clone(before)
	}
	in.items = append(in.items, it)
	if secretArgs != nil {
		in.secrets[it.ID] = secretArgs
	}
	var evicted string
	if len(in.items) > maxInbox {
		if i := slices.IndexFunc(in.items, func(x item) bool { return x.Kind == "notice" || x.Answer != "" }); i >= 0 {
			evicted = in.items[i].ID
			if it.Device != "" && evicted == it.ID {
				in.items = before
				delete(in.secrets, it.ID)
				return "", false, sol.Errorf("unavailable", "inbox full of pending approvals")
			}
			in.items = slices.Delete(in.items, i, i+1)
		}
	}
	err := in.saveLocked()
	if err != nil && it.Device != "" {
		in.items = before
		delete(in.secrets, it.ID)
		return "", false, err
	} else if evicted != "" {
		in.dropLocked(evicted)
	}
	return it.ID, true, err
}

// dropLocked forgets what memory holds for an item.
func (in *inbox) dropLocked(id string) {
	delete(in.secrets, id)
	if h, ok := in.results[id]; ok {
		h.timer.Stop()
		delete(in.results, id)
	}
}

func (in *inbox) get(id string) (item, bool) {
	in.mu.Lock()
	defer in.mu.Unlock()
	for _, it := range in.items {
		if it.ID == id {
			return it, true
		}
	}
	return item{}, false
}

// list returns the items match accepts, newest first. For those deliver also accepts, a held
// result is attached and then forgotten: each output reaches its requester once.
func (in *inbox) list(match, deliver func(item) bool) []item {
	in.mu.Lock()
	defer in.mu.Unlock()
	out := []item{}
	for i := len(in.items) - 1; i >= 0; i-- {
		it := in.items[i]
		if !match(it) {
			continue
		}
		if h, ok := in.results[it.ID]; ok && deliver != nil && deliver(it) {
			it.Result = h.out
			h.timer.Stop()
			delete(in.results, it.ID)
		}
		out = append(out, it)
	}
	return out
}

// answer records the answer of an open approval. It returns the item with the call's full
// args (secret ones from memory) to run, and stores it with only the action's name.
func (in *inbox) answer(id string, approve bool) (item, error) {
	in.mu.Lock()
	defer in.mu.Unlock()
	for i := range in.items {
		it := &in.items[i]
		if it.ID != id {
			continue
		}
		if it.Kind != "approval" || it.Answer != "" {
			break
		}
		it.Answer = "denied"
		if approve {
			it.Answer = "approved"
		}
		full := *it
		if it.Action != nil {
			call := *it.Action
			if it.SecretArgs {
				call.Args = in.secrets[id]
			}
			full.Action = &call
			it.Action = &sol.ActionCall{Action: call.Action, Person: call.Person}
		}
		delete(in.secrets, id)
		return full, in.saveLocked()
	}
	return item{}, sol.Errorf("not_found", "no open approval "+id)
}

// auditError preserves recognized status codes without storing arbitrary error details.
func auditError(err error) *sol.Error {
	var se *sol.Error
	code := "internal"
	if errors.As(err, &se) {
		switch se.Code {
		case "bad_request", "unauthorized", "forbidden", "not_found", "conflict", "unavailable", "not_implemented":
			code = se.Code
		}
	}
	return sol.Errorf(code, "action failed")
}

// setResult records the outcome of an approved item's action, and holds its output in memory
// for the requester for resultTTL. The output is never written to disk.
func (in *inbox) setResult(id string, out json.RawMessage, err error) error {
	in.mu.Lock()
	defer in.mu.Unlock()
	for i := range in.items {
		if in.items[i].ID != id {
			continue
		}
		in.items[i].Outcome = "ok"
		if err != nil {
			var se *sol.Error
			if in.items[i].SecretArgs || !errors.As(err, &se) {
				se = auditError(err)
			}
			in.items[i].Outcome, in.items[i].Error = "error", se
		} else if len(out) > 0 {
			in.dropLocked(id)
			in.results[id] = heldResult{out: out, timer: time.AfterFunc(resultTTL, func() { in.expireResult(id, out) })}
		}
		return in.saveLocked()
	}
	return nil
}

// expireResult forgets a held output its requester did not take in time.
func (in *inbox) expireResult(id string, out json.RawMessage) {
	in.mu.Lock()
	defer in.mu.Unlock()
	if h, ok := in.results[id]; ok && bytes.Equal(h.out, out) {
		delete(in.results, id)
	}
}

func (s *Server) inboxEvent(app, id string) {
	if it, ok := s.inbox.get(id); ok {
		s.events.add(rec{kind: sol.EventInbox, app: app, inbox: &sol.InboxEvent{ID: it.ID, Kind: it.Kind, Title: it.Title, Answer: it.Answer}})
	}
}

// postInbox serves POST /v1/inbox.
func (s *Server) postInbox(q req, w http.ResponseWriter, r *http.Request) (any, error) {
	var b sol.InboxPost
	if err := decode(r, &b); err != nil {
		return nil, err
	}
	if b.Kind != "notice" && b.Kind != "approval" {
		return nil, sol.Errorf("bad_request", "kind must be notice or approval")
	}
	if b.Kind == "approval" && b.Action == nil {
		return nil, sol.Errorf("bad_request", "approval needs an action")
	}
	if b.Title == "" {
		return nil, sol.Errorf("bad_request", "missing title")
	}
	if b.Device != "" || r.URL.Path == "/v1/inbox/device" {
		me, dev := s.me()
		if b.Device == "" || b.Device == dev || b.Kind != "notice" || b.Action != nil || (b.To != "self" && b.To != me) {
			return nil, sol.Errorf("bad_request", "select another own device for a notice")
		}
		b.To = me
		return s.sendNotice(r.Context(), q.app, b)
	}
	if b.Event != "" || b.Thread != "" {
		return nil, sol.Errorf("bad_request", "missing target device")
	}
	if me, _ := s.me(); b.To != "" && b.To != "self" && b.To != me {
		if b.Kind == "approval" {
			return nil, sol.Errorf("bad_request", "approvals go to yourself")
		}
		return s.sendNotice(r.Context(), q.app, b)
	}
	if b.Action != nil {
		app, _, err := splitAction(b.Action.Action)
		if err != nil {
			return nil, err
		}
		// Approving runs the action as this app: asking for another app's needs the same scope
		// as calling it.
		if b.Kind == "approval" && app != q.app && !q.has("actions") {
			return nil, sol.Errorf("forbidden", "the app's manifest lacks the actions scope, which another app's action needs")
		}
	}
	if b.Kind == "approval" {
		return s.postApproval(item{App: q.app, Kind: b.Kind, Title: b.Title, Body: b.Body}, *b.Action)
	}
	id, err := s.inbox.post(item{App: q.app, Kind: b.Kind, Title: b.Title, Body: b.Body, Action: b.Action}, nil)
	if err != nil {
		return nil, err
	}
	s.inboxEvent(q.app, id)
	return sol.InboxResult{ID: id}, nil
}

// postApproval files an approval of call. When the call is to an action of an app here whose
// input marks secret properties, the item carries the args redacted and the real ones stay in
// memory (API.md section 8). For a call to a contact's app, the same app here says which are secret.
func (s *Server) postApproval(it item, c sol.ActionCall) (sol.InboxResult, error) {
	call := sol.ActionCall{Action: c.Action, Args: c.Args, Person: c.Person}
	it.AuditVersion = sol.AuditVersion
	var secret json.RawMessage
	if spec, ok := s.localSpec(sol.ActionCall{Action: c.Action}); ok {
		it.ArgsDigest = spec.AuditDigest(c.Args)
		if red, changed := spec.Input.Redact(c.Args); changed {
			secret, call.Args, it.SecretArgs = c.Args, red, true
		}
	}
	it.Action = &call
	id, err := s.inbox.post(it, secret)
	if err != nil {
		return sol.InboxResult{}, err
	}
	s.inboxEvent(it.App, id)
	return sol.InboxResult{ID: id}, nil
}

// localSpec returns the spec of a call's action when it runs on this device.
func (s *Server) localSpec(c sol.ActionCall) (sol.ActionSpec, bool) {
	if me, _ := s.me(); c.Person != "" && c.Person != me {
		return sol.ActionSpec{}, false
	}
	appID, _, err := splitAction(c.Action)
	if err != nil {
		return sol.ActionSpec{}, false
	}
	if b := s.cfg.Builtin; b != nil && appID == b.ID {
		return b.Spec(c.Action)
	}
	a, ok := s.cfg.Apps.App(appID)
	if !ok {
		return sol.ActionSpec{}, false
	}
	return a.Manifest.Action(c.Action)
}

// listInbox serves GET /v1/inbox: this app's items, newest first. The outputs of the app's own
// approved requests are handed over here, once; an agent's go to the agent.
func (s *Server) listInbox(q req, w http.ResponseWriter, r *http.Request) (any, error) {
	return s.inbox.list(func(it item) bool { return it.App == q.app },
		func(it item) bool { return it.Agent == "" }), nil
}

// peerNotice is the body of POST /p/inbox.
type peerNotice struct {
	Device string `json:"device,omitempty"`
	Event  string `json:"event,omitempty"`
	Thread string `json:"thread,omitempty"`

	App   string `json:"app"`
	Title string `json:"title"`
	Body  string `json:"body,omitempty"`
}

// sendNotice delivers a notice to a contact's device.
func (s *Server) sendNotice(ctx context.Context, app string, b sol.InboxPost) (any, error) {
	ss, err := s.sessionTo(b.To, b.Device)
	if err != nil {
		return nil, err
	}
	url := "http://peer/p/inbox"
	if b.Device != "" {
		if ss.Peer().Relation != session.Self {
			return nil, sol.Errorf("forbidden", "own device required")
		}
		url += "/device"
	}
	body, _ := json.Marshal(peerNotice{Device: b.Device, Event: b.Event, Thread: b.Thread, App: app, Title: b.Title, Body: b.Body})
	hr, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	hr.Header.Set("Content-Type", "application/json")
	resp, err := ss.HTTPClient().Do(hr)
	if err != nil {
		return nil, sol.Errorf("unavailable", "person is unreachable")
	}
	defer resp.Body.Close()
	out, err := relay(resp)
	if err != nil {
		return nil, err
	}
	var res sol.InboxResult
	if json.Unmarshal(out, &res) != nil || res.ID == "" || res.Device != b.Device {
		return nil, sol.Errorf("internal", "bad reply from peer")
	}
	return res, nil
}

// peerInbox serves POST /p/inbox: a notice from one of my devices or a contact, for an app.
func (s *Server) peerInbox(w http.ResponseWriter, r *http.Request) {
	p, ok := session.PeerFrom(r.Context())
	if !ok {
		sol.WriteError(w, sol.Errorf("forbidden", "not a session peer"))
		return
	}
	var b peerNotice
	if err := decode(r, &b); err != nil {
		sol.WriteError(w, err)
		return
	}
	if !feeds.ValidApp(b.App) || b.Title == "" || len(b.Title) > 500 || len(b.Body) > 16<<10 {
		sol.WriteError(w, sol.Errorf("bad_request", "bad notice"))
		return
	}
	_, dev := s.me()
	sender := ""
	if b.Device != "" || b.Thread != "" || b.Event != "" || r.URL.Path == "/p/inbox/device" {
		if p.Relation != session.Self || b.Device == "" || b.Device != dev || len(b.Event) > 128 || len(b.Thread) > 128 {
			sol.WriteError(w, sol.Errorf("forbidden", "invalid device notice"))
			return
		}
		sender = identity.ID(p.Device)
	}
	from := ""
	if p.Relation != session.Self {
		from = identity.ID(p.Person)
	}
	id, fresh, err := s.inbox.insert(item{Device: sender, Thread: b.Thread, Event: b.Event, App: b.App, Kind: "notice", Title: b.Title, Body: b.Body, From: from}, nil)
	if err != nil {
		sol.WriteError(w, err)
		return
	}
	if fresh {
		s.inboxEvent(b.App, id)
	}
	sol.WriteJSON(w, http.StatusOK, sol.InboxResult{ID: id, Device: b.Device})
}

// InboxItems returns every inbox item, newest first (for the CLI and the Sol app). It never
// carries a result: those wait for their requester (AgentInbox, GET /v1/inbox).
func (s *Server) InboxItems() []sol.InboxItem {
	return s.inbox.list(func(item) bool { return true }, nil)
}

// AgentInbox returns the approvals an agent's calls needed, newest first, for
// GET /agent/v1/inbox. The output of an approved call is handed over here, once.
func (s *Server) AgentInbox(agent string) []sol.InboxItem {
	mine := func(it item) bool { return it.Agent == agent }
	return s.inbox.list(mine, mine)
}

// InboxItem returns one inbox item.
func (s *Server) InboxItem(id string) (sol.InboxItem, bool) { return s.inbox.get(id) }

// Answer approves or denies an approval. On approval the stored action runs as the principal
// that asked: the requesting app, on this device, with me as the caller and, when an agent's
// call needed the approval, that agent in Sol-Agent. The outcome is recorded on the item and
// the output held in memory for the requester; then an "inbox" event reports the answer to the
// app. The output is also returned, for the person who approved, unless the action declares
// output_secret (then only the requester gets it).
func (s *Server) Answer(ctx context.Context, id string, approve bool) (json.RawMessage, error) {
	it, err := s.inbox.answer(id, approve)
	if err != nil {
		return nil, err
	}
	defer s.inboxEvent(it.App, it.ID)
	if !approve || it.Action == nil {
		return nil, nil
	}
	who := s.localCaller()
	who.agent, who.requested = it.Agent, it.Time
	var out json.RawMessage
	if me, _ := s.me(); it.Action.Person != "" && it.Action.Person != me {
		out, err = s.callRemote(ctx, *it.Action, who.agent)
	} else {
		out, err = s.run(ctx, it.App, *it.Action, who, true)
	}
	spec, known := s.localSpec(*it.Action)
	if err != nil && (!known || it.SecretArgs || spec.SecretArgs() || spec.OutputSecret) {
		err = auditError(err)
	}
	if rerr := s.inbox.setResult(it.ID, out, err); rerr != nil {
		s.log.Warn("inbox: recording a result", "err", rerr)
	}
	if known && spec.OutputSecret {
		out = nil
	}
	return out, err
}

// pendingLocked reports whether an answered approval still owes its requester something: the
// approved action is still running (no outcome yet), or its output waits to be collected
// (in.results, at most resultTTL). Removing it then would lose the outcome. in.mu is held.
func (in *inbox) pendingLocked(it item) bool {
	if _, held := in.results[it.ID]; held {
		return true
	}
	return it.Kind == "approval" && it.Answer == "approved" && it.Action != nil && it.Outcome == ""
}

// Dismiss removes a notice, or an approval already answered, from the inbox. An open approval
// must be approved or denied instead, and an approved one whose result its requester has not
// collected yet stays until it has (pendingLocked).
func (s *Server) Dismiss(id string) error {
	in := s.inbox
	in.mu.Lock()
	defer in.mu.Unlock()
	for i, it := range in.items {
		if it.ID != id {
			continue
		}
		if it.Kind == "approval" && it.Answer == "" {
			return sol.Errorf("conflict", "approve or deny it instead")
		}
		if in.pendingLocked(it) {
			return sol.Errorf("conflict", "the app or agent that asked has not collected the result yet; dismiss it once it has (at most 10 minutes)")
		}
		in.dropLocked(id)
		in.items = slices.Delete(in.items, i, i+1)
		return in.saveLocked()
	}
	return sol.Errorf("not_found", "no inbox item "+id)
}

// DismissAll removes every notice and every answered approval from the inbox ("clear all"),
// leaving open approvals, which need an answer, and approved ones whose result is still owed to
// their requester (pendingLocked). It returns the ids it removed.
func (s *Server) DismissAll() ([]string, error) {
	in := s.inbox
	in.mu.Lock()
	defer in.mu.Unlock()
	var gone []string
	keep := in.items[:0:0]
	for _, it := range in.items {
		if it.Kind == "approval" && it.Answer == "" || in.pendingLocked(it) {
			keep = append(keep, it)
			continue
		}
		in.dropLocked(it.ID)
		gone = append(gone, it.ID)
	}
	if len(gone) == 0 {
		return nil, nil
	}
	in.items = keep
	return gone, in.saveLocked()
}

// PostApproval files an approval in the person's inbox on behalf of app (the daemon's own
// built-in "sol", say): approving it runs c as that app, like any approval. It returns the
// item's ID. Used when Sol itself asks before doing something (an app update under the "ask"
// policy, design/CHANNELS.md).
func (s *Server) PostApproval(app, title, body string, c sol.ActionCall) (string, error) {
	res, err := s.postApproval(item{App: app, Kind: "approval", Title: title, Body: body}, c)
	return res.ID, err
}

// PostNotice files a notice in the person's inbox on behalf of app and returns its ID.
func (s *Server) PostNotice(app, title, body string) (string, error) {
	id, err := s.inbox.post(item{App: app, Kind: "notice", Title: title, Body: body}, nil)
	if err != nil {
		return "", err
	}
	s.inboxEvent(app, id)
	return id, nil
}

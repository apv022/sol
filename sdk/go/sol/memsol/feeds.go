package memsol

import (
	"context"
	"encoding/json"
	"sort"
	"time"

	"github.com/apv022/sol/sdk/go/sol"
)

type feedState struct {
	entries []sol.Entry // pos = index+1
	last    map[string]sol.Entry
}

// readable reports whether reader may read the feed at addr: it owns it, or its owner shared it
// with the reader. A write share never makes the recipient's same-named feed readable by itself:
// the recipient's app shares its co-author feed back (API.md §5). n.mu held.
func (n *Network) readable(reader, addr string) bool {
	owner, _, _, err := sol.ParseAddress(addr)
	if err != nil {
		return false
	}
	if owner == reader {
		return true
	}
	_, ok := n.shares[addr][reader]
	return ok
}

// feedApp mirrors the explicitly scoped SolCrypt test principal.
func (c *Client) feedApp() string {
	if c.app == "solcrypt" {
		return "raypass"
	}
	return c.app
}

// Append implements sol.API.
func (c *Client) Append(_ context.Context, feed string, body any) (sol.Entry, error) {
	if !sol.ValidFeedName(feed) {
		return sol.Entry{}, sol.Errorf("bad_request", "bad feed name")
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return sol.Entry{}, sol.Errorf("bad_request", err.Error())
	}
	if len(raw) > sol.MaxBodySize {
		return sol.Entry{}, sol.Errorf("bad_request", "body over 64 KiB: put it in a blob")
	}
	n := c.n
	n.mu.Lock()
	defer n.mu.Unlock()
	if c.app == "solcrypt" && feed != "keys" && feed != "vault" {
		return sol.Entry{}, sol.ErrForbidden
	}
	addr := sol.Address(c.person.ID, c.feedApp(), feed)
	fs := n.feeds[addr]
	if fs == nil {
		fs = &feedState{last: map[string]sol.Entry{}}
		n.feeds[addr] = fs
	}
	prev := fs.last[c.device.ID]
	now := n.Now().UTC()
	// Like the daemon, never stamp an entry before one the feed holds, so blob releases and the
	// references after them keep their order (API.md §4) even with a frozen test clock.
	if k := len(fs.entries); k > 0 && now.UnixMilli() <= fs.entries[k-1].Time.UnixMilli() {
		now = time.UnixMilli(fs.entries[k-1].Time.UnixMilli() + 1).UTC()
	}
	e := sol.Entry{Feed: addr, Seq: prev.Seq + 1, Pos: uint64(len(fs.entries)) + 1, Device: c.device.ID,
		Time: now, Body: raw, Prev: prev.Hash}
	if e.Hash, err = e.ComputeHash(); err != nil {
		return sol.Entry{}, sol.Errorf("bad_request", err.Error())
	}
	fs.entries = append(fs.entries, e)
	fs.last[c.device.ID] = e
	if rel := n.refs.Add(e); len(rel) > 0 {
		n.collect(c.person, rel)
	}
	n.append(logged{kind: sol.EventEntry, app: c.feedApp(), entry: &e})
	return e, nil
}

// Read implements sol.API.
func (c *Client) Read(_ context.Context, address string, from uint64, limit int) ([]sol.Entry, error) {
	owner, app, name, err := sol.ParseAddress(address)
	if err != nil {
		return nil, err
	}
	if app != c.feedApp() || c.app == "solcrypt" && (owner != c.person.ID || name != "keys" && name != "vault") {
		return nil, sol.Errorf("forbidden", "an app reads only its own feeds")
	}
	if limit <= 0 {
		limit = 500
	}
	limit = min(limit, 5000)
	if from < 1 {
		from = 1
	}
	n := c.n
	n.mu.Lock()
	defer n.mu.Unlock()
	if !n.readable(c.person.ID, address) {
		return nil, sol.Errorf("forbidden", "feed is not shared with you")
	}
	out := []sol.Entry{}
	if fs := n.feeds[address]; fs != nil && from <= uint64(len(fs.entries)) {
		out = append(out, fs.entries[from-1:min(uint64(len(fs.entries)), from-1+uint64(limit))]...)
	}
	return out, nil
}

// Feeds implements sol.API.
func (c *Client) Feeds(_ context.Context, owner string) ([]sol.FeedInfo, error) {
	n := c.n
	n.mu.Lock()
	defer n.mu.Unlock()
	out := []sol.FeedInfo{}
	for addr, fs := range n.feeds {
		o, app, _, _ := sol.ParseAddress(addr)
		if app != c.feedApp() || (owner != "" && o != owner) || !n.readable(c.person.ID, addr) {
			continue
		}
		out = append(out, sol.FeedInfo{Feed: addr, Pos: uint64(len(fs.entries))})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Feed < out[j].Feed })
	return out, nil
}

// collect drops released blobs from the person who released them, as their daemons' collectors
// would (without the daemon's grace period: memsol is synchronous): unless they pinned it or
// another feed of theirs still references it. Copies other people fetched are theirs. n.mu held.
func (n *Network) collect(p *Person, hashes []string) {
	for _, h := range hashes {
		if !n.holders[h][p.ID] || p.pinned[h] {
			continue
		}
		mine := false
		for _, addr := range n.refs.Feeds(h) {
			if o, _, _, _ := sol.ParseAddress(addr); o == p.ID {
				mine = true
				break
			}
		}
		if mine {
			continue
		}
		delete(n.holders[h], p.ID)
		if len(n.holders[h]) == 0 {
			delete(n.holders, h)
			delete(n.blobs, h)
		}
	}
}

// HasBlob reports whether person holds the blob ("sha256:<hex>") locally: tests use it to see
// that a release freed it.
func (n *Network) HasBlob(person, hash string) bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.holders[hash][person]
}

// Share implements sol.API.
func (c *Client) Share(_ context.Context, req sol.ShareRequest) error {
	return c.setShare(req, true)
}

// Unshare implements sol.API.
func (c *Client) Unshare(_ context.Context, req sol.ShareRequest) error {
	return c.setShare(req, false)
}

func (c *Client) setShare(req sol.ShareRequest, on bool) error {
	if !sol.ValidFeedName(req.Feed) {
		return sol.Errorf("bad_request", "bad feed name")
	}
	mode := req.Mode
	if mode == "" {
		mode = sol.ModeRead
	}
	if mode != sol.ModeRead && mode != sol.ModeWrite {
		return sol.Errorf("bad_request", "mode must be read or write")
	}
	n := c.n
	n.mu.Lock()
	defer n.mu.Unlock()
	addr := sol.Address(c.person.ID, c.app, req.Feed)
	for _, id := range req.People {
		t := n.people[id]
		if t == nil || id == c.person.ID || !c.person.contacts[id] {
			return sol.Errorf("not_found", "unknown person "+id)
		}
	}
	for _, id := range req.People {
		t := n.people[id]
		theirs := sol.Address(id, c.app, req.Feed)
		wasMine := n.readable(id, addr)
		wasTheirs := n.readable(c.person.ID, theirs)
		if on {
			if n.shares[addr] == nil {
				n.shares[addr] = map[string]string{}
			}
			n.shares[addr][id] = mode
		} else if n.shares[addr] != nil {
			delete(n.shares[addr], id)
			if len(n.shares[addr]) == 0 {
				delete(n.shares, addr)
			}
		}
		if now := n.readable(id, addr); now != wasMine {
			n.append(logged{kind: sol.EventFeed, app: c.app, target: id, feed: &sol.FeedChange{Feed: addr, Readable: now}})
		}
		if now := n.readable(c.person.ID, theirs); now != wasTheirs {
			n.append(logged{kind: sol.EventFeed, app: c.app, target: c.person.ID, feed: &sol.FeedChange{Feed: theirs, Readable: now}})
		}
		n.emitPerson(t, c.person)
		n.emitPerson(c.person, t)
	}
	return nil
}

// Shares implements sol.API.
func (c *Client) Shares(_ context.Context, feed string) ([]sol.Share, error) {
	n := c.n
	n.mu.Lock()
	defer n.mu.Unlock()
	m := n.shares[sol.Address(c.person.ID, c.app, feed)]
	out := []sol.Share{}
	for p, mode := range m {
		out = append(out, sol.Share{Feed: feed, Person: p, Mode: mode})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Person < out[j].Person })
	return out, nil
}

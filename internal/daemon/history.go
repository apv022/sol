package daemon

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"time"

	"github.com/apv022/sol/internal/feeds"
	"github.com/apv022/sol/internal/identity"
	"github.com/apv022/sol/sdk/go/crdt"
	"github.com/apv022/sol/sdk/go/sol"
)

// HistoryReport exposes counts, not feed names, device IDs or field values.
type HistoryReport struct {
	App         string `json:"app"`
	Collections int    `json:"collections"`
	Fields      int    `json:"fields"`
	Skipped     int    `json:"skipped"`
	Review      string `json:"review,omitempty"`
	Appended    int    `json:"appended"`
}

type historyWrite struct {
	name string
	pos  uint64
	body []byte
}

func (d *Daemon) historyManager() (identity.DeviceList, error) {
	b, err := d.Keyring.Bundle()
	if err == nil && d.Keyring.IsAdmin() {
		if me, ok := b.Devices.Find(d.Keyring.DevicePublic()); ok && me.Admin() {
			return b.Devices, nil
		}
	}
	return identity.DeviceList{}, sol.Errorf("forbidden", "run on a managing device with retained history")
}

// recoverHistory has no import path. It reads only this person's local, already
// accepted app entries. The current list decides which outer chains need repair.
// Neither an op's timestamp nor its attribution authorizes a write.
func (d *Daemon) recoverHistory(ctx context.Context, app, review string) (HistoryReport, error) {
	d.historyMu.Lock()
	defer d.historyMu.Unlock()
	report := HistoryReport{App: app}
	list, err := d.historyManager()
	if err != nil {
		return report, err
	}
	bi := d.opt.Builtins[app]
	installed, ok := d.Host.App(app)
	if (bi.RecoveryField == nil && bi.RecoveryPlan == nil) || !ok || installed.Manifest == nil || !slices.Contains(installed.Manifest.Scopes, "feeds") || installed.Manifest.Exec != "builtin:"+app {
		return report, sol.Errorf("forbidden", "app does not support private history recovery")
	}
	active := map[string]bool{}
	for _, device := range list.Devices {
		active[identity.ID(device.Ref())] = true
	}
	me := identity.ID(list.Person)
	version := d.Shares.Version()
	digest := sha256.New()
	fmt.Fprintf(digest, "%s/%s/%s/%d/%d\n", me, d.DeviceID(), app, list.Seq, version)
	var writes []historyWrite
	budget := 64 << 20
	now := time.Now().UnixMilli()
	for _, fi := range d.Store.Feeds() {
		owner, id, name, err := feeds.ParseAddress(fi.Feed)
		if err != nil || owner != me || id != app {
			continue
		}
		missing := false
		for author := range d.Store.Heads(fi.Feed) {
			if !active[author] {
				missing = true
				break
			}
		}
		if !missing {
			continue
		}
		if len(d.Shares.List(app, name)) != 0 {
			report.Skipped++
			continue
		}
		if bi.RecoveryPlan != nil {
			var retained []sol.Entry
			for pos := uint64(1); pos <= fi.Pos; {
				if err := ctx.Err(); err != nil {
					return report, err
				}
				batch, err := d.Store.Read(fi.Feed, pos, int(min(fi.Pos-pos+1, 64)))
				if err != nil || len(batch) == 0 {
					return report, sol.Errorf("unavailable", "cannot read retained history")
				}
				for _, e := range batch {
					budget -= len(e.Body) + 256
					if budget < 0 {
						return report, sol.Errorf("bad_request", "history exceeds 64 MiB review limit")
					}
					retained = append(retained, sol.Entry{Feed: e.Feed, Pos: e.Pos, Seq: e.Seq, Device: e.Device, Body: e.Body})
					pos++
				}
			}
			bodies, ok := bi.RecoveryPlan(name, retained, active)
			if !ok {
				report.Skipped++
				continue
			}
			if len(bodies) > 0 {
				report.Collections++
			}
			for i, data := range bodies {
				if len(data) > feeds.MaxBodySize || !json.Valid(data) {
					return report, sol.Errorf("bad_request", "invalid checkpoint")
				}
				pos := fi.Pos + uint64(i)
				fmt.Fprintf(digest, "%s/%d/%x\n", name, pos, sha256.Sum256(data))
				writes = append(writes, historyWrite{name, pos, data})
				report.Fields++
			}
			continue
		}
		ops, ok, err := d.historyFields(ctx, fi, name, me, active, bi.RecoveryField, now, &budget)
		if err != nil {
			return report, err
		}
		if !ok {
			report.Skipped++
			continue
		}
		if len(ops) == 0 {
			continue
		}
		report.Collections++
		report.Fields += len(ops)
		pos := fi.Pos
		for len(ops) > 0 {
			n := min(len(ops), 128)
			var body []byte
			for {
				body, err = json.Marshal(map[string]any{"ops": ops[:n]})
				if err != nil {
					return report, err
				}
				if len(body) <= feeds.MaxBodySize {
					break
				}
				if n == 1 {
					return report, sol.Errorf("bad_request", "field too large for checkpoint")
				}
				n /= 2
			}
			fmt.Fprintf(digest, "%s/%d/%x\n", name, pos, sha256.Sum256(body))
			writes = append(writes, historyWrite{name, pos, body})
			pos++
			ops = ops[n:]
		}
	}
	if len(writes) == 0 {
		return report, nil
	}
	report.Review = fmt.Sprintf("%x", digest.Sum(nil))
	if review == "" {
		return report, nil
	}
	stale := sol.Errorf("conflict", "history changed or write interrupted; preview again")
	if review != report.Review {
		return report, stale
	}
	for _, w := range writes {
		if err := ctx.Err(); err != nil {
			return report, err
		}
		latest, err := d.historyManager()
		if err != nil {
			return report, err
		}
		if latest.Seq != list.Seq || d.Shares.Version() != version || len(d.Shares.List(app, w.name)) != 0 {
			return report, stale
		}
		if _, err := d.Store.AppendAt(app, w.name, w.body, w.pos); err != nil {
			return report, stale
		}
		report.Appended++
	}
	report.Review = ""
	return report, nil
}

// historyFields mirrors the app's LWW fold including tombstones. Equal ops on
// any current chain need no replay. Keep stamps intact so a later edit on a
// disconnected device still wins. Never synthesize a fresh LWW timestamp.
func (d *Daemon) historyFields(ctx context.Context, fi feeds.FeedInfo, name, me string, active map[string]bool, validate func(string, crdt.MapOp, int64) (bool, bool), now int64, budget *int) ([]crdt.MapOp, bool, error) {
	type cell struct {
		op        crdt.MapOp
		available bool
	}
	winners := map[string]cell{}
	ownerKey := ""
	for pos := uint64(1); pos <= fi.Pos; {
		if err := ctx.Err(); err != nil {
			return nil, false, err
		}
		entries, err := d.Store.Read(fi.Feed, pos, int(min(fi.Pos-pos+1, 64)))
		if err != nil || len(entries) == 0 {
			return nil, false, sol.Errorf("unavailable", "cannot read retained history")
		}
		for _, e := range entries {
			pos++
			*budget -= len(e.Body) + 256
			if *budget < 0 {
				return nil, false, sol.Errorf("bad_request", "history exceeds 64 MiB review limit")
			}
			var batch struct {
				Ops []crdt.MapOp `json:"ops"`
			}
			dec := json.NewDecoder(bytes.NewReader(e.Body))
			dec.DisallowUnknownFields()
			if dec.Decode(&batch) != nil || len(batch.Ops) == 0 {
				return nil, false, nil
			}
			for _, op := range batch.Ops {
				marker, ok := validate(name, op, now)
				if !ok || op.Stamp.Wall <= 0 || op.Delete && len(op.Value) != 0 {
					return nil, false, nil
				}
				if _, err := identity.ParseID(op.Stamp.Device); err != nil {
					return nil, false, nil
				}
				if marker {
					var owner string
					if op.Delete || json.Unmarshal(op.Value, &owner) != nil || owner != me {
						return nil, false, nil
					}
					ownerKey = op.Key
				}
				old, seen := winners[op.Key]
				switch {
				case !seen || old.op.Stamp.Less(op.Stamp):
					winners[op.Key] = cell{op, active[e.Device]}
				case old.op.Stamp == op.Stamp:
					if old.op.Delete != op.Delete || !bytes.Equal(old.op.Value, op.Value) {
						return nil, false, nil
					}
					old.available = old.available || active[e.Device]
					winners[op.Key] = old
				}
			}
		}
	}
	if ownerKey == "" {
		return nil, false, nil
	}
	var ops []crdt.MapOp
	for key, c := range winners {
		if !c.available && key != ownerKey {
			ops = append(ops, c.op)
		}
	}
	sort.Slice(ops, func(i, j int) bool { return ops[i].Key < ops[j].Key })
	// On a partial write a previously invisible collection stays hidden until
	// its other fields have been appended. A new preview skips completed work.
	if owner := winners[ownerKey]; !owner.available {
		ops = append(ops, owner.op)
	}
	return ops, true, nil
}

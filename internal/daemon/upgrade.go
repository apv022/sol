package daemon

// The post-quantum upgrade (design/PQ_IDENTITY.md §Upgrade). A data directory made before Sol
// switched to ML-DSA keys holds an Ed25519 keyring, which this build cannot use and old peers
// cannot talk to. Instead of making the person start over, the first start of this build:
//
//   - moves the old identity (keys, peers, contacts' and my feeds, agents, channels) into
//     <dir>/pre-pq/, never deleting anything;
//   - makes a new identity with the same person name and device name;
//   - keeps everything else in place: config.json (ports, the UI address, the synced folder),
//     the synced folder itself (files, themes, appearance), blobs, installed apps and their data;
//   - replays every feed I owned (notes, tasks, calendars, the Files index) into the same app
//     and feed name under the new identity, in time order, before any app starts, with my old
//     person and device IDs in the bodies replaced by the new ones (apps record owners and
//     authors by ID; an ID is a unique 52-character string, so the swap is exact and keeps
//     the JSON canonical); and re-signs my profile name and picture.
//
// Pairings with other devices and contacts, agent keys and followed channels are redone by
// hand. pre-pq/upgrade.json records what is left to do, so a start interrupted half way finishes
// the job the next time.

import (
	"encoding/base32"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/apv022/sol/internal/feeds"
	"github.com/apv022/sol/internal/fsutil"
	"github.com/apv022/sol/internal/identity"
)

// PrePQDir is where the upgrade keeps the old identity.
const PrePQDir = "pre-pq"

// prePQMoved are the entries of a data directory that belong to the old identity.
var prePQMoved = []string{"keys", "peers.json", "petnames.json", "profiles.json", "feeds", "agents",
	"agents.json", "channels", "hosted.json", "lastseen.json", "tunnels.json"}

// upgradeState is pre-pq/upgrade.json.
type upgradeState struct {
	Person     string    `json:"person_name"`
	Device     string    `json:"device_name"`
	OldPerson  string    `json:"old_person_id"`
	OldDevice  string    `json:"old_device_id,omitempty"`
	Name       string    `json:"profile_name,omitempty"`
	Avatar     string    `json:"profile_avatar,omitempty"` // "sha256:<hex>"
	At         time.Time `json:"at"`
	FeedsDone  bool      `json:"feeds_copied"`
	Copied     int       `json:"entries_copied"`
	ProfileSet bool      `json:"profile_set"`
}

func upgradeFile(dir string) string { return filepath.Join(dir, PrePQDir, "upgrade.json") }

// upgradeIdentity moves an Ed25519-era identity aside and makes the new one. The daemon on dir
// must not be running.
func upgradeIdentity(dir string, log *slog.Logger) error {
	raw, err := os.ReadFile(filepath.Join(keysDir(dir), identity.KeyringFile))
	if err != nil {
		return err
	}
	st, err := readLegacyKeyring(raw)
	if err != nil {
		return fmt.Errorf("daemon: reading the old keyring: %w", err)
	}
	st.Name, st.Avatar = legacyProfile(filepath.Join(dir, "profiles.json"), st.OldPerson)
	st.At = time.Now().UTC()
	pre := filepath.Join(dir, PrePQDir)
	if _, err := os.Stat(pre); err == nil {
		// An earlier upgrade's leftovers: keep them, under a dated name.
		if err := os.Rename(pre, pre+"-"+time.Now().UTC().Format("20060102-150405")); err != nil {
			return err
		}
	}
	if err := os.MkdirAll(pre, 0o700); err != nil {
		return err
	}
	for _, name := range prePQMoved {
		if err := os.Rename(filepath.Join(dir, name), filepath.Join(pre, name)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("daemon: moving %s aside: %w", name, err)
		}
	}
	if st.Person == "" { // a device that never finished joining: setup starts over
		log.Info("upgrade: moved an unfinished identity aside", "to", pre)
		return writeUpgrade(dir, upgradeState{At: st.At, FeedsDone: true, ProfileSet: true})
	}
	if err := writeUpgrade(dir, st); err != nil {
		return err
	}
	if _, err := identity.Create(keysDir(dir), st.Person, st.Device, time.Now()); err != nil {
		return fmt.Errorf("daemon: making the new identity: %w", err)
	}
	log.Info("upgrade: new post-quantum identity made; the old one is kept", "in", pre)
	return nil
}

func writeUpgrade(dir string, st upgradeState) error {
	b, _ := json.MarshalIndent(st, "", "  ")
	return fsutil.WriteFileAtomic(upgradeFile(dir), b, 0o600)
}

func readUpgrade(dir string) (upgradeState, bool) {
	var st upgradeState
	b, err := os.ReadFile(upgradeFile(dir))
	if err != nil || json.Unmarshal(b, &st) != nil {
		return st, false
	}
	return st, true
}

// idSuffixRe matches a feed named after a contact ("send.<id>", "recv.<id>"): it names an old
// ID, so it is not copied.
var idSuffixRe = regexp.MustCompile(`\.[a-z2-7]{52}$`)

// finishUpgradeFeeds replays my old feeds into the store, once. It runs before any app starts.
func (d *Daemon) finishUpgradeFeeds() {
	st, ok := readUpgrade(d.dir)
	if !ok || st.FeedsDone {
		return
	}
	root := filepath.Join(d.dir, PrePQDir, "feeds", st.OldPerson)
	me, _ := d.me()
	swap := strings.NewReplacer(st.OldPerson, me, st.OldDevice, identity.ID(d.Keyring.DevicePublic()))
	if st.OldDevice == "" {
		swap = strings.NewReplacer(st.OldPerson, me)
	}
	apps, _ := os.ReadDir(root)
	n := 0
	for _, a := range apps {
		if !a.IsDir() || a.Name() == feeds.InternalApp || !feeds.ValidApp(a.Name()) {
			continue
		}
		fs, _ := os.ReadDir(filepath.Join(root, a.Name()))
		for _, f := range fs {
			if !f.IsDir() || !feeds.ValidName(f.Name()) || idSuffixRe.MatchString(f.Name()) {
				continue
			}
			es, err := feeds.ReadFeedDir(filepath.Join(root, a.Name(), f.Name()))
			if err != nil {
				d.log.Warn("upgrade: reading an old feed", "app", a.Name(), "feed", f.Name(), "err", err)
				continue
			}
			for _, e := range es {
				if _, err := d.Store.Append(a.Name(), f.Name(), []byte(swap.Replace(string(e.Body)))); err != nil {
					d.log.Warn("upgrade: copying an entry", "app", a.Name(), "feed", f.Name(), "err", err)
					continue
				}
				n++
			}
		}
	}
	d.Store.Flush()
	st.FeedsDone, st.Copied = true, n
	if err := writeUpgrade(d.dir, st); err != nil {
		d.log.Warn("upgrade: recording progress", "err", err)
	}
	d.log.Info("upgrade: copied my app data to the new identity", "entries", n)
}

// finishUpgradeProfile signs my old profile name and picture again, once.
func (d *Daemon) finishUpgradeProfile() {
	st, ok := readUpgrade(d.dir)
	if !ok || st.ProfileSet {
		return
	}
	if st.Name != "" {
		if _, err := d.SetName(d.ctx, st.Name); err != nil {
			d.log.Warn("upgrade: setting my profile name", "err", err)
		}
	}
	if h, ok := strings.CutPrefix(st.Avatar, "sha256:"); ok {
		if b, err := os.ReadFile(filepath.Join(d.dir, "avatars", h)); err == nil {
			if _, err := d.SetAvatar(d.ctx, b); err != nil {
				d.log.Warn("upgrade: setting my picture", "err", err)
			}
		}
	}
	st.ProfileSet = true
	_ = writeUpgrade(d.dir, st)
}

// UpgradeInfo says whether and when this data directory was upgraded to post-quantum keys.
type UpgradeInfo struct {
	Upgraded bool      `json:"upgraded"`
	At       time.Time `json:"at,omitzero"`
	Copied   int       `json:"entries_copied,omitempty"`
	// Redo is what the person still does by hand.
	Redo []string `json:"redo,omitempty"`
}

// Upgrade reports the post-quantum upgrade of this data directory.
func (d *Daemon) Upgrade() UpgradeInfo {
	st, ok := readUpgrade(d.dir)
	if !ok {
		return UpgradeInfo{}
	}
	return UpgradeInfo{Upgraded: true, At: st.At, Copied: st.Copied, Redo: []string{
		"pair your other devices again (they need this version too)",
		"pair your contacts again (they need this version too)",
		"make new agent keys (sol agent new)",
		"follow app channels again",
		"write down your new backup words (Settings)",
	}}
}

// The Ed25519-era formats, read only here. Field layouts are IDENTITY.md's at the time:
// keyring = lp("sol keyring v1") | lp(device seed) | lp(person seed) | lp(entropy) |
// lp(person cert) | lp(device list) | lp(endpoint record); every signed object is
// lp(body) | lp(sig).

type legacyDec struct {
	b   []byte
	err error
}

func (d *legacyDec) lp() []byte {
	if d.err != nil || len(d.b) < 4 {
		d.err = errors.New("malformed")
		return nil
	}
	n := binary.BigEndian.Uint32(d.b)
	if uint64(len(d.b)-4) < uint64(n) {
		d.err = errors.New("malformed")
		return nil
	}
	out := d.b[4 : 4+n]
	d.b = d.b[4+n:]
	return out
}

func (d *legacyDec) u64() uint64 {
	if d.err != nil || len(d.b) < 8 {
		d.err = errors.New("malformed")
		return 0
	}
	n := binary.BigEndian.Uint64(d.b)
	d.b = d.b[8:]
	return n
}

// body returns the body of a signed object's wire form.
func legacyBody(wire []byte) *legacyDec {
	w := &legacyDec{b: wire}
	return &legacyDec{b: w.lp(), err: w.err}
}

var legacyB32 = base32.StdEncoding.WithPadding(base32.NoPadding)

func legacyID(key []byte) string { return strings.ToLower(legacyB32.EncodeToString(key)) }

// readLegacyKeyring returns the person name, this device's name and the old person ID.
func readLegacyKeyring(raw []byte) (upgradeState, error) {
	var st upgradeState
	d := &legacyDec{b: raw}
	if string(d.lp()) != "sol keyring v1" {
		return st, errors.New("not an Ed25519-era keyring")
	}
	d.lp() // device seed
	d.lp() // person seed
	d.lp() // entropy
	pc, dl, ep := d.lp(), d.lp(), d.lp()
	if d.err != nil {
		return st, d.err
	}
	if len(pc) == 0 {
		return st, nil // never joined a person
	}
	c := legacyBody(pc)
	c.lp() // context
	st.OldPerson = legacyID(c.lp())
	c.u64() // seq
	c.lp()  // P
	c.u64() // issued
	st.Person = string(c.lp())
	e := legacyBody(ep)
	e.lp() // context
	me := string(e.lp())
	st.OldDevice = legacyID([]byte(me))
	l := legacyBody(dl)
	l.lp()  // context
	l.lp()  // person
	l.u64() // seq
	for n := l.u64(); n > 0 && l.err == nil; n-- {
		key, name := l.lp(), string(l.lp())
		l.u64() // flags
		l.u64() // added
		if string(key) == me {
			st.Device = name
		}
	}
	if err := errors.Join(c.err, e.err, l.err); err != nil {
		return st, err
	}
	if st.Device == "" {
		st.Device = hostnameOr("computer")
	}
	return st, nil
}

// legacyProfile returns my old profile's name and avatar hash, if any.
func legacyProfile(path, oldPerson string) (name, avatar string) {
	var m map[string]struct {
		Profile []byte `json:"profile"`
	}
	b, err := os.ReadFile(path)
	if err != nil || json.Unmarshal(b, &m) != nil {
		return "", ""
	}
	e, ok := m[oldPerson]
	if !ok {
		return "", ""
	}
	p := legacyBody(e.Profile)
	p.lp()  // context
	p.lp()  // person
	p.u64() // seq
	name, avatar = string(p.lp()), string(p.lp())
	if p.err != nil {
		return "", ""
	}
	return name, avatar
}

func hostnameOr(def string) string {
	if h, err := os.Hostname(); err == nil && h != "" {
		return h
	}
	return def
}

// upgradeInfo is Upgrade for Status: nil when this directory was never upgraded.
func (d *Daemon) upgradeInfo() *UpgradeInfo {
	if u := d.Upgrade(); u.Upgraded {
		return &u
	}
	return nil
}

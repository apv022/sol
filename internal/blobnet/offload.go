package blobnet

// Offloading (design/PROTOCOL.md §Offloading blobs): freeing this device's copy of a blob
// after another device of mine confirmed that it keeps one.
//
// Order of an offload, on the device that wants the space:
//
//  1. note on disk that a hold is being asked for (so a crash can release it later);
//  2. POST /p/blobs/{hash}/hold to the chosen device, which fetches the blob if it has to,
//     reads its own file back from disk, checks the SHA-256, records the hold durably and only
//     then answers;
//  3. record the answer on disk;
//  4. blob.Store.Evict, which refuses while any device relies on this copy.
//
// Whatever fails before 3 leaves the local copy alone, and so does an older Sol, which has no
// such endpoint. Nothing here ever deletes on an old answer: the hold is asked for again, and
// the bytes read again, right before every eviction, including those of cached copies.

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/apv022/sol/internal/blob"
	"github.com/apv022/sol/internal/identity"
	"github.com/apv022/sol/internal/session"
)

// Tunables of offloading, package variables so tests can change them.
var (
	// StallTimeout ends the wait for a device that stopped making progress on one blob.
	StallTimeout = 2 * time.Minute
	// HoldHeartbeat is how often a device asked to hold a blob says how far it is.
	HoldHeartbeat = time.Second
	// HoldReserve is the free space a device keeps for itself when it is asked to hold blobs.
	HoldReserve int64 = 256 << 20
	// OffloadCache bounds the copies of offloaded blobs that reading them again leaves here.
	OffloadCache int64 = 512 << 20
	// maxVerify bounds the blobs one device reads back at the same time.
	maxVerify = 4
)

// Reasons a blob was kept on this device (API.md §4 "Offloading").
const (
	ReasonOffline    = "offline"     // the device is not connected
	ReasonFull       = "full"        // it has no room
	ReasonOldVersion = "old_version" // its Sol cannot confirm
	ReasonRefused    = "refused"     // it does not keep files for others (a phone)
	ReasonStalled    = "stalled"     // it stopped making progress
	ReasonDamaged    = "damaged"     // the bytes it read back were not the blob's
	ReasonMissing    = "missing"     // it does not have the blob and nobody online does
	ReasonReliedOn   = "relied_on"   // another device relies on this device's copy
	ReasonCrossing   = "crossing"    // the device is offloading the same blob to this one
	ReasonCancelled  = "cancelled"   // the caller gave up
	ReasonFailed     = "failed"      // anything else; Message says what
)

// ErrFull means a disk has no room for the blob.
var ErrFull = errors.New("blobnet: no space left")

// States of an OffloadUpdate.
const (
	StateCopying   = "copying"   // the device is fetching the bytes; Have of Size arrived
	StateChecking  = "checking"  // it is reading them back; Have of Size are read
	StateOffloaded = "offloaded" // confirmed there, and this device's copy is gone
	StateConfirmed = "confirmed" // Check: the bytes there are right
	StateRestored  = "restored"  // Restore: back on this device
	StateKept      = "kept"      // nothing was deleted; Reason says why
)

// OffloadUpdate is progress on one blob, or its result.
type OffloadUpdate struct {
	Hash    string `json:"hash"` // "sha256:<hex>"
	State   string `json:"state"`
	Have    int64  `json:"have,omitempty"`
	Size    int64  `json:"size,omitempty"`
	Freed   int64  `json:"freed,omitempty"`
	Reason  string `json:"reason,omitempty"`
	Message string `json:"message,omitempty"`
}

// Final reports whether the update is a result.
func (u OffloadUpdate) Final() bool { return u.State != StateCopying && u.State != StateChecking }

// refusal is why a device did not confirm.
type refusal struct{ reason, message string }

func (r *refusal) Error() string { return r.message }

func refuse(reason, message string) error { return &refusal{reason, message} }

func asRefusal(err error) *refusal {
	var r *refusal
	switch {
	case errors.As(err, &r):
		return r
	case errors.Is(err, ErrFull), noSpace(err):
		return &refusal{ReasonFull, "not enough free space"}
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded), errors.Is(err, ErrClosed):
		return &refusal{ReasonCancelled, "cancelled"}
	case errors.Is(err, ErrNoSource), errors.Is(err, blob.ErrNotFound):
		return &refusal{ReasonMissing, "no connected device has it"}
	case errors.Is(err, blob.ErrBadHash):
		return &refusal{ReasonDamaged, "the bytes read back do not match the file"}
	}
	return &refusal{ReasonFailed, err.Error()}
}

func noSpace(err error) bool {
	return errors.Is(err, syscall.ENOSPC) || errors.Is(err, syscall.EDQUOT)
}

// holdRequest asks a device to keep a blob for the asking one.
type holdRequest struct {
	ID string `json:"id"`
	// Check only asks whether the bytes are there and right: nothing is fetched or recorded.
	Check bool `json:"check,omitempty"`
}

// holdLine is one line of the answer: progress, or the last line with Held or Reason set.
type holdLine struct {
	Stage   string `json:"stage,omitempty"`
	Have    int64  `json:"have,omitempty"`
	Size    int64  `json:"size,omitempty"`
	ID      string `json:"id,omitempty"`
	Held    bool   `json:"held,omitempty"`
	OK      bool   `json:"ok,omitempty"` // the answer to Check
	Reason  string `json:"reason,omitempty"`
	Message string `json:"message,omitempty"`
}

// HolderInfo is what a device says about keeping blobs for my other devices.
type HolderInfo struct {
	OK      bool   `json:"ok"`
	Free    int64  `json:"free,omitempty"` // bytes it could take
	Reason  string `json:"reason,omitempty"`
	Message string `json:"message,omitempty"`
}

// offloads is the offload side of a Service.
type offloads struct {
	mu     sync.Mutex
	away   map[string]blob.Offload // by hash: the records on disk
	asking map[string]string       // blobs being offloaded now -> the device asked
	cached map[string]cachedCopy   // away blobs that reading brought back
	locks  map[string]chan struct{}

	verify chan struct{} // bounds concurrent read-backs
	trim   sync.Mutex    // one trimCache at a time
}

type cachedCopy struct {
	size int64
	used time.Time
}

func (s *Service) loadOffloads() {
	m, err := s.cfg.Blobs.Offloads()
	if err != nil {
		// A record that cannot be read means some blob's holder is unknown here. The blob is
		// still found by asking every device, so this is no reason not to start.
		s.log.Warn("reading offload records", "err", err)
	}
	s.off.away, s.off.asking = m, map[string]string{}
	s.off.cached, s.off.locks = map[string]cachedCopy{}, map[string]chan struct{}{}
	s.off.verify = make(chan struct{}, maxVerify)
	for h, o := range m {
		if n, ok := s.localSize(h); ok && o.Away() {
			s.off.cached[h] = cachedCopy{size: n}
		}
	}
}

// KeptBy counts the blobs device keeps for this one that this one has no copy of now.
func (s *Service) KeptBy(device string) int {
	s.off.mu.Lock()
	var hashes []string
	for h, o := range s.off.away {
		if o.Device == device && o.Away() {
			hashes = append(hashes, h)
		}
	}
	s.off.mu.Unlock()
	n := 0
	for _, h := range hashes {
		if _, local := s.localSize(h); !local {
			n++
		}
	}
	return n
}

func (s *Service) localSize(hash string) (int64, bool) {
	f, err := s.cfg.Blobs.Open(hash)
	if err != nil {
		return 0, false
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return 0, false
	}
	return st.Size(), true
}

// lock serializes what this device does about one blob's holder: offloading, bringing back and
// releasing never overlap.
func (s *Service) lock(ctx context.Context, hash string) (unlock func(), err error) {
	s.off.mu.Lock()
	l := s.off.locks[hash]
	if l == nil {
		l = make(chan struct{}, 1)
		s.off.locks[hash] = l
	}
	s.off.mu.Unlock()
	select {
	case l <- struct{}{}:
		return func() { <-l }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-s.ctx.Done():
		return nil, ErrClosed
	}
}

func (s *Service) record(hash string) blob.Offload {
	s.off.mu.Lock()
	defer s.off.mu.Unlock()
	o := s.off.away[hash]
	o.Release = slices.Clone(o.Release)
	return o
}

func (s *Service) setRecord(hash string, o blob.Offload) error {
	if err := s.cfg.Blobs.SetOffload(hash, o); err != nil {
		return err
	}
	s.off.mu.Lock()
	defer s.off.mu.Unlock()
	if o.Device == "" && len(o.Release) == 0 {
		delete(s.off.away, hash)
	} else {
		s.off.away[hash] = o
	}
	if !o.Away() {
		delete(s.off.cached, hash)
	}
	return nil
}

// isAway reports whether this device offloaded the blob: it does not want a copy of its own.
func (s *Service) isAway(hash string) bool { return s.record(hash).Away() }

// HeldBy returns the device that confirmed it keeps the blob for this one ("" for none).
func (s *Service) HeldBy(hash string) string {
	if o := s.record(hash); o.Away() {
		return o.Device
	}
	return ""
}

// sessionWith returns a live session with one of my devices.
func (s *Service) sessionWith(device string) *session.Session {
	for _, sess := range s.cfg.Sessions() {
		if p := sess.Peer(); p.Relation == session.Self && sess.Alive() && identity.ID(p.Device) == device {
			return sess
		}
	}
	return nil
}

func newHoldID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// each runs fn for every blob, a few at a time, and stops starting new ones once ctx ends.
func each(ctx context.Context, hashes []string, fn func(string)) {
	sem := make(chan struct{}, maxVerify)
	var wg sync.WaitGroup
	for _, h := range hashes {
		sem <- struct{}{}
		wg.Go(func() {
			defer func() { <-sem }()
			fn(h)
		})
	}
	wg.Wait()
}

// serial makes report safe to call from several goroutines.
func serial(report func(OffloadUpdate)) func(OffloadUpdate) {
	var mu sync.Mutex
	return func(u OffloadUpdate) {
		mu.Lock()
		defer mu.Unlock()
		if report != nil {
			report(u)
		}
	}
}

func dedupe(refs []string) ([]string, error) {
	hs, err := parseAll(refs)
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	return slices.DeleteFunc(hs, func(h string) bool { dup := seen[h]; seen[h] = true; return dup }), nil
}

// Offload frees this device's copies of the blobs once device, one of my other devices, has
// confirmed that it keeps each of them. report gets progress and exactly one final update per
// blob. Blobs are independent: one that cannot be confirmed stays here and says why.
func (s *Service) Offload(ctx context.Context, device string, refs []string, report func(OffloadUpdate)) error {
	hs, err := dedupe(refs)
	if err != nil {
		return err
	}
	rep := serial(report)
	each(ctx, hs, func(h string) { rep(s.offloadOne(ctx, device, h, rep)) })
	return nil
}

func (s *Service) kept(ctx context.Context, hash string, size int64, err error) OffloadUpdate {
	r := asRefusal(err)
	if r.reason == ReasonCancelled && ctx.Err() == nil {
		// Not the caller: Sol itself is stopping. The caller may ask again when it is back.
		r = &refusal{ReasonOffline, "Sol is stopping"}
	}
	return OffloadUpdate{Hash: blob.Ref(hash), State: StateKept, Size: size, Reason: r.reason, Message: r.message}
}

func (s *Service) offloadOne(ctx context.Context, device, hash string, report func(OffloadUpdate)) OffloadUpdate {
	size, local := s.localSize(hash)
	if err := ctx.Err(); err != nil {
		return s.kept(ctx, hash, size, err)
	}
	unlock, err := s.lock(ctx, hash)
	if err != nil {
		return s.kept(ctx, hash, size, err)
	}
	defer unlock()
	if err := s.reliedOn(hash); err != nil {
		return s.kept(ctx, hash, size, err)
	}
	sess := s.sessionWith(device)
	if sess == nil {
		return s.kept(ctx, hash, size, refuse(ReasonOffline, "the device is not connected"))
	}

	old := s.record(hash)
	id := newHoldID()
	renew := old.Away() && old.Device == device
	if renew {
		id = old.ID // the same promise, checked again
	} else {
		// If anything stops us now, this hold is one to release.
		asked := old
		asked.Release = append(slices.Clone(old.Release), blob.HoldRef{Device: device, ID: id})
		if err := s.setRecord(hash, asked); err != nil {
			return s.kept(ctx, hash, size, err)
		}
	}
	giveUp := func(err error) OffloadUpdate {
		if !renew {
			go s.releaseTo(device)
		}
		return s.kept(ctx, hash, size, err)
	}

	s.off.mu.Lock()
	s.off.asking[hash] = device
	s.off.mu.Unlock()
	line, err := s.ask(ctx, sess, hash, holdRequest{ID: id}, report)
	s.off.mu.Lock()
	delete(s.off.asking, hash)
	s.off.mu.Unlock()
	if err == nil && (!line.Held || line.ID != id) {
		err = refuse(ReasonFailed, "the device gave no usable answer")
	}
	if err == nil && local && line.Size != size {
		err = refuse(ReasonDamaged, "the device holds a different size")
	}
	if err == nil {
		err = ctx.Err()
	}
	if err != nil && local && !renew && asRefusal(err).reason == ReasonMissing {
		// This device has it, so what failed is getting it across.
		err = refuse(ReasonStalled, "copying the file to the device did not get through")
	}
	if err != nil {
		if r := asRefusal(err); renew && local && (r.reason == ReasonMissing || r.reason == ReasonDamaged) {
			// It lost what it promised to keep, and this device still has the bytes: they are the
			// real copy again, not a cached one.
			o := s.record(hash)
			o.Release = append(o.Release, blob.HoldRef{Device: o.Device, ID: o.ID})
			o.Device, o.ID, o.Confirmed = "", "", time.Time{}
			if serr := s.setRecord(hash, o); serr != nil {
				s.log.Warn("recording a lost hold", "blob", short(hash), "err", serr)
			}
		}
		return giveUp(err)
	}

	now := s.record(hash)
	now.Release = slices.DeleteFunc(now.Release, func(r blob.HoldRef) bool { return r.Device == device && r.ID == id })
	if old.Away() && !renew {
		now.Release = append(now.Release, blob.HoldRef{Device: old.Device, ID: old.ID})
	}
	now.Device, now.ID, now.Confirmed, now.Size = device, id, time.Now().UTC().Truncate(time.Second), line.Size
	if err := s.setRecord(hash, now); err != nil {
		return giveUp(err)
	}
	stage("recorded")
	freed, err := s.cfg.Blobs.Evict(hash, s.counts)
	if err != nil {
		// This copy stays, so the other device need not keep its own for us.
		now.Release = append(now.Release, blob.HoldRef{Device: device, ID: id})
		now.Device, now.ID, now.Confirmed = "", "", time.Time{}
		if serr := s.setRecord(hash, now); serr != nil {
			s.log.Warn("recording a copy that stayed", "blob", short(hash), "err", serr)
		}
		go s.releaseTo(device)
		if errors.Is(err, blob.ErrHeld) {
			err = errReliedOn
		}
		return s.kept(ctx, hash, size, err)
	}
	s.off.mu.Lock()
	delete(s.off.cached, hash)
	s.off.mu.Unlock()
	if old.Away() && !renew {
		go s.releaseTo(old.Device)
	}
	stage("evicted")
	return OffloadUpdate{Hash: blob.Ref(hash), State: StateOffloaded, Size: line.Size, Freed: freed}
}

// testStage, set only by tests, runs at the named moments of an offload.
var testStage atomic.Pointer[func(string)]

func stage(name string) {
	if fn := testStage.Load(); fn != nil {
		(*fn)(name)
	}
}

// SetTestStage installs a hook that runs at the named moments of an offload ("held" on the
// device that keeps the blob; "recorded" and "evicted" on the one that frees it). Tests only.
func SetTestStage(fn func(string)) {
	if fn == nil {
		testStage.Store(nil)
		return
	}
	testStage.Store(&fn)
}

var errReliedOn = refuse(ReasonReliedOn, "another of your devices relies on this device's copy")

// counts reports whether a hold of device still matters: a device that is no longer mine
// relies on nothing.
func (s *Service) counts(device string) bool { return s.cfg.Mine == nil || s.cfg.Mine(device) }

// reliedOn returns errReliedOn while a device of mine relies on this copy.
func (s *Service) reliedOn(hash string) error {
	m, err := s.cfg.Blobs.Holds(hash)
	if err != nil {
		return err
	}
	for d := range m {
		if s.counts(d) {
			return errReliedOn
		}
	}
	return nil
}

// ask sends one hold (or check) request and follows the answer to its last line.
func (s *Service) ask(ctx context.Context, sess *session.Session, hash string, req holdRequest, report func(OffloadUpdate)) (holdLine, error) {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	stop := context.AfterFunc(s.ctx, func() { cancel(ErrClosed) })
	defer stop()
	stalled := refuse(ReasonStalled, "the device stopped answering")
	timer := time.AfterFunc(StallTimeout, func() { cancel(stalled) })
	defer timer.Stop()

	body, _ := json.Marshal(req)
	hr, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://peer"+Path+blob.Ref(hash)+"/hold", bytes.NewReader(body))
	if err != nil {
		return holdLine{}, err
	}
	hr.Header.Set("Content-Type", "application/json")
	// Why a broken exchange ended: we gave up, or the device went away.
	broke := func(err error) error {
		if cause := context.Cause(ctx); cause != nil {
			return cause
		}
		s.log.Debug("offload request ended early", "blob", short(hash), "err", err)
		return refuse(ReasonOffline, "the connection to the device was lost")
	}
	resp, err := sess.HTTPClient().Do(hr)
	if err != nil {
		return holdLine{}, broke(err)
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound, http.StatusMethodNotAllowed:
		// What a Sol without holds says to this request.
		return holdLine{}, refuse(ReasonOldVersion, "update Sol on the device: its version cannot confirm files yet")
	default:
		return holdLine{}, refuse(ReasonRefused, "the device refused")
	}
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(nil, 64<<10)
	var last holdLine
	for sc.Scan() {
		var l holdLine
		if json.Unmarshal(sc.Bytes(), &l) != nil {
			return holdLine{}, refuse(ReasonFailed, "the device gave no usable answer")
		}
		switch {
		case l.Reason != "":
			return holdLine{}, refuse(l.Reason, l.Message)
		case l.Held || l.OK:
			return l, nil
		}
		if l.Stage != last.Stage || l.Have != last.Have || l.Stage == stageWaiting {
			timer.Reset(StallTimeout)
			if report != nil && l.Stage != stageWaiting {
				report(OffloadUpdate{Hash: blob.Ref(hash), State: l.Stage, Have: l.Have, Size: l.Size})
			}
		}
		last = l
	}
	return holdLine{}, broke(sc.Err())
}

const stageWaiting = "waiting" // behind other read-backs

// Check asks a device ("" means the one each blob was offloaded to) whether it holds the right
// bytes of the blobs now, reading them back from its disk. It changes nothing.
func (s *Service) Check(ctx context.Context, device string, refs []string, report func(OffloadUpdate)) error {
	hs, err := dedupe(refs)
	if err != nil {
		return err
	}
	rep := serial(report)
	each(ctx, hs, func(h string) {
		dev := device
		if dev == "" {
			dev = s.HeldBy(h)
		}
		size, _ := s.localSize(h)
		var err error
		var line holdLine
		if dev == "" {
			err = refuse(ReasonMissing, "no device keeps it for this one")
		} else if sess := s.sessionWith(dev); sess == nil {
			err = refuse(ReasonOffline, "the device is not connected")
		} else {
			line, err = s.ask(ctx, sess, h, holdRequest{Check: true}, rep)
		}
		if err != nil {
			rep(s.kept(ctx, h, size, err))
			return
		}
		rep(OffloadUpdate{Hash: blob.Ref(h), State: StateConfirmed, Size: line.Size})
	})
	return nil
}

// Restore brings blobs back to this device for good: it fetches what is missing, checks the
// local file and only then tells the device that kept them that it need not any more (now, or
// when it is next connected). It also works for blobs that were never offloaded.
func (s *Service) Restore(ctx context.Context, refs []string, report func(OffloadUpdate)) error {
	hs, err := dedupe(refs)
	if err != nil {
		return err
	}
	rep := serial(report)
	each(ctx, hs, func(h string) { rep(s.restoreOne(ctx, h, rep)) })
	return nil
}

func (s *Service) restoreOne(ctx context.Context, hash string, report func(OffloadUpdate)) OffloadUpdate {
	unlock, err := s.lock(ctx, hash)
	if err != nil {
		return s.kept(ctx, hash, 0, err)
	}
	defer unlock()
	st, err := s.obtain(ctx, hash, func(stage string, have, size int64) {
		if stage != stageWaiting {
			report(OffloadUpdate{Hash: blob.Ref(hash), State: stage, Have: have, Size: size})
		}
	})
	if err != nil {
		return s.kept(ctx, hash, 0, err)
	}
	o := s.record(hash)
	if o.Device != "" {
		dev := o.Device
		o.Release = append(o.Release, blob.HoldRef{Device: dev, ID: o.ID})
		o.Device, o.ID, o.Confirmed = "", "", time.Time{}
		if err := s.setRecord(hash, o); err != nil {
			return s.kept(ctx, hash, st.Size(), err)
		}
		go s.releaseTo(dev)
	}
	return OffloadUpdate{Hash: blob.Ref(hash), State: StateRestored, Size: st.Size()}
}

// obtain makes sure this device has the blob whole and right on its disk, fetching it if it is
// missing, or once more if the stored file turns out to be damaged. progress is told the stage
// and how far it is.
func (s *Service) obtain(ctx context.Context, hash string, progress func(stage string, have, size int64)) (fs.FileInfo, error) {
	refetched, unstable := false, 0
	for {
		if !s.cfg.Blobs.Has(hash) {
			if err := s.pull(ctx, hash, progress); err != nil {
				return nil, err
			}
		}
		st, err := s.verify(ctx, hash, progress)
		switch {
		case err == nil:
			return st, nil
		case errors.Is(err, blob.ErrBadHash) && !refetched:
			// Read it once more before giving up on the file: the fault may have been passing.
			if st, err = s.verify(ctx, hash, progress); err == nil {
				return st, nil
			}
			s.log.Warn("a stored blob is damaged; fetching it again", "blob", short(hash))
			refetched = true
			if err := s.cfg.Blobs.RemoveDamaged(hash); err != nil {
				return nil, err
			}
		case (errors.Is(err, blob.ErrChanged) || errors.Is(err, blob.ErrNotFound)) && unstable < 3:
			unstable++
		default:
			return nil, err
		}
	}
}

// pull fetches the blob, reporting progress, after checking there is room for it.
func (s *Service) pull(ctx context.Context, hash string, progress func(string, int64, int64)) error {
	j, err := s.job(hash, "", false)
	if err != nil {
		return err
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-j.ready:
	case <-j.done:
		if j.err != nil {
			return j.err
		}
	}
	p := j.partial()
	if p != nil && !p.Complete() && s.cfg.Free != nil {
		if free, ok := s.cfg.Free(); ok && free < p.Size()-present(p)+HoldReserve {
			return refuse(ReasonFull, "not enough free space")
		}
	}
	if j, err = s.job(hash, "", true); err != nil {
		return err
	}
	tick := time.NewTicker(HoldHeartbeat)
	defer tick.Stop()
	var have int64
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-j.done:
			return j.err
		case <-tick.C:
			if p := j.partial(); p != nil {
				// Never backwards: a range that completes is counted twice or not at all for an
				// instant.
				have = max(have, min(present(p)+j.arriving.Load(), p.Size()))
				progress(StateCopying, have, p.Size())
			}
		}
	}
}

func present(p *blob.Partial) int64 {
	if p.Complete() {
		return p.Size()
	}
	var n int64
	for _, r := range p.Ranges() {
		n += r[1] - r[0]
	}
	return n
}

// verify reads the blob back from disk, a few at a time per device.
func (s *Service) verify(ctx context.Context, hash string, progress func(string, int64, int64)) (fs.FileInfo, error) {
	tick := time.NewTicker(HoldHeartbeat)
	defer tick.Stop()
	for waiting := true; waiting; {
		select {
		case s.off.verify <- struct{}{}:
			waiting = false
		case <-tick.C:
			progress(stageWaiting, 0, 0)
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	defer func() { <-s.off.verify }()
	size, _ := s.localSize(hash)
	last := time.Now()
	return s.cfg.Blobs.Verify(hash, func(n int64) error {
		if now := time.Now(); now.Sub(last) >= HoldHeartbeat {
			last = now
			progress(StateChecking, n, size)
		}
		return ctx.Err()
	})
}

// serveOffload answers the offload requests of my other devices. It reports false when the
// request is not one.
func (s *Service) serveOffload(w http.ResponseWriter, r *http.Request, peer session.Peer) bool {
	rest := strings.TrimPrefix(r.URL.Path, Path)
	if r.Method == http.MethodGet && rest == "hold" {
		if peer.Relation != session.Self {
			w.WriteHeader(http.StatusForbidden)
			return true
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(s.Holder())
		return true
	}
	ref, op, _ := strings.Cut(rest, "/")
	if r.Method != http.MethodPost || (op != "hold" && op != "unhold") {
		return false
	}
	device := identity.ID(peer.Device)
	if peer.Relation != session.Self {
		s.log.Info("refused an offload request", "peer", short(device))
		w.WriteHeader(http.StatusForbidden)
		return true
	}
	hash, err := ParseHash(ref)
	var req holdRequest
	if err == nil {
		err = json.NewDecoder(io.LimitReader(r.Body, 4<<10)).Decode(&req)
	}
	if err != nil || (!req.Check && (len(req.ID) < 16 || len(req.ID) > 64)) {
		w.WriteHeader(http.StatusBadRequest)
		return true
	}
	if op == "unhold" {
		if err := s.cfg.Blobs.Unhold(hash, device, req.ID); err != nil {
			s.log.Warn("releasing a hold", "blob", short(hash), "err", err)
			w.WriteHeader(http.StatusInternalServerError)
			return true
		}
		w.WriteHeader(http.StatusNoContent)
		return true
	}
	s.serveHold(w, r, hash, device, req)
	return true
}

func (s *Service) serveHold(w http.ResponseWriter, r *http.Request, hash, device string, req holdRequest) {
	w.Header().Set("Content-Type", "application/x-ndjson")
	rc := http.NewResponseController(w)
	enc := json.NewEncoder(w)
	send := func(l holdLine) {
		if enc.Encode(l) == nil {
			_ = rc.Flush()
		}
	}
	progress := func(stage string, have, size int64) { send(holdLine{Stage: stage, Have: have, Size: size}) }
	fail := func(err error) {
		ref := asRefusal(err)
		if ref.reason == ReasonCancelled {
			// If the other device had cancelled, nobody would read this: this device is stopping.
			ref = &refusal{ReasonOffline, "the device is stopping"}
		}
		if ref.reason == ReasonFailed {
			s.log.Warn("could not hold a blob", "blob", short(hash), "err", err)
			ref.message = "the device could not read or store the file"
		}
		send(holdLine{Reason: ref.reason, Message: ref.message})
	}
	if req.Check {
		st, err := s.verify(r.Context(), hash, progress)
		if errors.Is(err, blob.ErrNotFound) {
			err = refuse(ReasonMissing, "the device does not have it")
		}
		if err != nil {
			fail(err)
			return
		}
		send(holdLine{OK: true, Size: st.Size()})
		return
	}
	if info := s.Holder(); !info.OK {
		send(holdLine{Reason: info.Reason, Message: info.Message})
		return
	}
	// Both of us are offloading this blob to each other. Safe either way (each would find the
	// other's hold and keep its copy), but then neither frees anything, so the device with the
	// higher ID gives way.
	s.off.mu.Lock()
	crossing := s.off.asking[hash] == device && s.cfg.Self < device
	s.off.mu.Unlock()
	if crossing {
		send(holdLine{Reason: ReasonCrossing, Message: "the device is offloading the same file to this one"})
		return
	}
	for try := 0; ; try++ {
		st, err := s.obtain(r.Context(), hash, progress)
		if err == nil {
			err = s.cfg.Blobs.Hold(hash, device, req.ID, st)
		}
		if (errors.Is(err, blob.ErrChanged) || errors.Is(err, blob.ErrNotFound)) && try < 3 {
			continue // replaced or evicted since it was read
		}
		if err != nil {
			fail(err)
			return
		}
		stage("held")
		send(holdLine{Held: true, ID: req.ID, Size: st.Size()})
		return
	}
}

// Holder says whether this device keeps blobs for my other devices, and how much fits.
func (s *Service) Holder() HolderInfo {
	if s.cfg.RefuseHolds != "" {
		return HolderInfo{Reason: ReasonRefused, Message: s.cfg.RefuseHolds}
	}
	info := HolderInfo{OK: true}
	if s.cfg.Free != nil {
		if free, ok := s.cfg.Free(); ok {
			info.Free = max(free-HoldReserve, 0)
		}
	}
	return info
}

// AskHolder asks one of my devices what Holder says there.
func (s *Service) AskHolder(ctx context.Context, device string) HolderInfo {
	sess := s.sessionWith(device)
	if sess == nil {
		return HolderInfo{Reason: ReasonOffline, Message: "the device is not connected"}
	}
	ctx, cancel := context.WithTimeout(ctx, HeadTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://peer"+Path+"hold", nil)
	if err != nil {
		return HolderInfo{Reason: ReasonFailed, Message: err.Error()}
	}
	resp, err := sess.HTTPClient().Do(req)
	if err != nil {
		return HolderInfo{Reason: ReasonOffline, Message: "the device is not answering"}
	}
	defer resp.Body.Close()
	var info HolderInfo
	if resp.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(resp.Body, 4<<10)).Decode(&info) != nil {
		return HolderInfo{Reason: ReasonOldVersion, Message: "update Sol on the device: its version cannot confirm files yet"}
	}
	return info
}

// releaseTo tells device about every hold of ours it need not keep any more. What cannot be
// told now is told when it is next connected (SessionUp).
func (s *Service) releaseTo(device string) {
	if !s.begin() {
		return
	}
	defer s.wg.Done()
	s.off.mu.Lock()
	var hs []string
	for h, o := range s.off.away {
		if slices.ContainsFunc(o.Release, func(r blob.HoldRef) bool { return r.Device == device }) {
			hs = append(hs, h)
		}
	}
	s.off.mu.Unlock()
	sort.Strings(hs)
	for _, h := range hs {
		if s.releaseOne(device, h) != nil {
			return
		}
	}
}

// begin counts a goroutine of the Service in, unless it is closing.
func (s *Service) begin() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ctx.Err() != nil {
		return false
	}
	s.wg.Add(1)
	return true
}

func (s *Service) releaseOne(device, hash string) error {
	unlock, err := s.lock(s.ctx, hash)
	if err != nil {
		return err
	}
	defer unlock()
	o := s.record(hash)
	left := o.Release[:0:0]
	var failed error
	for _, ref := range o.Release {
		if ref.Device != device {
			left = append(left, ref)
			continue
		}
		if ref.ID == o.ID && o.Device == device {
			continue // the hold in use: never released
		}
		if failed = s.sendRelease(ref, hash); failed != nil {
			left = append(left, ref)
		}
	}
	if len(left) != len(o.Release) {
		o.Release = left
		if err := s.setRecord(hash, o); err != nil {
			return err
		}
	}
	return failed
}

func (s *Service) sendRelease(ref blob.HoldRef, hash string) error {
	sess := s.sessionWith(ref.Device)
	if sess == nil {
		if !s.counts(ref.Device) {
			return nil // no longer my device: nobody to tell
		}
		return errors.New("offline")
	}
	ctx, cancel := context.WithTimeout(s.ctx, HeadTimeout)
	defer cancel()
	body, _ := json.Marshal(holdRequest{ID: ref.ID})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://peer"+Path+blob.Ref(hash)+"/unhold", bytes.NewReader(body))
	if err != nil {
		return err
	}
	resp, err := sess.HTTPClient().Do(req)
	if err != nil {
		return err
	}
	resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusNoContent, http.StatusNotFound, http.StatusMethodNotAllowed:
		return nil // released, or a Sol that keeps no holds
	}
	return statusError(resp.StatusCode)
}

// forgetOffload drops what this device knows about a blob whose content was deleted for good.
func (s *Service) forgetOffload(hash string) {
	s.off.mu.Lock()
	_, ok := s.off.away[hash]
	s.off.mu.Unlock()
	if ok {
		if err := s.setRecord(hash, blob.Offload{}); err != nil {
			s.log.Warn("forgetting an offload", "blob", short(hash), "err", err)
		}
	}
	if err := s.cfg.Blobs.DropHolds(hash); err != nil {
		s.log.Warn("forgetting holds", "blob", short(hash), "err", err)
	}
}

// used notes that an offloaded blob's cached copy was read or has just arrived.
func (s *Service) used(hash string, arrived bool) {
	if !s.isAway(hash) {
		return
	}
	size, ok := s.localSize(hash)
	if !ok {
		return
	}
	s.off.mu.Lock()
	s.off.cached[hash] = cachedCopy{size: size, used: time.Now()}
	s.off.mu.Unlock()
	if arrived {
		go s.trimCache()
	}
}

// trimCache keeps the copies that reading offloaded blobs left here within OffloadCache, the
// longest unused first. Each goes the way of any offload: confirmed again first.
func (s *Service) trimCache() {
	if !s.begin() {
		return
	}
	defer s.wg.Done()
	s.off.trim.Lock()
	defer s.off.trim.Unlock()
	s.off.mu.Lock()
	var total int64
	hs := make([]string, 0, len(s.off.cached))
	copies := map[string]cachedCopy{}
	for h, c := range s.off.cached {
		total += c.size
		hs = append(hs, h)
		copies[h] = c
	}
	s.off.mu.Unlock()
	sort.Slice(hs, func(i, j int) bool { return copies[hs[i]].used.Before(copies[hs[j]].used) })
	for _, h := range hs {
		if total <= OffloadCache || s.ctx.Err() != nil {
			return
		}
		dev := s.HeldBy(h)
		if dev == "" {
			continue
		}
		if u := s.offloadOne(s.ctx, dev, h, nil); u.State == StateOffloaded {
			total -= copies[h].size
		}
	}
}

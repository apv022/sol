package blob

// Holds and offloads (design/PROTOCOL.md §Offloading blobs).
//
// A hold is this device's promise to keep a blob for another device of mine: that device
// deleted (or is about to delete) its own copy because this one has the bytes. Holds live in
// <dir>/.holds/<hex>.json, one small file per blob, and are durable before anyone is told.
//
// An offload record is the other side: this device's note that a blob of its own is held by
// another device. Records live in <dir>/.offloaded/<hex>.json.
//
// The one rule that keeps the last copy safe is here, under one lock: Evict deletes a blob only
// while nobody relies on it, and Hold records a promise only while the bytes are on disk. So
// when two devices offload the same blob to each other at the same moment, each finds the
// other's hold and neither deletes.
//
// Older builds ignore both folders (their names are not blob hashes) and never delete a blob a
// feed references, so going back to one loses nothing.

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/apv022/sol/internal/fsutil"
)

// Errors of holds.
var (
	// ErrHeld means another device of mine relies on this copy, so it stays.
	ErrHeld = errors.New("blob: another device relies on this copy")
	// ErrChanged means the blob's file was replaced while it was being checked.
	ErrChanged = errors.New("blob: the file changed while it was checked")
)

// Hold is one device's claim on a blob kept here. ID names the request that made it: a
// release must name the same one, so a late release of an earlier offload cannot drop the
// hold of a newer one.
type Hold struct {
	ID    string    `json:"id"`
	Since time.Time `json:"since"`
}

func (s *Store) holdPath(hash string) string { return filepath.Join(s.Dir, ".holds", hash+".json") }

// readHoldsLocked returns who relies on the blob, by device ID. A file that cannot be read is an
// error, never "nobody": the caller must then keep the bytes. s.mu held.
func (s *Store) readHoldsLocked(hash string) (map[string]Hold, error) {
	raw, err := os.ReadFile(s.holdPath(hash))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var m map[string]Hold
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, fmt.Errorf("blob: holds of %s: %w", hash, err)
	}
	return m, nil
}

func (s *Store) writeHoldsLocked(hash string, m map[string]Hold) error {
	p := s.holdPath(hash)
	if len(m) == 0 {
		if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		syncDir(filepath.Dir(p))
		return nil
	}
	return writeRecord(p, m)
}

// writeRecord writes v durably at p: contents and directory entry.
func writeRecord(p string, v any) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	dir := filepath.Dir(p)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if err := fsutil.WriteFileAtomic(p, raw, 0o600); err != nil {
		return err
	}
	syncDir(dir)
	return nil
}

// Holds returns the devices that rely on this copy of the blob, by device ID.
func (s *Store) Holds(hash string) (map[string]Hold, error) {
	if !ValidHash(hash) {
		return nil, ErrNotFound
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.readHoldsLocked(hash)
}

// Held lists the blobs some device relies on.
func (s *Store) Held() []string { return recordHashes(filepath.Join(s.Dir, ".holds")) }

func recordHashes(dir string) []string {
	des, _ := os.ReadDir(dir)
	var out []string
	for _, de := range des {
		if h, ok := strings.CutSuffix(de.Name(), ".json"); ok && ValidHash(h) {
			out = append(out, h)
		}
	}
	return out
}

// Verify reads the complete blob from disk and checks its SHA-256 against its name. The
// result names the exact file that was read, for Hold. progress, if set, is told the bytes read
// so far and stops the read by returning an error. It returns ErrNotFound when the blob is not here whole, and a *BadHashError when the
// bytes on disk are not the blob's (a failing disk): they stay where they are.
func (s *Store) Verify(hash string, progress func(int64) error) (os.FileInfo, error) {
	f, err := s.Open(hash)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	// Bytes that only reached the page cache are not a copy yet (an uploaded blob is not synced
	// when it is stored), and reading them from there proves nothing about the disk.
	if err := f.Sync(); err != nil {
		return nil, err
	}
	dropCache(f)
	h := sha256.New()
	buf := make([]byte, 1<<20)
	var n int64
	for {
		k, err := f.Read(buf)
		h.Write(buf[:k])
		n += int64(k)
		if progress != nil && k > 0 {
			if err := progress(n); err != nil {
				return nil, err
			}
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
	}
	if hex.EncodeToString(h.Sum(nil)) != hash {
		return nil, &BadHashError{Hash: hash}
	}
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if st.Size() != n {
		return nil, ErrChanged
	}
	syncDir(s.Dir)
	return st, nil
}

// RemoveDamaged deletes a stored file that Verify found not to be the blob, so it can be
// fetched again. Holds stay: the promise is about the content, which is no longer here.
func (s *Store) RemoveDamaged(hash string) error {
	if !ValidHash(hash) {
		return ErrNotFound
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := os.Remove(filepath.Join(s.Dir, hash)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// Hold records that device relies on this copy, under the request id. checked is what Verify
// returned: if the file there now is not that one, nothing is recorded (ErrChanged,
// ErrNotFound). The hold is on disk when Hold returns.
func (s *Store) Hold(hash, device, id string, checked os.FileInfo) error {
	if !ValidHash(hash) || device == "" || id == "" {
		return errors.New("blob: a hold needs a blob, a device and an id")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	st, err := os.Lstat(filepath.Join(s.Dir, hash))
	if errors.Is(err, os.ErrNotExist) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if !os.SameFile(st, checked) || st.Size() != checked.Size() || !st.ModTime().Equal(checked.ModTime()) {
		return ErrChanged
	}
	m, err := s.readHoldsLocked(hash)
	if err != nil {
		return err
	}
	if m == nil {
		m = map[string]Hold{}
	}
	if m[device].ID == id {
		return nil
	}
	m[device] = Hold{ID: id, Since: time.Now().UTC().Truncate(time.Second)}
	return s.writeHoldsLocked(hash, m)
}

// Unhold drops device's hold made by the request id. A hold made by another request stays.
func (s *Store) Unhold(hash, device, id string) error {
	if !ValidHash(hash) {
		return ErrNotFound
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	m, err := s.readHoldsLocked(hash)
	if err != nil {
		return err
	}
	if h, ok := m[device]; !ok || h.ID != id {
		return nil
	}
	delete(m, device)
	return s.writeHoldsLocked(hash, m)
}

// DropHolds forgets every hold on the blob: its content was deleted for good everywhere.
func (s *Store) DropHolds(hash string) error {
	if !ValidHash(hash) {
		return ErrNotFound
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.writeHoldsLocked(hash, nil)
}

// Evict deletes this device's copy of a blob that another device of mine holds, and returns
// the bytes freed. It refuses (ErrHeld) while a device for which counts returns true relies on
// this copy (counts nil: every device counts). Callers have the other device's confirmation;
// Evict only makes sure nobody needs this copy in turn. A blob that is not here frees 0.
func (s *Store) Evict(hash string, counts func(device string) bool) (int64, error) {
	if !ValidHash(hash) {
		return 0, ErrNotFound
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	m, err := s.readHoldsLocked(hash)
	if err != nil {
		return 0, err
	}
	for d := range m {
		if counts == nil || counts(d) {
			return 0, ErrHeld
		}
	}
	p := filepath.Join(s.Dir, hash)
	st, err := os.Lstat(p)
	if errors.Is(err, os.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	if err := os.Remove(p); err != nil {
		return 0, err
	}
	return st.Size(), nil
}

// HoldRef names one hold on another device.
type HoldRef struct {
	Device string `json:"device"`
	ID     string `json:"id"`
}

// Offload is this device's record of a blob it handed to another device.
type Offload struct {
	// Device holds the blob for this one under the request ID ("" once the blob was brought
	// back and only releases are left).
	Device string `json:"device,omitempty"`
	ID     string `json:"id,omitempty"`
	// Confirmed is when Device last read the bytes back and confirmed them; zero while the
	// answer is still awaited, and then nothing was deleted on its account.
	Confirmed time.Time `json:"confirmed,omitzero"`
	Size      int64     `json:"size"`
	// Release lists holds that are no longer needed and that their devices were not told of yet.
	Release []HoldRef `json:"release,omitempty"`
}

// Away reports whether another device confirmed that it keeps the blob for this one.
func (o Offload) Away() bool { return o.Device != "" && !o.Confirmed.IsZero() }

func (o Offload) empty() bool { return o.Device == "" && len(o.Release) == 0 }

// Offloads reads every offload record.
func (s *Store) Offloads() (map[string]Offload, error) {
	dir := filepath.Join(s.Dir, ".offloaded")
	out := map[string]Offload{}
	var errs []error
	for _, h := range recordHashes(dir) {
		raw, err := os.ReadFile(filepath.Join(dir, h+".json"))
		if err != nil {
			errs = append(errs, err)
			continue
		}
		var o Offload
		if err := json.Unmarshal(raw, &o); err != nil {
			errs = append(errs, fmt.Errorf("blob: offload record of %s: %w", h, err))
			continue
		}
		out[h] = o
	}
	return out, errors.Join(errs...)
}

// SetOffload writes the blob's offload record durably, or removes it when nothing is left in
// it.
func (s *Store) SetOffload(hash string, o Offload) error {
	if !ValidHash(hash) {
		return ErrNotFound
	}
	p := filepath.Join(s.Dir, ".offloaded", hash+".json")
	if o.empty() {
		if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	return writeRecord(p, o)
}

// HoldingFor counts the blobs each device relies on this one for, and their bytes.
func (s *Store) HoldingFor() (map[string]int, map[string]int64) {
	n, size := map[string]int{}, map[string]int64{}
	for _, h := range s.Held() {
		m, err := s.Holds(h)
		if err != nil || len(m) == 0 {
			continue
		}
		var b int64
		if st, err := os.Stat(filepath.Join(s.Dir, h)); err == nil {
			b = st.Size()
		}
		for _, d := range slices.Sorted(maps.Keys(m)) {
			n[d]++
			size[d] += b
		}
	}
	return n, size
}

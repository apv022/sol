package feeds

import (
	"bufio"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// LegacyEntry is one entry read from a feed directory on disk by ReadFeedDir.
type LegacyEntry struct {
	Device string // the writing device's ID, as recorded
	Seq    uint64
	Time   int64 // unix ms
	Body   []byte
}

// ReadFeedDir reads every chain of one feed directory (<store>/<person>/<app>/<feed>) as this
// device stored it, in time order (then device, then seq). It checks no signature: it is for
// the post-quantum upgrade (design/PQ_IDENTITY.md §Upgrade), which replays this device's own
// earlier, already verified entries under the new identity. A torn tail is ignored, as Open
// does.
func ReadFeedDir(dir string) ([]LegacyEntry, error) {
	ents, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var out []LegacyEntry
	for _, e := range ents {
		if e.IsDir() || !strings.HasSuffix(e.Name(), chainExt) {
			continue
		}
		f, err := os.Open(filepath.Join(dir, e.Name()))
		if err != nil {
			return nil, err
		}
		r := bufio.NewReader(f)
		for {
			w, _, err := readRecord(r)
			if errors.Is(err, io.EOF) || err != nil {
				break // a clean end, or a torn tail
			}
			out = append(out, LegacyEntry{Device: w.Device, Seq: w.Seq, Time: w.Time, Body: w.Body})
		}
		f.Close()
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Time != b.Time {
			return a.Time < b.Time
		}
		if a.Device != b.Device {
			return a.Device < b.Device
		}
		return a.Seq < b.Seq
	})
	return out, nil
}

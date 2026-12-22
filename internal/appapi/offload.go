package appapi

import (
	"encoding/json"
	"net/http"
	"slices"
	"sort"
	"sync"

	"github.com/apv022/sol/internal/blobnet"
	"github.com/apv022/sol/internal/identity"
	"github.com/apv022/sol/sdk/go/sol"
)

// The offload endpoints (API.md §4 "Offloading"), for apps that may write the whole synced
// folder (Files). There is no scope of its own for this: an older Sol skips an app whose manifest
// names a scope it does not know, so going back to one would have left the person without Files.
// The three
// POSTs answer with one JSON update per line as things happen, the last one for every blob
// final; closing the request cancels what is not finished.

// wholeFolder lets an app through whose manifest gives it the whole synced folder with mode
// "write": what these calls do to any blob is less than what it may do anyway.
func wholeFolder(h handler) handler {
	return func(q req, w http.ResponseWriter, r *http.Request) (any, error) {
		if !slices.Contains(q.m.Folders, sol.FolderAccess{Path: "*", Mode: sol.ModeWrite}) {
			return nil, sol.Errorf("forbidden", "only an app that manages the whole synced folder may do this: call the Files actions instead")
		}
		return h(q, w, r)
	}
}

// updates streams what run reports.
func (s *Server) updates(w http.ResponseWriter, run func(report func(blobnet.OffloadUpdate)) error) (any, error) {
	w.Header().Set("Content-Type", "application/x-ndjson")
	rc := http.NewResponseController(w)
	enc := json.NewEncoder(w)
	err := run(func(u blobnet.OffloadUpdate) {
		if enc.Encode(sol.OffloadUpdate(u)) == nil {
			_ = rc.Flush()
		}
	})
	if err != nil { // a bad hash: found before anything ran
		return nil, blobErr(err)
	}
	return nil, done
}

// otherDevice checks that id is one of my other devices.
func (s *Server) otherDevice(id string) error {
	_, me := s.me()
	if id == me {
		return sol.Errorf("bad_request", "that is this device: choose another one")
	}
	b, err := s.n.Keyring.Bundle()
	if err != nil {
		return err
	}
	for _, d := range b.Devices.Devices {
		if identity.ID(d.Ref()) == id {
			return nil
		}
	}
	return sol.Errorf("not_found", "unknown device")
}

func offloadRequest(r *http.Request) (sol.OffloadRequest, error) {
	var b sol.OffloadRequest
	err := decode(r, &b)
	return b, err
}

// offloadBlobs serves POST /v1/blobs/offload.
func (s *Server) offloadBlobs(q req, w http.ResponseWriter, r *http.Request) (any, error) {
	b, err := offloadRequest(r)
	if err != nil {
		return nil, err
	}
	if err := s.otherDevice(b.Device); err != nil {
		return nil, err
	}
	return s.updates(w, func(rep func(blobnet.OffloadUpdate)) error {
		return s.n.Blobnet.Offload(r.Context(), b.Device, b.Hashes, rep)
	})
}

// restoreBlobs serves POST /v1/blobs/restore.
func (s *Server) restoreBlobs(q req, w http.ResponseWriter, r *http.Request) (any, error) {
	b, err := offloadRequest(r)
	if err != nil {
		return nil, err
	}
	return s.updates(w, func(rep func(blobnet.OffloadUpdate)) error {
		return s.n.Blobnet.Restore(r.Context(), b.Hashes, rep)
	})
}

// checkBlobs serves POST /v1/blobs/check.
func (s *Server) checkBlobs(q req, w http.ResponseWriter, r *http.Request) (any, error) {
	b, err := offloadRequest(r)
	if err != nil {
		return nil, err
	}
	if b.Device != "" {
		if err := s.otherDevice(b.Device); err != nil {
			return nil, err
		}
	}
	return s.updates(w, func(rep func(blobnet.OffloadUpdate)) error {
		return s.n.Blobnet.Check(r.Context(), b.Device, b.Hashes, rep)
	})
}

// offloadTargets serves GET /v1/offload/targets: my other devices, anchors first, each asked now.
func (s *Server) offloadTargets(q req, w http.ResponseWriter, r *http.Request) (any, error) {
	out := []sol.OffloadDevice{}
	b, err := s.n.Keyring.Bundle()
	if err != nil {
		return out, nil
	}
	mine := s.n.Keyring.DevicePublic()
	for _, d := range b.Devices.Devices {
		if !d.Ref().Equal(mine) {
			out = append(out, sol.OffloadDevice{ID: identity.ID(d.Ref()), Name: d.Name, Anchor: d.Anchor()})
		}
	}
	var wg sync.WaitGroup
	for i := range out {
		wg.Go(func() {
			info := s.n.Blobnet.AskHolder(r.Context(), out[i].ID)
			o := &out[i]
			o.OK, o.Free, o.Reason, o.Message = info.OK, info.Free, info.Reason, info.Message
			o.Online = info.Reason != blobnet.ReasonOffline
		})
	}
	wg.Wait()
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Anchor != out[j].Anchor {
			return out[i].Anchor
		}
		return out[i].Name < out[j].Name
	})
	return out, nil
}

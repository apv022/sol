package sol

import (
	"context"
	"encoding/json"
	"fmt"
)

// Offloading (API.md §4 "Offloading"): freeing this device's copy of something once another of
// my devices confirmed that it keeps it. There are two levels.
//
// An app that works with files in the synced folder (a music player, a photo app) uses the
// functions at the end of this file (OffloadFiles, BringBackFiles, OffloadStatus,
// CancelOffload, OffloadDevices). They call the Files app, which knows the folder, runs the work
// in the background and survives restarts.
//
// The blob level (API.OffloadBlobs and friends) is what Files itself is built on. It needs the
// scope "blobs" and the whole synced folder with mode "write".

// States of an OffloadUpdate and of a FileOffload.
const (
	OffloadWaiting   = "waiting"   // not started yet
	OffloadCopying   = "copying"   // the other device is fetching it; Have of Size arrived
	OffloadChecking  = "checking"  // the other device is reading it back; Have of Size read
	OffloadDone      = "offloaded" // confirmed there and freed here: online only now
	OffloadConfirmed = "confirmed" // a check found the right bytes there
	OffloadRestored  = "restored"  // back on this device
	OffloadKept      = "kept"      // still on this device; Reason says why
)

// Why something was kept on this device (OffloadUpdate.Reason, FileOffload.Reason). Message says
// the same in words for a person.
const (
	OffloadOffline    = "offline"     // the other device is not connected
	OffloadFull       = "full"        // not enough free space
	OffloadOldVersion = "old_version" // the other device's Sol is too old to confirm
	OffloadRefused    = "refused"     // that device does not keep files for others (a phone)
	OffloadStalled    = "stalled"     // it stopped making progress
	OffloadDamaged    = "damaged"     // what it read back was not the same bytes
	OffloadMissing    = "missing"     // no connected device has it
	OffloadReliedOn   = "relied_on"   // another of my devices relies on this device's copy
	OffloadCrossing   = "crossing"    // the other device is offloading the same thing to this one
	OffloadChanged    = "changed"     // the file changed since it was asked for (Files only)
	OffloadCancelled  = "cancelled"   // it was cancelled first
	OffloadFailed     = "failed"      // anything else
)

// OffloadRequest names blobs and one of my other devices.
type OffloadRequest struct {
	Device string   `json:"device,omitempty"`
	Hashes []string `json:"hashes"`
}

// OffloadUpdate is progress on one blob, or its result (Final).
type OffloadUpdate struct {
	Hash    string `json:"hash"`
	State   string `json:"state"`
	Have    int64  `json:"have,omitempty"`
	Size    int64  `json:"size,omitempty"`
	Freed   int64  `json:"freed,omitempty"`
	Reason  string `json:"reason,omitempty"`
	Message string `json:"message,omitempty"`
}

// Final reports whether the update is a result rather than progress.
func (u OffloadUpdate) Final() bool {
	return u.State != OffloadWaiting && u.State != OffloadCopying && u.State != OffloadChecking
}

// OffloadDevice is one of my other devices as a place to offload to.
type OffloadDevice struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Anchor bool   `json:"anchor"`
	Online bool   `json:"online"`
	// OK is true when it can take files now; otherwise Reason and Message say why not.
	OK      bool   `json:"ok"`
	Free    int64  `json:"free,omitempty"` // bytes it could take
	Reason  string `json:"reason,omitempty"`
	Message string `json:"message,omitempty"`
}

// ApprovalNeeded is the error of a call that waits for the person's approval in Sol's Inbox. An
// app gets it from the functions below when its manifest does not give it the folder with mode
// "write" (API.md §6 "Actions inside a folder the app was given").
type ApprovalNeeded struct {
	// ID is the inbox item; an "inbox" event reports its answer.
	ID     string
	Action string
}

// Error implements error.
func (e *ApprovalNeeded) Error() string {
	return "sol: " + e.Action + " waits for approval (inbox item " + e.ID + ")"
}

// FileOffload is one file of an offload.
type FileOffload struct {
	Path    string `json:"path"`
	Blob    string `json:"blob"`
	Size    int64  `json:"size"`
	State   string `json:"state"`
	Have    int64  `json:"have,omitempty"`
	Reason  string `json:"reason,omitempty"`
	Message string `json:"message,omitempty"`
}

// Kinds and states of an OffloadJob.
const (
	JobOffload   = "offload"
	JobBringBack = "bring_back"

	JobRunning   = "running"
	JobPaused    = "paused" // a device is away; the job goes on by itself when it is back
	JobDone      = "done"
	JobCancelled = "cancelled"
)

// OffloadJob is one OffloadFiles or BringBackFiles call, as far as it is.
type OffloadJob struct {
	ID         string `json:"id"`
	Kind       string `json:"kind"`
	Device     string `json:"device,omitempty"`
	DeviceName string `json:"device_name,omitempty"`
	State      string `json:"state"`
	// Rev grows with every change of the job: pass it to OffloadStatus to wait for the next one.
	Rev uint64 `json:"rev"`
	// Files is how many files the job covers, Done how many are finished as asked, Kept how
	// many are finished but were left where they were (each is in Items with its Reason).
	Files int `json:"files"`
	Done  int `json:"done"`
	Kept  int `json:"kept"`
	// Bytes is the size of all files, DoneBytes of the finished ones, Freed what was freed on
	// this device's disk (Sol keeps a second copy of synced files, so it can be more).
	Bytes     int64 `json:"bytes"`
	DoneBytes int64 `json:"done_bytes"`
	Freed     int64 `json:"freed"`
	// Items holds the files being worked on now and those that were kept; every file when
	// asked for.
	Items []FileOffload `json:"items"`
	// Message says in words why a paused job waits.
	Message string `json:"message,omitempty"`
}

// Finished reports whether nothing more will happen to the job.
func (j OffloadJob) Finished() bool { return j.State == JobDone || j.State == JobCancelled }

// filesCall runs a Files action and decodes its output.
func filesCall(ctx context.Context, api API, action string, args, out any) error {
	raw, err := json.Marshal(args)
	if err != nil {
		return err
	}
	res, err := api.CallAction(ctx, ActionCall{Action: action, Args: raw})
	if err != nil {
		return err
	}
	if res.Approval != "" {
		return &ApprovalNeeded{ID: res.Approval, Action: action}
	}
	if err := json.Unmarshal(res.Output, out); err != nil {
		return fmt.Errorf("sol: %s: %w", action, err)
	}
	return nil
}

// OffloadDevices lists my other devices as places to offload to, my anchor first, each asked
// just now whether it can take files.
func OffloadDevices(ctx context.Context, api API) ([]OffloadDevice, error) {
	var out struct {
		Devices []OffloadDevice `json:"devices"`
	}
	err := filesCall(ctx, api, "files.offload_devices", struct{}{}, &out)
	return out.Devices, err
}

// OffloadFiles makes files online only on this device: files and folders by their path in the
// synced folder ("Ares/Music/Artist/Album"). device (an ID; "" means my anchor) first gets each
// file, reads it back from its own disk and promises to keep it; only then does the copy here
// go. A file that cannot be confirmed, or that changed meanwhile, stays. The files stay listed
// everywhere and open and stream from the other device.
//
// It returns at once with the job; the work goes on in the background, across restarts too.
// Follow it with OffloadStatus.
func OffloadFiles(ctx context.Context, api API, device string, paths ...string) (OffloadJob, error) {
	var j OffloadJob
	args := map[string]any{"paths": paths}
	if device != "" {
		args["device"] = device
	}
	err := filesCall(ctx, api, "files.offload", args, &j)
	return j, err
}

// BringBackFiles puts files back on this device ("Download"): it fetches them, checks them and
// then tells the device that kept them that it need not any more. Like OffloadFiles it returns
// the job at once.
func BringBackFiles(ctx context.Context, api API, paths ...string) (OffloadJob, error) {
	var j OffloadJob
	err := filesCall(ctx, api, "files.bring_back", map[string]any{"paths": paths}, &j)
	return j, err
}

// OffloadStatus returns a job. With after set to the Rev of the last answer it returns when
// something changed since (or after about 25 seconds with nothing new), so following a job
// needs no timer. It returns ErrNotFound for a job that finished long ago.
func OffloadStatus(ctx context.Context, api API, id string, after uint64) (OffloadJob, error) {
	var j OffloadJob
	err := filesCall(ctx, api, "files.offload_status", map[string]any{"id": id, "after": after}, &j)
	return j, err
}

// CancelOffload stops offloading and bringing back what is not finished yet at or under the
// paths. What is finished stays as it is.
func CancelOffload(ctx context.Context, api API, paths ...string) error {
	var out struct{}
	return filesCall(ctx, api, "files.offload_cancel", map[string]any{"paths": paths}, &out)
}

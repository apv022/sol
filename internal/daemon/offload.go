package daemon

import (
	"path/filepath"

	"github.com/apv022/sol/internal/identity"
)

// refuseHolds is why this device keeps no files for my other devices ("" when it does). A
// phone does not: Android deletes an app's storage with the app, and phones come and go.
func refuseHolds() string {
	if isAndroid() || AndroidShell() {
		return "a phone does not keep files for other devices"
	}
	return ""
}

// blobSpace returns the bytes free where the blobs are.
func (d *Daemon) blobSpace() (int64, bool) {
	free, _, ok := diskSpace(filepath.Join(d.dir, "blobs"))
	return int64(free), ok
}

// isMyDevice reports whether id is on my device list now. When the list cannot be read the
// answer is yes: a promise to a device is kept rather than forgotten.
func (d *Daemon) isMyDevice(id string) bool {
	b, err := d.Keyring.Bundle()
	if err != nil {
		return true
	}
	for _, dev := range b.Devices.Devices {
		if identity.ID(dev.Ref()) == id {
			return true
		}
	}
	return false
}

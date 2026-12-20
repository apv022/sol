package daemon

import (
	"encoding/hex"
	"encoding/json"
	"net/netip"
	"os"
	"path/filepath"
	"strings"

	"github.com/apv022/sol/internal/feeds"
	"github.com/apv022/sol/internal/fsutil"
)

// A short name is a browser origin. Persist the first binding on this
// installation, including tombstones for ambiguous names. A rename or removal
// never gives another device that origin. The signed long name always works.
func bindAliases(dir string, names map[string]netip.Addr) {
	path := filepath.Join(dir, "solnet-aliases.json")
	owners := map[string]string{}
	data, err := os.ReadFile(path)
	if err == nil {
		if json.Unmarshal(data, &owners) != nil || owners == nil {
			return
		}
	} else if !os.IsNotExist(err) {
		return
	}
	candidates := map[string]netip.Addr{}
	for full, addr := range names {
		short := shortHost(full)
		if short == "" {
			continue
		}
		if _, ok := candidates[short]; ok {
			candidates[short] = netip.Addr{}
		} else {
			candidates[short] = addr
		}
	}
	changed := false
	for host, addr := range candidates {
		if _, ok := owners[host]; !ok {
			owners[host] = addr.String()
			changed = true
		}
	}
	if changed {
		b, _ := json.Marshal(owners)
		if fsutil.WriteFileAtomic(path, b, 0600) != nil {
			return
		}
	}
	for host, addr := range candidates {
		if addr.IsValid() && owners[host] == addr.String() {
			names[host] = addr
		}
	}
}

func shortHost(full string) string {
	label, _, ok := strings.Cut(strings.TrimSuffix(full, ".sol"), ".")
	if ok || len(label) <= 17 {
		return ""
	}
	slug := label[:len(label)-17]
	// Reserve the stable host namespace, including names of future devices.
	if len(slug) > 16 && slug[len(slug)-17] == '-' && strings.Trim(slug[len(slug)-16:], "abcdef0123456789") == "" {
		return ""
	}
	if strings.HasPrefix(slug, "xn--") || slug+".sol" == solnetHomeHost {
		return ""
	}
	return slug + ".sol"
}

// siteOwner binds an origin to the entire registration, even across restarts.
// A zero port identifies a paired app in a distinct DNS namespace.
type siteOwner struct {
	Device string
	Name   string
	Port   int
}

func (d *Daemon) reserveSite(host string, owner siteOwner) bool {
	d.siteMu.Lock()
	defer d.siteMu.Unlock()
	file := filepath.Join(d.dir, "solnet-sites.json")
	owners := map[string]siteOwner{}
	data, err := os.ReadFile(file)
	if err == nil {
		if json.Unmarshal(data, &owners) != nil || owners == nil {
			return false
		}
	} else if !os.IsNotExist(err) {
		return false
	}
	if old, ok := owners[host]; ok {
		return owner == old
	}
	if len(owners) >= 4096 {
		return false
	}
	owners[host] = owner
	data, err = json.Marshal(owners)
	return err == nil && fsutil.WriteFileAtomic(file, data, 0600) == nil
}

func (sn *solnetNet) appAlias(host string) (string, string, bool) {
	app, device, ok := strings.Cut(host, ".apps.")
	if !ok || !feeds.ValidApp(app) || !sn.web.covers(host) {
		return "", "", false
	}
	return sn.serviceAlias(app + "." + device)
}

// siteURL derives the destination locally. Never use a peer-supplied URL.
// A retired or conflicting name can fall back to the signed long device name.
func (sn *solnetNet) siteURL(owner siteOwner) string {
	if sn.web == nil || !sn.stack.HostAttached() || !serviceNameRe.MatchString(owner.Name) || strings.HasPrefix(owner.Name, "xn--") {
		return ""
	}
	sn.mu.Lock()
	ready := sn.sys.resolver == "systemd-resolved"
	sn.mu.Unlock()
	if !ready {
		return ""
	}
	addr, ok := sn.addrOf(owner.Device)
	if !ok {
		return ""
	}
	suffix := addr.As16()
	var short, long string
	for name, a := range *sn.names.Load() {
		if a != addr {
			continue
		}
		if strings.HasSuffix(name, "-"+hex.EncodeToString(suffix[8:])+".sol") {
			long = name
		} else {
			short = name
		}
	}
	for _, device := range []string{short, long} {
		if device == "" {
			continue
		}
		host := owner.Name + "." + device
		if owner.Port == 0 {
			host = owner.Name + ".apps." + device
		}
		if sn.web.covers(host) && sn.d.reserveSite(host, owner) {
			return "https://" + host
		}
	}
	return ""
}

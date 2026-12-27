// Package daemon assembles one Sol device: the keyring, the transports, the session manager,
// feeds with replication, blobs with their network service, pairing, the app API and the app
// host, over one data directory. `sol run` is Start, then waiting for a signal, then Close.
//
// Data directory layout (Init creates it; every directory 0700, every secret 0600, every file
// that matters replaced atomically):
//
//	<dir>/config.json      transports, UI address, synced folder (Config)
//	<dir>/keys/            the keyring (internal/identity: identity.key, 0600)
//	<dir>/feeds/           the feed store (internal/feeds)
//	<dir>/blobs/           the blob store (internal/blob)
//	<dir>/peers.json       the newest identity bundle of every device I held a session with,
//	                       so sessions come back after a restart (0600)
//	<dir>/inbox.json       the app inbox (internal/appapi, 0600)
//	<dir>/agents.json      the agent keys this device issued (agents.go, 0600)
//	<dir>/agents/          agent key files sol agent new writes by default (0700, files 0600)
//	<dir>/browser-sessions.json  browser logins to the Sol app, token hashes only (0600)
//	<dir>/services.json    local ports I share (port sharing, 0600)
//	<dir>/tunnels.json     contacts' services I opened on local ports (0600)
//	<dir>/petnames.json    the local names I gave contacts (0600)
//	<dir>/admin.token      the CLI's secret for the admin API, new on every start (0600)
//	<dir>/api.url          where the app API listens, in SOL_API form
//	<dir>/ui.url           the Sol app (the UI root)
//	<dir>/apps/<id>/       installed apps (internal/apphost)
//	<dir>/appdata/<id>/    each app's SOL_APP_DATA
//	<dir>/run/             api.sock and the apps' sockets; a short temporary directory instead
//	                       when <dir> is too deep for a unix socket path
//	<dir>/tor/, wg.key     transport state
//	<dir>/channels/        app channels: hosted channels, artifacts, installed apps' pins
//	                       (channels.go); <dir>/channel-keys/ holds channel keys (0600)
//
// Invariants:
//   - A first run creates the identity (Init); Start never does, so a typo in --dir cannot
//     silently create a second person.
//   - Apps start only once this device belongs to a person (after Init, or after a join).
//   - Close stops everything Start started, in reverse order, and waits for it.
//   - Nothing here logs keys, tokens, pairing secrets or bodies.
package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/apv022/sol/internal/appapi"
	"github.com/apv022/sol/internal/apphost"
	"github.com/apv022/sol/internal/blob"
	"github.com/apv022/sol/internal/blobnet"
	"github.com/apv022/sol/internal/feeds"
	"github.com/apv022/sol/internal/fsutil"
	"github.com/apv022/sol/internal/identity"
	"github.com/apv022/sol/internal/nearby"
	"github.com/apv022/sol/internal/pairing"
	"github.com/apv022/sol/internal/replicate"
	solruntime "github.com/apv022/sol/internal/runtime"
	"github.com/apv022/sol/internal/session"
	"github.com/apv022/sol/internal/transport"
	"github.com/apv022/sol/sdk/go/sol"
)

// TransportConfig enables one transport.
type TransportConfig struct {
	// Name is "clearnet", "direct", "wg" or "tor".
	Name string `json:"name"`
	// Listen is the local address (clearnet, direct, wg), e.g. "0.0.0.0:7700".
	Listen string `json:"listen,omitempty"`
	// Advertise lists the addresses peers should use ("" means detect).
	Advertise []string `json:"advertise,omitempty"`
	// STUN servers (wg).
	STUN []string `json:"stun,omitempty"`
}

// Config is the persisted configuration (config.json).
type Config struct {
	Transports []TransportConfig `json:"transports"`
	// UI is the Sol app's and app UIs' listen address, e.g. "127.0.0.1:7777".
	UI string `json:"ui"`
	// Files is the synced folder (SOL_FILES).
	Files string `json:"files"`
	// FilesMode is this computer's join choice. Empty preserves legacy defaults.
	FilesMode string `json:"files_mode,omitempty"`
	// Initial Home artwork is device-local. Older installations omit this and keep Dusk.
	WallpaperDefault string `json:"wallpaper_default,omitempty"`
	// DeviceName is the name a device made with --join gives itself when it joins (the join
	// request carries it, PROTOCOL.md "Settled in C3"). Unused once the device belongs to a
	// person: the device list holds its name.
	DeviceName string `json:"device_name,omitempty"`
	// TorBin is a tor the platform provides (`sol init --tor-bin`), run without a checksum
	// check; SOL_TOR_BIN overrides it (internal/runtime, provider "platform").
	TorBin string `json:"tor_bin,omitempty"`
	// Nearby: false turns LAN discovery off (design/PROTOCOL.md §Nearby); absent means on.
	Nearby *bool `json:"nearby,omitempty"`
	// WifiDirect: true lets the Android shell form Wi-Fi Direct groups with nearby kept
	// devices (design/PROTOCOL.md §Nearby "Wi-Fi Direct"); absent means off.
	WifiDirect *bool `json:"wifi_direct,omitempty"`
	// BLE: true lets the Android shell advertise, scan and link over Bluetooth LE with nearby
	// kept devices (design/PROTOCOL.md §Nearby "Bluetooth LE"); absent means off.
	BLE *bool `json:"ble,omitempty"`
	// Solnet enables this device's personal Solnet (the directory and user-mode routing).
	Solnet bool `json:"solnet,omitempty"`
	// SolnetProxy is the 127.0.0.1 port of the Solnet SOCKS5 proxy; 0 means off.
	SolnetProxy int `json:"solnet_proxy,omitempty"`
	// SolnetSystem opts in to Solnet system mode: a real interface for my /48 and the .sol
	// resolver (solnet_sys.go), beside user mode. It needs the OS's permission once.
	SolnetSystem bool `json:"solnet_system,omitempty"`
}

// InitOptions are the choices of a first run.
type InitOptions struct {
	// Name and Device name the new person and this device. With Join, Name is ignored and
	// Device is the name the device asks for when it joins.
	Name, Device string
	// Join creates only a device key, for a device that will join an existing person
	// (sol pair <join link>).
	Join   bool
	Config Config
	// Builtins are installed as apps.
	Builtins map[string]apphost.Builtin
}

// Errors.
var (
	ErrExists = errors.New("daemon: this directory already holds a Sol identity")
	ErrNoInit = errors.New("daemon: no Sol identity here; run sol init first")
)

func keysDir(dir string) string { return filepath.Join(dir, "keys") }

// Init creates a data directory: the identity (a new person, or with Join a bare device key),
// config.json and the builtin apps.
func Init(dir string, o InitOptions) error {
	if Initialised(dir) { // an Ed25519-era identity counts: Start upgrades it, Init must not touch it
		return ErrExists
	}
	if mode := o.Config.FilesMode; mode != "" && (!o.Join || (mode != "keep" && mode != "open")) {
		return errors.New("choose keep or open for Files when joining")
	}
	if o.Join && o.Config.DeviceName == "" {
		o.Config.DeviceName = o.Device
	}
	o.Config.WallpaperDefault = "solstice"
	if err := prepareDir(dir, &o.Config, o.Builtins); err != nil {
		return err
	}
	now := time.Now()
	var err error
	if o.Join {
		_, err = identity.NewDevice(keysDir(dir), now)
	} else {
		if o.Name == "" || o.Device == "" {
			return errors.New("daemon: a name and a device name are required")
		}
		_, err = identity.Create(keysDir(dir), o.Name, o.Device, now)
	}
	return err
}

// prepareDir creates a data directory's config.json (filling in defaults) and installs the
// builtin apps' manifests.
func prepareDir(dir string, cfg *Config, builtins map[string]apphost.Builtin) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if cfg.UI == "" {
		cfg.UI = "127.0.0.1:7777"
	}
	if cfg.Files == "" {
		cfg.Files = defaultFiles(os.Getenv)
	}
	if len(cfg.Transports) == 0 {
		cfg.Transports = DefaultTransports()
	}
	if err := writeConfig(dir, *cfg); err != nil {
		return err
	}
	return syncBuiltins(dir, builtins)
}

// syncBuiltins brings the builtin apps' manifests in <dir>/apps up to this binary's: a builtin
// new in this version is added (unless the person removed it before: apphost.RemovedMarker), and
// an installed builtin's app.json is replaced when it changed (new actions, scopes), so an
// upgrade needs no re-init. Apps that aren't builtins are never touched.
func syncBuiltins(dir string, builtins map[string]apphost.Builtin) error {
	if err := retireBuiltins(dir, builtins); err != nil {
		return err
	}
	for name, bi := range builtins {
		m, err := sol.ParseManifest(bi.Manifest)
		if err != nil {
			return fmt.Errorf("daemon: builtin %s: %w", name, err)
		}
		ad := filepath.Join(dir, "apps", m.ID)
		cur, err := os.ReadFile(filepath.Join(ad, "app.json"))
		switch {
		case err == nil:
			if old, perr := sol.ParseManifest(cur); perr != nil || old.Exec != "builtin:"+name || bytes.Equal(cur, bi.Manifest) {
				continue // not ours (someone installed their own app under that id), or current
			}
		case !errors.Is(err, fs.ErrNotExist):
			return err
		default:
			if _, err := os.Stat(apphost.RemovedMarker(filepath.Join(dir, "apps"), m.ID)); err == nil {
				continue // removed by the person: stays removed
			}
		}
		if err := os.MkdirAll(ad, 0o700); err != nil {
			return err
		}
		if err := fsutil.WriteFileAtomic(filepath.Join(ad, "app.json"), bi.Manifest, 0o600); err != nil {
			return err
		}
	}
	return nil
}

// retiredBuiltins were bundled once and now ship on their own (Raygent from beta 8).
var retiredBuiltins = []string{"raygent"}

// retireBuiltins removes the registration (apps/<id>/app.json naming "builtin:<id>") of a
// builtin this binary no longer has, so the separately installed app can register under its id
// without a stale entry. Its data (appdata/<id>: chats, settings) is never touched: the
// separately installed app on this device finds it there. The person's own app under that id,
// or one already re-registered, is left alone.
func retireBuiltins(dir string, builtins map[string]apphost.Builtin) error {
	for _, id := range retiredBuiltins {
		if _, still := builtins[id]; still {
			continue
		}
		ad := filepath.Join(dir, "apps", id)
		cur, err := os.ReadFile(filepath.Join(ad, "app.json"))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		if m, perr := sol.ParseManifest(cur); perr != nil || m.Exec != "builtin:"+id {
			continue
		}
		if err := os.RemoveAll(ad); err != nil {
			return err
		}
	}
	return nil
}

// writeConfig replaces config.json (0600, atomically).
func writeConfig(dir string, cfg Config) error {
	b, _ := json.MarshalIndent(cfg, "", "  ")
	return fsutil.WriteFileAtomic(filepath.Join(dir, "config.json"), b, 0o600)
}

// freePort returns a TCP port free right now, so a default config gets a stable port.
func freePort() int {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 7700
	}
	defer ln.Close()
	return ln.Addr().(*net.TCPAddr).Port
}

// LoadConfig reads config.json.
func LoadConfig(dir string) (Config, error) {
	var c Config
	b, err := os.ReadFile(filepath.Join(dir, "config.json"))
	if errors.Is(err, os.ErrNotExist) {
		return c, ErrNoInit
	}
	if err != nil {
		return c, err
	}
	if err := json.Unmarshal(b, &c); err != nil {
		return c, fmt.Errorf("daemon: config.json: %w", err)
	}
	return c, nil
}

// Options are the run-time choices of Start that are not persisted.
type Options struct {
	Dir      string
	Builtins map[string]apphost.Builtin
	// InProcessApps runs builtins as goroutines (tests) instead of `sol app run` children.
	InProcessApps bool
	// Exe is the sol binary for builtin children ("" means this executable).
	Exe string
	// APIOverTCP serves the app API on 127.0.0.1 instead of a unix socket (always on Windows).
	APIOverTCP bool
	Log        *slog.Logger
	// SameUser decides browser auto-login (see peercred.go); nil means the OS lookup. Tests inject.
	SameUser SameUserFunc
	// Notifier posts desktop notifications for new Inbox items (nil: the OS's own, notify.go).
	// Tests inject a fake.
	Notifier Notifier
	// TorProvider runs the tor program for the "tor" transport (nil: the bundled or system
	// tor). Tests inject a fake tor.
	TorProvider solruntime.Provider
	// WrapTransport, if set, wraps every configured transport (tests: taking a device off the
	// network while its daemon keeps running).
	WrapTransport func(transport.Transport) transport.Transport
	// OnApps, if set, is told the apps that have a UI (with their icons) once at start and
	// whenever that set changes, so `sol run` can keep the app-menu entries in step
	// (internal/autostart). Tests leave it nil: they must never touch the real desktop.
	OnApps func([]apphost.MenuApp)
	// MirrorClient fetches app artifacts from channel mirrors over HTTPS (nil: a default
	// client). Tests inject one that trusts their TLS server.
	MirrorClient *http.Client
	// NearbyNet, if set, carries nearby beacons instead of UDP multicast (tests: an in-memory
	// nearby.Bus, on which loopback sources count as the LAN).
	NearbyNet nearby.Network
}

// Daemon is one running device.
type Daemon struct {
	historyMu       sync.Mutex // serialize reviewed checkpoints
	exit            exitState
	vpn             vpnState                // the Android shell's VPN: what the node wants and holds (solnet_vpn.go)
	onApps          func([]apphost.MenuApp) // Options.OnApps
	menuMu          sync.Mutex
	menuKey         string // the last app set OnApps was given
	dir             string
	hostedJobs      hostedJobs
	iconMisses      sync.Map // saved icon file -> when its host last had none to give (app_icons.go)
	pairedAppGrants sync.Map // device ID -> one host-local, exact release approval
	cfg             Config
	opt             Options
	notes           notifyBook // inbox items already notified (notify.go)
	log             *slog.Logger
	ctx             context.Context
	cancel          context.CancelFunc

	shutdown     chan struct{} // closed by POST /admin/v1/shutdown (sol stop)
	resetToken   string        // set by POST /admin/v1/reset; guarded by mu
	shutdownOnce sync.Once
	installReply <-chan struct{} // guarded by mu, set before launching the self-update worker

	Keyring  *identity.Keyring
	Cache    *identity.Cache
	Store    *feeds.Store
	Contacts *feeds.Contacts
	Shares   *feeds.Shares
	Pins     *feeds.Pins
	Refs     *feeds.BlobRefs
	Blobs    *blob.Store
	Blobnet  *blobnet.Service
	Rep      *replicate.Replicator
	Sessions *session.Manager
	API      *appapi.Server
	Host     *apphost.Host

	trMu       sync.Mutex            // guards transports and cfg.Transports
	transports []transport.Transport // the running transports (transportsNow)
	nodeLn     net.Listener          // where the direct transports forward sessions
	anonLn     net.Listener          // where Tor and I2P forward them (anonymous contacts)
	apiSrv     *http.Server
	ext        extAPI // the app API on loopback TCP for external apps (external.go)
	uiSrv      *http.Server
	apiURL     string
	uiPort     atomic.Int32 // set by startUI, read by sessions that may already be up
	runDir     string
	tmpRun     bool
	peers      *peerBook
	agents     *agents
	events     *adminEvents
	browser    *browserAuth
	pets       *petnames
	ports      *portShare
	gateway    gatewayState
	console    consoleState
	proxyPort  atomic.Int64    // the Solnet proxy's configured port on loopback, 0 when off
	onions     *publicOnions   // public onion services (onions.go)
	chans      *chanState      // app channels: hosting, following, installing (channels.go)
	near       *nearby.Service // LAN discovery (nearby.go)
	wd         wifiDirect      // the Android shell's Wi-Fi Direct (nearby.go)
	bt         bleShell        // the Android shell's Bluetooth LE (nearby_ble.go)
	admin      http.Handler
	wg         sync.WaitGroup // background goroutines (the theme watcher, the folder measurement)
	folder     folderSize     // cached size of the synced folder (foldersize.go)

	mu         sync.Mutex
	online     map[string]int       // person ID -> live sessions
	since      map[string]time.Time // device ID -> when its live session came up
	lastSeen   map[string]time.Time // device or person ID -> when its last session ended (persisted: lastseen.json)
	seenMu     sync.Mutex           // orders last-seen updates, writes and final flush
	seenDirty  bool                 // unsaved changes (seenMu)
	seenClosed bool                 // final flush completed (seenMu)
	settle     *time.Timer          // the second endpoint check after a network change

	netMu sync.Mutex // serializes refreshEndpoints with itself and Close

	privMu sync.Mutex      // serializes privacyChanged
	known  map[string]bool // contacts at the last privacy check
	anon   map[string]bool // of those, the anonymous ones
	shown  map[string]bool // of those, the ones I show my devices to

	tokens     *pairing.Tokens
	accessKick chan struct{} // wakes watchAccess (toraccess.go)
	accessMu   sync.Mutex    // serializes refreshAccess
	lastAccess string        // the client-auth set last published, joined

	siteMu   sync.Mutex    // serializes persistent browser origin reservations
	snMu     sync.Mutex    // guards sn and snErr; serializes solnetApply
	sn       *solnetNet    // the running Solnet (nil: off)
	snErr    string        // why Solnet did not start
	snKick   chan struct{} // wakes watchSolnet (my identity changed)
	snRouter SolnetRouter  // installs the system-mode interface (nil: the OS's, on first use)
}

// appsRef lets the API server reach the host, which is built after it (and after the first
// request may have come in).
type appsRef struct{ h atomic.Pointer[apphost.Host] }

// App implements appapi.Apps.
func (a *appsRef) App(id string) (appapi.App, bool) {
	h := a.h.Load()
	if h == nil {
		return appapi.App{}, false
	}
	return h.App(id)
}

// List implements appapi.Apps.
func (a *appsRef) List() []appapi.App {
	h := a.h.Load()
	if h == nil {
		return nil
	}
	return h.List()
}

// Start brings a device up from its data directory.
func Start(o Options) (_ *Daemon, err error) {
	cfg, err := LoadConfig(o.Dir)
	if err != nil {
		return nil, err
	}
	if o.Log == nil {
		o.Log = slog.Default()
	}
	kr, err := identity.Open(keysDir(o.Dir))
	if errors.Is(err, identity.ErrOldKeyring) {
		// An Ed25519-era identity: upgrade the directory in place (upgrade.go), but never
		// under a daemon that is still running on it.
		if _, rerr := Running(o.Dir); rerr == nil {
			return nil, ErrRunning
		}
		if err = upgradeIdentity(o.Dir, o.Log); err != nil {
			return nil, err
		}
		kr, err = identity.Open(keysDir(o.Dir))
	}
	if errors.Is(err, identity.ErrNoKeyring) {
		return nil, ErrNoInit
	}
	if err != nil {
		return nil, err
	}
	// The single-instance check: a second daemon on one directory would replace the first's
	// socket and tokens, so an answering one wins and this Start fails.
	if _, err := Running(o.Dir); err == nil {
		return nil, ErrRunning
	}
	ctx, cancel := context.WithCancel(context.Background())
	d := &Daemon{dir: o.Dir, cfg: cfg, opt: o, log: o.Log, ctx: ctx, cancel: cancel, Keyring: kr,
		Cache: identity.NewCache(), online: map[string]int{}, since: map[string]time.Time{},
		lastSeen: map[string]time.Time{}, events: newAdminEvents(), shutdown: make(chan struct{})}
	defer func() {
		if err != nil {
			d.Close()
		}
	}()
	if d.peers, err = openPeers(filepath.Join(o.Dir, "peers.json")); err != nil {
		return nil, err
	}
	d.peers.seed(kr, d.Cache)
	// Best effort: a missing or corrupt lastseen.json only means "unknown" until the next session ends.
	_ = readJSON(filepath.Join(o.Dir, "lastseen.json"), &d.lastSeen)
	if d.lastSeen == nil {
		d.lastSeen = map[string]time.Time{}
	}
	if d.agents, err = openAgents(filepath.Join(o.Dir, "agents.json")); err != nil {
		return nil, err
	}
	if d.browser, err = openBrowserAuth(filepath.Join(o.Dir, "browser-sessions.json")); err != nil {
		return nil, err
	}
	if d.pets, err = openPetnames(filepath.Join(o.Dir, "petnames.json")); err != nil {
		return nil, err
	}
	if d.Store, err = feeds.Open(feeds.Config{Dir: filepath.Join(o.Dir, "feeds"), Self: kr,
		Lists: feeds.IdentityLists(kr, d.Cache), Log: d.log}); err != nil {
		return nil, err
	}
	d.finishUpgradeFeeds() // my old app data, before any app reads its feeds
	d.Contacts = feeds.NewContacts(d.Store)
	d.peers.dropStrangers(kr, d.Cache, d.Contacts)
	if d.Shares, err = feeds.NewShares(d.Store, d.Contacts); err != nil {
		return nil, err
	}
	d.Pins = feeds.NewPins(d.Store)
	if d.Refs, err = feeds.NewBlobRefs(d.Store, d.Shares); err != nil {
		return nil, err
	}
	if d.Blobs, err = blob.New(filepath.Join(o.Dir, "blobs")); err != nil {
		return nil, err
	}
	if d.Rep, err = replicate.New(replicate.Config{Store: d.Store, Shares: d.Shares, Log: d.log,
		Refresh: func(ctx context.Context, p identity.Ref) error { return d.Sessions.Refresh(ctx, p) }}); err != nil {
		return nil, err
	}
	if d.Blobnet, err = blobnet.New(blobnet.Config{Blobs: d.Blobs, Feeds: d.Store, Refs: d.Refs, Pins: d.Pins,
		Sessions: d.blobSessions, Anchor: d.anchor, Self: d.DeviceID(), Mine: d.isMyDevice, Free: d.blobSpace,
		RefuseHolds: refuseHolds(), Log: d.log}); err != nil {
		return nil, err
	}
	peerMux := http.NewServeMux()
	peerMux.Handle(replicate.Path, d.Rep)
	peerMux.Handle(blobnet.Path, d.Blobnet)
	peerMux.HandleFunc("GET "+gatewayPath+"{domain}/{binding}", d.peerGateway)
	peerMux.HandleFunc("GET "+ServicePath+"{name}", func(w http.ResponseWriter, r *http.Request) { d.ports.peerService(w, r) })
	peerMux.HandleFunc("POST "+ServicesPushPath, func(w http.ResponseWriter, r *http.Request) { d.ports.peerPush(w, r) })
	d.registerExit(peerMux)
	peerMux.HandleFunc("GET "+hostedPath, d.peerApps)
	peerMux.HandleFunc("GET "+pairedAppsPath, d.peerApps)
	peerMux.HandleFunc("GET "+pairedAppsPath+"/status", d.peerApps)
	peerMux.HandleFunc("POST "+pairedAppsPath, d.peerApps)
	peerMux.HandleFunc("POST "+pairedAppsChanged, d.peerAppsChanged)
	peerMux.HandleFunc("POST "+UnpairPath, d.peerUnpair)
	peerMux.HandleFunc("POST "+SolnetPath+"/services", d.peerEditService)
	peerMux.HandleFunc("GET "+SolnetPath+"/services", d.peerDirectory)
	peerMux.HandleFunc("GET "+SolnetPath, d.peerSolnet)
	d.transports = d.newTransports(cfg.Transports)
	d.addBLE()
	d.tokens, d.accessKick, d.snKick = pairing.NewTokens(), make(chan struct{}, 1), make(chan struct{}, 1)
	d.tokens.OnChange = d.kickAccess
	profiles, err := session.NewProfiles(o.Dir)
	if err != nil {
		return nil, err
	}
	if d.Sessions, err = session.New(session.Config{Keyring: kr, Cache: d.Cache, Contacts: d.Contacts,
		Profiles: profiles, OnProfile: d.profileChanged,
		Tokens: d.tokens, Transports: d.transports, Handler: peerMux, OnSession: d.onSession,
		OnBundle: func(b identity.Bundle) { d.peers.put(b); d.kickAccess() }, OnIdentity: func() { d.kickAccess(); d.kickSolnet(); d.kickExit() },
		Log: d.log}); err != nil {
		return nil, err
	}
	if d.onions, err = newPublicOnions(d); err != nil {
		return nil, err
	}
	if d.chans, err = newChanState(d, o.MirrorClient); err != nil {
		return nil, err
	}
	if d.ports, err = openPortShare(d, filepath.Join(o.Dir, "services.json"), filepath.Join(o.Dir, "tunnels.json")); err != nil {
		return nil, err
	}
	apps := &appsRef{}
	d.admin = d.adminHandler()
	if d.API, err = appapi.New(appapi.Config{Appearance: d.themePayload, Node: appapi.Node{Keyring: kr, Cache: d.Cache, Store: d.Store,
		Contacts: d.Contacts, Shares: d.Shares, Pins: d.Pins, Blobs: d.Blobs, Blobnet: d.Blobnet, Sessions: d.Sessions},
		Apps: apps, PairedUI: d.allowPairedUI, DataDir: o.Dir, Admin: d.admin, Agent: d.agentHandler(), Tap: d.tap, Petname: d.pets.get, Profile: d.appProfile, Avatar: d.Sessions.Avatar,
		Builtin: &appapi.Builtin{ID: SolAppID, Spec: solSpec, Call: func(ctx context.Context, c sol.ActionCall) (json.RawMessage, error) {
			// Transit consent cannot be delegated to an app or agent.
			if c.Action == "sol.solnet.exit" || localHostingAction(c.Action) {
				return nil, errExitUnauthorized
			}
			out, _, err := d.callSol(ctx, c)
			return out, err
		}},
		Log: d.log}); err != nil {
		return nil, err
	}
	peerMux.HandleFunc(pairedAppUIPath, d.servePairedAppUI)
	peerMux.Handle("/p/", d.API.PeerHandler())
	d.notePrivacy()
	if err := d.startNet(); err != nil {
		return nil, err
	}
	d.peers.keep(kr, d.Cache, d.Contacts, d.Sessions)
	d.startNearby()
	if err := d.startAPI(); err != nil {
		return nil, err
	}
	files := cfg.Files
	if files != "" {
		if err := os.MkdirAll(files, 0o755); err != nil {
			return nil, err
		}
	}
	// An upgraded binary may bring new builtin apps or changed manifests (new actions).
	if err := syncBuiltins(o.Dir, o.Builtins); err != nil {
		return nil, err
	}
	d.onApps = o.OnApps
	if d.Host, err = apphost.New(apphost.Config{AppsDir: filepath.Join(o.Dir, "apps"),
		DataDir: filepath.Join(o.Dir, "appdata"), RunDir: filepath.Join(d.runDir, "apps"), Files: files, FilesOnOpen: cfg.FilesMode == "open",
		API: d.apiURL, Tokens: d.API, Builtins: o.Builtins, InProcess: o.InProcessApps, Exe: o.Exe,
		Bridge: d.API.Handler(), Me: d.me, Anchor: d.anchor, Root: d.rootHandler(), Peer: d.peerHost, Sibling: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if host, _, err := net.SplitHostPort(r.Host); err == nil && strings.HasSuffix(host, ".paired-app.localhost") {
				d.pairedAppUI(w, r)
				return
			}
			d.siblingWebsite(w, r)
		}), Gate: d.appGate,
		OnChange: d.appChanged, Log: d.log}); err != nil {
		return nil, err
	}
	apps.h.Store(d.Host)
	if err := d.startUI(); err != nil {
		return nil, err
	}
	d.startExternalAPI()
	d.ports.start()
	if kr.Person() != nil {
		d.Host.Start(d.ctx)
	}
	d.menuChanged()
	d.watchThemes()
	if d.cfg.Files != "" {
		d.folder.get(d.cfg.Files, d.ctx, &d.wg) // measure once now; status refreshes it lazily
	}
	d.watchNetwork()
	d.watchContacts()
	d.privacyChanged() // what arrived since notePrivacy, before anyone watched
	d.watchAccess()
	d.chans.start()
	d.finishUpgradeProfile()
	d.solnetApply()
	d.watchSolnet()
	d.startExit()
	d.startSolnetVPN()
	d.startGateway()
	d.startConsole()
	return d, nil
}

// me returns my person and device IDs.
func (d *Daemon) me() (string, string) {
	p := ""
	if pk := d.Keyring.Person(); pk != nil {
		p = identity.ID(pk)
	}
	return p, identity.ID(d.Keyring.DevicePublic())
}

// anchor reports whether this device is an anchor in my device list.
func (d *Daemon) anchor() bool {
	b, err := d.Keyring.Bundle()
	if err != nil {
		return false
	}
	dev, ok := b.Devices.Find(d.Keyring.DevicePublic())
	return ok && dev.Anchor()
}

// newTransports constructs transports from tcs, hooked to this daemon (and wrapped, in tests).
func (d *Daemon) newTransports(tcs []TransportConfig) []transport.Transport {
	ts := newTransports(d.dir, tcs, d.opt.TorProvider, d.cfg.TorBin, d.log)
	for i, t := range ts {
		d.hookTransport(t)
		if d.opt.WrapTransport != nil {
			ts[i] = d.opt.WrapTransport(t)
		}
	}
	return ts
}

// newTransports constructs transports from their configuration (keys of their own under dir:
// wg.key, direct.key); torp runs tor (nil: the platform's, the bundled or the system's,
// solruntime.TorProviders), torBin is the config's tor_bin.
func newTransports(dir string, tcs []TransportConfig, torp solruntime.Provider, torBin string, log *slog.Logger) []transport.Transport {
	var out []transport.Transport
	for _, tc := range tcs {
		adv := ""
		if len(tc.Advertise) > 0 {
			adv = tc.Advertise[0]
		}
		switch tc.Name {
		case "clearnet":
			out = append(out, transport.NewClearnet(tc.Listen, adv))
		case "direct":
			out = append(out, transport.NewDirect(tc.Listen, filepath.Join(dir, "direct.key"), tc.Advertise...))
		case "wg":
			out = append(out, transport.NewWG(tc.Listen, filepath.Join(dir, "wg.key"), tc.Advertise, tc.STUN))
		case "tor":
			p, err := torp, error(nil)
			if p == nil {
				// The platform's tor (SOL_TOR_BIN, tor_bin) first, then the one embedded in
				// release builds (-tags bundled), else the system's.
				p, err = solruntime.Select(solruntime.TorProviders, "tor", solruntime.Options{BinDir: filepath.Join(dir, "bin"),
					Platform: solruntime.PlatformPaths(torBin), Log: log})
			}
			if err != nil {
				out = append(out, transport.NewUnavailable("tor", err))
				continue
			}
			out = append(out, transport.NewTor(filepath.Join(dir, "tor"), p))
		default:
			log.Warn("unknown transport in config.json", "name", tc.Name)
		}
	}
	return out
}

// startNet listens for sessions, publishes the listeners on every transport and signs the
// resulting endpoint record (refreshEndpoints keeps it current). Tor starts in the
// background: the record gains the onion once tor has registered it (transports.go).
func (d *Daemon) startNet() error {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	d.nodeLn = ln
	if d.anonLn, err = net.Listen("tcp", "127.0.0.1:0"); err != nil {
		return err
	}
	auth, _ := d.accessSet()
	d.lastAccess = strings.Join(auth, ",")
	var eps []identity.Endpoint
	var slow []transport.Transport
	for _, t := range d.transportsNow() {
		if slowStart(t) {
			slow = append(slow, t)
			continue
		}
		if ep, ok := d.startTransport(t); ok {
			eps = append(eps, ep)
		}
	}
	// Keep a known onion until tor says otherwise: peers can still reach it once tor is up.
	for _, e := range d.Keyring.Endpoints().Endpoints {
		if identity.AnonymousTransport(e.Transport) && slices.ContainsFunc(slow, func(t transport.Transport) bool { return t.Name() == e.Transport }) {
			eps = append(eps, e)
		}
	}
	if !slices.Equal(eps, d.Keyring.Endpoints().Endpoints) {
		if _, err := d.Keyring.SetEndpoints(eps, time.Now()); err != nil {
			return err
		}
	}
	go func() { _ = d.Sessions.Serve(ln) }()
	go func() { _ = d.Sessions.ServeAnonymous(d.anonLn) }()
	d.startSlow(slow)
	return nil
}

// runDirFor picks the socket directory: <dir>/run, or a short temporary one when that path
// would be too long for a unix socket (about 104 bytes on macOS).
func (d *Daemon) runDirFor() (string, bool, error) {
	rd := filepath.Join(d.dir, "run")
	if abs, err := filepath.Abs(rd); err == nil {
		rd = abs
	}
	if len(rd) <= 70 {
		return rd, false, os.MkdirAll(rd, 0o700)
	}
	t, err := os.MkdirTemp("", "sol-")
	return t, true, err
}

// startAPI serves the app API and writes api.url and admin.token.
func (d *Daemon) startAPI() error {
	var err error
	if d.runDir, d.tmpRun, err = d.runDirFor(); err != nil {
		return err
	}
	var ln net.Listener
	if d.opt.APIOverTCP {
		if ln, err = net.Listen("tcp", "127.0.0.1:0"); err != nil {
			return err
		}
		d.apiURL = "http://" + ln.Addr().String()
	} else {
		p := filepath.Join(d.runDir, "api.sock")
		_ = os.Remove(p)
		if ln, err = net.Listen("unix", p); err != nil {
			return err
		}
		_ = os.Chmod(p, 0o600)
		d.apiURL = "unix://" + p
	}
	d.apiSrv = &http.Server{Handler: d.API.Handler(), ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = d.apiSrv.Serve(ln) }()
	if err := fsutil.WriteFileAtomic(filepath.Join(d.dir, "api.url"), []byte(d.apiURL+"\n"), 0o600); err != nil {
		return err
	}
	return fsutil.WriteFileAtomic(filepath.Join(d.dir, "admin.token"), []byte(d.API.IssueAdmin()+"\n"), 0o600)
}

// listenUI listens on addr. When addr is the well-known port 7777 and something else holds it
// (another program took it since setup, or two Sols on one machine), Sol still starts, on a free
// port for this run: a Sol that refuses to start is worse than one at an unfamiliar address. The
// config keeps 7777, so the next start goes back to it once it is free.
func listenUI(addr string, log *slog.Logger) (net.Listener, error) {
	ln, err := net.Listen("tcp", addr)
	if host, port, _ := net.SplitHostPort(addr); err != nil && port == "7777" {
		if alt, aerr := net.Listen("tcp", net.JoinHostPort(host, "0")); aerr == nil {
			log.Warn("UI port 7777 is taken; using a free port for this run", "addr", alt.Addr().String(), "err", err)
			return alt, nil
		}
	}
	return ln, err
}

// startUI serves the Sol app at the UI root and the app origins.
func (d *Daemon) startUI() error {
	addr := d.cfg.UI
	if addr == "" {
		addr = "127.0.0.1:7777"
	}
	var ln net.Listener
	var err error
	if host, port, _ := net.SplitHostPort(addr); port == "0" {
		// A setup that found 7777 taken got port 0. Prefer 7777 again once it is free, and
		// remember the port either way: bookmarks and installed web apps name it.
		if ln, err = net.Listen("tcp", net.JoinHostPort(host, "7777")); err != nil {
			ln, err = net.Listen("tcp", addr)
		}
		if err == nil {
			d.cfg.UI = ln.Addr().String()
			if werr := writeConfig(d.dir, d.cfg); werr != nil {
				d.log.Warn("saving the UI port", "err", werr)
			}
		}
	} else {
		ln, err = listenUI(addr, d.log)
	}
	if err != nil {
		return fmt.Errorf("daemon: UI address %s: %w", addr, err)
	}
	d.uiPort.Store(int32(ln.Addr().(*net.TCPAddr).Port))
	d.uiSrv = &http.Server{Handler: d.Host.UI(int(d.uiPort.Load())), ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = d.uiSrv.Serve(ln) }()
	return fsutil.WriteFileAtomic(filepath.Join(d.dir, "ui.url"), []byte(d.UIURL()+"\n"), 0o600)
}

// onSession runs for every session that comes up: blobs and replication start over it, the
// peer's bundle is remembered for restarts, and contacts' online state is pushed to apps.
func (d *Daemon) onSession(s *session.Session) {
	d.Blobnet.SessionUp(s)
	p := s.Peer()
	pid, did := identity.ID(p.Person), identity.ID(p.Device)
	d.mu.Lock()
	d.since[did] = time.Now().UTC()
	d.mu.Unlock()
	up := true
	si := d.liveSessionInfo(s)
	si.Up = &up
	d.emit(EvSession, si)
	d.emitStatus()
	if p.Relation == session.Self {
		d.emit(EvDevice, d.device(did))
		d.API.MeChanged() // apps that wait for one of my devices hear that it is here
	}
	go d.ports.push(s)
	d.solnetSessionUp(s)
	d.exitSessionUp(s)
	defer func() {
		now := time.Now().UTC()
		d.markSeen(did, pid, now)
		last := false
		if p.Relation == session.Contact {
			d.mu.Lock()
			d.online[pid]--
			last = d.online[pid] == 0
			d.mu.Unlock()
		}
		// A session replaced by a newer one (a better path, the tie-break) is not the device
		// going away: the new session's onSession already reported it up.
		if cur, ok := d.Sessions.Session(p.Device); ok && cur != s {
			return
		}
		d.mu.Lock()
		delete(d.since, did)
		d.mu.Unlock()
		if d.ctx.Err() != nil {
			return
		}
		if last {
			d.API.PersonChanged(pid)
		}
		down := false
		si.Up = &down
		d.emit(EvSession, si)
		d.emitStatus()
		if p.Relation == session.Self {
			d.emit(EvDevice, d.device(did))
		}
	}()
	if p.Relation == session.Contact {
		d.mu.Lock()
		d.online[pid]++
		first := d.online[pid] == 1
		d.mu.Unlock()
		if first {
			d.API.PersonChanged(pid)
		}
	}
	d.Rep.Attach(s)
}

// APIURL is where the app API listens (SOL_API form).
func (d *Daemon) APIURL() string { return d.apiURL }

// UIPort is the port of the Sol app and app UIs.
func (d *Daemon) UIPort() int { return int(d.uiPort.Load()) }

// UIURL is the Sol app (the UI root).
func (d *Daemon) UIURL() string { return "http://localhost:" + strconv.Itoa(d.UIPort()) + "/" }

// Dir is the data directory.
func (d *Daemon) Dir() string { return d.dir }

// PersonID and DeviceID name this device ("" person before it joined one).
func (d *Daemon) PersonID() string { p, _ := d.me(); return p }

// DeviceID is this device's ID.
func (d *Daemon) DeviceID() string { _, dv := d.me(); return dv }

// Invite issues a one-time pair (or, with join, join) link.
func (d *Daemon) Invite(join bool) (string, error) {
	k := pairing.KindPair
	if join {
		k = pairing.KindJoin
	}
	return d.invite(pairing.Token{Kind: k})
}

// InviteAnonymous issues a one-time anonymous pair link: it carries only this device's onion,
// and whoever redeems it becomes an anonymous contact (Tor only, both ways).
func (d *Daemon) InviteAnonymous() (string, error) {
	return d.invite(pairing.Token{Kind: pairing.KindPair, Anonymous: true})
}

func (d *Daemon) invite(tok pairing.Token) (string, error) {
	l, err := d.Sessions.InviteToken(tok)
	if err != nil {
		return "", err
	}
	d.refreshAccess() // the secret opens the onion before anyone has the link
	return l.Encode()
}

// Pair redeems a pair link (adds a person) or a join link (this device joins the person
// that made it; apps start once it has).
func (d *Daemon) Pair(ctx context.Context, link string) (kind string, person string, err error) {
	l, err := pairing.ParseLink(link)
	if err != nil {
		return "", "", err
	}
	switch l.Kind {
	case pairing.KindJoin:
		if d.Keyring.Person() != nil {
			return "", "", errors.New("daemon: this device already belongs to a person")
		}
		if _, err := d.Sessions.Join(ctx, l, d.cfg.DeviceName); err != nil {
			return "", "", err
		}
		d.Host.Start(d.ctx)
	default:
		if d.Keyring.Person() == nil {
			return "", "", identity.ErrNoPerson
		}
		if _, err := d.Sessions.Pair(ctx, l); err != nil {
			return "", "", err
		}
		d.API.PersonChanged(identity.ID(l.Person))
	}
	d.emitStatus()
	return string(l.Kind), identity.ID(l.Person), nil
}

// tap follows the app API's person and inbox events onto the admin stream.
func (d *Daemon) tap(kind, id string) {
	switch kind {
	case sol.EventPerson:
		if p, ok := d.person(id); ok {
			d.emit(EvPerson, p)
		}
	case sol.EventInbox:
		if it, ok := d.API.InboxItem(id); ok {
			d.emit(EvInbox, it)
			d.notifyInbox(it)
		}
	}
}

// Close stops everything, in reverse order, and waits for it.
func (d *Daemon) Close() error {
	// The detached restart worker can reach /shutdown before the old
	// daemon has logged the install and flushed its reply. Keep the API
	// and store alive for that reply only, never for an unbounded client.
	d.mu.Lock()
	reply := d.installReply
	d.mu.Unlock()
	if reply != nil {
		select {
		case <-reply:
		case <-time.After(2 * time.Second):
			d.log.Warn("timed out waiting for self-update reply")
		}
	}
	// Serialize cancellation with job admission before waiting on workers.
	d.hostedJobs.Lock()
	d.cancel()
	d.hostedJobs.Unlock()
	d.wg.Wait()
	d.mu.Lock()
	if d.settle != nil {
		d.settle.Stop()
	}
	d.mu.Unlock()
	d.netMu.Lock() // a running endpoint refresh finishes first; later ones see ctx done
	d.netMu.Unlock()
	if d.events != nil {
		d.events.close()
	}
	d.closeSolnet() // before the services and sessions it forwards to
	d.closeConsole()
	d.closeGateway()
	if d.ports != nil {
		d.ports.close()
	}
	if d.uiSrv != nil {
		_ = d.uiSrv.Close()
	}
	if d.Host != nil {
		d.Host.Close()
	}
	d.closeExternalAPI()
	if d.near != nil {
		d.near.Close()
	}
	if d.Sessions != nil {
		_ = d.Sessions.Close()
	}
	// A verified bundle can already be visible in the cache when shutdown cuts
	// off its persistence callback. Save the final verified view before exit.
	if d.peers != nil && d.Cache != nil {
		if err := d.peers.putAll(d.Cache.Bundles()); err != nil {
			d.log.Warn("saving peer cache", "err", err)
		}
	}
	d.seenMu.Lock()
	d.saveLastSeenLocked()
	d.seenClosed = true
	d.seenMu.Unlock()
	// sol stop treats loss of the admin API as shutdown. Keep it up through the final write.
	if d.apiSrv != nil {
		_ = d.apiSrv.Close()
	}
	if d.nodeLn != nil {
		_ = d.nodeLn.Close()
	}
	if d.anonLn != nil {
		_ = d.anonLn.Close()
	}
	if d.Rep != nil {
		d.Rep.Close()
	}
	if d.Blobnet != nil {
		d.Blobnet.Close()
	}
	for _, t := range d.transportsNow() {
		_ = t.Stop()
	}
	if d.API != nil {
		d.API.Close()
	}
	var err error
	if d.Store != nil {
		err = d.Store.Close()
	}
	if d.tmpRun {
		_ = os.RemoveAll(d.runDir)
	}
	return err
}

// markSeen records when a device and its person were last connected and saves it, so "last
// seen" survives a restart. Only the end of a session writes (rare), never a heartbeat. Once
// the daemon is closing, sessions ending only update memory: Close saves once, so nothing is
// written into the data directory after Close returns.
func (d *Daemon) markSeen(did, pid string, at time.Time) {
	d.seenMu.Lock()
	defer d.seenMu.Unlock()
	if d.seenClosed {
		return
	}
	d.mu.Lock()
	for _, id := range []string{did, pid} {
		if at.After(d.lastSeen[id]) {
			d.lastSeen[id] = at
			d.seenDirty = true
		}
	}
	d.mu.Unlock()
	if d.ctx.Err() == nil {
		d.saveLastSeenLocked()
	}
}

// saveLastSeenLocked writes changed times atomically with seenMu held.
func (d *Daemon) saveLastSeenLocked() {
	if !d.seenDirty {
		return
	}
	d.mu.Lock()
	b, _ := json.Marshal(d.lastSeen)
	d.mu.Unlock()
	if err := fsutil.WriteFileAtomic(filepath.Join(d.dir, "lastseen.json"), b, 0o600); err != nil {
		d.log.Warn("saving last seen", "err", err)
		return
	}
	d.seenDirty = false
}

// forgetSeen drops the last-seen times of ids (an unpaired contact and its devices, a removed
// device): what the rest of the daemon forgets is not kept on disk either.
func (d *Daemon) forgetSeen(ids ...string) {
	d.seenMu.Lock()
	defer d.seenMu.Unlock()
	if d.seenClosed {
		return
	}
	d.mu.Lock()
	for _, id := range ids {
		if _, ok := d.lastSeen[id]; ok {
			delete(d.lastSeen, id)
			d.seenDirty = true
		}
	}
	d.mu.Unlock()
	if d.ctx.Err() == nil {
		d.saveLastSeenLocked()
	}
}

// DefaultFilesEnv names the synced folder of a new setup, before ~/SolDrive. The Windows
// launcher sets it to %USERPROFILE%\SolDrive (as /mnt/c/...), so the folder is where Windows
// programs see it rather than inside the WSL disk (design/WINDOWS.md).
const DefaultFilesEnv = "SOL_DEFAULT_FILES"

// defaultFiles is the synced folder of a new setup: an absolute $SOL_DEFAULT_FILES, else
// ~/SolDrive.
func defaultFiles(env func(string) string) string {
	if p := env(DefaultFilesEnv); p != "" && filepath.IsAbs(p) {
		return filepath.Clean(p)
	}
	if h, err := os.UserHomeDir(); err == nil {
		return filepath.Join(h, "SolDrive")
	}
	return ""
}

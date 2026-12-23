package e2e

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"math/rand/v2"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	files "github.com/apv022/sol-files"

	"github.com/apv022/sol/internal/blobnet"
	"github.com/apv022/sol/internal/builtins"
	sold "github.com/apv022/sol/internal/daemon"
	"github.com/apv022/sol/sdk/go/sol"
)

// Offloading while the machine dies: devices run as processes of their own (this test binary
// again, see maybeRunNode) and are killed without warning, at every step of an offload and at
// random. Nothing may be lost, and the offload finishes after the restart.

const (
	envNode = "SOL_E2E_NODE" // the data directory of the node to run
	envKill = "SOL_E2E_KILL" // "<stage>:<n>": die the n-th time an offload reaches the stage
)

// maybeRunNode turns this process into a device when envNode is set. It does not return then.
func maybeRunNode() {
	dir := os.Getenv(envNode)
	if dir == "" {
		return
	}
	if at, nth, ok := strings.Cut(os.Getenv(envKill), ":"); ok {
		n, _ := strconv.ParseInt(nth, 10, 64)
		var seen atomic.Int64
		die := func(stage string) {
			if stage == at && seen.Add(1) == n {
				p, _ := os.FindProcess(os.Getpid())
				_ = p.Kill()
				select {}
			}
		}
		blobnet.SetTestStage(die)
		files.SetTestStage(die)
	}
	d, err := sold.Start(sold.Options{Dir: dir, Builtins: builtins.All(), InProcessApps: true, Log: slog.New(slog.DiscardHandler),
		SameUser: func(_, _ netip.AddrPort) (bool, error) { return true, nil }})
	if err != nil {
		fmt.Fprintln(os.Stderr, "node:", err)
		os.Exit(1)
	}
	c := make(chan os.Signal, 1)
	signal.Notify(c, os.Interrupt, syscall.SIGTERM)
	<-c
	d.Close()
	os.Exit(0)
}

// procNode is a device in a process of its own.
type procNode struct {
	dir  string
	cmd  *exec.Cmd
	done chan struct{}
}

func (n *procNode) start(t *testing.T, kill string) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	n.cmd = exec.Command(exe)
	n.cmd.Env = append(os.Environ(), envNode+"="+n.dir, envKill+"="+kill)
	n.cmd.Stderr = os.Stderr
	if err := n.cmd.Start(); err != nil {
		t.Fatal(err)
	}
	n.done = make(chan struct{})
	go func(c *exec.Cmd, done chan struct{}) { _ = c.Wait(); close(done) }(n.cmd, n.done)
}

func (n *procNode) kill() {
	_ = n.cmd.Process.Kill()
	<-n.done
}

// stop asks the node to stop and waits until it has.
func (n *procNode) stop() {
	_ = n.cmd.Process.Signal(syscall.SIGTERM)
	select {
	case <-n.done:
	case <-time.After(10 * time.Second):
		n.kill()
	}
}

// do runs an action on the node; an error is one of the call or of a node that is down.
func (n *procNode) do(action string, args any) (map[string]any, error) {
	c, err := sold.Connect(n.dir)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	raw, _ := json.Marshal(args)
	var out map[string]any
	err = c.Do(ctx, "POST", c.Prefix()+"/actions/call", sol.ActionCall{Action: action, Args: raw}, &out)
	return out, err
}

func (n *procNode) drive() string { return filepath.Join(n.dir, "SolDrive") }

func freeAddr(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	return ln.Addr().String()
}

// fixedAddr is a free address below the ports the system hands out for outgoing connections, so
// none of those takes it while its device is down.
func fixedAddr(t *testing.T) string {
	t.Helper()
	for range 100 {
		ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", 12000+rand.IntN(18000)))
		if err == nil {
			defer ln.Close()
			return ln.Addr().String()
		}
	}
	t.Fatal("no free port")
	return ""
}

// procPair is my laptop and my server as processes, joined, with the same library on both.
func procPair(t *testing.T, library map[string]string) (laptop, server *procNode) {
	t.Helper()
	bi := builtins.All()
	boot := func(o sold.InitOptions) *sold.Daemon {
		dir := t.TempDir()
		o.Config = sold.Config{UI: fixedAddr(t), Files: filepath.Join(dir, "SolDrive"),
			Transports: []sold.TransportConfig{{Name: "clearnet", Listen: fixedAddr(t)}}}
		o.Builtins = bi
		if err := sold.Init(dir, o); err != nil {
			t.Fatal(err)
		}
		d, err := sold.Start(sold.Options{Dir: dir, Builtins: bi, InProcessApps: true, Log: slog.New(slog.DiscardHandler)})
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	a := boot(sold.InitOptions{Name: "Alice", Device: "laptop"})
	b := boot(sold.InitOptions{Join: true, Device: "server"})
	link, err := a.Invite(true)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := b.Pair(context.Background(), link); err != nil {
		t.Fatal(err)
	}
	waitSession(t, a, b)
	a.Close()
	b.Close()
	laptop, server = &procNode{dir: a.Dir()}, &procNode{dir: b.Dir()}
	for _, n := range []*procNode{laptop, server} {
		n.start(t, "")
		t.Cleanup(func() { n.kill() })
	}
	for p, c := range library {
		full := filepath.Join(laptop.drive(), filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(c), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	eventually(t, "the library on the server", func() bool { return maps.Equal(server.library(), library) })
	return laptop, server
}

// library is what is on disk in the node's Music folder.
func (n *procNode) library() map[string]string {
	out := map[string]string{}
	_ = filepath.WalkDir(filepath.Join(n.drive(), "Music"), func(p string, e os.DirEntry, err error) error {
		if err == nil && !e.IsDir() && !strings.Contains(e.Name(), ".sol-") {
			if b, err := os.ReadFile(p); err == nil {
				rel, _ := filepath.Rel(n.drive(), p)
				out[filepath.ToSlash(rel)] = string(b)
			}
		}
		return nil
	})
	return out
}

func someLibrary(n int) map[string]string {
	lib := map[string]string{}
	for i := range n {
		lib[fmt.Sprintf("Music/Album %d/%02d.mp3", i%3, i)] = strings.Repeat(fmt.Sprintf("song %d ", i), 200+i)
	}
	return lib
}

// allThere checks that no device published a deletion and the server still has every file.
func allThere(t *testing.T, laptop, server *procNode, library map[string]string) {
	t.Helper()
	if got := server.library(); !maps.Equal(got, library) {
		t.Fatalf("the server has %d of %d files, or other contents", len(got), len(library))
	}
	for _, n := range []*procNode{laptop, server} {
		var out map[string]any
		eventually(t, "the Trash", func() bool {
			var err error
			out, err = n.do("files.trash_list", map[string]any{})
			return err == nil
		})
		if es, _ := out["items"].([]any); len(es) != 0 {
			t.Fatalf("something was deleted: %v", out)
		}
	}
}

func jobsDone(n *procNode) func() bool {
	return func() bool {
		out, err := n.do("files.offload_status", map[string]any{})
		if err != nil {
			return false
		}
		js, _ := out["jobs"].([]any)
		for _, j := range js {
			if s := j.(map[string]any)["state"]; s != sol.JobDone && s != sol.JobCancelled {
				return false
			}
		}
		return len(js) > 0
	}
}

// bringAllBack downloads the library on the laptop again and compares every byte.
func bringAllBack(t *testing.T, laptop *procNode, library map[string]string) {
	t.Helper()
	eventually(t, "the download to start", func() bool {
		_, err := laptop.do("files.bring_back", map[string]any{"paths": []string{"Music"}})
		return err == nil
	})
	eventually(t, "the library back on the laptop", func() bool { return maps.Equal(laptop.library(), library) })
}

func startOffload(t *testing.T, laptop *procNode) {
	t.Helper()
	eventually(t, "the offload to start", func() bool {
		_, err := laptop.do("files.offload", map[string]any{"paths": []string{"Music"}, "device": "server"})
		return err == nil
	})
}

func TestOffloadKilledAtEveryStep(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the restart on the same port needs POSIX sockets")
	}
	for _, c := range []struct {
		stage string
		nth   []int
		who   string
	}{
		{"held", []int{1, 5}, "server"},     // promised, but never said so
		{"recorded", []int{1, 5}, "laptop"}, // confirmed, nothing gone yet
		{"evicted", []int{1, 5}, "laptop"},  // the daemon's copy gone, the folder's not
		{"marked", []int{1}, "laptop"},      // Files is about to remove the folder's copies
		{"removed", []int{1}, "laptop"},     // removed, the job not yet marked done
	} {
		for _, nth := range c.nth {
			t.Run(fmt.Sprintf("%s-%d", c.stage, nth), func(t *testing.T) {
				t.Parallel()
				library := someLibrary(12)
				laptop, server := procPair(t, library)
				victim := laptop
				if c.who == "server" {
					victim = server
				}
				victim.kill()
				victim.start(t, fmt.Sprintf("%s:%d", c.stage, nth))
				eventually(t, "the devices to meet", func() bool {
					out, err := laptop.do("files.offload_devices", map[string]any{})
					ds, _ := out["devices"].([]any)
					return err == nil && len(ds) == 1 && ds[0].(map[string]any)["ok"] == true
				})
				// The answer may not come: the device can be dead by then.
				go func() {
					_, _ = laptop.do("files.offload", map[string]any{"paths": []string{"Music"}, "device": "server"})
				}()
				select {
				case <-victim.done:
				case <-time.After(20 * time.Second):
					t.Fatal("the step was not reached")
				}
				if got := server.library(); !maps.Equal(got, library) {
					t.Fatal("the server lost files")
				}
				victim.start(t, "")
				eventually(t, "the offload to finish", jobsDone(laptop))
				eventually(t, "the laptop's copies to go", func() bool { return len(laptop.library()) == 0 })
				allThere(t, laptop, server, library)
				bringAllBack(t, laptop, library)
				allThere(t, laptop, server, library)
			})
		}
	}
}

// TestOffloadKilledAtRandom kills either device at random moments, over and over, while the
// library goes away and comes back.
func TestOffloadKilledAtRandom(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the restart on the same port needs POSIX sockets")
	}
	if testing.Short() {
		t.Skip("long")
	}
	seed := uint64(time.Now().UnixNano())
	t.Logf("seed %d", seed)
	r := rand.New(rand.NewPCG(seed, 3))
	library := someLibrary(40)
	laptop, server := procPair(t, library)
	for round := range 8 {
		if round%2 == 0 {
			startOffload(t, laptop)
		} else {
			eventually(t, "the download to start", func() bool {
				_, err := laptop.do("files.bring_back", map[string]any{"paths": []string{"Music"}})
				return err == nil
			})
		}
		for range 1 + r.IntN(3) {
			time.Sleep(time.Duration(r.IntN(250)) * time.Millisecond)
			victim := []*procNode{laptop, server}[r.IntN(2)]
			if r.IntN(3) == 0 {
				victim.stop() // an orderly stop, as for an update
			} else {
				victim.kill()
			}
			time.Sleep(time.Duration(r.IntN(100)) * time.Millisecond)
			victim.start(t, "")
		}
		eventually(t, fmt.Sprintf("round %d to finish", round), jobsDone(laptop))
		want := 0
		if round%2 == 1 {
			want = len(library)
		}
		if got := len(laptop.library()); got != want {
			out, _ := laptop.do("files.offload_status", map[string]any{"all": true})
			t.Fatalf("round %d ended with %d files on the laptop, want %d: %v", round, got, want, out)
		}
		allThere(t, laptop, server, library)
	}
	bringAllBack(t, laptop, library)
}

// TestAppOffloadsItsFolder is what a music player does through the SDK, against real daemons
// and the real Files app: offload its folder without asking each time, stream a song that is
// only on the server, download it again. Outside its folder the person decides.
func TestAppOffloadsItsFolder(t *testing.T) {
	bi := builtins.All()
	laptop := startNode(t, sold.InitOptions{Name: "Alice", Device: "laptop"}, bi)
	server := joinNode(t, laptop, bi)
	waitSession(t, laptop, server)
	eventually(t, "Files running", func() bool {
		a, _ := call(t, laptop, "files.list", `{}`)
		b, _ := call(t, server, "files.list", `{}`)
		return a == 200 && b == 200
	})
	drive := filepath.Join(laptop.Dir(), "SolDrive")
	song := strings.Repeat("la", 3<<20)
	for p, c := range map[string]string{"Player/Music/song.flac": song, "Private/diary.txt": "dear diary"} {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(drive, p)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(drive, p), []byte(c), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	gone := func(p string) bool { _, err := os.Stat(filepath.Join(drive, p)); return os.IsNotExist(err) }
	eventually(t, "the song on the server", func() bool {
		st, err := os.Stat(filepath.Join(server.Dir(), "SolDrive", "Player/Music/song.flac"))
		return err == nil && st.Size() == int64(len(song))
	})

	m, err := sol.ParseManifest([]byte(`{"id":"player","version":"1","exec":"player","scopes":["actions","blobs","feeds"],
		"folders":[{"path":"Player","mode":"write"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	tok, err := laptop.Host.Attach(m, freeAddr(t))
	if err != nil {
		t.Fatal(err)
	}
	api, err := sol.New(laptop.APIURL(), tok)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	follow := func(j sol.OffloadJob, err error) sol.OffloadJob {
		t.Helper()
		for err == nil && !j.Finished() {
			j, err = sol.OffloadStatus(ctx, api, j.ID, j.Rev)
		}
		if err != nil {
			t.Fatal(err)
		}
		return j
	}
	ds, err := sol.OffloadDevices(ctx, api)
	if err != nil || len(ds) != 1 || ds[0].ID != server.DeviceID() || !ds[0].OK {
		t.Fatalf("devices: %+v %v", ds, err)
	}
	j := follow(sol.OffloadFiles(ctx, api, ds[0].ID, "Player/Music"))
	if j.Done != 1 || j.Kept != 0 || !gone("Player/Music/song.flac") {
		t.Fatalf("offload: %+v", j)
	}
	// It streams from the server, from the middle.
	res, err := api.CallAction(ctx, sol.ActionCall{Action: "files.stat", Args: json.RawMessage(`{"path":"Player/Music/song.flac"}`)})
	if err != nil {
		t.Fatal(err)
	}
	var st struct {
		Blob string
		Held string `json:"held_by_name"`
	}
	if err := json.Unmarshal(res.Output, &st); err != nil || st.Blob == "" || st.Held == "" {
		t.Fatalf("stat: %s %v", res.Output, err)
	}
	r, err := api.GetBlob(ctx, st.Blob, sol.BlobOptions{Offset: 5 << 20, Length: 4})
	if err != nil {
		t.Fatal(err)
	}
	b, err := io.ReadAll(r)
	r.Close()
	if err != nil || string(b) != "lala" {
		t.Fatalf("stream: %q %v", b, err)
	}
	if j = follow(sol.BringBackFiles(ctx, api, "Player/Music/song.flac")); j.Done != 1 || gone("Player/Music/song.flac") {
		t.Fatalf("bring back: %+v", j)
	}

	// Not its folder: an approval, and nothing happens until the person says yes.
	var need *sol.ApprovalNeeded
	if _, err := sol.OffloadFiles(ctx, api, ds[0].ID, "Private/diary.txt"); !errors.As(err, &need) {
		t.Fatalf("outside its folder: %v", err)
	}
	if gone("Private/diary.txt") {
		t.Fatal("offloaded without the person")
	}
	if _, err := laptop.API.Answer(ctx, need.ID, true); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the approved offload", func() bool { return gone("Private/diary.txt") })
}

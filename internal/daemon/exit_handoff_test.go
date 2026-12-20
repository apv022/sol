package daemon

import (
	"bytes"
	"net"
	"net/netip"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/apv022/sol/internal/transport"
	"golang.zx2c4.com/wireguard/tun"
	"golang.zx2c4.com/wireguard/tun/tuntest"
)

// A retired stream is not proof that WireGuard has stopped using its TUN.
type retiringTestLink struct {
	stop    chan struct{}
	stopped chan struct{}
	once    sync.Once
}

func (l *retiringTestLink) Close()                   { l.once.Do(func() { close(l.stop) }) }
func (l *retiringTestLink) Stopped() <-chan struct{} { return l.stopped }

type handoffTestTUN struct {
	tun.Device
	calls chan string
}

func (d *handoffTestTUN) Read([][]byte, []int, int) (int, error) { d.calls <- "read"; return 0, nil }
func (d *handoffTestTUN) Write([][]byte, int) (int, error)       { d.calls <- "write"; return 0, nil }
func (d *handoffTestTUN) Close() error                           { d.calls <- "close"; return nil }

func TestExitHandoffWaitsForWireGuard(t *testing.T) {
	for _, mode := range []string{"normal", "cancel", "stuck"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				old := &retiringTestLink{stop: make(chan struct{}), stopped: make(chan struct{})}
				d := &handoffTestTUN{calls: make(chan string, 3)}
				h := stageExitDevice(d, old, time.Minute)
				go h.Read(nil, nil, 0)
				go h.Write(nil, 0)
				synctest.Wait()
				if len(d.calls) > 0 {
					t.Fatal("new attachment already in use")
				}
				switch mode {
				case "normal":
					old.Close()
				case "cancel":
					go h.Close()
				case "stuck":
					time.Sleep(time.Minute)
				}
				synctest.Wait()
				select {
				case <-old.stop:
				default:
					t.Fatal("old reader never asked to stop")
				}
				if len(d.calls) > 0 {
					t.Fatal("two packet paths overlapped")
				}
				close(old.stopped)
				synctest.Wait()
				if mode != "cancel" {
					h.Close()
				}
				if len(d.calls) != 3 {
					t.Fatal("packet I/O or teardown stuck")
				}
			})
		})
	}
}

// Exercise the actual WireGuard keepalive with the new TUN reader parked.
// Stream closure is the signal to retire the reader on the remote side.
func TestExitHandoffNewHandshakeBeforeCutover(t *testing.T) {
	type path struct {
		client, anchor *transport.ExitLink
		from, to       *tuntest.ChannelTUN
	}
	a := exitSlotAssignment(0)
	start := func(old *path) *path {
		t.Helper()
		cc, ac := net.Pipe()
		t.Cleanup(func() { cc.Close(); ac.Close() })
		type hello struct {
			keys transport.ExitKeys
			err  error
		}
		done := make(chan hello, 1)
		go func() {
			k, _, e := transport.ExitAnchorHello(ac, func(transport.ExitRequest) (transport.ExitAssignment, error) { return a, nil })
			done <- hello{k, e}
		}()
		keys, _, err := transport.ExitClientHello(cc, transport.ExitRequest{})
		if err != nil {
			t.Fatal(err)
		}
		peer := <-done
		if peer.err != nil {
			t.Fatal(peer.err)
		}
		p := &path{from: tuntest.NewChannelTUN(), to: tuntest.NewChannelTUN()}
		from, to := p.from.TUN(), p.to.TUN()
		if old != nil {
			from = stageExitDevice(from, old.client, time.Minute)
			to = stageExitDevice(to, old.anchor, time.Minute)
		}
		p.anchor, err = transport.StartExitLink(ac, to, peer.keys, []netip.Prefix{netip.PrefixFrom(a.Client4.Addr(), 32)}, false)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(p.anchor.Close)
		p.client, err = transport.StartExitLink(cc, from, keys, []netip.Prefix{netip.MustParsePrefix("0.0.0.0/0")}, true)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(p.client.Close)
		return p
	}
	ping := func(p *path) {
		t.Helper()
		packet := tuntest.Ping(netip.MustParseAddr("198.51.100.10"), a.Client4.Addr())
		select {
		case p.from.Outbound <- packet:
		case <-time.After(3 * time.Second):
			t.Fatal("reader did not take over")
		}
		select {
		case got := <-p.to.Inbound:
			if !bytes.Equal(packet, got) {
				t.Fatal("wrong packet")
			}
		case <-time.After(3 * time.Second):
			t.Fatal("no packet received")
		}
	}
	old := start(nil)
	ping(old)
	next := start(old)
	limit := time.Now().Add(5 * time.Second)
	for next.client.Handshake(time.Now()) != "recent" {
		if time.Now().After(limit) {
			t.Fatal("new session needs data traffic before handshaking")
		}
		time.Sleep(10 * time.Millisecond)
	}
	ping(old)
	old.client.Close()
	ping(next)
	select {
	case <-old.anchor.Stopped():
	default:
		t.Fatal("old Anchor still running")
	}
}

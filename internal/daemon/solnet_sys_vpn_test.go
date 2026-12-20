//go:build linux

package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/apv022/sol/internal/solnet"
	"github.com/apv022/sol/internal/solnet/netstack"
	"github.com/apv022/sol/internal/sysdns"
)

// TestVPNHello: v1 lines are private mode; v2 names the mode; anything else is refused.
func TestVPNHello(t *testing.T) {
	for line, want := range map[string]string{
		`{"dns":["192.0.2.53"]}`:                    vpnPrivate,
		`{"v":2,"mode":"private","dns":[]}`:         vpnPrivate,
		`{"v":2,"mode":"exit","dns":["192.0.2.1"]}`: vpnExit,
	} {
		h, err := parseVPNHello([]byte(line))
		if err != nil || h.Mode != want {
			t.Fatalf("%s: %+v %v", line, h, err)
		}
	}
	for _, line := range []string{`{"v":2,"mode":"all"}`, `{"v":3,"mode":"private"}`, `not json`} {
		if _, err := parseVPNHello([]byte(line)); err == nil {
			t.Fatalf("%s accepted", line)
		}
	}
}

// vpnEvents returns the solnet_vpn events emitted so far.
func vpnEvents(d *Daemon) []solnetVPN {
	recs, _, _ := d.events.since(0)
	var out []solnetVPN
	for _, r := range recs {
		if r.kind == EvSolnetVPN {
			var w solnetVPN
			_ = json.Unmarshal(r.data, &w)
			out = append(out, w)
		}
	}
	return out
}

func lastVPNEvent(t *testing.T, d *Daemon) solnetVPN {
	t.Helper()
	ev := vpnEvents(d)
	if len(ev) == 0 {
		t.Fatal("no solnet_vpn event")
	}
	return ev[len(ev)-1]
}

// TestVPNWishFollowsSolnet: under the Android shell the node publishes what its VPN should be.
// Turning Solnet off and on again with System routing on asks the shell for the private VPN
// again (the reported "switch shows on, VPN not running"), and an interface the OS takes away
// is reported as no longer attached.
func TestVPNWishFollowsSolnet(t *testing.T) {
	t.Setenv("SOL_ANDROID_SHELL", "1")
	d := testDaemon(t)
	if w := d.solnetVPNStatus(); w == nil || w.Want != "off" || w.Attached != "none" {
		t.Fatalf("initial wish %+v", w)
	}
	on, sys := true, true
	if _, err := d.setSolnet(&on, nil, &sys, false); err != nil {
		t.Fatal(err)
	}
	if w := lastVPNEvent(t, d); w.Want != vpnPrivate || w.Attached != "none" {
		t.Fatalf("after on: %+v", w)
	}
	dev, _, err := netstack.CreateNetTUN([]netip.Addr{netip.MustParseAddr("fd00::1")}, solnet.MTU)
	if err != nil {
		t.Fatal(err)
	}
	if err := d.attachVPN(dev, nil, vpnPrivate); err != nil {
		t.Fatal(err)
	}
	if w := lastVPNEvent(t, d); w.Want != vpnPrivate || w.Attached != vpnPrivate {
		t.Fatalf("after attach: %+v", w)
	}
	if st := d.solnetStatus(); st.Routing != "system" || st.VPN == nil || st.VPN.Attached != vpnPrivate {
		t.Fatalf("status: %+v", st)
	}
	off := false
	if _, err := d.setSolnet(&off, nil, nil, false); err != nil {
		t.Fatal(err)
	}
	if w := lastVPNEvent(t, d); w.Want != "off" || w.Attached != "none" {
		t.Fatalf("after Solnet off: %+v", w)
	}
	if _, err := d.setSolnet(&on, nil, nil, false); err != nil {
		t.Fatal(err)
	}
	if w := lastVPNEvent(t, d); w.Want != vpnPrivate || w.Attached != "none" {
		t.Fatalf("Solnet on again must ask the shell for the VPN again: %+v", w)
	}
	// The OS takes an attached interface away (revoked, replaced).
	dev2, _, _ := netstack.CreateNetTUN([]netip.Addr{netip.MustParseAddr("fd00::1")}, solnet.MTU)
	if err := d.attachVPN(dev2, nil, vpnPrivate); err != nil {
		t.Fatal(err)
	}
	d.vpn.mu.Lock()
	vd := d.vpn.dev.(*vpnDevice)
	d.vpn.mu.Unlock()
	vd.Close() // as the OS does to a revoked VPN's descriptor
	if !d.vpnWait(func(a string) bool { return a == "" }, 5*time.Second) {
		t.Fatal("a closed interface is still attached")
	}
	if w := lastVPNEvent(t, d); w.Attached != "none" || w.Want != vpnPrivate {
		t.Fatalf("after the OS closed it: %+v", w)
	}
}

// TestVPNExitWish: the exit capture is a separate, persisted wish; it survives a restart, asks
// for an exit-mode VPN, and while it stands public names never go to the phone's resolvers.
func TestVPNExitWish(t *testing.T) {
	t.Setenv("SOL_ANDROID_SHELL", "1")
	d := testDaemon(t)
	on, sys := true, true
	if _, err := d.setSolnet(&on, nil, &sys, false); err != nil {
		t.Fatal(err)
	}
	if err := d.vpnSetExit(true); err != nil {
		t.Fatal(err)
	}
	if w := lastVPNEvent(t, d); w.Want != vpnExit || w.Local4 != solnet.ExitLocal4.String() {
		t.Fatalf("exit wish %+v", w)
	}
	if _, err := os.Stat(filepath.Join(d.Dir(), vpnExitFile)); err != nil {
		t.Fatalf("exit wish not persisted: %v", err)
	}
	late, _, err := netstack.CreateNetTUN([]netip.Addr{netip.MustParseAddr("fd00::9")}, solnet.MTU)
	if err != nil {
		t.Fatal(err)
	}
	if err := d.attachVPN(late, nil, vpnPrivate); err == nil {
		t.Fatal("late private handoff replaced exit")
	}
	off := false
	if _, err := d.setSolnet(&off, nil, nil, false); err == nil || !d.vpnExitWanted() {
		t.Fatal("Solnet Off discarded the exit guard")
	}
	// Exit mode with no tunnel: a public name fails and the phone's resolver is never asked.
	port := 20000 + int(time.Now().UnixNano()%20000) + 3
	old := vpnDNSPort
	vpnDNSPort = uint16(port)
	t.Cleanup(func() { vpnDNSPort = old })
	local := startFakeResolver(t, "127.0.0.7", port, [4]byte{192, 0, 2, 7}, false)
	file := filepath.Join(t.TempDir(), "dns-servers")
	_ = os.WriteFile(file, []byte("127.0.0.7\n"), 0o600)
	t.Setenv(sysdns.FileEnv, file)
	sn, _ := d.solnetNow()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	t.Run("platform also blocked", func(t *testing.T) {
		t.Setenv("SOL_PLATFORM_DNS", "missing-listener")
		if _, err := sn.forwardDNS(ctx, dnsQuery(10)); !errors.Is(err, solnet.ErrNoExit) {
			t.Fatal(err)
		}
	})
	if a, err := sn.forwardDNS(ctx, dnsQuery(11)); !errors.Is(err, solnet.ErrNoExit) {
		t.Fatalf("exit mode with no tunnel answered: % x %v", a, err)
	}
	if n := local.hits.Load(); n != 0 {
		t.Fatalf("the phone's resolver got %d queries in exit mode", n)
	}
	// An exit-mode interface is accepted and reported.
	dev, _, _ := netstack.CreateNetTUN([]netip.Addr{netip.MustParseAddr("fd00::1"), solnet.ExitLocal4}, solnet.MTU)
	if err := d.attachVPN(dev, nil, vpnExit); err != nil {
		t.Fatal(err)
	}
	if d.vpnAttachedMode() != vpnExit {
		t.Fatal("exit interface not recorded")
	}
	// Off: back to the private wish, the marker gone; the phone's resolver serves again.
	if err := d.vpnSetExit(false); err != nil {
		t.Fatal(err)
	}
	if w := lastVPNEvent(t, d); w.Want != vpnPrivate {
		t.Fatalf("after exit off: %+v", w)
	}
	if _, err := os.Stat(filepath.Join(d.Dir(), vpnExitFile)); !os.IsNotExist(err) {
		t.Fatalf("marker still there: %v", err)
	}
	if a, err := sn.forwardDNS(ctx, dnsQuery(12)); err != nil || answerMark(t, a) != [4]byte{192, 0, 2, 7} {
		t.Fatalf("private mode again: % x %v", a, err)
	}
	// A restarted node reads the wish back.
	_ = d.vpnSetExit(true)
	d2 := &Daemon{dir: d.Dir()}
	if !d2.vpnExitWanted() {
		t.Fatal("exit wish not read back after a restart")
	}
}

// Exercise the actual Android stream protocol. A missing platform listener
// must not route a failed query to a handed-over plaintext resolver.
func TestVPNPlatformDNS(t *testing.T) {
	name := fmt.Sprintf("sol-dns-%d-%d", os.Getpid(), time.Now().UnixNano())
	ln, err := net.Listen("unix", "@"+name)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	t.Setenv("SOL_PLATFORM_DNS", name)
	sn := &solnetNet{}
	local := startFakeResolver(t, "127.0.0.7", 22000+int(time.Now().UnixNano()%20000), [4]byte{192, 0, 2, 1}, false)
	ups := []netip.AddrPort{local.udp.LocalAddr().(*net.UDPAddr).AddrPort()}
	sn.upstream.Store(&ups)
	go func() {
		for i := 0; i < 2; i++ {
			c, e := ln.Accept()
			if e != nil {
				return
			}
			frame := make([]byte, len(dnsQuery(1))+2)
			if _, e = io.ReadFull(c, frame); e == nil {
				frame[4] |= 0x80
				if i == 1 {
					frame[3]++
				}
				_, _ = c.Write(frame)
			}
			c.Close()
		}
	}()
	ctx := t.Context()
	if a, e := sn.forwardDNS(ctx, dnsQuery(1)); e != nil || a[2]&0x80 == 0 {
		t.Fatal(a, e)
	}
	if _, e := sn.forwardDNS(ctx, dnsQuery(2)); e == nil {
		t.Fatal("accepted mismatched ID")
	}
	ln.Close()
	if _, e := sn.forwardDNS(ctx, dnsQuery(3)); e == nil || local.hits.Load() != 0 {
		t.Fatal("fell back after platform failure")
	}
	t.Setenv("SOL_PLATFORM_DNS", "")
	if _, e := sn.forwardDNS(ctx, dnsQuery(4)); !errors.Is(e, errNoUpstream) {
		t.Fatal(e)
	}
}

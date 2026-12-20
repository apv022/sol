package daemon

// Forwarding of public names for Android's Solnet VPN (design/SOLNET.md "Android"). A VpnService
// has no split DNS, so every app's lookups reach the node's resolver; .sol names are answered
// from the directory and every other name is forwarded here to the phone's own resolvers, over
// the phone's own network (Sol's uid is outside its VPN).
//
// Invariants:
//   - Current Android shells use the platform resolver via a same-UID
//     socket after the exit check. No plaintext retry on platform failure.
//   - For API 26-28 and older shells the resolvers are the current network's: the dns-servers file the shell rewrites on every
//     change of the default network (sysdns.FileEnv), read on each query. The list handed over
//     with the VPN is used only when there is no configured path (an older shell). An empty file means
//     no network: the query fails (SERVFAIL) rather than going to a resolver of a network the
//     phone has left.
//   - A resolver that does not answer delays a lookup by at most dnsStagger before the next one
//     is asked; the first valid answer wins.
//   - An answer the resolver truncated (TC) is fetched again over TCP, so the solnet resolver
//     holds the whole answer and can truncate it to the client's packet itself.
//   - While exit capture is requested, public queries use only the exit or fail closed.
//   - Only addresses from the platform are dialled, always on port 53 (vpnDNSPort), and only
//     answers whose ID matches the query are accepted.

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"net/netip"
	"os"
	"sync/atomic"
	"time"

	"github.com/apv022/sol/internal/solnet"
	"github.com/apv022/sol/internal/sysdns"
	dns "github.com/apv022/sol/internal/thirdparty/dnsmessage"
)

// vpnDNSPort is the port upstream resolvers answer on (tests move it).
var vpnDNSPort uint16 = 53

// dnsStagger is how long one resolver has to answer before the next one is asked too.
const dnsStagger = 250 * time.Millisecond

// dnsTry bounds one exchange with one resolver.
const dnsTry = 2 * time.Second

// errNoUpstream means the platform reported no resolvers (no network).
var errNoUpstream = errors.New("no upstream resolver")

// upstreamList is the resolvers the VPN was handed over with (nil: none).
type upstreamList = atomic.Pointer[[]netip.AddrPort]

// vpnUpstreams returns the resolvers to forward to now: the platform's current ones, else the
// handed-over list.
func (sn *solnetNet) vpnUpstreams() []netip.AddrPort {
	if path := os.Getenv(sysdns.FileEnv); path != "" {

		list, err := sysdns.Servers(path)
		if err != nil {
			return nil // no network now: never fall back to an old network's resolvers
		}
		out := make([]netip.AddrPort, 0, len(list))
		for _, s := range list {
			if a, err := netip.ParseAddr(s); err == nil {
				out = append(out, netip.AddrPortFrom(a.Unmap(), vpnDNSPort))
			}
		}
		return out
	}
	if ups := sn.upstream.Load(); ups != nil {
		return *ups
	}
	return nil
}

// forwardDNS is the resolver's solnet.Config.Upstream on Android: q goes to the current
// network's resolvers, staggered, and the first valid answer is returned whole.
func (sn *solnetNet) forwardDNS(ctx context.Context, q []byte) ([]byte, error) {
	if sn.d != nil && sn.d.vpnExitWanted() {
		if sn.stack != nil {
			if p := sn.stack.Exit(); p != nil {
				return p.Query(ctx, q)
			}
		}
		return nil, solnet.ErrNoExit
	}
	if name, ok := os.LookupEnv("SOL_PLATFORM_DNS"); ok {
		return platformDNS(ctx, name, q)
	}
	ups := sn.vpnUpstreams()
	if len(ups) == 0 {
		return nil, errNoUpstream
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	type result struct {
		a   []byte
		err error
	}
	results := make(chan result, len(ups))
	next := make(chan struct{}, len(ups)) // a failed exchange lets the next resolver start at once
	go func() {
		for i, ap := range ups {
			if i > 0 {
				t := time.NewTimer(dnsStagger)
				select {
				case <-t.C:
				case <-next:
					t.Stop()
				case <-ctx.Done():
					t.Stop()
					for range ups[i:] {
						results <- result{err: ctx.Err()}
					}
					return
				}
			}
			go func(ap netip.AddrPort) {
				a, err := exchangeDNS(ctx, ap, q)
				if err != nil {
					next <- struct{}{}
				}
				results <- result{a, err}
			}(ap)
		}
	}()
	var last error
	for range ups {
		r := <-results
		if r.err == nil {
			return r.a, nil
		}
		last = r.err
	}
	return nil, last
}

// exchangeDNS asks one resolver over UDP, and again over TCP when it truncated the answer.
func exchangeDNS(ctx context.Context, ap netip.AddrPort, q []byte) ([]byte, error) {
	deadline := time.Now().Add(dnsTry)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	var dl net.Dialer
	c, err := dl.DialContext(ctx, "udp", ap.String())
	if err != nil {
		return nil, err
	}
	stop := context.AfterFunc(ctx, func() { _ = c.SetDeadline(time.Now()) })
	defer stop()
	defer c.Close()
	_ = c.SetDeadline(deadline)
	if _, err := c.Write(q); err != nil {
		return nil, err
	}
	buf := make([]byte, 65535)
	for {
		n, err := c.Read(buf)
		if err != nil {
			return nil, err
		}
		a := buf[:n]
		h, valid := dnsAnswers(q, a)
		if !valid {
			continue // a stray or late datagram: keep waiting for ours
		}
		if !h.Truncated {
			return append([]byte(nil), a...), nil
		}
		if full, err := exchangeDNSTCP(ctx, ap, q, deadline); err == nil {
			return full, nil
		}
		return append([]byte(nil), a...), nil // the truncated answer is still an answer
	}
}

// exchangeDNSTCP asks one resolver over TCP (RFC 7766 framing).
func exchangeDNSTCP(ctx context.Context, ap netip.AddrPort, q []byte, deadline time.Time) ([]byte, error) {
	dl := net.Dialer{Deadline: deadline}
	c, err := dl.DialContext(ctx, "tcp", ap.String())
	if err != nil {
		return nil, err
	}
	defer c.Close()
	return exchangeDNSStream(ctx, c, q, deadline)
}

func exchangeDNSStream(ctx context.Context, c net.Conn, q []byte, deadline time.Time) ([]byte, error) {
	stop := context.AfterFunc(ctx, func() { _ = c.SetDeadline(time.Now()) })
	defer stop()
	_ = c.SetDeadline(deadline)
	if _, err := c.Write(append(binary.BigEndian.AppendUint16(nil, uint16(len(q))), q...)); err != nil {
		return nil, err
	}
	var h [2]byte
	if _, err := io.ReadFull(c, h[:]); err != nil {
		return nil, err
	}
	a := make([]byte, binary.BigEndian.Uint16(h[:]))
	if _, err := io.ReadFull(c, a); err != nil {
		return nil, err
	}
	if _, valid := dnsAnswers(q, a); !valid {
		return nil, errors.New("not an answer to the query")
	}
	return a, nil
}

// dnsAnswers requires the response to echo the query ID and question.
func dnsAnswers(q, a []byte) (dns.Header, bool) {
	var qp, ap dns.Parser
	request, err := qp.Start(q)
	response, e := ap.Start(a)
	if err != nil || e != nil || !response.Response || request.ID != response.ID || response.OpCode != request.OpCode {
		return response, false
	}
	want, err := qp.Question()
	got, e := ap.Question()
	return response, err == nil && e == nil && want == got
}

// Command exitprobe is the synthetic traffic tool of the Anchor exit lab (scripts/exit-netns-fixture.sh).
//
// It never touches a real network: the fixture runs it inside network namespaces of a
// disposable VM. Modes:
//
//	exitprobe public           serve the "public internet": HTTP :80 and UDP echo :7 on every address in
//	                           EXITPROBE_HOSTS, and an authoritative-style DNS server (:53 UDP and TCP)
//	                           for *.lab.test on EXITPROBE_DNS; every request is logged as
//	                           "<kind> <dst> from <src>"
//	exitprobe probe            from a client: HTTP and UDP to the public hosts over IPv4 and IPv6, DNS
//	                           over UDP and TCP to the resolv.conf server, a name lookup and a fetch by
//	                           name; prints "<check> <result>" (result "src=<ip>", "ok" or "ERR ...")
//	exitprobe pve ADDR         serve a mock Proxmox HTTPS endpoint (self-signed) on ADDR
//	exitprobe fetch URL        fetch URL (TLS not verified: lab only); print the body or ERR
//	exitprobe dns SERVER NAME  one AAAA query over UDP to SERVER:53; print the answer or ERR
//	exitprobe dns-tcp SERVER NAME  same query over TCP
//	exitprobe get PATH         print one value of the JSON on stdin: "exit.state",
//	                           "devices[id=ABC].address", "serve.clients#" (array length)
package main

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	dns "github.com/apv022/sol/internal/thirdparty/dnsmessage"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/netip"
	"os"
	"strings"
	"sync"
	"time"
)

var (
	pub4 = netip.MustParseAddr("198.51.100.10")
	pub6 = netip.MustParseAddr("2001:db8:100::10")
	udp4 = netip.MustParseAddr("198.51.100.20")
	udp6 = netip.MustParseAddr("2001:db8:100::20")
)

var logMu sync.Mutex

func logf(format string, a ...any) {
	logMu.Lock()
	defer logMu.Unlock()
	fmt.Printf(format+"\n", a...)
}

func host(s string) string {
	h, _, err := net.SplitHostPort(s)
	if err != nil {
		return s
	}
	return strings.TrimPrefix(h, "::ffff:")
}

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: exitprobe public|probe|pve|fetch|dns|dns-tcp")
		os.Exit(2)
	}
	switch os.Args[1] {
	case "public":
		public()
	case "probe":
		probe()
	case "pve":
		pve(os.Args[2])
	case "fetch":
		body, err := fetch(os.Args[2])
		if err != nil {
			fmt.Println("ERR", err)
			os.Exit(1)
		}
		fmt.Println(body)
	case "get":
		var v any
		if err := json.NewDecoder(os.Stdin).Decode(&v); err != nil {
			fmt.Println("ERR", err)
			os.Exit(1)
		}
		out, ok := get(v, os.Args[2])
		if !ok {
			os.Exit(1)
		}
		fmt.Println(out)
	case "dns", "dns-tcp":
		a, err := queryAAAA(os.Args[2], os.Args[3], os.Args[1] == "dns-tcp")
		if err != nil {
			fmt.Println("ERR", err)
			os.Exit(1)
		}
		fmt.Println(a)
	default:
		os.Exit(2)
	}
}

func check(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func public() {
	for _, h := range strings.Fields(os.Getenv("EXITPROBE_HOSTS")) {
		ip := netip.MustParseAddr(h)
		ln, err := net.Listen("tcp", netip.AddrPortFrom(ip, 80).String())
		check(err)
		go http.Serve(ln, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			src := host(r.RemoteAddr)
			logf("http %s from %s", ip, src)
			fmt.Fprint(w, "src="+src)
		}))
		u, err := net.ListenPacket("udp", netip.AddrPortFrom(ip, 7).String())
		check(err)
		go func() {
			b := make([]byte, 2048)
			for {
				_, a, err := u.ReadFrom(b)
				if err != nil {
					return
				}
				logf("udp %s from %s", ip, host(a.String()))
				_, _ = u.WriteTo([]byte("src="+host(a.String())), a)
			}
		}()
	}
	for _, h := range strings.Fields(os.Getenv("EXITPROBE_DNS")) {
		ip := netip.MustParseAddr(h)
		u, err := net.ListenPacket("udp", netip.AddrPortFrom(ip, 53).String())
		check(err)
		go func() {
			b := make([]byte, 2048)
			for {
				n, a, err := u.ReadFrom(b)
				if err != nil {
					return
				}
				name, r := answer(b[:n])
				logf("dns-udp %s from %s name=%s", ip, host(a.String()), name)
				if r != nil {
					_, _ = u.WriteTo(r, a)
				}
			}
		}()
		ln, err := net.Listen("tcp", netip.AddrPortFrom(ip, 53).String())
		check(err)
		go func() {
			for {
				c, err := ln.Accept()
				if err != nil {
					return
				}
				go func() {
					defer c.Close()
					_ = c.SetDeadline(time.Now().Add(5 * time.Second))
					var n uint16
					if binary.Read(c, binary.BigEndian, &n) != nil {
						return
					}
					q := make([]byte, n)
					if _, err := io.ReadFull(c, q); err != nil {
						return
					}
					name, r := answer(q)
					logf("dns-tcp %s from %s name=%s", ip, host(c.RemoteAddr().String()), name)
					if r != nil {
						_, _ = c.Write(append(binary.BigEndian.AppendUint16(nil, uint16(len(r))), r...))
					}
				}()
			}
		}()
	}
	logf("READY")
	select {}
}

// answer builds a reply for a single-question query: A/AAAA under lab.test, NXDOMAIN elsewhere.
func answer(q []byte) (string, []byte) {
	var m dns.Message
	if m.Unpack(q) != nil || m.Response || len(m.Questions) != 1 {
		return "?", nil
	}
	qu := m.Questions[0]
	name := strings.ToLower(strings.TrimSuffix(qu.Name.String(), "."))
	r := dns.Message{Header: dns.Header{ID: m.ID, Response: true, Authoritative: true, RecursionDesired: m.RecursionDesired, RecursionAvailable: true}, Questions: m.Questions}
	h := dns.ResourceHeader{Name: qu.Name, Class: dns.ClassINET, TTL: 30}
	if name != "lab.test" && !strings.HasSuffix(name, ".lab.test") {
		r.RCode = dns.RCodeNameError
	} else {
		switch qu.Type {
		case dns.TypeA:
			r.Answers = []dns.Resource{{Header: h, Body: &dns.AResource{A: pub4.As4()}}}
		case dns.TypeAAAA:
			r.Answers = []dns.Resource{{Header: h, Body: &dns.AAAAResource{AAAA: pub6.As16()}}}
		}
	}
	// RFC 6891 section 6.1.1. Reply with an empty OPT when the client
	// advertises EDNS(0). Dropping it can make resolved downgrade the
	// server and fail a TCP transaction even without any VPN or restart.
	// Keep the old behavior available for a negative control.
	if os.Getenv("EXITPROBE_LEGACY_DNS") != "1" {
		for _, x := range m.Additionals {
			if x.Header.Type == dns.TypeOPT && x.Header.TTL>>16&255 == 0 {
				var opt dns.ResourceHeader
				if opt.SetEDNS0(1232, 0, x.Header.DNSSECAllowed()) != nil {
					return name, nil
				}
				r.Additionals = []dns.Resource{{Header: opt, Body: &dns.OPTResource{}}}
				break
			}
		}
	}
	out, err := r.Pack()
	if err != nil {
		return "?", nil
	}
	return name, out
}

// resolvConf returns the first nameserver of /etc/resolv.conf.
func resolvConf() string {
	b, _ := os.ReadFile("/etc/resolv.conf")
	for _, line := range strings.Split(string(b), "\n") {
		f := strings.Fields(line)
		if len(f) >= 2 && f[0] == "nameserver" {
			return f[1]
		}
	}
	return ""
}

func query(server, name string, qtype uint16, overTCP bool) ([]byte, error) {
	if server == "" {
		return nil, errors.New("no nameserver")
	}
	host, err := dns.NewName(strings.TrimSuffix(name, ".") + ".")
	if err != nil {
		return nil, err
	}
	question := dns.Question{Name: host, Type: dns.Type(qtype), Class: dns.ClassINET}
	msg := dns.Message{Header: dns.Header{ID: 0x5111, RecursionDesired: true}, Questions: []dns.Question{question}}
	q, err := msg.Pack()
	if err != nil {
		return nil, err
	}
	network := "udp"
	if overTCP {
		network = "tcp"
	}
	dial := net.Dialer{Timeout: 3 * time.Second}
	if !overTCP && os.Getenv("EXITPROBE_REUSE_DNS") == "1" {
		dial.LocalAddr = &net.UDPAddr{Port: 61000}
	}
	c, err := dial.Dial(network, net.JoinHostPort(server, "53"))
	if err != nil {
		return nil, err
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(3 * time.Second))
	if overTCP {
		q = append(binary.BigEndian.AppendUint16(nil, uint16(len(q))), q...)
	}
	if _, err := c.Write(q); err != nil {
		return nil, err
	}
	buf := make([]byte, 2048)
	var n int
	if overTCP {
		var size uint16
		if err := binary.Read(c, binary.BigEndian, &size); err != nil {
			return nil, err
		}
		if int(size) > len(buf) {
			return nil, errors.New("long reply")
		}
		n, err = io.ReadFull(c, buf[:size])
	} else {
		n, err = c.Read(buf)
	}
	if err != nil {
		return nil, err
	}
	var reply dns.Message
	if reply.Unpack(buf[:n]) != nil || !reply.Response || reply.ID != msg.ID || len(reply.Questions) != 1 || reply.Questions[0] != question {
		return nil, errors.New("bad reply")
	}
	return buf[:n], nil
}

func lastAddr(r []byte, size int) (netip.Addr, error) {
	var m dns.Message
	if err := m.Unpack(r); err != nil {
		return netip.Addr{}, err
	}
	for _, a := range m.Answers {
		switch v := a.Body.(type) {
		case *dns.AResource:
			if size == 4 {
				return netip.AddrFrom4(v.A), nil
			}
		case *dns.AAAAResource:
			if size == 16 {
				return netip.AddrFrom16(v.AAAA), nil
			}
		}
	}
	return netip.Addr{}, fmt.Errorf("no answer (rcode %d)", m.RCode)
}

func queryAAAA(server, name string, overTCP bool) (string, error) {
	r, err := query(server, name, 28, overTCP)
	if err != nil {
		return "", err
	}
	a, err := lastAddr(r, 16)
	return a.String(), err
}

func fetch(url string) (string, error) {
	c := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}}
	resp, err := c.Get(url)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 4096))
	return strings.TrimSpace(string(b)), err
}

func udpEcho(ip netip.Addr) (string, error) {
	c, err := net.DialTimeout("udp", netip.AddrPortFrom(ip, 7).String(), 3*time.Second)
	if err != nil {
		return "", err
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(3 * time.Second))
	if _, err := c.Write([]byte("probe")); err != nil {
		return "", err
	}
	b := make([]byte, 256)
	n, err := c.Read(b)
	return string(b[:n]), err
}

func probe() {
	server := resolvConf()
	type probeCheck struct {
		name string
		run  func() (string, error)
	}
	checks := []probeCheck{
		{"http4", func() (string, error) { return fetch("http://" + pub4.String() + "/") }},
		{"http6", func() (string, error) { return fetch("http://[" + pub6.String() + "]/") }},
		{"udp4", func() (string, error) { return udpEcho(udp4) }},
		{"udp6", func() (string, error) { return udpEcho(udp6) }},
		{"dns-udp", func() (string, error) {
			r, err := query(server, "q-udp.lab.test", 1, false)
			if err != nil {
				return "", err
			}
			a, err := lastAddr(r, 4)
			if err != nil || a != pub4 {
				return "", fmt.Errorf("answer %v %v", a, err)
			}
			return "ok", nil
		}},
		{"dns-tcp", func() (string, error) {
			a, err := queryAAAA(server, "q-tcp.lab.test", true)
			if err != nil || a != pub6.String() {
				return "", fmt.Errorf("answer %v %v", a, err)
			}
			return "ok", nil
		}},
		{"name", func() (string, error) {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			r := &net.Resolver{PreferGo: true}
			addrs, err := r.LookupHost(ctx, "www.lab.test")
			if err != nil || len(addrs) != 2 {
				return "", fmt.Errorf("lookup %v %v", addrs, err)
			}
			return fetch("http://www.lab.test/")
		}},
	}
	var wg sync.WaitGroup
	out := make([]string, len(checks))
	for i, c := range checks {
		wg.Go(func() {
			start := time.Now()
			r, err := c.run()
			if os.Getenv("EXITPROBE_TIMING") != "" {
				fmt.Fprintf(os.Stderr, "%s %d %d %s error=%t\n", c.name, start.UnixMicro(), time.Now().UnixMicro(), r, err != nil)
			}
			if err != nil {
				r = "ERR " + strings.ReplaceAll(err.Error(), "\n", " ")
			}
			out[i] = c.name + " " + r
		})
	}
	wg.Wait()
	for _, l := range out {
		fmt.Println(l)
	}
}

func pve(addr string) {
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	check(err)
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "pve.lab"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(24 * time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &k.PublicKey, k)
	check(err)
	ln, err := tls.Listen("tcp", addr, &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: k}}})
	check(err)
	logf("READY")
	check(http.Serve(ln, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		src := host(r.RemoteAddr)
		logf("pve from %s", src)
		fmt.Fprint(w, "proxmox-mock src="+src)
	})))
}

// get walks a JSON value: dot-separated keys, "name[key=value]" picks an array element, a
// trailing "#" gives an array's length.
func get(v any, path string) (string, bool) {
	for _, part := range strings.Split(path, ".") {
		count := strings.HasSuffix(part, "#")
		part = strings.TrimSuffix(part, "#")
		filter := ""
		if i := strings.IndexByte(part, '['); i >= 0 && strings.HasSuffix(part, "]") {
			part, filter = part[:i], part[i+1:len(part)-1]
		}
		if part != "" {
			m, ok := v.(map[string]any)
			if !ok {
				return "", false
			}
			if v, ok = m[part]; !ok {
				return "", false
			}
		}
		if filter != "" {
			k, want, _ := strings.Cut(filter, "=")
			arr, _ := v.([]any)
			var found any
			for _, e := range arr {
				if m, ok := e.(map[string]any); ok && fmt.Sprint(m[k]) == want {
					found = e
					break
				}
			}
			if found == nil {
				return "", false
			}
			v = found
		}
		if count {
			arr, ok := v.([]any)
			if !ok {
				return "0", v == nil
			}
			v = float64(len(arr))
		}
	}
	switch x := v.(type) {
	case string:
		return x, true
	case float64:
		return fmt.Sprint(int64(x)), true
	case nil:
		return "", true
	}
	b, _ := json.Marshal(v)
	return string(b), true
}

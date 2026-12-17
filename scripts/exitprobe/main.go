// Command exitprobe generates and observes DNS, TCP and UDP traffic in the isolated Sol exit drill.
package main

import (
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"os"
	"strings"
	"sync"
	"time"
)

var hosts = []string{"198.18.0.53", "2001:db8:53::53"}

func check(err error) {
	if err != nil {
		panic(err)
	}
}

func answer(packet []byte, peer net.Addr, port string) []byte {
	ip, _, _ := net.SplitHostPort(peer.String())
	fmt.Printf("received %s %s from %s\n", peer.Network(), port, ip)
	if port != "53" {
		return []byte(ip + "\n")
	}
	// The drill uses uncompressed, single-question A and AAAA requests.
	if len(packet) < 17 || packet[2]&128 != 0 {
		return nil
	}
	i := 12
	for i < len(packet) && packet[i] != 0 {
		i += 1 + int(packet[i])
	}
	if i+5 > len(packet) {
		return nil
	}
	q := binary.BigEndian.Uint16(packet[i+1:])
	var data []byte
	switch q {
	case 1:
		data = net.ParseIP(hosts[0]).To4()
	case 28:
		data = net.ParseIP(hosts[1]).To16()
	default:
		return nil
	}
	b := append([]byte(nil), packet[:i+5]...)
	copy(b[2:12], []byte{129, 128, 0, 1, 0, 1, 0, 0, 0, 0})
	b = append(b, 192, 12, 0, byte(q), 0, 1, 0, 0, 0, 0, 0, byte(len(data)))
	return append(b, data...)
}
func serve() {
	for _, ip := range hosts {
		for _, port := range []string{"53", "8088"} {
			addr := net.JoinHostPort(ip, port)
			u, err := net.ListenPacket("udp", addr)
			check(err)
			go func() {
				b := make([]byte, 2048)
				for {
					n, a, e := u.ReadFrom(b)
					check(e)
					_, _ = u.WriteTo(answer(b[:n], a, port), a)
				}
			}()
			l, err := net.Listen("tcp", addr)
			check(err)
			go func() {
				for {
					c, e := l.Accept()
					check(e)
					go func() {
						defer c.Close()
						_ = c.SetDeadline(time.Now().Add(3 * time.Second))
						var b []byte
						if port == "53" {
							var n uint16
							if binary.Read(c, binary.BigEndian, &n) != nil {
								return
							}
							b = make([]byte, n)
							if _, e := io.ReadFull(c, b); e != nil {
								return
							}
						}
						out := answer(b, c.RemoteAddr(), port)
						if port == "53" {
							_ = binary.Write(c, binary.BigEndian, uint16(len(out)))
						}
						_, _ = c.Write(out)
					}()
				}
			}()
		}
	}
	fmt.Println("READY")
	select {}
}
func probe(ip, proto, port string) (string, error) {
	c, err := net.DialTimeout(proto, net.JoinHostPort(ip, port), 2*time.Second)
	if err != nil {
		return "", err
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(2 * time.Second))
	if port == "53" {
		q := []byte{42, 7, 1, 0, 0, 1, 0, 0, 0, 0, 0, 0, 3, 's', 'o', 'l', 4, 't', 'e', 's', 't', 0, 0, 1, 0, 1}
		if proto == "tcp" {
			q = append([]byte{0, byte(len(q))}, q...)
		}
		if _, err = c.Write(q); err != nil {
			return "", err
		}
		b := make([]byte, 512)
		var n int
		if proto == "tcp" {
			var size uint16
			if err = binary.Read(c, binary.BigEndian, &size); err != nil {
				return "", err
			}
			if int(size) > len(b) {
				panic("oversized DNS reply")
			}
			n, err = io.ReadFull(c, b[:size])
		} else {
			n, err = c.Read(b)
		}
		if err != nil {
			return "", err
		}
		if n < 16 || b[0] != 42 || b[1] != 7 || b[7] != 1 || !net.IP(b[n-4:n]).Equal(net.ParseIP(hosts[0])) {
			panic("invalid DNS response")
		}
		return "dns", nil
	}
	if proto == "udp" {
		if _, err = c.Write([]byte("probe")); err != nil {
			return "", err
		}
	}
	b := make([]byte, 128)
	n, err := c.Read(b)
	return strings.TrimSpace(string(b[:n])), err
}
func main() {
	if len(os.Args) != 2 || os.Getenv("SOL_EXIT_DISPOSABLE") != "1" {
		panic("only run in the disposable namespace drill")
	}
	mode := os.Args[1]
	if mode == "observe" {
		serve()
	}
	expect := map[string][]string{"direct": {"203.0.113.1", "2001:db8:3::1"}, "tunnel": {"198.51.100.1", "2001:db8:2::1"}, "blocked": {"", ""}}[mode]
	if expect == nil {
		panic("bad mode")
	}
	var wg sync.WaitGroup
	for i, ip := range hosts {
		for _, proto := range []string{"udp", "tcp"} {
			for _, port := range []string{"53", "8088"} {
				wg.Go(func() {
					got, err := probe(ip, proto, port)
					want := expect[i]
					if port == "53" && mode != "blocked" {
						want = "dns"
					}
					if (err != nil) != (mode == "blocked") || got != want {
						panic(fmt.Sprintf("%s %s %s %s: got %q err %v want %q", mode, ip, proto, port, got, err, want))
					}
				})
			}
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	got, err := net.DefaultResolver.LookupHost(ctx, "drill.test.")
	if mode == "blocked" {
		if len(got) > 0 || err == nil {
			panic("DNS leaked")
		}
	} else if err != nil || len(got) != 2 {
		panic(fmt.Sprintf("resolver got %v: %v", got, err))
	}
	wg.Wait()
	fmt.Println("PASS", mode, "IPv4 IPv6 TCP UDP DNS/UDP DNS/TCP system resolver")
}

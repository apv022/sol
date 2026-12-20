package main

import (
	"bufio"
	"encoding/binary"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"strings"
	"sync"
	"time"
)

// DNS record types the observer answers or names in its log.
const (
	typeA     = 1
	typeNS    = 2
	typeCNAME = 5
	typeSOA   = 6
	typePTR   = 12
	typeMX    = 15
	typeTXT   = 16
	typeAAAA  = 28
	typeSRV   = 33
	typeOPT   = 41
	typeSVCB  = 64
	typeHTTPS = 65
	typeANY   = 255
)

var typeNames = map[uint16]string{typeA: "A", typeNS: "NS", typeCNAME: "CNAME", typeSOA: "SOA", typePTR: "PTR",
	typeMX: "MX", typeTXT: "TXT", typeAAAA: "AAAA", typeSRV: "SRV", typeOPT: "OPT", typeSVCB: "SVCB", typeHTTPS: "HTTPS", typeANY: "ANY"}

func typeName(t uint16) string {
	if n, ok := typeNames[t]; ok {
		return n
	}
	return fmt.Sprintf("TYPE%d", t)
}

// zone maps a lower-case name (no trailing dot) to its addresses. A key starting
// with "*." matches any name below it. Names not in the zone get NXDOMAIN, which
// is what a real public resolver answers for .sol.
type zone map[string][]netip.Addr

func loadZone(path string) (zone, error) {
	z := zone{}
	if path == "" {
		return z, nil
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) != 2 {
			return nil, fmt.Errorf("zone line %q: want NAME ADDRESS", line)
		}
		a, err := netip.ParseAddr(fields[1])
		if err != nil {
			return nil, fmt.Errorf("zone line %q: %v", line, err)
		}
		name := strings.TrimSuffix(strings.ToLower(fields[0]), ".")
		z[name] = append(z[name], a)
	}
	return z, sc.Err()
}

// lookup returns the addresses for name and whether the name exists.
func (z zone) lookup(name string) ([]netip.Addr, bool) {
	if a, ok := z[name]; ok {
		return a, true
	}
	for i := 0; i < len(name); i++ {
		if name[i] == '.' {
			if a, ok := z["*"+name[i:]]; ok {
				return a, true
			}
		}
	}
	return nil, false
}

// dnsLogger writes one JSON line per query.
type dnsLogger struct {
	mu sync.Mutex
	w  io.Writer
}

type dnsLogEntry struct {
	Time   string `json:"t"`
	Proto  string `json:"proto"`
	Server string `json:"server"`
	Client string `json:"client"`
	Name   string `json:"qname"`
	Type   string `json:"qtype"`
	Rcode  string `json:"rcode"`
}

func (l *dnsLogger) log(e dnsLogEntry) {
	e.Time = time.Now().UTC().Format(time.RFC3339Nano)
	b, _ := json.Marshal(e)
	l.mu.Lock()
	defer l.mu.Unlock()
	l.w.Write(append(b, '\n'))
}

func dnsMain(args []string) error {
	fs := flag.NewFlagSet("dns", flag.ExitOnError)
	listen := fs.String("listen", "", "comma-separated IP addresses to serve port 53 on")
	zonePath := fs.String("zone", "", "zone file: NAME ADDRESS per line")
	logPath := fs.String("log", "", "query log (JSON lines); default stdout")
	fs.Parse(args)
	z, err := loadZone(*zonePath)
	if err != nil {
		return err
	}
	var w io.Writer = os.Stdout
	if *logPath != "" {
		f, err := os.OpenFile(*logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0644)
		if err != nil {
			return err
		}
		defer f.Close()
		w = f
	}
	lg := &dnsLogger{w: w}
	if *listen == "" {
		return errors.New("dns: -listen is required")
	}
	errc := make(chan error, 1)
	for _, ip := range strings.Split(*listen, ",") {
		addr := net.JoinHostPort(strings.TrimSpace(ip), "53")
		pc, err := net.ListenPacket("udp", addr)
		if err != nil {
			return err
		}
		ln, err := net.Listen("tcp", addr)
		if err != nil {
			return err
		}
		go serveUDP(pc, z, lg, errc)
		go serveTCP(ln, z, lg, errc)
	}
	fmt.Println("READY")
	return <-errc
}

func serveUDP(pc net.PacketConn, z zone, lg *dnsLogger, errc chan<- error) {
	buf := make([]byte, 4096)
	for {
		n, from, err := pc.ReadFrom(buf)
		if err != nil {
			errc <- err
			return
		}
		resp, e := answer(buf[:n], z, 1232)
		e.Proto, e.Server, e.Client = "udp", pc.LocalAddr().String(), from.String()
		lg.log(e)
		if resp != nil {
			pc.WriteTo(resp, from)
		}
	}
}

func serveTCP(ln net.Listener, z zone, lg *dnsLogger, errc chan<- error) {
	for {
		c, err := ln.Accept()
		if err != nil {
			errc <- err
			return
		}
		go func() {
			defer c.Close()
			for {
				c.SetDeadline(time.Now().Add(10 * time.Second))
				var hdr [2]byte
				if _, err := io.ReadFull(c, hdr[:]); err != nil {
					return
				}
				msg := make([]byte, binary.BigEndian.Uint16(hdr[:]))
				if _, err := io.ReadFull(c, msg); err != nil {
					return
				}
				resp, e := answer(msg, z, 65535)
				e.Proto, e.Server, e.Client = "tcp", c.LocalAddr().String(), c.RemoteAddr().String()
				lg.log(e)
				if resp == nil {
					return
				}
				out := make([]byte, 2, 2+len(resp))
				binary.BigEndian.PutUint16(out, uint16(len(resp)))
				if _, err := c.Write(append(out, resp...)); err != nil {
					return
				}
			}
		}()
	}
}

// parseName reads a (possibly compressed) domain name at off and returns it in
// lower case without the trailing dot, and the offset after it.
func parseName(msg []byte, off int) (string, int, error) {
	var labels []string
	end := -1
	for jumps := 0; ; {
		if off >= len(msg) {
			return "", 0, errors.New("short name")
		}
		l := int(msg[off])
		switch {
		case l == 0:
			if end < 0 {
				end = off + 1
			}
			return strings.ToLower(strings.Join(labels, ".")), end, nil
		case l&0xC0 == 0xC0:
			if off+1 >= len(msg) || jumps > 10 {
				return "", 0, errors.New("bad pointer")
			}
			if end < 0 {
				end = off + 2
			}
			off = int(binary.BigEndian.Uint16(msg[off:]) & 0x3FFF)
			jumps++
		default:
			if off+1+l > len(msg) {
				return "", 0, errors.New("short label")
			}
			labels = append(labels, string(msg[off+1:off+1+l]))
			off += 1 + l
		}
	}
}

// answer builds the response to one query. It returns a nil response for
// garbage, but always a log entry.
func answer(msg []byte, z zone, maxSize int) ([]byte, dnsLogEntry) {
	e := dnsLogEntry{Rcode: "DROPPED"}
	if len(msg) < 12 || msg[2]&0x80 != 0 || binary.BigEndian.Uint16(msg[4:]) != 1 {
		return nil, e
	}
	name, off, err := parseName(msg, 12)
	if err != nil || off+4 > len(msg) {
		return nil, e
	}
	qtype := binary.BigEndian.Uint16(msg[off:])
	qclass := binary.BigEndian.Uint16(msg[off+2:])
	qend := off + 4
	e.Name, e.Type = name, typeName(qtype)
	edns := binary.BigEndian.Uint16(msg[10:]) > 0 // an OPT record in the additional section

	addrs, exists := z.lookup(name)
	rcode := 0
	var answers [][]byte
	if !exists || qclass != 1 {
		rcode = 3
	} else {
		for _, a := range addrs {
			if (qtype == typeA || qtype == typeANY) && a.Is4() {
				answers = append(answers, rr(typeA, a.AsSlice()))
			}
			if (qtype == typeAAAA || qtype == typeANY) && a.Is6() && !a.Is4In6() {
				answers = append(answers, rr(typeAAAA, a.AsSlice()))
			}
		}
	}
	e.Rcode = map[int]string{0: "NOERROR", 3: "NXDOMAIN"}[rcode]
	if rcode == 0 && len(answers) == 0 {
		e.Rcode = "NODATA"
	}
	out := make([]byte, 12, 512)
	copy(out, msg[:2])
	out[2] = 0x80 | msg[2]&0x79 // QR, copy opcode and RD; not authoritative
	out[3] = 0x80 | byte(rcode) // RA
	binary.BigEndian.PutUint16(out[4:], 1)
	binary.BigEndian.PutUint16(out[6:], uint16(len(answers)))
	out = append(out, msg[12:qend]...)
	for _, a := range answers {
		out = append(out, a...)
	}
	if edns {
		binary.BigEndian.PutUint16(out[10:], 1)
		// Root name, OPT, UDP size 1232, no extended flags, no options.
		out = append(out, 0, 0, typeOPT, 0x04, 0xD0, 0, 0, 0, 0, 0, 0)
	}
	if len(out) > maxSize {
		out = out[:12+qend-12]
		out[2] |= 0x02 // TC
		binary.BigEndian.PutUint16(out[6:], 0)
		binary.BigEndian.PutUint16(out[10:], 0)
	}
	return out, e
}

// rr is an answer record for the question name (compression pointer to offset 12), TTL 30.
func rr(t uint16, data []byte) []byte {
	b := []byte{0xC0, 0x0C, byte(t >> 8), byte(t), 0, 1, 0, 0, 0, 30, byte(len(data) >> 8), byte(len(data))}
	return append(b, data...)
}

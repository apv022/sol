package main

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"net"
	"os"
	"os/signal"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"
)

// probeSize is an RTP header plus 20 ms of G.711 audio, the shape of an ordinary voice call.
const probeSize = 172

func udpEchoMain(args []string) error {
	fs := flag.NewFlagSet("udpecho", flag.ExitOnError)
	listen := fs.String("listen", "", "comma-separated HOST:PORT addresses")
	logPath := fs.String("log", "", "log the first packet of each new source (JSON lines)")
	fs.Parse(args)
	if *listen == "" {
		return errors.New("udpecho: -listen is required")
	}
	var lw io.Writer = io.Discard
	if *logPath != "" {
		f, err := os.OpenFile(*logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0644)
		if err != nil {
			return err
		}
		defer f.Close()
		lw = f
	}
	var mu sync.Mutex
	seen := map[string]bool{}
	errc := make(chan error, 1)
	for _, a := range strings.Split(*listen, ",") {
		pc, err := net.ListenPacket("udp", strings.TrimSpace(a))
		if err != nil {
			return err
		}
		go func() {
			buf := make([]byte, 2048)
			for {
				n, from, err := pc.ReadFrom(buf)
				if err != nil {
					errc <- err
					return
				}
				pc.WriteTo(buf[:n], from)
				mu.Lock()
				if k := pc.LocalAddr().String() + " " + from.String(); !seen[k] {
					seen[k] = true
					b, _ := json.Marshal(map[string]string{"t": time.Now().UTC().Format(time.RFC3339Nano), "server": pc.LocalAddr().String(), "client": from.String()})
					lw.Write(append(b, '\n'))
				}
				mu.Unlock()
			}
		}()
	}
	fmt.Println("READY")
	return <-errc
}

// ProbeResult is the JSON summary udpprobe prints.
type ProbeResult struct {
	Target     string        `json:"target"`
	Local      string        `json:"local"`
	Start      string        `json:"start"`
	End        string        `json:"end"`
	Sent       int           `json:"sent"`
	Received   int           `json:"received"`
	LossPct    float64       `json:"loss_pct"`
	SendErrors int           `json:"send_errors"`
	FirstError string        `json:"first_error,omitempty"`
	RTTMin     float64       `json:"rtt_min_ms"`
	RTTAvg     float64       `json:"rtt_avg_ms"`
	RTTP95     float64       `json:"rtt_p95_ms"`
	RTTMax     float64       `json:"rtt_max_ms"`
	JitterMs   float64       `json:"jitter_ms"`
	Reordered  int           `json:"reordered"`
	Timeline   []ProbeSecond `json:"timeline"`
}

// ProbeSecond counts packets sent in one wall-clock second of the probe and how many came back.
type ProbeSecond struct {
	Second   int `json:"s"`
	Sent     int `json:"sent"`
	Received int `json:"recv"`
}

func udpProbeMain(args []string) error {
	fs := flag.NewFlagSet("udpprobe", flag.ExitOnError)
	target := fs.String("target", "", "IP:PORT of the echo fixture (resolve names with getent first)")
	count := fs.Int("count", 100, "packets to send")
	interval := fs.Duration("interval", 20*time.Millisecond, "send interval")
	wait := fs.Duration("wait", time.Second, "how long to wait for late echoes after the last send")
	fs.Parse(args)
	if *target == "" {
		return errors.New("udpprobe: -target is required")
	}
	// SIGTERM/SIGINT end the flow early and still print the summary, so a long
	// "call" can span several lab steps and be stopped when they are done.
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGTERM, os.Interrupt)
	r := probe(*target, *count, *interval, *wait, stop)
	b, _ := json.Marshal(r)
	fmt.Println(string(b))
	if r.Received == 0 {
		os.Exit(3)
	}
	return nil
}

func probe(target string, count int, interval, wait time.Duration, stop <-chan os.Signal) ProbeResult {
	r := ProbeResult{Target: target, Start: time.Now().UTC().Format(time.RFC3339Nano)}
	conn, err := net.Dial("udp", target)
	if err != nil {
		r.FirstError = err.Error()
		r.Sent, r.LossPct = count, 100
		r.End = time.Now().UTC().Format(time.RFC3339Nano)
		return r
	}
	defer conn.Close()
	r.Local = conn.LocalAddr().String()
	start := time.Now()
	sentAt := make([]time.Time, count)
	got := make([]bool, count)
	var mu sync.Mutex
	var rtts []float64
	var jitter, lastTransit float64
	haveTransit := false
	highest := -1
	done := make(chan struct{})
	go func() {
		defer close(done)
		buf := make([]byte, 2048)
		// One absolute deadline; the sender shortens it to end early. Never re-armed here.
		conn.SetReadDeadline(start.Add(interval*time.Duration(count) + wait + time.Second))
		for {
			n, err := conn.Read(buf)
			now := time.Now()
			if err != nil {
				if ne, ok := err.(net.Error); ok && ne.Timeout() {
					return
				}
				// ICMP errors surface here on a connected socket; keep listening.
				mu.Lock()
				if r.FirstError == "" {
					r.FirstError = "recv: " + err.Error()
				}
				mu.Unlock()
				if now.Sub(start) > interval*time.Duration(count)+wait {
					return
				}
				time.Sleep(interval)
				continue
			}
			if n < 12 {
				continue
			}
			seq := int(binary.BigEndian.Uint32(buf[0:]))
			mu.Lock()
			if seq >= 0 && seq < count && !got[seq] && !sentAt[seq].IsZero() {
				got[seq] = true
				r.Received++
				rtt := float64(now.Sub(sentAt[seq])) / 1e6
				rtts = append(rtts, rtt)
				// RFC 3550 interarrival jitter on the one-way transit proxy (receive minus send time).
				transit := float64(now.Sub(start)-sentAt[seq].Sub(start)) / 1e6
				if haveTransit {
					jitter += (math.Abs(transit-lastTransit) - jitter) / 16
				}
				lastTransit, haveTransit = transit, true
				if seq < highest {
					r.Reordered++
				} else {
					highest = seq
				}
			}
			mu.Unlock()
		}
	}()
	pkt := make([]byte, probeSize)
send:
	for i := 0; i < count; i++ {
		next := start.Add(time.Duration(i) * interval)
		select {
		case <-stop:
			break send
		case <-time.After(time.Until(next)):
		}
		binary.BigEndian.PutUint32(pkt[0:], uint32(i))
		binary.BigEndian.PutUint64(pkt[4:], uint64(time.Now().UnixNano()))
		mu.Lock()
		sentAt[i] = time.Now()
		mu.Unlock()
		if _, err := conn.Write(pkt); err != nil {
			mu.Lock()
			r.SendErrors++
			if r.FirstError == "" {
				r.FirstError = "send: " + err.Error()
			}
			mu.Unlock()
		}
		r.Sent++
	}
	time.Sleep(wait)
	conn.SetReadDeadline(time.Now())
	<-done
	mu.Lock()
	defer mu.Unlock()
	r.End = time.Now().UTC().Format(time.RFC3339Nano)
	r.LossPct = 100 * float64(r.Sent-r.Received) / math.Max(1, float64(r.Sent))
	r.JitterMs = round2(jitter)
	if len(rtts) > 0 {
		sort.Float64s(rtts)
		sum := 0.0
		for _, v := range rtts {
			sum += v
		}
		r.RTTMin, r.RTTMax = round2(rtts[0]), round2(rtts[len(rtts)-1])
		r.RTTAvg = round2(sum / float64(len(rtts)))
		r.RTTP95 = round2(rtts[int(float64(len(rtts)-1)*0.95)])
	}
	secs := map[int]*ProbeSecond{}
	for i := 0; i < r.Sent; i++ {
		s := int(sentAt[i].Sub(start) / time.Second)
		if secs[s] == nil {
			secs[s] = &ProbeSecond{Second: s}
		}
		secs[s].Sent++
		if got[i] {
			secs[s].Received++
		}
	}
	for s := 0; s <= int(interval*time.Duration(count)/time.Second); s++ {
		if p := secs[s]; p != nil {
			r.Timeline = append(r.Timeline, *p)
		}
	}
	return r
}

func round2(v float64) float64 { return math.Round(v*100) / 100 }

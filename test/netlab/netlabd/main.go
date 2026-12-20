// Command netlabd provides the synthetic services of Sol's network acceptance lab
// (test/netlab): a DNS server that logs every query it receives (the "upstream
// observer"), a logging HTTP marker server, a UDP echo fixture with a jitter and
// loss probe, a decoder for Firefox's mozLz4 session files and a read-only
// DevTools screenshot client for Chromium-based browsers.
//
// It is test tooling only. It never runs inside Sol, binds only the addresses it
// is given (inside disposable network namespaces) and has no dependencies beyond
// the standard library. Every log line is one JSON object so the lab scripts can
// grep and count without parsing free text.
package main

import (
	"fmt"
	"os"
)

func main() {
	if len(os.Args) < 2 {
		usage()
	}
	var err error
	switch os.Args[1] {
	case "dns":
		err = dnsMain(os.Args[2:])
	case "http":
		err = httpMain(os.Args[2:])
	case "udpecho":
		err = udpEchoMain(os.Args[2:])
	case "udpprobe":
		err = udpProbeMain(os.Args[2:])
	case "mozlz4":
		err = mozLz4Main(os.Args[2:])
	case "cdpshot":
		err = cdpShotMain(os.Args[2:])
	default:
		usage()
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "netlabd:", err)
		os.Exit(1)
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, `usage: netlabd dns|http|udpecho|udpprobe|mozlz4 [flags]
  dns      -listen ADDR[,ADDR] -zone FILE -log FILE   logging DNS server (UDP and TCP)
  http     -listen ADDR[,ADDR] -log FILE -label TEXT  logging HTTP marker server
  udpecho  -listen ADDR[,ADDR]                        UDP echo
  udpprobe -target IP:PORT -count N -interval D       RTP-like jitter/loss probe (JSON result)
  mozlz4   FILE                                       decode a Firefox session file to JSON
  cdpshot  -endpoint URL -out FILE                    PNG of a Chromium tab (DevTools Page.captureScreenshot)`)
	os.Exit(2)
}

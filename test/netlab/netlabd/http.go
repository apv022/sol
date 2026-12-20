package main

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"html"
	"io"
	"math/big"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"
)

type httpLogEntry struct {
	Time   string `json:"t"`
	Server string `json:"server"`
	Client string `json:"client"`
	Method string `json:"method"`
	Host   string `json:"host"`
	Path   string `json:"path"`
	Agent  string `json:"ua"`
}

// httpMain serves a marker page on every listen address and logs each request.
// The page body contains "NETLAB_MARKER <label>" so a browser screenshot, a
// curl body and the log can all be matched to this server.
func httpMain(args []string) error {
	fs := flag.NewFlagSet("http", flag.ExitOnError)
	listen := fs.String("listen", "", "comma-separated HOST:PORT addresses")
	logPath := fs.String("log", "", "request log (JSON lines); default stdout")
	label := fs.String("label", "public", "marker label in the page")
	useTLS := fs.Bool("tls", false, "serve HTTPS with a throwaway self-signed certificate (like a Proxmox web UI)")
	fs.Parse(args)
	if *listen == "" {
		return errors.New("http: -listen is required")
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
	var mu sync.Mutex
	h := http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		b, _ := json.Marshal(httpLogEntry{Time: time.Now().UTC().Format(time.RFC3339Nano), Server: r.Context().Value(http.LocalAddrContextKey).(net.Addr).String(),
			Client: r.RemoteAddr, Method: r.Method, Host: r.Host, Path: r.URL.RequestURI(), Agent: r.UserAgent()})
		mu.Lock()
		w.Write(append(b, '\n'))
		mu.Unlock()
		if r.URL.Path == "/favicon.ico" {
			http.NotFound(rw, r)
			return
		}
		rw.Header().Set("Content-Type", "text/html; charset=utf-8")
		rw.Header().Set("Cache-Control", "no-store")
		fmt.Fprintf(rw, "<!doctype html><title>NETLAB %s</title><h1 style=\"font-size:48px\">NETLAB_MARKER %s</h1><p>host %s</p><p>src=%s</p>\n",
			html.EscapeString(*label), html.EscapeString(*label), html.EscapeString(r.Host), html.EscapeString(r.RemoteAddr))
	})
	var tcfg *tls.Config
	if *useTLS {
		cert, err := selfSigned()
		if err != nil {
			return err
		}
		tcfg = &tls.Config{Certificates: []tls.Certificate{cert}}
	}
	errc := make(chan error, 1)
	for _, a := range strings.Split(*listen, ",") {
		ln, err := net.Listen("tcp", strings.TrimSpace(a))
		if err != nil {
			return err
		}
		if tcfg != nil {
			ln = tls.NewListener(ln, tcfg)
		}
		go func() { errc <- http.Serve(ln, h) }()
	}
	fmt.Println("READY")
	return <-errc
}

// selfSigned makes a throwaway ECDSA certificate (no names that matter; clients use -k).
func selfSigned() (tls.Certificate, error) {
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return tls.Certificate{}, err
	}
	tpl := &x509.Certificate{SerialNumber: big.NewInt(time.Now().UnixNano()), Subject: pkix.Name{CommonName: "netlab mock"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(24 * time.Hour), DNSNames: []string{"netlab.invalid"}}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &k.PublicKey, k)
	if err != nil {
		return tls.Certificate{}, err
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: k}, nil
}

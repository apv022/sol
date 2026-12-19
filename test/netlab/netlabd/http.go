package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"html"
	"io"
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
		fmt.Fprintf(rw, "<!doctype html><title>NETLAB %s</title><h1 style=\"font-size:48px\">NETLAB_MARKER %s</h1><p>host %s</p>\n",
			html.EscapeString(*label), html.EscapeString(*label), html.EscapeString(r.Host))
	})
	errc := make(chan error, 1)
	for _, a := range strings.Split(*listen, ",") {
		ln, err := net.Listen("tcp", strings.TrimSpace(a))
		if err != nil {
			return err
		}
		go func() { errc <- http.Serve(ln, h) }()
	}
	fmt.Println("READY")
	return <-errc
}

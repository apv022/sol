package main

import (
	"bufio"
	"crypto/rand"
	"crypto/sha1"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

// cdpShotMain saves a PNG of a Chromium tab via the DevTools protocol's
// Page.captureScreenshot. It only reads pixels: it never navigates or runs page
// script. The lab uses it for Brave because, under TCG emulation, Brave's X11
// output can stay blank even though the renderer has produced frames.
func cdpShotMain(args []string) error {
	fs := flag.NewFlagSet("cdpshot", flag.ExitOnError)
	endpoint := fs.String("endpoint", "http://127.0.0.1:9222", "DevTools HTTP endpoint")
	out := fs.String("out", "", "PNG file to write")
	htmlOut := fs.String("html", "", "also write the document's outer HTML here (DOM.getOuterHTML, read-only)")
	wait := fs.Duration("timeout", 30*time.Second, "how long to wait for each answer")
	fs.Parse(args)
	if *out == "" {
		return errors.New("cdpshot: -out is required")
	}
	resp, err := http.Get(*endpoint + "/json/list")
	if err != nil {
		return err
	}
	var tabs []struct {
		Type string `json:"type"`
		WS   string `json:"webSocketDebuggerUrl"`
	}
	err = json.NewDecoder(resp.Body).Decode(&tabs)
	resp.Body.Close()
	if err != nil {
		return err
	}
	ws := ""
	for _, t := range tabs {
		if t.Type == "page" {
			ws = t.WS
			break
		}
	}
	if ws == "" {
		return errors.New("cdpshot: no page target")
	}
	c, err := wsDial(ws)
	if err != nil {
		return err
	}
	defer c.Close()
	r := bufio.NewReader(c)
	call := func(id int, req string) (json.RawMessage, error) {
		c.SetDeadline(time.Now().Add(*wait))
		if err := wsWriteText(c, req); err != nil {
			return nil, err
		}
		for {
			msg, err := wsReadMessage(r)
			if err != nil {
				return nil, err
			}
			var m struct {
				ID     int             `json:"id"`
				Result json.RawMessage `json:"result"`
				Error  *struct {
					Message string `json:"message"`
				} `json:"error"`
			}
			if json.Unmarshal(msg, &m) != nil || m.ID != id {
				continue
			}
			if m.Error != nil {
				return nil, errors.New("cdpshot: " + m.Error.Message)
			}
			return m.Result, nil
		}
	}
	var firstErr error
	if *htmlOut != "" {
		var doc struct {
			Root struct {
				NodeID int `json:"nodeId"`
			} `json:"root"`
		}
		res, err := call(1, `{"id":1,"method":"DOM.getDocument","params":{"depth":0}}`)
		if err == nil && json.Unmarshal(res, &doc) == nil {
			res, err = call(2, fmt.Sprintf(`{"id":2,"method":"DOM.getOuterHTML","params":{"nodeId":%d}}`, doc.Root.NodeID))
			var h struct {
				OuterHTML string `json:"outerHTML"`
			}
			if err == nil && json.Unmarshal(res, &h) == nil {
				err = os.WriteFile(*htmlOut, []byte(h.OuterHTML), 0644)
			}
		}
		firstErr = err
	}
	res, err := call(3, `{"id":3,"method":"Page.captureScreenshot","params":{"format":"png"}}`)
	if err != nil {
		return errors.Join(firstErr, err)
	}
	var shot struct {
		Data string `json:"data"`
	}
	if err := json.Unmarshal(res, &shot); err != nil {
		return err
	}
	png, err := base64.StdEncoding.DecodeString(shot.Data)
	if err != nil {
		return err
	}
	return errors.Join(firstErr, os.WriteFile(*out, png, 0644))
}

// wsDial performs a minimal RFC 6455 client handshake (no extensions) to a ws:// URL.
func wsDial(raw string) (net.Conn, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "ws" {
		return nil, fmt.Errorf("websocket: bad URL %q", raw)
	}
	c, err := net.DialTimeout("tcp", u.Host, 10*time.Second)
	if err != nil {
		return nil, err
	}
	var k [16]byte
	rand.Read(k[:])
	key := base64.StdEncoding.EncodeToString(k[:])
	fmt.Fprintf(c, "GET %s HTTP/1.1\r\nHost: %s\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Key: %s\r\nSec-WebSocket-Version: 13\r\n\r\n", u.RequestURI(), u.Host, key)
	c.SetReadDeadline(time.Now().Add(10 * time.Second))
	br := bufio.NewReader(c)
	status, err := br.ReadString('\n')
	if err != nil || !strings.Contains(status, " 101 ") {
		c.Close()
		return nil, fmt.Errorf("websocket: handshake failed: %q", strings.TrimSpace(status))
	}
	sum := sha1.Sum([]byte(key + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"))
	accept := base64.StdEncoding.EncodeToString(sum[:])
	ok := false
	for {
		line, err := br.ReadString('\n')
		if err != nil {
			c.Close()
			return nil, err
		}
		line = strings.TrimSpace(line)
		if line == "" {
			break
		}
		if k, v, found := strings.Cut(line, ":"); found && strings.EqualFold(k, "Sec-WebSocket-Accept") && strings.TrimSpace(v) == accept {
			ok = true
		}
	}
	if !ok || br.Buffered() > 0 {
		c.Close()
		return nil, errors.New("websocket: bad accept")
	}
	c.SetReadDeadline(time.Time{})
	return c, nil
}

// wsWriteText sends one masked text frame, as clients must.
func wsWriteText(c net.Conn, s string) error {
	p := []byte(s)
	hdr := []byte{0x81}
	switch {
	case len(p) < 126:
		hdr = append(hdr, 0x80|byte(len(p)))
	case len(p) < 1<<16:
		hdr = append(hdr, 0x80|126, byte(len(p)>>8), byte(len(p)))
	default:
		return errors.New("websocket: message too long")
	}
	var mask [4]byte
	rand.Read(mask[:])
	hdr = append(hdr, mask[:]...)
	for i := range p {
		p[i] ^= mask[i%4]
	}
	_, err := c.Write(append(hdr, p...))
	return err
}

// wsReadMessage reads one complete (possibly fragmented) unmasked server message.
func wsReadMessage(r *bufio.Reader) ([]byte, error) {
	var msg []byte
	for {
		var h [2]byte
		if _, err := io.ReadFull(r, h[:]); err != nil {
			return nil, err
		}
		n := uint64(h[1] & 0x7F)
		switch n {
		case 126:
			var b [2]byte
			if _, err := io.ReadFull(r, b[:]); err != nil {
				return nil, err
			}
			n = uint64(binary.BigEndian.Uint16(b[:]))
		case 127:
			var b [8]byte
			if _, err := io.ReadFull(r, b[:]); err != nil {
				return nil, err
			}
			n = binary.BigEndian.Uint64(b[:])
		}
		if n > 64<<20 {
			return nil, errors.New("websocket: frame too large")
		}
		buf := make([]byte, n)
		if _, err := io.ReadFull(r, buf); err != nil {
			return nil, err
		}
		if op := h[0] & 0x0F; op == 0x8 {
			return nil, errors.New("websocket: closed")
		} else if op == 0x9 || op == 0xA {
			continue // ping/pong
		}
		msg = append(msg, buf...)
		if h[0]&0x80 != 0 {
			return msg, nil
		}
	}
}

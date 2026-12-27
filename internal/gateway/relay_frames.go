package gateway

import (
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"io"
	"net"
	"time"
	"unicode/utf8"
)

const maxMessage = 256 << 10

// relayFrames accepts only RFC 6455 text messages containing a Nostr-style
// JSON array. Do not forward a partial message before its aggregate size,
// encoding and framing have been validated. The relay owns event semantics.
func relayFrames(src net.Conn, in io.Reader, dst net.Conn, masked bool) {
	var msg []byte
	var fragmented bool
	var header [8]byte
	var total uint64
	window := time.Now()
	frames := 0
	for {
		src.SetReadDeadline(time.Now().Add(2 * time.Minute))
		if _, err := io.ReadFull(in, header[:2]); err != nil {
			return
		}
		if time.Since(window) >= time.Second {
			window = time.Now()
			frames = 0
		}
		frames++
		fin, op := header[0]&128 != 0, header[0]&15
		if frames > 128 || header[0]&112 != 0 || (header[1]&128 != 0) != masked {
			return
		}
		n := uint64(header[1] & 127)
		switch n {
		case 126:
			if _, err := io.ReadFull(in, header[:2]); err != nil {
				return
			}
			n = uint64(binary.BigEndian.Uint16(header[:]))
			if n < 126 {
				return
			}
		case 127:
			if _, err := io.ReadFull(in, header[:]); err != nil {
				return
			}
			n = binary.BigEndian.Uint64(header[:])
			if n < 65536 {
				return
			}
		}
		if n > maxMessage {
			return
		}
		total += n
		if total > 64<<20 {
			return
		}
		switch op {
		case 0, 1:
			if (op == 0) != fragmented || len(msg)+int(n) > maxMessage {
				return
			}
		case 8, 9, 10:
			if !fin || n > 125 {
				return
			}
		default:
			return
		}
		var mask [4]byte
		if masked {
			if _, err := io.ReadFull(in, mask[:]); err != nil {
				return
			}
		}
		data := make([]byte, n)
		if _, err := io.ReadFull(in, data); err != nil {
			return
		}
		if masked {
			for i := range data {
				data[i] ^= mask[i%4]
			}
		}
		if op < 8 {
			msg = append(msg, data...)
			fragmented = !fin
			if !fin {
				continue
			}
			if !utf8.Valid(msg) || !json.Valid(msg) || !nostrArray(msg) {
				return
			}
			op, data, msg = 1, msg, nil
		} else if op == 8 {
			if len(data) == 1 {
				return
			}
			if len(data) >= 2 {
				code := binary.BigEndian.Uint16(data)
				if !utf8.Valid(data[2:]) || code < 1000 || code == 1004 || code == 1005 || code == 1006 || code > 1014 && code < 3000 || code > 4999 {
					return
				}
			}
		}
		dst.SetWriteDeadline(time.Now().Add(15 * time.Second))
		if !sendFrame(dst, op, data, masked) || op == 8 {
			return
		}
	}
}

func nostrArray(b []byte) bool {
	for _, c := range b {
		switch c {
		case ' ', '\t', '\r', '\n':
			continue
		default:
			return c == '['
		}
	}
	return false
}

func sendFrame(w io.Writer, op byte, data []byte, mask bool) bool {
	h := []byte{128 | op, 0}
	switch {
	case len(data) < 126:
		h[1] = byte(len(data))
	case len(data) <= 65535:
		h[1] = 126
		h = binary.BigEndian.AppendUint16(h, uint16(len(data)))
	default:
		h[1] = 127
		h = binary.BigEndian.AppendUint64(h, uint64(len(data)))
	}
	if mask {
		h[1] |= 128
		var key [4]byte
		rand.Read(key[:])
		h = append(h, key[:]...)
		for i := range data {
			data[i] ^= key[i%4]
		}
	}
	if _, err := w.Write(h); err != nil {
		return false
	}
	if len(data) == 0 {
		return true
	}
	_, err := w.Write(data)
	return err == nil
}

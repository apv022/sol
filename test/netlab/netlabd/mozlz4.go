package main

import (
	"encoding/binary"
	"errors"
	"os"
)

// mozLz4Main decodes a Firefox session store file (sessionstore.jsonlz4 or
// sessionstore-backups/recovery.jsonlz4) so the lab can read each tab's final
// URL and title without automating the browser.
func mozLz4Main(args []string) error {
	if len(args) != 1 {
		return errors.New("mozlz4: want one file")
	}
	b, err := os.ReadFile(args[0])
	if err != nil {
		return err
	}
	out, err := decodeMozLz4(b)
	if err != nil {
		return err
	}
	_, err = os.Stdout.Write(out)
	return err
}

// decodeMozLz4 reads Mozilla's framing: the magic "mozLz40\0", the decoded size
// as a little-endian uint32, then one raw LZ4 block.
func decodeMozLz4(b []byte) ([]byte, error) {
	if len(b) < 12 || string(b[:8]) != "mozLz40\x00" {
		return nil, errors.New("not a mozLz4 file")
	}
	size := binary.LittleEndian.Uint32(b[8:])
	if size > 256<<20 {
		return nil, errors.New("mozLz4: implausible size")
	}
	return lz4Block(b[12:], int(size))
}

// lz4Block decompresses one LZ4 block (the format in lz4's doc/lz4_Block_format.md).
func lz4Block(src []byte, size int) ([]byte, error) {
	dst := make([]byte, 0, size)
	bad := errors.New("lz4: corrupt block")
	for i := 0; i < len(src); {
		token := src[i]
		i++
		lit := int(token >> 4)
		if lit == 15 {
			for {
				if i >= len(src) {
					return nil, bad
				}
				v := src[i]
				i++
				lit += int(v)
				if v != 255 {
					break
				}
			}
		}
		if i+lit > len(src) {
			return nil, bad
		}
		dst = append(dst, src[i:i+lit]...)
		i += lit
		if i == len(src) {
			break // the last sequence has literals only
		}
		if i+2 > len(src) {
			return nil, bad
		}
		off := int(binary.LittleEndian.Uint16(src[i:]))
		i += 2
		if off == 0 || off > len(dst) {
			return nil, bad
		}
		n := int(token&15) + 4
		if token&15 == 15 {
			for {
				if i >= len(src) {
					return nil, bad
				}
				v := src[i]
				i++
				n += int(v)
				if v != 255 {
					break
				}
			}
		}
		start := len(dst) - off
		for k := 0; k < n; k++ { // byte by byte: matches may overlap their own output
			dst = append(dst, dst[start+k])
		}
		if len(dst) > size {
			return nil, bad
		}
	}
	if len(dst) != size {
		return nil, bad
	}
	return dst, nil
}

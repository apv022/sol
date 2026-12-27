// Package hosting prepares constrained, operator-managed ingress configurations.
// It never creates router identities, starts listeners or publishes anything.
package hosting

import (
	"crypto/sha256"
	"crypto/sha3"
	"encoding/base32"
	"encoding/binary"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// PlanInfo names one private HTTP socket and instructions for its router.
type PlanInfo struct {
	Socket       string
	Instructions string
}

var slug = regexp.MustCompile(`^[a-z][a-z0-9-]{0,39}$`)
var safePath = regexp.MustCompile(`^/[A-Za-z0-9_./-]+$`)
var b32 = base32.StdEncoding.WithPadding(base32.NoPadding)

func validAddress(network, address string) bool {
	suffix, n := ".onion", 35
	if network == "i2p" {
		suffix, n = ".b32.i2p", 32
	}
	label, ok := strings.CutSuffix(address, suffix)
	if !ok || len(label) != b32.EncodedLen(n) {
		return false
	}
	data, err := b32.DecodeString(strings.ToUpper(label))
	if err != nil || len(data) != n || strings.ToLower(b32.EncodeToString(data)) != label {
		return false
	}
	if network == "i2p" {
		return true
	}
	sum := sha3.Sum256(slices.Concat([]byte(".onion checksum"), data[:32], []byte{3}))
	return data[34] == 3 && slices.Equal(data[32:34], sum[:2])
}

// Plan validates a pinned destination or, for an empty address, previews setup.
// Reuse the same opaque ID and exact address on restart. Retire IDs on removal.
func Plan(dir, id, network, address string) (PlanInfo, error) {
	if !slug.MatchString(id) || !safePath.MatchString(dir) || filepath.Clean(dir) != dir {
		return PlanInfo{}, errors.New("expected a clean absolute profile path and route ID")
	}
	if network != "onion" && network != "i2p" {
		return PlanInfo{}, errors.New("unsupported router")
	}
	if address != "" && !validAddress(network, address) {
		return PlanInfo{}, errors.New("invalid pinned router address")
	}
	ext := ".tor"
	if network == "i2p" {
		ext = ".i2p"
	}
	socket := filepath.Join(dir, "ingress", id+ext)
	if len(socket) > 103 {
		return PlanInfo{}, errors.New("profile path too long for a private Unix socket")
	}
	note := "Setup only. Pin the verified router address in Sol before enabling."
	if address != "" {
		note = "Verify the existing router identity matches " + address + " before enabling."
	}
	note += " Stop on missing keys or mismatch. Restore the original keys from backup."
	if network == "onion" {
		return PlanInfo{socket, fmt.Sprintf("%s\nTor torrc (existing private service directory):\nHiddenServiceDir %s\nHiddenServiceVersion 3\nHiddenServicePort 80 unix:%s", note, filepath.Join(dir, "router-keys", id), socket)}, nil
	}
	// Isolate each bridge on its own loopback tuple. Binding must fail on
	// conflicts. No shared listener, dynamic port selection or host override.
	h := sha256.Sum256([]byte(socket))
	host := fmt.Sprintf("127.%d.%d.%d", 1+int(h[0])%254, h[1], 1+int(h[2])%254)
	port := 49152 + binary.BigEndian.Uint16(h[3:5])%16384
	return PlanInfo{socket, fmt.Sprintf(`%s
Use only in a private Linux network namespace shared by i2pd and the bridge. Stop on any bind error.
Bridge:
socat TCP4-LISTEN:%d,bind=%s,range=127.0.0.1/32,fork,max-children=32 UNIX-CONNECT:%s
i2pd tunnels.conf:
[sol-%s]
type = server
host = %s
port = %d
inport = 80
address = 127.0.0.1
enableuniquelocal = false
keys = sol-%s.dat`, note, port, host, socket, id, host, port, id)}, nil
}

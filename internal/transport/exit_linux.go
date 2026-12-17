//go:build linux && sol_exit_lab

package transport

import (
	"crypto/ecdh"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"io"
	"net"
	"sync"
	"time"

	"golang.zx2c4.com/wireguard/device"
	"golang.zx2c4.com/wireguard/tun"
)

// exitPackets carries one WireGuard peer over the already authenticated Sol
// stream. The synthetic UDP address is internal to packetBind. No UDP socket
// is opened and no traffic can switch to another endpoint.
type exitPackets struct {
	net.Conn
	mu    sync.Mutex
	valid func() bool
	done  chan struct{}
	once  sync.Once
}

func (p *exitPackets) LocalAddr() net.Addr { return &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 1} }
func (p *exitPackets) Close() error {
	p.once.Do(func() { close(p.done); p.Conn.Close() })
	return nil
}
func (p *exitPackets) ReadFrom(buf []byte) (int, net.Addr, error) {
	var size [2]byte
	if _, err := io.ReadFull(p.Conn, size[:]); err != nil {
		p.Close()
		return 0, nil, net.ErrClosed
	}
	n := int(binary.BigEndian.Uint16(size[:]))
	if n == 0 || n > len(buf) || n > 2048 {
		p.Close()
		return 0, nil, net.ErrClosed
	}
	if _, err := io.ReadFull(p.Conn, buf[:n]); err != nil || !p.valid() {
		p.Close()
		return 0, nil, net.ErrClosed
	}
	return n, p.LocalAddr(), nil
}
func (p *exitPackets) WriteTo(b []byte, _ net.Addr) (int, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.valid() || len(b) > 2048 {
		p.Close()
		return 0, net.ErrClosed
	}
	packet := binary.BigEndian.AppendUint16(nil, uint16(len(b)))
	if _, err := p.Conn.Write(append(packet, b...)); err != nil {
		p.Close()
		return 0, err
	}
	return len(b), nil
}

// ExitTunnel creates an ephemeral transit device with symmetric session-bound
// public key exchange. Only the client accepts public sources on the tunnel.
func ExitTunnel(c net.Conn, anchor bool, valid func() bool) (*device.Device, <-chan struct{}, error) {
	if !valid() {
		return nil, nil, errors.New("exit session retired")
	}
	k, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return nil, nil, err
	}
	_ = c.SetDeadline(time.Now().Add(12 * time.Second))
	if _, err = c.Write(k.PublicKey().Bytes()); err != nil {
		return nil, nil, err
	}
	var public [32]byte
	if _, err = io.ReadFull(c, public[:]); err != nil {
		return nil, nil, err
	}
	pub, err := ecdh.X25519().NewPublicKey(public[:])
	if err != nil {
		return nil, nil, err
	}
	if _, err = k.ECDH(pub); err != nil {
		return nil, nil, err
	}
	_ = c.SetDeadline(time.Time{})
	iface, err := tun.CreateTUN("sole0", 1280)
	if err != nil {
		return nil, nil, err
	}
	pc := &exitPackets{Conn: c, valid: valid, done: make(chan struct{})}
	bind := &packetBind{open: func() (net.PacketConn, error) { return pc, nil }}
	dev := device.NewDevice(iface, bind, device.NewLogger(device.LogLevelSilent, ""))
	allowed := "allowed_ip=0.0.0.0/0\nallowed_ip=::/0\n"
	if anchor {
		allowed = "allowed_ip=10.90.0.2/32\nallowed_ip=fd90::2/128\n"
	}
	err = dev.IpcSet("private_key=" + hex.EncodeToString(k.Bytes()) + "\npublic_key=" + hex.EncodeToString(public[:]) + "\nendpoint=127.0.0.1:1\n" + allowed)
	if err == nil {
		err = dev.Up()
	}
	if err != nil {
		dev.Close()
		return nil, nil, errors.New("could not start exit tunnel")
	}
	return dev, pc.done, nil
}

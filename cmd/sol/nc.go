package main

import (
	"context"
	"errors"
	"io"
	"os"
	"strconv"

	"github.com/apv022/sol/internal/daemon"
)

// ncCmd is `sol nc <host> <port>`: stdin and stdout become a TCP connection to host:port on my
// Solnet (a .sol name or an address in my /48), through the daemon's user-space stack. It is
// meant as an ssh ProxyCommand (ssh -o ProxyCommand='sol nc %h %p' laptop-xxxx.sol), so ssh's
// own host-key check still decides whom it trusts. End of stdin is passed on as a half-close;
// it exits when the far side closes.
func ncCmd(ctx context.Context, c *daemon.Client, args []string) error {
	if len(args) != 2 {
		return errors.New("usage: sol nc <host> <port>   (host: a .sol name or Solnet address of one of your devices)")
	}
	port, err := strconv.Atoi(args[1])
	if err != nil || port < 1 || port > 65535 {
		return errors.New("sol nc: port must be 1-65535")
	}
	conn, err := c.Stream(ctx, daemon.SolnetConnectPath, map[string]any{"host": args[0], "port": port})
	if err != nil {
		return err
	}
	defer conn.Close()
	go func() {
		if _, err := io.Copy(conn, os.Stdin); err == nil {
			_ = daemon.CloseWrite(conn)
		} else {
			conn.Close()
		}
	}()
	_, err = io.Copy(os.Stdout, conn)
	return err
}

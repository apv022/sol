package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"

	"github.com/apv022/sol/internal/daemon"
)

// sshService is the name of the port-sharing service a device offers for SSH. Who may use it is
// the offering person's own policy (sol service add ssh 22 --with PERSON); whether and how a
// login succeeds is that machine's sshd policy. Sol only carries the bytes.
const sshService = "ssh"

// sshCmd is `sol ssh [user@]person [ssh arguments...]`: it opens a tunnel to the person's "ssh"
// service, runs the system ssh through it and closes the tunnel again if it opened it. The host
// key is pinned per person (HostKeyAlias), not per local port, so known_hosts keeps working
// whatever port the tunnel got.
func sshCmd(ctx context.Context, c *daemon.Client, args []string) error {
	if len(args) == 0 || strings.HasPrefix(args[0], "-") {
		return errors.New("usage: sol ssh [user@]person [ssh arguments...]")
	}
	user, who := "", args[0]
	if u, p, ok := strings.Cut(who, "@"); ok {
		user, who = u+"@", p
	}
	ids, err := resolvePeople(ctx, c, []string{who})
	if err != nil {
		return err
	}
	bin, err := exec.LookPath("ssh")
	if err != nil {
		return errors.New("sol ssh needs the ssh client installed (OpenSSH)")
	}
	var before []daemon.TunnelInfo
	if err := c.Do(ctx, "GET", "/admin/v1/tunnels", nil, &before); err != nil {
		return err
	}
	existed := false
	for _, t := range before {
		existed = existed || t.Person == ids[0] && t.Service == sshService
	}
	var t daemon.TunnelInfo
	if err := c.Do(ctx, "POST", "/admin/v1/tunnels", map[string]any{"person": ids[0], "service": sshService, "port": 0}, &t); err != nil {
		return fmt.Errorf("%w\n(they allow it by running: sol service add ssh 22 --with <you>; their sshd decides who may log in)", err)
	}
	closeTunnel := func() {
		if !existed {
			c.Do(context.Background(), "DELETE", "/admin/v1/tunnels/"+t.ID, nil, nil)
		}
	}
	_, port, _ := strings.Cut(t.Addr, ":")
	if _, err := strconv.Atoi(port); err != nil {
		closeTunnel()
		return fmt.Errorf("unexpected tunnel address %q", t.Addr)
	}
	argv := append([]string{"-p", port, "-o", "HostKeyAlias=sol-" + ids[0], user + "127.0.0.1"}, args[1:]...)
	cmd := exec.CommandContext(ctx, bin, argv...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	err = cmd.Run()
	closeTunnel()
	var ee *exec.ExitError
	if errors.As(err, &ee) { // ssh's own exit status (the remote command's) is the answer
		os.Exit(ee.ExitCode())
	}
	return err
}

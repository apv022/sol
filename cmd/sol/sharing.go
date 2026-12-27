package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"net/url"
	"os"

	"github.com/apv022/sol/internal/cli"
	"github.com/apv022/sol/internal/daemon"
)

const sharingHelp = `sol service add NAME PORT [--http] [--with PERSON ...]
sol service list
sol service edit NAME [--port N] [--http=true|false] [--with PERSON ... | --clear-people]
sol service remove NAME
sol tunnel open PERSON SERVICE [--port N]
sol tunnel list
sol tunnel close ID

Use --dir DIR and --json on any command. Use sol people --json for IDs and
petnames. Each --with names one contact. Together they REPLACE the audience.
Omit --with to keep existing grants on edit. --clear-people revokes them all.
Your paired devices may still reach registered services via Solnet.
Review routes and contacts before changing the port. Keep application login
enabled. Tunnel open listens on loopback. Omit --port for a free port.`

func onionCmd(args []string) int {
	const help = `sol onion list
sol onion host --name NAME --port PORT [--onion-port N]
sol onion remove --name NAME

Raw public Tor ports allow anyone with the address. Require application login.
Removal destroys the address permanently. Use sol console instead for scoped
HTTP and relay routes. Uses sol do sol.onions.<action> with --json, --dir DIR,
--dry-run and generated action --help.`
	if len(args) == 0 || args[0] == "--help" || args[0] == "-h" {
		fmt.Println(help)
		return cli.ExitOK
	}
	switch args[0] {
	case "list", "host", "remove":
		return runActionCmd(append([]string{"sol.onions." + args[0]}, args[1:]...), true)
	}
	fmt.Fprintln(os.Stderr, help)
	return cli.ExitUsage
}

// Register only flags relevant to the operation. Silently ignoring an audience
// or target flag could leave a port open to unintended contacts.
func sharingCmd(group string, args []string) error {
	if len(args) == 0 || args[0] == "--help" || args[0] == "-h" {
		fmt.Println(sharingHelp)
		return nil
	}
	cmd := group + " " + args[0]
	fs := flag.NewFlagSet("sol "+cmd, flag.ContinueOnError)
	fs.Usage = func() { fmt.Fprintln(fs.Output(), sharingHelp) }
	dir := fs.String("dir", daemon.DefaultDir(), "data directory")
	jsonOut := fs.Bool("json", false, "print JSON")
	var people list
	var web, clear bool
	var port int
	switch cmd {
	case "service edit", "service add":
		fs.BoolVar(&web, "http", false, "web service")
		fs.Var(&people, "with", "contact ID or petname")
		if cmd == "service edit" {
			fs.BoolVar(&clear, "clear-people", false, "revoke contacts")
			fs.IntVar(&port, "port", 0, "new service port")
		}
	case "tunnel open":
		fs.IntVar(&port, "port", 0, "loopback port")
	case "service list", "service remove", "tunnel list", "tunnel close":
	default:
		return errors.New(sharingHelp)
	}
	if err := parseAnywhere(fs, args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if (cmd == "service list" || cmd == "tunnel list") && fs.NArg() != 0 {
		return errors.New(sharingHelp)
	}
	if os.Getenv("SOL_AGENT_KEY") != "" || os.Getenv("SOL_APP_TOKEN") != "" {
		return errors.New("sharing requires the local owner on this device")
	}
	c, err := daemon.ConnectLocal(*dir)
	if err != nil {
		return err
	}
	ctx := context.Background()
	if cmd != "service edit" {
		return portCmd(ctx, c, cmd, fs.Args(), *jsonOut, web, people, port)
	}
	var patch daemon.ServicePatch
	fs.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "port":
			patch.Port = &port
		case "http":
			patch.HTTP = &web
		}
	})
	audience := clear || len(people) > 0
	if fs.NArg() != 1 || (clear && len(people) > 0) || (!audience && patch.Port == nil && patch.HTTP == nil) {
		return errors.New(sharingHelp)
	}
	var services []daemon.Service
	if err := c.Do(ctx, "GET", "/admin/v1/services", nil, &services); err != nil {
		return err
	}
	name := fs.Arg(0)
	for i := range services {
		if services[i].Name == name {
			patch.Expected = &services[i]
			break
		}
	}
	if patch.Expected == nil {
		return fmt.Errorf("no service %q", name)
	}
	if audience {
		ids, err := resolvePeople(ctx, c, people)
		if err != nil {
			return err
		}
		patch.People = &ids
	}
	var updated daemon.Service
	if err := c.Do(ctx, "PATCH", "/admin/v1/services/"+url.PathEscape(name), patch, &updated); err != nil {
		return err
	}
	return serviceReceipt(updated, *jsonOut)
}

func serviceReceipt(s daemon.Service, asJSON bool) error {
	if asJSON {
		return printJSON(s)
	}
	fmt.Printf("Sharing 127.0.0.1:%d as %s with %d people.\n", s.Port, s.Name, len(s.People))
	return nil
}

package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"strings"
	"time"

	"github.com/apv022/sol/internal/daemon"
)

const anchorUsage = `sol anchor setup [--apply | --review]
sol anchor status
sol anchor offer [--subnets PRIVATE_CIDR,...]
sol anchor authorize --device DEVICE_ID
sol anchor revoke --device DEVICE_ID
sol anchor unoffer
Use --dir DIR to select the local daemon. Changes support --dry-run and --json.
Offering subnets shares them with ALL authorized exit devices.
Revoke removes exactly one device grant.`

func anchorCmd(args []string) error {
	if len(args) == 0 || args[0] == "--help" {
		fmt.Println(anchorUsage)
		return nil
	}
	op := args[0]
	if op == "setup" {
		return anchorSetup(args[1:])
	}
	f := flag.NewFlagSet("anchor "+op, flag.ContinueOnError)
	dir := f.String("dir", daemon.DefaultDir(), "local data directory")
	dry := f.Bool("dry-run", false, "preview")
	asJSON := f.Bool("json", false, "JSON output")
	var device, subnets string

	switch op {
	case "authorize", "revoke":
		f.StringVar(&device, "device", "", "paired device ID")
	case "offer":
		f.StringVar(&subnets, "subnets", "", "comma-separated private subnets")
	case "unoffer", "status":
	default:
		return errors.New(anchorUsage)
	}
	if err := f.Parse(args[1:]); err != nil {
		return err
	}
	if f.NArg() != 0 || (op == "authorize" || op == "revoke") && device == "" {
		return errors.New(anchorUsage)
	}
	st, err := daemon.Running(*dir)
	if err != nil {
		return fmt.Errorf("start the local daemon first: %w", err)
	}
	if err := anchorVersion(st.Version); err != nil {
		return err
	}
	c, err := daemon.Connect(*dir)
	if err != nil {
		return err
	}
	a := map[string]string{"operation": op}
	if device != "" {
		a["device"] = device
	}
	if subnets != "" {
		a["subnets"] = subnets
		a["share_subnets"] = "all"
		if !*asJSON {
			fmt.Printf("Share these private subnets with ALL authorized exit devices, including future grants: %q\n", subnets)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	var reply json.RawMessage
	if err := c.Do(ctx, "POST", "/admin/v1/actions/call", map[string]any{"action": "sol.solnet.exit", "args": a, "dry_run": *dry}, &reply); err != nil {
		return err
	}
	if *asJSON || *dry {
		fmt.Println(string(reply))
		return nil
	}
	var result struct {
		Serve struct {
			Anchor, Offer, Available bool
			LegacySubnets            bool `json:"legacy_subnets"`
			Unavailable              string
			HomeLAN                  []string `json:"home_lan"`
			Clients                  []struct {
				Device, Name string
				Connected    bool
				HomeLAN      bool `json:"home_lan"`
			}
		}
	}
	if err := json.Unmarshal(reply, &result); err != nil {
		return err
	}
	s := result.Serve
	fmt.Printf("Signed Anchor role %t · Ready %t · Offer %t\n", s.Anchor, s.Available, s.Offer)
	if !s.Anchor {
		fmt.Println("An administrator must mark this device as an Anchor first.")
	}
	if !s.Available {
		fmt.Printf("%s. Run sol anchor setup to review prerequisites.\n", s.Unavailable)
	}
	if s.LegacySubnets {
		fmt.Println("Legacy subnets are paused. Review and re-offer subnets to share them with ALL authorized exit devices.")
	}
	if len(s.HomeLAN) > 0 {
		fmt.Println("Shared with every authorized exit device", strings.Join(s.HomeLAN, ", "))
	}
	if len(s.Clients) == 0 {
		fmt.Println("No authorized devices. Use sol do sol.devices.list to find a device ID.")
	}
	for _, v := range s.Clients {
		fmt.Printf("%q %s · LAN %t · Connected %t\n", v.Name, v.Device, v.HomeLAN, v.Connected)
	}
	return nil
}

func anchorVersion(running string) error {
	if running == "" || running != daemon.Version {
		return fmt.Errorf("installed Sol %s differs from running Sol %q. Run sol restart with the same data directory before managing this Anchor", daemon.Version, running)
	}
	return nil
}

package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/apv022/sol/internal/daemon"
	"github.com/apv022/sol/sdk/go/cliupdate"
)

func updateCmd(args []string) error {
	fs := flag.NewFlagSet("sol update", flag.ContinueOnError)
	check := fs.Bool("check", false, "verify without installing")
	app := fs.String("app", "", "installed Sol app ID")
	dir := fs.String("dir", daemon.DefaultDir(), "local daemon directory for --app")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return errors.New("usage: sol update [--check] [--app ID]")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	if *app == "" {
		return cliupdate.Run(ctx, "sol", daemon.Version, args, os.Stdout)
	}
	switch *app {
	case "raygent", "raychat", "solcrypt":
	default:
		return errors.New("use sol update for built-ins, or sol do sol.apps.updates for followed channels")
	}
	c, err := daemon.ConnectLocal(*dir)
	if err != nil {
		return err
	}
	var rows []struct{ ID, Installed, Available, Offer, Status string }
	if err = c.Do(ctx, "POST", "/admin/v1/updates/check", struct{}{}, &rows); err != nil {
		return err
	}
	for _, r := range rows {
		if r.ID != *app {
			continue
		}
		if r.Status == "up to date" {
			fmt.Println(r.ID, r.Installed, r.Status)
			return nil
		}
		if r.Status != "available" || r.Offer == "" {
			return fmt.Errorf("%s: %s", r.ID, r.Status)
		}
		if cmp, err := cliupdate.Compare(r.Available, r.Installed); err != nil || cmp <= 0 {
			return errors.New("no newer stable app release")
		}
		if *check {
			fmt.Println(r.ID, r.Available, "available")
			return nil
		}
		var result struct{ Status string }
		if err = c.Do(ctx, "POST", "/admin/v1/updates/install", map[string]string{"id": r.ID, "offer": r.Offer}, &result); err != nil {
			return err
		}
		if result.Status != "installed" {
			return fmt.Errorf("installation not confirmed: %s", result.Status)
		}
		fmt.Println("Updated local Sol app", r.ID, "to", r.Available)
		return nil
	}
	return fmt.Errorf("%s is not installed in this local Sol", *app)
}

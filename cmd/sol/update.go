package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/apv022/sol/internal/daemon"
	"github.com/apv022/sol/sdk/go/cliupdate"
	"github.com/apv022/sol/sdk/go/sol"
)

func updateCmd(args []string) error {
	fs := flag.NewFlagSet("sol update", flag.ContinueOnError)
	check := fs.Bool("check", false, "verify without installing")
	apps := fs.Bool("apps", false, "check or update all installed local apps, excluding Sol itself")
	app := fs.String("app", "", "installed Sol app ID")
	dir := fs.String("dir", daemon.DefaultDir(), "local daemon directory for --app or --apps")
	if err := fs.Parse(args); err != nil {
		return err
	}
	var invalid bool
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "apps" && !*apps || f.Name == "app" && (*apps || *app == "") {
			invalid = true
		}
	})
	if fs.NArg() != 0 || invalid {
		return errors.New("usage: sol update [--check] [--app ID | --apps]")
	}
	if *apps {
		return updateApps(*dir, *check)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	if *app == "" {
		return cliupdate.Run(ctx, "sol", daemon.Version, args, os.Stdout)
	}
	if *app == "sol" || !sol.ValidAppID(*app) {
		return errors.New("select an installed app")
	}
	if os.Getenv("SOL_AGENT_KEY") != "" || os.Getenv("SOL_APP_TOKEN") != "" {
		return errors.New("run from a local administrator shell")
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
	id := *app
	var installed []daemon.AppInfo
	if err = c.Do(ctx, "GET", "/admin/v1/apps", nil, &installed); err != nil {
		return err
	}
	for _, a := range installed {
		if a.ID != id {
			continue
		}
		if a.External {
			return errors.New("use the connected app's installer")
		}
		mode := "apply"
		if *check {
			mode = "check"
		}
		var result daemon.InstalledUpdateResult
		if err = c.Do(ctx, "POST", "/admin/v1/updates/installed/"+id, daemon.InstalledUpdateRequest{Version: a.Version, Channel: a.Channel, Mode: mode}, &result); err != nil {
			return err
		}
		if result.Status == "skipped" {
			return errors.New(result.Detail)
		}
		fmt.Println(strings.TrimSpace(id + " " + result.Status + " " + result.Detail))
		return nil
	}
	return fmt.Errorf("%s is not installed in this local Sol", id)
}

// updateApps takes one local inventory and gives each independent update
// its own deadline. Never expand the selection while a batch is running.
func updateApps(dir string, check bool) error {
	if os.Getenv("SOL_AGENT_KEY") != "" || os.Getenv("SOL_APP_TOKEN") != "" {
		return errors.New("run from a local administrator shell")
	}
	c, err := daemon.ConnectLocal(dir)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	var apps []daemon.AppInfo
	err = c.Do(ctx, "GET", "/admin/v1/apps", nil, &apps)
	cancel()
	if err != nil {
		return err
	}
	slices.SortFunc(apps, func(a, b daemon.AppInfo) int { return strings.Compare(a.ID, b.ID) })
	mode := "apply"
	if check {
		mode = "check"
	}
	incomplete := 0
	for _, a := range apps {
		fmt.Printf("%s %s: ", a.ID, a.Version)
		if strings.HasPrefix(a.Exec, "builtin:") {
			fmt.Println("built-in, updates with Sol")
			continue
		}
		req := daemon.InstalledUpdateRequest{Version: a.Version, Channel: a.Channel, Mode: mode}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		var result daemon.InstalledUpdateResult
		err := c.Do(ctx, "POST", "/admin/v1/updates/installed/"+a.ID, req, &result)
		cancel()
		switch {
		case err != nil:
			fmt.Println("failed:", err)
			incomplete++
		case result.Status == "skipped":
			fmt.Println("skipped:", result.Detail)
			incomplete++
		case result.Status == "up to date" || result.Status == "available" && check || result.Status == "updated" && !check:
			fmt.Println(strings.TrimSpace(result.Status + " " + result.Detail))
		default:
			fmt.Println("failed: unexpected daemon response")
			incomplete++
		}
	}
	if len(apps) == 0 {
		fmt.Println("No installed apps.")
	}
	if incomplete > 0 {
		return fmt.Errorf("%d local app(s) skipped or failed", incomplete)
	}
	return nil
}

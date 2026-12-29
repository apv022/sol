// Package builtins registers Sol's first-party apps (Files, Notes, Tasks, Calendar, Photos, Sol Nostr) with the app host, so the
// sol binary can run them as "builtin:<name>" apps. Each runner talks to the daemon only through
// the app API, exactly like a third-party app: it builds a sol.Client from the Env the host
// passes (never from the daemon's internals) and serves on Env.Listen.
package builtins

import (
	"context"
	"encoding/json"
	"log"
	"os"
	"runtime"

	"github.com/apv022/sol-calendar"
	"github.com/apv022/sol-files"
	"github.com/apv022/sol-nostr"
	"github.com/apv022/sol-notes"
	"github.com/apv022/sol-photos"
	"github.com/apv022/sol-tasks"
	"github.com/apv022/sol/internal/apphost"
	"github.com/apv022/sol/sdk/go/sol"
)

// All returns every builtin app by name.
func All() map[string]apphost.Builtin {
	return map[string]apphost.Builtin{
		"files":    {Manifest: legacyAndroid(files.ManifestJSON, "share-file"), Icons: files.Icons(), Run: runFiles, RecoveryPlan: files.RecoveryPlan},
		"nostr":    {Manifest: nostr.ManifestJSON, Icons: nostr.Icons(), Run: runNostr},
		"notes":    {Manifest: legacyAndroid(notes.ManifestJSON, "microphone"), Icons: notes.Icons(), Run: runNotes},
		"photos":   {Manifest: legacyAndroid(photos.ManifestJSON, "media-backup"), Icons: photos.Icons(), Run: runPhotos},
		"tasks":    {Manifest: tasks.ManifestJSON, Icons: tasks.Icons(), Run: runTasks, RecoveryField: tasks.RecoveryField},
		"calendar": {Manifest: calendar.ManifestJSON, Icons: calendar.Icons(), Run: runCalendar, RecoveryField: calendar.RecoveryField},
	}
}

// legacyAndroid supplies a declaration at packaging time only for older
// bundled sources. An explicit declaration (even an empty one) wins. No
// permissions are granted here. Retire when both upstream manifests opt in.
func legacyAndroid(raw []byte, feature string) []byte {
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil || fields == nil || fields["android"] != nil {
		return raw
	}
	fields["android"], _ = json.Marshal([]string{feature})
	out, err := json.Marshal(fields)
	if err != nil {
		return raw
	}
	return out
}

// logf is the apps' diagnostics sink: stderr, which the host forwards to its log.
var logf = log.New(os.Stderr, "", 0).Printf

func runFiles(ctx context.Context, env apphost.Env) error {
	api, err := sol.New(env.API, env.Token)
	if err != nil {
		return err
	}
	ln, err := apphost.Listen(env.Listen)
	if err != nil {
		return err
	}
	role := files.RoleDesktop
	// The pinned Files app uses Role solely as a storage profile. This one
	// keeps Notes and honours explicit pins before reconciling the tree.
	if onAndroid() || env.FilesOnOpen {
		role = files.RoleAndroid
	}
	return files.New(api, files.Config{Root: env.Files, DataDir: env.Data, Listener: ln, Logf: logf, Role: role}).Run(ctx)
}

func runNotes(ctx context.Context, env apphost.Env) error {
	api, err := sol.New(env.API, env.Token)
	if err != nil {
		return err
	}
	ln, err := apphost.Listen(env.Listen)
	if err != nil {
		return err
	}
	return notes.New(api, notes.Config{Root: env.Files, DataDir: env.Data, Listener: ln, Logf: logf}).Run(ctx)
}

func runTasks(ctx context.Context, env apphost.Env) error {
	api, err := sol.New(env.API, env.Token)
	if err != nil {
		return err
	}
	ln, err := apphost.Listen(env.Listen)
	if err != nil {
		return err
	}
	return tasks.New(api, tasks.Config{DataDir: env.Data, Listener: ln, Logf: logf}).Run(ctx)
}

func runCalendar(ctx context.Context, env apphost.Env) error {
	api, err := sol.New(env.API, env.Token)
	if err != nil {
		return err
	}
	ln, err := apphost.Listen(env.Listen)
	if err != nil {
		return err
	}
	return calendar.New(api, calendar.Config{DataDir: env.Data, Listener: ln, Logf: logf}).Run(ctx)
}

// onAndroid reports whether this sol runs inside the Android app (the node binary is built for
// linux or android; the Android runtime always sets ANDROID_ROOT).
func onAndroid() bool { return runtime.GOOS == "android" || os.Getenv("ANDROID_ROOT") != "" }

func runPhotos(ctx context.Context, env apphost.Env) error {
	api, err := sol.New(env.API, env.Token)
	if err != nil {
		return err
	}
	ln, err := apphost.Listen(env.Listen)
	if err != nil {
		return err
	}
	return photos.Run(ctx, api, ln)
}

func runNostr(ctx context.Context, env apphost.Env) error {
	api, err := sol.New(env.API, env.Token)
	if err != nil {
		return err
	}
	ln, err := apphost.Listen(env.Listen)
	if err != nil {
		return err
	}
	defer ln.Close()
	return nostr.Run(ctx, api, ln)
}

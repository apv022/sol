// Command example is a minimal native Sol app. It reports its version over
// the SDK without requesting data access or changing any state.
package main

import (
	"context"
	"github.com/apv022/sol/sdk/go/sol"
	"log"
	"net/http"
)

func main() {
	api, err := sol.FromEnv()
	if err != nil {
		log.Fatal(err)
	}
	manifest, err := sol.LoadManifest("app.json")
	if err != nil {
		log.Fatal(err)
	}
	actions := sol.NewActions(manifest)
	actions.Handle(manifest.ID+".version", func(context.Context, sol.Call) (any, error) {
		return map[string]string{"version": manifest.Version}, nil
	})
	mux := http.NewServeMux()
	mux.Handle("/_sol/actions/", actions)
	if err := sol.Serve(context.Background(), api, mux); err != nil {
		log.Fatal(err)
	}
}

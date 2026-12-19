//go:build !linux || !sol_exit_lab

package daemon

import (
	"context"
	"net/http"

	"github.com/apv022/sol/sdk/go/sol"
)

type exitState struct{}

func exitActions() []sol.ActionSpec         { return nil }
func (*Daemon) registerExit(*http.ServeMux) {}
func (*Daemon) changeExit(context.Context, string, string, bool) (any, error) {
	return nil, sol.Errorf("not_implemented", "Internet exit unavailable")
}

func labNamespace() bool { return false }

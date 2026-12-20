//go:build !android

// Package packaging carries redistribution notices even in non-installer Linux builds.
package packaging

import _ "embed"

// TailscaleLicense covers the adapted service and Linux forwarding reader.
//
//go:embed TAILSCALE-LICENSE
var TailscaleLicense string

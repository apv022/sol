package main

import (
	"errors"
	"net/url"
	"strconv"
	"strings"
)

// winToWSL turns a Windows drive path into the path WSL mounts it at (C:\Users\a b →
// /mnt/c/Users/a b). Only drive paths: UNC and relative paths are refused.
func winToWSL(p string) (string, error) {
	if len(p) < 2 || p[1] != ':' || !isLetter(p[0]) {
		return "", errors.New("not a drive path: " + p)
	}
	rest := strings.ReplaceAll(p[2:], `\`, "/")
	rest = strings.TrimRight(rest, "/")
	if rest != "" && !strings.HasPrefix(rest, "/") {
		return "", errors.New("not an absolute path: " + p)
	}
	return "/mnt/" + strings.ToLower(p[:1]) + rest, nil
}

func isLetter(c byte) bool { return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' }

// loopbackURL reports whether u is a URL of the local Sol UI: http, a port, and the host
// localhost, 127.0.0.1 or <name>.localhost. The launcher opens nothing else a host line
// names.
func loopbackURL(u string) bool {
	p, err := url.Parse(u)
	if err != nil || p.Scheme != "http" || p.User != nil || p.Opaque != "" {
		return false
	}
	if n, err := strconv.Atoi(p.Port()); err != nil || n <= 0 || n > 65535 {
		return false
	}
	h := strings.ToLower(p.Hostname())
	if h == "localhost" || h == "127.0.0.1" {
		return true
	}
	name, ok := strings.CutSuffix(h, ".localhost")
	if !ok || name == "" {
		return false
	}
	for _, c := range name {
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-' || c == '.') {
			return false
		}
	}
	return true
}

// hasDistro reports whether `wsl.exe --list --quiet` output (UTF-8 with WSL_UTF8=1, one name
// per line) names the distro.
func hasDistro(out []byte, name string) bool {
	s := strings.ReplaceAll(string(out), "\x00", "") // UTF-16 output read as bytes, just in case
	for _, l := range strings.Split(s, "\n") {
		if strings.EqualFold(strings.TrimSpace(strings.TrimPrefix(l, "\ufeff")), name) {
			return true
		}
	}
	return false
}

// withMirrored returns a .wslconfig with networkingMode=mirrored in its [wsl2] section,
// keeping every other line as it was.
func withMirrored(conf string) string {
	nl := "\n"
	if strings.Contains(conf, "\r\n") {
		nl = "\r\n"
	}
	lines := strings.Split(strings.ReplaceAll(conf, "\r\n", "\n"), "\n")
	if len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	const key = "networkingMode=mirrored"
	in, found, set := false, false, false
	var out []string
	for _, l := range lines {
		t := strings.TrimSpace(l)
		if strings.HasPrefix(t, "[") {
			if in && !set {
				out = append(out, key)
				set = true
			}
			in = strings.EqualFold(t, "[wsl2]")
			found = found || in
		} else if in {
			if k, _, ok := strings.Cut(t, "="); ok && strings.EqualFold(strings.TrimSpace(k), "networkingMode") {
				if !set {
					out = append(out, key)
					set = true
				}
				continue
			}
		}
		out = append(out, l)
	}
	if in && !set {
		out = append(out, key)
		set = true
	}
	if !found {
		if len(out) > 0 && strings.TrimSpace(out[len(out)-1]) != "" {
			out = append(out, "")
		}
		out = append(out, "[wsl2]", key)
	}
	return strings.Join(out, nl) + nl
}

// lastLine is the last non-empty line of out (what `sol open --print` prints last is the URL).
func lastLine(out []byte) string {
	lines := strings.Split(strings.TrimSpace(strings.ReplaceAll(string(out), "\r\n", "\n")), "\n")
	return strings.TrimSpace(lines[len(lines)-1])
}

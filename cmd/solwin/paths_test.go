package main

import "testing"

func TestWinToWSL(t *testing.T) {
	for in, want := range map[string]string{
		`C:\Users\Ann Lee\SolDrive`: "/mnt/c/Users/Ann Lee/SolDrive",
		`d:\x\`:                     "/mnt/d/x",
		`C:\`:                       "/mnt/c",
		`C:\Users\a\AppData\Local\Programs\Sol\sol-linux`: "/mnt/c/Users/a/AppData/Local/Programs/Sol/sol-linux",
	} {
		if got, err := winToWSL(in); err != nil || got != want {
			t.Errorf("winToWSL(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, bad := range []string{`\\server\share\x`, `relative\x`, `C:relative`, ``, `1:\x`} {
		if got, err := winToWSL(bad); err == nil {
			t.Errorf("winToWSL(%q) = %q, want an error", bad, got)
		}
	}
}

func TestLoopbackURL(t *testing.T) {
	for _, u := range []string{
		"http://localhost:7777/login?code=abc",
		"http://127.0.0.1:7777/",
		"http://files.localhost:7777/",
		"http://music.ann-2.localhost:7777/x",
		"http://localhost:7777/?setup=tok",
	} {
		if !loopbackURL(u) {
			t.Errorf("refused %q", u)
		}
	}
	for _, u := range []string{
		"https://evil.example/",
		"http://evil.example:7777/",
		"http://localhost/", // no port
		"file:///C:/Windows/System32/calc.exe",
		"http://user@localhost:7777/",
		"http://localhost.evil.example:7777/",
		"http://.localhost:7777/",
		"http://x_y.localhost:7777/",
		"javascript:alert(1)",
		"http://localhost:99999/",
		"ms-settings:",
	} {
		if loopbackURL(u) {
			t.Errorf("accepted %q", u)
		}
	}
}

func TestHasDistro(t *testing.T) {
	if !hasDistro([]byte("Ubuntu\r\nSol\r\n"), "Sol") || !hasDistro([]byte("\ufeffSol\n"), "Sol") {
		t.Fatal("missed Sol")
	}
	utf16 := []byte{'S', 0, 'o', 0, 'l', 0, '\r', 0, '\n', 0}
	if !hasDistro(utf16, "Sol") {
		t.Fatal("missed Sol in UTF-16 output")
	}
	if hasDistro([]byte("Solar\nUbuntu\n"), "Sol") || hasDistro(nil, "Sol") {
		t.Fatal("found Sol where it is not")
	}
}

func TestWithMirrored(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{"", "[wsl2]\nnetworkingMode=mirrored\n"},
		{"[wsl2]\nmemory=4GB\n", "[wsl2]\nmemory=4GB\nnetworkingMode=mirrored\n"},
		{"[wsl2]\nnetworkingMode=NAT\nmemory=4GB\n", "[wsl2]\nnetworkingMode=mirrored\nmemory=4GB\n"},
		{"[wsl2]\r\nmemory=4GB\r\n[experimental]\r\nx=1\r\n", "[wsl2]\r\nmemory=4GB\r\nnetworkingMode=mirrored\r\n[experimental]\r\nx=1\r\n"},
		{"[experimental]\nx=1\n", "[experimental]\nx=1\n\n[wsl2]\nnetworkingMode=mirrored\n"},
		{"# mine\n[WSL2]\n networkingMode = nat\n", "# mine\n[WSL2]\nnetworkingMode=mirrored\n"},
	} {
		if got := withMirrored(c.in); got != c.want {
			t.Errorf("withMirrored(%q) =\n%q\nwant\n%q", c.in, got, c.want)
		}
		if got := withMirrored(c.want); got != c.want {
			t.Errorf("not idempotent on %q: %q", c.want, got)
		}
	}
}

func TestLastLine(t *testing.T) {
	if got := lastLine([]byte("Opening...\r\nhttp://localhost:7777/login?code=x\r\n\r\n")); got != "http://localhost:7777/login?code=x" {
		t.Fatalf("%q", got)
	}
}

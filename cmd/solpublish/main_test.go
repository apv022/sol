package main

import (
	"os"
	"runtime"
	"testing"

	"github.com/apv022/sol/internal/channels"
	"github.com/apv022/sol/internal/identity"
)

func TestPublisher(t *testing.T) {
	t.Chdir(t.TempDir())
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	reject := func(args ...string) {
		t.Helper()
		if run(args) == nil {
			t.Fatalf("accepted %v", args)
		}
	}
	key, err := channels.NewKey("disposable")
	must(err)
	must(key.Save("sign.key"))
	other, err := channels.NewKey("other")
	must(err)
	must(other.Save("wrong.key"))
	must(os.Mkdir("stage", 0700))
	common := []string{"--app", "comet", "--version", "1.0.0", "--publisher", key.ID(), "--repository", "tenant/comet"}
	invoke := func(cmd string, extra ...string) []string { return append(append([]string{cmd}, common...), extra...) }
	init := invoke("init", "--exec", "app", "--out", "stage/app.json", "--example")
	must(run(init))
	reject(init...)
	// Exercise a real native executable, never launch it during signing.
	src, err := os.Executable()
	must(err)
	data, err := os.ReadFile(src)
	must(err)
	must(os.WriteFile("stage/app", data, 0700))
	pack := []string{"pack", "--dir", "stage", "--out", "build.tar"}
	must(run(pack))
	reject(pack...)
	target := runtime.GOOS + "-" + runtime.GOARCH + "=build.tar"
	first := []string{"--artifact", target, "--first"}
	sign := invoke("sign", "--key", "sign.key", "--out", "first.bin")
	must(run(append(sign, first...)))
	must(run(invoke("verify", "--record", "first.bin", "--artifact", target, "--first")))
	raw, err := os.ReadFile("first.bin")
	must(err)
	r, err := identity.ParseRelease(raw)
	must(err)
	must(r.VerifyFrom(key.Public()))
	if got := r.Artifacts[0].Mirrors[0]; got != "https://github.com/tenant/comet/releases/download/v1.0.0/build.tar" {
		t.Fatal(got)
	}
	raw[len(raw)-1] ^= 1
	must(os.WriteFile("bad.bin", raw, 0600))
	reject(invoke("verify", "--record", "bad.bin", "--artifact", target, "--first")...)
	sign = invoke("sign", "--key", "sign.key", "--out", "bad-sign.bin")
	reject(append(sign, "--artifact", target, "--first", "--no-data-change-from", "0.0.0")...)
	reject(append(sign, "--artifact", target, "--previous", "first.bin")...)
	common[3] = "1.1.0"
	reject(append(invoke("sign", "--key", "sign.key", "--out", "bad-sign.bin"), "--artifact", target, "--previous", "first.bin", "--no-data-change-from", "0.9.0")...)
	common[3] = "1.0.0"
	reject(append(sign, "--artifact", target, "--previous", "bad.bin")...)
	reject(append(sign, "--artifact", "unsupported=build.tar", "--first")...)
	reject(invoke("sign", "--key", "wrong.key", "--out", "bad-sign.bin", "--first", "--artifact", target)...)
	for i, value := range map[int]string{1: "another", 3: "1.0.1", 5: other.ID(), 7: "different/project"} {
		original := common[i]
		common[i] = value
		reject(invoke("sign", "--key", "sign.key", "--out", "bad-sign.bin", "--first", "--artifact", target)...)
		common[i] = original
	}
	must(os.WriteFile("stage/app", append(data, 0), 0700))
	must(run([]string{"pack", "--dir", "stage", "--out", "other.tar"}))
	must(os.Rename("other.tar", "build.tar"))
	reject(invoke("verify", "--record", "first.bin", "--artifact", target, "--first")...)
	if _, err := os.Stat("bad-sign.bin"); !os.IsNotExist(err) {
		t.Fatal("wrote rejected record")
	}
}

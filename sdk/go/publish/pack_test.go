package publish

import (
	"bytes"
	"os"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestDeterministicPack(t *testing.T) {
	t.Chdir(t.TempDir())
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	manifest := `{"id":"comet","version":"1.2.3","exec":"runner","updates":{"method":"sol-channel","format":"sol-app","publisher":"` + strings.Repeat("a", 52) + `"}}`
	must(os.WriteFile("app.json", []byte(manifest), 0600))
	var one, two bytes.Buffer
	if Pack(&one, ".") == nil {
		t.Fatal("missing executable")
	}
	one.Reset()
	must(os.WriteFile("runner", []byte("executable"), 0600))
	must(Pack(&one, "."))
	must(os.Chtimes("runner", time.Unix(10, 0), time.Unix(10, 0)))
	must(os.Chmod("runner", 0700))
	must(Pack(&two, "."))
	if !bytes.Equal(one.Bytes(), two.Bytes()) {
		t.Fatal("pack depended on build time or file mode")
	}
	for _, name := range []string{"sign.key", ".env", "signing.jks"} {
		must(os.WriteFile(name, []byte("fixture"), 0600))
		if Pack(&two, ".") == nil {
			t.Fatalf("included %q", name)
		}
		must(os.Remove(name))
	}
	if runtime.GOOS != "windows" {
		must(os.Symlink("runner", "link"))
		if Pack(&two, ".") == nil {
			t.Fatal("followed a symlink")
		}
	}
}

package sol

import (
	"strings"
	"testing"
)

func TestUpdateDeclaration(t *testing.T) {
	parse := func(exec, source string) error {
		_, err := ParseManifest([]byte(`{"id":"reader","version":"1","exec":"` + exec + `","updates":` + source + `}`))
		return err
	}
	src := `{"method":"sol-channel","format":"sol-app","publisher":"install"}`
	if err := parse("run", src); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{strings.Replace(src, "sol-channel", "shell", 1), strings.Replace(src, "install", "https://example.org", 1), strings.Replace(src, "sol-app", "apk", 1), strings.Replace(src, "{", `{"command":"run",`, 1)} {
		if parse("run", bad) == nil {
			t.Fatal(bad)
		}
	}
	if parse("external:android:org.reader", src) == nil {
		t.Fatal("wrong format")
	}
	if _, err := ParseManifest([]byte(`{"id":"reader","version":"1","exec":"run","android":["camera"]}`)); err == nil {
		t.Fatal("unsupported capability")
	}
}

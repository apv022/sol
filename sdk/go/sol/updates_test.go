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
	gh := `{"method":"github-channel","repository":"demo/catalog","publisher":"` + strings.Repeat("a", 52) + `","format":"sol-app"}`
	if err := parse("run", gh); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{strings.Replace(gh, "demo/catalog", "https://host/catalog", 1), strings.Replace(gh, "demo/catalog", "demo/../other", 1), strings.Replace(gh, "github-channel", "sol-channel", 1), strings.Replace(gh, strings.Repeat("a", 52), "install", 1), strings.Replace(gh, "sol-app", "apk", 1)} {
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

func TestUpdateDeclarationAmbiguous(t *testing.T) {
	const decl = `{"method":"sol-channel","format":"sol-app","publisher":"install"}`
	for _, s := range []string{
		`"updates":` + decl + `,"updates":` + decl, `"updates":null`, `"UPDATES":` + decl,
		`"updates":` + strings.Replace(decl, `"format"`, `"Format"`, 1),
		`"updates":` + strings.Replace(decl, `"format"`, `"format":"apk","format"`, 1),
		`"updates":` + strings.Replace(decl, `"publisher"`, `"publisher":"untrusted","publ\u0069sher"`, 1),
	} {
		if _, err := ParseManifest([]byte(`{"id":"reader","version":"1","exec":"run",` + s + `}`)); err == nil {
			t.Fatal(s)
		}
	}
}

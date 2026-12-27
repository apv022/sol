package sol

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func TestOperatorHint(t *testing.T) {
	const base = `{"id":"sample","name":"Example","version":"1.0.0","exec":"sample"`
	plain, err := ParseManifest([]byte(base + "}"))
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(plain)
	if err != nil || strings.Contains(string(data), "operator") {
		t.Fatal("changed app without hint")
	}
	hinted, err := ParseManifest([]byte(base + `,"operator":{"service":"my-site-2","description":"Public gallery 🎨"}}`))
	if err != nil {
		t.Fatal(err)
	}
	data, err = json.Marshal(hinted)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := ParseManifest(data)
	if err != nil || parsed.Operator == nil || *parsed.Operator != (OperatorSpec{Service: "my-site-2", Description: "Public gallery 🎨"}) {
		t.Fatal("hint did not round trip")
	}
	hinted.Operator = nil
	if !reflect.DeepEqual(plain, hinted) {
		t.Fatal("hint affected manifest defaults or grants")
	}
	for _, bad := range []string{
		`"Operator":{}`, `"operator":null`, `"operator":{}`, `"operator":{"service":"app"}`,
		`"operator":{"service":"http://host/","description":"Test"}`,
		`"operator":{"service":"a","service":"b","description":"Test"}`,
		`"operator":{"Service":"app","description":"Test"}`,
		`"operator":{"service":"app","description":"Test","port":80}`,
		`"operator":{"service":"app","description":"Test","publish":true}`,
	} {
		if _, err := ParseManifest([]byte(base + "," + bad + "}")); err == nil {
			t.Errorf("accepted %s", bad)
		}
	}
	for _, bad := range []string{"", " ", "<script>", "a\nb", "a\u202eb", "a\x00b", strings.Repeat("x", 241)} {
		plain.Operator = &OperatorSpec{Service: "app", Description: bad}
		if plain.Validate() == nil {
			t.Fatal("accepted unsafe description")
		}
	}
	for _, bad := range []string{"", "App", "-app", "host:443", "app-", "app.name", strings.Repeat("a", 33)} {
		plain.Operator = &OperatorSpec{Service: bad, Description: "A sample service"}
		if plain.Validate() == nil {
			t.Fatal("accepted invalid service name")
		}
	}
}

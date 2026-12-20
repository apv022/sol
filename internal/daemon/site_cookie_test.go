package daemon

import (
	"net/http"
	"testing"
)

func TestSiteCookieScope(t *testing.T) {
	const prefix = "__Host-sol_site_a_"
	key := siteCookieKey(prefix, &http.Cookie{Name: "sid.v1"}, "/app/signin")
	for _, path := range []string{"/app", "/app/", "/app/page"} {
		if name, ok := siteCookieName(prefix, key, path); !ok || name != "sid.v1" {
			t.Fatal(path)
		}
	}
	for _, path := range []string{"/", "/apple", "/app%2Fpage"} {
		if _, ok := siteCookieName(prefix, key, path); ok {
			t.Fatal(path)
		}
	}
	for _, candidate := range []string{"sid", "__Secure-sol_site_a_Lw.sid", "__Host-sol_site_b_Lw.sid", prefix + "Lw." + SessionCookie, prefix + "Lw.__Host-home_sol_session", prefix + "!.sid"} {
		if _, ok := siteCookieName(prefix, candidate, "/app"); ok {
			t.Fatal(candidate)
		}
	}
}

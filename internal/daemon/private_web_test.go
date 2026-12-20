package daemon

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestHomeWebSession(t *testing.T) {
	d := testDaemon(t)
	web := privateWeb{sn: &solnetNet{d: d}, instance: "local-instance"}
	request := func(method, path, origin, site string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, nil)
		r.Host = "home.sol"
		r.Header.Set("Origin", origin)
		r.Header.Set("Sec-Fetch-Site", site)
		for _, c := range cookies {
			r.AddCookie(c)
		}
		if path == "/" {
			r.Header.Set("Sec-Fetch-Mode", "navigate")
			r.Header.Set("Sec-Fetch-Dest", "document")
		}
		w := httptest.NewRecorder()
		web.home(w, r)
		return w
	}
	local := strings.TrimSuffix(d.UIURL(), "/")
	probe := request("GET", homeProbe, local, "cross-site")
	if probe.Code != 200 || probe.Body.String() != web.instance || probe.Header().Get("Access-Control-Allow-Origin") != local || len(probe.Result().Cookies()) > 0 {
		t.Fatal("probe")
	}
	shell := request("GET", "/", "", "cross-site")
	if shell.Code != 200 || !strings.Contains(shell.Body.String(), "<title>Sol</title>") || len(shell.Result().Cookies()) != 0 {
		t.Fatal("landing authorized")
	}
	const status = "/admin/v1/status"
	w := request("GET", status, "", "same-origin")
	if w.Code != 200 || len(w.Result().Cookies()) != 1 {
		t.Fatal(w.Code)
	}
	cookie := w.Result().Cookies()[0]
	if cookie.Name != "__Host-home_sol_session" || !cookie.Secure || !cookie.HttpOnly || cookie.Domain != "" || cookie.Path != "/" || cookie.SameSite != http.SameSiteStrictMode {
		t.Fatal("cookie scope")
	}
	if d.browser.live(cookie.Value, false) || !d.browser.live(cookie.Value, true) {
		t.Fatal("loopback accepted Home session")
	}
	token, _, ok := d.browser.redeem(d.browser.code(), "browser")
	if !ok || d.browser.live(token, true) {
		t.Fatal("home accepted loopback session")
	}
	if _, ok, _ := d.browser.check(token, true, func() bool { return true }); ok {
		t.Fatal("scope bypass")
	}
	for _, tc := range []struct{ method, path, origin, site string }{
		{"GET", status, local, "same-origin"}, {"POST", "/admin/v1/logout", "", "same-origin"},
		{"GET", status, "", "cross-site"}, {"POST", "/admin/v1/logout", homeOrigin, "same-site"},
		{"GET", "/login?code=test", "", "none"}, {"GET", "/_sol/open?to=files", "", "none"},
		{"POST", "/admin/v1/solnet/check-route", homeOrigin, "same-origin"},
		{"GET", homeProbe, local, "cross-site"}, {"GET", homeProbe, "http://localhost:1", "cross-site"},
	} {
		if w := request(tc.method, tc.path, tc.origin, tc.site, cookie); w.Code < 400 || w.Header().Get("Access-Control-Allow-Origin") != "" {
			t.Errorf("%v got %d", tc, w.Code)
		}
	}
	logout := request("POST", "/admin/v1/logout", homeOrigin, "same-origin", cookie)
	if logout.Code != 200 || d.browser.live(cookie.Value, true) {
		t.Fatal("logout")
	}
	var signedOut *http.Cookie
	for _, c := range logout.Result().Cookies() {
		if c.Name == "__Host-home_sol_signed_out" && c.Secure {
			signedOut = c
		}
	}
	if signedOut == nil || request("GET", status, "", "same-origin", signedOut).Code != 401 {
		t.Fatal("automatic sign-in after logout")
	}
	if request("POST", "/_sol/signin", homeOrigin, "same-origin", signedOut).Code != 200 {
		t.Fatal("explicit sign in")
	}
}

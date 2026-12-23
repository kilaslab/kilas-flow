package auth_test

import (
	"crypto/tls"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/auth"
)

// Which cookie a sign-in sets, and which of the two a later request may show.
func TestSessionCookiesFollowTheSchemeThePersonIsOn(t *testing.T) {
	const both = "protected plain"
	for _, c := range []struct {
		name     string
		cookies  auth.SessionCookies
		host     string
		headers  map[string]string
		tls      bool
		secure   bool
		accepted string
	}{
		{name: "http on localhost", host: "localhost:8080", headers: map[string]string{"Origin": "http://localhost:8080"}, accepted: both},
		{name: "http on the local network", host: "192.168.1.2:8080", headers: map[string]string{"Origin": "http://192.168.1.2:8080"}, accepted: both},
		{name: "https behind a proxy that says so", host: "flows.example.com", headers: map[string]string{"Origin": "https://flows.example.com", "X-Forwarded-Proto": "https"}, secure: true, accepted: "protected"},
		{name: "https behind a proxy that says nothing", host: "flows.example.com", headers: map[string]string{"Origin": "https://flows.example.com"}, secure: true, accepted: "protected"},
		{name: "https named by the public URL", cookies: auth.SessionCookies{PublicURL: "https://flows.example.com"}, host: "flows.example.com", secure: true, accepted: "protected"},
		{name: "a public URL elsewhere", cookies: auth.SessionCookies{PublicURL: "https://flows.example.com"}, host: "192.168.1.2:8080", headers: map[string]string{"Origin": "http://192.168.1.2:8080"}, accepted: both},
		{name: "TLS here", host: "flows.example.com", tls: true, secure: true, accepted: "protected"},
		{name: "a chain of proxies", host: "flows.example.com", headers: map[string]string{"X-Forwarded-Proto": "https, http"}, secure: true, accepted: "protected"},
		{name: "a script over http", host: "localhost:8080", accepted: both},
		{name: "an opaque origin over https", host: "flows.example.com", headers: map[string]string{"Origin": "null", "X-Forwarded-Proto": "https"}, secure: true, accepted: "protected"},
		{name: "cookie_insecure over https", cookies: auth.SessionCookies{Insecure: true}, host: "flows.example.com", headers: map[string]string{"Origin": "https://flows.example.com", "X-Forwarded-Proto": "https"}, accepted: "plain"},
	} {
		r := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", nil)
		r.Host = c.host
		if c.tls {
			r.TLS = &tls.ConnectionState{}
		}
		for name, value := range c.headers {
			r.Header.Set(name, value)
		}
		// Sent in the wrong order, so the one believed first is a choice.
		r.AddCookie(&http.Cookie{Name: auth.InsecureSessionCookieName, Value: "plain"})
		r.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: "protected"})
		if got := c.cookies.Secure(r); got != c.secure {
			t.Errorf("%s: Secure() = %v, want %v", c.name, got, c.secure)
		}
		want := []string{"protected", "plain"}
		if c.accepted != both {
			want = []string{c.accepted}
		}
		if got := c.cookies.Presented(r); !slices.Equal(got, want) {
			t.Errorf("%s: Presented() = %v, want %v", c.name, got, want)
		}
	}
}

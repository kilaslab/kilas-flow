package auth

import (
	"net/http"
	"net/url"
	"strings"
)

// SessionCookies decides which of the two session cookies a request gets and
// which it may present.
//
// The protected one, with Secure and the __Host- prefix, is what a browser
// keeps on an HTTPS page. On a plain HTTP page it drops that cookie without a
// word, so a sign-in there looked right and did not stick. Such a page gets the
// plain cookie instead: the password has just crossed the same network in the
// clear, so there is nothing left for the cookie's attributes to protect.
//
// The zero value is the ordinary server.
type SessionCookies struct {
	// Insecure uses the plain cookie everywhere: auth.cookie_insecure.
	Insecure bool
	// PublicURL is server.public_url. An https one says how the server is
	// reached when neither the browser nor the proxy does.
	PublicURL string
}

// Secure says whether the answer to a sign-in sets the protected cookie.
//
// The browser's own Origin is asked first. It names the scheme of the page the
// person is on, which is the thing that decides whether the cookie will be
// kept, and neither a proxy that forgets X-Forwarded-Proto nor another site can
// change it.
func (cookies SessionCookies) Secure(r *http.Request) bool {
	if cookies.Insecure {
		return false
	}
	if origin, err := url.Parse(r.Header.Get("Origin")); err == nil && origin.Host != "" {
		return strings.EqualFold(origin.Scheme, "https")
	}
	return cookies.overHTTPS(r)
}

// overHTTPS says whether a request is known to have come over HTTPS.
func (cookies SessionCookies) overHTTPS(r *http.Request) bool {
	if r.TLS != nil {
		return true
	}
	if proto, _, _ := strings.Cut(r.Header.Get("X-Forwarded-Proto"), ","); strings.EqualFold(strings.TrimSpace(proto), "https") {
		return true
	}
	return isHTTPSAddressOf(cookies.PublicURL, r.Host) || isHTTPSAddressOf(r.Header.Get("Origin"), r.Host)
}

func isHTTPSAddressOf(address, host string) bool {
	parsed, err := url.Parse(address)
	return err == nil && strings.EqualFold(parsed.Scheme, "https") && strings.EqualFold(parsed.Host, host)
}

// Presented returns the session tokens a request carries, the one to believe
// first at the front.
//
// The protected cookie goes first: a sibling host can plant the plain one, and
// must not be able to put its session in front of the real one. On a request
// that is known to be HTTPS the plain cookie is not read at all. A protected
// cookie proves nothing of the kind: some browsers send it to http://localhost,
// where an old one must not stand in front of a new sign-in for good.
func (cookies SessionCookies) Presented(r *http.Request) []string {
	names := []string{SessionCookieName, InsecureSessionCookieName}
	switch {
	case cookies.Insecure:
		names = names[1:]
	case cookies.overHTTPS(r):
		names = names[:1]
	}
	var tokens []string
	for _, name := range names {
		if cookie, err := r.Cookie(name); err == nil && cookie.Value != "" {
			tokens = append(tokens, cookie.Value)
		}
	}
	return tokens
}

// Cookie builds the session cookie. An empty value with a negative maxAge
// clears it.
//
// SameSite=Lax is the first cross-site request forgery defence, and
// middleware.Authenticate refuses what it lets through. There is no
// CSRF token, so a state-changing request is protected because the browser
// declines to attach this cookie to one arriving from another site. An embedded
// editor does not rely on it — it carries an embed token instead — which is why
// Lax is affordable.
func Cookie(value string, maxAge int, secure bool) http.Cookie {
	return http.Cookie{
		Name:     CookieName(secure),
		Value:    value,
		Path:     "/",
		MaxAge:   maxAge,
		HttpOnly: true,
		Secure:   secure,
		SameSite: http.SameSiteLaxMode,
	}
}

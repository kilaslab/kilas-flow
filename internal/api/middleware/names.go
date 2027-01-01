package middleware

import (
	"context"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"sync"
)

// Names guards a server that asks nobody to sign in against DNS rebinding: a
// site has its own name point at this server's address, and to the browser of
// whoever is visiting it this server is then a part of that site, which may
// read and change everything.
//
// Such a request carries the site's name in Host, so a name that is not this
// server's own is refused. That is asked of browsers alone, and only where they
// could be fooled. Over HTTPS they could not: the site has no certificate this
// server would answer with.
type Names struct {
	own map[string]bool
	// enforced says whether this server refuses. One that was in use before the
	// check existed only says in its log what it would have refused: its operator
	// may open it by a name that nothing here could know.
	enforced func(ctx context.Context) bool
	warned   sync.Once
}

// NewNames builds the guard. addresses are URLs this server is configured with;
// empty ones are left out.
func NewNames(enforced func(ctx context.Context) bool, addresses ...string) *Names {
	own := map[string]bool{}
	for _, address := range addresses {
		if parsed, err := url.Parse(address); err == nil && parsed.Hostname() != "" {
			own[strings.ToLower(parsed.Hostname())] = true
		}
	}
	return &Names{own: own, enforced: enforced}
}

func (names *Names) refuse(r *http.Request) bool {
	if names == nil || !fooled(r) {
		return false
	}
	name := hostName(r.Host)
	if names.own[name] || privateName(name) {
		return false
	}
	if names.enforced == nil || names.enforced(r.Context()) {
		return true
	}
	names.warned.Do(func() {
		slog.WarnContext(r.Context(), "a browser called this server by a name it does not know, and nobody has to sign in here. "+
			"If the name is yours, set server.public_url to it. If not, a site may be reaching this server through a visitor's browser. "+
			"Creating the owner account ends this either way", "name", name)
	})
	return false
}

// fooled says whether r comes from a browser that could have been given a wrong
// address for a name. What it looks at is written by the browser itself: a page
// can set neither header. Sec-Fetch-Site goes only to HTTPS and localhost.
func fooled(r *http.Request) bool {
	return r.TLS == nil && r.Header.Get("Sec-Fetch-Site") == "" &&
		strings.Contains(r.Header.Get("Accept-Encoding"), "deflate")
}

// privateEndings are names nobody can register, so no site on the internet has one.
var privateEndings = []string{
	".localhost", ".local", ".internal", ".lan", ".home", ".home.arpa", ".corp", ".intranet", ".private", ".test",
}

// privateName says whether a name cannot belong to a site on the internet: an
// address, a name without a dot, or one under an ending for private networks.
func privateName(name string) bool {
	if _, err := netip.ParseAddr(name); err == nil || !strings.Contains(name, ".") {
		return true
	}
	for _, ending := range privateEndings {
		if strings.HasSuffix(name, ending) {
			return true
		}
	}
	return false
}

// hostName reads the name in a Host header, with or without a port.
func hostName(host string) string {
	if name, _, err := net.SplitHostPort(host); err == nil {
		host = name
	}
	return strings.ToLower(strings.TrimSuffix(strings.Trim(host, "[]"), "."))
}

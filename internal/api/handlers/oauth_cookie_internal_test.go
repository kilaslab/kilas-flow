package handlers

import (
	"testing"

	"github.com/kilaslab/kilas-flow/internal/auth"
)

// The Connect popup's cookie is one of KilasFlow's own, by its name.
func TestTheConnectCookieIsKilasFlowsOwn(t *testing.T) {
	t.Parallel()
	cookie := oauthNonceCookie("https://flows.example/api/v1/oauth/callback", "0123456789abcdef0123", "nonce", 600)
	if !auth.OwnsCookie(cookie.String()) {
		t.Errorf("auth.OwnsCookie(%q) = false", cookie.String())
	}
}

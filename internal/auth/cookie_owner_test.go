package auth

import "testing"

// Every cookie this server sets is recognised as its own, so a new one that is
// named another way is found here and not by a workflow.
func TestOwnsCookie(t *testing.T) {
	t.Parallel()
	for _, secure := range []bool{true, false} {
		cookie := Cookie("token", 60, secure)
		if !OwnsCookie(cookie.String()) {
			t.Errorf("OwnsCookie(%q) = false", cookie.String())
		}
	}
	for value, want := range map[string]bool{
		"kilasflow_oauth_0123456789abcdef=x": true, "__Secure-kilasflow_session=x": true, "=kilasflow_session=x": true,
		"": false, "=": false, ";": false, "session=kilasflow_session": false, "kilasflowsession=x": false,
	} {
		if got := OwnsCookie(value); got != want {
			t.Errorf("OwnsCookie(%q) = %v, want %v", value, got, want)
		}
	}
}

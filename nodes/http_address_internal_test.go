package nodes

import "testing"

// n8n takes an address without https:// in front, and a template has them. Here
// such a step refused the whole workflow.
func TestHTTPRequestTakesAnAddressAsItIsTyped(t *testing.T) {
	for typed, want := range map[string]string{
		"https://a.example/x": "https://a.example/x", " https://a.example/x ": "https://a.example/x", "HTTP://a.example": "HTTP://a.example",
		"a.example/x?u=https://b.example": "https://a.example/x?u=https://b.example", "www.a.example": "https://www.a.example", "//a.example/x": "https://a.example/x",
		"a.example:8443/x": "https://a.example:8443/x", "localhost:3000/x": "http://localhost:3000/x", "10.0.0.5:8080": "http://10.0.0.5:8080", "[::1]:80/x": "http://[::1]:80/x",
		// None of these begins with a host, so the check names them as before.
		"/x": "/x", "x": "x", "ftp://a.example": "ftp://a.example", "mailto:a@b.example": "mailto:a@b.example", "": "", "{{ a.b }}": "{{ a.b }}",
	} {
		if got := withScheme(typed); got != want {
			t.Errorf("%q is sent to %q, want %q", typed, got, want)
		}
	}
}

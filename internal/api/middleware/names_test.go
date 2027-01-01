package middleware

import (
	"context"
	"crypto/tls"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/config"
	"github.com/kilaslab/kilas-flow/internal/signin"
)

// A site that points its own name at this server gets no answer through a
// visitor's browser, and nobody else notices the check.
func TestASitesOwnNameForThisServerIsRefused(t *testing.T) {
	t.Parallel()

	const browser = "gzip, deflate"
	for name, test := range map[string]struct {
		host    string
		headers map[string]string
		tls     bool
		want    int
	}{
		"a site's name":                 {"site.example:8080", map[string]string{"Accept-Encoding": browser}, false, 403},
		"a site's name, in capitals":    {"SITE.EXAMPLE.", map[string]string{"Accept-Encoding": browser}, false, 403},
		"with a proxy's header made up": {"site.example", map[string]string{"Accept-Encoding": browser, "X-Forwarded-For": "10.0.0.1"}, false, 403},
		"an ending that only looks so":  {"site.lan.example", map[string]string{"Accept-Encoding": browser}, false, 403},
		"this server's own name":        {"Flows.Example:8080", map[string]string{"Accept-Encoding": browser}, false, 200},
		"localhost":                     {"localhost:8080", map[string]string{"Accept-Encoding": browser}, false, 200},
		"an address":                    {"192.168.1.5:8080", map[string]string{"Accept-Encoding": browser}, false, 200},
		"an IPv6 address":               {"[fd00::5]:8080", map[string]string{"Accept-Encoding": browser}, false, 200},
		"an IPv6 address without port":  {"[fd00::5]", map[string]string{"Accept-Encoding": browser}, false, 200},
		"a container's name":            {"kilasflow:8080", map[string]string{"Accept-Encoding": browser}, false, 200},
		"a name on the home network":    {"nas.local:8080", map[string]string{"Accept-Encoding": browser}, false, 200},
		"a program":                     {"flows.company.example", map[string]string{"Accept-Encoding": "gzip"}, false, 200},
		"over HTTPS, at a proxy":        {"flows.company.example", map[string]string{"Accept-Encoding": browser, "Sec-Fetch-Site": "same-origin"}, false, 200},
		"over HTTPS":                    {"flows.company.example", map[string]string{"Accept-Encoding": browser}, true, 200},
	} {
		for _, enforced := range []bool{true, false} {
			t.Run(name, func(t *testing.T) {
				handler, _ := gated(AuthOptions{
					SignIn: signin.Fixed(config.AuthOff), APIPrefix: "/api/v1",
					Names: NewNames(func(context.Context) bool { return enforced }, "", "https://flows.example"),
				})
				request := httptest.NewRequest(http.MethodGet, "/api/v1/workflows", nil)
				request.Host = test.host
				for header, value := range test.headers {
					request.Header.Set(header, value)
				}
				if test.tls {
					request.TLS = &tls.ConnectionState{}
				}
				recorder := httptest.NewRecorder()
				handler.ServeHTTP(recorder, request)
				want := test.want
				if !enforced {
					want = http.StatusOK
				}
				if recorder.Code != want {
					t.Errorf("enforced %v: status = %d, want %d: %s", enforced, recorder.Code, want, recorder.Body)
				}
				if want == http.StatusForbidden && !strings.Contains(recorder.Body.String(), "server.public_url") {
					t.Errorf("the refusal does not say what to do: %s", recorder.Body)
				}
			})
		}
	}
}

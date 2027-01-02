package middleware

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/auth"
	"github.com/kilaslab/kilas-flow/internal/config"
	"github.com/kilaslab/kilas-flow/internal/signin"
)

// A page of another site may not change anything with the cookie of the person
// who has it open, or on a server that asks nobody to sign in.
func TestAnotherSitesPageChangesNothing(t *testing.T) {
	t.Parallel()

	user := account()
	issuer := middlewareIssuer(t)
	signedIn := gateOptions(issuer, &accounts{user: user})
	signedIn.Keys = &keys{}
	open := AuthOptions{SignIn: signin.Fixed(config.AuthOff), APIPrefix: "/api/v1"}
	const host = "https://host.example"

	for name, test := range map[string]struct {
		opts    AuthOptions
		cookie  bool
		method  string
		headers map[string]string
		want    int
	}{
		"no body, over plain HTTP":           {signedIn, true, "POST", map[string]string{"Origin": "http://other.lan", "Body": "none"}, 403},
		"no body, another port":              {open, false, "POST", map[string]string{"Origin": "http://flows.lan:3000", "Body": "none"}, 403},
		"no body, the dashboard":             {signedIn, true, "POST", map[string]string{"Origin": "http://flows.lan", "Body": "none"}, 200},
		"no body, behind a proxy":            {signedIn, true, "POST", map[string]string{"Origin": "http://flows.example", "Body": "none", DashboardHeader: "1"}, 200},
		"no body, an embedding host":         {open, false, "POST", map[string]string{"Origin": host, "Body": "none"}, 200},
		"a form's body, over plain HTTP":     {open, false, "POST", map[string]string{"Origin": "http://other.lan", "Content-Type": "multipart/form-data; boundary=x"}, 403},
		"text, over plain HTTP":              {open, false, "POST", map[string]string{"Origin": "null", "Content-Type": "Text/Plain;charset=UTF-8"}, 403},
		"a file from the dashboard":          {open, false, "POST", map[string]string{"Origin": "http://flows.lan", "Content-Type": "multipart/form-data; boundary=x"}, 200},
		"the dashboard":                      {signedIn, true, "POST", map[string]string{"Origin": "https://flows.example", "Sec-Fetch-Site": "same-origin", "Content-Type": "application/json"}, 200},
		"the dashboard over plain HTTP":      {signedIn, true, "POST", map[string]string{"Origin": "http://flows.lan", "Content-Type": "application/json"}, 200},
		"a script with the cookie":           {signedIn, true, "POST", nil, 200},
		"a link from elsewhere":              {signedIn, true, "GET", map[string]string{"Sec-Fetch-Site": "cross-site"}, 200},
		"a sibling host":                     {signedIn, true, "POST", map[string]string{"Origin": "https://shop.example", "Sec-Fetch-Site": "same-site"}, 403},
		"a sibling host, deleting":           {signedIn, true, "DELETE", map[string]string{"Origin": "https://shop.example", "Sec-Fetch-Site": "same-site"}, 403},
		"an embedding host, with the cookie": {signedIn, true, "POST", map[string]string{"Origin": host, "Sec-Fetch-Site": "same-site"}, 403},
		"over plain HTTP":                    {signedIn, true, "POST", map[string]string{"Origin": "http://other.lan"}, 403},
		"a key from another origin":          {signedIn, false, "POST", map[string]string{"Origin": host, "Sec-Fetch-Site": "cross-site", "Authorization": "Bearer " + auth.KeyVersion + "_a_b"}, 200},
		"no sign-in, the dashboard":          {open, false, "POST", map[string]string{"Origin": "http://localhost:8080", "Sec-Fetch-Site": "same-origin", "Content-Type": "application/json"}, 200},
		"no sign-in, a program":              {open, false, "POST", nil, 200},
		"no sign-in, any website":            {open, false, "POST", map[string]string{"Origin": "https://elsewhere.example", "Sec-Fetch-Site": "cross-site"}, 403},
		"no sign-in, over plain HTTP":        {open, false, "POST", map[string]string{"Origin": "https://elsewhere.example"}, 403},
		"no sign-in, an embedding host":      {open, false, "POST", map[string]string{"Origin": host, "Sec-Fetch-Site": "cross-site", "Content-Type": "application/json"}, 200},
	} {
		t.Run(name, func(t *testing.T) {
			handler, _ := gated(test.opts)
			handler = CORS([]string{host}, "/api/v1")(handler)
			request := httptest.NewRequest(test.method, "/api/v1/workflows", strings.NewReader(`{}`))
			request.Host = "flows.lan"
			if test.headers["Body"] == "none" {
				request = httptest.NewRequest(test.method, "/api/v1/workflows", nil)
				request.Host = "flows.lan"
				delete(test.headers, "Body")
			}
			for header, value := range test.headers {
				request.Header.Set(header, value)
			}
			if test.cookie {
				request.AddCookie(sessionCookie(t, issuer, user))
			}
			recorder := httptest.NewRecorder()
			handler.ServeHTTP(recorder, request)
			if recorder.Code != test.want {
				t.Errorf("status = %d, want %d: %s", recorder.Code, test.want, recorder.Body)
			}
			if test.want == http.StatusForbidden && !strings.Contains(recorder.Body.String(), "Another site") {
				t.Errorf("the refusal does not say why: %s", recorder.Body)
			}
		})
	}
}

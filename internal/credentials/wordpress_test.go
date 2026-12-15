package credentials_test

import (
	"context"
	"encoding/base64"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/credentials"
)

// A WordPress credential is the site's address plus a user and application
// password. Its probe reads the signed-in user under the site's own path, so a
// subdirectory install and a trailing slash both reach the REST API.
func TestAWordPressCredentialProbesItsOwnSite(t *testing.T) {
	t.Parallel()
	wordpress, found := credentials.Default().Get("wordpressApi")
	if !found || wordpress.Test == nil {
		t.Fatal("wordpressApi is not registered with a probe")
	}
	want := "Basic " + base64.StdEncoding.EncodeToString([]byte("editor:abcd efgh ijkl"))
	for _, test := range []struct{ name, suffix, wantPath string }{
		{"site root", "", "/wp-json/wp/v2/users/me"},
		{"trailing slash", "/", "/wp-json/wp/v2/users/me"},
		{"subdirectory install", "/blog/", "/blog/wp-json/wp/v2/users/me"},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			recorder := &probeRecorder{}
			server := recorder.server(t, test.wantPath, want)
			fields := map[string]string{"url": server.URL + test.suffix, "username": "editor", "password": "abcd efgh ijkl"}
			record := credentials.Record{Type: "wordpressApi", Fields: fields}
			if _, err := credentials.RunTest(context.Background(), wordpress, record, fields, endpointPolicy(t, server.URL)); err != nil {
				t.Fatalf("RunTest() = %v (path %q, auth %q), want the probe to pass", err, recorder.path, recorder.auth)
			}
			wrong := map[string]string{"url": fields["url"], "username": "editor", "password": "revoked-secret"}
			_, err := credentials.RunTest(context.Background(), wordpress, credentials.Record{Type: "wordpressApi", Fields: wrong}, wrong, endpointPolicy(t, server.URL))
			if err == nil || !strings.Contains(err.Error(), "401") {
				t.Fatalf("RunTest() with a wrong password = %v, want the 401 reported", err)
			}
			if strings.Contains(err.Error(), "revoked-secret") {
				t.Errorf("the failure carries the password: %v", err)
			}
		})
	}
}

// The password goes to the host the site URL names and to no other, and an
// address with no host scopes nothing, so it is unscoped rather than global.
func TestAWordPressCredentialIsConfinedToItsSite(t *testing.T) {
	t.Parallel()
	record := credentials.Record{Type: "wordpressApi", Fields: map[string]string{
		"url": "https://Blog.Example.test/news/", "username": "u", "password": "p",
	}}
	if got := credentials.DefaultDomains(record); len(got) != 1 || got[0] != "blog.example.test" {
		t.Fatalf("DefaultDomains() = %v, want exactly the site's host", got)
	}
	if !record.AllowsHost("blog.example.test") {
		t.Error("the site's own host is refused")
	}
	for _, other := range []string{"example.test", "evil.test", "wordpress.com", "public-api.wordpress.com"} {
		if record.AllowsHost(other) {
			t.Errorf("AllowsHost(%q) = true, want only the site's host", other)
		}
	}
	definition, _ := credentials.Lookup("wordpressApi")
	if definition.DefaultDomainsFrom != "url" {
		t.Errorf("DefaultDomainsFrom = %q, want url", definition.DefaultDomainsFrom)
	}
}

// The application password is a secret; the address and the user are not.
// n8n's certificate-skipping switch is not a field here, so a credential that
// carries it is refused rather than stored and ignored.
func TestAWordPressCredentialWithholdsThePasswordAndRefusesInsecureCerts(t *testing.T) {
	t.Parallel()
	fields := map[string]string{"url": "https://example.test", "username": "editor", "password": "SECRET-a"}
	redacted := credentials.Redacted("wordpressApi", fields)
	if strings.Contains(redacted["password"], "SECRET") || redacted["password"] == "" {
		t.Errorf("password redacted as %q, want withheld and reported as set", redacted["password"])
	}
	if redacted["url"] != fields["url"] || redacted["username"] != "editor" {
		t.Errorf("redacted = %v, want the url and username kept", redacted)
	}
	if err := credentials.Validate("wordpressApi", fields); err != nil {
		t.Fatalf("Validate() = %v, want a complete credential accepted", err)
	}
	insecure := map[string]string{"url": "https://example.test", "username": "editor", "password": "p", "allowUnauthorizedCerts": "true"}
	if err := credentials.Validate("wordpressApi", insecure); err == nil {
		t.Error("a credential asking to skip certificate checks was accepted")
	}
	for _, missing := range []string{"url", "username", "password"} {
		partial := map[string]string{"url": "https://example.test", "username": "editor", "password": "p"}
		delete(partial, missing)
		if err := credentials.Validate("wordpressApi", partial); err == nil {
			t.Errorf("a credential without %s was accepted", missing)
		}
	}
}

package loadoptions_test

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/credentials"
	"github.com/kilaslab/kilas-flow/internal/loadoptions"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
)

// supabaseResolver is a resolver whose Supabase loader dials handler instead of
// api.supabase.com, which it still asks for by name.
func supabaseResolver(t *testing.T, handler http.HandlerFunc) *loadoptions.Resolver {
	t.Helper()
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != "api.supabase.com" {
			t.Errorf("a request went to %s", r.Host)
		}
		handler(w, r)
	}))
	t.Cleanup(server.Close)
	transport := server.Client().Transport.(*http.Transport).Clone()
	transport.DialContext = func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, server.Listener.Addr().String())
	}
	transport.TLSClientConfig.ServerName = "example.com"
	resolver := loadoptions.NewResolver(safehttp.DefaultPolicy(), time.Minute)
	if err := loadoptions.RegisterSupabaseForTest(resolver, &http.Client{Transport: transport}); err != nil {
		t.Fatalf("RegisterSupabase() error = %v", err)
	}
	return resolver
}

func supabaseAccount(token string, domains ...string) *fakeCredentials {
	return &fakeCredentials{
		id:     "cred_supabase",
		record: credentials.Record{ID: "cred_supabase", Name: "Supabase", Type: credentials.SupabaseOAuthType, AllowedDomains: domains},
		fields: map[string]string{"access_token": token, "refresh_token": "sbr_refresh", "clientSecret": "sba_secret"},
	}
}

var supabaseLoader = internalLoader(loadoptions.SupabaseProjectsLoader, credentials.SupabaseOAuthType)

// The picker lists the account's projects by name, says which cannot be used,
// leaves out anything that is not a reference, and asks for no key.
func TestSupabaseProjectsAreListedByName(t *testing.T) {
	t.Parallel()
	resolver := supabaseResolver(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.RequestURI() != "/v1/projects" || r.Header.Get("Authorization") != "Bearer sbp_token" {
			t.Errorf("%s %s signed %q", r.Method, r.URL, r.Header.Get("Authorization"))
		}
		_, _ = w.Write([]byte(`[
			{"id":"zyxwvutsrqponmlkjihg","ref":"zyxwvutsrqponmlkjihg","name":"shop","region":"ap-southeast-1","status":"ACTIVE_HEALTHY"},
			{"id":"abcdefghijklmnopqrst","name":"Archive","region":"us-east-1","status":"INACTIVE"},
			{"ref":"evil.example/","name":"Bad","status":"ACTIVE_HEALTHY"},
			{"ref":"00000000000000000000","name":"","status":"COMING_UP"}]`))
	})
	result, err := resolver.Load(context.Background(), supabaseLoader, loadoptions.Scope{TenantID: "t1"}, "cred_supabase", supabaseAccount("sbp_token"))
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	want := []loadoptions.Option{
		{Label: "00000000000000000000", Value: "00000000000000000000"},
		{Label: "Archive (us-east-1), paused or removed", Value: "abcdefghijklmnopqrst"},
		{Label: "shop (ap-southeast-1)", Value: "zyxwvutsrqponmlkjihg"},
	}
	if !reflect.DeepEqual(result.Options, want) {
		t.Errorf("options = %+v, want %+v", result.Options, want)
	}
}

// What stops the list is said, without the token or Supabase's own words, and
// a credential that may not reach Supabase sends nothing.
func TestSupabaseProjectsSayWhyTheyCannotBeListed(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name       string
		status     int
		credential *fakeCredentials
		want       string
		calls      int32
	}{
		{"a revoked sign-in", 401, supabaseAccount("sbp_token"), "press Connect again", 1},
		{"no permission", 403, supabaseAccount("sbp_token"), "read access to Projects", 1},
		{"a redirect", 302, supabaseAccount("sbp_token"), "which was not followed", 1},
		{"not connected", 200, supabaseAccount(""), "not connected", 0},
		{"domains without Supabase", 200, supabaseAccount("sbp_token", "example.com"), "allowed domains", 0},
	} {
		var calls atomic.Int32
		resolver := supabaseResolver(t, func(w http.ResponseWriter, r *http.Request) {
			calls.Add(1)
			w.Header().Set("Location", "https://api.supabase.com/v1/elsewhere")
			w.WriteHeader(test.status)
			_, _ = w.Write([]byte(`{"message":"` + r.Header.Get("Authorization") + `"}`))
		})
		_, err := resolver.Load(context.Background(), supabaseLoader, loadoptions.Scope{TenantID: "t1"}, "cred_supabase", test.credential)
		if err == nil || !strings.Contains(err.Error(), test.want) || strings.Contains(err.Error(), "sbp_token") {
			t.Errorf("%s: error = %v, want %q without the token", test.name, err, test.want)
		}
		if calls.Load() != test.calls {
			t.Errorf("%s: %d requests, want %d", test.name, calls.Load(), test.calls)
		}
	}

	// An account with no project, and a credential of the other type.
	resolver := supabaseResolver(t, func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(`[]`)) })
	result, err := resolver.Load(context.Background(), supabaseLoader, loadoptions.Scope{TenantID: "t1"}, "cred_supabase", supabaseAccount("sbp_token"))
	if err != nil || len(result.Options) != 0 || !strings.Contains(result.Reason, "no projects") {
		t.Errorf("no projects = %+v, %v", result, err)
	}
	pasted := &fakeCredentials{id: "cred_key", record: credentials.Record{ID: "cred_key", Name: "Key", Type: "supabaseApi"}, fields: map[string]string{"serviceRole": "sb_secret_x"}}
	if _, err := resolver.Load(context.Background(), supabaseLoader, loadoptions.Scope{TenantID: "t1"}, "cred_key", pasted); err == nil || !strings.Contains(err.Error(), "needs a supabaseOAuth2Api credential") {
		t.Errorf("a pasted key: %v", err)
	}
}

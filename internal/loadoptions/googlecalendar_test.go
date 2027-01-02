package loadoptions_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/credentials"
	"github.com/kilaslab/kilas-flow/internal/loadoptions"
)

// The list of calendars is read as the OAuth credential or as a service account,
// whose own list is empty also when a calendar is shared with it.
func TestTheListOfCalendarsTakesAServiceAccountToo(t *testing.T) {
	status, body, auth, asked := http.StatusOK, `{"items":[{"id":"ann@example.test","summary":"Ann"},{"id":"b"}]}`, "", ""
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth, asked = r.Header.Get("Authorization"), r.URL.Path+"?"+r.URL.RawQuery
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(server.Close)
	t.Cleanup(loadoptions.SetGoogleCalendarBaseForTest(server.URL + "/calendar/v3"))
	tokens := newPickerTokenStub(t)
	policy := grantedPolicy(t, server.URL)
	tokenHost, _ := url.Parse(tokens.server.URL)
	policy.AllowedPrivateEndpoints = append(policy.AllowedPrivateEndpoints, tokenHost.Host)
	robot := serviceAccountCredential(t)
	load := func(id string, resolve loadoptions.CredentialResolver) (loadoptions.Result, error) {
		resolver := loadoptions.NewResolver(policy, 0)
		if err := loadoptions.RegisterGoogleCalendar(resolver); err != nil {
			t.Fatal(err)
		}
		return resolver.Load(context.Background(), internalLoader(loadoptions.GoogleCalendarsLoader, credentials.GoogleCalendarOAuthType),
			loadoptions.Scope{TenantID: "t1"}, id, resolve)
	}
	person := sheetsCredential("127.0.0.1")
	person.record.Type = credentials.GoogleCalendarOAuthType

	result, err := load("cred_sheets", person)
	if err != nil || len(result.Options) != 2 || result.Options[0] != (loadoptions.Option{Label: "Ann", Value: "ann@example.test"}) || result.Options[1].Label != "b" {
		t.Fatalf("result = %#v, %v", result, err)
	}
	if auth != "Bearer ya29.test" || asked != "/calendar/v3/users/me/calendarList?maxResults=250" {
		t.Errorf("asked %s as %q", asked, auth)
	}

	body = `{"items":[]}`
	result, err = load("cred_robot", robot)
	if err != nil || auth != "Bearer sa-1" || tokens.minted()[0] != credentials.GoogleCalendarScope || !strings.Contains(result.Reason, "By ID") {
		t.Errorf("result = %#v, %v as %q for %v", result, err, auth, tokens.minted())
	}
	if result, err = load("cred_sheets", person); err != nil || result.Reason != "" {
		t.Errorf("a person without calendars gave %#v, %v", result, err)
	}

	status, body = http.StatusForbidden, `{"error":{"message":"SECRET-DETAIL in project 42","errors":[{"reason":"accessNotConfigured"}]}}`
	result, err = load("cred_robot", robot)
	if err != nil || strings.Contains(result.Reason, "SECRET-DETAIL") ||
		!strings.HasPrefix(result.Reason, "Google Calendar refused the list of calendars (403). Enable Google Calendar API in the Google Cloud project of the service account") {
		t.Errorf("result = %#v, %v", result, err)
	}
	status = http.StatusInternalServerError
	if result, err = load("cred_sheets", person); err == nil || strings.Contains(err.Error(), "SECRET-DETAIL") || !strings.Contains(err.Error(), "(500)") {
		t.Errorf("result = %#v, %v, want an error", result, err)
	}
}

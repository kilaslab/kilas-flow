package credentials_test

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/credentials"
)

func TestTheCalendarCredentialIsN8nsTypeAndAGoogleOAuthType(t *testing.T) {
	t.Parallel()

	if credentials.GoogleCalendarOAuthType != "googleCalendarOAuth2Api" {
		t.Fatalf("GoogleCalendarOAuthType = %q, want n8n's ID byte for byte", credentials.GoogleCalendarOAuthType)
	}
	definition, found := credentials.Lookup(credentials.GoogleCalendarOAuthType)
	if !found {
		t.Fatal("the Calendar credential type is not registered")
	}
	if !credentials.IsGoogleOAuth(credentials.GoogleCalendarOAuthType) {
		t.Error("IsGoogleOAuth = false, so Connect and the token refresh would skip it")
	}
	// The same fields as every other Google type, so Connect fills it the same
	// way.
	sheets, _ := credentials.Lookup(credentials.GoogleSheetsOAuthType)
	keys := func(fields []credentials.Field) []string {
		names := make([]string, 0, len(fields))
		for _, field := range fields {
			names = append(names, field.Key)
		}
		slices.Sort(names)
		return names
	}
	if got, want := keys(definition.Fields), keys(sheets.Fields); !slices.Equal(got, want) {
		t.Errorf("fields = %v, want the Google fields %v", got, want)
	}
}

// Connect asks for exactly the calendar scope: read and write events, and the
// free/busy query, which it also answers.
func TestTheCalendarCredentialAsksForTheCalendarScopeOnly(t *testing.T) {
	t.Parallel()

	got := strings.Fields(credentials.GoogleDefaultScope(credentials.GoogleCalendarOAuthType))
	if !slices.Equal(got, []string{"https://www.googleapis.com/auth/calendar"}) {
		t.Errorf("GoogleDefaultScope = %q, want only the calendar scope", got)
	}
}

func TestTheCalendarCredentialProbesThePrimaryCalendar(t *testing.T) {
	t.Parallel()

	definition, _ := credentials.Default().Get(credentials.GoogleCalendarOAuthType)
	if definition.Test == nil {
		t.Fatal("the Calendar credential has no Test probe")
	}
	// The userinfo endpoint needs a profile scope this type does not ask for;
	// the primary calendar is answered under the calendar scope.
	parsed, err := url.Parse(definition.Test.URL)
	if err != nil || parsed.Host != "www.googleapis.com" || parsed.Path != "/calendar/v3/calendars/primary" {
		t.Errorf("Test probes %q, want the primary calendar", definition.Test.URL)
	}
}

func TestTheCalendarCredentialDefaultsToTheGoogleHosts(t *testing.T) {
	t.Parallel()

	record := credentials.Record{Type: credentials.GoogleCalendarOAuthType}
	credentials.ApplyDefaultDomains(&record)
	if !slices.Equal(record.AllowedDomains, credentials.GoogleDefaultDomains) {
		t.Errorf("AllowedDomains = %v, want the Google defaults %v", record.AllowedDomains, credentials.GoogleDefaultDomains)
	}
	if !record.AllowsHost("www.googleapis.com") {
		t.Error("www.googleapis.com, where the Calendar API lives, is outside the default scope")
	}
	for _, foreign := range []string{"attacker.test", "www.googleapis.com.attacker.test"} {
		if record.AllowsHost(foreign) {
			t.Errorf("AllowsHost(%q) = true, want it refused", foreign)
		}
	}
	if record.Unscoped() {
		t.Error("Unscoped() = true, want the Calendar type scoped by default")
	}
}

// The account a Calendar credential connected is read from the primary
// calendar, whose ID is the owner's address.
func TestTheCalendarCredentialNamesItsAccountFromThePrimaryCalendar(t *testing.T) {
	t.Parallel()

	for name, testCase := range map[string]struct {
		status  int
		body    string
		account string
	}{
		"the primary calendar":     {http.StatusOK, `{"kind":"calendar#calendar","id":"ada@example.test","summary":"Ada","timeZone":"Asia/Jakarta"}`, "ada@example.test"},
		"an ID that is no address": {http.StatusOK, `{"id":"primary"}`, ""},
		"no ID":                    {http.StatusOK, `{"summary":"Ada"}`, ""},
		"scope dropped":            {http.StatusForbidden, `{"error":{"message":"insufficient scopes for ya29.access"}}`, ""},
	} {
		var path string
		identity := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			path = r.URL.Path
			if got := r.Header.Get("Authorization"); got != "Bearer ya29.access" {
				t.Errorf("%s: Authorization = %q", name, got)
			}
			w.WriteHeader(testCase.status)
			_, _ = w.Write([]byte(testCase.body))
		}))
		account, err := credentials.FetchGoogleAccount(t.Context(), identity.Client(), credentials.GoogleCalendarOAuthType,
			identity.URL+"/calendar/v3/calendars/primary", "ya29.access")
		identity.Close()
		if account != testCase.account || (err == nil) != (testCase.account != "") {
			t.Errorf("%s: FetchGoogleAccount() = %q, %v, want %q", name, account, err, testCase.account)
		}
		if path != "/calendar/v3/calendars/primary" {
			t.Errorf("%s: asked %q", name, path)
		}
		if err != nil && strings.Contains(err.Error(), "ya29") {
			t.Errorf("%s: error %q carries the token or the body", name, err)
		}
	}

	// Only the Calendar type reads an account from "id": a Gmail answer that
	// happens to carry one is not taken for an address.
	identity := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"id":"ada@example.test"}`))
	}))
	defer identity.Close()
	if account, err := credentials.FetchGoogleAccount(t.Context(), identity.Client(), credentials.GmailOAuthType, identity.URL, "ya29.access"); err == nil {
		t.Errorf("a Gmail answer with only an id named %q", account)
	}
}

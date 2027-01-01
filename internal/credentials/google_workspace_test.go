package credentials_test

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/credentials"
)

// The Calendar and Docs types carry n8n's own IDs byte for byte, so an imported
// workflow's credential reference lands on the type it names, and both are
// Google types: Connect, the token refresh and the account label apply.
func TestTheCalendarAndDocsCredentialTypesAreN8NsOwnGoogleTypes(t *testing.T) {
	t.Parallel()

	if credentials.GoogleCalendarOAuthType != "googleCalendarOAuth2Api" {
		t.Errorf("GoogleCalendarOAuthType = %q", credentials.GoogleCalendarOAuthType)
	}
	if credentials.GoogleDocsOAuthType != "googleDocsOAuth2Api" {
		t.Errorf("GoogleDocsOAuthType = %q", credentials.GoogleDocsOAuthType)
	}
	for _, id := range []string{credentials.GoogleCalendarOAuthType, credentials.GoogleDocsOAuthType} {
		if _, found := credentials.Lookup(id); !found {
			t.Errorf("credential type %q is not registered", id)
		}
		if !credentials.IsGoogleOAuth(id) {
			t.Errorf("IsGoogleOAuth(%q) = false, so Connect and the token refresh would skip it", id)
		}
		record := credentials.Record{Type: id}
		for _, host := range []string{"www.googleapis.com", "docs.googleapis.com"} {
			if !record.AllowsHost(host) {
				t.Errorf("%s: AllowsHost(%q) = false, want the Google API hosts allowed by default", id, host)
			}
		}
		if record.AllowsHost("attacker.test") {
			t.Errorf("%s: AllowsHost(attacker.test) = true", id)
		}
	}
}

// Every request the nodes make is answered under the default scope of the
// credential that signs it. The accepted scopes are the ones Google's reference
// lists for each method.
func TestEveryCallTheCalendarAndDocsNodesMakeIsCoveredByTheirDefaultScope(t *testing.T) {
	t.Parallel()

	const prefix = "https://www.googleapis.com/auth/"
	accepted := func(names ...string) []string {
		scopes := make([]string, 0, len(names))
		for _, name := range names {
			scopes = append(scopes, prefix+name)
		}
		return scopes
	}
	readEvents := accepted("calendar", "calendar.readonly", "calendar.events", "calendar.events.readonly")
	writeEvents := accepted("calendar", "calendar.events")
	freeBusy := accepted("calendar", "calendar.readonly", "calendar.events.freebusy", "calendar.freebusy")
	calendarList := accepted("calendar", "calendar.readonly", "calendar.calendarlist", "calendar.calendarlist.readonly")
	readDocument := accepted("documents", "documents.readonly", "drive", "drive.file", "drive.readonly")
	writeDocument := accepted("documents", "drive", "drive.file")
	createFile := accepted("drive", "drive.appdata", "drive.file")
	about := accepted("drive", "drive.appdata", "drive.file", "drive.metadata", "drive.metadata.readonly", "drive.photos.readonly", "drive.readonly")

	for typeID, calls := range map[string]map[string][]string{
		credentials.GoogleCalendarOAuthType: {
			"events.list":                      readEvents,
			"events.get":                       readEvents,
			"events.insert":                    writeEvents,
			"events.patch":                     writeEvents,
			"events.delete":                    writeEvents,
			"freebusy.query":                   freeBusy,
			"calendarList.list (Test button)":  calendarList,
			"calendars.get primary (identity)": accepted("calendar", "calendar.readonly", "calendar.calendars", "calendar.calendars.readonly"),
		},
		credentials.GoogleDocsOAuthType: {
			"documents.get":                 readDocument,
			"documents.create":              writeDocument,
			"documents.batchUpdate":         writeDocument,
			"drive.files.create (folder)":   createFile,
			"drive.about.get (Test button)": about,
		},
	} {
		granted := strings.Fields(credentials.GoogleDefaultScope(typeID))
		for call, wantOne := range calls {
			covered := slices.ContainsFunc(granted, func(scope string) bool { return slices.Contains(wantOne, scope) })
			if !covered {
				t.Errorf("%s: %s needs one of %q, and the default scope is %q", typeID, call, wantOne, granted)
			}
		}
	}

	if got := strings.Fields(credentials.GoogleDefaultScope(credentials.GoogleCalendarOAuthType)); !reflect.DeepEqual(got, []string{prefix + "calendar"}) {
		t.Errorf("calendar default scope = %q", got)
	}
	if got := strings.Fields(credentials.GoogleDefaultScope(credentials.GoogleDocsOAuthType)); !reflect.DeepEqual(got, []string{prefix + "documents", prefix + "drive.file"}) {
		t.Errorf("docs default scope = %q", got)
	}

	for typeID, wantPath := range map[string]string{
		credentials.GoogleCalendarOAuthType: "/calendar/v3/users/me/calendarList",
		credentials.GoogleDocsOAuthType:     "/drive/v3/about",
	} {
		definition, found := credentials.Default().Get(typeID)
		if !found || definition.Test == nil {
			t.Fatalf("%s has no test probe", typeID)
		}
		parsed, err := url.Parse(definition.Test.URL)
		if err != nil || parsed.Host != "www.googleapis.com" || parsed.Path != wantPath {
			t.Errorf("%s probes %q, want %s", typeID, definition.Test.URL, wantPath)
		}
	}
}

// Connect names a Calendar credential's account from the primary calendar,
// whose id is the account's address, so no profile scope is asked for.
func TestACalendarCredentialIsNamedByItsPrimaryCalendar(t *testing.T) {
	t.Parallel()

	identity := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"id":"ada@example.test"}`))
	}))
	t.Cleanup(identity.Close)
	account, err := credentials.FetchGoogleAccount(t.Context(), identity.Client(), credentials.GoogleCalendarOAuthType, identity.URL, "ya29.token")
	if err != nil || account != "ada@example.test" {
		t.Fatalf("FetchGoogleAccount(calendar) = %q, %v", account, err)
	}
	// A Drive answer's top-level id is a file's, never an account.
	if account, err := credentials.FetchGoogleAccount(t.Context(), identity.Client(), credentials.GoogleDocsOAuthType, identity.URL, "ya29.token"); err == nil {
		t.Errorf("FetchGoogleAccount(docs) read an id as the account: %q", account)
	}
}

// The Test button of a Google credential asks for something that the credential's
// own scope answers. The OAuth userinfo endpoint answers 401 without a profile
// scope, which said of a Gmail or Drive sign-in that worked that it did not.
func TestAGoogleCredentialIsTestedUnderItsOwnScope(t *testing.T) {
	t.Parallel()

	for typeID, want := range map[string]string{
		credentials.GmailOAuthType:       "https://gmail.googleapis.com/gmail/v1/users/me/profile",
		credentials.GoogleDriveOAuthType: "https://www.googleapis.com/drive/v3/about?fields=user",
	} {
		definition, found := credentials.Default().Get(typeID)
		if !found || definition.Test == nil || definition.Test.URL != want {
			t.Errorf("%s is tested with %+v, want %s", typeID, definition.Test, want)
		}
	}
	for _, definition := range credentials.Default().List() {
		if credentials.IsGoogleOAuth(definition.ID) && definition.Test != nil && strings.Contains(definition.Test.URL, "userinfo") {
			t.Errorf("%s asks for the account's profile, which no scope of its own covers", definition.ID)
		}
	}
}

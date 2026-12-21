package credentials_test

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/credentials"
)

// The Google Tasks type carries n8n's own ID, so an imported Google Tasks node's
// credential reference lands on it, and it is a Google type: Connect, the token
// refresh and the default Google hosts apply.
func TestTheGoogleTasksCredentialTypeIsN8NsOwnGoogleType(t *testing.T) {
	t.Parallel()

	if credentials.GoogleTasksOAuthType != "googleTasksOAuth2Api" {
		t.Fatalf("GoogleTasksOAuthType = %q", credentials.GoogleTasksOAuthType)
	}
	definition, found := credentials.Default().Get(credentials.GoogleTasksOAuthType)
	if !found {
		t.Fatal("googleTasksOAuth2Api is not registered")
	}
	if !credentials.IsGoogleOAuth(credentials.GoogleTasksOAuthType) {
		t.Error("IsGoogleOAuth(googleTasksOAuth2Api) = false, so Connect and the token refresh would skip it")
	}
	record := credentials.Record{Type: credentials.GoogleTasksOAuthType}
	if !record.AllowsHost("tasks.googleapis.com") {
		t.Error("AllowsHost(tasks.googleapis.com) = false, want the Tasks API host allowed by default")
	}
	if record.AllowsHost("tasks.googleapis.com.attacker.test") || record.AllowsHost("attacker.test") {
		t.Error("a host outside Google's is allowed")
	}
	// Every call the node makes (tasks.list, get, insert, patch, move and
	// delete) and the Test button's tasklists.list are answered under tasks;
	// tasks.readonly would refuse every write.
	if got := credentials.GoogleDefaultScope(credentials.GoogleTasksOAuthType); got != "https://www.googleapis.com/auth/tasks" {
		t.Errorf("default scope = %q, want the tasks scope alone", got)
	}
	if definition.Test == nil {
		t.Fatal("googleTasksOAuth2Api has no test probe")
	}
	probe, err := url.Parse(definition.Test.URL)
	if err != nil || probe.Host != "tasks.googleapis.com" || probe.Path != "/tasks/v1/users/@me/lists" || probe.Query().Get("maxResults") != "1" {
		t.Errorf("test probe = %q, want one task list read from the Tasks API", definition.Test.URL)
	}
}

// No call under the tasks scope names the account's address, so Connect
// records no account label for a Tasks credential rather than guess one.
func TestAGoogleTasksCredentialIsNotNamedFromAnUnrelatedAnswer(t *testing.T) {
	t.Parallel()

	identity := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"id":"ada@example.test"}`))
	}))
	t.Cleanup(identity.Close)
	if account, err := credentials.FetchGoogleAccount(t.Context(), identity.Client(), credentials.GoogleTasksOAuthType, identity.URL, "ya29.token"); err == nil || account != "" {
		t.Errorf("FetchGoogleAccount(tasks) = %q, %v; want no account read", account, err)
	}
}

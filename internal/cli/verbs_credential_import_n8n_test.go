package cli

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// The export of a small n8n server. Each secret in it says so.
const n8nCredentialsExport = `[
 {"name":"Shop bot","type":"telegramApi","data":{"accessToken":"SECRET-bot","baseUrl":"https://api.telegram.org"}},
 {"name":"Billing","type":"httpHeaderAuth","data":{"name":"X-Key","value":"SECRET-key","allowedHttpRequestDomains":"domains","allowedDomains":"billing.example"}},
 {"name":"Here","type":"httpHeaderAuth","data":{"name":"X-Key","value":"SECRET-here"}},
 {"name":"Refused","type":"httpHeaderAuth","data":{"name":"X-Key","value":"SECRET-refused"}},
 {"name":"Store","type":"shopifyApi","data":{"password":"SECRET-store"}}]`

type importN8NRun struct {
	code           int
	stdout, stderr string
	sent           []string
}

func importsN8NCredentials(t *testing.T, create http.HandlerFunc, args ...string) importN8NRun {
	t.Helper()
	return importsN8NFile(t, n8nCredentialsExport, create, args...)
}

func importsN8NFile(t *testing.T, export string, create http.HandlerFunc, args ...string) importN8NRun {
	t.Helper()
	api := newRecordingAPI(map[string]http.HandlerFunc{
		apiPrefix + "/auth/me": jsonBody(http.StatusOK, identityWithoutScopes),
		apiPrefix + "/credential-types": jsonBody(http.StatusOK, `[{"id":"telegramApi","fields":[{"key":"accessToken","required":true},{"key":"baseUrl"}]},`+
			`{"id":"httpHeaderAuth","fields":[{"key":"name","required":true},{"key":"value","required":true}]}]`),
		apiPrefix + "/credentials": func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodGet {
				jsonBody(http.StatusOK, `[{"id":"cred_here","name":"Here","type":"httpHeaderAuth"}]`)(w, r)

				return
			}
			create(w, r)
		},
	})
	srv := stubAPI(t, api.routesFor(t))
	file := filepath.Join(t.TempDir(), "credentials.json")
	if err := os.WriteFile(file, []byte(export), 0o600); err != nil {
		t.Fatal(err)
	}
	run := importN8NRun{}
	run.code, _, run.stdout, run.stderr = runCLI(t, Env{
		Args:   append([]string{"credential", "import-n8n", "--url", srv.URL, "--file", file, "--verbose"}, args...),
		Getenv: homeEnv(t.TempDir(), nil),
	})
	for _, call := range api.calls {
		if call.Method == http.MethodPost {
			run.sent = append(run.sent, call.Body)
		}
	}
	if shown := run.stdout + run.stderr; strings.Contains(shown, "SECRET") {
		t.Errorf("the command printed a secret: %s", shown)
	}

	return run
}

func TestCredentialImportN8NStoresWhatTheServerHasATypeFor(t *testing.T) {
	creates := 0
	create := func(w http.ResponseWriter, r *http.Request) {
		if creates++; creates == 3 {
			// A refusal that repeats what it refused.
			jsonBody(http.StatusUnprocessableEntity, `{"status":422,"detail":"the header value \"SECRET-refused\" is not allowed",`+
				`"errors":[{"message":"not allowed","location":"body.fields.value","value":"SECRET-refused"}]}`)(w, r)

			return
		}
		jsonBody(http.StatusCreated, `{"id":"cred_new","name":"x"}`)(w, r)
	}
	run := importsN8NCredentials(t, create, "--yes", "--json")
	if run.code != ExitOK {
		t.Fatalf("exit = %d: %s %s", run.code, run.stdout, run.stderr)
	}
	var answer struct{ Data credentialImportReport }
	if err := json.Unmarshal([]byte(run.stdout), &answer); err != nil {
		t.Fatal(err)
	}
	report := answer.Data
	if report.Found != 5 || report.Created != 2 || report.Existing != 1 || report.Failed != 1 || report.Skipped != 1 {
		t.Errorf("report = %+v", report)
	}
	states := map[string]credentialImportEntry{}
	for _, one := range report.Credentials {
		states[one.Name] = one
	}
	if got := states["Here"]; got.Status != credentialExisting || got.ID != "cred_here" {
		t.Errorf("one that is here already = %+v", got)
	}
	if got := states["Refused"]; got.Status != credentialFailed || !strings.HasSuffix(got.Reason, "(value)") {
		t.Errorf("one the server refused = %+v", got)
	}
	if got := states["Store"]; got.Status != credentialSkipped || got.Reason == "" {
		t.Errorf("one without a type here = %+v", got)
	}
	if !strings.Contains(report.Next, "delete it now") {
		t.Errorf("next = %q", report.Next)
	}
	if len(run.sent) != 3 || run.sent[1] != `{"name":"Billing","type":"httpHeaderAuth","fields":{"name":"X-Key","value":"SECRET-key"},"allowedDomains":["billing.example"]}` {
		t.Errorf("sent %q", run.sent)
	}
}

func TestCredentialImportN8NPreviewStoresNothing(t *testing.T) {
	refuse := func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusInternalServerError) }
	run := importsN8NCredentials(t, refuse, "--preview")
	if run.code != ExitOK || len(run.sent) != 0 || !strings.Contains(run.stdout, "Shop bot") {
		t.Errorf("preview: exit %d, sent %q, printed %s %s", run.code, run.sent, run.stdout, run.stderr)
	}
	if run := importsN8NCredentials(t, refuse); run.code != ExitRefused || len(run.sent) != 0 {
		t.Errorf("without --yes: exit %d, sent %q", run.code, run.sent)
	}
}

// A server that stores nothing, such as one without an encryption key, is asked once
// and not for each credential.
func TestCredentialImportN8NStopsWhenTheServerStoresNothing(t *testing.T) {
	away := jsonBody(http.StatusServiceUnavailable, `{"status":503,"detail":"credential storage is not configured"}`)
	run := importsN8NCredentials(t, away, "--yes")
	if run.code == ExitOK || len(run.sent) != 1 || !strings.Contains(run.stdout+run.stderr, "not configured") {
		t.Errorf("exit %d, sent %d, printed %s %s", run.code, len(run.sent), run.stdout, run.stderr)
	}
}

// Whatever answers a credential, and in whatever form it repeats a value or a part of
// one, the value is not printed.
func TestCredentialImportN8NNeverRepeatsWhatAnAnswerRepeats(t *testing.T) {
	const export = `[{"name":"One","type":"httpHeaderAuth","data":{"name":"admin","value":"admin-S3CRETa/b c\nd-S3CRETe\"f"}}]`
	for _, status := range []int{400, 401, 403, 409, 413, 422, 429, 500, 502, 503} {
		for form, repeated := range map[string]string{
			"whole":              `admin-S3CRETa/b c`,
			"a part":             `...S3CRETa...`,
			"quoted":             `{\"value\":\"admin-S3CRETa/b c\\nd-S3CRETe\\\"f\"}`,
			"with a letter less": `admin-S3CRET`,
			"for a URL":          `value=admin-S3CRETa%2Fb+c%0Ad-S3CRETe%22f`,
			"all percent":        `%53%33%43%52%45%54%65`,
			"as code points":     `\\u0053\\u0033\\u0043\\u0052\\u0045\\u0054\\u0065`,
		} {
			answer := jsonBody(status, fmt.Sprintf(`{"status":%d,"title":"No","detail":"about %s","errors":[{"message":"bad %s","location":"body.fields.value"}]}`, status, repeated, repeated))
			for _, args := range [][]string{{"--yes"}, {"--yes", "--json"}} {
				run := importsN8NFile(t, export, answer, args...)
				shown := run.stdout + run.stderr
				if strings.Contains(shown, "S3CRET") || strings.Contains(shown, "%53") || strings.Contains(shown, "u0053") {
					t.Errorf("%d, %s: printed %s", status, form, shown)
				}
				if !strings.Contains(shown, strconv.Itoa(status)) || !strings.Contains(shown, "value") {
					t.Errorf("%d, %s: says neither the status nor the field: %s", status, form, shown)
				}
			}
		}
	}
	plain := importsN8NFile(t, export, func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "proxy: cannot pass on admin-S3CRETa", http.StatusBadGateway)
	}, "--yes", "--json")
	if shown := plain.stdout + plain.stderr; strings.Contains(shown, "S3CRET") || !strings.Contains(shown, "502") {
		t.Errorf("a proxy's text: %s", shown)
	}
	harmless := importsN8NFile(t, export, jsonBody(http.StatusUnprocessableEntity, `{"status":422,"detail":"this type is switched off here"}`), "--yes")
	if !strings.Contains(harmless.stdout, "this type is switched off here") {
		t.Errorf("an answer without a value is not shown: %s", harmless.stdout)
	}
}

// n8n lets two credentials have one name. Neither is lost, also when a first try broke
// off between them.
func TestCredentialImportN8NKeepsTwoOfOneName(t *testing.T) {
	const export = `[{"name":"Here","type":"httpHeaderAuth","data":{"name":"X","value":"SECRET-first"}},
		{"name":"Here","type":"httpHeaderAuth","data":{"name":"X","value":"SECRET-second"}}]`
	run := importsN8NFile(t, export, jsonBody(http.StatusCreated, `{"id":"cred_new","name":"x"}`), "--yes", "--json")
	var answer struct{ Data credentialImportReport }
	if err := json.Unmarshal([]byte(run.stdout), &answer); err != nil {
		t.Fatal(err)
	}
	if answer.Data.Existing != 1 || answer.Data.Created != 1 || len(run.sent) != 1 || !strings.Contains(run.sent[0], "SECRET-second") {
		t.Errorf("report %+v, sent %q", answer.Data, run.sent)
	}
	for _, one := range answer.Data.Credentials {
		if !strings.Contains(strings.Join(one.Notes, " "), "same name") {
			t.Errorf("%s %s says nothing of the other one", one.Status, one.Name)
		}
	}
}

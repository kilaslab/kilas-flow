package cli

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const importAllResponse = `{"preview":false,"found":3,"imported":2,"blocked":1,"failed":1,"skipped":0,` +
	`"workflows":[{"name":"Broken","status":"failed","reason":"the workflow contains no nodes","blocking":0,"lossy":0,"dropped":0},` +
	`{"name":"Orders","status":"imported","workflowId":"wf_1","blocking":1,"lossy":1,"dropped":1},` +
	`{"name":"Customer","status":"imported","workflowId":"wf_2","blocking":0,"lossy":0,"dropped":0}],` +
	`"credentials":[{"type":"telegramApi","name":"Shop bot","localTypes":["telegramApi"],"nodes":2,"attached":1,"workflows":["Orders"]}],` +
	`"unsupportedNodes":[{"type":"n8n-nodes-nowhere.odd","nodes":1,"replacement":"Use an HTTP Request."}],` +
	`"missingWorkflows":[{"n8nWorkflowId":"old1","name":"Old","calledBy":["Orders"]}],"workflowIds":{}}`

// importsAll runs the verb against a stub and answers what it sent and printed.
func importsAll(t *testing.T, args ...string) (sent map[string]json.RawMessage, stdout string) {
	t.Helper()
	api := newRecordingAPI(map[string]http.HandlerFunc{
		apiPrefix + "/auth/me":              jsonBody(http.StatusOK, identityWithoutScopes),
		apiPrefix + "/workflows/import-all": jsonBody(http.StatusOK, importAllResponse),
	})
	srv := stubAPI(t, api.routesFor(t))
	code, _, stdout, stderr := runCLI(t, Env{
		Args:   append([]string{"workflow", "import-all", "--url", srv.URL}, args...),
		Getenv: homeEnv(t.TempDir(), nil),
	})
	if code != ExitOK {
		t.Fatalf("exit = %d (stdout=%q stderr=%q)", code, stdout, stderr)
	}
	for _, call := range api.calls {
		if call.Method == http.MethodPost {
			if err := json.Unmarshal([]byte(call.Body), &sent); err != nil {
				t.Fatalf("the body is not JSON: %v", err)
			}
		}
	}

	return sent, stdout
}

func TestWorkflowImportAllSendsADirectoryInOneRequest(t *testing.T) {
	dir := t.TempDir()
	for name, body := range map[string]string{
		"b.json": "\ufeff" + `[{"name":"B","nodes":[]}]`, "a.json": `{"name":"A"}`, "cut.json": `{"name":`, "c.txt": "no",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	sent, stdout := importsAll(t, "--dir", dir, "--yes", "--quiet", "--credentials-by-name", "--include-archived",
		"--workflow", "n8n1=wf_9", "--credential", "telegramApi:A:b=c=cred_1")
	if stdout != "wf_1\nwf_2\n" {
		t.Errorf("stdout = %q, want the imported ids", stdout)
	}
	var files []importAllFile
	if err := json.Unmarshal(sent["files"], &files); err != nil || len(files) != 3 {
		t.Fatalf("files = %s (%v), want three", sent["files"], err)
	}
	if files[0].Name != "a.json" || files[1].Name != "b.json" || string(files[2].Content) != `"{\"name\":"` {
		t.Errorf("files = %s, want them in name order, and what isn't JSON as its text", sent["files"])
	}
	for key, want := range map[string]string{
		"credentialsByName": "true", "includeArchived": "true", "workflowIds": `{"n8n1":"wf_9"}`, "preview": "",
		"credentials": `[{"type":"telegramApi","name":"A:b=c","credentialId":"cred_1"}]`,
	} {
		if got := string(sent[key]); got != want {
			t.Errorf("%s = %s, want %s", key, got, want)
		}
	}
}

// A preview saves nothing, so it needs no --yes.
func TestWorkflowImportAllPreviewNeedsNoConfirmation(t *testing.T) {
	sent, _ := importsAll(t, "--file", n8nDocument(t, `[{"name":"A"}]`), "--preview")
	if string(sent["preview"]) != "true" {
		t.Errorf("preview = %s", sent["preview"])
	}
}

func TestWorkflowImportAllPrintsWhatNeedsAttention(t *testing.T) {
	var out strings.Builder
	humanWorkflowImportAll(&out, json.RawMessage(importAllResponse))
	for _, want := range []string{"the workflow contains no nodes", "wf_1", "Shop bot", "1 of 2", "n8n-nodes-nowhere.odd", "Use an HTTP Request.", "Old (old1), called by Orders"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("the report does not say %q:\n%s", want, out.String())
		}
	}
}

func TestWorkflowImportAllRefusesAMalformedInvocation(t *testing.T) {
	document := n8nDocument(t, `[]`)
	for name, test := range map[string]struct {
		args []string
		want string
	}{
		"no source":    {nil, "no document"},
		"both":         {[]string{"--file", document, "--dir", "."}, "mutually exclusive"},
		"a credential": {[]string{"--file", document, "--credential", "Shop bot=cred_1"}, "n8nType:n8nName=credentialId"},
		"no id":        {[]string{"--file", document, "--credential", "telegramApi:Shop bot="}, "n8nType:n8nName=credentialId"},
		"an argument":  {[]string{"export.json"}, "takes no arguments"},
	} {
		t.Run(name, func(t *testing.T) {
			if got := usageMessage(t, append([]string{"workflow", "import-all", "--yes"}, test.args...)); !strings.Contains(got, test.want) {
				t.Errorf("message = %q, want it to hold %q", got, test.want)
			}
		})
	}
}

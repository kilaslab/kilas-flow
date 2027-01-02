package cli

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

const canvasDocument = `{"schemaVersion":1,"name":"Orders","settings":{},"nodes":[
	{"id":"a","name":"HTTP Request","type":"kilasflow.httpRequest","typeVersion":1,"position":{"x":0,"y":0}},
	{"id":"b","name":"Mail","type":"kilasflow.set","typeVersion":1,"position":{"x":0,"y":0},"parameters":{"to":"{{ $('HTTP Request').item.json.to }}"}}],
	"connections":[{"id":"1","kind":"main","source":{"nodeId":"a","port":"main"},"target":{"nodeId":"b","port":"main"}}]}`

func canvasRevisionJSON(id string, revision string, document string) string {
	return `{"id":"` + id + `","revision":` + revision + `,"createdAt":"2027-01-01T00:00:00Z","document":` + document + `}`
}

// canvasAPI serves one workflow whose third revision is the latest and whose
// first is live, and keeps what is saved.
func canvasAPI(t *testing.T, document string) (run func(args ...string) (int, map[string]any), saved *[]string) {
	t.Helper()
	saved = &[]string{}
	srv := stubAPI(t, map[string]http.HandlerFunc{
		apiPrefix + "/workflows/wf_1": func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodGet {
				jsonBody(http.StatusOK, `{"id":"wf_1","latestVersion":`+canvasRevisionJSON("v3", "3", document)+
					`,"activeVersion":`+canvasRevisionJSON("v1", "1", canvasDocument)+`}`)(w, r)

				return
			}
			body, err := io.ReadAll(r.Body)
			if err != nil {
				t.Error(err)
			}
			if r.Method != http.MethodPut || r.Header.Get("If-Match") != "v3" {
				t.Errorf("%s with If-Match %q, want a PUT of what v3 was", r.Method, r.Header.Get("If-Match"))
			}
			*saved = append(*saved, string(body))
			jsonBody(http.StatusOK, `{"id":"wf_1","latestVersion":`+canvasRevisionJSON("v4", "4", string(body))+`}`)(w, r)
		},
		apiPrefix + "/workflows/wf_1/versions": jsonBody(http.StatusOK,
			`{"items":[{"id":"v3","revision":3},{"id":"v2","revision":2},{"id":"v1","revision":1}]}`),
		apiPrefix + "/workflows/wf_1/versions/v1": jsonBody(http.StatusOK, canvasRevisionJSON("v1", "1", canvasDocument)),
		apiPrefix + "/workflows/wf_1/versions/v2": jsonBody(http.StatusOK,
			canvasRevisionJSON("v2", "2", strings.Replace(canvasDocument, `"Orders"`, `"Orders 2"`, 1))),
	})

	return func(args ...string) (int, map[string]any) {
		code, _, stdout, _ := runCLI(t, Env{Args: append(args, "--url", srv.URL, "--json"), Getenv: homeEnv(t.TempDir(), nil)})
		var answer map[string]any
		if err := json.Unmarshal([]byte(stdout), &answer); err != nil {
			t.Fatalf("%v answered %q", args, stdout)
		}

		return code, answer
	}, saved
}

func TestRenameNodeSavesTheWholeWorkflow(t *testing.T) {
	run, saved := canvasAPI(t, canvasDocument)
	code, answer := run("workflow", "rename-node", "wf_1", "HTTP Request", "Get orders")
	data, _ := answer["data"].(map[string]any)
	if code != ExitOK || data["versionId"] != "v4" || data["referencesRewritten"] != 1.0 || data["changed"] != true {
		t.Fatalf("exit = %d, %v", code, answer)
	}
	if len(*saved) != 1 || !strings.Contains((*saved)[0], `$('Get orders').item`) || strings.Contains((*saved)[0], "HTTP Request") {
		t.Errorf("saved %v", *saved)
	}

	for _, args := range [][]string{{"wf_1", "HTTP Request", "Mail"}, {"wf_1", "nobody", "Mail 2"}, {"wf_1", "Mail"}} {
		if code, _ := run(append([]string{"workflow", "rename-node"}, args...)...); code != ExitUsage {
			t.Errorf("%v exit = %d, want %d", args, code, ExitUsage)
		}
	}
	if code, answer := run("workflow", "rename-node", "wf_1", "a", "HTTP Request"); code != ExitOK || answer["data"].(map[string]any)["changed"] != false {
		t.Errorf("the same name: exit = %d, %v", code, answer)
	}
	if len(*saved) != 1 {
		t.Errorf("%d saves, want the one", len(*saved))
	}
}

func TestTidySavesOnlyWhatMoved(t *testing.T) {
	run, saved := canvasAPI(t, canvasDocument)
	if code, answer := run("workflow", "tidy", "wf_1"); code != ExitOK || len(*saved) != 1 {
		t.Fatalf("exit = %d, %v, %d saves", code, answer, len(*saved))
	}
	run, again := canvasAPI(t, (*saved)[0])
	code, answer := run("workflow", "tidy", "wf_1")
	if data, _ := answer["data"].(map[string]any); code != ExitOK || data["changed"] != false || data["versionId"] != "v3" || len(*again) != 0 {
		t.Errorf("exit = %d, %v, %d saves of a tidy workflow", code, answer, len(*again))
	}
}

func TestDiffComparesWithWhatIsLive(t *testing.T) {
	run, _ := canvasAPI(t, strings.Replace(canvasDocument, `"position":{"x":0,"y":0}`, `"position":{"x":9,"y":0}`, 1))
	for _, try := range []struct {
		args            []string
		from, to        float64
		cosmetic, named bool
	}{
		{nil, 1, 3, true, false},
		{[]string{"--from", "v2"}, 2, 3, false, true},
		{[]string{"--to", "v2"}, 1, 2, false, true},
	} {
		code, answer := run(append([]string{"workflow", "diff", "wf_1"}, try.args...)...)
		data, _ := answer["data"].(map[string]any)
		if code != ExitOK {
			t.Fatalf("%v exit = %d, %v", try.args, code, answer)
		}
		from, to := data["from"].(map[string]any)["revision"], data["to"].(map[string]any)["revision"]
		if from != try.from || to != try.to || data["cosmeticOnly"] != try.cosmetic || (data["name"] != nil) != try.named {
			t.Errorf("%v compared %v with %v: %v", try.args, from, to, data)
		}
	}
	if code, _ := run("workflow", "diff", "wf_1", "--to", "v1"); code != ExitUsage {
		t.Errorf("the first revision alone: exit = %d, want %d", code, ExitUsage)
	}
}

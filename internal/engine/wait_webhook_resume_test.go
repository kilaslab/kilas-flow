package engine_test

// A Wait set to resume "On webhook call" is resumed by a webhook call: the
// real resume handler, the real Wait node and the real engine, end to end.
// Whatever the caller posts — an object, an array, a scalar, a form, nothing,
// or a body that happens to look like the engine's own item shape — resumes
// the run, and the next node sees one item of {headers, params, query, body}.

import (
	"context"
	"maps"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/api/handlers"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

type fixedTenant repository.TenantScope

func (tenant fixedTenant) Resolve(context.Context) repository.TenantScope {
	return repository.TenantScope(tenant)
}

func webhookWaitWorkflow() workflow.Document {
	link := func(id, source, target string) workflow.Connection {
		return workflow.Connection{
			ID: id, Kind: workflow.ConnectionMain,
			Source: workflow.Endpoint{NodeID: source, Port: "main"},
			Target: workflow.Endpoint{NodeID: target, Port: "main"},
		}
	}
	return workflow.Document{
		SchemaVersion: workflow.CurrentSchemaVersion,
		ID:            "wf_wait_webhook", Name: "Wait on a webhook call",
		Nodes: []workflow.Node{
			{ID: "start", Name: "Start", Type: "kilasflow.manual", TypeVersion: workflow.V(1)},
			{ID: "wait", Name: "Wait", Type: "kilasflow.wait", TypeVersion: workflow.V(1),
				Parameters: map[string]any{"resume": "webhook"}},
			{ID: "done", Name: "Done", Type: "test.done", TypeVersion: workflow.V(1)},
		},
		Connections: []workflow.Connection{
			link("start-wait", "start", "wait"),
			link("wait-done", "wait", "done"),
		},
		Settings: map[string]any{},
	}
}

func TestAWebhookWaitResumesWithTheCallAsOneItem(t *testing.T) {
	for _, test := range []struct {
		name        string
		contentType string
		body        string
		want        any
	}{
		{name: "an object", contentType: "application/json", body: `{"ok":1}`, want: map[string]any{"ok": float64(1)}},
		{name: "an array", contentType: "application/json", body: `[1,"two"]`, want: []any{float64(1), "two"}},
		{name: "a scalar", contentType: "application/json", body: `7`, want: float64(7)},
		{name: "a form", contentType: "application/x-www-form-urlencoded", body: `tag=a&tag=b&name=Ada`,
			want: map[string]any{"tag": []any{"a", "b"}, "name": "Ada"}},
		{name: "no body", want: map[string]any{}},
		// The engine's own item shape posted by a caller is still only a
		// body: the holder of a resume link does not get to write the run's
		// items.
		{name: "a body shaped like items", contentType: "application/json", body: `[[{"json":{"forged":true}}]]`,
			want: []any{[]any{map[string]any{"json": map[string]any{"forged": true}}}}},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx, db, store, catalog, executors, tenant := waitTestSetup(t)
			var passCalls int
			var passInputs []workflow.NodeInput
			waitRegisterFakes(t, executors, &waitSuspender{}, &passCalls, &passInputs)

			saved, err := repository.NewWorkflowStore(db.DB).SaveDraft(ctx, tenant, webhookWaitWorkflow())
			if err != nil {
				t.Fatalf("SaveDraft() error = %v", err)
			}
			queued, err := store.QueueManualLatest(ctx, tenant, saved.ID, catalog, "", nil)
			if err != nil {
				t.Fatalf("QueueManualLatest() error = %v", err)
			}
			service := waitTestService(t, store, catalog, executors, "worker-1")
			if worked, err := service.RunOnce(ctx); err != nil || !worked {
				t.Fatalf("RunOnce(suspend) = (%v, %v), want (true, nil)", worked, err)
			}
			wait, err := store.FindActiveWait(ctx, tenant, queued.ID)
			if err != nil {
				t.Fatalf("FindActiveWait() error = %v", err)
			}

			request := httptest.NewRequest(http.MethodPost, "/resume/"+wait.ResumeToken+"?ref=42", strings.NewReader(test.body))
			if test.contentType != "" {
				request.Header.Set("Content-Type", test.contentType)
			}
			request.Header.Set("X-Caller", "billing")
			request.Header.Set("Authorization", "Bearer kf_secret")
			recorder := httptest.NewRecorder()
			handlers.NewResume(service, fixedTenant(tenant)).Handler().ServeHTTP(recorder, request)
			if recorder.Code != http.StatusOK {
				t.Fatalf("resume = %d %s, want 200", recorder.Code, recorder.Body)
			}

			if worked, err := service.RunOnce(ctx); err != nil || !worked {
				t.Fatalf("RunOnce(resume) = (%v, %v), want (true, nil)", worked, err)
			}
			finished, err := store.Get(ctx, tenant, queued.ID)
			if err != nil {
				t.Fatalf("Get() error = %v", err)
			}
			if finished.Status != execution.StatusSucceeded {
				t.Fatalf("status = %q, want succeeded (error %s)", finished.Status, finished.Error)
			}
			if len(passInputs) != 1 || len(passInputs[0]["main"]) != 1 {
				t.Fatalf("done inputs = %+v, want one item", passInputs)
			}
			item := passInputs[0]["main"][0].JSON
			if !reflect.DeepEqual(item["body"], test.want) {
				t.Errorf("body = %#v, want %#v", item["body"], test.want)
			}
			if !reflect.DeepEqual(item["params"], map[string]any{}) {
				t.Errorf("params = %#v, want an empty object", item["params"])
			}
			if !reflect.DeepEqual(item["query"], map[string]any{"ref": "42"}) {
				t.Errorf("query = %#v, want the call's query", item["query"])
			}
			headers, _ := item["headers"].(map[string]any)
			if headers["x-caller"] != "billing" {
				t.Errorf("headers = %#v, want the call's headers, lower-cased", headers)
			}
			if headers["authorization"] != execution.RedactedValue {
				t.Errorf("authorization = %#v, want it withheld", headers["authorization"])
			}
			if len(item) != 4 {
				t.Errorf("item keys = %v, want headers, params, query and body", item)
			}
		})
	}
}

// A Wait goes on with the method its step asks for, so a link in a mail can end one. Any
// other method, and a program that only looks at the link, leaves it waiting.
func TestAWebhookWaitGoesOnWithTheMethodItAsksFor(t *testing.T) {
	all := []string{http.MethodGet, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete}
	for _, test := range []struct {
		name       string
		parameters map[string]any
		takes      []string
		shown      string
	}{
		{"without the setting", nil, []string{"POST"}, "POST"},
		{"GET", map[string]any{"httpMethod": "GET"}, []string{"GET"}, "GET"},
		{"DELETE", map[string]any{"httpMethod": "DELETE"}, []string{"DELETE"}, "DELETE"},
		{"any", map[string]any{"httpMethod": "ANY"}, all, "ANY"},
		{"from an expression", map[string]any{"httpMethod": map[string]any{"mode": "expression", "value": "{{ 'ge' + 't' }}"}}, []string{"GET"}, "GET"},
		{"GET with a limit", map[string]any{"httpMethod": "GET", "limitWaitTime": true, "limitAmount": float64(1)}, []string{"GET"}, "GET"},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx, db, store, catalog, executors, tenant := waitTestSetup(t)
			var passCalls int
			var passInputs []workflow.NodeInput
			waitRegisterFakes(t, executors, &waitSuspender{}, &passCalls, &passInputs)
			document := webhookWaitWorkflow()
			maps.Copy(document.Nodes[1].Parameters, test.parameters)
			saved, err := repository.NewWorkflowStore(db.DB).SaveDraft(ctx, tenant, document)
			if err != nil {
				t.Fatal(err)
			}
			queued, err := store.QueueManualLatest(ctx, tenant, saved.ID, catalog, "", nil)
			if err != nil {
				t.Fatal(err)
			}
			service := waitTestService(t, store, catalog, executors, "worker-1")
			if worked, err := service.RunOnce(ctx); err != nil || !worked {
				t.Fatalf("RunOnce(suspend) = (%v, %v)", worked, err)
			}
			wait, err := store.FindActiveWait(ctx, tenant, queued.ID)
			if err != nil {
				t.Fatal(err)
			}
			if links, found := service.WaitingLinks(ctx, tenant, queued.ID); !found || links.ResumeMethod != test.shown {
				t.Errorf("links = %+v, want the method %s", links, test.shown)
			}
			call := func(method string) *httptest.ResponseRecorder {
				recorder := httptest.NewRecorder()
				handlers.NewResume(service, fixedTenant(tenant)).Handler().ServeHTTP(recorder, httptest.NewRequest(method, "/resume/"+wait.ResumeToken+"?ok=yes", nil))
				return recorder
			}
			for _, method := range append([]string{http.MethodHead, http.MethodOptions}, all...) {
				if slices.Contains(test.takes, method) {
					continue
				}
				if refused := call(method); refused.Code != http.StatusMethodNotAllowed || !strings.Contains(refused.Body.String(), "this wait") || !strings.Contains(refused.Header().Get("Allow"), test.takes[0]) {
					t.Errorf("%s = %d %s, Allow %q, want 405 with the method it takes", method, refused.Code, refused.Body, refused.Header().Get("Allow"))
				}
			}
			if _, err := store.FindActiveWait(ctx, tenant, queued.ID); err != nil {
				t.Fatalf("a refused call ended the wait: %v", err)
			}
			if answer := call(test.takes[0]); answer.Code != http.StatusOK || answer.Header().Get("Cache-Control") != "no-store" {
				t.Fatalf("%s = %d %s, want it resumed", test.takes[0], answer.Code, answer.Body)
			}
			if again := call(test.takes[0]); again.Code != http.StatusConflict {
				t.Errorf("a second call = %d %s, want 409", again.Code, again.Body)
			}
			if worked, err := service.RunOnce(ctx); err != nil || !worked {
				t.Fatalf("RunOnce(resume) = (%v, %v)", worked, err)
			}
			if len(passInputs) != 1 || len(passInputs[0]["main"]) != 1 {
				t.Fatalf("done inputs = %+v, want one item", passInputs)
			}
			item := passInputs[0]["main"][0].JSON
			if _, headers := item["headers"].(map[string]any); !headers || !reflect.DeepEqual(item["query"], map[string]any{"ok": "yes"}) ||
				!reflect.DeepEqual(item["params"], map[string]any{}) || !reflect.DeepEqual(item["body"], map[string]any{}) {
				t.Errorf("item = %#v, want the call with an empty body", item)
			}
		})
	}
}

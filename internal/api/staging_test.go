package api_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// stagedWorkflow is an endpoint that asks a service with a credential and runs a
// command, in the workspace "owner".
func stagedWorkflow(credentialID string) workflow.Document {
	node := func(id, kind string, parameters map[string]any) workflow.Node {
		return workflow.Node{ID: id, Name: id, Type: kind, TypeVersion: workflow.V(1), Parameters: parameters}
	}
	main := func(from, to string) workflow.Connection {
		return workflow.Connection{ID: from + to, Kind: workflow.ConnectionMain, Source: workflow.Endpoint{NodeID: from, Port: "main"}, Target: workflow.Endpoint{NodeID: to, Port: "main"}}
	}
	ask := node("ask", "kilasflow.httpRequest", map[string]any{"method": "GET", "url": "https://example.com"})
	ask.Credentials = map[string]string{"httpHeaderAuth": credentialID}
	return workflow.Document{
		SchemaVersion: workflow.CurrentSchemaVersion, Name: "Staged", Settings: map[string]any{},
		Nodes: []workflow.Node{
			node("in", "kilasflow.apiEndpoint", map[string]any{"method": "GET", "path": "/staged", "authentication": "none", "responseMode": "lastNode"}),
			ask, node("run", nodes.ExecuteCommandNodeType, map[string]any{"command": "true"}),
		},
		Connections: []workflow.Connection{main("in", "ask"), main("ask", "run")},
	}
}

func TestStagingAPI(t *testing.T) {
	server, keys := commandsAPI(t, node.AvailabilityRules{})
	owner, stranger := keys["owner"], keys["acme"]
	credential := func(key, name, kind string, fields map[string]string) string {
		id, _ := server.callJSON(t, http.MethodPost, "/api/v1/credentials", key, map[string]any{"name": name, "type": kind, "fields": fields}, http.StatusCreated)["id"].(string)
		return id
	}
	header := map[string]string{"name": "X-Key", "value": "the-secret"}
	live, test := credential(owner, "Live", "httpHeaderAuth", header), credential(owner, "Test", "httpHeaderAuth", header)
	wrongType := credential(owner, "Basic", "httpBearerAuth", map[string]string{"token": "t"})
	theirs := credential(stranger, "Theirs", "httpHeaderAuth", header)

	created := server.callJSON(t, http.MethodPost, "/api/v1/workflows", owner, workflowDraft(stagedWorkflow(live)), http.StatusCreated)
	id, _ := created["id"].(string)
	path := "/api/v1/workflows/" + id

	type value struct {
		Code, NodeID string
		Need         struct{ Kind, ID, Name, CredentialType string }
	}
	type problem struct {
		Detail string
		Errors []struct {
			Message, Location string
			Value             any
		}
	}
	refused := func(body any, status int) problem {
		t.Helper()
		answer := server.call(t, http.MethodPut, path+"/staging", owner, body)
		if answer.Code != status {
			t.Fatalf("PUT %v = %d, want %d: %s", body, answer.Code, status, answer.Body)
		}
		if strings.Contains(answer.Body.String(), "the-secret") {
			t.Errorf("the refusal shows a secret: %s", answer.Body)
		}
		var decoded problem
		if err := json.Unmarshal(answer.Body.Bytes(), &decoded); err != nil {
			t.Fatal(err)
		}
		return decoded
	}

	// Everything missing is named at once, so that one answer is enough to ask for it.
	missing := refused(map[string]any{}, http.StatusUnprocessableEntity)
	if len(missing.Errors) != 2 {
		t.Fatalf("missing: %+v", missing)
	}
	needs := make([]value, len(missing.Errors))
	for index, missed := range missing.Errors {
		raw, _ := json.Marshal(missed.Value)
		if err := json.Unmarshal(raw, &needs[index]); err != nil {
			t.Fatal(err)
		}
	}
	if first := needs[0]; missing.Errors[0].Location != "body/credentials" || first.Code != "staging.missing" || first.NodeID != "ask" ||
		first.Need.ID != live || first.Need.Name != "Live" || first.Need.CredentialType != "httpHeaderAuth" {
		t.Errorf("the credential: %+v", missing.Errors[0])
	}
	if second := needs[1]; missing.Errors[1].Location != "body/allow" || second.Need.ID != workflow.StagingSharesCommands || second.NodeID != "run" {
		t.Errorf("the command: %+v", missing.Errors[1])
	}
	choose := func(target string) map[string]any {
		return map[string]any{"credentials": map[string]string{live: target}, "allow": []string{"commands"}}
	}
	for name, try := range map[string]struct {
		body     map[string]any
		location string
	}{
		"another type":              {choose(wrongType), "body.credentials"},
		"another workspace's":       {choose(theirs), "body.credentials"},
		"one that is not there":     {choose("cred_none"), "body.credentials"},
		"something nobody heard of": {map[string]any{"credentials": map[string]string{live: test}, "allow": []string{"everything"}}, "body.allow"},
	} {
		if got := refused(try.body, http.StatusUnprocessableEntity); len(got.Errors) != 1 || !strings.HasPrefix(got.Errors[0].Location, try.location) {
			t.Errorf("%s: %+v, want it at %s", name, got, try.location)
		}
	}
	if status := server.callJSON(t, http.MethodGet, path+"/staging", owner, nil, http.StatusOK); status["active"] != false || status["staged"] != nil || status["stageable"] != true {
		t.Errorf("after the refusals: %v", status)
	}
	server.callJSON(t, http.MethodPost, path+"/staging/promote", owner, nil, http.StatusConflict)
	server.callJSON(t, http.MethodPost, path+"/rollback", owner, nil, http.StatusConflict)

	staged := server.callJSON(t, http.MethodPut, path+"/staging", owner, choose(test), http.StatusOK)
	base, _ := staged["baseUrl"].(string)
	if staged["active"] != true || !strings.HasPrefix(base, "/endpoints/staging-") {
		t.Errorf("staged: %v", staged)
	}
	if notices, _ := staged["notices"].([]any); len(notices) != 0 {
		t.Errorf("notices: %v", notices)
	}
	// An id the revision does not use is a mistyped one as often as not.
	typo := choose(test)
	typo["credentials"] = map[string]string{live: test, "cred_typo": test}
	if answer := server.callJSON(t, http.MethodPut, path+"/staging", owner, typo, http.StatusOK); !strings.Contains(fmt.Sprint(answer["notices"]), "cred_typo") {
		t.Errorf("a credential the revision does not use: %v", answer["notices"])
	}
	// Chosen once, it is remembered for the next revision.
	server.callJSON(t, http.MethodPut, path+"/staging", owner, map[string]any{}, http.StatusOK)

	// A key that did not make the workflow may not change its staging, whatever the
	// scopes, and one that reads the whole workspace may look.
	scopes := []string{"workflow:read", "workflow:write", "workflow:run", "workflow:activate"}
	agent := mintScopedKey(t, server, owner, "agent", map[string]any{"scopes": scopes})
	bound := mintScopedKey(t, server, owner, "bound", map[string]any{"scopes": scopes, "workflowId": id})
	runner := mintScopedKey(t, server, owner, "runner", map[string]any{"scopes": []string{"workflow:run"}})
	session := mintEmbedSessionAs(t, server, owner, id, append(slices.Clone(scopes), "workflow:publish")...)
	for name, caller := range map[string]struct {
		key  string
		read int
	}{"scoped": {agent, 200}, "bound": {bound, 403}, "runs only": {runner, 200}, "another workspace": {stranger, 404}} {
		if got := server.call(t, http.MethodGet, path+"/staging", caller.key, nil); got.Code != caller.read {
			t.Errorf("%s key reads staging: %d, want %d: %s", name, got.Code, caller.read, got.Body)
		}
		want := http.StatusForbidden
		if caller.key == stranger {
			want = http.StatusNotFound
		}
		for _, write := range [][2]string{{http.MethodPut, "/staging"}, {http.MethodDelete, "/staging"}, {http.MethodPost, "/staging/promote"}, {http.MethodPost, "/rollback"}} {
			var body any
			if write[0] == http.MethodPut {
				body = choose(live)
			}
			got := server.call(t, write[0], path+write[1], caller.key, body)
			if want == http.StatusForbidden && !strings.Contains(got.Body.String(), "a key for the whole workspace") {
				t.Errorf("%s key: %s %s does not say who can: %s", name, write[0], write[1], got.Body)
			}
			if got.Code != want {
				t.Errorf("%s key: %s %s = %d, want %d: %s", name, write[0], write[1], got.Code, want, got.Body)
			}
		}
	}
	for _, try := range [][2]string{{http.MethodGet, "/staging"}, {http.MethodPut, "/staging"}, {http.MethodDelete, "/staging"}, {http.MethodPost, "/staging/promote"}, {http.MethodPost, "/rollback"}} {
		var body any
		if try[0] == http.MethodPut {
			body = choose(live)
		}
		if got := embedRequest(t, server.handler, session, try[0], path+try[1], body); got.Code != http.StatusForbidden {
			t.Errorf("an embed session: %s %s = %d: %s", try[0], try[1], got.Code, got.Body)
		}
	}

	// The id staging is stored under is nobody's: not a path, not a session's
	// workflow, and no answer names it.
	hidden := id + "~staging"
	for _, route := range []string{"", "/staging", "/versions", "/contract"} {
		if got := server.call(t, http.MethodGet, "/api/v1/workflows/"+hidden+route, owner, nil); got.Code != http.StatusNotFound {
			t.Errorf("GET %s%s = %d", hidden, route, got.Code)
		}
	}
	if got := server.call(t, http.MethodPost, "/api/v1/embed-sessions", owner, map[string]any{"workflowId": hidden, "scopes": []string{"workflow:read"}, "origin": embedOrigin}); got.Code < 400 {
		t.Errorf("a session on staging: %d", got.Code)
	}
	if got := server.call(t, http.MethodPost, "/api/v1/api-keys", owner, map[string]any{"label": "hidden", "scopes": []string{"workflow:read"}, "workflowId": hidden}); got.Code != http.StatusUnprocessableEntity {
		t.Errorf("a key on staging: %d: %s", got.Code, got.Body)
	}
	for _, route := range []string{"/workflows", "/workflows/" + id, "/workflows/" + id + "/staging", "/workflows/" + id + "/publish-events", "/endpoints?environment=staging", "/endpoints/openapi.json?environment=staging", "/overview"} {
		if got := server.call(t, http.MethodGet, "/api/v1"+route, owner, nil); got.Code != http.StatusOK || strings.Contains(got.Body.String(), "~staging") {
			t.Errorf("GET %s = %d: %s", route, got.Code, got.Body)
		}
	}

	// A credential staging uses is in use, and says by what.
	if got := server.call(t, http.MethodDelete, "/api/v1/credentials/"+test, owner, nil); got.Code != http.StatusConflict || strings.Contains(got.Body.String(), "~staging") {
		t.Errorf("deleting staging's credential = %d: %s", got.Code, got.Body)
	}

	published := server.callJSON(t, http.MethodPost, path+"/staging/promote", owner, map[string]any{"reason": "tried"}, http.StatusOK)
	if active, _ := published["activeVersion"].(map[string]any); published["active"] != true || active["revision"] != float64(1) {
		t.Errorf("promoted: %v", published)
	}
	if stored := server.call(t, http.MethodGet, path, owner, nil).Body.String(); !strings.Contains(stored, live) || strings.Contains(stored, test) {
		t.Errorf("production took staging's credential: %s", stored)
	}
	// Without staging, nothing a workflow answers mentions it.
	plain := server.createWorkflowAs(t, owner, "Plain")
	if body := server.call(t, http.MethodGet, "/api/v1/workflows/"+plain, owner, nil).Body.String(); strings.Contains(body, "staging") {
		t.Errorf("a workflow that was never staged: %s", body)
	}
	if status := server.callJSON(t, http.MethodGet, "/api/v1/workflows/"+plain+"/staging", owner, nil, http.StatusOK); status["stageable"] != false {
		t.Errorf("a workflow without an endpoint: %v", status)
	}
}

// An agent's key stages, promotes, goes back and stops the workflows it made.
// It gives staging nothing that is production's, and makes nothing live that an
// agent may not run.
func TestAnAgentStagesTheWorkflowsItMade(t *testing.T) {
	server, keys := commandsAPI(t, node.AvailabilityRules{})
	owner := keys["owner"]
	credential := func(name string, domains ...string) string {
		id, _ := server.callJSON(t, http.MethodPost, "/api/v1/credentials", owner, map[string]any{
			"name": name, "type": "httpHeaderAuth", "fields": map[string]string{"name": "X-Key", "value": "the-secret"}, "allowedDomains": domains,
		}, http.StatusCreated)["id"].(string)
		return id
	}
	live, test, anywhere := credential("Live", "example.com"), credential("Test", "example.com"), credential("Sent anywhere")
	scopes := []string{"workflow:read", "workflow:write", "workflow:run", "workflow:activate"}
	agent := mintScopedKey(t, server, owner, "agent", map[string]any{"scopes": scopes})
	writer := mintScopedKey(t, server, owner, "writer", map[string]any{"scopes": scopes[:3]})
	draft := func(path string) any {
		document := stagedWorkflow(live)
		document.Nodes, document.Connections = document.Nodes[:2], document.Connections[:1]
		document.Nodes[0].Parameters["path"] = path
		return workflowDraft(document)
	}
	made, _ := server.callJSON(t, http.MethodPost, "/api/v1/workflows", agent, draft("/agent"), http.StatusCreated)["id"].(string)
	owners, _ := server.callJSON(t, http.MethodPost, "/api/v1/workflows", owner, draft("/owner"), http.StatusCreated)["id"].(string)
	path := "/api/v1/workflows/" + made
	choose := func(from, to string) map[string]any {
		return map[string]any{"credentials": map[string]string{from: to}}
	}
	stage := func(key string, body any, status int, says string) {
		t.Helper()
		if got := server.call(t, http.MethodPut, path+"/staging", key, body); got.Code != status || !strings.Contains(got.Body.String(), says) {
			t.Errorf("PUT %v = %d %s, want %d that says %q", body, got.Code, got.Body, status, says)
		}
	}

	stage(agent, map[string]any{}, http.StatusUnprocessableEntity, "staging.missing")
	stage(agent, choose(live, live), http.StatusForbidden, "Only a person")
	stage(agent, map[string]any{"credentials": map[string]string{live: test, test: live}}, http.StatusForbidden, "Only a person")
	stage(agent, map[string]any{"credentials": map[string]string{live: test}, "allow": []string{"files"}}, http.StatusForbidden, "allow files")
	stage(agent, choose(live, anywhere), http.StatusForbidden, "A person has to")
	stage(writer, choose(live, test), http.StatusForbidden, "cannot use staging")
	if status := server.callJSON(t, http.MethodGet, path+"/staging", agent, nil, http.StatusOK); status["active"] != false {
		t.Fatalf("after the refusals: %v", status)
	}

	revision := func(key string, path, name string) string {
		t.Helper()
		version, _ := server.callJSON(t, http.MethodGet, path, key, nil, http.StatusOK)[name].(map[string]any)
		id, _ := version["id"].(string)
		return id
	}
	save := func(key string, document any) {
		t.Helper()
		server.callJSON(t, http.MethodPut, path, key, document, http.StatusOK)
	}
	first := revision(agent, path, "latestVersion")
	stage(agent, choose(live, test), http.StatusOK, `"active":true`)
	server.callJSON(t, http.MethodPost, path+"/staging/promote", agent, nil, http.StatusOK)
	if got := revision(agent, path, "activeVersion"); got != first {
		t.Errorf("promoted %q, want %q", got, first)
	}
	save(agent, draft("/agent/v2"))
	stage(agent, map[string]any{}, http.StatusOK, `"active":true`)
	second := revision(agent, path, "latestVersion")
	server.callJSON(t, http.MethodPost, path+"/staging/promote", agent, map[string]any{"versionId": second}, http.StatusOK)
	server.callJSON(t, http.MethodPost, path+"/rollback", agent, nil, http.StatusOK)
	if got := revision(agent, path, "activeVersion"); got != first {
		t.Errorf("went back to %q, want %q", got, first)
	}

	// What a person shared stays shared, and what a person put there that an agent
	// may not run is a person's to stage and to put live.
	stage(owner, choose(live, live), http.StatusOK, `"active":true`)
	stage(agent, map[string]any{}, http.StatusOK, `"active":true`)
	save(owner, workflowDraft(stagedWorkflow(live)))
	stage(agent, map[string]any{}, http.StatusUnprocessableEntity, "commands")
	stage(owner, map[string]any{"allow": []string{"commands"}}, http.StatusOK, `"active":true`)
	stage(agent, map[string]any{}, http.StatusForbidden, "A person has to")
	if got := server.call(t, http.MethodPost, path+"/staging/promote", agent, nil); got.Code != http.StatusForbidden || !strings.Contains(got.Body.String(), "A person has to") {
		t.Errorf("promoting a person's command: %d %s", got.Code, got.Body)
	}
	if got := revision(agent, path, "activeVersion"); got != first {
		t.Errorf("production runs %q after the refusal, want %q", got, first)
	}
	server.callJSON(t, http.MethodPost, path+"/staging/promote", owner, nil, http.StatusOK)
	save(agent, draft("/agent/v3"))
	stage(agent, map[string]any{}, http.StatusOK, `"active":true`)
	server.callJSON(t, http.MethodPost, path+"/staging/promote", agent, nil, http.StatusOK)
	if got := server.call(t, http.MethodPost, path+"/rollback", agent, nil); got.Code != http.StatusForbidden {
		t.Errorf("going back to a person's command: %d %s", got.Code, got.Body)
	}
	server.callJSON(t, http.MethodDelete, path+"/staging", agent, nil, http.StatusOK)

	for _, try := range [][2]string{{http.MethodPut, "/staging"}, {http.MethodDelete, "/staging"}, {http.MethodPost, "/staging/promote"}, {http.MethodPost, "/rollback"}} {
		var body any
		if try[0] == http.MethodPut {
			body = choose(live, test)
		}
		if got := server.call(t, try[0], "/api/v1/workflows/"+owners+try[1], agent, body); got.Code != http.StatusForbidden || !strings.Contains(got.Body.String(), "made itself") {
			t.Errorf("the owner's workflow: %s %s = %d %s", try[0], try[1], got.Code, got.Body)
		}
	}
}

package api_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/api"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// A key with workflow:activate may switch on what it made. A person may edit that
// workflow afterwards and give it what the key may not use, and then it is a
// person who has to switch it on.

// activationState is what a refused activation must leave alone.
type activationState struct {
	active bool
	pinned string
	latest string
}

func activationStateOf(t *testing.T, server *authenticatedAPI, key, workflowID string) activationState {
	t.Helper()
	stored := server.callJSON(t, http.MethodGet, "/api/v1/workflows/"+workflowID, key, nil, http.StatusOK)
	state := activationState{active: stored["active"] == true}
	if version, ok := stored["activeVersion"].(map[string]any); ok {
		state.pinned, _ = version["id"].(string)
	}
	if version, ok := stored["latestVersion"].(map[string]any); ok {
		state.latest, _ = version["id"].(string)
	}
	return state
}

func TestAKeyCannotSwitchOnWhatAPersonAddedToItsWorkflow(t *testing.T) {
	server, keys := commandsAPI(t, node.AvailabilityRules{})
	owner, operator := keys["owner"], keys[repository.OperatorTenantID]
	agent := mintScopedKey(t, server, owner, "agent", map[string]any{"scopes": []string{"workflow:write", "workflow:activate"}})

	credential := func(name string, domains ...string) string {
		body := map[string]any{"name": name, "type": "httpHeaderAuth", "fields": map[string]string{"name": "X-Key", "value": "secret"}}
		if len(domains) > 0 {
			body["allowedDomains"] = domains
		}
		id, _ := server.callJSON(t, http.MethodPost, "/api/v1/credentials", owner, body, http.StatusCreated)["id"].(string)
		return id
	}
	unscoped, scoped := credential("Any host"), credential("One host", "partner.test")
	noOp := workflow.Node{ID: "off", Name: "Off", Type: hideableType, TypeVersion: workflow.V(1), Parameters: map[string]any{}}
	turnOff := `{"settings":{"nodes":{"deny":["` + hideableType + `"]}}}`

	for _, test := range []struct {
		name string
		// theirs is what the person adds.
		theirs workflow.Node
		status int
		says   []string
		// ownerStatus is what the same activation answers the person.
		ownerStatus int
		turnedOff   bool
	}{
		{"an Execute Command node", executeCommandNode(), http.StatusForbidden,
			[]string{"A person has to switch this workflow on", `node \"Render\" is an Execute Command node`}, http.StatusOK, false},
		{"a credential for any host", embedWorkflowNode("Send", unscoped), http.StatusForbidden,
			[]string{"A person has to switch this workflow on", `node \"Send\" attaches credential ` + unscoped, "no allowed domains"}, http.StatusOK, false},
		// Nobody in the workspace has the node, the person included.
		{"a node turned off for the workspace", noOp, http.StatusUnprocessableEntity,
			[]string{"node.not_available", hideableType}, http.StatusUnprocessableEntity, true},
	} {
		for _, running := range []bool{false, true} {
			name := test.name + ", not running"
			if running {
				name = test.name + ", running"
			}
			t.Run(name, func(t *testing.T) {
				id := server.createWorkflowAs(t, agent, "The agent's")
				path := "/api/v1/workflows/" + id
				if running {
					server.callJSON(t, http.MethodPost, path+"/activate", agent, nil, http.StatusOK)
				}
				server.callJSON(t, http.MethodPut, path, owner, workflowDraft(documentReferencing("Edited", test.theirs)), http.StatusOK)
				if test.turnedOff {
					settingsPatch(t, server, operator, "owner", turnOff, http.StatusOK)
					defer settingsPatch(t, server, operator, "owner", `{"settings":{"nodes":null}}`, http.StatusOK)
				}

				before := activationStateOf(t, server, owner, id)
				got := server.call(t, http.MethodPost, path+"/activate", agent, nil)
				if got.Code != test.status {
					t.Fatalf("activate = %d %s, want %d", got.Code, got.Body, test.status)
				}
				for _, words := range test.says {
					if !strings.Contains(got.Body.String(), words) {
						t.Errorf("refusal = %s, want it to say %q", got.Body, words)
					}
				}
				after := activationStateOf(t, server, owner, id)
				if after != before || after.active != running || running && after.pinned == after.latest {
					t.Errorf("after the refusal = %+v, before it %+v, want nothing changed and the edit not live", after, before)
				}

				if got := server.call(t, http.MethodPost, path+"/activate", owner, nil); got.Code != test.ownerStatus {
					t.Errorf("the owner's activate = %d %s, want %d", got.Code, got.Body, test.ownerStatus)
				}

				// A version with nothing the key may not use is the key's to
				// switch on again, whoever saved it.
				for who, key := range map[string]string{"the owner": owner, "the key": agent} {
					server.callJSON(t, http.MethodPut, path, key, workflowDraft(documentReferencing("Allowed", embedWorkflowNode("Send", scoped))), http.StatusOK)
					server.callJSON(t, http.MethodPost, path+"/activate", agent, nil, http.StatusOK)
					if state := activationStateOf(t, server, owner, id); !state.active || state.pinned != state.latest {
						t.Errorf("after %s saved an allowed version = %+v, want the latest live", who, state)
					}
				}
			})
		}
	}
}

// saveBeforeActivationStore is a person saving at the exact point between the
// check of a confined caller's activation and the activation itself.
type saveBeforeActivationStore struct {
	*repository.GORMWorkflowStore
	before func()
}

func (store *saveBeforeActivationStore) save() {
	if before := store.before; before != nil {
		store.before = nil
		before()
	}
}

func (store *saveBeforeActivationStore) Activate(ctx context.Context, tenant repository.TenantScope, workflowID string, catalog workflow.Catalog) (workflow.StoredWorkflow, error) {
	store.save()
	return store.GORMWorkflowStore.Activate(ctx, tenant, workflowID, catalog)
}

func (store *saveBeforeActivationStore) ActivateRevision(ctx context.Context, tenant repository.TenantScope, workflowID, versionID string, catalog workflow.Catalog) (workflow.StoredWorkflow, error) {
	store.save()
	return store.GORMWorkflowStore.ActivateRevision(ctx, tenant, workflowID, versionID, catalog)
}

func TestAnActivationPinsOnlyTheRevisionThatWasChecked(t *testing.T) {
	store := &saveBeforeActivationStore{}
	server, keys := commandsAPI(t, node.AvailabilityRules{}, func(deps *api.Deps) {
		store.GORMWorkflowStore = deps.Workflows.(*repository.GORMWorkflowStore)
		deps.Workflows = store
	})
	owner := keys["owner"]
	agent := mintScopedKey(t, server, owner, "agent", map[string]any{"scopes": []string{"workflow:write", "workflow:activate"}})

	for name, activate := range map[string]func(t *testing.T, id string) (int, string){
		"an agent token": func(t *testing.T, id string) (int, string) {
			got := server.call(t, http.MethodPost, "/api/v1/workflows/"+id+"/activate", agent, nil)
			return got.Code, got.Body.String()
		},
		"an embed session": func(t *testing.T, id string) (int, string) {
			token := mintEmbedSessionAs(t, server, owner, id, "workflow:activate")
			got := embedRequest(t, server.handler, token, http.MethodPost, "/api/v1/workflows/"+id+"/activate", nil)
			return got.Code, got.Body.String()
		},
	} {
		t.Run(name, func(t *testing.T) {
			id := server.createWorkflowAs(t, agent, "The agent's")
			path := "/api/v1/workflows/" + id
			server.callJSON(t, http.MethodPost, path+"/activate", agent, nil, http.StatusOK)
			first := activationStateOf(t, server, owner, id)
			server.callJSON(t, http.MethodPut, path, agent, workflowDraft(documentReferencing("Second")), http.StatusOK)

			store.before = func() {
				server.callJSON(t, http.MethodPut, path, owner, workflowDraft(documentReferencing("Edited", executeCommandNode())), http.StatusOK)
			}
			code, body := activate(t, id)
			if code != http.StatusConflict || !strings.Contains(body, "Read the latest version") {
				t.Errorf("activate = %d %s, want 409 saying to read the latest version", code, body)
			}
			if state := activationStateOf(t, server, owner, id); !state.active || state.pinned != first.pinned {
				t.Errorf("after the conflict = %+v, want %s still live", state, first.pinned)
			}

			// Trying again meets the check, which now reads what was saved.
			if code, body := activate(t, id); code != http.StatusForbidden || !strings.Contains(body, executeCommandRefusal) {
				t.Errorf("activate again = %d %s, want 403", code, body)
			}

			// The owner puts live whatever is latest, as before.
			store.before = func() {
				server.callJSON(t, http.MethodPut, path, owner, workflowDraft(documentReferencing("Edited again", executeCommandNode())), http.StatusOK)
			}
			server.callJSON(t, http.MethodPost, path+"/activate", owner, nil, http.StatusOK)
			if state := activationStateOf(t, server, owner, id); state.pinned != state.latest {
				t.Errorf("after the owner's activate = %+v, want the latest live", state)
			}
		})
	}
}

// saveBeforeQueueStore is a person saving between the check of a confined
// caller's run, or retry, and its queueing.
type saveBeforeQueueStore struct {
	*repository.GORMExecutionStore
	before func()
}

func (store *saveBeforeQueueStore) save() {
	if before := store.before; before != nil {
		store.before = nil
		before()
	}
}

func (store *saveBeforeQueueStore) QueueManualRun(ctx context.Context, tenant repository.TenantScope, catalog workflow.Catalog, run repository.ManualRun) (execution.Record, error) {
	store.save()
	return store.GORMExecutionStore.QueueManualRun(ctx, tenant, catalog, run)
}

func (store *saveBeforeQueueStore) QueueRetry(ctx context.Context, tenant repository.TenantScope, original execution.Record, options repository.RetryOptions, catalog workflow.Catalog) (execution.Record, error) {
	store.save()
	return store.GORMExecutionStore.QueueRetry(ctx, tenant, original, options, catalog)
}

func TestARunExecutesOnlyTheRevisionThatWasChecked(t *testing.T) {
	store := &saveBeforeQueueStore{}
	server, keys := commandsAPI(t, node.AvailabilityRules{}, func(deps *api.Deps) {
		store.GORMExecutionStore = deps.Executions.(*repository.GORMExecutionStore)
		deps.Executions = store
	})
	owner := keys["owner"]
	agent := mintScopedKey(t, server, owner, "agent", map[string]any{"scopes": []string{"workflow:write", "workflow:run"}})
	id := server.createWorkflowAs(t, agent, "The agent's")
	path := "/api/v1/workflows/" + id
	edits := 0
	edit := func() {
		edits++
		server.callJSON(t, http.MethodPut, path, owner, workflowDraft(documentReferencing("Edited "+strconv.Itoa(edits), executeCommandNode())), http.StatusOK)
	}

	checked := activationStateOf(t, server, owner, id).latest
	store.before = edit
	run := server.callJSON(t, http.MethodPost, path+"/run", agent, nil, http.StatusAccepted)
	if run["workflowVersionId"] != checked {
		t.Errorf("the run executes %v, want the checked %s", run["workflowVersionId"], checked)
	}

	runID, _ := run["id"].(string)
	server.callJSON(t, http.MethodPost, "/api/v1/executions/"+runID+"/cancel", agent, nil, http.StatusAccepted)
	server.callJSON(t, http.MethodPut, path, agent, workflowDraft(documentReferencing("The agent's again")), http.StatusOK)
	checked = activationStateOf(t, server, owner, id).latest
	store.before = edit
	retry := server.callJSON(t, http.MethodPost, "/api/v1/executions/"+runID+"/retry", agent, map[string]any{"useCurrentRevision": true}, http.StatusCreated)
	if retry["workflowVersionId"] != checked {
		t.Errorf("the retry executes %v, want the checked %s", retry["workflowVersionId"], checked)
	}
	if edits != 2 {
		t.Errorf("%d edits came in between, want 2", edits)
	}
}

// The editor saves by itself while a person types. An agent that names the
// revision it tested never puts such a draft live, and its save never lands on
// top of one.
func TestAnActivationHeldToTheRevisionTheCallerLookedAt(t *testing.T) {
	server, keys := commandsAPI(t, node.AvailabilityRules{})
	owner := keys["owner"]
	agent := mintScopedKey(t, server, owner, "agent", map[string]any{"scopes": []string{"workflow:write", "workflow:activate"}})

	for who, key := range map[string]string{"an agent token": agent, "the owner": owner} {
		t.Run(who, func(t *testing.T) {
			id := server.createWorkflowAs(t, agent, "The agent's")
			path := "/api/v1/workflows/" + id
			activate := func(base string) (int, string) {
				request := httptest.NewRequest(http.MethodPost, path+"/activate", nil)
				request.Header.Set("Authorization", "Bearer "+key)
				request.Header.Set("If-Match", base)
				answer := httptest.NewRecorder()
				server.handler.ServeHTTP(answer, request)
				return answer.Code, answer.Body.String()
			}

			tested := activationStateOf(t, server, owner, id).latest
			if code, body := activate(tested); code != http.StatusOK {
				t.Fatalf("activate the latest = %d %s, want 200", code, body)
			}
			server.callJSON(t, http.MethodPut, path, owner, workflowDraft(documentReferencing("Half an edit")), http.StatusOK)
			draft := activationStateOf(t, server, owner, id).latest

			code, body := activate(tested)
			if code != http.StatusConflict || !strings.Contains(body, tested) || !strings.Contains(body, draft) {
				t.Errorf("activate after somebody saved = %d %s, want 409 naming both revisions", code, body)
			}
			if state := activationStateOf(t, server, owner, id); !state.active || state.pinned != tested {
				t.Errorf("after the conflict = %+v, want %s still live", state, tested)
			}
			if code, body := activate(draft); code != http.StatusOK {
				t.Errorf("activate the new latest = %d %s, want 200", code, body)
			}
		})
	}
}

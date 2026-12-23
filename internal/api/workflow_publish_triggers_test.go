package api_test

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/api"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
	"github.com/kilaslab/kilas-flow/internal/webhook"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// remoteRegistrations stands in for the service a trigger registers with: it
// remembers which triggers were told to deliver, and refuses the ones named.
type remoteRegistrations struct {
	registered []string
	refused    string
}

func (remote *remoteRegistrations) CheckExists(_ context.Context, trigger webhook.LifecycleContext) (bool, error) {
	return slices.Contains(remote.registered, trigger.Binding.NodeID), nil
}

func (remote *remoteRegistrations) Create(_ context.Context, trigger webhook.LifecycleContext) error {
	if trigger.Binding.NodeID == remote.refused {
		return errors.New("the bot token was rejected")
	}
	remote.registered = append(remote.registered, trigger.Binding.NodeID)
	return nil
}

func (remote *remoteRegistrations) Delete(_ context.Context, trigger webhook.LifecycleContext) error {
	remote.registered = slices.DeleteFunc(remote.registered, func(id string) bool { return id == trigger.Binding.NodeID })
	return nil
}

// publishedWorkflow is a workflow with two saved revisions, the older of which
// has a trigger the newer one lost.
type publishedWorkflow struct {
	server       *authenticatedAPI
	key          string
	path         string
	older, newer string
}

func workflowThatLostItsTrigger(t *testing.T, remote *remoteRegistrations) publishedWorkflow {
	t.Helper()
	server, keys := newAuthenticatedAPIWith(t, func(deps *api.Deps) {
		lifecycles := webhook.NewLifecycleRegistry()
		if err := lifecycles.Register(nodes.TelegramTriggerLifecycleID, remote); err != nil {
			t.Fatalf("Register() error = %v", err)
		}
		deps.TriggerCoordinator = webhook.NewCoordinator(lifecycles, deps.Workflows.(*repository.GORMWorkflowStore),
			safehttp.DefaultPolicy(), nil, "https://flows.example.test", nil)
	}, "acme")
	key := keys["acme"]
	credential := server.callJSON(t, http.MethodPost, "/api/v1/credentials", key, map[string]any{
		"name": "Bot", "type": nodes.TelegramCredentialType, "fields": map[string]any{"accessToken": "123:abc"},
	}, http.StatusCreated)

	withTrigger := validManualWorkflow("Goes back")
	withTrigger.Nodes = append(withTrigger.Nodes, workflow.Node{
		ID: "bot", Name: "Telegram Trigger", Type: nodes.TelegramTriggerNodeType, TypeVersion: workflow.V(1),
		Parameters:  map[string]any{"path": "bot", "updates": []any{"message"}},
		Credentials: map[string]string{nodes.TelegramCredentialType: credential["id"].(string)},
	})
	created := server.callJSON(t, http.MethodPost, "/api/v1/workflows", key, workflowDraft(withTrigger), http.StatusCreated)
	path := "/api/v1/workflows/" + created["id"].(string)
	older, _ := firstVersion(t, server, key, created["id"].(string))["id"].(string)
	server.callJSON(t, http.MethodPut, path, key, workflowDraft(validManualWorkflow("Goes back")), http.StatusOK)
	newer, _ := firstVersion(t, server, key, created["id"].(string))["id"].(string)
	if older == "" || newer == "" || older == newer {
		t.Fatalf("versions = %q and %q, want two revisions", older, newer)
	}
	return publishedWorkflow{server: server, key: key, path: path, older: older, newer: newer}
}

func (published publishedWorkflow) publish(t *testing.T, versionID string, wantStatus int) map[string]any {
	t.Helper()
	return published.server.callJSON(t, http.MethodPost, published.path+"/versions/"+versionID+"/publish", published.key, nil, wantStatus)
}

// running is the revision production traffic runs, or "" for none.
func (published publishedWorkflow) running(t *testing.T) string {
	t.Helper()
	stored := published.server.callJSON(t, http.MethodGet, published.path, published.key, nil, http.StatusOK)
	if active, _ := stored["active"].(bool); !active {
		return ""
	}
	version, _ := stored["activeVersion"].(map[string]any)
	id, _ := version["id"].(string)
	return id
}

// Going back to an older version brings back a trigger that the running one
// lost. Pinning it alone left the workflow active and its service unaware, so
// it looked like it was listening and never heard anything.
func TestPublishingAnOlderVersionRegistersItsTrigger(t *testing.T) {
	remote := &remoteRegistrations{}
	published := workflowThatLostItsTrigger(t, remote)
	published.server.callJSON(t, http.MethodPost, published.path+"/activate", published.key, nil, http.StatusOK)
	if len(remote.registered) != 0 {
		t.Fatalf("registered = %v before going back, want nothing", remote.registered)
	}

	published.publish(t, published.older, http.StatusOK)

	if !slices.Equal(remote.registered, []string{"bot"}) {
		t.Errorf("registered = %v, want the older version's trigger", remote.registered)
	}
	if got := published.running(t); got != published.older {
		t.Errorf("running version = %q, want the older one %q", got, published.older)
	}

	// Publishing it again finds the registration instead of making a second.
	published.publish(t, published.older, http.StatusOK)
	if !slices.Equal(remote.registered, []string{"bot"}) {
		t.Errorf("registered = %v after a second publish, want one registration", remote.registered)
	}
}

// A version whose trigger is refused must not take over, and must not take the
// workflow down with it either: customers keep the version they were using.
func TestAPublishWhoseTriggerIsRefusedKeepsTheRunningVersion(t *testing.T) {
	remote := &remoteRegistrations{refused: "bot"}
	published := workflowThatLostItsTrigger(t, remote)
	published.server.callJSON(t, http.MethodPost, published.path+"/activate", published.key, nil, http.StatusOK)

	problem := published.publish(t, published.older, http.StatusBadGateway)

	if detail, _ := problem["detail"].(string); !strings.Contains(detail, "the bot token was rejected") {
		t.Errorf("detail = %q, want the service's own reason", problem["detail"])
	}
	if got := published.running(t); got != published.newer {
		t.Errorf("running version = %q, want %q, which ran before", got, published.newer)
	}
	events := published.server.callArray(t, published.path+"/publish-events", published.key)
	last, _ := events[0].(map[string]any)
	if last["versionId"] != published.newer || last["reason"] == "" {
		t.Errorf("newest publish event = %#v, want the version put back and why", last)
	}
}

// With nothing running before it there is no version to go back to, so the
// workflow is left inactive, as a refused activation leaves it.
func TestAFirstPublishWhoseTriggerIsRefusedLeavesTheWorkflowInactive(t *testing.T) {
	remote := &remoteRegistrations{refused: "bot"}
	published := workflowThatLostItsTrigger(t, remote)

	published.publish(t, published.older, http.StatusBadGateway)

	if got := published.running(t); got != "" {
		t.Errorf("running version = %q, want the workflow inactive", got)
	}
}

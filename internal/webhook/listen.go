package webhook

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/metrics"
	"github.com/kilaslab/kilas-flow/internal/repository"
)

// A trigger of a workflow that is not active has no binding, so its address
// answers 404. While somebody builds the workflow and waits for a real request
// (repository.WebhookListen), the first one the trigger accepts is kept for them
// instead. It goes through the pipeline of every delivery, so a caller that the
// active trigger would refuse is refused here too, and it starts no run.

// Listens reports whether a trigger of this type can wait for one request while
// its workflow is not active. A form, a chat and an MCP server answer with a
// protocol of their own, which a single kept request says nothing about.
func (registry *Registry) Listens(nodeType string) bool {
	kind := registry.Lookup(nodeType)
	return kind.Page == nil && !kind.Chat && !kind.MCP
}

// listening returns the trigger that waits for a request on a route, one binding
// for each method it takes.
func (handler *Handler) listening(ctx context.Context, route string) ([]repository.WebhookBinding, error) {
	catcher, ok := handler.bindings.(repository.WebhookListenCatcher)
	if !ok {
		return nil, errNoBinding
	}
	bindings, err := catcher.ResolveListen(ctx, route)
	if err != nil {
		return nil, err
	}
	if len(bindings) == 0 || !handler.triggers.Listens(bindings[0].NodeType) {
		return nil, errNoBinding
	}
	return bindings, nil
}

// resolveListen is resolveBinding for a trigger that waits for one request.
func (handler *Handler) resolveListen(ctx context.Context, method, path string) (repository.WebhookBinding, map[string]any, error) {
	route, rest, _ := strings.Cut(path, "/")
	bindings, err := handler.listening(ctx, route)
	if err != nil {
		return repository.WebhookBinding{}, nil, err
	}
	for _, binding := range bindings {
		if binding.Method != method {
			continue
		}
		if strings.TrimSpace(rest) == "" {
			return binding, nil, nil
		}
		if params, matched := matchPathParams(binding.Path, strings.Split(rest, "/")); matched {
			return binding, params, nil
		}
	}
	return repository.WebhookBinding{}, nil, errNoBinding
}

// keepListened gives the request to whoever waits for it, and tells the sender.
func (handler *Handler) keepListened(w http.ResponseWriter, r *http.Request, binding repository.WebhookBinding, item []byte, files int) {
	catcher, ok := handler.bindings.(repository.WebhookListenCatcher)
	if !ok {
		nothingHere(w, r)
		return
	}
	// Withheld before it is stored: unlike a run's input, nothing reads it back
	// but the API, which would withhold the same.
	kept, err := catcher.KeepListened(r.Context(), binding, execution.Redact(json.RawMessage(item)), files)
	if err != nil {
		handler.count(binding.TenantID, metrics.WebhookRefused)
		handler.logger.Error("a test request could not be kept",
			"route", binding.Route, "workflow", binding.WorkflowID, "node", binding.NodeID, "error", err)
		if errors.Is(err, context.Canceled) {
			return
		}
		routingUnavailable(w, r)
		return
	}
	if !kept {
		// Another request was first, or the time ran out on the way here.
		handler.count(binding.TenantID, metrics.WebhookRefused)
		nothingHere(w, r)
		return
	}
	handler.count(binding.TenantID, metrics.WebhookAccepted)
	writeJSON(w, http.StatusOK, map[string]any{
		"message": "KilasFlow kept this request as a test. The workflow is not active, so nothing ran.", "test": true,
	})
}

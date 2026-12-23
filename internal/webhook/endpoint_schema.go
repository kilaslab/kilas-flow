package webhook

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/apischema"
	"github.com/kilaslab/kilas-flow/internal/metrics"
	"github.com/kilaslab/kilas-flow/internal/repository"
)

// checkEndpointRequest holds an API endpoint's request to the schemas its node
// declares. Query and path values are converted to the declared types in the
// delivery, so the workflow reads numbers and booleans where the schema says
// so. A request that does not match is answered 400 with every failing field,
// and nothing is queued. A schema that no longer compiles (activation refuses
// one, so only a hand-edited row gets here) closes the endpoint with 500
// rather than letting requests through unchecked.
func (handler *Handler) checkEndpointRequest(w http.ResponseWriter, binding repository.WebhookBinding, delivery *Delivery) bool {
	if binding.Endpoint == nil {
		return true
	}
	options, _ := binding.Parameters["options"].(map[string]any)
	if options == nil {
		return true
	}
	var failures []apischema.FieldError
	for _, part := range []struct {
		option, root string
		values       map[string]any
		body         bool
	}{
		{option: "paramsSchema", root: "params", values: delivery.Params},
		{option: "querySchema", root: "query", values: delivery.Query},
		{option: "bodySchema", root: "body", body: true},
	} {
		schema, ok, err := apischema.Cached(options[part.option])
		if err != nil {
			handler.logger.Error("an endpoint's request schema does not compile", "tenant", binding.TenantID,
				"workflow", binding.WorkflowID, "node", binding.NodeID, "option", part.option, "error", err)
			handler.count(binding.TenantID, metrics.WebhookRefused)
			problem(w, http.StatusInternalServerError, "This endpoint's request schema is not valid; the workflow's owner has to fix it.")
			return false
		}
		if !ok {
			continue
		}
		if !part.body {
			if part.values == nil {
				part.values = map[string]any{}
			}
			schema.Coerce(part.values)
			failures = append(failures, schema.Validate(part.root, part.values)...)
			continue
		}
		if len(delivery.RawBody) > 0 && isJSONBody(delivery.ContentType) && !json.Valid(delivery.RawBody) {
			failures = append(failures, apischema.FieldError{Location: part.root, Message: "is not valid JSON"})
			continue
		}
		isFile, _ := schema.Files()
		if isFormBody(delivery.ContentType) && !isFile {
			if fields, isObject := delivery.Body.(map[string]any); isObject {
				schema.Coerce(fields)
			}
		}
		failures = append(failures, schema.Validate(part.root, delivery.checkedBody(isFile))...)
	}
	if len(failures) == 0 {
		return true
	}
	if len(failures) > apischema.MaxErrors {
		failures = failures[:apischema.MaxErrors]
	}
	handler.count(binding.TenantID, metrics.WebhookRefused)
	w.Header().Set("Content-Type", "application/problem+json")
	w.WriteHeader(http.StatusBadRequest)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"title":  http.StatusText(http.StatusBadRequest),
		"status": http.StatusBadRequest,
		"detail": "The request does not match this endpoint's schema.",
		"code":   "invalid_request",
		"errors": failures,
	})
	return false
}

func isFormBody(contentType string) bool {
	media := strings.ToLower(mediaType(contentType))
	return media == "application/x-www-form-urlencoded" || media == "multipart/form-data"
}

func isJSONBody(contentType string) bool {
	media := strings.ToLower(mediaType(contentType))
	return media == "application/json" || strings.HasSuffix(media, "+json")
}

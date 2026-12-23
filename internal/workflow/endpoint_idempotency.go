package workflow

import "net/http"

// What an API Endpoint does with the Idempotency-Key header of a request:
// answers the same request sent again without running it again, insists on the
// header, or leaves it to the workflow.
const (
	EndpointIdempotencyAccept  = "accept"
	EndpointIdempotencyRequire = "require"
	EndpointIdempotencyIgnore  = "ignore"
)

// EndpointIdempotency is what an API Endpoint that answers method does with an
// Idempotency-Key: Accept unless its author chose. A GET is safe to repeat as it
// is, and what it reads may have changed since, so its header is ignored
// whatever the option says.
func EndpointIdempotency(method string, parameters map[string]any) string {
	switch method {
	case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
	default:
		return EndpointIdempotencyIgnore
	}
	options, _ := parameters["options"].(map[string]any)
	switch choice, _ := options["idempotencyKey"].(string); choice {
	case EndpointIdempotencyRequire, EndpointIdempotencyIgnore:
		return choice
	default:
		return EndpointIdempotencyAccept
	}
}

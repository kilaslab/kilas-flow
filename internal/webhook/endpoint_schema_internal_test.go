package webhook

import (
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/repository"
)

// A schema that no longer compiles (activation refuses one, so it can only be
// a row written some other way) closes the endpoint with 500 rather than
// letting requests through unchecked, and the answer does not echo it.
func TestAnEndpointWithABrokenSchemaRefusesRatherThanSkips(t *testing.T) {
	handler := &Handler{logger: slog.New(slog.DiscardHandler)}
	for _, option := range []string{"paramsSchema", "querySchema", "bodySchema"} {
		t.Run(option, func(t *testing.T) {
			binding := repository.WebhookBinding{
				TenantID: "acme", Endpoint: &repository.EndpointRoute{Version: "v1"},
				Parameters: map[string]any{"options": map[string]any{option: `{"type":"strin"}`}},
			}
			recorder := httptest.NewRecorder()
			delivery := Delivery{Body: map[string]any{}, Query: map[string]any{}, Params: map[string]any{}}
			if handler.checkEndpointRequest(recorder, binding, &delivery) {
				t.Fatal("a broken schema let the request through")
			}
			if recorder.Code != http.StatusInternalServerError || strings.Contains(recorder.Body.String(), "strin") {
				t.Fatalf("status = %d, body = %s; want 500 that does not echo the schema", recorder.Code, recorder.Body)
			}
		})
	}
	t.Run("a webhook that is not an endpoint is not checked", func(t *testing.T) {
		binding := repository.WebhookBinding{Parameters: map[string]any{"options": map[string]any{"bodySchema": `{"type":"strin"}`}}}
		if !handler.checkEndpointRequest(httptest.NewRecorder(), binding, &Delivery{}) {
			t.Fatal("a plain webhook binding was held to an endpoint schema")
		}
	})
}

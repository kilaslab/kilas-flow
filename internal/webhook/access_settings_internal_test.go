package webhook

import (
	"net/http/httptest"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/repository"
)

// A workflow that was active before activation refused such settings keeps its
// address closed: what cannot be read is not the same as what was never set.
func TestAnAccessSettingThatCannotBeReadClosesTheAddress(t *testing.T) {
	computed := map[string]any{"mode": "expression", "value": "{{ 'basicAuth' }}"}
	for name, test := range map[string]struct {
		parameters map[string]any
		open       bool
	}{
		"nothing set":                {nil, true},
		"none":                       {map[string]any{"authentication": "none", "options": map[string]any{"ipWhitelist": ""}}, true},
		"an authentication computed": {map[string]any{"authentication": computed}, false},
		"an allow-list computed":     {map[string]any{"options": map[string]any{"ipWhitelist": computed}}, false},
		"an allow-list as a list":    {map[string]any{"options": map[string]any{"ipWhitelist": []any{"203.0.113.9"}}}, false},
		"the options computed":       {map[string]any{"options": computed}, false},
	} {
		recorder := httptest.NewRecorder()
		open := (&Handler{}).admit(recorder, httptest.NewRequest("GET", "/webhook/x", nil), repository.WebhookBinding{Parameters: test.parameters})
		if open != test.open {
			t.Errorf("%s: open = %v, want %v (status %d)", name, open, test.open, recorder.Code)
		}
	}
}

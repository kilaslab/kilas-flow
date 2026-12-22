package webhook_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// A sender told 404 takes the address for gone, and many stop sending. A
// database that is away says nothing about the address, so the delivery is
// answered as one to send again.
func TestADeliveryIsToldToTryAgainWhileTheDatabaseIsAway(t *testing.T) {
	h := newHarness(t)
	active := h.activate(t, webhookDocument("Orders", map[string]any{
		"path": "orders", "httpMethod": http.MethodPost, "responseMode": "immediate",
	}))
	address := h.url(t, active)
	connection, err := h.db.DB.DB()
	if err != nil {
		t.Fatalf("DB() error = %v", err)
	}
	if err := connection.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}

	for name, request := range map[string]*http.Request{
		"a delivery":               httptest.NewRequest(http.MethodPost, address, strings.NewReader(`{}`)),
		"a preflight":              httptest.NewRequest(http.MethodOptions, address, nil),
		"an address nobody serves": httptest.NewRequest(http.MethodPost, "/webhook/0123456789abcdef", nil),
	} {
		recorder := httptest.NewRecorder()
		h.handler.ServeHTTP(recorder, request)
		// The last one too: were it 404, the answers would tell a caller
		// which addresses exist.
		if recorder.Code != http.StatusServiceUnavailable {
			t.Errorf("%s with the database away = %d, want 503 (%s)", name, recorder.Code, recorder.Body)
		}
		if recorder.Header().Get("Retry-After") == "" {
			t.Errorf("%s was not told when to try again", name)
		}
		if strings.Contains(recorder.Body.String(), "sql") {
			t.Errorf("%s was told what failed inside: %s", name, recorder.Body)
		}
	}
}

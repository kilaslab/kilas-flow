package api_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/repository"
)

func TestAnAccountWithABlankEmailIsRefusedOnItsField(t *testing.T) {
	server, keys := newAuthenticatedAPI(t, "acme", repository.OperatorTenantID)
	recorder := server.call(t, http.MethodPost, "/api/v1/tenants/acme/users", keys[repository.OperatorTenantID], map[string]any{
		"email": "    ", "name": "Ada", "password": "longenough",
	})
	if recorder.Code != http.StatusUnprocessableEntity || !strings.Contains(recorder.Body.String(), `"body.email"`) {
		t.Errorf("answer = %d %s, want 422 on the email", recorder.Code, recorder.Body)
	}
}

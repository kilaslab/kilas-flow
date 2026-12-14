package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/api"
	"github.com/kilaslab/kilas-flow/internal/api/handlers"
	"github.com/kilaslab/kilas-flow/internal/auth"
	"github.com/kilaslab/kilas-flow/internal/ratelimit"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/tenantlimits"
	"github.com/kilaslab/kilas-flow/internal/tenantsettings"
)

// limitsAPI is the authenticated API with the limits section registered the
// way the composition root registers it, beside rateLimit.
func limitsAPI(t *testing.T) (*authenticatedAPI, map[string]string) {
	t.Helper()
	registry := tenantsettings.NewRegistry()
	if err := ratelimit.RegisterSettings(registry); err != nil {
		t.Fatalf("ratelimit.RegisterSettings() error = %v", err)
	}
	if err := tenantlimits.RegisterSettings(registry); err != nil {
		t.Fatalf("tenantlimits.RegisterSettings() error = %v", err)
	}
	return newAuthenticatedAPIWith(t, func(deps *api.Deps) {
		deps.TenantSettings = tenantsettings.NewCache(registry, deps.AuthStore)
	}, "acme", "globex", repository.OperatorTenantID)
}

func limitsOf(t *testing.T, server *authenticatedAPI, operator, tenantID string) (string, int64) {
	t.Helper()
	read := settingsDecode(t, server.call(t, http.MethodGet, "/api/v1/tenants/"+tenantID, operator, nil).Body.Bytes())
	return string(read.Settings[tenantlimits.SettingsSection]), read.SettingsVersion
}

// signInAs creates an account in tenantID and returns its session cookie.
func signInAs(t *testing.T, server *authenticatedAPI, tenantID, email string) *http.Cookie {
	t.Helper()
	hash, err := auth.HashPassword("hunter2")
	if err != nil {
		t.Fatalf("HashPassword() error = %v", err)
	}
	if _, err := server.store.CreateUser(context.Background(), repository.TenantScope{ID: tenantID}, email, "Someone", hash); err != nil {
		t.Fatalf("CreateUser() error = %v", err)
	}
	recorder := server.call(t, http.MethodPost, "/api/v1/auth/login", "", map[string]any{"email": email, "password": "hunter2"})
	if recorder.Code != http.StatusOK || len(recorder.Result().Cookies()) != 1 {
		t.Fatalf("login as %s = %d (body: %s)", email, recorder.Code, recorder.Body)
	}
	return recorder.Result().Cookies()[0]
}

// A quota a tenant could raise is no quota. The limits section travels the one
// settings write path there is, PATCH /tenants/{id}, and nothing but the
// operator's key reaches it: not the tenant's own key, not a signed-in account
// of the tenant, not even an account signed in to the operator tenant, and not
// an embed session.
func TestOnlyTheOperatorSetsATenantsLimits(t *testing.T) {
	server, keys := limitsAPI(t)
	operator := keys[repository.OperatorTenantID]
	settingsPatch(t, server, operator, "acme", `{"settings":{"limits":{"maxConcurrentExecutions":2,"maxActiveWorkflows":3}}}`, http.StatusOK)
	before, version := limitsOf(t, server, operator, "acme")
	if before != `{"maxActiveWorkflows":3,"maxConcurrentExecutions":2}` || version != 1 {
		t.Fatalf("limits after the operator's patch = %s at version %d", before, version)
	}

	raise := json.RawMessage(`{"settings":{"limits":{"maxConcurrentExecutions":null,"maxActiveWorkflows":10000}}}`)
	// The tenant's own key, on its own tenant and on another.
	settingsPatch(t, server, keys["acme"], "acme", string(raise), http.StatusForbidden)
	settingsPatch(t, server, keys["globex"], "acme", string(raise), http.StatusForbidden)

	// A signed-in account, the tenant's and the operator tenant's.
	for _, cookie := range []*http.Cookie{
		signInAs(t, server, "acme", "owner@acme.example"),
		signInAs(t, server, repository.OperatorTenantID, "staff@operator.example"),
	} {
		request := httptest.NewRequest(http.MethodPatch, "/api/v1/tenants/acme", bytes.NewReader(raise))
		request.Header.Set("Content-Type", "application/json")
		request.AddCookie(cookie)
		recorder := httptest.NewRecorder()
		server.handler.ServeHTTP(recorder, request)
		if recorder.Code != http.StatusForbidden {
			t.Errorf("PATCH /tenants/acme with a session = %d, want 403 (body: %s)", recorder.Code, recorder.Body)
		}
	}

	// An embed session minted by the tenant.
	workflowID := server.createWorkflowAs(t, keys["acme"], "Embedded")
	token := mintEmbedSessionForActor(t, server, keys["acme"], workflowID, nil, "workflow:read")
	if recorder := server.call(t, http.MethodPatch, "/api/v1/tenants/acme", token, raise); recorder.Code != http.StatusForbidden {
		t.Errorf("PATCH /tenants/acme with an embed session = %d, want 403 (body: %s)", recorder.Code, recorder.Body)
	}

	after, afterVersion := limitsOf(t, server, operator, "acme")
	if after != before || afterVersion != version {
		t.Errorf("limits after refused patches = %s at version %d, want %s at %d", after, afterVersion, before, version)
	}
}

func TestTenantLimitsAreValidatedWithNamedCodes(t *testing.T) {
	server, keys := limitsAPI(t)
	operator := keys[repository.OperatorTenantID]

	cases := []struct {
		patch    string
		location string
		code     string
	}{
		{`{"settings":{"limits":{"maxActiveWorkflows":-1}}}`, "body.settings.limits.maxActiveWorkflows", tenantsettings.CodeInvalid},
		{`{"settings":{"limits":{"maxActiveWorkflows":100001}}}`, "body.settings.limits.maxActiveWorkflows", tenantsettings.CodeInvalid},
		{`{"settings":{"limits":{"maxConcurrentExecutions":10001}}}`, "body.settings.limits.maxConcurrentExecutions", tenantsettings.CodeInvalid},
		{`{"settings":{"limits":{"maxConcurrentExecutions":"two"}}}`, "body.settings.limits.maxConcurrentExecutions", tenantsettings.CodeInvalid},
		{`{"settings":{"limits":{"maxConcurrentExecutions":1.5}}}`, "body.settings.limits.maxConcurrentExecutions", tenantsettings.CodeInvalid},
		{`{"settings":{"limits":{"maxDatastores":100001}}}`, "body.settings.limits.maxDatastores", tenantsettings.CodeInvalid},
		{`{"settings":{"limits":{"maxRowsPerDatastore":-1}}}`, "body.settings.limits.maxRowsPerDatastore", tenantsettings.CodeInvalid},
		{`{"settings":{"limits":{"maxWebhooks":1}}}`, "body.settings.limits.maxWebhooks", tenantsettings.CodeUnknownKey},
	}
	for _, tc := range cases {
		raw := settingsPatch(t, server, operator, "acme", tc.patch, http.StatusUnprocessableEntity)
		var problem struct {
			Errors []struct {
				Location string `json:"location"`
				Value    struct {
					Code string `json:"code"`
				} `json:"value"`
			} `json:"errors"`
		}
		if err := json.Unmarshal(raw, &problem); err != nil {
			t.Fatalf("decode problem: %v (body: %s)", err, raw)
		}
		if len(problem.Errors) != 1 || problem.Errors[0].Location != tc.location || problem.Errors[0].Value.Code != tc.code {
			t.Errorf("PATCH %s problem = %s, want %s at %s", tc.patch, raw, tc.code, tc.location)
		}
	}
	if limits, version := limitsOf(t, server, operator, "acme"); limits != "" || version != 0 {
		t.Errorf("after refused patches limits = %q at version %d, want nothing written", limits, version)
	}

	// Zero is accepted and means no limit; the ceilings themselves are accepted.
	settingsPatch(t, server, operator, "acme", `{"settings":{"limits":{"maxActiveWorkflows":0,"maxConcurrentExecutions":10000}}}`, http.StatusOK)
	if limits, _ := limitsOf(t, server, operator, "acme"); limits != `{"maxActiveWorkflows":0,"maxConcurrentExecutions":10000}` {
		t.Errorf("limits = %s", limits)
	}
}

type quotaProblem struct {
	Status int    `json:"status"`
	Detail string `json:"detail"`
	Errors []struct {
		Value struct {
			Code   string `json:"code"`
			Limit  int    `json:"limit"`
			Active int64  `json:"active"`
		} `json:"value"`
	} `json:"errors"`
}

func activate(t *testing.T, server *authenticatedAPI, key, workflowID string, want int) *httptest.ResponseRecorder {
	t.Helper()
	recorder := server.call(t, http.MethodPost, "/api/v1/workflows/"+workflowID+"/activate", key, nil)
	if recorder.Code != want {
		t.Fatalf("activate %s = %d, want %d (body: %s)", workflowID, recorder.Code, want, recorder.Body)
	}
	return recorder
}

func expectQuotaRefusal(t *testing.T, recorder *httptest.ResponseRecorder, limit int, active int64) {
	t.Helper()
	var problem quotaProblem
	if err := json.Unmarshal(recorder.Body.Bytes(), &problem); err != nil {
		t.Fatalf("decode problem: %v (body: %s)", err, recorder.Body)
	}
	if problem.Status != http.StatusConflict || len(problem.Errors) != 1 {
		t.Fatalf("problem = %s, want one 409 error", recorder.Body)
	}
	value := problem.Errors[0].Value
	if value.Code != handlers.ActiveWorkflowLimitCode || value.Limit != limit || value.Active != active {
		t.Errorf("refusal value = %+v, want %s with limit %d and %d active", value, handlers.ActiveWorkflowLimitCode, limit, active)
	}
}

func isActive(t *testing.T, server *authenticatedAPI, key, workflowID string) bool {
	t.Helper()
	read := server.callJSON(t, http.MethodGet, "/api/v1/workflows/"+workflowID, key, nil, http.StatusOK)
	active, _ := read["active"].(bool)
	return active
}

// maxActiveWorkflows refuses the activation that would pass it with a named
// code, counts only the tenant's own workflows that are active now, lets a
// deactivation through at any count, and lowered below the count deactivates
// nothing: it only refuses the next activation.
func TestActivationPastMaxActiveWorkflowsIsRefusedWithANamedCode(t *testing.T) {
	server, keys := limitsAPI(t)
	operator, acme := keys[repository.OperatorTenantID], keys["acme"]
	first := server.createWorkflowAs(t, acme, "First")
	second := server.createWorkflowAs(t, acme, "Second")
	third := server.createWorkflowAs(t, acme, "Third")

	settingsPatch(t, server, operator, "acme", `{"settings":{"limits":{"maxActiveWorkflows":1}}}`, http.StatusOK)
	activate(t, server, acme, first, http.StatusOK)
	expectQuotaRefusal(t, activate(t, server, acme, second, http.StatusConflict), 1, 1)
	if isActive(t, server, acme, second) {
		t.Fatal("a refused activation left the workflow active")
	}
	// Republishing a workflow that is already active changes no count.
	activate(t, server, acme, first, http.StatusOK)
	// Another tenant's activations are its own.
	other := server.createWorkflowAs(t, keys["globex"], "Globex")
	activate(t, server, keys["globex"], other, http.StatusOK)

	// Deactivating frees the slot.
	server.callJSON(t, http.MethodPost, "/api/v1/workflows/"+first+"/deactivate", acme, nil, http.StatusOK)
	activate(t, server, acme, second, http.StatusOK)

	// Two active, then the limit lowered to one: both stay active.
	settingsPatch(t, server, operator, "acme", `{"settings":{"limits":{"maxActiveWorkflows":2}}}`, http.StatusOK)
	activate(t, server, acme, first, http.StatusOK)
	settingsPatch(t, server, operator, "acme", `{"settings":{"limits":{"maxActiveWorkflows":1}}}`, http.StatusOK)
	if !isActive(t, server, acme, first) || !isActive(t, server, acme, second) {
		t.Fatal("lowering the limit deactivated a workflow")
	}
	expectQuotaRefusal(t, activate(t, server, acme, third, http.StatusConflict), 1, 2)
	// Deactivation is always allowed, over the limit included.
	server.callJSON(t, http.MethodPost, "/api/v1/workflows/"+second+"/deactivate", acme, nil, http.StatusOK)
	expectQuotaRefusal(t, activate(t, server, acme, third, http.StatusConflict), 1, 1)
	server.callJSON(t, http.MethodPost, "/api/v1/workflows/"+first+"/deactivate", acme, nil, http.StatusOK)
	activate(t, server, acme, third, http.StatusOK)

	// Publishing a named revision of an inactive workflow is an activation too.
	versions := server.callJSON(t, http.MethodGet, "/api/v1/workflows/"+first, acme, nil, http.StatusOK)
	latest, _ := versions["latestVersion"].(map[string]any)
	versionID, _ := latest["id"].(string)
	if versionID == "" {
		t.Fatalf("no latest version id in %#v", versions)
	}
	published := server.call(t, http.MethodPost, "/api/v1/workflows/"+first+"/versions/"+versionID+"/publish", acme, map[string]any{})
	if published.Code != http.StatusConflict {
		t.Fatalf("publish past the limit = %d, want 409 (body: %s)", published.Code, published.Body)
	}
	expectQuotaRefusal(t, published, 1, 1)

	// Removing the limit, or setting it to 0, lifts it.
	settingsPatch(t, server, operator, "acme", `{"settings":{"limits":{"maxActiveWorkflows":0}}}`, http.StatusOK)
	activate(t, server, acme, first, http.StatusOK)
	activate(t, server, acme, second, http.StatusOK)
}

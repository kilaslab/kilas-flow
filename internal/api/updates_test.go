package api

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/api/handlers"
	"github.com/kilaslab/kilas-flow/internal/auth"
	"github.com/kilaslab/kilas-flow/internal/config"
	"github.com/kilaslab/kilas-flow/internal/embed"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/updates"
)

type knownUpdates struct {
	state updates.State
	err   error
	asked int
}

func (known *knownUpdates) State() updates.State { return known.state }

func (known *knownUpdates) Check(context.Context) (updates.State, error) {
	known.asked++
	return known.state, known.err
}

// Only whoever runs the server learns which faults it has.
func TestUpdatesAreForWhoeverRunsTheServer(t *testing.T) {
	known := &knownUpdates{state: updates.State{Current: "v0.1.0", Release: true, Checked: time.Now(), Newest: "v0.2.0", Newer: true,
		Faults: []updates.Fault{{ID: "GHSA-1", Severity: "high", Summary: "A fault", FixedIn: "0.2.0", URL: updates.Site}}}}
	server := NewServer(Deps{Config: config.Default(), Logger: slog.New(slog.DiscardHandler), Updates: known, Home: "home", Tenants: handlers.NewPrincipalTenants("")})
	ask := func(method, path string, principal *auth.Principal) *httptest.ResponseRecorder {
		request := httptest.NewRequest(method, APIPrefix+path, nil)
		if principal != nil {
			request = request.WithContext(auth.WithAdmitted(request.Context(), *principal))
		}
		answer := httptest.NewRecorder()
		server.router.ServeHTTP(answer, request)
		return answer
	}
	for name, one := range map[string]struct {
		principal auth.Principal
		status    int
	}{
		"its own people":  {auth.Principal{TenantID: "home", UserID: "u", Kind: auth.KindSession}, http.StatusOK},
		"its own key":     {auth.Principal{TenantID: "home", KeyID: "k", Kind: auth.KindAPIKey}, http.StatusOK},
		"the operator":    {auth.Principal{TenantID: repository.OperatorTenantID, KeyID: "k", Kind: auth.KindAPIKey}, http.StatusOK},
		"a customer":      {auth.Principal{TenantID: "customer", UserID: "u", Kind: auth.KindSession}, http.StatusForbidden},
		"a customer, key": {auth.Principal{TenantID: "customer", KeyID: "k", Kind: auth.KindAPIKey}, http.StatusForbidden},
		"a scoped key":    {auth.Principal{TenantID: "home", KeyID: "k", Kind: auth.KindAPIKey, Scopes: []embed.Scope{embed.ScopeRead}}, http.StatusForbidden},
	} {
		if answer := ask(http.MethodGet, "/updates", &one.principal); answer.Code != one.status {
			t.Errorf("%s: GET /updates = %d %s, want %d", name, answer.Code, answer.Body, one.status)
		}
		if known.asked != 0 {
			t.Fatalf("%s: reading asked GitHub", name)
		}
		answer := ask(http.MethodPost, "/updates/check", &one.principal)
		if answer.Code != one.status || (known.asked == 1) != (one.status == http.StatusOK) {
			t.Errorf("%s: POST /updates/check = %d, asked %d times", name, answer.Code, known.asked)
		}
		known.asked = 0
	}
	var body struct {
		Version, Newest string
		Newer           bool
		Faults          []struct{ ID, FixedIn string }
	}
	home := auth.Principal{TenantID: "home", UserID: "u", Kind: auth.KindSession}
	if err := json.Unmarshal(ask(http.MethodGet, "/updates", &home).Body.Bytes(), &body); err != nil || body.Version != "v0.1.0" || !body.Newer || len(body.Faults) != 1 || body.Faults[0].FixedIn != "0.2.0" {
		t.Errorf("the body is %+v, %v", body, err)
	}
	known.err = updates.ErrUnanswered
	if answer := ask(http.MethodPost, "/updates/check", &home); answer.Code != http.StatusBadGateway {
		t.Errorf("without an answer from GitHub: %d", answer.Code)
	}
}

package handlers

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/auth"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/repository"
)

type fakeUsageStore struct {
	tenant repository.TenantScope
	query  repository.UsageQuery
	usage  repository.Usage
}

func (store *fakeUsageStore) Usage(_ context.Context, tenant repository.TenantScope, query repository.UsageQuery) (repository.Usage, error) {
	store.tenant, store.query = tenant, query
	return store.usage, nil
}

func newTestUsage(store repository.UsageRepository) *Usage {
	handler := NewUsage(store, nil)
	handler.now = func() time.Time { return time.Date(2026, 12, 14, 22, 0, 0, 0, time.UTC) }
	return handler
}

// With no range the read covers the current UTC month up to today, and the
// totals add every row, by status and by model.
func TestUsageDefaultsToTheMonthSoFarAndSumsTheTotals(t *testing.T) {
	store := &fakeUsageStore{usage: repository.Usage{
		Executions: []repository.UsageRow{
			{Period: "2026-12-14", Trigger: execution.TriggerManual, Status: execution.StatusSucceeded, Executions: 3, DurationMs: 300, NodeRuns: 9},
			{Period: "2026-12-14", Trigger: execution.TriggerWebhook, Status: execution.StatusFailed, Executions: 1, DurationMs: 50, NodeRuns: 2},
			{Period: "2026-12-14", Trigger: execution.TriggerManual, Status: execution.StatusCancelled, Executions: 2},
		},
		Models: []repository.UsageModelRow{
			{Period: "2026-12-14", Model: "gpt-test", Calls: 4, PromptTokens: 100, CompletionTokens: 20, TotalTokens: 120},
			{Period: "2026-12-14", Model: "local", Calls: 1},
		},
	}}
	ctx := auth.WithPrincipal(context.Background(), auth.Principal{TenantID: "acme", KeyID: "key_1", Kind: auth.KindAPIKey})
	out, err := newTestUsage(store).Get(ctx, &getUsageInput{})
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	if store.query.From != "2026-12-01" || store.query.To != "2026-12-14" || store.query.Granularity != repository.UsageByDay {
		t.Errorf("query = %+v, want 2026-12-01..2026-12-14 by day", store.query)
	}
	if out.Body.From != "2026-12-01" || out.Body.To != "2026-12-14" || out.Body.Granularity != "day" {
		t.Errorf("range = %s..%s by %s", out.Body.From, out.Body.To, out.Body.Granularity)
	}
	want := UsageTotals{
		Executions: 6, Succeeded: 3, Failed: 1, Cancelled: 2, DurationMs: 350, NodeRuns: 11,
		ModelCalls: 5, PromptTokens: 100, CompletionTokens: 20, TotalTokens: 120,
	}
	if out.Body.Totals != want {
		t.Errorf("totals = %+v, want %+v", out.Body.Totals, want)
	}
	if len(out.Body.Executions) != 3 || len(out.Body.Models) != 2 {
		t.Errorf("rows = %d executions, %d models, want 3 and 2", len(out.Body.Executions), len(out.Body.Models))
	}
}

// A range that is not a date, backwards or longer than the cap is refused
// with 422 before the store is read.
func TestUsageRefusesABadRange(t *testing.T) {
	for _, window := range []UsageRange{
		{From: "14-12-2026"},
		{To: "yesterday"},
		{From: "2026-12-10", To: "2026-12-01"},
		{From: "2025-01-01", To: "2026-12-14"},
	} {
		store := &fakeUsageStore{}
		_, err := newTestUsage(store).Get(context.Background(), &getUsageInput{UsageRange: window})
		if err == nil {
			t.Errorf("Get(%+v) succeeded, want 422", window)
			continue
		}
		if status := statusOf(t, err); status != http.StatusUnprocessableEntity {
			t.Errorf("Get(%+v) status = %d, want 422", window, status)
		}
		if store.query.From != "" {
			t.Errorf("Get(%+v) read the store", window)
		}
	}
}

// Another tenant's usage is the operator's to read, and nobody else's.
func TestTenantUsageIsReservedForTheOperator(t *testing.T) {
	store := &fakeUsageStore{}
	customer := auth.WithPrincipal(context.Background(), auth.Principal{TenantID: "acme", KeyID: "key_1", Kind: auth.KindAPIKey})
	if _, err := newTestUsage(store).GetTenant(customer, &getTenantUsageInput{ID: "globex"}); err == nil || statusOf(t, err) != http.StatusForbidden {
		t.Fatalf("GetTenant(customer) error = %v, want 403", err)
	}
	out, err := newTestUsage(store).GetTenant(adminOperatorContext(), &getTenantUsageInput{
		ID: "globex", UsageRange: UsageRange{From: "2026-01-01", To: "2026-12-14", Granularity: "month"},
	})
	if err != nil {
		t.Fatalf("GetTenant(operator) error = %v", err)
	}
	if store.tenant.ID != "globex" || store.query.Granularity != repository.UsageByMonth {
		t.Errorf("read %q by %q, want globex by month", store.tenant.ID, store.query.Granularity)
	}
	if out.Body.Executions == nil || out.Body.Models == nil {
		t.Error("an empty ledger answered null lists, want empty arrays")
	}
}

func TestUsageWithoutAStoreIsUnavailable(t *testing.T) {
	_, err := NewUsage(nil, nil).Get(context.Background(), &getUsageInput{})
	if err == nil || statusOf(t, err) != http.StatusServiceUnavailable {
		t.Fatalf("Get() error = %v, want 503", err)
	}
}

type knownTenants map[string]bool

func (tenants knownTenants) GetTenant(_ context.Context, id string) (repository.Tenant, error) {
	if !tenants[id] {
		return repository.Tenant{}, repository.ErrNotFound
	}
	return repository.Tenant{ID: id}, nil
}

// Zeros for a tenant that does not exist would read as a customer who used nothing. Who
// is not the operator is told nothing about which tenants there are.
func TestUsageOfAnUnknownTenantIsNotFound(t *testing.T) {
	store := &fakeUsageStore{}
	handler := newTestUsage(store).WithTenants(knownTenants{"acme": true})
	if _, err := handler.GetTenant(adminOperatorContext(), &getTenantUsageInput{ID: "acme"}); err != nil {
		t.Fatalf("GetTenant(acme) error = %v", err)
	}
	store.tenant = repository.TenantScope{}
	if _, err := handler.GetTenant(adminOperatorContext(), &getTenantUsageInput{ID: "amce"}); err == nil || statusOf(t, err) != http.StatusNotFound {
		t.Errorf("GetTenant(amce) error = %v, want 404", err)
	}
	if store.tenant.ID != "" {
		t.Errorf("read the ledger of %q", store.tenant.ID)
	}
	customer := auth.WithPrincipal(context.Background(), auth.Principal{TenantID: "acme", KeyID: "key_1", Kind: auth.KindAPIKey})
	if _, err := handler.GetTenant(customer, &getTenantUsageInput{ID: "amce"}); err == nil || statusOf(t, err) != http.StatusForbidden {
		t.Errorf("a customer's read of an unknown tenant: %v, want 403", err)
	}
}

package repository_test

import (
	"context"
	"sort"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/database"
	"github.com/kilaslab/kilas-flow/internal/repository"
)

// filteredIDs lists a tenant's workflows under a filter, sorted by id.
func filteredIDs(t *testing.T, store *repository.GORMWorkflowStore, tenant repository.TenantScope, filter repository.WorkflowFilter) string {
	t.Helper()
	page, err := store.ListSummaries(context.Background(), tenant, filter)
	if err != nil {
		t.Fatalf("ListSummaries(%+v) error = %v", filter, err)
	}
	ids := make([]string, 0, len(page.Workflows))
	for _, summary := range page.Workflows {
		ids = append(ids, summary.ID)
	}
	sort.Strings(ids)
	return strings.Join(ids, ",")
}

// The KilasFlow node lists workflows by whether they are active, by a part of
// their name, and by several tags at once, n8n's three workflow filters. Each
// narrows inside the tenant and they combine as an AND.
func TestTheWorkflowListFiltersByActiveNameAndEveryTag(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		ctx := context.Background()
		tenant := repository.TenantScope{ID: "drv-list-filters"}
		other := repository.TenantScope{ID: "drv-list-filters-other"}
		store := repository.NewWorkflowStore(db.DB)
		for _, document := range []struct {
			tenant repository.TenantScope
			id     string
			name   string
			tags   []string
		}{
			{tenant, "wf_lf_a", "Nightly Billing sync", []string{"billing", "prod"}},
			{tenant, "wf_lf_b", "billing export", []string{"billing"}},
			{tenant, "wf_lf_c", "Support triage", []string{"Prod"}},
			{tenant, "wf_lf_d", "100%_done report", nil},
			{other, "wf_lf_x", "Billing elsewhere", []string{"billing", "prod"}},
		} {
			if _, err := store.SaveDraft(ctx, document.tenant, taggedDocument(document.id, document.name, document.tags...)); err != nil {
				t.Fatalf("SaveDraft(%s) error = %v", document.id, err)
			}
		}
		catalogue := usageCatalogue(t)
		for _, id := range []string{"wf_lf_a", "wf_lf_c"} {
			if _, err := store.Activate(ctx, tenant, id, catalogue); err != nil {
				t.Fatalf("Activate(%s) error = %v", id, err)
			}
		}
		if _, err := store.Activate(ctx, other, "wf_lf_x", catalogue); err != nil {
			t.Fatalf("Activate(other) error = %v", err)
		}
		active, inactive := true, false

		cases := []struct {
			name   string
			filter repository.WorkflowFilter
			want   string
		}{
			{"no filter", repository.WorkflowFilter{}, "wf_lf_a,wf_lf_b,wf_lf_c,wf_lf_d"},
			{"active", repository.WorkflowFilter{Active: &active}, "wf_lf_a,wf_lf_c"},
			{"inactive", repository.WorkflowFilter{Active: &inactive}, "wf_lf_b,wf_lf_d"},
			{"name ignores case", repository.WorkflowFilter{Name: " BILLING "}, "wf_lf_a,wf_lf_b"},
			{"name wildcards are literal", repository.WorkflowFilter{Name: "%_"}, "wf_lf_d"},
			{"underscore alone is literal", repository.WorkflowFilter{Name: "_"}, "wf_lf_d"},
			{"every tag", repository.WorkflowFilter{Tags: []string{"billing", "PROD"}}, "wf_lf_a"},
			{"one tag of several", repository.WorkflowFilter{Tags: []string{"prod"}}, "wf_lf_a,wf_lf_c"},
			{"blank tags ignored", repository.WorkflowFilter{Tags: []string{" ", ""}}, "wf_lf_a,wf_lf_b,wf_lf_c,wf_lf_d"},
			{"combined", repository.WorkflowFilter{Active: &active, Name: "sync", Tags: []string{"billing"}}, "wf_lf_a"},
			{"combined, none", repository.WorkflowFilter{Active: &inactive, Tags: []string{"prod"}}, ""},
		}
		for _, tc := range cases {
			if got := filteredIDs(t, store, tenant, tc.filter); got != tc.want {
				t.Errorf("%s: listed %q, want %q", tc.name, got, tc.want)
			}
		}
	})
}

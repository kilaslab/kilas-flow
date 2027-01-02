package repository

import (
	"testing"

	"gorm.io/gorm/schema"

	"github.com/kilaslab/kilas-flow/internal/ratelimit"
)

// Every model names its table through the namer so database.table_prefix
// applies. NamingStrategy.TableName runs toDBName and inflection.Plural over
// its argument, so a base name that does not round-trip — workflow_versions,
// webhook_bindings and execution_node_runs in particular — would silently
// query the wrong table under a prefix. Proven per model rather than read off
// the inflection rules.
func TestTableNamesSurviveTheNamerRoundTrip(t *testing.T) {
	t.Parallel()

	models := map[string]func(schema.Namer) string{
		"tenants":                 tenantModel{}.TableName,
		"users":                   userModel{}.TableName,
		"api_keys":                apiKeyModel{}.TableName,
		"workflows":               workflowModel{}.TableName,
		"workflow_versions":       workflowVersionModel{}.TableName,
		"workflow_publish_events": workflowPublishEventModel{}.TableName,
		"executions":              executionModel{}.TableName,
		"execution_node_runs":     executionNodeRunModel{}.TableName,
		"execution_waits":         executionWaitModel{}.TableName,
		"credentials":             credentialModel{}.TableName,
		"credential_events":       credentialEventModel{}.TableName,
		"secret_bindings":         secretBindingModel{}.TableName,
		"webhook_bindings":        webhookBindingModel{}.TableName,
		"webhook_routes":          webhookRouteModel{}.TableName,
		"webhook_deliveries":      webhookDeliveryModel{}.TableName,
		"webhook_listens":         webhookListenModel{}.TableName,
		"endpoint_handles":        endpointHandleModel{}.TableName,
		"endpoint_hosts":          endpointHostModel{}.TableName,
		"endpoint_keys":           endpointKeyModel{}.TableName,
		"schedules":               scheduleModel{}.TableName,
		"idempotency_keys":        idempotencyKeyModel{}.TableName,
		"endpoint_answers":        endpointAnswerModel{}.TableName,
		"oauth_clients":           oauthClientModel{}.TableName,
		"oauth_requests":          oauthRequestModel{}.TableName,
		"oauth_grants":            oauthGrantModel{}.TableName,
		"oauth_tokens":            oauthTokenModel{}.TableName,
	}

	if len(models) != len(Models()) {
		t.Fatalf("%d table functions cover %d models: a model without one bypasses the prefix", len(models), len(Models()))
	}

	for base, table := range models {
		t.Run(base, func(t *testing.T) {
			t.Parallel()
			if got := table(schema.NamingStrategy{}); got != base {
				t.Errorf("empty prefix: TableName = %q, want %q", got, base)
			}
			if got := table(schema.NamingStrategy{TablePrefix: "kflow_"}); got != "kflow_"+base {
				t.Errorf("kflow_ prefix: TableName = %q, want %q", got, "kflow_"+base)
			}
		})
	}
}

func TestPollCursorsTableNameSurvivesTheNamerRoundTrip(t *testing.T) {
	t.Parallel()

	if got := (pollCursorModel{}).TableName(schema.NamingStrategy{}); got != "poll_cursors" {
		t.Fatalf("empty prefix: TableName = %q, want poll_cursors", got)
	}
	if got := (pollCursorModel{}).TableName(schema.NamingStrategy{TablePrefix: "kflow_"}); got != "kflow_poll_cursors" {
		t.Fatalf("kflow_ prefix: TableName = %q, want kflow_poll_cursors", got)
	}
}

func TestWorkflowStaticDataTableNameSurvivesTheNamerRoundTrip(t *testing.T) {
	t.Parallel()

	if got := (workflowStaticDataModel{}).TableName(schema.NamingStrategy{}); got != "workflow_static_data" {
		t.Fatalf("empty prefix: TableName = %q, want workflow_static_data", got)
	}
	if got := (workflowStaticDataModel{}).TableName(schema.NamingStrategy{TablePrefix: "kflow_"}); got != "kflow_workflow_static_data" {
		t.Fatalf("kflow_ prefix: TableName = %q, want kflow_workflow_static_data", got)
	}
}

func TestWorkflowTagsTableNameSurvivesTheNamerRoundTrip(t *testing.T) {
	t.Parallel()

	if got := (workflowTagModel{}).TableName(schema.NamingStrategy{}); got != "workflow_tags" {
		t.Fatalf("empty prefix: TableName = %q, want workflow_tags", got)
	}
	if got := (workflowTagModel{}).TableName(schema.NamingStrategy{TablePrefix: "kflow_"}); got != "kflow_workflow_tags" {
		t.Fatalf("kflow_ prefix: TableName = %q, want kflow_workflow_tags", got)
	}
}

func TestWorkflowMetadataTableNameSurvivesTheNamerRoundTrip(t *testing.T) {
	t.Parallel()

	if got := (workflowMetadataModel{}).TableName(schema.NamingStrategy{}); got != "workflow_metadata" {
		t.Fatalf("empty prefix: TableName = %q, want workflow_metadata", got)
	}
	if got := (workflowMetadataModel{}).TableName(schema.NamingStrategy{TablePrefix: "kflow_"}); got != "kflow_workflow_metadata" {
		t.Fatalf("kflow_ prefix: TableName = %q, want kflow_workflow_metadata", got)
	}
}

func TestExecutionPlansTableNameSurvivesTheNamerRoundTrip(t *testing.T) {
	t.Parallel()

	if got := (executionPlanModel{}).TableName(schema.NamingStrategy{}); got != "execution_plans" {
		t.Fatalf("empty prefix: TableName = %q, want execution_plans", got)
	}
	if got := (executionPlanModel{}).TableName(schema.NamingStrategy{TablePrefix: "kflow_"}); got != "kflow_execution_plans" {
		t.Fatalf("kflow_ prefix: TableName = %q, want kflow_execution_plans", got)
	}
}

func TestHostEventSubscriptionsTableNameSurvivesTheNamerRoundTrip(t *testing.T) {
	t.Parallel()

	if got := (hostEventSubscriptionModel{}).TableName(schema.NamingStrategy{}); got != "host_event_subscriptions" {
		t.Fatalf("empty prefix: TableName = %q, want host_event_subscriptions", got)
	}
	if got := (hostEventSubscriptionModel{}).TableName(schema.NamingStrategy{TablePrefix: "kflow_"}); got != "kflow_host_event_subscriptions" {
		t.Fatalf("kflow_ prefix: TableName = %q, want kflow_host_event_subscriptions", got)
	}
}

func TestToolBindingsTableNameSurvivesTheNamerRoundTrip(t *testing.T) {
	t.Parallel()

	if got := (toolBindingModel{}).TableName(schema.NamingStrategy{}); got != "tool_bindings" {
		t.Fatalf("empty prefix: TableName = %q, want tool_bindings", got)
	}
	if got := (toolBindingModel{}).TableName(schema.NamingStrategy{TablePrefix: "kflow_"}); got != "kflow_tool_bindings" {
		t.Fatalf("kflow_ prefix: TableName = %q, want kflow_tool_bindings", got)
	}
}

func TestHostEventDeliveriesTableNameSurvivesTheNamerRoundTrip(t *testing.T) {
	t.Parallel()

	if got := (hostEventDeliveryModel{}).TableName(schema.NamingStrategy{}); got != "host_event_deliveries" {
		t.Fatalf("empty prefix: TableName = %q, want host_event_deliveries", got)
	}
	if got := (hostEventDeliveryModel{}).TableName(schema.NamingStrategy{TablePrefix: "kflow_"}); got != "kflow_host_event_deliveries" {
		t.Fatalf("kflow_ prefix: TableName = %q, want kflow_host_event_deliveries", got)
	}
}

func TestRateLimitBucketsTableNameSurvivesTheNamerRoundTrip(t *testing.T) {
	t.Parallel()

	if got := (ratelimit.BucketModel{}).TableName(schema.NamingStrategy{}); got != "rate_limit_buckets" {
		t.Fatalf("empty prefix: TableName = %q, want rate_limit_buckets", got)
	}
	if got := (ratelimit.BucketModel{}).TableName(schema.NamingStrategy{TablePrefix: "kflow_"}); got != "kflow_rate_limit_buckets" {
		t.Fatalf("kflow_ prefix: TableName = %q, want kflow_rate_limit_buckets", got)
	}
}

func TestOutboundEventsTableNameSurvivesTheNamerRoundTrip(t *testing.T) {
	t.Parallel()

	if got := (outboundEventModel{}).TableName(schema.NamingStrategy{}); got != "outbound_events" {
		t.Fatalf("empty prefix: TableName = %q, want outbound_events", got)
	}
	if got := (outboundEventModel{}).TableName(schema.NamingStrategy{TablePrefix: "kflow_"}); got != "kflow_outbound_events" {
		t.Fatalf("kflow_ prefix: TableName = %q, want kflow_outbound_events", got)
	}
}

// The usage ledger's names are plural on purpose: the namer pluralizes what
// it is given, so a table called usage_daily would be looked up as
// usage_dailies and every metered execution would fail to settle.
func TestUsageTableNamesSurviveTheNamerRoundTrip(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		model interface{ TableName(schema.Namer) string }
		want  string
	}{
		{usageDayModel{}, "usage_days"},
		{usageDayShareModel{}, "usage_day_shares"},
		{usageModelDayModel{}, "usage_model_days"},
	} {
		if got := tc.model.TableName(schema.NamingStrategy{}); got != tc.want {
			t.Fatalf("empty prefix: TableName = %q, want %s", got, tc.want)
		}
		if got := tc.model.TableName(schema.NamingStrategy{TablePrefix: "kflow_"}); got != "kflow_"+tc.want {
			t.Fatalf("kflow_ prefix: TableName = %q, want kflow_%s", got, tc.want)
		}
	}
}

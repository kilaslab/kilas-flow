// Package tenantlimits owns the "limits" tenant-settings section: the quotas
// an operator sells a tenant as a plan tier, as opposed to the rate limits in
// internal/ratelimit, which bound how fast a tenant may knock on the door.
//
// The section is read where it is enforced, inside the repository
// transaction that would exceed it, and not through the tenant-settings cache:
// a quota decided on a cached value could be exceeded by two processes that
// both read the old one. The exceptions are the soft ones, Concurrency and
// PerMonth. The repository imports this package for that
// reason, and this package imports nothing of the repository's.
//
// The section is written only through PATCH /tenants/{id}, which is the
// operator's surface alone: a tenant cannot raise its own quota.
package tenantlimits

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"

	"github.com/kilaslab/kilas-flow/internal/tenantsettings"
)

// SettingsSection is the tenant-settings section this package owns.
const SettingsSection = "limits"

// Upper bounds of the quotas. They are not capacities the server can
// honour, only the point past which a value is a typo rather than a plan
// tier: a tenant that needs more is a tenant that needs no limit at all.
const (
	MaxActiveWorkflowsCeiling      = 100_000
	MaxConcurrentExecutionsCeiling = 10_000
	MaxExecutionsPerMonthCeiling   = 1_000_000_000
	MaxDatastoresCeiling           = 100_000
	MaxRowsPerDatastoreCeiling     = 1_000_000_000
	MaxChatMemoryMessagesCeiling   = 100_000_000
)

// TenantSettings is the limits section. For the three workflow quotas a field
// that is absent, or 0, is no limit: the deployment imposes none of its own.
// The two datastore quotas and the agent-memory quota are different, because
// the deployment always bounds those (datastore.max_datastores_per_tenant,
// datastore.max_rows_per_datastore and ai.max_memory_messages_per_tenant):
// absent or 0 means "the deployment's bound", and a positive value replaces
// that bound for this tenant, up or down, which is how an operator sells a
// larger or smaller plan.
type TenantSettings struct {
	// MaxActiveWorkflows bounds how many of the tenant's workflows may be
	// active at once. An activation past it is refused; lowering it below
	// the current count deactivates nothing.
	MaxActiveWorkflows *int `json:"maxActiveWorkflows,omitempty"`
	// MaxConcurrentExecutions bounds how many of the tenant's executions the
	// workers run at once, across every worker process. A run past it stays
	// queued until one of the tenant's runs finishes.
	MaxConcurrentExecutions *int `json:"maxConcurrentExecutions,omitempty"`
	// MaxExecutionsPerMonth bounds how many runs the tenant's workflows may
	// start by themselves in a UTC month. Past it nothing starts but what a
	// person runs by hand; runs under way finish.
	MaxExecutionsPerMonth *int `json:"maxExecutionsPerMonth,omitempty"`
	// MaxDatastores bounds how many data tables the tenant may own. A
	// creation past it is refused; lowering it drops nothing.
	MaxDatastores *int `json:"maxDatastores,omitempty"`
	// MaxRowsPerDatastore bounds the rows of each of the tenant's data
	// tables. An insert past it is refused; lowering it deletes nothing.
	MaxRowsPerDatastore *int `json:"maxRowsPerDatastore,omitempty"`
	// MaxChatMemoryMessages bounds how many agent-memory messages the
	// tenant's Simple Memory conversations may hold in the server's own
	// database, across all its workflows and sessions. A write past it
	// evicts the tenant's least recently written conversations; lowering it
	// evicts on the tenant's next write, never on its own.
	MaxChatMemoryMessages *int `json:"maxChatMemoryMessages,omitempty"`
}

// Validate refuses a negative quota and one past its ceiling.
func (settings TenantSettings) Validate() error {
	var problems []error
	for _, field := range []struct {
		name    string
		value   *int
		ceiling int
	}{
		{"maxActiveWorkflows", settings.MaxActiveWorkflows, MaxActiveWorkflowsCeiling},
		{"maxConcurrentExecutions", settings.MaxConcurrentExecutions, MaxConcurrentExecutionsCeiling},
		{"maxExecutionsPerMonth", settings.MaxExecutionsPerMonth, MaxExecutionsPerMonthCeiling},
		{"maxDatastores", settings.MaxDatastores, MaxDatastoresCeiling},
		{"maxRowsPerDatastore", settings.MaxRowsPerDatastore, MaxRowsPerDatastoreCeiling},
		{"maxChatMemoryMessages", settings.MaxChatMemoryMessages, MaxChatMemoryMessagesCeiling},
	} {
		if field.value == nil {
			continue
		}
		if *field.value < 0 || *field.value > field.ceiling {
			problems = append(problems, &tenantsettings.FieldError{
				Field:   field.name,
				Message: fmt.Sprintf("must be between 0 and %d, got %d", field.ceiling, *field.value),
			})
		}
	}
	return errors.Join(problems...)
}

// ActiveWorkflows is the active-workflow quota, 0 for none.
func (settings TenantSettings) ActiveWorkflows() int { return positive(settings.MaxActiveWorkflows) }

// ConcurrentExecutions is the concurrent-execution quota, 0 for none.
func (settings TenantSettings) ConcurrentExecutions() int {
	return positive(settings.MaxConcurrentExecutions)
}

// ExecutionsPerMonth is the quota of runs in a month, 0 for none.
func (settings TenantSettings) ExecutionsPerMonth() int {
	return positive(settings.MaxExecutionsPerMonth)
}

// Datastores is the tenant's data-table quota, 0 for the deployment's.
func (settings TenantSettings) Datastores() int { return positive(settings.MaxDatastores) }

// RowsPerDatastore is the tenant's per-table row quota, 0 for the
// deployment's.
func (settings TenantSettings) RowsPerDatastore() int {
	return positive(settings.MaxRowsPerDatastore)
}

// ChatMemoryMessages is the tenant's agent-memory message quota, 0 for the
// deployment's.
func (settings TenantSettings) ChatMemoryMessages() int {
	return positive(settings.MaxChatMemoryMessages)
}

func positive(value *int) int {
	if value == nil || *value < 0 {
		return 0
	}
	return *value
}

// RegisterSettings adds the limits section to a tenant-settings registry.
func RegisterSettings(registry *tenantsettings.Registry) error {
	return tenantsettings.Register(registry, SettingsSection, TenantSettings.Validate)
}

// Concurrency reads a tenant's concurrent-execution quota for runs that are
// started without the claiming transaction that enforces it for queued ones. A
// settings outage is logged and answered with unknown. Zero, no quota, is for a
// caller that has no other way to run: the outage must not take every endpoint
// down with it. One that can queue the run instead says one.
func Concurrency(cache *tenantsettings.Cache, log *slog.Logger, unknown int) func(context.Context, string) int {
	return func(ctx context.Context, tenantID string) int {
		settings, _, err := tenantsettings.Read[TenantSettings](ctx, cache, tenantID, SettingsSection)
		if err != nil {
			log.WarnContext(ctx, "tenant limits unavailable", "tenant", tenantID, "taken as", unknown, "error", err)
			return unknown
		}
		return settings.ConcurrentExecutions()
	}
}

// PerMonth reads a tenant's quota of runs in a month. A settings outage is logged
// and answered with no quota: a tenant's workflows must not stop because of it.
func PerMonth(cache *tenantsettings.Cache, log *slog.Logger) func(context.Context, string) int {
	return func(ctx context.Context, tenantID string) int {
		settings, _, err := tenantsettings.Read[TenantSettings](ctx, cache, tenantID, SettingsSection)
		if err != nil {
			if ctx.Err() == nil {
				log.WarnContext(ctx, "tenant limits unavailable; its runs of the month are not limited until they are", "tenant", tenantID, "error", err)
			}
			return 0
		}
		return settings.ExecutionsPerMonth()
	}
}

// FromDocument reads the limits section out of a tenant's stored settings
// document. No document, no section, a document that does not decode and a
// section that no longer validates all read as no limits, which is the rule
// the registry applies to every section on read: a stored section that fails
// its validator falls back to the deployment, and the deployment has none.
func FromDocument(stored []byte) TenantSettings {
	if len(stored) == 0 {
		return TenantSettings{}
	}
	var document struct {
		Limits *TenantSettings `json:"limits"`
	}
	if err := json.Unmarshal(stored, &document); err != nil || document.Limits == nil {
		return TenantSettings{}
	}
	if document.Limits.Validate() != nil {
		return TenantSettings{}
	}
	return *document.Limits
}

package endpointdocs

import (
	"context"
	"log/slog"

	"github.com/kilaslab/kilas-flow/internal/tenantsettings"
)

// SettingsSection is the tenant-settings section this package owns.
const SettingsSection = "endpoints"

// TenantSettings is the endpoints section.
type TenantSettings struct {
	// PublicDocs publishes the workspace's endpoint reference at
	// /endpoints/<handle>/docs and its OpenAPI document at
	// /endpoints/<handle>/openapi.json, for anyone with the address. Off
	// unless set: a workspace's list of endpoints is its own until it says
	// otherwise.
	PublicDocs *bool `json:"publicDocs,omitempty"`
}

// Validate accepts any value: the section holds one switch.
func (TenantSettings) Validate() error { return nil }

// RegisterSettings adds the endpoints section to a tenant-settings registry.
func RegisterSettings(registry *tenantsettings.Registry) error {
	return tenantsettings.Register(registry, SettingsSection, TenantSettings.Validate)
}

// PublicDocs reports whether a tenant publishes its endpoint reference. A
// settings read that fails is logged and answered no: an outage must not
// publish what a tenant keeps private.
type PublicDocs struct {
	Cache *tenantsettings.Cache
}

// Enabled is the tenant's choice, false when unset or unreadable.
func (policy PublicDocs) Enabled(ctx context.Context, tenantID string) bool {
	if policy.Cache == nil {
		return false
	}
	settings, ok, err := tenantsettings.Read[TenantSettings](ctx, policy.Cache, tenantID, SettingsSection)
	if err != nil {
		slog.WarnContext(ctx, "tenant endpoint settings unavailable; public docs stay off", "tenant", tenantID, "error", err)
		return false
	}
	return ok && settings.PublicDocs != nil && *settings.PublicDocs
}

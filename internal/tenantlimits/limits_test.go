package tenantlimits_test

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/tenantlimits"
	"github.com/kilaslab/kilas-flow/internal/tenantsettings"
)

func registry(t *testing.T) *tenantsettings.Registry {
	t.Helper()
	registry := tenantsettings.NewRegistry()
	if err := tenantlimits.RegisterSettings(registry); err != nil {
		t.Fatalf("RegisterSettings() error = %v", err)
	}
	return registry
}

func patch(t *testing.T, section string) map[string]json.RawMessage {
	t.Helper()
	return map[string]json.RawMessage{tenantlimits.SettingsSection: json.RawMessage(section)}
}

func TestTheLimitsSectionAcceptsZeroToItsCeilings(t *testing.T) {
	registry := registry(t)
	for _, section := range []string{
		`{"maxActiveWorkflows":0}`,
		`{"maxActiveWorkflows":1}`,
		`{"maxActiveWorkflows":100000}`,
		`{"maxConcurrentExecutions":0}`,
		`{"maxConcurrentExecutions":10000}`,
		`{"maxActiveWorkflows":25,"maxConcurrentExecutions":4}`,
		`{"maxExecutionsPerMonth":0}`,
		`{"maxExecutionsPerMonth":1000000000}`,
		`{"maxDatastores":0,"maxRowsPerDatastore":0}`,
		`{"maxDatastores":500,"maxRowsPerDatastore":1000000000}`,
		`{"maxChatMemoryMessages":0}`,
		`{"maxChatMemoryMessages":1}`,
		`{"maxChatMemoryMessages":100000000}`,
	} {
		if _, err := registry.Apply(nil, patch(t, section)); err != nil {
			t.Errorf("Apply(%s) error = %v", section, err)
		}
	}
}

func TestTheLimitsSectionRefusesWhatIsNotAQuota(t *testing.T) {
	registry := registry(t)
	cases := []struct {
		section string
		path    string
		code    string
	}{
		{`{"maxActiveWorkflows":-1}`, "limits.maxActiveWorkflows", tenantsettings.CodeInvalid},
		{`{"maxActiveWorkflows":100001}`, "limits.maxActiveWorkflows", tenantsettings.CodeInvalid},
		{`{"maxConcurrentExecutions":-5}`, "limits.maxConcurrentExecutions", tenantsettings.CodeInvalid},
		{`{"maxConcurrentExecutions":10001}`, "limits.maxConcurrentExecutions", tenantsettings.CodeInvalid},
		{`{"maxConcurrentExecutions":true}`, "limits.maxConcurrentExecutions", tenantsettings.CodeInvalid},
		{`{"maxConcurrentExecutions":2.5}`, "limits.maxConcurrentExecutions", tenantsettings.CodeInvalid},
		{`{"maxExecutionsPerMonth":-1}`, "limits.maxExecutionsPerMonth", tenantsettings.CodeInvalid},
		{`{"maxExecutionsPerMonth":1000000001}`, "limits.maxExecutionsPerMonth", tenantsettings.CodeInvalid},
		{`{"maxExecutionsPerMonth":"many"}`, "limits.maxExecutionsPerMonth", tenantsettings.CodeInvalid},
		{`{"maxWebhooks":10}`, "limits.maxWebhooks", tenantsettings.CodeUnknownKey},
		{`{"maxDatastores":-1}`, "limits.maxDatastores", tenantsettings.CodeInvalid},
		{`{"maxDatastores":100001}`, "limits.maxDatastores", tenantsettings.CodeInvalid},
		{`{"maxRowsPerDatastore":1000000001}`, "limits.maxRowsPerDatastore", tenantsettings.CodeInvalid},
		{`{"maxChatMemoryMessages":-1}`, "limits.maxChatMemoryMessages", tenantsettings.CodeInvalid},
		{`{"maxChatMemoryMessages":100000001}`, "limits.maxChatMemoryMessages", tenantsettings.CodeInvalid},
		{`{"maxChatMemoryMessages":"lots"}`, "limits.maxChatMemoryMessages", tenantsettings.CodeInvalid},
		{`{"maxChatMemoryMessages":1.5}`, "limits.maxChatMemoryMessages", tenantsettings.CodeInvalid},
		{`5`, "limits", tenantsettings.CodeInvalid},
	}
	for _, tc := range cases {
		_, err := registry.Apply(nil, patch(t, tc.section))
		var patchErr *tenantsettings.PatchError
		if !errors.As(err, &patchErr) || len(patchErr.Issues) != 1 {
			t.Errorf("Apply(%s) error = %v, want one issue", tc.section, err)
			continue
		}
		if issue := patchErr.Issues[0]; issue.Path != tc.path || issue.Code != tc.code {
			t.Errorf("Apply(%s) issue = %+v, want %s at %s", tc.section, issue, tc.code, tc.path)
		}
	}
	// Both fields wrong: both are reported.
	_, err := registry.Apply(nil, patch(t, `{"maxActiveWorkflows":-1,"maxConcurrentExecutions":-1}`))
	var patchErr *tenantsettings.PatchError
	if !errors.As(err, &patchErr) || len(patchErr.Issues) != 2 {
		t.Errorf("two bad fields = %v, want two issues", err)
	}
}

func TestFromDocumentReadsTheStoredSection(t *testing.T) {
	registry := registry(t)
	stored, err := registry.Apply(nil, patch(t, `{"maxActiveWorkflows":3,"maxConcurrentExecutions":2}`))
	if err != nil {
		t.Fatalf("Apply() error = %v", err)
	}
	limits := tenantlimits.FromDocument(stored)
	if limits.ActiveWorkflows() != 3 || limits.ConcurrentExecutions() != 2 {
		t.Errorf("FromDocument(%s) = (%d, %d), want (3, 2)", stored, limits.ActiveWorkflows(), limits.ConcurrentExecutions())
	}
	// The registry's own read agrees with FromDocument.
	decoded, err := registry.Decode(stored, 1)
	if err != nil {
		t.Fatalf("Decode() error = %v", err)
	}
	section, ok := tenantsettings.Lookup[tenantlimits.TenantSettings](decoded, tenantlimits.SettingsSection)
	if !ok || section.ActiveWorkflows() != 3 || section.ConcurrentExecutions() != 2 {
		t.Errorf("Decode() limits = %+v (set %v)", section, ok)
	}
}

// Anything that is not a valid limits section reads as no limits, the way the
// registry falls back to the deployment for a section that no longer
// validates; the deployment sets none.
func TestFromDocumentReadsAnythingElseAsNoLimits(t *testing.T) {
	for _, stored := range []string{
		``,
		`null`,
		`not json`,
		`{}`,
		`{"rateLimit":{"runPerMinute":5}}`,
		`{"limits":null}`,
		`{"limits":{}}`,
		`{"limits":{"maxActiveWorkflows":0,"maxConcurrentExecutions":0}}`,
		`{"limits":{"maxActiveWorkflows":-3}}`,
		`{"limits":{"maxConcurrentExecutions":"two"}}`,
		`{"limits":{"maxConcurrentExecutions":999999}}`,
	} {
		limits := tenantlimits.FromDocument([]byte(stored))
		if limits.ActiveWorkflows() != 0 || limits.ConcurrentExecutions() != 0 {
			t.Errorf("FromDocument(%q) = (%d, %d), want no limits", stored, limits.ActiveWorkflows(), limits.ConcurrentExecutions())
		}
	}
}

// The agent-memory quota reads back as set, and 0 or absent as the
// deployment's bound.
func TestFromDocumentReadsTheChatMemoryQuota(t *testing.T) {
	for stored, want := range map[string]int{
		`{"limits":{"maxChatMemoryMessages":2500}}`: 2500,
		`{"limits":{"maxChatMemoryMessages":0}}`:    0,
		`{"limits":{}}`:                             0,
		`{"limits":{"maxChatMemoryMessages":-4}}`:   0,
	} {
		if got := tenantlimits.FromDocument([]byte(stored)).ChatMemoryMessages(); got != want {
			t.Errorf("FromDocument(%s).ChatMemoryMessages() = %d, want %d", stored, got, want)
		}
	}
}

// settingsStore answers with one tenant's settings, or not at all.
type settingsStore struct {
	stored string
	err    error
}

func (store *settingsStore) ReadTenantSettings(context.Context, string) ([]byte, int64, error) {
	return []byte(store.stored), 1, store.err
}

func TestPerMonthReadsTheQuotaAndNoneWithoutSettings(t *testing.T) {
	quiet := slog.New(slog.DiscardHandler)
	for stored, want := range map[string]int{
		`{"limits":{"maxExecutionsPerMonth":500}}`: 500,
		`{"limits":{"maxExecutionsPerMonth":0}}`:   0,
		`{"limits":{"maxActiveWorkflows":3}}`:      0,
		`{"limits":{"maxExecutionsPerMonth":-3}}`:  0,
		``: 0,
	} {
		cache := tenantsettings.NewCache(registry(t), &settingsStore{stored: stored})
		if got := tenantlimits.PerMonth(cache, quiet)(t.Context(), "acme"); got != want {
			t.Errorf("PerMonth() = %d with %q, want %d", got, stored, want)
		}
	}
	away := tenantsettings.NewCache(registry(t), &settingsStore{err: errors.New("away")})
	if got := tenantlimits.PerMonth(away, quiet)(t.Context(), "acme"); got != 0 {
		t.Errorf("PerMonth() = %d while the settings cannot be read, want no quota", got)
	}
}

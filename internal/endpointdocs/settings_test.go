package endpointdocs_test

import (
	"context"
	"errors"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/endpointdocs"
	"github.com/kilaslab/kilas-flow/internal/tenantsettings"
)

type settingsLoader map[string]string

func (loader settingsLoader) ReadTenantSettings(_ context.Context, tenantID string) ([]byte, int64, error) {
	raw, ok := loader[tenantID]
	if !ok {
		return nil, 0, errors.New("database is down")
	}
	return []byte(raw), 1, nil
}

func TestPublicDocsAreOnOnlyWhenTheWorkspaceSaysSo(t *testing.T) {
	registry := tenantsettings.NewRegistry()
	if err := endpointdocs.RegisterSettings(registry); err != nil {
		t.Fatal(err)
	}
	policy := endpointdocs.PublicDocs{Cache: tenantsettings.NewCache(registry, settingsLoader{
		"on":    `{"endpoints":{"publicDocs":true}}`,
		"off":   `{"endpoints":{"publicDocs":false}}`,
		"unset": `{"endpoints":{}}`,
		"none":  `{}`,
	})}
	for tenant, want := range map[string]bool{"on": true, "off": false, "unset": false, "none": false, "unreadable": false} {
		if got := policy.Enabled(context.Background(), tenant); got != want {
			t.Errorf("%s: Enabled = %v, want %v", tenant, got, want)
		}
	}
	if (endpointdocs.PublicDocs{}).Enabled(context.Background(), "on") {
		t.Error("a policy without settings published docs")
	}
}

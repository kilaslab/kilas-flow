package config

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/eventstream"
)

func TestWebhookStreams(t *testing.T) {
	absent := filepath.Join(t.TempDir(), "absent.yaml")
	cfg, err := Load(absent)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if cfg.Webhook.MaxStreams != eventstream.DefaultStreams || cfg.Webhook.MaxStreamsPerTenant != eventstream.DefaultTenantStreams {
		t.Errorf("the defaults are %d and %d, want the event streams' own", cfg.Webhook.MaxStreams, cfg.Webhook.MaxStreamsPerTenant)
	}
	t.Setenv("KILASFLOW_WEBHOOK_MAX_STREAMS", "20000")
	t.Setenv("KILASFLOW_WEBHOOK_MAX_STREAMS_PER_TENANT", "15000")
	if cfg, err = Load(absent); err != nil || cfg.Webhook.MaxStreams != 20000 || cfg.Webhook.MaxStreamsPerTenant != 15000 {
		t.Errorf("Load() = %d and %d, %v, want 20000 and 15000", cfg.Webhook.MaxStreams, cfg.Webhook.MaxStreamsPerTenant, err)
	}
	if err := cfg.Validate(); err != nil {
		t.Errorf("Validate() error = %v", err)
	}
	for name, set := range map[string]func(*Config){
		"webhook.max_streams 0":             func(cfg *Config) { cfg.Webhook.MaxStreams = 0 },
		"webhook.max_streams 1000001":       func(cfg *Config) { cfg.Webhook.MaxStreams = maxStreamsCeiling + 1 },
		"webhook.max_streams_per_tenant -1": func(cfg *Config) { cfg.Webhook.MaxStreamsPerTenant = -1 },
	} {
		cfg := Default()
		set(&cfg)
		if err := cfg.Validate(); err == nil || !strings.Contains(err.Error(), name) {
			t.Errorf("Validate() = %v, want %s refused", err, name)
		}
	}
}

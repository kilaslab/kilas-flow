package config

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestWebhookMaxUploadBytes(t *testing.T) {
	absent := filepath.Join(t.TempDir(), "absent.yaml")
	cfg, err := Load(absent)
	if err != nil || cfg.Webhook.MaxUploadBytes != 32<<20 {
		t.Errorf("the default = %d, %v, want 32 MiB", cfg.Webhook.MaxUploadBytes, err)
	}
	t.Setenv("KILASFLOW_WEBHOOK_MAX_UPLOAD_BYTES", "1048577")
	if cfg, err = Load(absent); err != nil || cfg.Webhook.MaxUploadBytes != 1048577 || cfg.Validate() != nil {
		t.Errorf("from the environment = %d, %v, %v", cfg.Webhook.MaxUploadBytes, err, cfg.Validate())
	}
	cfg.Webhook.MaxUploadBytes = -1
	if err := cfg.Validate(); err == nil || !strings.Contains(err.Error(), "webhook.max_upload_bytes") {
		t.Errorf("Validate() of a negative limit = %v", err)
	}
}

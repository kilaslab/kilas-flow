package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The per-network chat limit defaults to 30 a minute, reads the environment
// and the file, takes a negative value as off, and refuses a number past the
// rate ceiling.
func TestWebhookChatCallerPerMinute(t *testing.T) {
	t.Run("default", func(t *testing.T) {
		cfg, err := Load(filepath.Join(t.TempDir(), "absent.yaml"))
		if err != nil {
			t.Fatalf("Load() error = %v", err)
		}
		if cfg.Webhook.ChatCallerPerMinute != 30 {
			t.Errorf("Webhook.ChatCallerPerMinute = %d, want 30", cfg.Webhook.ChatCallerPerMinute)
		}
	})

	t.Run("environment turns it off", func(t *testing.T) {
		t.Setenv("KILASFLOW_WEBHOOK_CHAT_CALLER_PER_MINUTE", "-1")
		cfg, err := Load(filepath.Join(t.TempDir(), "absent.yaml"))
		if err != nil {
			t.Fatalf("Load() error = %v", err)
		}
		if cfg.Webhook.ChatCallerPerMinute != -1 {
			t.Errorf("Webhook.ChatCallerPerMinute = %d, want -1", cfg.Webhook.ChatCallerPerMinute)
		}
		if err := cfg.Validate(); err != nil {
			t.Errorf("Validate() with the limit off = %v", err)
		}
	})

	t.Run("file", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "config.yaml")
		if err := os.WriteFile(path, []byte("webhook:\n  chat_caller_per_minute: 120\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		cfg, err := Load(path)
		if err != nil {
			t.Fatalf("Load() error = %v", err)
		}
		if cfg.Webhook.ChatCallerPerMinute != 120 {
			t.Errorf("Webhook.ChatCallerPerMinute = %d, want 120", cfg.Webhook.ChatCallerPerMinute)
		}
	})

	t.Run("past the ceiling", func(t *testing.T) {
		cfg := Default()
		cfg.Webhook.ChatCallerPerMinute = rateLimitPerMinuteCeiling + 1
		if err := cfg.Validate(); err == nil || !strings.Contains(err.Error(), "webhook.chat_caller_per_minute") {
			t.Errorf("Validate() = %v, want webhook.chat_caller_per_minute refused", err)
		}
	})
}

package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Agent memory is durable unless an operator asks otherwise, and the key is
// reachable from the environment: the first underscore separates the section.
func TestAIMemoryStoreDefaultsToTheDatabaseAndReadsTheEnvironment(t *testing.T) {
	cfg, err := Load(filepath.Join(t.TempDir(), "absent.yaml"))
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if cfg.AI.MemoryStore != "database" {
		t.Errorf("AI.MemoryStore = %q, want database", cfg.AI.MemoryStore)
	}

	t.Setenv("KILASFLOW_AI_MEMORY_STORE", "memory")
	cfg, err = Load(filepath.Join(t.TempDir(), "absent.yaml"))
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if cfg.AI.MemoryStore != "memory" {
		t.Errorf("AI.MemoryStore = %q, want the environment's memory", cfg.AI.MemoryStore)
	}
	if got := envKeyToPath("KILASFLOW_AI_MEMORY_STORE"); got != "ai.memory_store" {
		t.Errorf("envKeyToPath = %q, want ai.memory_store", got)
	}
}

// A store name that is not one of the two is refused at boot, naming the key,
// rather than read as one of them.
func TestAIMemoryStoreRefusesAnUnknownStore(t *testing.T) {
	cfg, err := Load(filepath.Join(t.TempDir(), "absent.yaml"))
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	cfg.AI.MemoryStore = "redis"
	err = cfg.Validate()
	if err == nil || !strings.Contains(err.Error(), "ai.memory_store") {
		t.Fatalf("Validate() = %v, want it to name ai.memory_store", err)
	}
}

// The per-tenant agent-memory cap has a default, is reachable from the
// environment, and refuses what is not a positive count: zero or a negative
// number at validation, naming the key, and text that is not a number at
// load.
func TestAIMaxMemoryMessagesPerTenant(t *testing.T) {
	cfg, err := Load(filepath.Join(t.TempDir(), "absent.yaml"))
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if cfg.AI.MaxMemoryMessagesPerTenant != 100_000 {
		t.Errorf("AI.MaxMemoryMessagesPerTenant = %d, want 100000", cfg.AI.MaxMemoryMessagesPerTenant)
	}
	if err := cfg.Validate(); err != nil {
		t.Errorf("Validate() of the defaults error = %v", err)
	}
	if got := envKeyToPath("KILASFLOW_AI_MAX_MEMORY_MESSAGES_PER_TENANT"); got != "ai.max_memory_messages_per_tenant" {
		t.Errorf("envKeyToPath = %q, want ai.max_memory_messages_per_tenant", got)
	}

	t.Setenv("KILASFLOW_AI_MAX_MEMORY_MESSAGES_PER_TENANT", "2500")
	cfg, err = Load(filepath.Join(t.TempDir(), "absent.yaml"))
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if cfg.AI.MaxMemoryMessagesPerTenant != 2500 {
		t.Errorf("AI.MaxMemoryMessagesPerTenant = %d, want the environment's 2500", cfg.AI.MaxMemoryMessagesPerTenant)
	}
	if err := cfg.Validate(); err != nil {
		t.Errorf("Validate() of 2500 error = %v", err)
	}

	for _, bound := range []int{0, -1} {
		cfg.AI.MaxMemoryMessagesPerTenant = bound
		err := cfg.Validate()
		if err == nil || !strings.Contains(err.Error(), "ai.max_memory_messages_per_tenant") {
			t.Errorf("Validate(%d) = %v, want it refused naming ai.max_memory_messages_per_tenant", bound, err)
		}
	}

	for _, garbage := range []string{"lots", "1e3x", "12.5"} {
		t.Setenv("KILASFLOW_AI_MAX_MEMORY_MESSAGES_PER_TENANT", garbage)
		cfg, err := Load(filepath.Join(t.TempDir(), "absent.yaml"))
		if err == nil {
			t.Errorf("Load(%q) = %d, want an error rather than a guess", garbage, cfg.AI.MaxMemoryMessagesPerTenant)
			continue
		}
		if !strings.Contains(err.Error(), "max_memory_messages_per_tenant") {
			t.Errorf("Load(%q) error = %v, want it to name the key", garbage, err)
		}
	}
}

// The same key from a file: a negative bound is refused when the file is
// loaded, so boot stops on it.
func TestAIMaxMemoryMessagesPerTenantFromAFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "kilasflow.yaml")
	if err := os.WriteFile(path, []byte("ai:\n  max_memory_messages_per_tenant: -5\n"), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	if _, err := Load(path); err == nil || !strings.Contains(err.Error(), "ai.max_memory_messages_per_tenant -5 must be positive") {
		t.Errorf("Load() = %v, want -5 refused naming the key", err)
	}
}

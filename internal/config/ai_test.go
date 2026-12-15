package config

import (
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

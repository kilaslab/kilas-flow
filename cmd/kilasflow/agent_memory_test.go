package main

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/ai"
	"github.com/kilaslab/kilas-flow/internal/config"
	"github.com/kilaslab/kilas-flow/internal/database"
	"github.com/kilaslab/kilas-flow/internal/repository"
)

func openAgentMemoryDB(t *testing.T, path string) *database.DB {
	t.Helper()
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	db, err := database.Open(context.Background(), config.Database{Driver: "sqlite", DSN: path}, quiet)
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	if err := database.Migrate(db, quiet); err != nil {
		t.Fatalf("Migrate() error = %v", err)
	}
	return db
}

// The default store is the database: a conversation written through the boot
// path's store is read back by the store a restarted server builds, and no
// in-process forgetter is handed to the workflow handler or the purge.
func TestAgentMemoryDefaultsToTheDatabaseAndSurvivesARestart(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	path := filepath.Join(t.TempDir(), "kilasflow.db")
	session := ai.SessionKey{TenantID: "tenant-a", WorkflowID: "wf_agent", SessionID: "chat-1"}

	first := openAgentMemoryDB(t, path)
	stores, err := buildAgentMemory(ctx, databaseMemoryConfig(), processRoleBoth, first, quiet)
	if err != nil {
		t.Fatalf("buildAgentMemory() error = %v", err)
	}
	if _, durable := stores.store.(*repository.GORMChatMemoryStore); !durable {
		t.Fatalf("store = %T, want the database store", stores.store)
	}
	if stores.tenantForgetter() != nil || stores.workflowForgetter() != nil {
		t.Error("the database store handed out an in-process forgetter; its rows are deleted in the workflow and tenant transactions")
	}
	if err := stores.store.Append(ctx, session, []ai.Message{{Role: ai.RoleUser, Content: "I am Rina"}, {Role: ai.RoleAssistant, Content: "Hi Rina"}}); err != nil {
		t.Fatalf("Append() error = %v", err)
	}
	cancel()
	_ = first.Close()

	second := openAgentMemoryDB(t, path)
	t.Cleanup(func() { _ = second.Close() })
	// Its own context, ended with the test, so the pruner it starts does not
	// outlive the test and the database it sweeps.
	restartCtx, stopRestarted := context.WithCancel(context.Background())
	t.Cleanup(stopRestarted)
	restarted, err := buildAgentMemory(restartCtx, databaseMemoryConfig(), processRoleBoth, second, quiet)
	if err != nil {
		t.Fatalf("buildAgentMemory(restarted) error = %v", err)
	}
	got, err := restarted.store.Load(context.Background(), session)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if len(got) != 2 || got[0].Content != "I am Rina" {
		t.Errorf("after a restart = %+v, want the two turns written before it", got)
	}
}

// In-process memory in a process that is one of several is warned about at
// boot, naming the key that fixes it; in the default role it is not, because
// the process may well be alone.
func TestInProcessAgentMemoryWarnsWhenThisIsOneOfSeveralProcesses(t *testing.T) {
	for _, role := range []processRole{processRoleAPI, processRoleWorker} {
		var logged bytes.Buffer
		log := slog.New(slog.NewTextHandler(&logged, nil))
		db := openAgentMemoryDB(t, filepath.Join(t.TempDir(), "kilasflow.db"))
		stores, err := buildAgentMemory(context.Background(), config.AI{MemoryStore: "memory"}, role, db, log)
		_ = db.Close()
		if err != nil {
			t.Fatalf("buildAgentMemory(%s) error = %v", role, err)
		}
		if _, inProcess := stores.store.(*ai.BufferMemory); !inProcess {
			t.Fatalf("store = %T, want the in-process store", stores.store)
		}
		if stores.tenantForgetter() == nil || stores.workflowForgetter() == nil {
			t.Error("the in-process store has to be told about deleted workflows and tenants")
		}
		if !strings.Contains(logged.String(), "level=WARN") || !strings.Contains(logged.String(), "ai.memory_store") {
			t.Errorf("role %s logged %q, want a warning naming ai.memory_store", role, logged.String())
		}
	}
	if warning := inProcessMemoryWarning(processRoleBoth); warning != "" {
		t.Errorf("the default role warned %q, want nothing", warning)
	}
}

// The sweep is wired: an expired turn goes on the sweep interval.
func TestChatMemoryPrunerDeletesExpiredTurns(t *testing.T) {
	previous := chatMemorySweepInterval
	chatMemorySweepInterval = 10 * time.Millisecond
	t.Cleanup(func() { chatMemorySweepInterval = previous })

	db := openAgentMemoryDB(t, filepath.Join(t.TempDir(), "kilasflow.db"))
	t.Cleanup(func() { _ = db.Close() })
	session := ai.SessionKey{TenantID: "tenant-a", WorkflowID: "wf_sweep", SessionID: "s"}
	writer, err := repository.NewChatMemoryStore(db.DB, ai.Retention{}, func() time.Time { return time.Now().UTC().Add(-48 * time.Hour) })
	if err != nil {
		t.Fatalf("NewChatMemoryStore() error = %v", err)
	}
	if err := writer.Append(context.Background(), session, []ai.Message{{Role: ai.RoleUser, Content: "long ago"}}); err != nil {
		t.Fatalf("Append() error = %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if _, err := buildAgentMemory(ctx, databaseMemoryConfig(), processRoleBoth, db, slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
		t.Fatalf("buildAgentMemory() error = %v", err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		var rows int64
		if err := db.Raw("SELECT COUNT(*) FROM chat_memory_messages").Scan(&rows).Error; err != nil {
			t.Fatalf("count error = %v", err)
		}
		if rows == 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%d expired turns are still stored after the sweep had time to run", rows)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// databaseMemoryConfig is the AI section boot hands buildAgentMemory by
// default: the database store under the default per-tenant cap.
func databaseMemoryConfig() config.AI {
	cfg := config.Default().AI
	cfg.MemoryStore = "database"
	return cfg
}

// The boot path's store is bounded by ai.max_memory_messages_per_tenant, and
// its default is the repository's own: a configured cap of 2 leaves a
// tenant only its newest conversation, and a non-positive cap is refused
// rather than read as unbounded.
func TestAgentMemoryHonoursTheConfiguredTenantCap(t *testing.T) {
	if got := config.Default().AI.MaxMemoryMessagesPerTenant; got != repository.DefaultChatMemoryMessagesPerTenant {
		t.Errorf("config default %d differs from repository.DefaultChatMemoryMessagesPerTenant %d", got, repository.DefaultChatMemoryMessagesPerTenant)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	db := openAgentMemoryDB(t, filepath.Join(t.TempDir(), "kilasflow.db"))
	t.Cleanup(func() { _ = db.Close() })

	capped := databaseMemoryConfig()
	capped.MaxMemoryMessagesPerTenant = 2
	stores, err := buildAgentMemory(ctx, capped, processRoleBoth, db, quiet)
	if err != nil {
		t.Fatalf("buildAgentMemory() error = %v", err)
	}
	for _, sessionID := range []string{"older", "newer"} {
		session := ai.SessionKey{TenantID: "tenant-a", WorkflowID: "wf_cap", SessionID: sessionID}
		if err := stores.store.Append(ctx, session, []ai.Message{{Role: ai.RoleUser, Content: "q"}, {Role: ai.RoleAssistant, Content: "a"}}); err != nil {
			t.Fatalf("Append(%s) error = %v", sessionID, err)
		}
	}
	var sessions []string
	if err := db.Raw("SELECT DISTINCT session_id FROM chat_memory_messages WHERE tenant_id = ?", "tenant-a").Scan(&sessions).Error; err != nil {
		t.Fatalf("list sessions error = %v", err)
	}
	if strings.Join(sessions, ",") != "newer" {
		t.Errorf("stored sessions = %q, want only the newer one under a cap of 2", sessions)
	}

	for _, bound := range []int{0, -1} {
		broken := databaseMemoryConfig()
		broken.MaxMemoryMessagesPerTenant = bound
		if _, err := buildAgentMemory(ctx, broken, processRoleBoth, db, quiet); err == nil {
			t.Errorf("buildAgentMemory(cap %d) succeeded, want it refused", bound)
		}
	}
}

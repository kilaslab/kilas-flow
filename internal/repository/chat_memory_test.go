package repository_test

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/kilaslab/kilas-flow/internal/ai"
	"github.com/kilaslab/kilas-flow/internal/config"
	"github.com/kilaslab/kilas-flow/internal/database"
	"github.com/kilaslab/kilas-flow/internal/repository"
)

// manualClock is a clock a test moves by hand, so age-based expiry is decided
// by the test rather than by how long the run took.
type manualClock struct {
	mu  sync.Mutex
	now time.Time
}

func (clock *manualClock) Now() time.Time {
	clock.mu.Lock()
	defer clock.mu.Unlock()
	return clock.now
}

func (clock *manualClock) Advance(by time.Duration) {
	clock.mu.Lock()
	defer clock.mu.Unlock()
	clock.now = clock.now.Add(by)
}

func newChatMemory(t *testing.T, db *database.DB, clock *manualClock) *repository.GORMChatMemoryStore {
	t.Helper()
	var now func() time.Time
	if clock != nil {
		now = clock.Now
	}
	store, err := repository.NewChatMemoryStore(db.DB, ai.Retention{}, now)
	if err != nil {
		t.Fatalf("NewChatMemoryStore() error = %v", err)
	}
	return store
}

func turns(contents ...string) []ai.Message {
	messages := make([]ai.Message, 0, len(contents))
	for index, content := range contents {
		role := ai.RoleUser
		if index%2 == 1 {
			role = ai.RoleAssistant
		}
		messages = append(messages, ai.Message{Role: role, Content: content})
	}
	return messages
}

func contentsOf(messages []ai.Message) string {
	parts := make([]string, 0, len(messages))
	for _, message := range messages {
		parts = append(parts, message.Content)
	}
	return strings.Join(parts, ",")
}

// The window is the newest maxMessages turns, oldest first, under the bounds
// the node hands in with each call — the semantics of the in-process Simple
// Memory, now read back from a table.
func TestChatMemoryKeepsTheNewestWindowInOrder(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		ctx := context.Background()
		store := newChatMemory(t, db, nil)
		session := ai.SessionKey{TenantID: "drv-chatmem-window", WorkflowID: "wf_window", SessionID: "chat-1"}
		policy := ai.Retention{MaxMessages: 4}

		for _, pair := range [][]string{{"q1", "a1"}, {"q2", "a2"}, {"q3", "a3"}} {
			if err := store.AppendWithPolicy(ctx, session, turns(pair...), policy); err != nil {
				t.Fatalf("AppendWithPolicy(%v) error = %v", pair, err)
			}
		}
		got, err := store.LoadWithPolicy(ctx, session, policy)
		if err != nil {
			t.Fatalf("LoadWithPolicy() error = %v", err)
		}
		if contentsOf(got) != "q2,a2,q3,a3" {
			t.Errorf("window = %q, want the newest four turns in order", contentsOf(got))
		}
		if got[0].Role != ai.RoleUser || got[1].Role != ai.RoleAssistant {
			t.Errorf("roles = %s,%s, want user then assistant", got[0].Role, got[1].Role)
		}

		// The write trimmed the table to the window rather than keeping a log.
		var rows int64
		if err := db.Raw("SELECT COUNT(*) FROM chat_memory_messages WHERE tenant_id = ?", session.TenantID).Scan(&rows).Error; err != nil {
			t.Fatalf("count rows error = %v", err)
		}
		if rows != 4 {
			t.Errorf("stored rows = %d, want the 4 the window keeps", rows)
		}

		// A narrower read of the same session is a narrower window.
		narrow, err := store.LoadWithPolicy(ctx, session, ai.Retention{MaxMessages: 2})
		if err != nil {
			t.Fatalf("LoadWithPolicy(2) error = %v", err)
		}
		if contentsOf(narrow) != "q3,a3" {
			t.Errorf("narrow window = %q, want q3,a3", contentsOf(narrow))
		}
	})
}

// A guessed or colliding session id never crosses a tenant or a workflow: the
// key is the triple, as it is in memory.
func TestChatMemoryIsScopedToTenantAndWorkflow(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		ctx := context.Background()
		store := newChatMemory(t, db, nil)
		mine := ai.SessionKey{TenantID: "drv-chatmem-a", WorkflowID: "wf_shared", SessionID: "same-session"}
		theirs := ai.SessionKey{TenantID: "drv-chatmem-b", WorkflowID: "wf_shared", SessionID: "same-session"}
		otherWorkflow := ai.SessionKey{TenantID: "drv-chatmem-a", WorkflowID: "wf_other", SessionID: "same-session"}

		if err := store.Append(ctx, mine, turns("my secret", "noted")); err != nil {
			t.Fatalf("Append(mine) error = %v", err)
		}
		for name, key := range map[string]ai.SessionKey{"another tenant": theirs, "another workflow": otherWorkflow} {
			got, err := store.Load(ctx, key)
			if err != nil {
				t.Fatalf("Load(%s) error = %v", name, err)
			}
			if len(got) != 0 {
				t.Errorf("Load(%s) = %q, want nothing of another conversation", name, contentsOf(got))
			}
		}
		if err := store.Clear(ctx, theirs); err != nil {
			t.Fatalf("Clear(theirs) error = %v", err)
		}
		if err := store.DeleteLast(ctx, otherWorkflow, 10); err != nil {
			t.Fatalf("DeleteLast(other workflow) error = %v", err)
		}
		got, err := store.Load(ctx, mine)
		if err != nil {
			t.Fatalf("Load(mine) error = %v", err)
		}
		if contentsOf(got) != "my secret,noted" {
			t.Errorf("Load(mine) = %q after another key was cleared, want it untouched", contentsOf(got))
		}
		if err := store.Append(ctx, ai.SessionKey{WorkflowID: "wf", SessionID: "s"}, turns("x")); err == nil {
			t.Error("Append without a tenant succeeded, want it refused")
		}
	})
}

// A turn older than the node's maximum age is not read, and the sweep deletes
// it on the node's schedule even when the session is never touched again.
func TestChatMemoryExpiresByAgeAndTheSweepRemovesDormantSessions(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		ctx := context.Background()
		clock := &manualClock{now: time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC)}
		store := newChatMemory(t, db, clock)
		short := ai.SessionKey{TenantID: "drv-chatmem-age", WorkflowID: "wf_age", SessionID: "short"}
		long := ai.SessionKey{TenantID: "drv-chatmem-age", WorkflowID: "wf_age", SessionID: "long"}

		if err := store.AppendWithPolicy(ctx, short, turns("old q", "old a"), ai.Retention{MaxAge: 10 * time.Minute}); err != nil {
			t.Fatalf("AppendWithPolicy(short) error = %v", err)
		}
		if err := store.AppendWithPolicy(ctx, long, turns("kept q", "kept a"), ai.Retention{MaxAge: time.Hour}); err != nil {
			t.Fatalf("AppendWithPolicy(long) error = %v", err)
		}
		clock.Advance(11 * time.Minute)

		got, err := store.LoadWithPolicy(ctx, short, ai.Retention{MaxAge: 10 * time.Minute})
		if err != nil {
			t.Fatalf("LoadWithPolicy(short) error = %v", err)
		}
		if len(got) != 0 {
			t.Errorf("an expired session read back %q, want nothing", contentsOf(got))
		}

		pruned, err := store.PruneExpired(ctx, 1)
		if err != nil {
			t.Fatalf("PruneExpired() error = %v", err)
		}
		if pruned != 2 {
			t.Errorf("PruneExpired() = %d, want the 2 expired turns, batch by batch", pruned)
		}
		kept, err := store.LoadWithPolicy(ctx, long, ai.Retention{MaxAge: time.Hour})
		if err != nil {
			t.Fatalf("LoadWithPolicy(long) error = %v", err)
		}
		if contentsOf(kept) != "kept q,kept a" {
			t.Errorf("the session inside its age = %q, want it kept", contentsOf(kept))
		}
	})
}

// The Chat Memory Manager's edits: the newest turns go first, and a clear is a
// clear.
func TestChatMemoryDeleteLastAndClear(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		ctx := context.Background()
		store := newChatMemory(t, db, nil)
		session := ai.SessionKey{TenantID: "drv-chatmem-edit", WorkflowID: "wf_edit", SessionID: "s"}
		if err := store.Append(ctx, session, turns("q1", "a1", "q2", "a2")); err != nil {
			t.Fatalf("Append() error = %v", err)
		}
		if err := store.DeleteLast(ctx, session, 2); err != nil {
			t.Fatalf("DeleteLast() error = %v", err)
		}
		got, _ := store.Load(ctx, session)
		if contentsOf(got) != "q1,a1" {
			t.Errorf("after DeleteLast(2) = %q, want q1,a1", contentsOf(got))
		}
		if err := store.Clear(ctx, session); err != nil {
			t.Fatalf("Clear() error = %v", err)
		}
		if got, _ := store.Load(ctx, session); len(got) != 0 {
			t.Errorf("after Clear() = %q, want nothing", contentsOf(got))
		}
	})
}

// A chat client's key longer than the column is stored as its digest: the
// same key finds the same conversation, and a different one does not.
func TestChatMemoryAcceptsALongSessionKey(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		ctx := context.Background()
		store := newChatMemory(t, db, nil)
		long := strings.Repeat("k", 400)
		session := ai.SessionKey{TenantID: "drv-chatmem-long", WorkflowID: "wf_long", SessionID: long}
		if err := store.Append(ctx, session, turns("hello")); err != nil {
			t.Fatalf("Append(long key) error = %v", err)
		}
		if got, _ := store.Load(ctx, session); contentsOf(got) != "hello" {
			t.Errorf("Load(long key) = %q, want hello", contentsOf(got))
		}
		other := session
		other.SessionID = long + "x"
		if got, _ := store.Load(ctx, other); len(got) != 0 {
			t.Errorf("Load(a different long key) = %q, want nothing", contentsOf(got))
		}
	})
}

// Deleting a workflow deletes its agents' conversations in the same
// transaction.
func TestDeletingAWorkflowDeletesItsChatMemory(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		ctx := context.Background()
		tenant := repository.TenantScope{ID: "drv-chatmem-delete"}
		workflows := repository.NewWorkflowStore(db.DB)
		stored, err := workflows.SaveDraft(ctx, tenant, listDocument("drv_chatmem_delete", "Agent"))
		if err != nil {
			t.Fatalf("SaveDraft() error = %v", err)
		}
		store := newChatMemory(t, db, nil)
		session := ai.SessionKey{TenantID: tenant.ID, WorkflowID: stored.ID, SessionID: "s"}
		if err := store.Append(ctx, session, turns("remember me")); err != nil {
			t.Fatalf("Append() error = %v", err)
		}
		if err := workflows.Delete(ctx, tenant, stored.ID); err != nil {
			t.Fatalf("Delete() error = %v", err)
		}
		if got, _ := store.Load(ctx, session); len(got) != 0 {
			t.Errorf("a deleted workflow's conversation = %q, want it gone", contentsOf(got))
		}
	})
}

// AC4 of FEAT-mj2nek: a conversation written by one server outlives it. The
// second store is built on a second handle to the same file, which is what a
// restarted process (or a second worker on PostgreSQL) has.
func TestChatMemorySurvivesARestart(t *testing.T) {
	ctx := context.Background()
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	path := filepath.Join(t.TempDir(), "kilasflow.db")
	session := ai.SessionKey{TenantID: "drv-chatmem-restart", WorkflowID: "wf_restart", SessionID: "chat"}

	first, err := database.Open(ctx, config.Database{Driver: "sqlite", DSN: path}, quiet)
	if err != nil {
		t.Fatalf("Open(first) error = %v", err)
	}
	if err := database.Migrate(first, quiet); err != nil {
		t.Fatalf("Migrate(first) error = %v", err)
	}
	if err := newChatMemory(t, first, nil).Append(ctx, session, turns("my name is Rina", "Hello Rina")); err != nil {
		t.Fatalf("Append() error = %v", err)
	}
	if err := first.Close(); err != nil {
		t.Fatalf("Close(first) error = %v", err)
	}

	second, err := database.Open(ctx, config.Database{Driver: "sqlite", DSN: path}, quiet)
	if err != nil {
		t.Fatalf("Open(second) error = %v", err)
	}
	t.Cleanup(func() { _ = second.Close() })
	if err := database.Migrate(second, quiet); err != nil {
		t.Fatalf("Migrate(second) error = %v", err)
	}
	got, err := newChatMemory(t, second, nil).Load(ctx, session)
	if err != nil {
		t.Fatalf("Load() after restart error = %v", err)
	}
	if contentsOf(got) != "my name is Rina,Hello Rina" {
		t.Errorf("after a restart the conversation = %q, want both turns back", contentsOf(got))
	}
}

// Many runs of one chat append at once, as two workers answering two messages
// of the same session do. Every append lands, the trim leaves exactly the
// window, and a busy session of one tenant never trims another tenant's
// session of the same id.
func TestChatMemoryConcurrentAppendsKeepTheWindow(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		ctx := context.Background()
		store := newChatMemory(t, db, nil)
		busy := ai.SessionKey{TenantID: "drv-chatmem-race-a", WorkflowID: "wf_race", SessionID: "shared-id"}
		quiet := ai.SessionKey{TenantID: "drv-chatmem-race-b", WorkflowID: "wf_race", SessionID: "shared-id"}
		policy := ai.Retention{MaxMessages: 6}
		if err := store.AppendWithPolicy(ctx, quiet, turns("theirs q", "theirs a"), policy); err != nil {
			t.Fatalf("AppendWithPolicy(quiet) error = %v", err)
		}

		const writers, rounds = 8, 5
		var wait sync.WaitGroup
		failures := make(chan error, writers*rounds)
		for writer := 0; writer < writers; writer++ {
			wait.Add(1)
			go func(writer int) {
				defer wait.Done()
				for round := 0; round < rounds; round++ {
					pair := turns(fmt.Sprintf("q%d.%d", writer, round), fmt.Sprintf("a%d.%d", writer, round))
					if err := store.AppendWithPolicy(ctx, busy, pair, policy); err != nil {
						failures <- err
					}
				}
			}(writer)
		}
		wait.Wait()
		close(failures)
		for err := range failures {
			t.Errorf("concurrent AppendWithPolicy() error = %v", err)
		}

		var rows int64
		if err := db.Raw("SELECT COUNT(*) FROM chat_memory_messages WHERE tenant_id = ?", busy.TenantID).Scan(&rows).Error; err != nil {
			t.Fatalf("count rows error = %v", err)
		}
		if rows != int64(policy.MaxMessages) {
			t.Errorf("stored rows = %d after %d appends, want the window of %d", rows, writers*rounds, policy.MaxMessages)
		}
		got, err := store.LoadWithPolicy(ctx, busy, policy)
		if err != nil {
			t.Fatalf("LoadWithPolicy(busy) error = %v", err)
		}
		if len(got) != policy.MaxMessages {
			t.Fatalf("window = %q, want %d turns", contentsOf(got), policy.MaxMessages)
		}
		// Each append wrote its pair in one statement, so a pair is never
		// split by another writer's: question then its own answer.
		for index := 0; index+1 < len(got); index += 2 {
			question, answer := got[index].Content, got[index+1].Content
			if !strings.HasPrefix(question, "q") || "a"+question[1:] != answer {
				t.Errorf("turns %d,%d = %q,%q, want a question and its own answer", index, index+1, question, answer)
			}
		}
		theirs, err := store.LoadWithPolicy(ctx, quiet, policy)
		if err != nil {
			t.Fatalf("LoadWithPolicy(quiet) error = %v", err)
		}
		if contentsOf(theirs) != "theirs q,theirs a" {
			t.Errorf("the other tenant's session = %q, want it untouched", contentsOf(theirs))
		}
	})
}

// A session id is whatever an end user's chat client sent. One that
// PostgreSQL's text columns refuse (a NUL, bytes that are not UTF-8) is kept
// under its digest, so the conversation works on both dialects and stays
// apart from the key with those bytes left out.
func TestChatMemoryAcceptsASessionKeyPostgresTextRefuses(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		ctx := context.Background()
		store := newChatMemory(t, db, nil)
		for name, key := range map[string]string{"nul": "chat\x00one", "not utf-8": "chat\xffone"} {
			session := ai.SessionKey{TenantID: "drv-chatmem-bytes", WorkflowID: "wf_bytes", SessionID: key}
			if err := store.Append(ctx, session, turns("hello "+name)); err != nil {
				t.Fatalf("Append(%s) error = %v", name, err)
			}
			if got, err := store.Load(ctx, session); err != nil || contentsOf(got) != "hello "+name {
				t.Errorf("Load(%s) = %q, %v; want its own turn", name, contentsOf(got), err)
			}
			stripped := session
			stripped.SessionID = "chatone"
			if got, _ := store.Load(ctx, stripped); len(got) != 0 {
				t.Errorf("Load(%s without the odd byte) = %q, want nothing", name, contentsOf(got))
			}
		}
		var stored []string
		if err := db.Raw("SELECT session_id FROM chat_memory_messages WHERE tenant_id = ?", "drv-chatmem-bytes").Scan(&stored).Error; err != nil {
			t.Fatalf("select session ids error = %v", err)
		}
		if len(stored) != 2 {
			t.Fatalf("stored session ids = %q, want two", stored)
		}
		for _, id := range stored {
			if !strings.HasPrefix(id, "sha256:") || !utf8.ValidString(id) || strings.ContainsRune(id, 0) {
				t.Errorf("stored session id %q, want a digest PostgreSQL accepts", id)
			}
		}
		if stored[0] == stored[1] {
			t.Errorf("two different keys share the digest %q", stored[0])
		}
	})
}

// DeleteLast past the session's length empties it, and a count of zero or
// less deletes nothing, as the in-process store does.
func TestChatMemoryDeleteLastBounds(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		ctx := context.Background()
		store := newChatMemory(t, db, nil)
		session := ai.SessionKey{TenantID: "drv-chatmem-bounds", WorkflowID: "wf_bounds", SessionID: "s"}
		if err := store.Append(ctx, session, turns("q1", "a1")); err != nil {
			t.Fatalf("Append() error = %v", err)
		}
		for _, count := range []int{0, -3} {
			if err := store.DeleteLast(ctx, session, count); err != nil {
				t.Fatalf("DeleteLast(%d) error = %v", count, err)
			}
		}
		if got, _ := store.Load(ctx, session); contentsOf(got) != "q1,a1" {
			t.Errorf("after DeleteLast(0) and DeleteLast(-3) = %q, want both turns", contentsOf(got))
		}
		if err := store.DeleteLast(ctx, session, 100); err != nil {
			t.Fatalf("DeleteLast(100) error = %v", err)
		}
		if got, _ := store.Load(ctx, session); len(got) != 0 {
			t.Errorf("after DeleteLast(100) = %q, want nothing", contentsOf(got))
		}
		if err := store.DeleteLast(ctx, session, 1); err != nil {
			t.Errorf("DeleteLast on an empty session error = %v, want nothing to do", err)
		}
		if err := store.DeleteLast(ctx, ai.SessionKey{TenantID: "t", SessionID: "s"}, 1); err == nil {
			t.Error("DeleteLast without a workflow succeeded, want it refused")
		}
	})
}

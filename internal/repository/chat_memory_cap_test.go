package repository_test

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/ai"
	"github.com/kilaslab/kilas-flow/internal/database"
	"github.com/kilaslab/kilas-flow/internal/repository"
)

func cappedChatMemory(t *testing.T, db *database.DB, limit int) *repository.GORMChatMemoryStore {
	t.Helper()
	store, err := repository.NewChatMemoryStore(db.DB, ai.Retention{}, nil, repository.WithMessagesPerTenant(limit))
	if err != nil {
		t.Fatalf("NewChatMemoryStore(limit %d) error = %v", limit, err)
	}
	return store
}

// storedSessions is what the table holds for one tenant: each conversation
// as "workflow/session=count", sorted, and the total.
func storedSessions(t *testing.T, db *database.DB, tenantID string) (string, int64) {
	t.Helper()
	var rows []struct {
		WorkflowID string
		SessionID  string
		Messages   int64
	}
	if err := db.Raw(`SELECT workflow_id, session_id, COUNT(*) AS messages FROM chat_memory_messages
		WHERE tenant_id = ? GROUP BY workflow_id, session_id`, tenantID).Scan(&rows).Error; err != nil {
		t.Fatalf("list stored sessions error = %v", err)
	}
	parts := make([]string, 0, len(rows))
	var total int64
	for _, row := range rows {
		parts = append(parts, fmt.Sprintf("%s/%s=%d", row.WorkflowID, row.SessionID, row.Messages))
		total += row.Messages
	}
	sort.Strings(parts)
	return strings.Join(parts, ","), total
}

func appendTurns(t *testing.T, store *repository.GORMChatMemoryStore, session ai.SessionKey, contents ...string) {
	t.Helper()
	if err := store.AppendWithPolicy(context.Background(), session, turns(contents...), ai.Retention{MaxMessages: 100}); err != nil {
		t.Fatalf("AppendWithPolicy(%s) error = %v", session.SessionID, err)
	}
}

// A tenant may fill its cap exactly. One message past it evicts the
// conversation written least recently, whole, and never the one being
// written; a conversation the tenant wrote to again is recent again.
func TestChatMemoryTenantCapEvictsTheLeastRecentlyWrittenConversation(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		ctx := context.Background()
		store := cappedChatMemory(t, db, 6)
		tenant := "drv-chatmem-cap"
		key := func(workflowID, sessionID string) ai.SessionKey {
			return ai.SessionKey{TenantID: tenant, WorkflowID: workflowID, SessionID: sessionID}
		}

		appendTurns(t, store, key("wf_a", "s1"), "q1", "a1")
		appendTurns(t, store, key("wf_b", "s2"), "q2", "a2")
		appendTurns(t, store, key("wf_a", "s3"), "q3", "a3")
		if got, total := storedSessions(t, db, tenant); total != 6 || got != "wf_a/s1=2,wf_a/s3=2,wf_b/s2=2" {
			t.Fatalf("exactly at the cap = %q (%d), want all three conversations kept", got, total)
		}

		// s1 is written again: 8 messages, two over. s1 is now the newest, so
		// s2 (older than s3) goes, whole, and the tenant is back at 6.
		appendTurns(t, store, key("wf_a", "s1"), "q1b", "a1b")
		if got, total := storedSessions(t, db, tenant); total != 6 || got != "wf_a/s1=4,wf_a/s3=2" {
			t.Fatalf("two over the cap = %q (%d), want s2 evicted", got, total)
		}
		if gone, err := store.Load(ctx, key("wf_b", "s2")); err != nil || len(gone) != 0 {
			t.Errorf("evicted s2 = %q, %v; want nothing", contentsOf(gone), err)
		}
		if kept, err := store.Load(ctx, key("wf_a", "s1")); err != nil || contentsOf(kept) != "q1,a1,q1b,a1b" {
			t.Errorf("s1 = %q, %v; want its whole history", contentsOf(kept), err)
		}

		// cap+1: one message more. The least recently written other
		// conversation is now s3, and it goes whole even though one message
		// would have made room: a conversation is kept or forgotten as a unit.
		appendTurns(t, store, key("wf_a", "s1"), "q1c")
		if got, total := storedSessions(t, db, tenant); total != 5 || got != "wf_a/s1=5" {
			t.Fatalf("one over the cap = %q (%d), want s3 evicted whole", got, total)
		}

		// A new conversation at the cap evicts the old one rather than being
		// refused: the agent keeps answering.
		appendTurns(t, store, key("wf_c", "s4"), "q4", "a4")
		if got, total := storedSessions(t, db, tenant); total != 2 || got != "wf_c/s4=2" {
			t.Fatalf("a new conversation past the cap = %q (%d), want only it kept", got, total)
		}
	})
}

// Past a cap of 100 or more, eviction goes a hundredth of the cap below it,
// so a tenant sitting at its cap pays for finding the oldest conversations
// once per hundredth written rather than on every turn.
func TestChatMemoryTenantCapEvictsAHundredthBelowALargeCap(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		store := cappedChatMemory(t, db, 200)
		tenant := "drv-chatmem-cap-margin"
		key := func(index int) ai.SessionKey {
			return ai.SessionKey{TenantID: tenant, WorkflowID: "wf_margin", SessionID: fmt.Sprintf("s%03d", index)}
		}
		for index := 1; index <= 100; index++ {
			appendTurns(t, store, key(index), "q", "a")
		}
		if _, total := storedSessions(t, db, tenant); total != 200 {
			t.Fatalf("at the cap the tenant holds %d, want 200", total)
		}
		// 202: two over. The two oldest conversations go, to 198.
		appendTurns(t, store, key(101), "q", "a")
		got, total := storedSessions(t, db, tenant)
		if total != 198 || strings.Contains(got, "/s001=") || strings.Contains(got, "/s002=") || !strings.Contains(got, "/s003=") {
			t.Fatalf("two over a cap of 200 = %d, want 198 with s001 and s002 evicted first", total)
		}
		// Back up to the cap without evicting anything.
		appendTurns(t, store, key(102), "q", "a")
		if _, total := storedSessions(t, db, tenant); total != 200 {
			t.Errorf("after one more conversation the tenant holds %d, want 200 with nothing evicted", total)
		}
	})
}

// A conversation that alone holds more than the cap is never evicted to make
// room for its own write; its oldest turns go instead, so the cap is the
// widest window a tenant gets.
func TestChatMemoryTenantCapTrimsASessionLargerThanTheCap(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		ctx := context.Background()
		store := cappedChatMemory(t, db, 4)
		session := ai.SessionKey{TenantID: "drv-chatmem-cap-wide", WorkflowID: "wf_wide", SessionID: "s"}
		appendTurns(t, store, session, "q1", "a1", "q2", "a2", "q3", "a3")
		got, err := store.LoadWithPolicy(ctx, session, ai.Retention{MaxMessages: 100})
		if err != nil {
			t.Fatalf("LoadWithPolicy() error = %v", err)
		}
		if contentsOf(got) != "q2,a2,q3,a3" {
			t.Errorf("window = %q, want the newest four turns", contentsOf(got))
		}
		if _, total := storedSessions(t, db, session.TenantID); total != 4 {
			t.Errorf("stored = %d, want the cap of 4", total)
		}
	})
}

// Tenants share the table and the deployment's cap, never each other's
// allowance: the same workflow and session ids under two tenants are two
// conversations, one tenant's writes past its cap evict only its own, and
// the other's count is not changed by them.
func TestChatMemoryTenantCapIsPerTenant(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		ctx := context.Background()
		store := cappedChatMemory(t, db, 4)
		a := func(sessionID string) ai.SessionKey {
			return ai.SessionKey{TenantID: "drv-chatmem-cap-a", WorkflowID: "wf_shared", SessionID: sessionID}
		}
		b := func(sessionID string) ai.SessionKey {
			return ai.SessionKey{TenantID: "drv-chatmem-cap-b", WorkflowID: "wf_shared", SessionID: sessionID}
		}

		// B writes first, so its conversations are the oldest in the table.
		appendTurns(t, store, b("s1"), "b1", "b1a")
		appendTurns(t, store, b("s2"), "b2", "b2a")
		appendTurns(t, store, a("s1"), "a1", "a1a")
		appendTurns(t, store, a("s2"), "a2", "a2a")
		// A at its cap of 4 beside B's 4: nothing is evicted, so B's rows do
		// not count against A.
		if got, total := storedSessions(t, db, "drv-chatmem-cap-a"); total != 4 {
			t.Fatalf("tenant A = %q (%d), want 4 with B's 4 beside it", got, total)
		}

		// A goes past its cap three times over. Only A's conversations go,
		// even though B's are older than any of them.
		for round := 3; round <= 5; round++ {
			appendTurns(t, store, a(fmt.Sprintf("s%d", round)), "a", "aa")
		}
		if got, total := storedSessions(t, db, "drv-chatmem-cap-a"); total != 4 || got != "wf_shared/s4=2,wf_shared/s5=2" {
			t.Errorf("tenant A = %q (%d), want its two newest conversations", got, total)
		}
		if got, total := storedSessions(t, db, "drv-chatmem-cap-b"); total != 4 || got != "wf_shared/s1=2,wf_shared/s2=2" {
			t.Errorf("tenant B = %q (%d), want both its conversations untouched", got, total)
		}
		if got, err := store.Load(ctx, b("s1")); err != nil || contentsOf(got) != "b1,b1a" {
			t.Errorf("tenant B s1 = %q, %v; want its own turns", contentsOf(got), err)
		}
		// A's s1 was evicted; B's conversation of the same ids is not A's to
		// read now that A has none.
		if got, err := store.Load(ctx, a("s1")); err != nil || len(got) != 0 {
			t.Errorf("tenant A s1 = %q, %v; want nothing", contentsOf(got), err)
		}
	})
}

// The operator's limits.maxChatMemoryMessages replaces the deployment's cap
// for that tenant alone, lower or higher, and is read on the write itself.
func TestChatMemoryTenantCapFollowsTheTenantsPlan(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		store := cappedChatMemory(t, db, 4)
		small := limitedTenant(t, db, "drv-chatmem-plan-small", `{"limits":{"maxChatMemoryMessages":2}}`)
		large := limitedTenant(t, db, "drv-chatmem-plan-large", `{"limits":{"maxChatMemoryMessages":8}}`)
		plain := limitedTenant(t, db, "drv-chatmem-plan-none", `{"limits":{"maxChatMemoryMessages":0}}`)

		for _, tenant := range []string{small.ID, large.ID, plain.ID} {
			for index := 1; index <= 5; index++ {
				appendTurns(t, store, ai.SessionKey{TenantID: tenant, WorkflowID: "wf_plan", SessionID: fmt.Sprintf("s%d", index)}, "q", "a")
			}
		}
		for tenant, want := range map[string]int64{small.ID: 2, large.ID: 8, plain.ID: 4} {
			if got, total := storedSessions(t, db, tenant); total != want {
				t.Errorf("tenant %s holds %q (%d), want %d", tenant, got, total, want)
			}
		}

		// Lowered live: the next write applies it, evicting as many of the
		// oldest conversations as it takes.
		limitedTenant(t, db, large.ID, `{"limits":{"maxChatMemoryMessages":3}}`)
		appendTurns(t, store, ai.SessionKey{TenantID: large.ID, WorkflowID: "wf_plan", SessionID: "s6"}, "q")
		if got, total := storedSessions(t, db, large.ID); total != 3 || got != "wf_plan/s5=2,wf_plan/s6=1" {
			t.Errorf("after lowering the plan to 3 the tenant holds %q (%d), want s5 and s6", got, total)
		}
	})
}

// Writers of two tenants race. Each append is checked against its tenant's
// cap one at a time, so no tenant is ever seen above its cap, every append
// succeeds, and each ends exactly at its cap holding whole conversations.
func TestChatMemoryTenantCapHoldsUnderConcurrentWriters(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		ctx := context.Background()
		const limit, writers, rounds = 10, 8, 6
		store := cappedChatMemory(t, db, limit)
		tenants := []string{"drv-chatmem-cap-race-a", "drv-chatmem-cap-race-b"}

		var wait sync.WaitGroup
		failures := make(chan error, len(tenants)*writers*rounds*2)
		for _, tenant := range tenants {
			for writer := 0; writer < writers; writer++ {
				wait.Add(1)
				go func(tenant string, writer int) {
					defer wait.Done()
					for round := 0; round < rounds; round++ {
						session := ai.SessionKey{TenantID: tenant, WorkflowID: "wf_race", SessionID: fmt.Sprintf("w%d-r%d", writer, round)}
						if err := store.AppendWithPolicy(ctx, session, turns("q", "a"), ai.Retention{}); err != nil {
							failures <- fmt.Errorf("append %s/%s: %w", tenant, session.SessionID, err)
							continue
						}
						var held int64
						if err := db.Raw("SELECT COUNT(*) FROM chat_memory_messages WHERE tenant_id = ?", tenant).Scan(&held).Error; err != nil {
							failures <- err
							continue
						}
						if held > limit {
							failures <- fmt.Errorf("tenant %s seen holding %d messages, over its cap of %d", tenant, held, limit)
						}
					}
				}(tenant, writer)
			}
		}
		wait.Wait()
		close(failures)
		for err := range failures {
			t.Error(err)
		}
		for _, tenant := range tenants {
			got, total := storedSessions(t, db, tenant)
			if total != limit {
				t.Errorf("tenant %s ends at %d (%q), want exactly its cap of %d", tenant, total, got, limit)
			}
			for _, part := range strings.Split(got, ",") {
				if !strings.HasSuffix(part, "=2") {
					t.Errorf("tenant %s keeps %q, want only whole conversations", tenant, part)
				}
			}
		}
	})
}

// The store refuses to be built unbounded.
func TestChatMemoryTenantCapMustBePositive(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		for _, limit := range []int{0, -1} {
			if _, err := repository.NewChatMemoryStore(db.DB, ai.Retention{}, nil, repository.WithMessagesPerTenant(limit)); err == nil {
				t.Errorf("NewChatMemoryStore(limit %d) succeeded, want it refused", limit)
			}
		}
		if _, err := repository.NewChatMemoryStore(db.DB, ai.Retention{}, nil); err != nil {
			t.Errorf("NewChatMemoryStore() with the default cap error = %v", err)
		}
	})
}

package repository

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"gorm.io/gorm"
	"gorm.io/gorm/schema"

	"github.com/kilaslab/kilas-flow/internal/ai"
)

// chatMemoryMessageModel is one turn of one agent conversation (migration
// 000046). The window is read by id, newest first, so id order is turn order.
type chatMemoryMessageModel struct {
	ID         uint      `gorm:"primaryKey;autoIncrement"`
	TenantID   string    `gorm:"not null;size:64;index:idx_chat_memory_messages_session,priority:1"`
	WorkflowID string    `gorm:"not null;size:64;index:idx_chat_memory_messages_session,priority:2"`
	SessionID  string    `gorm:"not null;size:255;index:idx_chat_memory_messages_session,priority:3"`
	Message    string    `gorm:"not null"`
	CreatedAt  time.Time `gorm:"not null"`
	ExpiresAt  time.Time `gorm:"not null;index:idx_chat_memory_messages_expires"`
}

func (chatMemoryMessageModel) TableName(namer schema.Namer) string {
	return namer.TableName("chat_memory_messages")
}

// maxStoredSessionID is the session_id column's width on PostgreSQL. A longer
// key is stored as its digest rather than refused: the in-process store took
// any length, and a conversation keyed by a long chat id must not start
// failing because the store moved into a database.
const maxStoredSessionID = 255

// DefaultChatMemoryPruneBatch bounds how many expired turns one sweep deletes
// per statement, so a sweep after a long outage does not hold the write lock
// for the whole backlog at once.
const DefaultChatMemoryPruneBatch = 1000

// GORMChatMemoryStore keeps agent conversations in the product's own
// database: the durable counterpart of ai.BufferMemory, with the same
// windowing (the newest MaxMessages turns, none older than MaxAge) and the
// same key (tenant, workflow, session).
//
// The tenant and the workflow are part of every statement, never only the
// session: a session id is whatever an end user's chat client sent, and it must
// not be enough to read somebody else's conversation.
type GORMChatMemoryStore struct {
	db        *gorm.DB
	retention ai.Retention
	now       func() time.Time
	// messagesPerTenant bounds the rows one tenant holds across all its
	// workflows and sessions; a tenant's limits.maxChatMemoryMessages
	// replaces it for that tenant. See enforceTenantLimit.
	messagesPerTenant int
}

var _ ai.ManagedMemory = (*GORMChatMemoryStore)(nil)

// DefaultChatMemoryMessagesPerTenant is the deployment's bound on how many
// agent-memory messages one tenant keeps in the database when
// ai.max_memory_messages_per_tenant is not set. A hundred thousand is room
// for 2,500 conversations kept at Simple Memory's default window of 40
// messages, or ten thousand at n8n's five exchanges; the config package
// repeats the number as its default.
const DefaultChatMemoryMessagesPerTenant = 100_000

// ChatMemoryOption carries a deployment decision the durable memory needs.
type ChatMemoryOption func(*GORMChatMemoryStore)

// WithMessagesPerTenant bounds how many messages one tenant's conversations
// may hold in the table, across every workflow and session. The bound must be
// positive: the store refuses to be built unbounded, because the session ids
// that create rows come from end users' chat clients.
func WithMessagesPerTenant(limit int) ChatMemoryOption {
	return func(store *GORMChatMemoryStore) { store.messagesPerTenant = limit }
}

// NewChatMemoryStore constructs the durable memory. A zero retention means
// ai.DefaultRetention; a nil clock uses the system one, and tests supply their
// own so age-based expiry is deterministic. Without WithMessagesPerTenant a
// tenant keeps at most DefaultChatMemoryMessagesPerTenant messages.
func NewChatMemoryStore(db *gorm.DB, retention ai.Retention, now func() time.Time, options ...ChatMemoryOption) (*GORMChatMemoryStore, error) {
	normalized, err := retention.Normalized()
	if err != nil {
		return nil, err
	}
	if now == nil {
		now = func() time.Time { return time.Now().UTC() }
	}
	store := &GORMChatMemoryStore{db: db, retention: normalized, now: now, messagesPerTenant: DefaultChatMemoryMessagesPerTenant}
	for _, option := range options {
		option(store)
	}
	if store.messagesPerTenant <= 0 {
		return nil, fmt.Errorf("agent memory: messages per tenant %d must be positive", store.messagesPerTenant)
	}
	return store, nil
}

// Load returns the retained window of a session under the store's own bounds.
func (store *GORMChatMemoryStore) Load(ctx context.Context, session ai.SessionKey) ([]ai.Message, error) {
	return store.LoadWithPolicy(ctx, session, ai.Retention{})
}

// LoadWithPolicy returns the retained window of a session under one memory
// node's bounds. A zero bound means the store's own.
func (store *GORMChatMemoryStore) LoadWithPolicy(ctx context.Context, session ai.SessionKey, retention ai.Retention) ([]ai.Message, error) {
	effective, err := store.effective(retention)
	if err != nil {
		return nil, err
	}
	rows, err := store.window(ctx, session, effective.MaxMessages, store.now().UTC().Add(-effective.MaxAge))
	if err != nil {
		return nil, err
	}
	messages := make([]ai.Message, 0, len(rows))
	for _, row := range rows {
		var message ai.Message
		if err := json.Unmarshal([]byte(row.Message), &message); err != nil {
			return nil, fmt.Errorf("read agent memory: a stored turn is not valid JSON: %w", err)
		}
		messages = append(messages, message)
	}
	// The same rule BufferMemory applies after trimming: a window that opens
	// with a tool result, or with an assistant turn waiting for one, is not a
	// conversation any provider accepts.
	for index, message := range messages {
		if message.OpensATurn() {
			return messages[index:], nil
		}
	}
	return nil, nil
}

// window reads the newest limit turns written after cutoff, oldest first.
func (store *GORMChatMemoryStore) window(ctx context.Context, session ai.SessionKey, limit int, cutoff time.Time) ([]chatMemoryMessageModel, error) {
	if !session.Valid() {
		return nil, fmt.Errorf("memory needs a tenant, workflow, and session")
	}
	var rows []chatMemoryMessageModel
	err := store.scoped(store.db.WithContext(ctx), session).
		Where("created_at > ?", cutoff).
		Order("id DESC").
		Limit(limit).
		Find(&rows).Error
	if err != nil {
		return nil, fmt.Errorf("read agent memory: %w", err)
	}
	for left, right := 0, len(rows)-1; left < right; left, right = left+1, right-1 {
		rows[left], rows[right] = rows[right], rows[left]
	}
	return rows, nil
}

// Append records new turns under the store's own bounds.
func (store *GORMChatMemoryStore) Append(ctx context.Context, session ai.SessionKey, messages []ai.Message) error {
	return store.AppendWithPolicy(ctx, session, messages, ai.Retention{})
}

// AppendWithPolicy records new turns and trims the session to the node's
// bounds in the same transaction, so the table holds a window per session
// rather than a log, which is what the in-process store has always kept.
//
// Each turn carries the moment it stops being retained under this node's
// maximum age. The background sweep deletes by that column alone, so a
// session nobody touches again still goes on the schedule its node set.
func (store *GORMChatMemoryStore) AppendWithPolicy(ctx context.Context, session ai.SessionKey, messages []ai.Message, retention ai.Retention) error {
	if !session.Valid() {
		return fmt.Errorf("memory needs a tenant, workflow, and session")
	}
	effective, err := store.effective(retention)
	if err != nil {
		return err
	}
	if len(messages) == 0 {
		return nil
	}
	at := store.now().UTC()
	rows := make([]chatMemoryMessageModel, 0, len(messages))
	for _, message := range messages {
		encoded, err := json.Marshal(message)
		if err != nil {
			return fmt.Errorf("write agent memory: %w", err)
		}
		rows = append(rows, chatMemoryMessageModel{
			TenantID:   session.TenantID,
			WorkflowID: session.WorkflowID,
			SessionID:  storedSessionID(session.SessionID),
			Message:    string(encoded),
			CreatedAt:  at,
			ExpiresAt:  at.Add(effective.MaxAge),
		})
	}
	return store.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		limit, err := store.tenantMessageLimit(tx, session.TenantID)
		if err != nil {
			return err
		}
		// Taken before the insert and held to commit, so the tenant's writes
		// are checked against the cap one at a time on every process. Every
		// append takes the tenant lock before the conversation's lock, and
		// DeleteLast takes only the conversation's, so no two transactions
		// wait on each other in opposite orders.
		if _, err := lockTenantQuota(tx, quotaLockChatMemory, session.TenantID, true); err != nil {
			return fmt.Errorf("write agent memory: %w", err)
		}
		if err := lockChatSession(tx, session); err != nil {
			return fmt.Errorf("write agent memory: %w", err)
		}
		if err := tx.Create(&rows).Error; err != nil {
			return fmt.Errorf("write agent memory: %w", err)
		}
		if err := store.trim(tx, session, effective, at); err != nil {
			return err
		}
		return store.enforceTenantLimit(tx, session, limit)
	})
}

// tenantMessageLimit is the tenant's limits.maxChatMemoryMessages when the
// operator set one, otherwise the deployment's bound. Read through tx, like
// every other quota, so a PATCH holds on the next write in every process.
func (store *GORMChatMemoryStore) tenantMessageLimit(tx *gorm.DB, tenantID string) (int, error) {
	limits, err := tenantLimitsIn(tx, tenantID)
	if err != nil {
		return 0, fmt.Errorf("write agent memory: %w", err)
	}
	if limit := limits.ChatMemoryMessages(); limit > 0 {
		return limit, nil
	}
	return store.messagesPerTenant, nil
}

// chatMemoryEvictionBatch is how many of a tenant's conversations one
// eviction statement looks at. An append past the cap by a turn or two needs
// one; a cap lowered far below what a tenant holds needs several rounds.
const chatMemoryEvictionBatch = 500

// enforceTenantLimit brings the tenant back to at most limit messages after a
// write, inside the writing transaction: a write that takes the tenant past
// limit evicts until it holds at most limit-limit/100.
//
// It evicts whole conversations, least recently written first (the session
// whose newest turn is oldest), the way the in-process store evicts its least
// recently touched session. A conversation is remembered or forgotten as a
// unit: half of one would be a window that opens mid-exchange. Refusing the
// write instead would let any end user who can pick session ids fill the
// tenant's quota and then fail every agent turn the tenant runs; evicting
// costs an idle conversation its history, which age expiry would take anyway.
//
// The session being written is never evicted to make room for itself. If it
// alone holds more than the cap (a node window wider than a small plan), its
// own oldest turns go, so the cap is also the widest window the tenant gets.
//
// Every statement names the tenant, so one tenant's volume never counts
// against, reads or evicts another's.
func (store *GORMChatMemoryStore) enforceTenantLimit(tx *gorm.DB, session ai.SessionKey, limit int) error {
	table := tx.NamingStrategy.TableName("chat_memory_messages")
	fresh := func() *gorm.DB { return tx.Session(&gorm.Session{NewDB: true}).Table(table) }

	// A bounded probe first: stop at the (limit+1)-th row rather than count
	// the tenant, so a tenant under its cap pays an index walk of at most
	// its own size and the common append never sorts or aggregates.
	var probe []uint
	if err := fresh().Select("id").Where("tenant_id = ?", session.TenantID).
		Limit(1).Offset(limit).Pluck("id", &probe).Error; err != nil {
		return fmt.Errorf("bound agent memory: %w", err)
	}
	if len(probe) == 0 {
		return nil
	}
	var held int64
	if err := fresh().Where("tenant_id = ?", session.TenantID).Count(&held).Error; err != nil {
		return fmt.Errorf("bound agent memory: %w", err)
	}
	// Past the cap, evict down to the cap less a hundredth of it: finding
	// the least recently written conversations groups the tenant's whole
	// share of the table, and doing that on every turn of a tenant sitting at
	// its cap would cost each of those turns a full aggregate. With the
	// margin it runs once per hundredth of the cap written. A cap under 100
	// has no margin and is held exactly.
	excess := held - int64(limit-limit/100)
	current := storedSessionID(session.SessionID)
	for excess > 0 {
		var oldest []struct {
			WorkflowID string
			SessionID  string
			Messages   int64
			Newest     uint
		}
		if err := fresh().
			Select("workflow_id, session_id, COUNT(*) AS messages, MAX(id) AS newest").
			Where("tenant_id = ?", session.TenantID).
			Where("NOT (workflow_id = ? AND session_id = ?)", session.WorkflowID, current).
			Group("workflow_id, session_id").
			Order("newest ASC").
			Limit(chatMemoryEvictionBatch).
			Scan(&oldest).Error; err != nil {
			return fmt.Errorf("bound agent memory: %w", err)
		}
		if len(oldest) == 0 {
			break
		}
		for _, victim := range oldest {
			if excess <= 0 {
				break
			}
			deleted := tx.Where("tenant_id = ? AND workflow_id = ? AND session_id = ?",
				session.TenantID, victim.WorkflowID, victim.SessionID).Delete(&chatMemoryMessageModel{})
			if deleted.Error != nil {
				return fmt.Errorf("bound agent memory: %w", deleted.Error)
			}
			excess -= deleted.RowsAffected
		}
	}
	if excess <= 0 {
		return nil
	}
	// Only the session being written is left, and it alone is over the cap:
	// keep its newest limit turns, by the same boundary trim uses.
	boundary := store.scoped(fresh(), session).Select("id").Order("id DESC").Limit(1).Offset(limit - 1)
	if err := store.scoped(tx, session).Where("id < (?)", boundary).
		Delete(&chatMemoryMessageModel{}).Error; err != nil {
		return fmt.Errorf("bound agent memory: %w", err)
	}
	return nil
}

// trim deletes the turns of one session that fall outside its window: older
// than the maximum age, or behind the newest MaxMessages.
func (store *GORMChatMemoryStore) trim(tx *gorm.DB, session ai.SessionKey, retention ai.Retention, at time.Time) error {
	if err := store.scoped(tx, session).Where("created_at <= ?", at.Add(-retention.MaxAge)).
		Delete(&chatMemoryMessageModel{}).Error; err != nil {
		return fmt.Errorf("trim agent memory: %w", err)
	}
	// The id of the oldest turn still inside the window; everything below it
	// goes. A session shorter than the window has no such row, the subquery
	// is NULL, and the comparison deletes nothing on either dialect.
	table := tx.NamingStrategy.TableName("chat_memory_messages")
	boundary := store.scoped(tx.Session(&gorm.Session{NewDB: true}).Table(table), session).
		Select("id").Order("id DESC").Limit(1).Offset(retention.MaxMessages - 1)
	if err := store.scoped(tx, session).Where("id < (?)", boundary).
		Delete(&chatMemoryMessageModel{}).Error; err != nil {
		return fmt.Errorf("trim agent memory: %w", err)
	}
	return nil
}

// DeleteLast removes the newest count turns of a session.
func (store *GORMChatMemoryStore) DeleteLast(ctx context.Context, session ai.SessionKey, count int) error {
	if !session.Valid() {
		return fmt.Errorf("memory needs a tenant, workflow, and session")
	}
	if count <= 0 {
		return nil
	}
	return store.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := lockChatSession(tx, session); err != nil {
			return fmt.Errorf("delete agent memory: %w", err)
		}
		var ids []uint
		if err := store.scoped(tx.Model(&chatMemoryMessageModel{}), session).
			Order("id DESC").Limit(count).Pluck("id", &ids).Error; err != nil {
			return fmt.Errorf("delete agent memory: %w", err)
		}
		if len(ids) == 0 {
			return nil
		}
		if err := store.scoped(tx, session).Where("id IN ?", ids).Delete(&chatMemoryMessageModel{}).Error; err != nil {
			return fmt.Errorf("delete agent memory: %w", err)
		}
		return nil
	})
}

// Clear removes every turn of a session.
func (store *GORMChatMemoryStore) Clear(ctx context.Context, session ai.SessionKey) error {
	if !session.Valid() {
		return fmt.Errorf("memory needs a tenant, workflow, and session")
	}
	if err := store.scoped(store.db.WithContext(ctx), session).Delete(&chatMemoryMessageModel{}).Error; err != nil {
		return fmt.Errorf("clear agent memory: %w", err)
	}
	return nil
}

// PruneExpired deletes every turn whose node's maximum age has passed, in
// batches, and reports how many it removed. Several processes may sweep the
// same database at once: each batch re-states the cutoff in its DELETE, so a
// batch another process already took removes nothing and the loser stops.
func (store *GORMChatMemoryStore) PruneExpired(ctx context.Context, batch int) (int64, error) {
	if batch <= 0 {
		batch = DefaultChatMemoryPruneBatch
	}
	// Fixed once, so a long sweep cannot chase a moving cutoff.
	cutoff := store.now().UTC()
	var total int64
	for {
		if err := ctx.Err(); err != nil {
			return total, err
		}
		var ids []uint
		if err := store.db.WithContext(ctx).Model(&chatMemoryMessageModel{}).
			Where("expires_at <= ?", cutoff).Order("id").Limit(batch).Pluck("id", &ids).Error; err != nil {
			return total, fmt.Errorf("prune agent memory: %w", err)
		}
		if len(ids) == 0 {
			return total, nil
		}
		deleted := store.db.WithContext(ctx).Where("id IN ? AND expires_at <= ?", ids, cutoff).Delete(&chatMemoryMessageModel{})
		if deleted.Error != nil {
			return total, fmt.Errorf("prune agent memory: %w", deleted.Error)
		}
		total += deleted.RowsAffected
		if deleted.RowsAffected == 0 || len(ids) < batch {
			return total, nil
		}
	}
}

// effective is a node's bounds with every unset one taken from the store.
func (store *GORMChatMemoryStore) effective(retention ai.Retention) (ai.Retention, error) {
	if retention.MaxMessages < 0 || retention.MaxAge < 0 {
		return ai.Retention{}, fmt.Errorf("memory retention bounds must not be negative")
	}
	if retention.MaxMessages == 0 {
		retention.MaxMessages = store.retention.MaxMessages
	}
	if retention.MaxAge == 0 {
		retention.MaxAge = store.retention.MaxAge
	}
	return retention, nil
}

// scoped narrows a statement to one conversation. Every read and write here
// goes through it, which is what keeps the tenant and the workflow in the
// predicate however the session id was chosen.
func (store *GORMChatMemoryStore) scoped(db *gorm.DB, session ai.SessionKey) *gorm.DB {
	return db.Where("tenant_id = ? AND workflow_id = ? AND session_id = ?",
		session.TenantID, session.WorkflowID, storedSessionID(session.SessionID))
}

// chatSessionLock is the first key of the PostgreSQL advisory lock that
// serialises the writes to one conversation (see lockTenantQuota for the
// other classes in the same space).
const chatSessionLock int32 = 0x4b460004

// lockChatSession serialises the appends and deletions of one conversation
// across every process sharing the database, until tx ends.
//
// Without it, two turns of one session written at once on PostgreSQL break
// the window two ways. Each transaction trims against its own snapshot, so
// neither sees the other's rows and the session ends above its maximum; and
// the sequence hands out ids row by row as concurrent inserts ask, so one
// turn's question and answer can be numbered around another turn's, and the
// window read back by id pairs a question with someone else's answer. Held
// from before the insert to commit, the lock makes the next writer's insert
// draw later ids and its trim (a new statement under READ COMMITTED) see the
// rows the previous writer kept. On SQLite the store runs on one connection,
// so the transaction already excludes every other writer.
//
// The second key is a digest computed here, not hashtext over the raw ids:
// a tenant or workflow id PostgreSQL's text type refuses must not fail the
// lock. A collision costs a wait between two conversations, never a wrong
// window.
func lockChatSession(tx *gorm.DB, session ai.SessionKey) error {
	if !isPostgres(tx) {
		return nil
	}
	sum := sha256.Sum256([]byte(tablePrefix(tx) + "\x00" + session.TenantID + "\x00" + session.WorkflowID + "\x00" + storedSessionID(session.SessionID)))
	if err := tx.Exec("SELECT pg_advisory_xact_lock(?::integer, hashtext(?))", chatSessionLock, hex.EncodeToString(sum[:])).Error; err != nil {
		return fmt.Errorf("lock conversation: %w", err)
	}
	return nil
}

// storedSessionID is the session key as the column holds it: as given when it
// fits, otherwise a digest, which is as unique as the key for any practical
// purpose and always the same for the same key.
//
// A key PostgreSQL's text columns refuse — one holding a NUL, which JSON can
// carry as \u0000, or bytes that are not UTF-8 — is stored as its digest too.
// SQLite takes either, so without this a chat whose session id came from an
// end user would work on one dialect and fail every turn on the other.
func storedSessionID(sessionID string) string {
	if len(sessionID) <= maxStoredSessionID && utf8.ValidString(sessionID) && !strings.ContainsRune(sessionID, 0) {
		return sessionID
	}
	sum := sha256.Sum256([]byte(sessionID))
	return "sha256:" + hex.EncodeToString(sum[:])
}

// deleteChatMemory removes one workflow's conversations, inside the
// transaction that deletes the workflow: a deleted workflow will never answer
// another turn, and its users' words should not outlive it.
func deleteChatMemory(tx *gorm.DB, tenantID, workflowID string) error {
	if err := tx.Where("tenant_id = ? AND workflow_id = ?", tenantID, workflowID).Delete(&chatMemoryMessageModel{}).Error; err != nil {
		return fmt.Errorf("delete agent memory: %w", err)
	}
	return nil
}

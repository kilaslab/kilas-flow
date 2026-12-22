package repository

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"gorm.io/gorm"
	"gorm.io/gorm/schema"
)

// executionWakeBaseName is the unprefixed LISTEN/NOTIFY channel executions
// are queued on. The channel a listener subscribes to always carries the
// table prefix (see ExecutionWakeChannel); the base name never goes on the
// wire by itself.
const executionWakeBaseName = "execution_wake"

// ExecutionWakeChannel derives the PostgreSQL LISTEN/NOTIFY channel for
// queued executions from the configured table prefix, so two prefixed
// installs sharing one database do not wake each other's workers.
//
// Advisory locks are per-database rather than per-schema, so any future
// single-scheduler election must key its pg_advisory_lock the same way —
// from this prefix — for the same reason.
func ExecutionWakeChannel(tablePrefix string) string {
	return tablePrefix + executionWakeBaseName
}

// ExecutionWake is one queued-execution notification: identifiers only, never
// the row. PostgreSQL caps a NOTIFY payload at roughly 8000 bytes; a tenant
// and an execution ID are tens of bytes. A woken worker must re-read the row
// through ClaimNext rather than trusting the payload — the execution may
// already be claimed, cancelled, or gone by the time the notification lands.
type ExecutionWake struct {
	TenantID    string `json:"tenant_id"`
	ExecutionID string `json:"execution_id"`
}

// executionWakePayload encodes a queued execution as a NOTIFY payload.
func executionWakePayload(tenantID, executionID string) (string, error) {
	out, err := json.Marshal(ExecutionWake{TenantID: tenantID, ExecutionID: executionID})
	if err != nil {
		return "", fmt.Errorf("encode execution wake payload: %w", err)
	}
	return string(out), nil
}

// parseExecutionWake decodes a NOTIFY payload. A malformed payload drops the
// notification, never the listener: the sender is always this package, so a
// payload that does not decode is a bug to report, not a reason to stop
// waking workers.
func parseExecutionWake(payload string) (ExecutionWake, error) {
	var wake ExecutionWake
	if err := json.Unmarshal([]byte(payload), &wake); err != nil {
		return ExecutionWake{}, fmt.Errorf("decode execution wake payload: %w", err)
	}
	if wake.TenantID == "" || wake.ExecutionID == "" {
		return ExecutionWake{}, fmt.Errorf("decode execution wake payload: tenant and execution IDs are required")
	}
	return wake, nil
}

// wakeNotices tells the listening processes about queued executions, once each
// has been committed, off the path of the call that queued it.
//
// The notice used to be part of the enqueue transaction. PostgreSQL commits the
// transactions that notify one at a time for the whole server, each holding the
// line until its row is on disk, so every tenant's enqueue waited for every
// other's: with thirty-two callers most of the server's time went into that
// wait. A notice that is never sent, because the process died in between, costs
// the length of a poll.
type wakeNotices struct {
	mu      sync.Mutex
	waiting []string
	sending bool
}

const wakeNoticesWaiting = 10_000

// executionQueued announces a committed execution. It does nothing unless db is
// PostgreSQL: SQLite has no LISTEN/NOTIFY, and the engine's 100 ms poll remains
// the wake path there.
func (notices *wakeNotices) executionQueued(db *gorm.DB, tenantID, executionID string) {
	if !isPostgres(db) {
		return
	}
	payload, err := executionWakePayload(tenantID, executionID)
	if err != nil {
		slog.Error("encode the notice of a queued execution", "error", err)
		return
	}
	notices.mu.Lock()
	defer notices.mu.Unlock()
	// Past this many the database is not answering, and once it does, the poll
	// of every worker finds the runs as fast as their notices would arrive.
	if len(notices.waiting) < wakeNoticesWaiting {
		notices.waiting = append(notices.waiting, payload)
	}
	if !notices.sending {
		notices.sending = true
		go notices.send(db)
	}
}

// send sends what is waiting, together, until nothing is.
func (notices *wakeNotices) send(db *gorm.DB) {
	notify, channel := Notifier(db), ExecutionWakeChannel(tablePrefix(db))
	for {
		notices.mu.Lock()
		payloads := notices.waiting
		notices.waiting = nil
		if len(payloads) == 0 {
			notices.sending = false
			notices.mu.Unlock()
			return
		}
		notices.mu.Unlock()
		// database/sql has no error value for a pool that was closed, which is
		// what a process that is stopping meets here.
		if err := notify(channel, payloads); err != nil && !strings.Contains(err.Error(), "database is closed") {
			slog.Warn("a queued execution was not announced to other processes; their poll finds it", "executions", len(payloads), "error", err)
		}
	}
}

// tablePrefix reads the configured table prefix back off a GORM handle, the
// same value database.Open installed as the NamingStrategy. A handle built
// without one reads as no prefix, which is what every existing install has.
func tablePrefix(db *gorm.DB) string {
	if db == nil || db.Config == nil {
		return ""
	}
	if namer, ok := db.Config.NamingStrategy.(schema.NamingStrategy); ok {
		return namer.TablePrefix
	}
	return ""
}

// WatchExecutions LISTENs for queued executions and calls onWake for each
// notification, until ctx is done. It owns its own pgx.Conn built from the
// same DSN: a pooled connection cannot be parked on LISTEN, and taking one
// out of a pool sized for workers would quietly cost a worker a connection.
//
// The engine wires onWake to its existing Wake, so the worker loop keeps its
// current shape and the poll tick keeps working unchanged as the fallback: a
// dropped notification costs latency, never a stuck execution. Exactly one
// worker wakes per notification — the wake channel holds one send — which is
// right for a single queued execution; a burst beyond that waits at most one
// tick, which is cheaper than waking every worker to contend over the same
// rows SKIP LOCKED was added to separate.
//
// A lost listener connection reconnects with backoff and reports each drop
// to onError, so losing it is neither silent nor fatal. onError may be nil,
// in which case drops are retried without reporting; production wiring passes
// one. A malformed payload reports to onError and drops the notification,
// never the listener.
func WatchExecutions(ctx context.Context, dsn, prefix string, onWake func(ExecutionWake), onError func(error)) error {
	channel := ExecutionWakeChannel(prefix)
	// Validated by config, but a listener built by hand should not turn an
	// odd prefix into SQL text: pgx quotes the identifier.
	listen := "LISTEN " + pgx.Identifier{channel}.Sanitize()
	backoff := time.Second
	const maxBackoff = 30 * time.Second
	for {
		if err := watchExecutionsOnce(ctx, dsn, listen, channel, onWake, onError); err == nil {
			return nil
		} else if ctx.Err() != nil {
			return nil
		} else {
			select {
			case <-ctx.Done():
				return nil
			case <-time.After(backoff):
			}
			backoff *= 2
			if backoff > maxBackoff {
				backoff = maxBackoff
			}
		}
	}
}

// watchExecutionsOnce holds one listener connection until it drops. A nil
// error means ctx ended and the caller should stop, not reconnect.
func watchExecutionsOnce(ctx context.Context, dsn, listen, channel string, onWake func(ExecutionWake), onError func(error)) error {
	report := func(err error) {
		if onError != nil {
			onError(err)
		}
	}
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		if ctx.Err() != nil {
			return nil
		}
		report(fmt.Errorf("execution wake listener connect: %w", err))
		return err
	}
	defer conn.Close(context.Background())
	if _, err := conn.Exec(ctx, listen); err != nil {
		if ctx.Err() != nil {
			return nil
		}
		report(fmt.Errorf("execution wake listener listen: %w", err))
		return err
	}
	for {
		notification, err := conn.WaitForNotification(ctx)
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			report(fmt.Errorf("execution wake listener wait: %w", err))
			return err
		}
		if notification.Channel != channel {
			continue
		}
		wake, err := parseExecutionWake(notification.Payload)
		if err != nil {
			report(err)
			continue
		}
		onWake(wake)
	}
}

// isPostgres reports whether db runs on the PostgreSQL dialector. Exported
// for the rare caller that must branch on driver behaviour — for example a
// test asserting skip-locked SQL — rather than re-deriving the name check.
func isPostgres(db *gorm.DB) bool {
	return db != nil && db.Dialector != nil && strings.EqualFold(db.Dialector.Name(), "postgres")
}

// notifyTimeout is how long one statement of a Notifier may take.
const notifyTimeout = 5 * time.Second

// Notifier sends payloads to the processes listening on a channel, in their
// order and in as few statements as it can: each statement is a transaction
// with a commit of its own, and a run announces every node twice.
//
// PostgreSQL delivers equal payloads of one transaction once, and two equal
// ones are two events here (a model streams the same word again), so a payload
// that repeats starts another statement.
func Notifier(db *gorm.DB) func(channel string, payloads []string) error {
	send := func(channel string, payloads []string) error {
		encoded, err := json.Marshal(payloads)
		if err != nil {
			return err
		}
		// A transaction that notifies holds a lock every other such commit on
		// the server waits for, until its own commit is on disk. There is
		// nothing here to keep, so it does not wait for the disk.
		//
		// Bounded, because the callers send one statement at a time: on a
		// connection that died without a word, the kernel gives up after a
		// quarter of an hour, and every later notice would wait for that.
		ctx, cancel := context.WithTimeout(context.Background(), notifyTimeout)
		defer cancel()
		return db.WithContext(ctx).Exec("SELECT set_config('synchronous_commit', 'off', true), count(pg_notify(?, notice)) FROM json_array_elements_text(?::json) AS notice", channel, string(encoded)).Error
	}
	return func(channel string, payloads []string) error {
		// One statement that fails costs its own payloads, not those after it.
		var failed error
		seen, start := map[string]bool{}, 0
		for index, payload := range payloads {
			if seen[payload] {
				failed = errors.Join(failed, send(channel, payloads[start:index]))
				clear(seen)
				start = index
			}
			seen[payload] = true
		}
		if start < len(payloads) {
			failed = errors.Join(failed, send(channel, payloads[start:]))
		}
		return failed
	}
}

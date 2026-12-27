package sqlnode

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/stdlib"

	"github.com/kilaslab/kilas-flow/internal/awaiting"
	"github.com/kilaslab/kilas-flow/internal/sqlguard"
)

// Isolation is how far a transaction is kept apart from the others.
type Isolation string

// The levels a transaction may ask for. IsolationDefault leaves the choice to
// the database, which is READ COMMITTED on PostgreSQL and REPEATABLE READ on
// MySQL. SQLite knows one level, which is serializable, and ignores this.
const (
	IsolationDefault        Isolation = "default"
	IsolationReadCommitted  Isolation = "readCommitted"
	IsolationRepeatableRead Isolation = "repeatableRead"
	IsolationSerializable   Isolation = "serializable"
)

var isolationSQL = map[Isolation]string{
	"": "", IsolationDefault: "",
	IsolationReadCommitted:  "READ COMMITTED",
	IsolationRepeatableRead: "REPEATABLE READ",
	IsolationSerializable:   "SERIALIZABLE",
}

// ValidIsolation reports whether a transaction may ask for the level.
func ValidIsolation(isolation Isolation) bool {
	_, known := isolationSQL[isolation]
	return known
}

// ErrTransactionEnded reports a transaction that is over although nobody
// committed it: the database ended it, or the connection was lost.
var ErrTransactionEnded = errors.New("the transaction has ended")

// errTransactionOpen refuses a second transaction inside the first. Neither a
// second connection, which could wait for the first one's locks for ever, nor
// a savepoint, which would not be saved when its own node says it is, is what
// its author asked for.
var errTransactionOpen = errors.New("a transaction is already open here, and another one cannot start inside it")

const (
	// finishTimeout bounds a commit or a rollback. They run on a context of
	// their own: a run that is cancelled while it commits must learn which of
	// the two happened.
	finishTimeout = 15 * time.Second
	// sqliteBusyTimeout is how long a transaction waits for another writer of
	// the same file, in milliseconds.
	sqliteBusyTimeout = 5000
	// openMark is a savepoint that lives as long as the transaction does. The
	// MySQL and SQLite sessions do not say whether they still are in one, and
	// both can end it on their own: MySQL at a deadlock and at any DDL, SQLite
	// at a full disk. What came after would be saved one statement at a time.
	openMark = "kilasflow_open"
	// statementMark is set before each statement, so one that fails leaves the
	// transaction as it was before it, on every database alike.
	statementMark = "kilasflow_step"
)

// leave takes the connection back from a node run. A step it left open, as a
// panic does, is not part of what is saved.
func (shared *Shared) leave() {
	if shared.open != nil {
		_ = shared.open.Rollback()
	}
	shared.turn <- struct{}{}
}

// statements is what runs SQL: a database handle, or the one connection of a
// transaction that several node runs share.
type statements interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	PrepareContext(ctx context.Context, query string) (*sql.Stmt, error)
}

// unit is statements that are saved together: a transaction of their own, or
// a savepoint in the one the connection is in.
type unit interface {
	statements
	Commit() error
	Rollback() error
}

// Shared is one database transaction that several node runs work in.
//
// The nodes know nothing of it. A context that carries it (Context) makes Open
// answer with its connection when it is asked for the same database with the
// same credential, and with an ordinary one otherwise.
type Shared struct {
	connection *Connection
	session    *sql.Conn
	key        poolKey
	// turn holds one token: a node run has the connection to itself, as it has
	// one of its own. An agent runs several tools at a time.
	turn chan struct{}
	// ended is why the transaction can no longer be used, and open the step
	// that has not come to its end. Only who holds the turn touches them.
	ended error
	open  *step
}

type sharedContextKey struct{}

// Begin opens a connection and starts a transaction on it, which has to be
// ended with Commit or Rollback.
func Begin(ctx context.Context, driver Driver, fields map[string]string, guard Guard, isolation Isolation) (*Shared, error) {
	if sharedFrom(ctx) != nil {
		return nil, errTransactionOpen
	}
	level, known := isolationSQL[isolation]
	if !known {
		return nil, fmt.Errorf("isolation level %q is not supported", isolation)
	}
	connection, err := Open(ctx, driver, fields, guard)
	if err != nil {
		return nil, err
	}
	// What the steps leave in the session is not known here, and the
	// connection may go back to the pool.
	connection.used = true
	session, err := connection.db.Conn(ctx)
	if err != nil {
		_ = connection.Close()
		return nil, fmt.Errorf("begin transaction: %w", answered(err))
	}
	shared := &Shared{
		connection: connection, session: session, key: sharedKey(driver, fields, guard), turn: make(chan struct{}, 1),
	}
	for _, statement := range opening(driver, level) {
		if _, err := session.ExecContext(ctx, statement); err != nil {
			shared.undo(ctx)
			return nil, fmt.Errorf("begin transaction: %w", answered(err))
		}
	}
	shared.turn <- struct{}{}
	return shared, nil
}

// opening is what starts a transaction.
func opening(driver Driver, level string) []string {
	switch driver {
	case DriverSQLite:
		// IMMEDIATE takes the right to write at once and waits for it. A
		// transaction that reads first and writes later is refused, not made
		// to wait, when another one wrote in between.
		return []string{fmt.Sprintf("PRAGMA busy_timeout = %d", sqliteBusyTimeout), "BEGIN IMMEDIATE", "SAVEPOINT " + openMark}
	case DriverMySQL:
		begin := []string{"START TRANSACTION", "SAVEPOINT " + openMark}
		if level != "" {
			return append([]string{"SET TRANSACTION ISOLATION LEVEL " + level}, begin...)
		}
		return begin
	default:
		if level != "" {
			return []string{"BEGIN ISOLATION LEVEL " + level}
		}
		return []string{"BEGIN"}
	}
}

// sharedKey identifies the database and the login a transaction is open on.
func sharedKey(driver Driver, fields map[string]string, guard Guard) poolKey {
	var pool *Pool
	return pool.key(driver, fields, guard)
}

// Context is ctx for whatever works in the transaction. Other runs may wait for what it
// has locked.
func (shared *Shared) Context(ctx context.Context) context.Context {
	return context.WithValue(awaiting.Stay(ctx), sharedContextKey{}, shared)
}

func sharedFrom(ctx context.Context) *Shared {
	shared, _ := ctx.Value(sharedContextKey{}).(*Shared)
	return shared
}

// InTransaction reports whether Open answers with the connection of a transaction.
func InTransaction(ctx context.Context, driver Driver, fields map[string]string, guard Guard) bool {
	shared := sharedFrom(ctx)
	return shared != nil && shared.key == sharedKey(driver, fields, guard)
}

// join lends the transaction's connection to one node run, until it closes it.
func (shared *Shared) join(ctx context.Context) (*Connection, error) {
	select {
	case <-shared.turn:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	if shared.ended != nil {
		err := shared.ended
		shared.turn <- struct{}{}
		return nil, err
	}
	return &Connection{db: shared.connection.db, driver: shared.connection.driver, dialect: shared.connection.dialect, shared: shared}, nil
}

// check refuses a statement this server does not send, and in a shared
// transaction one that would end it: MySQL commits what came before it.
func (connection *Connection) check(statement string) error {
	if err := sqlguard.Check(connection.dialect, statement); err != nil {
		return err
	}
	if connection.shared != nil && sqlguard.EndsTransaction(connection.dialect, statement) {
		return errors.New("MySQL saves a transaction at once when a statement changes the schema, so this one cannot run inside it")
	}
	return nil
}

// begin starts what ExecuteBatch and Transaction run in.
func (connection *Connection) begin(ctx context.Context) (unit, error) {
	if connection.shared == nil {
		return connection.db.BeginTx(ctx, nil)
	}
	return connection.shared.step(ctx)
}

// once runs one statement of its own. In a shared transaction it is a step, so
// that one that fails takes back nothing but itself.
func (connection *Connection) once(ctx context.Context, run func(statements) error) error {
	if connection.shared == nil {
		return run(connection.db)
	}
	step, err := connection.shared.step(ctx)
	if err != nil {
		return err
	}
	if err := run(step); err != nil {
		step.cause = err
		return errors.Join(err, step.Rollback())
	}
	return step.Commit()
}

// step is a savepoint in the shared transaction.
type step struct {
	*sql.Conn
	shared *Shared
	ctx    context.Context
	// cause is what failed in the step. When the connection went with it, as
	// it does when a statement's time is up, that is the reason to give.
	cause error
}

func (step *step) ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error) {
	result, err := step.Conn.ExecContext(ctx, query, args...)
	if err != nil && step.cause == nil {
		step.cause = err
	}
	return result, err
}

func (shared *Shared) step(ctx context.Context) (*step, error) {
	if shared.ended != nil {
		return nil, shared.ended
	}
	if _, err := shared.session.ExecContext(ctx, "SAVEPOINT "+statementMark); err != nil {
		return nil, shared.lost(err)
	}
	shared.open = &step{Conn: shared.session, shared: shared, ctx: ctx}
	return shared.open, nil
}

func (step *step) Commit() error {
	step.shared.open = nil
	if _, err := step.ExecContext(step.ctx, "RELEASE SAVEPOINT "+statementMark); err != nil {
		return step.shared.lost(err)
	}
	return nil
}

// Rollback undoes the step. An error means the whole transaction is gone with
// it, which is the more important thing to say.
func (step *step) Rollback() error {
	if step.shared.open != step {
		return nil
	}
	step.shared.open = nil
	// The step may have failed because its time was up.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(step.ctx), finishTimeout)
	defer cancel()
	for _, statement := range []string{"ROLLBACK TO SAVEPOINT " + statementMark, "RELEASE SAVEPOINT " + statementMark} {
		if _, err := step.Conn.ExecContext(ctx, statement); err != nil {
			return step.shared.lost(cmp.Or(step.cause, err))
		}
	}
	return nil
}

// lost notes that the transaction is over, and why.
func (shared *Shared) lost(cause error) error {
	if shared.ended == nil {
		shared.ended = fmt.Errorf("%w: %w", ErrTransactionEnded, answered(cause))
	}
	return shared.ended
}

// Commit saves everything. After an error nothing was saved, unless the error
// is that the connection was lost while the database was committing, which it
// says.
func (shared *Shared) Commit() error {
	ctx, cancel := context.WithTimeout(context.Background(), finishTimeout)
	defer cancel()
	if err := shared.wait(ctx); err != nil {
		go shared.Rollback()
		return fmt.Errorf("a step did not come back, so nothing was saved: %w", err)
	}
	if err := shared.stillOpen(ctx); err != nil {
		shared.undo(ctx)
		return err
	}
	_, err := shared.session.ExecContext(ctx, "COMMIT")
	if err == nil {
		shared.finish()
		return nil
	}
	shared.undo(ctx)
	var answer *Answered
	if err = answered(err); errors.As(err, &answer) || shared.connection.driver == DriverSQLite {
		return fmt.Errorf("commit transaction: %w", err)
	}
	return fmt.Errorf("the connection was lost during the commit, so it is not known whether the changes were saved: %w", err)
}

// stillOpen asks whether the transaction that is about to be committed is the
// one that was opened. PostgreSQL answers a commit of a failed transaction
// with a rollback and no error, MySQL one of no transaction with nothing.
func (shared *Shared) stillOpen(ctx context.Context) error {
	if shared.ended != nil {
		return shared.ended
	}
	if shared.connection.driver != DriverPostgres {
		if _, err := shared.session.ExecContext(ctx, "RELEASE SAVEPOINT "+openMark); err != nil {
			return shared.lost(err)
		}
		return nil
	}
	return shared.session.Raw(func(raw any) error {
		if wrapped, ok := raw.(*stdlib.Conn); ok && wrapped.Conn().PgConn().TxStatus() != 'T' {
			return shared.lost(errors.New("the database rolled it back"))
		}
		return nil
	})
}

// Rollback takes everything back. It has no error to report: the connection of
// a rollback that failed is closed, and a database whose client has gone takes
// the changes back as well. After a Commit it does nothing.
func (shared *Shared) Rollback() {
	ctx, cancel := context.WithTimeout(context.Background(), finishTimeout)
	defer cancel()
	if shared.wait(ctx) != nil {
		// A step that does not come back has the connection. Nobody can wait
		// for it here for good, and the changes are taken back when it does.
		go func() {
			<-shared.turn
			shared.undo(context.Background())
		}()
		return
	}
	shared.undo(ctx)
}

// undo rolls back, if there is anything to roll back, and lets go of the
// connection. The caller holds the turn, and it goes back.
func (shared *Shared) undo(ctx context.Context) {
	if shared.session != nil {
		if _, err := shared.session.ExecContext(ctx, "ROLLBACK"); err != nil {
			shared.connection.unclean = true
		}
	}
	shared.finish()
}

func (shared *Shared) finish() {
	if shared.session != nil {
		_ = shared.session.Close()
		_ = shared.connection.Close()
		shared.session = nil
	}
	if shared.ended == nil {
		shared.ended = ErrTransactionEnded
	}
	shared.turn <- struct{}{}
}

func (shared *Shared) wait(ctx context.Context) error {
	select {
	case <-shared.turn:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

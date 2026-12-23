package sqlnode

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unsafe"

	"github.com/go-sql-driver/mysql"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/kilaslab/kilas-flow/internal/idleconn"
)

// session is the driver's connection behind a Connection the pool cares for.
// database/sql may replace it behind the handle, and what replaced it was
// never reset, so every method speaks of the one the pool was given.
type session interface {
	// socket is what the server is reached through.
	socket() net.Conn
	// rests reports that the session is open and between two statements, with
	// no transaction in progress as far as the driver knows.
	rests() bool
	// ping asks the server whether the session still works.
	ping(ctx context.Context) error
	// reset returns the session to the state a new connection starts in.
	reset(ctx context.Context) error
}

var (
	errInTransaction = errors.New("the connection was left inside a transaction")
	errReplaced      = errors.New("the connection ended during its run")
	errResetRefused  = errors.New("the server does not reset sessions")
	errNotAsOpened   = errors.New("the session is not what it was when it was opened")
)

// withDriver hands over the driver's connection behind a handle.
func withDriver(ctx context.Context, db *sql.DB, use func(any) error) error {
	handle, err := db.Conn(ctx)
	if err != nil {
		return err
	}
	defer handle.Close()
	return handle.Raw(use)
}

// keepable names the session a new connection has, for the pool to look after.
// A connection it cannot look after is still good for the run that opened it:
// it is marked unclean, and closed afterwards.
func (connection *Connection) keepable(ctx context.Context) error {
	switch connection.driver {
	case DriverPostgres:
		return withPostgres(ctx, connection.db, func(found *pgx.Conn) error {
			connection.postgres = found
			connection.session = postgresSession{db: connection.db, session: found}
			return nil
		})
	case DriverMySQL:
		found, err := newMySQLSession(ctx, connection.db)
		if err != nil {
			connection.unclean = true
			return ctx.Err()
		}
		connection.session = found
		return nil
	default:
		return fmt.Errorf("database driver %q has no session to keep", connection.driver)
	}
}

// serverFull reports that the server has no connection left to give, and
// whether that is said of this user alone.
func serverFull(err error) (full, onlyUser bool) {
	var postgres *pgconn.PgError
	if errors.As(err, &postgres) {
		return postgres.Code == "53300", false // too_many_connections, for either
	}
	var mariadb *mysql.MySQLError
	if errors.As(err, &mariadb) {
		switch mariadb.Number {
		case 1040: // ER_CON_COUNT_ERROR
			return true, false
		case 1203: // ER_TOO_MANY_USER_CONNECTIONS
			return true, true
		case 1226: // ER_USER_LIMIT_REACHED, which also counts queries per hour
			return strings.Contains(mariadb.Message, "max_user_connections"), true
		}
	}
	return false, false
}

type postgresSession struct {
	db      *sql.DB
	session *pgx.Conn
}

// resetSession also throws away the server's plans of the functions the run
// called, which the next run makes again. Leaving them would take seven
// statements in place of one, and five times as long.
const resetSession = "DISCARD ALL"

// withPostgres hands over pgx's connection.
func withPostgres(ctx context.Context, db *sql.DB, use func(*pgx.Conn) error) error {
	return withDriver(ctx, db, func(driverConnection any) error {
		wrapped, ok := driverConnection.(*stdlib.Conn)
		if !ok {
			return errors.New("not a PostgreSQL connection")
		}
		return use(wrapped.Conn())
	})
}

func (kept postgresSession) socket() net.Conn { return kept.session.PgConn().Conn() }

func (kept postgresSession) rests() bool {
	return !kept.session.IsClosed() && kept.session.PgConn().TxStatus() == 'I'
}

func (kept postgresSession) ping(ctx context.Context) error { return kept.session.Ping(ctx) }

// reset cleans the server and the driver: what the driver remembers of a
// statement's types belongs to the tables and search path of the run that sent
// it, and used for the next run it would write a value as the wrong type.
func (kept postgresSession) reset(ctx context.Context) error {
	session := kept.session
	switch {
	case session.IsClosed():
		return errReplaced
	case session.PgConn().TxStatus() != 'I':
		return errInTransaction
	}
	// Through the handle, so nothing else is using the connection.
	return withPostgres(ctx, kept.db, func(current *pgx.Conn) error {
		if current != session {
			return errReplaced
		}
		err := session.PgConn().Exec(ctx, resetSession).Close()
		if err == nil {
			err = session.DeallocateAll(ctx)
		}
		var refusal *pgconn.PgError
		if errors.As(err, &refusal) && refusal.Severity == "ERROR" {
			return fmt.Errorf("%w: %w", errResetRefused, err)
		}
		return err
	})
}

// mysqlSession is a MySQL or MariaDB session.
//
// The server cleans one on COM_RESET_CONNECTION: transaction, temporary
// tables, locks, prepared statements, user variables and every session
// variable. It leaves the chosen database and the active role, and puts the
// character set back to the server's own instead of the one the driver asked
// for when it connected. So the character set is asked for again, and then the
// session is compared with what it was when it was opened: a session that
// differs is closed.
//
// Some that speak the protocol say OK and clean nothing (Vitess up to 24), so
// the first reset of every connection has to prove itself.
type mysqlSession struct {
	db      *sql.DB
	session mysqlDriverConnection
	wire    net.Conn
	opened  mysqlState
	proven  bool
}

type mysqlDriverConnection interface {
	driver.Validator
	driver.Pinger
	driver.QueryerContext
	driver.ExecerContext
}

// mysqlState is what a reset leaves alone, what a statement could read of the
// run before it, and what the statement guard was told about the session: a
// server whose global sql_mode changed reads a backslash differently from then
// on.
type mysqlState struct {
	database, role, insertID, user, mode, zone, client, results, collation string
}

// The two comments are run by MySQL from 8.0 and by MariaDB from 10.0.5, the
// first of each with roles. MariaDB also keeps the statements it profiled, for
// SHOW PROFILES to repeat, so their number goes with the role.
//
// SET RESOURCE GROUP outlives a reset as well, and MySQL's optimizer trace. The
// first is a statement the guard refuses and no function can hold; of the
// second a later run sees a row without its query.
const readMySQLState = `SELECT COALESCE(DATABASE(), ''), CONCAT('' /*!80000 , CURRENT_ROLE() */ ` +
	`/*M!100005 , COALESCE(CURRENT_ROLE(), ''), ' ', (SELECT COUNT(*) FROM information_schema.PROFILING) */), ` +
	`CAST(LAST_INSERT_ID() AS CHAR), CURRENT_USER(), @@session.sql_mode, @@session.time_zone, @@session.character_set_client, ` +
	`COALESCE(@@session.character_set_results, ''), @@session.collation_connection, COALESCE(@@global.init_connect, '')`

var characterSetName = regexp.MustCompile(`^[A-Za-z0-9_]+$`)

func newMySQLSession(ctx context.Context, db *sql.DB) (*mysqlSession, error) {
	kept := &mysqlSession{db: db}
	err := withDriver(ctx, db, func(driverConnection any) error {
		found, ok := driverConnection.(mysqlDriverConnection)
		if !ok {
			return errors.New("not a MySQL connection")
		}
		wire, ok := mysqlWire(driverConnection)
		if !ok {
			return errors.New("the MySQL driver's socket is not where it was")
		}
		state, onConnect, err := mysqlStateOf(ctx, found)
		if err != nil {
			return err
		}
		if onConnect != "" {
			// What the server runs for a new connection it does not run after
			// a reset, and it cannot be told what that would have done.
			return errors.New("the server prepares every new connection")
		}
		if !characterSetName.MatchString(state.client) || !characterSetName.MatchString(state.collation) {
			return errors.New("the connection's character set has no name")
		}
		kept.session, kept.wire, kept.opened = found, wire, state
		return nil
	})
	if err != nil {
		return nil, err
	}
	return kept, nil
}

func (kept *mysqlSession) socket() net.Conn { return kept.wire }

func (kept *mysqlSession) rests() bool { return kept.session.IsValid() }

func (kept *mysqlSession) ping(ctx context.Context) error {
	return kept.use(ctx, func() error { return kept.session.Ping(ctx) })
}

// use runs with the session to itself, or not at all if it was replaced.
func (kept *mysqlSession) use(ctx context.Context, do func() error) error {
	if !idleconn.Quiet(kept.wire) {
		// Asking database/sql for a connection that ended makes it dial
		// another. The driver's own answer waits until the handle is held:
		// a transaction that was cut off may still be rolling back.
		return errReplaced
	}
	return withDriver(ctx, kept.db, func(current any) error {
		if current != any(kept.session) || !kept.session.IsValid() {
			return errReplaced
		}
		return do()
	})
}

const (
	markMySQLSession   = "SET @kilasflow_session = 1"
	markedMySQLSession = "SELECT @kilasflow_session IS NOT NULL"
)

func (kept *mysqlSession) reset(ctx context.Context) error {
	return kept.use(ctx, func() error {
		if !kept.proven {
			if _, err := kept.session.ExecContext(ctx, markMySQLSession, nil); err != nil {
				return err
			}
		}
		if err := resetMySQLSession(ctx, kept.wire); err != nil {
			return err
		}
		if !kept.proven {
			marked, err := mysqlRow(ctx, kept.session, markedMySQLSession, 1)
			if err != nil {
				return err
			}
			if marked[0] != "0" {
				return errResetRefused
			}
			kept.proven = true
		}
		names := "SET NAMES " + kept.opened.client + " COLLATE " + kept.opened.collation
		if _, err := kept.session.ExecContext(ctx, names, nil); err != nil {
			return err
		}
		state, _, err := mysqlStateOf(ctx, kept.session)
		if err != nil {
			return err
		}
		if state != kept.opened {
			return errNotAsOpened
		}
		return nil
	})
}

func mysqlStateOf(ctx context.Context, session driver.QueryerContext) (state mysqlState, onConnect string, err error) {
	into := []*string{
		&state.database, &state.role, &state.insertID, &state.user, &state.mode, &state.zone,
		&state.client, &state.results, &state.collation, &onConnect,
	}
	row, err := mysqlRow(ctx, session, readMySQLState, len(into))
	if err != nil {
		return mysqlState{}, "", err
	}
	for index, value := range row {
		*into[index] = value
	}
	return state, onConnect, nil
}

// mysqlRow reads the one row of a query as text.
func mysqlRow(ctx context.Context, session driver.QueryerContext, query string, columns int) (row []string, err error) {
	rows, err := session.QueryContext(ctx, query, nil)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	values := make([]driver.Value, len(rows.Columns()))
	if len(values) != columns {
		return nil, errors.New("the server answered another question")
	}
	if err := rows.Next(values); err != nil {
		return nil, err
	}
	for index, value := range values {
		switch typed := value.(type) {
		case []byte:
			row = append(row, string(typed))
		case string:
			row = append(row, typed)
		case int64:
			row = append(row, strconv.FormatInt(typed, 10))
		default:
			return nil, fmt.Errorf("column %d of the session is a %T", index+1, value)
		}
	}
	return row, nil
}

const (
	mysqlResetConnection = 0x1f // COM_RESET_CONNECTION, MySQL 5.7.3 and MariaDB 10.2
	mysqlOK              = 0x00
	mysqlError           = 0xff
	mysqlLongestAnswer   = 64 << 10
)

// resetMySQLSession sends COM_RESET_CONNECTION. The driver has no call for it,
// so the packet is written here, between two of the driver's own commands,
// when neither side has anything outstanding. A failure other than the
// server's own refusal leaves the stream in an unknown place, and the caller
// closes the connection on every failure.
func resetMySQLSession(ctx context.Context, wire net.Conn) error {
	deadline, bounded := ctx.Deadline()
	if !bounded {
		deadline = time.Now().Add(poolResetTimeout)
	}
	if err := wire.SetDeadline(deadline); err != nil {
		return err
	}
	// Three bytes of length, a sequence number, and the command.
	if _, err := wire.Write([]byte{1, 0, 0, 0, mysqlResetConnection}); err != nil {
		return err
	}
	var header [4]byte
	if _, err := io.ReadFull(wire, header[:]); err != nil {
		return err
	}
	length := binary.LittleEndian.Uint32([]byte{header[0], header[1], header[2], 0})
	if header[3] != 1 || length == 0 || length > mysqlLongestAnswer {
		return errors.New("the server's answer to a reset could not be read")
	}
	answer := make([]byte, length)
	if _, err := io.ReadFull(wire, answer); err != nil {
		return err
	}
	switch answer[0] {
	case mysqlOK:
		return wire.SetDeadline(time.Time{})
	case mysqlError:
		if length < 3 {
			return errors.New("the server's answer to a reset could not be read")
		}
		switch number := binary.LittleEndian.Uint16(answer[1:3]); number {
		case 1047, 1148, 1235: // unknown command, not allowed, not supported yet
			return errResetRefused
		default:
			// It is shutting down, say, which is no answer to the question.
			return fmt.Errorf("the server failed to reset the session: error %d", number)
		}
	default:
		return errors.New("the server's answer to a reset could not be read")
	}
}

// mysqlWire finds the connection the driver writes its packets to, with TLS
// already around it where there is any. The driver keeps it to itself, and TLS
// begins inside the driver, so the socket our own dial function returned is
// not enough. A driver that moved the field gives false, which costs the reuse
// and nothing else; TestTheMySQLDriversSocketIsFound fails then.
func mysqlWire(driverConnection any) (net.Conn, bool) {
	value := reflect.ValueOf(driverConnection)
	if value.Kind() != reflect.Pointer || value.IsNil() || value.Elem().Kind() != reflect.Struct {
		return nil, false
	}
	field := value.Elem().FieldByName("netConn")
	if !field.IsValid() || field.Type() != reflect.TypeFor[net.Conn]() {
		return nil, false
	}
	wire := *(*net.Conn)(unsafe.Pointer(field.UnsafeAddr()))
	return wire, wire != nil
}

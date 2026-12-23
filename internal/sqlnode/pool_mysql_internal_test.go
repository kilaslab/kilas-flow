package sqlnode

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/safehttp"
)

// These run against a real MySQL and a real MariaDB, because every promise
// here is about what the server still remembers, and the two differ on it.

type liveMySQL struct {
	fields map[string]string
	guard  Guard
	pool   *Pool
}

// onEachMySQL runs a test on both servers, in the clear and through TLS.
func onEachMySQL(t *testing.T, test func(t *testing.T, live *liveMySQL)) {
	t.Helper()
	onMySQL(t, []string{"false", "skip-verify"}, test)
}

// onEachPlainMySQL is for the tests that look into the protocol.
func onEachPlainMySQL(t *testing.T, test func(t *testing.T, live *liveMySQL)) {
	t.Helper()
	onMySQL(t, []string{"false"}, test)
}

func onMySQL(t *testing.T, modes []string, test func(t *testing.T, live *liveMySQL)) {
	t.Helper()
	ran := false
	for name, variable := range map[string]string{"mysql": "KILASFLOW_TEST_MYSQL_DSN", "mariadb": "KILASFLOW_TEST_MARIADB_DSN"} {
		dsn := os.Getenv(variable)
		if dsn == "" {
			continue
		}
		ran = true
		parsed, err := url.Parse(dsn)
		if err != nil {
			t.Fatalf("%s is not a URL: %v", variable, err)
		}
		password, _ := parsed.User.Password()
		for _, tls := range modes {
			t.Run(name+" tls "+tls, func(t *testing.T) {
				pool := NewPool(4, time.Minute)
				t.Cleanup(pool.Close)
				test(t, &liveMySQL{
					fields: map[string]string{
						"host": parsed.Hostname(), "port": parsed.Port(), "user": parsed.User.Username(), "password": password,
						"database": strings.TrimPrefix(parsed.Path, "/"), "tls": tls,
					},
					guard: Guard{Pool: pool, Tenant: "acme", Policy: safehttp.Policy{
						AllowedPrivateEndpoints: []string{parsed.Host},
					}},
					pool: pool,
				})
			})
		}
	}
	if !ran {
		t.Skip("set KILASFLOW_TEST_MYSQL_DSN or KILASFLOW_TEST_MARIADB_DSN to run the connection pool against a server")
	}
}

func (live *liveMySQL) open(t *testing.T) *Connection {
	t.Helper()
	connection, err := Open(context.Background(), DriverMySQL, live.fields, live.guard)
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	return connection
}

// end closes a run's connection and waits until it was cleaned.
func (live *liveMySQL) end(connection *Connection) {
	_ = connection.Close()
	live.pool.resets.Wait()
}

// admin is the server's root, whose password the test servers share.
func (live *liveMySQL) admin(t *testing.T) func(statement string) {
	t.Helper()
	fields := maps.Clone(live.fields)
	fields["user"] = "root"
	guard := live.guard
	guard.Pool = nil
	connection, err := Open(context.Background(), DriverMySQL, fields, guard)
	if err != nil {
		t.Skipf("this server's root does not have the test user's password: %v", err)
	}
	t.Cleanup(func() { _ = connection.Close() })
	return func(statement string) {
		t.Helper()
		if _, err := connection.db.Exec(statement); err != nil {
			t.Fatalf("%s: %v", statement, err)
		}
	}
}

func thread(t *testing.T, connection *Connection) (id int64) {
	t.Helper()
	if err := connection.db.QueryRow("SELECT CONNECTION_ID()").Scan(&id); err != nil {
		t.Fatalf("read the thread: %v", err)
	}
	connection.used = true
	return id
}

func text(t *testing.T, connection *Connection, expression string) string {
	t.Helper()
	var value sql.NullString
	if err := connection.db.QueryRow("SELECT " + expression).Scan(&value); err != nil {
		t.Fatalf("%s: %v", expression, err)
	}
	connection.used = true
	return value.String
}

func TestAMySQLConnectionIsReusedByTheNextRun(t *testing.T) {
	onEachMySQL(t, func(t *testing.T, live *liveMySQL) {
		first := live.open(t)
		if first.unclean {
			t.Fatal("a new connection cannot be looked after, so nothing would ever be reused")
		}
		id := thread(t, first)
		live.end(first)
		if live.pool.Idle() != 1 {
			t.Fatalf("idle connections = %d, want the one that ended", live.pool.Idle())
		}
		for range 3 {
			next := live.open(t)
			if got := thread(t, next); got != id {
				t.Errorf("thread = %d, want the first run's %d", got, id)
			}
			// The placeholder goes through a prepared statement, which a reset drops.
			result, err := next.Query(context.Background(), "SELECT ? AS v", []any{"é…😀"}, Limits{})
			if err != nil || result.Rows[0]["v"] != "é…😀" {
				t.Errorf("Query() = %v, %v", result.Rows, err)
			}
			live.end(next)
		}
		if _, err := first.Query(context.Background(), "SELECT 1", nil, Limits{}); err == nil {
			t.Error("a closed run could still query")
		}
	})
}

// everything a session can be asked about itself, apart from what counts or
// tells the time.
func mysqlSessionNow(t *testing.T, connection *Connection) map[string]string {
	t.Helper()
	rows, err := connection.db.Query("SHOW SESSION VARIABLES")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	all := map[string]string{}
	for rows.Next() {
		var name string
		var value sql.NullString
		if err := rows.Scan(&name, &value); err != nil {
			t.Fatal(err)
		}
		if !slices.Contains([]string{"pseudo_thread_id", "statement_id", "timestamp", "rand_seed1", "rand_seed2", "gtid_binlog_pos", "gtid_current_pos"}, name) {
			all[name] = value.String
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	for _, expression := range []string{"DATABASE()", "CURRENT_USER()", "CURRENT_ROLE()", "@kf_who", "LAST_INSERT_ID()", "@@timestamp > 1000", "IS_USED_LOCK('kf_pool')"} {
		all[expression] = text(t, connection, expression)
	}
	return all
}

// The statement guard refuses SET, and a function can still do most of this
// out of sight. A reset session has to equal a new one in every variable.
func TestAMySQLResetLeavesNothingOfTheSession(t *testing.T) {
	onEachMySQL(t, func(t *testing.T, live *liveMySQL) {
		fresh := live.open(t)
		defer fresh.Close()
		want := mysqlSessionNow(t, fresh)

		first := live.open(t)
		id := thread(t, first)
		for _, statement := range []string{
			"CREATE TEMPORARY TABLE kf_pool_leak (id INT AUTO_INCREMENT PRIMARY KEY)", "INSERT INTO kf_pool_leak VALUES (NULL), (NULL)",
			"SET @kf_who = 'ada'", "SET timestamp = 5", "SET insert_id = 77", "SET rand_seed1 = 1, rand_seed2 = 1",
			"SET sql_mode = 'NO_BACKSLASH_ESCAPES'", "SET time_zone = '+07:00'", "SET NAMES latin1", "SET foreign_key_checks = 0",
			"SET SESSION TRANSACTION ISOLATION LEVEL SERIALIZABLE", "SET autocommit = 0", "DO GET_LOCK('kf_pool', 1)", "DO LAST_INSERT_ID(4711)",
			"PREPARE kf_pool_statement FROM 'SELECT 1'",
		} {
			if _, err := first.db.Exec(statement); err != nil {
				t.Fatalf("%s: %v", statement, err)
			}
		}
		if maps.Equal(mysqlSessionNow(t, first), want) {
			t.Fatal("the session did not change, so nothing is proved")
		}
		live.end(first)

		second := live.open(t)
		defer second.Close()
		if got := thread(t, second); got != id {
			t.Fatalf("thread = %d, want %d: nothing was reused, so nothing is proved", got, id)
		}
		got := mysqlSessionNow(t, second)
		for name, value := range want {
			if got[name] != value {
				t.Errorf("%s = %q after a reset, %q in a new session", name, got[name], value)
			}
		}
		for _, gone := range []string{"SELECT * FROM kf_pool_leak", "EXECUTE kf_pool_statement"} {
			if _, err := second.db.Exec(gone); err == nil {
				t.Errorf("%s still works for the next run", gone)
			}
		}
	})
}

// MariaDB repeats the statements it profiled to whoever asks next.
func TestAMySQLRunsProfiledStatementsAreNotShownToTheNext(t *testing.T) {
	onEachMySQL(t, func(t *testing.T, live *liveMySQL) {
		first := live.open(t)
		if _, err := first.db.Exec("SET profiling = 1"); err != nil {
			t.Fatal(err)
		}
		text(t, first, "'kf_pool_secret'")
		live.end(first)
		second := live.open(t)
		defer second.Close()
		result, err := second.Query(context.Background(), "SHOW PROFILES", nil, Limits{})
		if err != nil || len(result.Rows) != 0 {
			t.Errorf("SHOW PROFILES = %v, %v, want nothing of the run before", result.Rows, err)
		}
	})
}

// database/sql ends a connection by its age between any two statements. A run
// that holds a lock must not find itself on another connection.
func TestAMySQLConnectionDoesNotEndByItsAgeDuringARun(t *testing.T) {
	before := connectionLife
	connectionLife = 50 * time.Millisecond
	defer func() { connectionLife = before }()
	onEachMySQL(t, func(t *testing.T, live *liveMySQL) {
		first := live.open(t)
		id := thread(t, first)
		time.Sleep(2 * connectionLife)
		if thread(t, first) != id {
			t.Error("the connection changed between two statements")
		}
		live.pool.now = func() time.Time { return time.Now().Add(poolConnectionLife) }
		live.end(first)
		if live.pool.Idle() != 0 {
			t.Error("a connection past its age was kept")
		}
	})
}

func TestAMySQLTransactionLeftOpenIsUndone(t *testing.T) {
	onEachMySQL(t, func(t *testing.T, live *liveMySQL) {
		first := live.open(t)
		for _, statement := range []string{
			"DROP TABLE IF EXISTS kf_pool_open", "CREATE TABLE kf_pool_open (id INT) ENGINE=InnoDB", "BEGIN", "INSERT INTO kf_pool_open VALUES (1)",
		} {
			if _, err := first.db.Exec(statement); err != nil {
				t.Fatalf("%s: %v", statement, err)
			}
		}
		first.used = true
		live.end(first)
		second := live.open(t)
		defer func() {
			_, _ = second.db.Exec("DROP TABLE IF EXISTS kf_pool_open")
			_ = second.Close()
		}()
		if got := text(t, second, "COUNT(*) FROM kf_pool_open"); got != "0" {
			t.Errorf("%s rows of a transaction nobody committed", got)
		}
	})
}

// What a reset leaves in place is compared instead, and ends the session.
func TestAMySQLSessionThatIsNotAsItWasOpenedIsNotReused(t *testing.T) {
	onEachMySQL(t, func(t *testing.T, live *liveMySQL) {
		admin := live.admin(t)
		admin("CREATE ROLE IF NOT EXISTS kf_pool_role")
		t.Cleanup(func() { admin("DROP ROLE IF EXISTS kf_pool_role") })
		admin("GRANT kf_pool_role TO '" + live.fields["user"] + "'@'%'")
		for _, statement := range []string{"USE information_schema", "SET ROLE kf_pool_role"} {
			first := live.open(t)
			if _, err := first.db.Exec(statement); err != nil {
				t.Fatalf("%s: %v", statement, err)
			}
			first.used = true
			live.end(first)
			if live.pool.Idle() != 0 {
				t.Errorf("after %s the session was kept", statement)
			}
			live.pool.drop(func(*Connection) bool { return true })
		}
	})
}

// A statement is read with the sql_mode the connection was opened with. If the
// server's own changes, a reset session has the new one, and would be read
// with the wrong rule for backslashes.
func TestAMySQLServerWhoseSettingsChangedIsConnectedAgain(t *testing.T) {
	onEachMySQL(t, func(t *testing.T, live *liveMySQL) {
		admin := live.admin(t)
		first := live.open(t)
		id := thread(t, first)
		admin("SET @kf_mode = @@GLOBAL.sql_mode")
		admin("SET GLOBAL sql_mode = 'NO_BACKSLASH_ESCAPES'")
		defer admin("SET GLOBAL sql_mode = @kf_mode")
		live.end(first)
		second := live.open(t)
		if got := thread(t, second); got == id {
			t.Error("the next run got a session whose statements are read with the old mode")
		}
		// Two statements to a server where the backslash is ordinary.
		if _, err := second.Query(context.Background(), `SELECT 'a\'; DROP TABLE x; -- '`, nil, Limits{}); err == nil {
			t.Error("the guard still reads a backslash as an escape")
		}
		live.end(second)

		admin("SET @kf_connect = @@GLOBAL.init_connect")
		admin("SET GLOBAL init_connect = 'SET @kf_who = 1'")
		defer admin("SET GLOBAL init_connect = @kf_connect")
		live.pool.drop(func(*Connection) bool { return true })
		third := live.open(t)
		if got := text(t, third, "@kf_who"); got != "1" {
			t.Fatalf("@kf_who = %q: the server did not prepare the connection, so nothing is proved", got)
		}
		live.end(third)
		if live.pool.Idle() != 0 {
			t.Error("a session the server prepared was kept, and a reset undoes the preparation")
		}
	})
}

func TestAMySQLConnectionTheServerEndedIsReplaced(t *testing.T) {
	onEachMySQL(t, func(t *testing.T, live *liveMySQL) {
		idle, using := live.open(t), live.open(t)
		admin := live.admin(t)
		id := thread(t, idle)
		live.end(idle)
		admin(fmt.Sprintf("KILL %d", id))
		time.Sleep(100 * time.Millisecond)
		next := live.open(t)
		if got := thread(t, next); got == id {
			t.Error("the thread that was killed is still in use")
		}
		live.end(next)
		// One that ends during its run is not kept either, though database/sql
		// has opened another behind the handle.
		admin(fmt.Sprintf("KILL %d", thread(t, using)))
		time.Sleep(100 * time.Millisecond)
		_, _ = using.Query(context.Background(), "SELECT 1", nil, Limits{})
		before := live.pool.Idle()
		live.end(using)
		if live.pool.Idle() != before {
			t.Error("a connection that was replaced during its run was kept")
		}
	})
}

func TestAMySQLStatementThatRanOutOfTimeCostsItsConnection(t *testing.T) {
	onEachMySQL(t, func(t *testing.T, live *liveMySQL) {
		first := live.open(t)
		id := thread(t, first)
		if _, err := first.Query(context.Background(), "SELECT SLEEP(3)", nil, Limits{Timeout: 100 * time.Millisecond}); err == nil {
			t.Fatal("a statement of three seconds ended in a tenth of one")
		}
		live.end(first)
		began := time.Now()
		second := live.open(t)
		defer second.Close()
		if got := thread(t, second); got == id {
			t.Error("the next run got the connection whose statement was cut off")
		}
		if took := time.Since(began); took > 2*time.Second {
			t.Errorf("the next run waited %s", took)
		}
	})
}

func TestIdleMySQLConnectionsMakeRoomOnAFullServer(t *testing.T) {
	// A new user's first password check needs TLS.
	onMySQL(t, []string{"skip-verify"}, func(t *testing.T, live *liveMySQL) {
		admin := live.admin(t)
		admin("DROP USER IF EXISTS 'kf_pool_small'@'%'")
		admin("CREATE USER 'kf_pool_small'@'%' IDENTIFIED BY 'small' WITH MAX_USER_CONNECTIONS 1")
		t.Cleanup(func() { admin("DROP USER IF EXISTS 'kf_pool_small'@'%'") })
		admin("GRANT SELECT ON " + live.fields["database"] + ".* TO 'kf_pool_small'@'%'")
		live.fields["user"], live.fields["password"] = "kf_pool_small", "small"
		for run := range 6 {
			connection, err := Open(context.Background(), DriverMySQL, live.fields, live.guard.ForTenant([]string{"acme", "globex"}[run%2]))
			if err != nil {
				t.Fatalf("run %d: %v", run+1, err)
			}
			_ = connection.Close()
		}
		held := live.open(t)
		defer held.Close()
		second, err := Open(context.Background(), DriverMySQL, live.fields, live.guard)
		if full, onlyUser := serverFull(err); !full || !onlyUser {
			if second != nil {
				_ = second.Close()
			}
			t.Errorf("error = %v, want the server's own refusal", err)
		}
	})
}

func TestConcurrentMySQLRunsNeverShareAConnection(t *testing.T) {
	onEachMySQL(t, func(t *testing.T, live *liveMySQL) {
		var group sync.WaitGroup
		for worker := range 8 {
			group.Go(func() {
				mine := strings.Repeat("x", worker+1)
				for range 25 {
					connection, err := Open(context.Background(), DriverMySQL, live.fields, live.guard)
					if err != nil {
						t.Errorf("Open() error = %v", err)
						return
					}
					for _, step := range []struct {
						statement  string
						parameters []any
						want       any
					}{
						{"SELECT @kf_mine AS v", nil, nil},
						{"SELECT @kf_mine := ? AS v", []any{mine}, mine},
						{"SELECT @kf_mine AS v", nil, mine},
					} {
						result, err := connection.Query(context.Background(), step.statement, step.parameters, Limits{})
						if err != nil {
							t.Errorf("%s: %v", step.statement, err)
						} else if result.Rows[0]["v"] != step.want {
							t.Errorf("%s = %v, want %v", step.statement, result.Rows[0]["v"], step.want)
						}
					}
					_ = connection.Close()
				}
			})
		}
		group.Wait()
		if live.pool.resets.Wait(); live.pool.Idle() == 0 {
			t.Error("nothing was kept, so nothing is proved")
		}
	})
}

// between stands between the pool and a server. What it answers in place of
// the server it takes from the plain protocol, so TLS is off.
func between(t *testing.T, live *liveMySQL, answer func(number int64, packet []byte) (reply []byte, swallow bool)) {
	t.Helper()
	server := net.JoinHostPort(live.fields["host"], live.fields["port"])
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	go func() {
		for number := int64(1); ; number++ {
			near, err := listener.Accept()
			if err != nil {
				return
			}
			far, err := net.Dial("tcp", server)
			if err != nil {
				return
			}
			go func() { _, _ = io.Copy(near, far); _ = near.Close() }()
			go func(number int64) {
				defer far.Close()
				buffer := make([]byte, 64<<10)
				for {
					count, err := near.Read(buffer)
					if err != nil {
						return
					}
					reply, swallow := answer(number, buffer[:count])
					if reply != nil {
						_, _ = near.Write(reply)
					} else if !swallow {
						_, _ = far.Write(buffer[:count])
					}
				}
			}(number)
		}
	}()
	live.fields["host"], live.fields["port"], _ = net.SplitHostPort(listener.Addr().String())
	live.fields["tls"] = "false"
	live.guard.Policy.AllowedPrivateEndpoints = []string{listener.Addr().String()}
}

var resetPacket = []byte{1, 0, 0, 0, mysqlResetConnection}

// A server older than the command, or a proxy without it, says so once and is
// connected to afresh for every run after that.
func TestAMySQLServerThatDoesNotResetIsNotAskedAgain(t *testing.T) {
	onEachPlainMySQL(t, func(t *testing.T, live *liveMySQL) {
		var asked atomic.Int64
		between(t, live, func(_ int64, packet []byte) ([]byte, bool) {
			if !bytes.Equal(packet, resetPacket) {
				return nil, false
			}
			asked.Add(1)
			refusal := append([]byte{mysqlError, 0x17, 0x04}, "#08S01Unknown command"...)
			return append([]byte{byte(len(refusal)), 0, 0, 1}, refusal...), false
		})
		var last int64
		for range 3 {
			connection := live.open(t)
			if id := thread(t, connection); id == last {
				t.Error("a session that was never cleaned was used again")
			} else {
				last = id
			}
			live.end(connection)
		}
		if asked.Load() != 1 || live.pool.Idle() != 0 {
			t.Errorf("asked %d times and kept %d, want once and none", asked.Load(), live.pool.Idle())
		}
	})
}

// Vitess says OK and keeps the user variables, up to its version 24.
func TestAMySQLServerThatOnlySaysItResetsIsNotBelieved(t *testing.T) {
	onEachPlainMySQL(t, func(t *testing.T, live *liveMySQL) {
		between(t, live, func(_ int64, packet []byte) ([]byte, bool) {
			if bytes.Equal(packet, resetPacket) {
				return []byte{7, 0, 0, 1, 0, 0, 0, 2, 0, 0, 0}, false
			}
			return nil, false
		})
		for range 2 {
			connection := live.open(t)
			if got := text(t, connection, "@kf_who"); got != "" {
				t.Errorf("@kf_who = %q, from the run before", got)
			}
			if _, err := connection.db.Exec("SET @kf_who = 'ada'"); err != nil {
				t.Fatal(err)
			}
			live.end(connection)
		}
		if live.pool.Idle() != 0 || len(live.pool.refused) != 1 {
			t.Errorf("kept %d, refused %d, want none and the credential", live.pool.Idle(), len(live.pool.refused))
		}
	})
}

// An answer nobody can read, or none, costs the connection and no run.
func TestAMySQLResetThatGoesWrongCostsOnlyTheConnection(t *testing.T) {
	for name, reply := range map[string][]byte{
		"a result set":        {1, 0, 0, 1, 5},
		"another's turn":      {1, 0, 0, 9, 0},
		"an endless answer":   {0xff, 0xff, 0xff, 1, 0},
		"an empty answer":     {0, 0, 0, 1},
		"a shutdown":          {3, 0, 0, 1, 0xff, 0x1d, 0x04},
		"half an error":       {1, 0, 0, 1, 0xff},
		"more than an answer": {7, 0, 0, 1, 0, 0, 0, 2, 0, 0, 0, 7, 0, 0, 9, 0, 0, 0, 2, 0, 0, 0},
	} {
		onEachPlainMySQL(t, func(t *testing.T, live *liveMySQL) {
			between(t, live, func(_ int64, packet []byte) ([]byte, bool) {
				if bytes.Equal(packet, resetPacket) {
					return reply, false
				}
				return nil, false
			})
			connection := live.open(t)
			thread(t, connection)
			live.end(connection)
			if live.pool.Idle() != 0 || len(live.pool.refused) != 0 {
				t.Errorf("%s: kept %d, refused %d, want neither", name, live.pool.Idle(), len(live.pool.refused))
			}
			live.end(live.open(t))
		})
	}
}

// A connection a firewall forgot answers nothing. It must cost a run two
// seconds and not its whole time limit.
func TestAMySQLConnectionThatWentSilentIsReplaced(t *testing.T) {
	onEachPlainMySQL(t, func(t *testing.T, live *liveMySQL) {
		var silent atomic.Int64
		between(t, live, func(number int64, _ []byte) ([]byte, bool) { return nil, number <= silent.Load() })
		var open []*Connection
		for range 3 {
			open = append(open, live.open(t))
		}
		for _, connection := range open {
			live.end(connection)
		}
		if live.pool.Idle() != 3 {
			t.Fatalf("%d connections were kept, want 3", live.pool.Idle())
		}
		silent.Store(3)
		live.pool.now = func() time.Time { return time.Now().Add(2 * time.Second) }
		began := time.Now()
		next := live.open(t)
		defer next.Close()
		if _, err := next.Query(context.Background(), "SELECT 1", nil, Limits{}); err != nil {
			t.Errorf("query: %v", err)
		}
		if took := time.Since(began); took > 2*poolCheckTimeout {
			t.Errorf("three silent connections cost %s", took)
		}
	})
}

func TestAMySQLResetEndsAtItsDeadline(t *testing.T) {
	near, far := net.Pipe()
	defer far.Close()
	go func() { _, _ = io.Copy(io.Discard, far) }()
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if err := resetMySQLSession(ctx, near); err == nil || errors.Is(err, errResetRefused) {
		t.Errorf("error = %v, want one that says the server did not answer", err)
	}
}

// The driver keeps its socket to itself. If an update moves it, this says so;
// the pool would go on, and quietly keep no connection.
func TestTheMySQLDriversSocketIsFound(t *testing.T) {
	onEachMySQL(t, func(t *testing.T, live *liveMySQL) {
		connection := live.open(t)
		defer connection.Close()
		if err := withDriver(context.Background(), connection.db, func(found any) error {
			if _, ok := mysqlWire(found); !ok {
				t.Errorf("no socket in a %T", found)
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	})
	for _, other := range []any{nil, "text", &struct{ netConn string }{}, &struct{ netConn net.Conn }{}, (*Connection)(nil)} {
		if _, ok := mysqlWire(other); ok {
			t.Errorf("found a socket in %T", other)
		}
	}
}

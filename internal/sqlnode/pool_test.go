package sqlnode_test

import (
	"context"
	"errors"
	"net"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/safehttp"
	"github.com/kilaslab/kilas-flow/internal/sqlnode"
)

// These run against a real PostgreSQL, because every promise here is about
// what the server still remembers.

type livePostgres struct {
	fields map[string]string
	guard  sqlnode.Guard
	pool   *sqlnode.Pool
}

func newLivePostgres(t *testing.T, perCredential int, idleTime time.Duration) *livePostgres {
	t.Helper()
	dsn := os.Getenv("KILASFLOW_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("set KILASFLOW_TEST_POSTGRES_DSN to run the connection pool against a server")
	}
	parsed, err := url.Parse(dsn)
	if err != nil {
		t.Fatalf("KILASFLOW_TEST_POSTGRES_DSN is not a URL: %v", err)
	}
	password, _ := parsed.User.Password()
	pool := sqlnode.NewPool(perCredential, idleTime)
	t.Cleanup(pool.Close)
	return &livePostgres{
		fields: map[string]string{
			"host": parsed.Hostname(), "port": parsed.Port(), "user": parsed.User.Username(), "password": password,
			"database": strings.TrimPrefix(parsed.Path, "/"), "sslMode": "disable",
		},
		guard: sqlnode.Guard{Pool: pool, Tenant: "acme", Policy: safehttp.Policy{
			AllowedPrivateEndpoints: []string{parsed.Hostname() + ":" + parsed.Port()},
		}},
		pool: pool,
	}
}

func (live *livePostgres) open(t *testing.T) *sqlnode.Connection {
	t.Helper()
	return openWith(t, live.fields, live.guard)
}

func openWith(t *testing.T, fields map[string]string, guard sqlnode.Guard) *sqlnode.Connection {
	t.Helper()
	connection, err := sqlnode.Open(context.Background(), sqlnode.DriverPostgres, fields, guard)
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	return connection
}

// closeAndKeep ends a run and waits until its connection is ready for another.
func (live *livePostgres) closeAndKeep(t *testing.T, connection *sqlnode.Connection) {
	t.Helper()
	want := live.pool.Idle() + 1
	if err := connection.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}
	waitForIdle(t, live.pool, want)
}

func waitForIdle(t *testing.T, pool *sqlnode.Pool, want int) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for pool.Idle() != want {
		if time.Now().After(deadline) {
			t.Fatalf("idle connections = %d, want %d", pool.Idle(), want)
		}
		time.Sleep(time.Millisecond)
	}
}

func one(t *testing.T, connection *sqlnode.Connection, statement string, parameters ...any) any {
	t.Helper()
	result, err := connection.Query(context.Background(), statement, parameters, sqlnode.Limits{})
	if err != nil {
		t.Fatalf("%s: %v", statement, err)
	}
	if len(result.Rows) != 1 {
		t.Fatalf("%s: %d rows, want 1", statement, len(result.Rows))
	}
	for _, value := range result.Rows[0] {
		return value
	}
	return nil
}

func run(t *testing.T, connection *sqlnode.Connection, statement string) {
	t.Helper()
	if _, err := connection.Execute(context.Background(), statement, nil, sqlnode.Limits{}); err != nil {
		t.Fatalf("%s: %v", statement, err)
	}
}

const backend = "SELECT pg_backend_pid()::text AS pid"

func TestAConnectionIsReusedByTheNextRun(t *testing.T) {
	live := newLivePostgres(t, 2, time.Minute)

	first := live.open(t)
	pid := one(t, first, backend)
	live.closeAndKeep(t, first)

	second := live.open(t)
	defer second.Close()
	if got := one(t, second, backend); got != pid {
		t.Errorf("server process = %v, want the first run's %v", got, pid)
	}
	if live.pool.Idle() != 0 {
		t.Errorf("idle connections = %d while the only one is in use", live.pool.Idle())
	}
	// The run that ended has no way back to a connection that moved on.
	if _, err := first.Query(context.Background(), "SELECT 1", nil, sqlnode.Limits{}); err == nil {
		t.Error("a closed run could still query")
	}
	if err := first.Close(); err != nil {
		t.Errorf("second Close() error = %v", err)
	}
	if live.pool.Idle() != 0 {
		t.Error("closing twice gave the same connection back twice")
	}
}

func TestNothingOneRunSetsReachesTheNext(t *testing.T) {
	live := newLivePostgres(t, 1, time.Minute)

	first := live.open(t)
	pid := one(t, first, backend)
	run(t, first, "CREATE TABLE pg_temp.kf_pool_leak AS SELECT 'secret' AS value")
	one(t, first, "SELECT pg_advisory_lock(771122)::text")
	live.closeAndKeep(t, first)

	second := live.open(t)
	defer second.Close()
	if got := one(t, second, backend); got != pid {
		t.Fatalf("server process = %v, want the first run's %v: nothing was reused, so nothing is proved", got, pid)
	}
	for statement, want := range map[string]any{
		"SELECT count(*)::text FROM pg_prepared_statements":                                          "0",
		"SELECT count(*)::text FROM pg_listening_channels()":                                         "0",
		"SELECT coalesce(to_regclass('pg_temp.kf_pool_leak')::text, 'gone')":                         "gone",
		"SELECT count(*)::text FROM pg_locks WHERE locktype = 'advisory' AND pid = pg_backend_pid()": "0",
	} {
		if got := one(t, second, statement); got != want {
			t.Errorf("%s = %v, want %v", statement, got, want)
		}
	}
}

// A setting with a dot in its name is empty after a reset where a new session
// has none, and a policy may tell the two apart. So such a session ends.
func TestASessionThatWasConfiguredIsNotReused(t *testing.T) {
	for _, statement := range []string{
		"SELECT set_config('app.user_id', '42', false)",
		"SELECT Set_Config('role', 'pg_read_all_data', false)",
		"SELECT setseed(0.5)::text",
	} {
		for name, send := range map[string]func(*sqlnode.Connection) error{
			"query": func(connection *sqlnode.Connection) error {
				_, err := connection.Query(context.Background(), statement, nil, sqlnode.Limits{})
				return err
			},
			"statement": func(connection *sqlnode.Connection) error {
				_, err := connection.Execute(context.Background(), statement, nil, sqlnode.Limits{})
				return err
			},
			"batch": func(connection *sqlnode.Connection) error {
				_, err := connection.ExecuteBatch(context.Background(), []sqlnode.Statement{{SQL: statement}}, sqlnode.Limits{})
				return err
			},
			"transaction": func(connection *sqlnode.Connection) error {
				_, err := connection.Transaction(context.Background(), []sqlnode.Statement{{SQL: statement}}, sqlnode.Limits{})
				return err
			},
		} {
			live := newLivePostgres(t, 1, time.Minute)
			first := live.open(t)
			pid := one(t, first, backend)
			if err := send(first); err != nil {
				t.Fatalf("%s as a %s: %v", statement, name, err)
			}
			_ = first.Close()
			live.pool.Close() // waits for any clean-up
			second := live.open(t)
			if got := one(t, second, backend); got == pid || live.pool.Idle() != 0 {
				t.Errorf("%s as a %s: the next run got the same session", statement, name)
			}
			_ = second.Close()
		}
	}
}

// What the driver learned of a statement's types in one run must not decide
// how the next run's values are written.
func TestAColumnsTypeIsAskedAgainInTheNextRun(t *testing.T) {
	live := newLivePostgres(t, 1, time.Minute)
	admin := newLivePostgres(t, 0, time.Minute).open(t)
	defer admin.Close()
	drop := func(connection *sqlnode.Connection) { run(t, connection, "DROP TABLE IF EXISTS kf_pool_types") }
	drop(admin)
	defer drop(admin)
	for _, step := range []struct{ kind, sent, want string }{
		{"int", "007", "7"}, {"text", "007", "007"}, {"numeric", "1.5", "1.5"}, {"bigint", "5000000000", "5000000000"},
		{"timestamp", "2026-12-22 10:00:00+07:00", "2026-12-22 10:00:00"}, {"date", "2026-12-22", "2026-12-22"},
	} {
		drop(admin)
		run(t, admin, "CREATE TABLE kf_pool_types (v "+step.kind+")")
		connection := live.open(t)
		result, err := connection.Query(context.Background(), "INSERT INTO kf_pool_types VALUES ($1) RETURNING v::text", []any{step.sent}, sqlnode.Limits{})
		if err != nil {
			t.Fatalf("%s: %v", step.kind, err)
		}
		if got := result.Rows[0]["v"]; got != step.want {
			t.Errorf("%s: stored %v, want %s", step.kind, got, step.want)
		}
		live.closeAndKeep(t, connection)
	}
}

func TestACredentialIsTestedWithANewConnection(t *testing.T) {
	live := newLivePostgres(t, 1, time.Minute)
	live.closeAndKeep(t, live.open(t))
	dials := 0
	guard := live.guard
	guard.LookupIPAddr = func(_ context.Context, host string) ([]net.IP, error) {
		dials++
		return []net.IP{net.ParseIP(host)}, nil
	}
	if err := sqlnode.Test(context.Background(), sqlnode.DriverPostgres, live.fields, guard); err != nil {
		t.Fatalf("Test() error = %v", err)
	}
	if dials == 0 || live.pool.Idle() != 1 {
		t.Error("the test was answered by the connection that was waiting")
	}
}

func TestAConnectionIsNotSharedAcrossTenantsOrCredentials(t *testing.T) {
	live := newLivePostgres(t, 4, time.Minute)

	first := live.open(t)
	pid := one(t, first, backend)
	live.closeAndKeep(t, first)

	scoped := live.guard
	scoped.AllowedDomains = []string{live.fields["host"]}
	renamed := map[string]string{}
	for name, value := range live.fields {
		renamed[name] = value
	}
	renamed["database"] = "template1"
	// The server may trust this address whatever the password is, so what is
	// asked is only that the waiting connection stays with the old one.
	rotated := map[string]string{}
	for name, value := range live.fields {
		rotated[name] = value
	}
	rotated["password"] += "x"
	for name, attempt := range map[string]struct {
		fields map[string]string
		guard  sqlnode.Guard
	}{
		"another tenant":     {live.fields, live.guard.ForTenant("globex")},
		"narrower domains":   {live.fields, scoped},
		"a changed database": {renamed, live.guard},
		"a changed password": {rotated, live.guard},
	} {
		connection, err := sqlnode.Open(context.Background(), sqlnode.DriverPostgres, attempt.fields, attempt.guard)
		if err != nil {
			continue // refused, so not handed the waiting connection either
		}
		if got := one(t, connection, backend); got == pid {
			t.Errorf("%s got the first credential's connection", name)
		}
		_ = connection.Close()
	}
}

func TestATableChangedBetweenRunsDoesNotFailTheNextOne(t *testing.T) {
	live := newLivePostgres(t, 1, time.Minute)
	admin := newLivePostgres(t, 0, time.Minute).open(t)
	defer admin.Close()
	run(t, admin, "DROP TABLE IF EXISTS kf_pool_schema")
	run(t, admin, "CREATE TABLE kf_pool_schema (id int, name text)")
	t.Cleanup(func() {
		last := newLivePostgres(t, 0, time.Minute).open(t)
		run(t, last, "DROP TABLE IF EXISTS kf_pool_schema")
		_ = last.Close()
	})
	run(t, admin, "INSERT INTO kf_pool_schema VALUES (1, 'a')")

	limits := sqlnode.Limits{}
	ctx := context.Background()
	read := func(connection *sqlnode.Connection) (sqlnode.Result, error) {
		return connection.Query(ctx, "SELECT * FROM kf_pool_schema WHERE id = $1", []any{"1"}, limits)
	}
	write := []sqlnode.Statement{
		{SQL: "UPDATE kf_pool_schema SET name = name || $1", Parameters: []any{"!"}},
		{SQL: "SELECT * FROM kf_pool_schema WHERE id = $1", Parameters: []any{"1"}, Returning: true},
	}
	warm := live.open(t)
	if _, err := read(warm); err != nil {
		t.Fatalf("first read: %v", err)
	}
	if _, err := warm.Transaction(ctx, write, limits); err != nil {
		t.Fatalf("first transaction: %v", err)
	}
	live.closeAndKeep(t, warm)

	run(t, admin, "ALTER TABLE kf_pool_schema ADD COLUMN extra text DEFAULT 'x'")
	second := live.open(t)
	result, err := read(second)
	if err != nil {
		t.Fatalf("read after a column was added: %v", err)
	}
	if result.Rows[0]["extra"] != "x" {
		t.Errorf("row = %v, want the new column", result.Rows[0])
	}
	if _, err := second.Transaction(ctx, write, limits); err != nil {
		t.Fatalf("transaction: %v", err)
	}
	live.closeAndKeep(t, second)

	run(t, admin, "ALTER TABLE kf_pool_schema ADD COLUMN more text DEFAULT 'y'")
	third := live.open(t)
	defer third.Close()
	results, err := third.Transaction(ctx, write, limits)
	if err != nil {
		t.Fatalf("transaction after a column was added: %v", err)
	}
	// Once each: the attempt that failed left nothing behind.
	if got := results[1].Rows[0]["name"]; got != "a!!!" {
		t.Errorf("name = %v, want one ! for each of three transactions", got)
	}
}

func TestAStatementThatIsWrongFailsOnAReusedConnectionToo(t *testing.T) {
	live := newLivePostgres(t, 1, time.Minute)
	warm := live.open(t)
	one(t, warm, backend)
	live.closeAndKeep(t, warm)

	connection := live.open(t)
	defer connection.Close()
	_, err := connection.Query(context.Background(), "SELECT nosuchfunction(1)", nil, sqlnode.Limits{})
	if err == nil || !strings.Contains(err.Error(), "nosuchfunction") {
		t.Errorf("error = %v, want the server's own", err)
	}
	one(t, connection, "SELECT 1::text")
}

func TestAConnectionTheServerEndedIsReplaced(t *testing.T) {
	live := newLivePostgres(t, 1, time.Minute)
	first := live.open(t)
	pid := one(t, first, backend)
	live.closeAndKeep(t, first)

	admin := newLivePostgres(t, 0, time.Minute).open(t)
	defer admin.Close()
	one(t, admin, "SELECT pg_terminate_backend($1::text::int)::text", pid)
	one(t, admin, "SELECT pg_sleep(0.2)::text")

	second := live.open(t)
	defer second.Close()
	one(t, second, backend)
}

func TestThePoolKeepsNoMoreThanItIsAllowedAndForNoLonger(t *testing.T) {
	live := newLivePostgres(t, 2, 100*time.Millisecond)

	open := make([]*sqlnode.Connection, 4)
	for index := range open {
		open[index] = live.open(t)
	}
	for _, connection := range open {
		_ = connection.Close()
	}
	waitForIdle(t, live.pool, 2)
	waitForIdle(t, live.pool, 0)

	off := newLivePostgres(t, 0, time.Minute)
	connection := off.open(t)
	_ = connection.Close()
	off.pool.Close()
	if off.pool.Idle() != 0 {
		t.Error("a pool that keeps nothing kept a connection")
	}
}

func TestAClosedPoolKeepsNothing(t *testing.T) {
	live := newLivePostgres(t, 2, time.Minute)
	inUse, waiting := live.open(t), live.open(t)
	live.closeAndKeep(t, waiting)
	live.pool.Close()
	if live.pool.Idle() != 0 {
		t.Error("closing the pool left a connection waiting")
	}
	// A run that outlives the pool still finishes, and then lets go.
	one(t, inUse, backend)
	_ = inUse.Close()
	if live.pool.Idle() != 0 {
		t.Error("a closed pool took a connection back")
	}
}

func TestConcurrentRunsNeverShareAConnection(t *testing.T) {
	live := newLivePostgres(t, 4, time.Minute)
	var group sync.WaitGroup
	for worker := range 8 {
		group.Add(1)
		go func() {
			defer group.Done()
			mine := strings.Repeat("x", worker+1)
			for range 25 {
				connection, err := sqlnode.Open(context.Background(), sqlnode.DriverPostgres, live.fields, live.guard)
				if err != nil {
					t.Errorf("Open() error = %v", err)
					return
				}
				for _, step := range []struct {
					statement  string
					parameters []any
					want       string
				}{
					{"SELECT coalesce(to_regclass('pg_temp.kf_pool_mine')::text, '') AS v", nil, ""},
					{"CREATE TABLE pg_temp.kf_pool_mine AS SELECT '" + mine + "'::text AS v", nil, ""},
					{"SELECT v FROM pg_temp.kf_pool_mine", nil, mine},
				} {
					result, err := connection.Query(context.Background(), step.statement, step.parameters, sqlnode.Limits{})
					if err != nil {
						t.Errorf("%s: %v", step.statement, err)
					} else if len(result.Rows) == 1 && result.Rows[0]["v"] != step.want {
						t.Errorf("%s = %v, want %q", step.statement, result.Rows[0]["v"], step.want)
					}
				}
				_ = connection.Close()
			}
		}()
	}
	group.Wait()
}

// A workflow told that an insert failed can ask which rule it broke.
func TestAFailedStatementSaysWhichRuleItBroke(t *testing.T) {
	live := newLivePostgres(t, 1, time.Minute)
	connection := live.open(t)
	defer connection.Close()
	run(t, connection, "CREATE TEMP TABLE said_accounts (email text CONSTRAINT said_accounts_email_key UNIQUE, age int CONSTRAINT said_adult CHECK (age > 17), name text NOT NULL)")
	run(t, connection, "INSERT INTO said_accounts VALUES ('a@example.com', 20, 'Ada')")
	fails := func(statement string) map[string]any {
		t.Helper()
		_, err := connection.Query(context.Background(), statement, nil, sqlnode.Limits{})
		if err == nil {
			t.Fatalf("%s succeeded", statement)
		}
		var said interface{ ItemErrorFields() map[string]any }
		if !errors.As(err, &said) {
			t.Fatalf("%s: %v says nothing", statement, err)
		}
		return said.ItemErrorFields()
	}
	if got := fails("INSERT INTO said_accounts VALUES ('a@example.com', 20, 'Eve') RETURNING email"); got["code"] != "23505" || got["constraint"] != "said_accounts_email_key" || got["table"] != "said_accounts" {
		t.Errorf("a duplicate says %v", got)
	}
	if got := fails("INSERT INTO said_accounts VALUES ('b@example.com', 2, 'Bo') RETURNING email"); got["code"] != "23514" || got["constraint"] != "said_adult" {
		t.Errorf("a failed check says %v", got)
	}
	if got := fails("INSERT INTO said_accounts VALUES ('c@example.com', 20, NULL) RETURNING email"); got["code"] != "23502" || got["column"] != "name" {
		t.Errorf("a missing value says %v", got)
	}
	if got := fails("SELECT nothing FROM nowhere"); got["code"] != "42P01" || len(got) != 1 {
		t.Errorf("a missing table says %v", got)
	}
}

// Many runs at once take turns with the connections that are kept, instead of
// logging in one by one, and are none the slower for it. Statements that take
// longer than a run is made to wait get connections of their own.
func TestRunsAtOnceShareTheConnectionsThatAreKept(t *testing.T) {
	live := newLivePostgres(t, 3, time.Minute)
	work := func(callers, turns int, statement string) int {
		var mu sync.Mutex
		backends := map[any]bool{}
		var group sync.WaitGroup
		for range callers {
			group.Go(func() {
				for range turns {
					connection, err := sqlnode.Open(context.Background(), sqlnode.DriverPostgres, live.fields, live.guard)
					if err != nil {
						t.Errorf("Open() error = %v", err)
						return
					}
					result, err := connection.Query(context.Background(), statement, nil, sqlnode.Limits{})
					if err != nil || len(result.Rows) != 1 {
						t.Errorf("Query() = %v, %v", result.Rows, err)
					} else {
						mu.Lock()
						backends[result.Rows[0]["pid"]] = true
						mu.Unlock()
					}
					_ = connection.Close()
				}
			})
		}
		group.Wait()
		return len(backends)
	}
	// A slow machine may lose a run its patience, so this is not exactly 3.
	if used := work(24, 10, backend); used > 12 {
		t.Errorf("240 quick runs used %d connections, want about the 3 that are kept", used)
	}
	began := time.Now()
	if used := work(8, 1, "SELECT pg_backend_pid()::text AS pid, pg_sleep(1)::text AS slept"); used != 8 {
		t.Errorf("8 slow runs used %d connections, want one each", used)
	}
	if took := time.Since(began); took > 2500*time.Millisecond {
		t.Errorf("8 slow runs took %s, want them side by side", took)
	}
}

package sqlnode

import (
	"context"
	"io"
	"net"
	"net/url"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
)

func livePoolCredential(t *testing.T) (map[string]string, Guard) {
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
	return map[string]string{
		"host": parsed.Hostname(), "port": parsed.Port(), "user": parsed.User.Username(), "password": password,
		"database": strings.TrimPrefix(parsed.Path, "/"), "sslMode": "disable",
	}, Guard{Tenant: "acme", Policy: safehttp.Policy{
		AllowedPrivateEndpoints: []string{parsed.Hostname() + ":" + parsed.Port()},
	}}
}

// The statement guard refuses SET, and a run that calls set_config is not
// reused, but a function can do either out of sight. This is what remains then.
func TestResetLeavesNothingOfTheSession(t *testing.T) {
	fields, guard := livePoolCredential(t)
	pool := NewPool(1, time.Minute)
	defer pool.Close()
	guard.Pool = pool
	connection, err := Open(context.Background(), DriverPostgres, fields, guard)
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	defer connection.db.Close()
	const state = `SELECT pg_backend_pid()::text || current_user || current_setting('search_path') || current_setting('timezone')
		|| (SELECT count(*) FROM pg_prepared_statements) || (SELECT count(*) FROM pg_listening_channels())
		|| (SELECT count(*) FROM pg_locks WHERE locktype = 'advisory' AND pid = pg_backend_pid())
		|| coalesce(to_regclass('pg_temp.kf_pool_leak')::text, 'gone') || coalesce(current_setting('app.uid', true), '')`
	read := func() (all string) {
		t.Helper()
		// Unprepared, so that reading the session does not change it.
		if err := connection.db.QueryRow(state, pgx.QueryExecModeSimpleProtocol).Scan(&all); err != nil {
			t.Fatalf("read the session: %v", err)
		}
		return all
	}
	before := read()
	for _, statement := range []string{
		"SET search_path TO pg_catalog", "SET timezone TO 'Asia/Jakarta'", "SET app.uid TO '42'",
		"CREATE TEMP TABLE kf_pool_leak (id int)", "SELECT pg_advisory_lock(771122)", "LISTEN kf_pool_channel",
		"PREPARE kf_pool_statement AS SELECT 1", "SET ROLE pg_read_all_data",
	} {
		if _, err := connection.db.Exec(statement, pgx.QueryExecModeSimpleProtocol); err != nil {
			t.Fatalf("%s: %v", statement, err)
		}
	}
	if read() == before {
		t.Fatal("the session did not change, so nothing is proved")
	}
	if err := connection.session.reset(context.Background()); err != nil {
		t.Fatalf("reset() error = %v", err)
	}
	if after := read(); after != before {
		t.Errorf("session after a reset = %q, want %q", after, before)
	}
}

// A connection a firewall forgot answers nothing. It must cost a run two
// seconds and not its whole time limit.
func TestAConnectionThatWentSilentIsReplaced(t *testing.T) {
	fields, guard := livePoolCredential(t)
	server := net.JoinHostPort(fields["host"], fields["port"])
	proxy, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer proxy.Close()
	var silent atomic.Int64 // connections with a number up to this one say nothing
	go func() {
		for number := int64(1); ; number++ {
			near, err := proxy.Accept()
			if err != nil {
				return
			}
			far, err := net.Dial("tcp", server)
			if err != nil {
				return
			}
			go func() { _, _ = io.Copy(near, far) }()
			go func(number int64) {
				buffer := make([]byte, 64<<10)
				for {
					count, err := near.Read(buffer)
					if err != nil {
						_ = far.Close()
						return
					}
					if number > silent.Load() {
						_, _ = far.Write(buffer[:count])
					}
				}
			}(number)
		}
	}()
	host, port, _ := net.SplitHostPort(proxy.Addr().String())
	fields["host"], fields["port"] = host, port
	guard.Policy.AllowedPrivateEndpoints = []string{proxy.Addr().String()}
	pool := NewPool(4, time.Minute)
	defer pool.Close()
	guard.Pool = pool

	var open []*Connection
	for range 4 {
		connection, err := Open(context.Background(), DriverPostgres, fields, guard)
		if err != nil {
			t.Fatalf("Open() error = %v", err)
		}
		open = append(open, connection)
	}
	for _, connection := range open {
		_ = connection.Close()
	}
	pool.resets.Wait()
	if pool.Idle() != 4 {
		t.Fatalf("%d connections were kept, want 4", pool.Idle())
	}
	silent.Store(4)
	pool.now = func() time.Time { return time.Now().Add(2 * time.Second) }
	started := time.Now()
	second, err := Open(context.Background(), DriverPostgres, fields, guard)
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	defer second.Close()
	if _, err := second.Query(context.Background(), "SELECT 1", nil, Limits{}); err != nil {
		t.Errorf("query: %v", err)
	}
	if took := time.Since(started); took > 2*poolCheckTimeout {
		t.Errorf("four silent connections cost %s", took)
	}
}

// A server that has no connection left may have given its last to a session
// that waits here, under another credential.
func TestIdleConnectionsMakeRoomOnAFullServer(t *testing.T) {
	fields, guard := livePoolCredential(t)
	admin, err := Open(context.Background(), DriverPostgres, fields, guard)
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	defer admin.db.Close()
	exec := func(statement string) {
		t.Helper()
		if _, err := admin.db.Exec(statement); err != nil {
			t.Fatalf("%s: %v", statement, err)
		}
	}
	exec("DROP ROLE IF EXISTS kf_pool_small")
	exec("CREATE ROLE kf_pool_small LOGIN PASSWORD 'small' CONNECTION LIMIT 1")
	defer exec("DROP ROLE IF EXISTS kf_pool_small")
	pool := NewPool(2, time.Minute)
	defer pool.Close()
	guard.Pool = pool
	small := map[string]string{}
	for name, value := range fields {
		small[name] = value
	}
	small["user"], small["password"] = "kf_pool_small", "small"

	for run := range 6 {
		tenant := guard.ForTenant([]string{"acme", "globex"}[run%2])
		connection, err := Open(context.Background(), DriverPostgres, small, tenant)
		if err != nil {
			t.Fatalf("run %d: %v", run+1, err)
		}
		_ = connection.Close()
	}

	// One that is in use is not ours to take.
	held, err := Open(context.Background(), DriverPostgres, small, guard)
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	defer held.Close()
	second, err := Open(context.Background(), DriverPostgres, small, guard)
	if full, _ := serverFull(err); !full {
		if second != nil {
			_ = second.Close()
		}
		t.Errorf("error = %v, want the server's own refusal", err)
	}
}

func TestARunThatHasEndedLeavesTheIdleConnections(t *testing.T) {
	fields, guard := livePoolCredential(t)
	pool := NewPool(1, time.Minute)
	defer pool.Close()
	guard.Pool = pool
	connection, err := Open(context.Background(), DriverPostgres, fields, guard)
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	_ = connection.Close()
	pool.resets.Wait()
	pool.now = func() time.Time { return time.Now().Add(2 * time.Second) }
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Open(ended, DriverPostgres, fields, guard); err == nil {
		t.Error("a run that had ended opened a connection")
	}
	if pool.Idle() != 1 {
		t.Error("a run that had ended cost the next one its connection")
	}
}

// A server that cannot reset is not asked again on every run, and a connection
// that failed during its run says nothing about that.
func TestOnlyARefusedResetTurnsPoolingOffForACredential(t *testing.T) {
	fields, guard := livePoolCredential(t)
	pool := NewPool(1, time.Minute)
	defer pool.Close()
	guard.Pool = pool
	connection, err := Open(context.Background(), DriverPostgres, fields, guard)
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	_ = connection.postgres.Close(context.Background())
	_ = connection.Close()
	pool.resets.Wait()
	if len(pool.refused) != 0 || pool.Idle() != 0 {
		t.Errorf("refused = %d, idle = %d after a connection that ended, want neither", len(pool.refused), pool.Idle())
	}
}

// The statement guard refuses BEGIN, so no node can leave a transaction open
// today. The pool does not lean on that: it asks the server.
func TestAConnectionLeftInATransactionIsNotReused(t *testing.T) {
	fields, guard := livePoolCredential(t)
	pool := NewPool(1, time.Minute)
	defer pool.Close()
	guard.Pool = pool

	process := func(connection *Connection) (pid int, status string) {
		t.Helper()
		if err := connection.db.QueryRow("SELECT pg_backend_pid(), coalesce(to_regclass('kf_pool_open')::text, 'gone')").Scan(&pid, &status); err != nil {
			t.Fatalf("read the session: %v", err)
		}
		return pid, status
	}
	first, err := Open(context.Background(), DriverPostgres, fields, guard)
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	pid, _ := process(first)
	if _, err := first.db.Exec("BEGIN; CREATE TABLE kf_pool_open (id int)"); err != nil {
		t.Fatalf("BEGIN: %v", err)
	}
	_ = first.Close()
	pool.resets.Wait()

	second, err := Open(context.Background(), DriverPostgres, fields, guard)
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	defer second.Close()
	if next, table := process(second); next == pid || table != "gone" {
		t.Errorf("the next run got process %d (the first had %d) and sees table %q", next, pid, table)
	}
}

func TestTwoCredentialsNeverSpellTheSameKey(t *testing.T) {
	t.Parallel()

	pool := NewPool(1, time.Minute)
	guard := Guard{Tenant: "acme"}
	base := map[string]string{"host": "db", "user": "app", "password": "secret"}
	keys := map[poolKey]string{pool.key(DriverPostgres, base, guard): "the credential itself"}
	for name, attempt := range map[string]struct {
		fields map[string]string
		guard  Guard
	}{
		"another tenant":      {base, Guard{Tenant: "globex"}},
		"a boundary moved":    {map[string]string{"host": "db", "user": "apps", "password": "ecret"}, guard},
		"a field in another":  {map[string]string{"host": "db", "user": "app\x00password\x00secret"}, guard},
		"a new password":      {map[string]string{"host": "db", "user": "app", "password": "rotated"}, guard},
		"tenant and fields":   {base, Guard{Tenant: "acmehost"}},
		"an allowed domain":   {base, Guard{Tenant: "acme", AllowedDomains: []string{"db"}}},
		"two allowed domains": {base, Guard{Tenant: "acme", AllowedDomains: []string{"db", "other"}}},
	} {
		key := pool.key(DriverPostgres, attempt.fields, attempt.guard)
		if same, taken := keys[key]; taken {
			t.Errorf("%s has the key of %s", name, same)
		}
		keys[key] = name
	}
	again := pool.key(DriverPostgres, map[string]string{"password": "secret", "user": "app", "host": "db"}, guard)
	if keys[again] != "the credential itself" {
		t.Error("the same credential got another key")
	}
}

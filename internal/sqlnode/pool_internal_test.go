package sqlnode

import (
	"context"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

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

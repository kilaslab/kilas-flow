package nodes

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/kilaslab/kilas-flow/internal/ai"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
	"github.com/kilaslab/kilas-flow/internal/sqlnode"
)

// A table that does not exist is Postgres's undefined_table, however deep the
// driver and the reader wrapped it; nothing else is.
func TestMissingTableIsUndefinedTableOnly(t *testing.T) {
	t.Parallel()
	wrapped := fmt.Errorf("read the chat history: %w", fmt.Errorf("query failed: %w", &pgconn.PgError{Code: "42P01"}))
	if !missingTable(wrapped) {
		t.Error("a wrapped 42P01 is not read as a missing table")
	}
	for _, err := range []error{nil, errors.New(`relation "x" does not exist`), &pgconn.PgError{Code: "42501"}} {
		if missingTable(err) {
			t.Errorf("missingTable(%v) = true", err)
		}
	}
}

type liveCredentials map[string]engine.Credential

func (store liveCredentials) ResolveCredential(_ context.Context, id string) (engine.Credential, error) {
	credential, found := store[id]
	if !found {
		return engine.Credential{}, errors.New("no such credential")
	}
	return credential, nil
}

// A visitor's history read runs no DDL: on a database where the chat's table
// does not exist yet it answers an empty conversation and leaves the table
// uncreated, where the agent's own first read would create it.
func TestAChatHistoryReadCreatesNoTableOnLivePostgres(t *testing.T) {
	dsn := os.Getenv("KILASFLOW_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("set KILASFLOW_TEST_POSTGRES_DSN to run the live Postgres coverage")
	}
	parsed, err := pgx.ParseConfig(dsn)
	if err != nil {
		t.Fatalf("ParseConfig() error = %v", err)
	}
	ctx := context.Background()
	admin, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("Connect() error = %v", err)
	}
	t.Cleanup(func() { _ = admin.Close(context.Background()) })
	table := "kf_chat_absent_" + strconv.FormatInt(time.Now().UnixNano(), 36)
	t.Cleanup(func() { _, _ = admin.Exec(context.Background(), `DROP TABLE IF EXISTS `+table) })

	memory := &postgresChatMemory{
		request: engine.Request{
			Execution: engine.ExecutionContext{TenantID: "tenant-a"},
			Credentials: liveCredentials{"cred-pg": {ID: "cred-pg", Type: "postgres", Fields: map[string]string{
				"host": parsed.Host, "port": strconv.Itoa(int(parsed.Port)),
				"database": parsed.Database, "user": parsed.User, "password": parsed.Password, "sslMode": "disable",
			}}},
		},
		credentialID: "cred-pg", table: table,
		// The zero Guard's default-deny policy refuses the loopback test
		// database, so admit exactly the endpoint the DSN names, as the
		// other live SQL tests do.
		guard: sqlnode.Guard{Policy: safehttp.Policy{
			AllowedPrivateEndpoints: []string{net.JoinHostPort(parsed.Host, strconv.Itoa(int(parsed.Port)))},
		}},
	}
	session := ai.SessionKey{TenantID: "tenant-a", WorkflowID: "wf", SessionID: "visitor"}
	messages, err := memory.ReadHistory(ctx, session, ai.Retention{MaxMessages: 10})
	if err != nil || len(messages) != 0 {
		t.Fatalf("ReadHistory() = %v, %v; want an empty conversation", messages, err)
	}
	var exists bool
	if err := admin.QueryRow(ctx, `SELECT to_regclass($1) IS NOT NULL`, table).Scan(&exists); err != nil {
		t.Fatalf("to_regclass: %v", err)
	}
	if exists {
		t.Errorf("the history read created %s", table)
	}
}

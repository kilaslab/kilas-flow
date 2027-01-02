package sqlnode_test

import (
	"context"
	"errors"
	"maps"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/kilaslab/kilas-flow/internal/sqlnode"
)

// A read sent in one round trip answers exactly as one sent through
// database/sql: values, column types, truncation.
func TestReadsAnswerTheSameBothWays(t *testing.T) {
	live := newLivePostgres(t, 2, time.Minute)
	setup := live.open(t)
	run(t, setup, "DROP TABLE IF EXISTS read_types")
	run(t, setup, "DROP TYPE IF EXISTS read_mood")
	run(t, setup, "CREATE TYPE read_mood AS ENUM ('calm', 'cross')")
	run(t, setup, "CREATE TABLE read_types (id int PRIMARY KEY, mood read_mood, note varchar(20), at timestamptz)")
	run(t, setup, "INSERT INTO read_types VALUES (1, 'calm', 'a', '2026-01-02 03:04:05.678+07'), (2, NULL, NULL, NULL), (3, 'cross', 'c', now())")
	live.closeAndKeep(t, setup)
	t.Cleanup(func() {
		cleanup := live.open(t)
		defer cleanup.Close()
		run(t, cleanup, "DROP TABLE IF EXISTS read_types")
		run(t, cleanup, "DROP TYPE IF EXISTS read_mood")
	})
	ordinary := live.guard
	ordinary.Pool = nil

	for _, test := range []struct {
		statement  string
		parameters []any
	}{
		{statement: "SELECT true AS a, false AS b, NULL::bool AS c"},
		{statement: "SELECT 1::smallint AS a, 2::int AS b, 9007199254740993::bigint AS c, NULL::int AS d"},
		{statement: "SELECT 1.50::numeric(10,2) AS a, 'NaN'::numeric AS b, 0.1::real AS c, 0.1::double precision AS d, 'Infinity'::float8 AS e"},
		{statement: "SELECT 'x'::text AS a, 'y'::varchar AS b, 'z'::char(3) AS c, ''::text AS d, 'n'::name AS e"},
		{statement: "SELECT '2026-02-03'::date AS a, '2026-02-03 04:05:06.789'::timestamp AS b, '2026-02-03 04:05:06+07'::timestamptz AS c, '04:05:06'::time AS d, '1 day 2 hours'::interval AS e"},
		{statement: "SELECT 'infinity'::date AS a, '-infinity'::timestamptz AS b, '0044-03-15 BC'::date AS c"},
		{statement: `SELECT '{"a": [1, null]}'::json AS a, '{"b":  2}'::jsonb AS b, 'null'::jsonb AS c, '<a/>'::xml AS d, '\x00ff'::bytea AS e`},
		{statement: "SELECT ARRAY[1,2,NULL]::int[] AS a, ARRAY['x','y z']::text[] AS b, '{}'::uuid[] AS c, ROW(1,'x')::text AS d"},
		{statement: `SELECT ARRAY[['a','b'],['c,d',NULL]] AS a, ARRAY[9007199254740993, 7]::bigint[] AS b, ARRAY[1.50]::numeric[] AS c, ARRAY['{"k": "v"}']::jsonb[] AS d, ARRAY['calm']::read_mood[] AS e, '{"id": 9007199254740993}'::jsonb AS f`},
		{statement: `SELECT '{"a": 1}'::json AS same, 'text' AS same`},
		{statement: "SELECT '6f2c1f5e-3c55-4f0a-9d8a-1a2b3c4d5e6f'::uuid AS a, '10.0.0.1/24'::inet AS b, '08:00:2b:01:02:03'::macaddr AS c, 42::oid AS d, '(1,2)'::point AS e, '[1,5)'::int4range AS f"},
		{statement: "SELECT id, mood, note, at FROM read_types ORDER BY id"},
		{statement: "SELECT mood FROM read_types WHERE mood = $1", parameters: []any{"calm"}},
		{statement: "SELECT 1 AS same, 2 AS same"},
		{statement: "SELECT * FROM read_types WHERE id > 99"},
		{statement: "SELECT n FROM generate_series(1, 50) AS n"},
		{statement: "SELECT $1::bigint AS a, $2::text AS b, $3::bool AS c, $4::text AS d", parameters: []any{float64(7), "seven", true, nil}},
		{statement: "SELECT $1::bigint AS a", parameters: []any{"12"}},
		{statement: "SELECT id FROM read_types WHERE id = $1", parameters: []any{float64(3)}},
		{statement: "SELECT note FROM read_types WHERE note IN ($1, $2) ORDER BY note", parameters: []any{"a", "c"}},
		{statement: "WITH r AS (SELECT count(*) AS n FROM read_types) SELECT n FROM r;"},
		{statement: "SELECT $1::jsonb AS a", parameters: []any{map[string]any{"k": "v"}}},
		// Refused by the server, or by the driver before it: the same words.
		{statement: "SELECT nope FROM read_types"},
		{statement: "SELECT 1 / (id - 1) FROM read_types"},
		{statement: "SELECT $1::int AS a", parameters: []any{"many"}},
		{statement: "SELECT $1::int AS a"},
		{statement: "SELEC 1"},
	} {
		for _, limits := range []sqlnode.Limits{{MaxRows: 20}, {MaxRows: 20, Nested: true}} {
			plain := openWith(t, live.fields, ordinary)
			want, wantErr := plain.Query(context.Background(), test.statement, test.parameters, limits)
			plain.Close()
			pooled := live.open(t)
			// Twice: what the driver learnt the first time is used the second.
			for range 2 {
				got, gotErr := pooled.Query(context.Background(), test.statement, test.parameters, limits)
				if (gotErr == nil) != (wantErr == nil) || (gotErr != nil && gotErr.Error() != wantErr.Error()) {
					t.Errorf("%s: error %v, want %v", test.statement, gotErr, wantErr)
				}
				if !reflect.DeepEqual(got, want) {
					t.Errorf("%s:\n got %#v\nwant %#v", test.statement, got, want)
				}
			}
			if wantErr == nil && pooled.NeedsResetForTest() {
				t.Errorf("%s: went the ordinary way", test.statement)
			}
			pooled.Close()
		}
	}
}

// What a query cannot say for itself, the server says: a view that writes is
// refused as a read, changes nothing, and is then run the ordinary way.
func TestAReadThatWouldWriteIsRefusedAsOne(t *testing.T) {
	live := newLivePostgres(t, 1, time.Minute)
	connection := live.open(t)
	defer connection.Close()
	for _, statement := range []string{
		"DROP VIEW IF EXISTS read_sneaky", "DROP TABLE IF EXISTS read_log", "DROP SEQUENCE IF EXISTS read_seq",
		"CREATE TABLE read_log (id int)", "CREATE SEQUENCE read_seq", "CREATE VIEW read_sneaky AS SELECT nextval('read_seq') AS n",
	} {
		run(t, connection, statement)
	}
	defer func() {
		run(t, connection, "DROP VIEW read_sneaky")
		run(t, connection, "DROP SEQUENCE read_seq")
		run(t, connection, "DROP TABLE read_log")
	}()
	live2 := live.open(t)
	defer live2.Close()
	if _, err := live2.ReadForTest(context.Background(), "SELECT n FROM read_sneaky", nil, 10); !errors.Is(err, sqlnode.ErrMayAct) {
		t.Fatalf("error = %v, want ErrMayAct", err)
	}
	if live2.NeedsResetForTest() {
		t.Error("a refused read left the session to be cleaned")
	}
	if got := one(t, live2, "SELECT n FROM read_sneaky"); got != int64(1) {
		t.Errorf("the first value of the sequence is %v, want 1: the refused read took one", got)
	}
}

// A caller that must know beforehand that a query does nothing but read is not
// given one that hides more. A READ ONLY transaction does not refuse the
// advisory lock here, as it does not refuse pg_notify.
func TestAQueryOfMoreThanTablesIsNotRun(t *testing.T) {
	live := newLivePostgres(t, 2, time.Minute)
	setup := live.open(t)
	defer setup.Close()
	drop := func() {
		run(t, setup, "DROP VIEW IF EXISTS read_calls")
		run(t, setup, "DROP TABLE IF EXISTS read_plain")
	}
	drop()
	defer drop()
	run(t, setup, "CREATE TABLE read_plain (n int)")
	run(t, setup, "INSERT INTO read_plain VALUES (7)")
	run(t, setup, "CREATE VIEW read_calls AS SELECT n, pg_try_advisory_lock(470011) AS held FROM read_plain")
	locks := func() any {
		return one(t, setup, "SELECT count(*) FROM pg_locks WHERE locktype = 'advisory' AND objid = 470011")
	}
	read := func(statement string) (sqlnode.Result, error) {
		connection := live.open(t)
		defer connection.Close()
		return connection.QueryTables(context.Background(), statement, nil, sqlnode.Limits{MaxRows: 5})
	}
	for range 2 {
		for _, statement := range []string{
			"SELECT n FROM read_calls", "SELECT * FROM read_plain WHERE n IN (SELECT n FROM read_calls)",
			"WITH c AS (SELECT * FROM read_calls) SELECT count(*) FROM c", "SELECT pg_try_advisory_lock(470011)", "SELECT nope FROM read_plain",
		} {
			if result, err := read(statement); !errors.Is(err, sqlnode.ErrMayAct) {
				t.Errorf("%s = %v, %v, want ErrMayAct", statement, result, err)
			}
		}
		for _, statement := range []string{"SELECT n FROM read_plain", "SELECT 7 AS n", "SELECT p.n FROM read_plain AS p JOIN pg_catalog.pg_class AS c ON c.relname = 'read_plain'"} {
			if result, err := read(statement); err != nil || len(result.Rows) != 1 || result.Rows[0]["n"] != int64(7) {
				t.Errorf("%s = %v, %v, want 7", statement, result, err)
			}
		}
		if held := locks(); held != int64(0) {
			t.Fatalf("a query that was not to run took %v locks", held)
		}
	}

	// A table that becomes a view is noticed when the answer is asked for anew.
	defer sqlnode.SetTablesCheckedForForTest(0)()
	run(t, setup, "DROP VIEW read_calls")
	run(t, setup, "ALTER TABLE read_plain RENAME TO read_plain_2")
	defer run(t, setup, "DROP TABLE read_plain_2")
	defer run(t, setup, "DROP VIEW read_plain")
	run(t, setup, "CREATE VIEW read_plain AS SELECT n, pg_try_advisory_lock(470011) AS held FROM read_plain_2")
	if result, err := read("SELECT n FROM read_plain"); !errors.Is(err, sqlnode.ErrMayAct) || locks() != int64(0) {
		t.Errorf("a table that became a view = %v, %v with %v locks", result, err, locks())
	}
}

// Nor one that calls a function of somebody's own in a way its text does not
// show. A function that says it does not act is taken at its word, as the
// server takes it.
func TestAHiddenCallIsNoRead(t *testing.T) {
	live := newLivePostgres(t, 1, time.Minute)
	owner, err := pgx.Connect(context.Background(), os.Getenv("KILASFLOW_TEST_POSTGRES_DSN"))
	if err != nil {
		t.Fatal(err)
	}
	defer owner.Close(context.Background())
	defer sqlnode.SetTablesCheckedForForTest(0)()
	const reset = `DROP SCHEMA IF EXISTS read_hidden CASCADE; CREATE SCHEMA read_hidden; CREATE TABLE read_hidden.plain (n int); INSERT INTO read_hidden.plain VALUES (7);
		CREATE TABLE read_hidden.parted (n int) PARTITION BY LIST (n); CREATE TABLE read_hidden.part PARTITION OF read_hidden.parted FOR VALUES IN (7); INSERT INTO read_hidden.parted VALUES (7);`
	const act = ` AS 'SELECT pg_try_advisory_xact_lock(470013)' LANGUAGE sql `
	defer func() {
		if _, err := owner.Exec(context.Background(), "DROP SCHEMA read_hidden CASCADE"); err != nil {
			t.Error(err)
		}
	}()
	for _, test := range []struct {
		name, define, query string
		reads               bool
	}{
		{"nothing", "", "SELECT n FROM read_hidden.plain", true},
		{"partitions", "", "SELECT n FROM read_hidden.parted", true},
		{"a function it does not name", "CREATE FUNCTION read_hidden.elsewhere(int) RETURNS bool" + act, "SELECT n FROM read_hidden.plain", true},
		{"a function as a field", "CREATE FUNCTION read_hidden.hails(read_hidden.plain) RETURNS bool" + act, "SELECT t.hails FROM read_hidden.plain AS t", false},
		{"a function that does not act", "CREATE FUNCTION read_hidden.hails(read_hidden.plain) RETURNS int AS 'SELECT 1' LANGUAGE sql IMMUTABLE", "SELECT n FROM read_hidden.plain AS hails", true},
		{"an overload", "CREATE FUNCTION public.lower(int) RETURNS bool" + act, "SELECT lower(n) FROM read_hidden.plain", false},
		{"an operator", "CREATE FUNCTION read_hidden.hails(int, int) RETURNS bool" + act + "; CREATE OPERATOR public.#### (LEFTARG = int, RIGHTARG = int, FUNCTION = read_hidden.hails)", "SELECT n #### 1 FROM read_hidden.plain", false},
		{"a cast", "CREATE TYPE read_hidden.mark AS (b bool); CREATE FUNCTION read_hidden.hails(int) RETURNS read_hidden.mark AS 'SELECT ROW(true)::read_hidden.mark' LANGUAGE sql; CREATE CAST (int AS read_hidden.mark) WITH FUNCTION read_hidden.hails(int)", "SELECT CAST(n AS read_hidden.mark) FROM read_hidden.plain", false},
		{"the check of a domain", "CREATE FUNCTION read_hidden.hails(int) RETURNS bool" + act + "; CREATE DOMAIN read_hidden.checked AS int CHECK (read_hidden.hails(VALUE))", "SELECT CAST(n AS read_hidden.checked) FROM read_hidden.plain", false},
	} {
		if _, err := owner.Exec(context.Background(), "DROP FUNCTION IF EXISTS public.lower(int); DROP OPERATOR IF EXISTS public.#### (int, int);"+reset+test.define); err != nil {
			t.Fatalf("%s: %v", test.name, err)
		}
		connection := live.open(t)
		_, err := connection.QueryTables(context.Background(), test.query, nil, sqlnode.Limits{MaxRows: 5})
		connection.Close()
		if (err == nil) != test.reads || (err != nil && !errors.Is(err, sqlnode.ErrMayAct)) {
			t.Errorf("%s: error = %v, want it read: %v", test.name, err, test.reads)
		}
	}
	if _, err := owner.Exec(context.Background(), "DROP FUNCTION IF EXISTS public.lower(int); DROP OPERATOR IF EXISTS public.#### (int, int)"); err != nil {
		t.Error(err)
	}
}

// Policies run functions as well, for everybody they apply to.
func TestATableWithPoliciesIsNotReadAsOne(t *testing.T) {
	live := newLivePostgres(t, 1, time.Minute)
	// The node sends no statement about roles.
	owner, err := pgx.Connect(context.Background(), os.Getenv("KILASFLOW_TEST_POSTGRES_DSN"))
	if err != nil {
		t.Fatal(err)
	}
	defer owner.Close(context.Background())
	do := func(statement string) {
		t.Helper()
		if _, err := owner.Exec(context.Background(), statement); err != nil {
			t.Fatalf("%s: %v", statement, err)
		}
	}
	for _, statement := range []string{
		"DROP TABLE IF EXISTS read_policed", "DROP ROLE IF EXISTS read_policed_user", "CREATE ROLE read_policed_user LOGIN PASSWORD 'policed'",
		"CREATE TABLE read_policed (n int)", "GRANT SELECT ON read_policed TO read_policed_user",
	} {
		do(statement)
	}
	defer func() {
		do("DROP TABLE read_policed")
		do("DROP ROLE read_policed_user")
	}()
	fields := maps.Clone(live.fields)
	fields["user"], fields["password"] = "read_policed_user", "policed"
	read := func() error {
		connection := openWith(t, fields, live.guard)
		defer connection.Close()
		_, err := connection.QueryTables(context.Background(), "SELECT n FROM read_policed", nil, sqlnode.Limits{MaxRows: 5})
		return err
	}
	defer sqlnode.SetTablesCheckedForForTest(0)()
	if err := read(); err != nil {
		t.Errorf("without policies the error is %v", err)
	}
	do("ALTER TABLE read_policed ENABLE ROW LEVEL SECURITY")
	if err := read(); !errors.Is(err, sqlnode.ErrMayAct) {
		t.Errorf("with policies the error is %v, want ErrMayAct", err)
	}
}

// A read leaves its session for the next run as it was, uncleaned and in use
// at once; anything else has it cleaned first.
func TestOnlyWhatIsNoReadIsCleanedUpAfter(t *testing.T) {
	live := newLivePostgres(t, 1, time.Minute)
	first := live.open(t)
	if one(t, first, "SELECT 1 AS one"); first.NeedsResetForTest() {
		t.Error("a read has its session cleaned")
	}
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	if live.pool.Idle() != 1 {
		t.Error("the connection of a read did not come back at once")
	}
	second := live.open(t)
	if got := one(t, second, "SELECT set_config('search_path', 'pg_catalog', false)"); got != "pg_catalog" {
		t.Fatalf("set_config answered %v", got)
	}
	if !second.NeedsResetForTest() {
		t.Error("a setting is not cleaned up")
	}
	// The run that made the setting reads under it.
	if got := one(t, second, "SELECT current_setting('search_path') AS path"); got != "pg_catalog" {
		t.Errorf("the run's own setting reads %v", got)
	}
	second.Close()
}

// A table that changed under a query the connection knows still answers right.
func TestAReadSurvivesAChangedTable(t *testing.T) {
	live := newLivePostgres(t, 1, time.Minute)
	other := openWith(t, live.fields, func() sqlnode.Guard { guard := live.guard; guard.Pool = nil; return guard }())
	defer other.Close()
	run(t, other, "DROP TABLE IF EXISTS read_changes")
	run(t, other, "CREATE TABLE read_changes (id int, code int)")
	run(t, other, "INSERT INTO read_changes VALUES (1, 5)")
	defer run(t, other, "DROP TABLE read_changes")
	read := func(parameter any) any {
		connection := live.open(t)
		defer connection.Close()
		return one(t, connection, "SELECT code FROM read_changes WHERE code = $1", parameter)
	}
	if got := read(float64(5)); got != int64(5) {
		t.Fatalf("code = %#v, want 5", got)
	}
	run(t, other, "ALTER TABLE read_changes ALTER code TYPE text")
	if got := read("5"); got != "5" {
		t.Errorf("code = %#v after it became text, want \"5\"", got)
	}
	run(t, other, "ALTER TABLE read_changes ALTER code TYPE numeric USING 5000000000")
	if got := read(float64(5000000000)); got != "5000000000" {
		t.Errorf("code = %#v after it became numeric, want \"5000000000\"", got)
	}
}

// A read that takes too long ends as any query does, and its connection with it.
func TestAReadIsBoundedByTheStatementTimeout(t *testing.T) {
	live := newLivePostgres(t, 1, time.Minute)
	connection := live.open(t)
	// Long enough for a busy server to have begun: PostgreSQL ignores a request
	// to cancel that comes before the query does.
	_, err := connection.Query(context.Background(),
		"SELECT count(*) FROM generate_series(1, 100000000) a, generate_series(1, 1000) b", nil, sqlnode.Limits{Timeout: 2 * time.Second})
	if err == nil || !strings.Contains(err.Error(), "deadline") {
		t.Fatalf("error = %v, want a timeout", err)
	}
	connection.Close()
	next := live.open(t)
	defer next.Close()
	one(t, next, "SELECT 1 AS one")
	// The server is told as well: it would work on it for an hour.
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		running := one(t, next, "SELECT count(*) FROM pg_stat_activity WHERE state = 'active' AND query LIKE '%generate_series(1, 1000) b%' AND pid <> pg_backend_pid()")
		if running == int64(0) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("%v such queries still run", running)
		}
	}
}

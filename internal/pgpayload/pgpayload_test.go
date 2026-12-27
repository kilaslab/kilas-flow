package pgpayload

import (
	"bytes"
	"context"
	"database/sql"
	"os"
	"runtime"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/stdlib"
)

func arrays() map[string]Array {
	return map[string]Array{
		"none": {}, "nil": nil, "one": {[]byte("a")}, "with a null and an empty one": {nil, {}, []byte("b")},
		"large": {bytes.Repeat([]byte("x"), 600_000), bytes.Repeat([]byte{0, 0xff}, 300_000), []byte("c")},
	}
}

// The wrapper makes room and changes nothing: with it and without it a
// connection sends the same bytes, and with it in one piece.
func TestAnArrayIsSentAsThePlainOne(t *testing.T) {
	plain, taught := pgtype.NewMap(), pgtype.NewMap()
	taught.TryWrapEncodePlanFuncs = append([]pgtype.TryWrapEncodePlanFunc{wrapArray}, taught.TryWrapEncodePlanFuncs...)
	for name, array := range arrays() {
		for _, format := range []int16{pgtype.BinaryFormatCode, pgtype.TextFormatCode} {
			want, err := plain.Encode(pgtype.ByteaArrayOID, format, [][]byte(array), []byte("before"))
			if err != nil {
				t.Fatal(err)
			}
			for by, types := range map[string]*pgtype.Map{"a taught connection": taught, "any other": plain} {
				got, err := types.Encode(pgtype.ByteaArrayOID, format, array, []byte("before"))
				if err != nil || !bytes.Equal(got, want) || (got == nil) != (want == nil) {
					t.Errorf("%s in format %d by %s: %d bytes, %v, want %d", name, format, by, len(got), err, len(want))
				}
			}
		}
	}
	if allocations := testing.AllocsPerRun(10, func() {
		if _, err := taught.Encode(pgtype.ByteaArrayOID, pgtype.BinaryFormatCode, arrays()["large"], nil); err != nil {
			t.Fatal(err)
		}
	}); allocations > 40 {
		t.Errorf("%.0f allocations", allocations)
	}
}

func TestAnArrayArrivesAsItWas(t *testing.T) {
	dsn := os.Getenv("KILASFLOW_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("set KILASFLOW_TEST_POSTGRES_DSN to run against a server")
	}
	config, err := pgx.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	for by, db := range map[string]*sql.DB{"a taught connection": stdlib.OpenDB(*config, Options()...), "any other": stdlib.OpenDB(*config)} {
		defer db.Close()
		for name, array := range arrays() {
			if len(array) == 0 {
				continue
			}
			rows, err := db.QueryContext(context.Background(), "SELECT part FROM unnest($1::bytea[]) WITH ORDINALITY AS sent(part, at) ORDER BY at", array)
			if err != nil {
				t.Fatalf("%s by %s: %v", name, by, err)
			}
			at := 0
			for ; rows.Next(); at++ {
				var part []byte
				if err := rows.Scan(&part); err != nil {
					t.Fatal(err)
				}
				if !bytes.Equal(part, array[at]) || (part == nil) != (array[at] == nil) {
					t.Errorf("%s by %s: part %d arrived as %d bytes, want %d", name, by, at, len(part), len(array[at]))
				}
			}
			if err := rows.Err(); err != nil || at != len(array) {
				t.Errorf("%s by %s: %d parts, %v, want %d", name, by, at, err, len(array))
			}
		}
	}
}

// A connection back in its pool holds nothing of what it sent, however the
// query went.
func TestAnIdleConnectionHoldsNoLargeParameter(t *testing.T) {
	dsn := os.Getenv("KILASFLOW_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("set KILASFLOW_TEST_POSTGRES_DSN to run against a server")
	}
	config, err := pgx.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	db := stdlib.OpenDB(*config, Options()...)
	defer db.Close()
	heap := func() uint64 {
		runtime.GC()
		runtime.GC()
		var stats runtime.MemStats
		runtime.ReadMemStats(&stats)
		return stats.HeapAlloc
	}
	const size = 32 << 20
	if err := db.Ping(); err != nil {
		t.Fatal(err)
	}
	for name, query := range map[string]func(large []byte) error{
		"exec": func(large []byte) error { _, err := db.Exec("SELECT length($1::bytea)", large); return err },
		"array": func(large []byte) error {
			_, err := db.Exec("SELECT array_length($1::bytea[], 1)", Array{large})
			return err
		},
		"query": func(large []byte) (err error) {
			var length int
			if err = db.QueryRow("SELECT length($1::bytea)", large).Scan(&length); length != size {
				t.Errorf("the server got %d bytes", length)
			}
			return err
		},
		"refused": func(large []byte) error {
			if _, err := db.Exec("SELECT 1 / (length($1::bytea) - $2::int)", large, size); err == nil {
				t.Error("a division by zero went through")
			}
			return nil
		},
		"in a transaction that failed": func(large []byte) error {
			transaction, err := db.Begin()
			if err != nil {
				return err
			}
			_, _ = transaction.Exec("SELECT 1 / 0")
			_, _ = transaction.Exec("SELECT length($1::bytea)", large)
			return transaction.Rollback()
		},
	} {
		before := heap()
		if err := query(bytes.Repeat([]byte("x"), size)); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if after := heap(); after > before+size/2 {
			t.Errorf("%s: %d MB are still held", name, (after-before)>>20)
		}
		var one int
		if err := db.QueryRow("SELECT 1").Scan(&one); err != nil || one != 1 {
			t.Errorf("%s: the next query on the connection: %v", name, err)
		}
	}
}

// Neither do many connections together, that sent parameters each of which is not much.
func TestIdleConnectionsHoldLittleTogether(t *testing.T) {
	dsn := os.Getenv("KILASFLOW_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("set KILASFLOW_TEST_POSTGRES_DSN to run against a server")
	}
	config, err := pgx.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	db := stdlib.OpenDB(*config, Options()...)
	defer db.Close()
	const connections, size = 8, 900 << 10
	db.SetMaxIdleConns(connections)
	heap := func() uint64 {
		runtime.GC()
		runtime.GC()
		var stats runtime.MemStats
		runtime.ReadMemStats(&stats)
		return stats.HeapAlloc
	}
	use := func(query string, arguments ...any) {
		t.Helper()
		var held []*sql.Conn
		for range connections {
			connection, err := db.Conn(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			held = append(held, connection)
			if _, err := connection.ExecContext(t.Context(), query, arguments...); err != nil {
				t.Fatal(err)
			}
		}
		for _, connection := range held {
			_ = connection.Close()
		}
	}
	use("SELECT length($1::bytea)", []byte("x"))
	before := heap()
	use("SELECT length($1::bytea)", bytes.Repeat([]byte("x"), size))
	if after := heap(); after > before+size {
		t.Errorf("%d idle connections hold %d KB", connections, (after-before)>>10)
	}
}

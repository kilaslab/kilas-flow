package pgpayload

import (
	"bytes"
	"context"
	"database/sql"
	"os"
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
	for by, db := range map[string]*sql.DB{"a taught connection": stdlib.OpenDB(*config, Option()), "any other": stdlib.OpenDB(*config)} {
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

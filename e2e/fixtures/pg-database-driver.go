//go:build ignore

// Creates and drops the throwaway PostgreSQL database one e2e server instance
// runs against (see startPostgresServer in datastore.ts).
//
// The suite needs a database per instance, not a shared one: instances
// booted against one database are one install (one tenant with auth off, one
// cross-process execution queue, one NOTIFY wake channel), so parallel tests
// executed each other's runs and a server stopped at the end of its own test
// settled another test's run as cancelled. A table prefix cannot separate
// them: schema_migrations is not prefixed, and a second prefixed install
// refuses to boot beside the first.
//
// Run from the e2e suite, never from the server. KILASFLOW_E2E_PG_ADMIN_DSN
// names any database the role can connect to (it is read from the environment
// so the password never appears in a command line); the role needs CREATEDB.
//
//	KILASFLOW_E2E_PG_ADMIN_DSN=<postgres-url> go run e2e/fixtures/pg-database-driver.go -create <name>
//	KILASFLOW_E2E_PG_ADMIN_DSN=<postgres-url> go run e2e/fixtures/pg-database-driver.go -drop <name>
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// Only names the suite mints, so the identifier never needs more than quoting.
var databaseName = regexp.MustCompile(`^kf_e2e_[a-z0-9]{1,40}$`)

func main() {
	create := flag.String("create", "", "database to create")
	drop := flag.String("drop", "", "database to drop, with its open connections")
	flag.Parse()
	if err := run(os.Getenv("KILASFLOW_E2E_PG_ADMIN_DSN"), *create, *drop); err != nil {
		fmt.Fprintln(os.Stderr, "pg-database-driver:", err)
		os.Exit(1)
	}
}

func run(dsn, create, drop string) error {
	if dsn == "" || (create == "") == (drop == "") {
		return fmt.Errorf("want KILASFLOW_E2E_PG_ADMIN_DSN set and exactly one of -create or -drop")
	}
	name := create + drop
	if !databaseName.MatchString(name) {
		return fmt.Errorf("refusing database name %q: only kf_e2e_ names this suite mints", name)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		return fmt.Errorf("connect: %w", err)
	}
	defer conn.Close(context.Background())
	identifier := pgx.Identifier{name}.Sanitize()
	if create != "" {
		// The encoding and locale of the database the DSN names, not of
		// template1: a server initialised under the C locale defaults to
		// SQL_ASCII, which the server's migrations refuse, and an operator who
		// made the DSN's database UTF8 by hand must get the same here.
		var encoding, collate, ctype string
		if err := conn.QueryRow(ctx,
			`SELECT pg_encoding_to_char(encoding), datcollate, datctype FROM pg_database WHERE datname = current_database()`,
		).Scan(&encoding, &collate, &ctype); err != nil {
			return fmt.Errorf("read the encoding of the DSN's database: %w", err)
		}
		_, err = conn.Exec(ctx, "CREATE DATABASE "+identifier+" TEMPLATE template0"+
			" ENCODING "+quoteLiteral(encoding)+" LC_COLLATE "+quoteLiteral(collate)+" LC_CTYPE "+quoteLiteral(ctype))
		return err
	}
	// FORCE ends the connections a server killed mid-shutdown may have left.
	_, err = conn.Exec(ctx, "DROP DATABASE IF EXISTS "+identifier+" WITH (FORCE)")
	return err
}

// quoteLiteral quotes a value read from pg_database for a utility statement,
// which takes no bind parameters.
func quoteLiteral(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "''") + "'"
}

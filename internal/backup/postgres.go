package backup

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/kilaslab/kilas-flow/internal/config"
	"github.com/kilaslab/kilas-flow/internal/database"
)

// The server's image holds no pg_dump, so the tables are read through the
// connection: what each looks like from the catalogue, in PostgreSQL's own words, and
// its rows with COPY. The schema consists of tables with their constraints, indexes
// and sequences. Nothing else is made by a migration, and a test fails when one does.

// pgSchema is the schema as it is written into a backup.
type pgSchema struct {
	// Vector is set when the database has the pgvector extension.
	Vector    bool         `json:"vector,omitempty"`
	Sequences []pgSequence `json:"sequences,omitempty"`
	Tables    []pgTable    `json:"tables"`
}

type pgTable struct {
	Name    string     `json:"name"`
	Options []string   `json:"options,omitempty"`
	Columns []pgColumn `json:"columns"`
	// Constraints and Indexes are made once the rows are in, and References at the end.
	Constraints []pgNamed `json:"constraints,omitempty"`
	Indexes     []string  `json:"indexes,omitempty"`
	References  []pgNamed `json:"references,omitempty"`
}

type pgColumn struct {
	Name    string `json:"name"`
	Type    string `json:"type"`
	Collate string `json:"collate,omitempty"`
	NotNull bool   `json:"notNull,omitempty"`
	Default string `json:"default,omitempty"`
	// Identity and Generated are PostgreSQL's letters for it, or empty.
	Identity  string `json:"identity,omitempty"`
	Generated string `json:"generated,omitempty"`
	// Storage and Compression are set where they differ from the type's own.
	Storage     string `json:"storage,omitempty"`
	Compression string `json:"compression,omitempty"`
}

type pgNamed struct {
	Name       string `json:"name"`
	Definition string `json:"definition"`
}

type pgSequence struct {
	Name   string `json:"name"`
	Table  string `json:"table"`
	Column string `json:"column"`
	Type   string `json:"type"`
	Value  int64  `json:"value"`
	Called bool   `json:"called"`
	// Identity is a sequence that comes with its column.
	Identity bool `json:"identity,omitempty"`
}

func quoted(name string) string { return pgx.Identifier{name}.Sanitize() }

// dataTable is the name of a table that holds the rows of a data table.
var dataTable = regexp.MustCompile(`^ds_[0-9a-f]{16}$`)

func connect(ctx context.Context, cfg config.Database) (*pgx.Conn, error) {
	connection, err := pgx.Connect(ctx, cfg.DSN)
	if err != nil {
		return nil, fmt.Errorf("connect to the database: %w", err)
	}
	return connection, nil
}

// ownTables are those of this installation that the database has. It may hold those
// of other programs too.
func ownTables(ctx context.Context, tx pgx.Tx, prefix string) ([]string, error) {
	known, versions, err := database.Tables("postgres")
	if err != nil {
		return nil, err
	}
	present, err := strs(ctx, tx, `SELECT c.relname FROM pg_class c WHERE c.relkind IN ('r', 'p') AND c.relnamespace = current_schema()::regnamespace ORDER BY c.relname`)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(present, func(name string) bool {
		bare, has := strings.CutPrefix(name, prefix)
		return name != versions && (!has || (!slices.Contains(known, bare) && !dataTable.MatchString(bare)))
	}), nil
}

func strs(ctx context.Context, tx pgx.Tx, query string, args ...any) ([]string, error) {
	rows, err := tx.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

func dumpPostgres(ctx context.Context, options Options, archive *writer, manifest *Manifest, contents *Contents) error {
	connection, err := connect(ctx, options.Database)
	if err != nil {
		return err
	}
	defer func() { _ = connection.Close(context.WithoutCancel(ctx)) }()
	tx, names, err := still(ctx, connection, options.Database.TablePrefix)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	_, versions, err := database.Tables("postgres")
	if err != nil {
		return err
	}
	if !slices.Contains(names, versions) || len(names) == 1 {
		return fmt.Errorf("%w: the database has no tables of kilasflow with database.table_prefix %q", ErrNoDatabase, options.Database.TablePrefix)
	}
	if err := tx.QueryRow(ctx, "SELECT coalesce(max(version), 0) FROM "+quoted(versions)).Scan(&manifest.Schema); err != nil {
		return err
	}
	sealed, err := credentialsPostgres(ctx, tx, options.Database.TablePrefix)
	if err != nil {
		return fmt.Errorf("read which key the credentials need: %w", err)
	}
	if err := manifest.takeKey(options, sealed); err != nil {
		return err
	}
	schema, err := readSchema(ctx, tx, names)
	if err != nil {
		return fmt.Errorf("read what the tables look like: %w", err)
	}
	if err := archive.json(manifestName, manifest); err != nil {
		return err
	}
	if err := archive.json(schemaName, schema); err != nil {
		return err
	}
	contents.Rows = map[string]int64{}
	rows := &parts{out: archive, buffer: make([]byte, 0, chunk)}
	for _, table := range schema.Tables {
		rows.name, rows.number = rowsFolder+table.Name, 0
		done, err := connection.PgConn().CopyTo(ctx, rows, "COPY "+quoted(table.Name)+" ("+table.copied()+") TO STDOUT")
		if err == nil {
			err = rows.flush()
		}
		if err != nil {
			return fmt.Errorf("read the table %s: %w", table.Name, err)
		}
		contents.Rows[table.Name] = done.RowsAffected()
	}
	return nil
}

// still begins a transaction that sees the database as it is now, with every table of
// it held in its shape: rows go on changing, and who wants to change or drop a table
// waits until the transaction ends. Data tables come and go while a server runs.
func still(ctx context.Context, connection *pgx.Conn, prefix string) (tx pgx.Tx, names []string, err error) {
	// Somebody was faster this often only where tables are made all the time.
	for range 200 {
		if tx, names, err = tryStill(ctx, connection, prefix); err == nil && tx != nil {
			return tx, names, nil
		}
		var answer *pgconn.PgError
		if err != nil && (!errors.As(err, &answer) || !slices.Contains([]string{"42P01", "40P01", "40001"}, answer.Code)) {
			return nil, nil, err
		}
	}
	return nil, nil, errors.Join(errors.New("tables are made and dropped too fast for a backup: try again when less is going on"), err)
}

// tryStill answers no transaction when the tables changed meanwhile.
func tryStill(ctx context.Context, connection *pgx.Conn, prefix string) (_ pgx.Tx, names []string, err error) {
	before, err := connection.Begin(ctx)
	if err != nil {
		return nil, nil, err
	}
	names, err = ownTables(ctx, before, prefix)
	if err = errors.Join(err, before.Rollback(ctx)); err != nil {
		return nil, nil, err
	}
	tx, err := connection.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return nil, nil, err
	}
	kept := false
	defer func() {
		if !kept {
			_ = tx.Rollback(context.WithoutCancel(ctx))
		}
	}()
	if err := patient(ctx, tx); err != nil {
		return nil, nil, err
	}
	if len(names) > 0 {
		all := make([]string, 0, len(names))
		for _, name := range names {
			all = append(all, quoted(name))
		}
		// Before the first query, which fixes what the transaction sees: a table that
		// is changed until now is seen as it was changed.
		if _, err := tx.Exec(ctx, "LOCK TABLE "+strings.Join(all, ", ")+" IN ACCESS SHARE MODE"); err != nil {
			return nil, nil, err
		}
	}
	now, err := ownTables(ctx, tx, prefix)
	if err != nil || !slices.Equal(names, now) {
		return nil, nil, err
	}
	kept = true
	return tx, names, nil
}

// credentialsPostgres is credentialsSQLite for PostgreSQL.
func credentialsPostgres(ctx context.Context, tx pgx.Tx, prefix string) (found sealedCredentials, err error) {
	if err := tx.QueryRow(ctx, found.count(prefix)).Scan(&found.total); err != nil {
		return found, err
	}
	rows, err := tx.Query(ctx, found.newest(prefix))
	if err != nil {
		return found, err
	}
	found.some, err = pgx.CollectRows(rows, pgx.RowToStructByPos[sealedCredential])
	return found, err
}

// patient lifts the limits that a server sets for short work.
func patient(ctx context.Context, tx pgx.Tx) error {
	for _, setting := range []string{"statement_timeout", "idle_in_transaction_session_timeout"} {
		if _, err := tx.Exec(ctx, "SET LOCAL "+setting+" = 0"); err != nil {
			return err
		}
	}
	return nil
}

// copied lists the columns whose values are stored.
func (table pgTable) copied() string {
	var names []string
	for _, column := range table.Columns {
		if column.Generated == "" {
			names = append(names, quoted(column.Name))
		}
	}
	return strings.Join(names, ", ")
}

func readSchema(ctx context.Context, tx pgx.Tx, names []string) (pgSchema, error) {
	var schema pgSchema
	if err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT FROM pg_extension WHERE extname = 'vector')").Scan(&schema.Vector); err != nil {
		return schema, err
	}
	for _, name := range names {
		table := pgTable{Name: name}
		var id uint32
		if err := tx.QueryRow(ctx, "SELECT c.oid, coalesce(c.reloptions, '{}') FROM pg_class c WHERE c.oid = $1::text::regclass", quoted(name)).Scan(&id, &table.Options); err != nil {
			return schema, err
		}
		rows, err := tx.Query(ctx, `SELECT a.attname, format_type(a.atttypid, a.atttypmod),
				CASE WHEN a.attcollation <> t.typcollation THEN (SELECT quote_ident(n.nspname) || '.' || quote_ident(l.collname) FROM pg_collation l JOIN pg_namespace n ON n.oid = l.collnamespace WHERE l.oid = a.attcollation) ELSE '' END,
				a.attnotnull, coalesce(pg_get_expr(d.adbin, d.adrelid), ''), a.attidentity::text, a.attgenerated::text,
				CASE WHEN a.attstorage <> t.typstorage THEN a.attstorage::text ELSE '' END, a.attcompression::text
			FROM pg_attribute a JOIN pg_type t ON t.oid = a.atttypid LEFT JOIN pg_attrdef d ON d.adrelid = a.attrelid AND d.adnum = a.attnum
			WHERE a.attrelid = $1 AND a.attnum > 0 AND NOT a.attisdropped ORDER BY a.attnum`, id)
		if err != nil {
			return schema, err
		}
		if table.Columns, err = pgx.CollectRows(rows, pgx.RowToStructByPos[pgColumn]); err != nil {
			return schema, err
		}
		// A NOT NULL is a constraint too since PostgreSQL 18, and goes with its column.
		named := func(where string) ([]pgNamed, error) {
			rows, err := tx.Query(ctx, "SELECT conname, pg_get_constraintdef(oid, true) FROM pg_constraint WHERE conrelid = $1 AND "+where+" ORDER BY contype DESC, conname", id)
			if err != nil {
				return nil, err
			}
			return pgx.CollectRows(rows, pgx.RowToStructByPos[pgNamed])
		}
		if table.Constraints, err = named("contype NOT IN ('f', 'n', 't')"); err != nil {
			return schema, err
		}
		if table.References, err = named("contype = 'f'"); err != nil {
			return schema, err
		}
		if table.Indexes, err = strs(ctx, tx, `SELECT pg_get_indexdef(i.indexrelid, 0, true) FROM pg_index i JOIN pg_class c ON c.oid = i.indexrelid
			WHERE i.indrelid = $1 AND NOT EXISTS (SELECT FROM pg_constraint k WHERE k.conindid = i.indexrelid AND k.conrelid = $1 AND k.contype IN ('p', 'u', 'x')) ORDER BY c.relname`, id); err != nil {
			return schema, err
		}
		rows, err = tx.Query(ctx, `SELECT s.relname, $2::text, a.attname, format_type(q.seqtypid, NULL), 0::bigint, false, d.deptype = 'i'
			FROM pg_depend d JOIN pg_class s ON s.oid = d.objid AND s.relkind = 'S' JOIN pg_sequence q ON q.seqrelid = s.oid
			JOIN pg_attribute a ON a.attrelid = d.refobjid AND a.attnum = d.refobjsubid
			WHERE d.classid = 'pg_class'::regclass AND d.refclassid = 'pg_class'::regclass AND d.refobjid = $1 AND d.deptype IN ('a', 'i') ORDER BY s.relname`, id, name)
		if err != nil {
			return schema, err
		}
		sequences, err := pgx.CollectRows(rows, pgx.RowToStructByPos[pgSequence])
		if err != nil {
			return schema, err
		}
		for _, sequence := range sequences {
			if err := tx.QueryRow(ctx, "SELECT last_value, is_called FROM "+quoted(sequence.Name)).Scan(&sequence.Value, &sequence.Called); err != nil {
				return schema, err
			}
			schema.Sequences = append(schema.Sequences, sequence)
		}
		schema.Tables = append(schema.Tables, table)
	}
	return schema, nil
}

var (
	storages     = map[string]string{"p": "PLAIN", "e": "EXTERNAL", "m": "MAIN", "x": "EXTENDED"}
	compressions = map[string]string{"p": "pglz", "l": "lz4"}
)

// create is the statements that make the table, without what comes after its rows.
func (table pgTable) create() []string {
	var columns, after []string
	for _, column := range table.Columns {
		line := quoted(column.Name) + " " + column.Type
		if column.Collate != "" {
			line += " COLLATE " + column.Collate
		}
		switch {
		case column.Generated != "":
			line += " GENERATED ALWAYS AS (" + column.Default + ") STORED"
		case column.Identity == "a":
			line += " GENERATED ALWAYS AS IDENTITY"
		case column.Identity != "":
			line += " GENERATED BY DEFAULT AS IDENTITY"
		case column.Default != "":
			line += " DEFAULT " + column.Default
		}
		if column.NotNull {
			line += " NOT NULL"
		}
		columns = append(columns, line)
		alter := "ALTER TABLE " + quoted(table.Name) + " ALTER COLUMN " + quoted(column.Name) + " SET "
		if storage := storages[column.Storage]; storage != "" {
			after = append(after, alter+"STORAGE "+storage)
		}
		if compression := compressions[column.Compression]; compression != "" {
			after = append(after, alter+"COMPRESSION "+compression)
		}
	}
	statement := "CREATE TABLE " + quoted(table.Name) + " (" + strings.Join(columns, ", ") + ")"
	if len(table.Options) > 0 {
		statement += " WITH (" + strings.Join(table.Options, ", ") + ")"
	}
	return append([]string{statement}, after...)
}

// pgTarget is the database a backup goes into, within one transaction.
type pgTarget struct {
	connection *pgx.Conn
	tx         pgx.Tx
	tables     []string
}

// openPostgres looks at the database before anything in it is changed.
func openPostgres(ctx context.Context, cfg config.Database) (*pgTarget, error) {
	connection, err := connect(ctx, cfg)
	if err != nil {
		return nil, err
	}
	target := &pgTarget{connection: connection}
	if err := target.begin(ctx, cfg); err != nil {
		target.close(ctx)
		return nil, err
	}
	return target, nil
}

func (target *pgTarget) begin(ctx context.Context, cfg config.Database) error {
	var err error
	if target.tx, err = target.connection.Begin(ctx); err != nil {
		return err
	}
	if err := patient(ctx, target.tx); err != nil {
		return err
	}
	if target.tables, err = ownTables(ctx, target.tx, cfg.TablePrefix); err != nil {
		return err
	}
	if len(target.tables) == 0 {
		return nil
	}
	// A server always has a connection open, and signs in as we do.
	var others int
	if err := target.tx.QueryRow(ctx, `SELECT count(*) FROM pg_stat_activity
		WHERE datname = current_database() AND usename = current_user AND pid <> pg_backend_pid() AND backend_type = 'client backend'`).Scan(&others); err != nil {
		return err
	}
	if others > 0 {
		return fmt.Errorf("%d other connections to the database are open: stop every kilasflow process, and close programs such as psql, then restore", others)
	}
	return nil
}

func (target *pgTarget) close(ctx context.Context) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	if target.tx != nil {
		_ = target.tx.Rollback(ctx)
	}
	_ = target.connection.Close(ctx)
}

// setAside moves the tables that are there into a schema of their own.
func (target *pgTarget) setAside(ctx context.Context, schema string) error {
	if len(target.tables) == 0 {
		return nil
	}
	if _, err := target.tx.Exec(ctx, "CREATE SCHEMA "+quoted(schema)); err != nil {
		return fmt.Errorf("make a schema for the tables that are there now, or empty the database yourself: %w", err)
	}
	for _, table := range target.tables {
		if _, err := target.tx.Exec(ctx, "ALTER TABLE "+quoted(table)+" SET SCHEMA "+quoted(schema)); err != nil {
			return fmt.Errorf("move the table %s aside: %w", table, err)
		}
	}
	return nil
}

// load makes the tables and fills them.
func (target *pgTarget) load(ctx context.Context, from *reader) (map[string]int64, error) {
	var schema pgSchema
	if from.next == nil || from.next.Name != schemaName {
		return nil, errCut
	}
	if err := from.json(&schema); err != nil {
		return nil, err
	}
	if err := from.advance(); err != nil {
		return nil, err
	}
	run := func(statement string) error {
		if _, err := target.tx.Exec(ctx, statement); err != nil {
			return fmt.Errorf("%s: %w", statement, err)
		}
		return nil
	}
	if schema.Vector {
		if err := run("CREATE EXTENSION IF NOT EXISTS vector"); err != nil {
			return nil, fmt.Errorf("the backup needs the pgvector extension in the database: %w", err)
		}
	}
	for _, sequence := range schema.Sequences {
		if !sequence.Identity {
			if err := run("CREATE SEQUENCE " + quoted(sequence.Name) + " AS " + sequence.Type); err != nil {
				return nil, err
			}
		}
	}
	counts := map[string]int64{}
	for _, table := range schema.Tables {
		for _, statement := range table.create() {
			if err := run(statement); err != nil {
				return nil, err
			}
		}
	}
	for _, table := range schema.Tables {
		rows := &stream{from: from, prefix: rowsFolder + table.Name + "/"}
		done, err := target.connection.PgConn().CopyFrom(ctx, rows, "COPY "+quoted(table.Name)+" ("+table.copied()+") FROM STDIN")
		if err != nil {
			return nil, fmt.Errorf("fill the table %s: %w", table.Name, err)
		}
		counts[table.Name] = done.RowsAffected()
	}
	return counts, schema.finish(run)
}

// finish adds what a table gets once it is full.
func (schema pgSchema) finish(run func(string) error) error {
	for _, table := range schema.Tables {
		for _, constraint := range table.Constraints {
			if err := run("ALTER TABLE " + quoted(table.Name) + " ADD CONSTRAINT " + quoted(constraint.Name) + " " + constraint.Definition); err != nil {
				return err
			}
		}
		for _, index := range table.Indexes {
			if err := run(index); err != nil {
				return err
			}
		}
	}
	for _, table := range schema.Tables {
		for _, reference := range table.References {
			if err := run("ALTER TABLE " + quoted(table.Name) + " ADD CONSTRAINT " + quoted(reference.Name) + " " + reference.Definition); err != nil {
				return err
			}
		}
	}
	for _, sequence := range schema.Sequences {
		name := "'" + strings.ReplaceAll(quoted(sequence.Name), "'", "''") + "'"
		if sequence.Identity {
			name = fmt.Sprintf("pg_get_serial_sequence('%s', '%s')", strings.ReplaceAll(quoted(sequence.Table), "'", "''"), strings.ReplaceAll(sequence.Column, "'", "''"))
		} else if err := run("ALTER SEQUENCE " + quoted(sequence.Name) + " OWNED BY " + quoted(sequence.Table) + "." + quoted(sequence.Column)); err != nil {
			return err
		}
		if err := run(fmt.Sprintf("SELECT setval(%s, %d, %t)", name, sequence.Value, sequence.Called)); err != nil {
			return err
		}
	}
	return nil
}

// skimPostgres reads the tables of a backup without a database, and counts nothing:
// only a database knows where a row ends.
func skimPostgres(from *reader) error {
	if from.next == nil || from.next.Name != schemaName {
		return errCut
	}
	content, err := io.ReadAll(io.LimitReader(from.tar, maxDescription))
	if err != nil {
		return cut(err)
	}
	var schema pgSchema
	if err := json.Unmarshal(content, &schema); err != nil || len(schema.Tables) == 0 {
		return errors.Join(errors.New("the backup does not say what its tables look like"), err)
	}
	if err := from.advance(); err != nil {
		return err
	}
	_, err = io.Copy(io.Discard, &stream{from: from, prefix: rowsFolder})
	return err
}

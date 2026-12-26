package datastore

import (
	"database/sql"
	"encoding/json"
	"regexp"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	_ "github.com/glebarez/go-sqlite"
)

// fuzzFilterColumns is a table with one user column of every type, named so
// that quoting matters: the identifiers carry a space, a quote and a backtick.
func fuzzFilterColumns() []ColumnDef {
	return []ColumnDef{
		{Name: "name", Type: ColumnString},
		{Name: "odd `col\"", Type: ColumnString},
		{Name: "score", Type: ColumnNumber},
		{Name: "active", Type: ColumnBoolean},
		{Name: "seen at", Type: ColumnDate},
	}
}

// fuzzFilterSQLVocabulary is every token buildFilterClause may write besides
// a quoted catalogue identifier. Anything else in the text came from input.
var fuzzFilterSQLVocabulary = regexp.MustCompile(`^(?:\s+|WHERE|AND|OR|NOT|IS|NULL|LIKE|ILIKE|GLOB|<>|>=|<=|=|>|<|\?|\(|\)|''|strftime\('%Y-%m-%d %H:%M:%f',|CAST\(|AS TEXT|to_char\(|AT TIME ZONE 'UTC', 'YYYY-MM-DD HH24:MI:SS\.MS')*$`)

// FuzzFilterClause decodes arbitrary JSON as the `filter` body of the row
// update, delete, upsert and list endpoints, and compiles it for both
// dialects. It checks the property the filter layer is built on — values
// reach the database only as bound arguments — rather than trusting it:
//
//   - decoding and compiling never panic;
//   - with every quoted catalogue identifier removed, the SQL text is made only
//     of the fixed operator and keyword vocabulary, so not one byte of a
//     supplied value or column name is in it;
//   - there is exactly one placeholder per bound argument, and every argument
//     is a scalar a driver can bind;
//   - the SQLite text is accepted by SQLite, with those arguments, against a
//     table of the same shape.
func FuzzFilterClause(f *testing.F) {
	for _, seed := range []string{
		`{"type":"and","filters":[{"columnName":"name","condition":"eq","value":"Ada"}]}`,
		`{"type":"or","filters":[{"columnName":"score","condition":"gte","value":3},{"columnName":"active","condition":"eq","value":true}]}`,
		`{"type":"and","filters":[{"columnName":"name","condition":"like","value":"A%_[*?]\\"}]}`,
		`{"type":"and","filters":[{"columnName":"NAME","condition":"ilike","value":"%da"}]}`,
		`{"type":"and","filters":[{"columnName":"name","condition":"isEmpty"},{"columnName":"score","condition":"isNotEmpty"}]}`,
		`{"type":"and","filters":[{"columnName":"name","condition":"eq","value":null},{"columnName":"score","condition":"neq"}]}`,
		`{"type":"and","filters":[{"columnName":"id","condition":"lt","value":"12"},{"columnName":"createdAt","condition":"gt","value":"2024-03-05T10:20:30Z"}]}`,
		`{"type":"and","filters":[{"columnName":"seen at","condition":"lte","value":"2024-03-05"}]}`,
		`{"type":"or","filters":[{"columnName":"seen at","condition":"like","value":"2024%"},{"columnName":"score","condition":"ilike","value":"1%"},{"columnName":"active","condition":"like","value":"t'\\"}]}`,
		`{"type":"and","filters":[{"columnName":"odd ` + "`" + `col\"","condition":"neq","value":"x' OR 1=1 --"}]}`,
		`{"type":"and","filters":[{"columnName":"name","condition":"eq","value":"x"}],"groups":[{"type":"or","filters":[{"columnName":"score","condition":"lt","value":1},{"columnName":"score","condition":"gt","value":9}]}]}`,
		`{"type":"or","groups":[{"type":"and","groups":[{"type":"or","groups":[{"type":"and","filters":[{"columnName":"name","condition":"eq","value":"deep"}]}]}]}]}`,
		`{"type":"and","groups":[{"type":"or"}]}`,
		`{"type":"xor","filters":[{"columnName":"name","condition":"eq","value":"x"}]}`,
		`{"type":"and","filters":[{"columnName":"dryRunState","condition":"eq","value":"x"}]}`,
		`{"type":"and","filters":[{"columnName":"name","condition":"regex","value":"x"}]}`,
		`{"type":"and","filters":[{"columnName":"score","condition":"eq","value":{"a":1}},{"columnName":"active","condition":"eq","value":[1]}]}`,
	} {
		f.Add([]byte(seed))
	}

	columns := fuzzFilterColumns()
	db := fuzzSQLiteTable(f, columns)

	f.Fuzz(func(t *testing.T, body []byte) {
		var filter Filter
		if err := json.Unmarshal(body, &filter); err != nil {
			return
		}
		for _, dialect := range []string{"sqlite", "postgres"} {
			clause, args, err := buildFilterClause(dialect, columns, &filter)
			if err != nil {
				continue
			}
			rest := clause
			for _, column := range append(columns,
				ColumnDef{Name: "id"}, ColumnDef{Name: "createdAt"}, ColumnDef{Name: "updatedAt"}) {
				rest = strings.ReplaceAll(rest, quoteIdent(dialect, column.Name), " ")
			}
			if !fuzzFilterSQLVocabulary.MatchString(rest) {
				t.Fatalf("%s clause %q carries text that is not SQL vocabulary: %q", dialect, clause, rest)
			}
			if got := strings.Count(rest, "?"); got != len(args) {
				t.Fatalf("%s clause %q has %d placeholders for %d arguments", dialect, clause, got, len(args))
			}
			for _, arg := range args {
				switch arg.(type) {
				case string, float64, bool, int64, time.Time:
				default:
					t.Fatalf("%s clause %q binds %#v (%T), which is not a scalar", dialect, clause, arg, arg)
				}
			}
			if dialect == "sqlite" {
				var count int
				if err := db.QueryRow("SELECT COUNT(*) FROM fuzz"+clause, args...).Scan(&count); err != nil {
					t.Fatalf("SQLite refused %q with %#v: %v", clause, args, err)
				}
			}
		}
	})
}

// FuzzLikePatternToGlob checks the translation that makes the case-sensitive
// `like` mean the same thing on SQLite (where it runs as GLOB) as LIKE does:
// for any pattern and text, `text GLOB likePatternToGlob(pattern)` agrees with
// `text LIKE pattern` under SQLite's case-sensitive LIKE.
func FuzzLikePatternToGlob(f *testing.F) {
	for _, seed := range [][2]string{
		{"A%", "Ada"},
		{"a%", "Ada"},
		{"_da", "Ada"},
		{"%[x]%", "a[x]b"},
		{"*?", "*?"},
		{`a\%`, `a\bc`},
		{"]", "]"},
		{"%é_", "café!"},
		{"", ""},
	} {
		f.Add(seed[0], seed[1])
	}

	db := fuzzSQLiteTable(f, nil)
	if _, err := db.Exec("PRAGMA case_sensitive_like = ON"); err != nil {
		f.Fatalf("case_sensitive_like: %v", err)
	}

	f.Fuzz(func(t *testing.T, pattern, text string) {
		// Every route a pattern takes into the store is a JSON string, and
		// decoding one never yields invalid UTF-8.
		if !utf8.ValidString(pattern) || !utf8.ValidString(text) ||
			strings.ContainsRune(pattern, 0) || strings.ContainsRune(text, 0) {
			return
		}
		var like, glob bool
		if err := db.QueryRow("SELECT ? LIKE ?, ? GLOB ?", text, pattern, text, likePatternToGlob(pattern)).Scan(&like, &glob); err != nil {
			t.Fatalf("SQLite refused the comparison: %v", err)
		}
		if like != glob {
			t.Fatalf("%q LIKE %q = %v, but GLOB %q = %v", text, pattern, like, likePatternToGlob(pattern), glob)
		}
	})
}

// fuzzSQLiteTable opens an in-memory SQLite database holding one table,
// `fuzz`, with the system columns and the given user columns in their
// physical SQLite types, and a row to evaluate predicates against.
func fuzzSQLiteTable(f *testing.F, columns []ColumnDef) *sql.DB {
	f.Helper()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		f.Fatalf("open sqlite: %v", err)
	}
	db.SetMaxOpenConns(1)
	f.Cleanup(func() { _ = db.Close() })
	definitions := []string{"`id` INTEGER PRIMARY KEY", "`createdAt` DATETIME(3)", "`updatedAt` DATETIME(3)"}
	for _, column := range columns {
		physical, err := physicalType("sqlite", column.Type)
		if err != nil {
			f.Fatalf("physical type: %v", err)
		}
		definitions = append(definitions, quoteIdent("sqlite", column.Name)+" "+physical)
	}
	if _, err := db.Exec("CREATE TABLE fuzz (" + strings.Join(definitions, ", ") + ")"); err != nil {
		f.Fatalf("create table: %v", err)
	}
	if _, err := db.Exec("INSERT INTO fuzz (createdAt) VALUES (?)", time.Date(2024, 3, 5, 0, 0, 0, 0, time.UTC)); err != nil {
		f.Fatalf("insert row: %v", err)
	}
	return db
}

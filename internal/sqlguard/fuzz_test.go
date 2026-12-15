package sqlguard_test

import (
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"strconv"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/sqlguard"
)

// fuzzDialects is every dialect the SQL node can connect with, under each
// backslash setting a credential can declare.
var fuzzDialects = []sqlguard.Dialect{
	sqlguard.SQLite,
	sqlguard.Postgres,
	sqlguard.Postgres.WithKnownBackslashEscapes(true),
	sqlguard.Postgres.WithKnownBackslashEscapes(false),
	sqlguard.MySQL,
	sqlguard.MySQL.WithKnownBackslashEscapes(true),
	sqlguard.MySQL.WithKnownBackslashEscapes(false),
}

// fuzzInjections are statements no dialect admits, appended after a text the
// guard did admit. Each starts on its own line, so a line comment the admitted
// text ends in has closed.
var fuzzInjections = []string{
	"\n;DROP TABLE secrets",
	"\n;ATTACH DATABASE 'x' AS y",
	"\n;PRAGMA writable_schema = 1",
	"\n;VACUUM INTO '/tmp/x'",
}

// fuzzCommentClosers ends any block comment an admitted text leaves open, to
// the nesting depth the fuzzer is allowed to build. An unterminated block
// comment is admitted on purpose: SQLite reads it to the end of the input, and
// PostgreSQL and MySQL refuse the text outright, so nothing after it runs. Its
// closers are bare `*` and `/` tokens when no comment is open.
var fuzzCommentClosers = strings.Repeat(" */", 64)

// FuzzCheck drives the guard with arbitrary SQL text, which is what reaches it
// from a workflow parameter or an interpolated webhook value. Beyond not
// panicking and wrapping every refusal in ErrRefused, it checks the guard's
// one promise from the other side: whatever the guard admits as a single
// statement, a second statement written after it is refused. If the lexer
// ever ends an admitted text in a state the server does not share — inside a
// string or a quoted name it thinks has closed — the appended statement is
// where that disagreement shows. An open block comment is closed first, since
// on every server it would swallow the injection along with the rest.
//
// The seed corpus is every string literal in the package's tests, which
// includes each attack an adversarial review once landed.
func FuzzCheck(f *testing.F) {
	for _, seed := range sqlSeeds(f) {
		for index := range fuzzDialects {
			f.Add(uint8(index), seed)
		}
	}

	f.Fuzz(func(t *testing.T, which uint8, text string) {
		dialect := fuzzDialects[int(which)%len(fuzzDialects)]
		if err := sqlguard.Check(dialect, text); err != nil {
			if !errors.Is(err, sqlguard.ErrRefused) {
				t.Fatalf("%s refusal of %q does not wrap ErrRefused: %v", dialect.Name(), text, err)
			}
			return
		}
		if strings.Count(text, "/*") > 64 {
			return
		}
		for _, injection := range fuzzInjections {
			if err := sqlguard.Check(dialect, text+fuzzCommentClosers+injection); err == nil {
				t.Fatalf("%s admits %q, and then admits it followed by %q", dialect.Name(), text, injection)
			}
		}
	})
}

// sqlSeeds collects every string literal from the package's tests.
func sqlSeeds(f *testing.F) []string {
	f.Helper()
	seeds := []string{"SELECT 1", "SELECT 'a;b' FROM t -- c", "WITH x AS (SELECT 1) SELECT * FROM x"}
	fileSet := token.NewFileSet()
	for _, name := range []string{"sqlguard_test.go", "attack_test.go"} {
		file, err := parser.ParseFile(fileSet, name, nil, 0)
		if err != nil {
			f.Fatalf("read seeds from %s: %v", name, err)
		}
		ast.Inspect(file, func(n ast.Node) bool {
			literal, ok := n.(*ast.BasicLit)
			if !ok || literal.Kind != token.STRING {
				return true
			}
			if text, err := strconv.Unquote(literal.Value); err == nil && strings.TrimSpace(text) != "" {
				seeds = append(seeds, text)
			}
			return true
		})
	}
	return seeds
}

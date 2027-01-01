package sqlguard

import (
	"regexp"
	"strings"
)

// ReadsOnly reports whether text is one PostgreSQL query that can only read: a
// SELECT, or a WITH that ends in one, with no clause that writes or locks and
// no call to a function that is not known here.
//
// It is a list of what is understood and not of what is refused, so anything
// new, quoted or defined by the user reads as a statement that may write. What
// it cannot see is a view, an operator or the like that calls such a function: a READ ONLY
// transaction refuses what that writes, and whoever needs to know beforehand
// asks the server as well (sqlnode.Connection.QueryTables).
func ReadsOnly(text string) bool {
	return answers.of(question{about: "reads only", text: text}, func() bool { return onlyReads(text) })
}

func onlyReads(text string) bool {
	if qualifiedCall.MatchString(text) {
		return false
	}
	// A comment can stand anywhere in such a call, where the pattern would
	// not see it.
	if strings.Contains(text, ".") && (strings.Contains(text, "/*") || strings.Contains(text, "--")) {
		return false
	}
	for _, backslashEscapes := range Postgres.backslashReadings() {
		statements, err := split(Postgres, text, backslashEscapes)
		if err != nil || len(statements) != 1 || !readsOnly(statements[0].words) {
			return false
		}
	}
	return true
}

// qualifiedCall is a call through a schema, whose function may carry the name
// of a built-in one.
var qualifiedCall = regexp.MustCompile(`\.\s*("[^"]*"|[^\s.,()"0-9][^\s.,()"]*)\s*\(`)

func readsOnly(words []string) bool {
	if len(words) == 0 || (words[0] != "SELECT" && words[0] != "WITH") {
		return false
	}
	for index, word := range words {
		if mayAct[word] {
			return false
		}
		if word == "(" && index > 0 && !beforeParenthesis[words[index-1]] {
			return false
		}
	}
	return true
}

// mayAct are the words of a query that does more than read, wherever they
// stand: a column of that name costs nothing but the answer.
var mayAct = keywordSet("INSERT", "UPDATE", "DELETE", "MERGE", "INTO", "SHARE", "TRUNCATE", "CALL", "COPY", "LOCK")

// beforeParenthesis are the words an opening parenthesis may follow: the
// grammar's own, types with a length, and functions that only compute.
var beforeParenthesis = keywordSet(
	"(", ",", "SELECT", "DISTINCT", "ALL", "ANY", "SOME", "IN", "EXISTS", "NOT", "AND", "OR", "AS", "MATERIALIZED", "WHERE", "ON", "USING",
	"FROM", "JOIN", "LATERAL", "BY", "HAVING", "LIMIT", "OFFSET", "UNION", "EXCEPT", "INTERSECT", "VALUES", "OVER", "FILTER", "WITHIN", "GROUP",
	"WHEN", "THEN", "ELSE", "CASE", "BETWEEN", "LIKE", "ILIKE", "IS", "ARRAY", "ROW", "SETS", "ROLLUP", "CUBE",
	"VARCHAR", "CHAR", "CHARACTER", "VARYING", "NUMERIC", "DECIMAL", "TIMESTAMP", "TIMESTAMPTZ", "TIME", "BIT", "INTERVAL",
	"CAST", "COALESCE", "NULLIF", "GREATEST", "LEAST",
	"COUNT", "SUM", "AVG", "MIN", "MAX", "BOOL_AND", "BOOL_OR", "EVERY", "ARRAY_AGG", "STRING_AGG", "JSON_AGG", "JSONB_AGG", "JSON_OBJECT_AGG", "JSONB_OBJECT_AGG",
	"STDDEV", "VARIANCE", "PERCENTILE_CONT", "PERCENTILE_DISC", "MODE",
	"ROW_NUMBER", "RANK", "DENSE_RANK", "PERCENT_RANK", "CUME_DIST", "NTILE", "LAG", "LEAD", "FIRST_VALUE", "LAST_VALUE", "NTH_VALUE",
	"LOWER", "UPPER", "INITCAP", "TRIM", "BTRIM", "LTRIM", "RTRIM", "LENGTH", "CHAR_LENGTH", "OCTET_LENGTH", "SUBSTRING", "SUBSTR", "LEFT", "RIGHT", "LPAD", "RPAD",
	"POSITION", "STRPOS", "REPLACE", "TRANSLATE", "REVERSE", "REPEAT", "SPLIT_PART", "CONCAT", "CONCAT_WS", "FORMAT", "STARTS_WITH", "MD5", "ENCODE", "DECODE",
	"REGEXP_REPLACE", "REGEXP_MATCH", "REGEXP_MATCHES", "REGEXP_SPLIT_TO_ARRAY", "REGEXP_SPLIT_TO_TABLE", "STRING_TO_ARRAY", "ARRAY_TO_STRING", "ARRAY_LENGTH", "CARDINALITY",
	"ARRAY_POSITION", "ARRAY_APPEND", "ARRAY_REMOVE", "UNNEST", "GENERATE_SERIES",
	"ABS", "CEIL", "CEILING", "FLOOR", "ROUND", "TRUNC", "MOD", "POWER", "SQRT", "EXP", "LN", "LOG", "SIGN", "RANDOM", "GEN_RANDOM_UUID",
	"NOW", "DATE", "AGE", "EXTRACT", "DATE_PART", "DATE_TRUNC", "DATE_BIN", "MAKE_DATE", "MAKE_INTERVAL", "MAKE_TIMESTAMP", "MAKE_TIMESTAMPTZ",
	"TO_CHAR", "TO_DATE", "TO_NUMBER", "TO_TIMESTAMP",
	"TO_JSON", "TO_JSONB", "ROW_TO_JSON", "JSON_BUILD_OBJECT", "JSONB_BUILD_OBJECT", "JSON_BUILD_ARRAY", "JSONB_BUILD_ARRAY", "JSON_ARRAY_ELEMENTS", "JSONB_ARRAY_ELEMENTS",
	"JSON_ARRAY_ELEMENTS_TEXT", "JSONB_ARRAY_ELEMENTS_TEXT", "JSON_ARRAY_LENGTH", "JSONB_ARRAY_LENGTH", "JSONB_EXTRACT_PATH", "JSONB_EXTRACT_PATH_TEXT",
	"JSON_EXTRACT_PATH", "JSON_EXTRACT_PATH_TEXT", "JSONB_SET", "JSONB_STRIP_NULLS", "JSON_STRIP_NULLS", "JSONB_TYPEOF", "JSON_TYPEOF", "JSONB_EACH", "JSONB_EACH_TEXT",
	"JSONB_OBJECT_KEYS", "JSON_OBJECT_KEYS", "JSONB_PRETTY",
	"TO_TSVECTOR", "TO_TSQUERY", "PLAINTO_TSQUERY", "PHRASETO_TSQUERY", "WEBSEARCH_TO_TSQUERY", "TS_RANK", "TS_RANK_CD", "TS_HEADLINE", "SETWEIGHT",
)

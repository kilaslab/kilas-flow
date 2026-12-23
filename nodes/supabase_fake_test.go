package nodes_test

// An in-process PostgREST: a Supabase project's /rest/v1 stand-in that checks
// the key, keeps tables per schema, reads the filters it is sent the way
// PostgREST's grammar does (quoted values, logic trees, the operators the
// node uses), pages by limit and offset under a max-rows setting, answers
// writes with the rows they touched, and refuses with PostgREST's error
// shape: code, message, details, hint.

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// pgKey is a made-up secret key; it opens nothing.
const pgKey = "sb_secret_rows_test_0a1b2c3d"

// pgCall is one request the stand-in received, before it was answered.
type pgCall struct {
	Method string
	// Path is the escaped path, as it crossed the wire.
	Path string
	// RawQuery is the query as it crossed the wire.
	RawQuery string
	Header   http.Header
	Body     any
}

type fakePostgREST struct {
	*httptest.Server

	mu    sync.Mutex
	calls []pgCall
	// tables holds the rows by schema, then table.
	tables map[string]map[string][]map[string]any
	// exposed are the schemas the API serves; public always is.
	exposed map[string]bool
	// virtual tables answer reads with generated rows {"id": n}, n from 1 to
	// the count, without keeping them.
	virtual map[string]int
	// maxRows is the project's max-rows setting: no answer holds more.
	maxRows int
	nextID  int
	// key is the one the project knows, pgKey unless a test changes it.
	key string
	// override answers a request instead of the stand-in when it returns
	// true.
	override func(w http.ResponseWriter, r *http.Request, call pgCall) bool
}

func newFakePostgREST(t *testing.T) *fakePostgREST {
	t.Helper()
	fake := &fakePostgREST{
		tables:  map[string]map[string][]map[string]any{"public": {}},
		exposed: map[string]bool{"public": true},
		virtual: map[string]int{},
		maxRows: 1000,
		nextID:  100,
		key:     pgKey,
	}
	fake.Server = httptest.NewServer(http.HandlerFunc(fake.serve))
	t.Cleanup(fake.Close)
	return fake
}

// table sets a table's rows in a schema, exposing the schema.
func (fake *fakePostgREST) table(schema, name string, rows ...map[string]any) {
	fake.mu.Lock()
	defer fake.mu.Unlock()
	if fake.tables[schema] == nil {
		fake.tables[schema] = map[string][]map[string]any{}
	}
	fake.exposed[schema] = true
	fake.tables[schema][name] = rows
}

func (fake *fakePostgREST) rows(schema, name string) []map[string]any {
	fake.mu.Lock()
	defer fake.mu.Unlock()
	return append([]map[string]any(nil), fake.tables[schema][name]...)
}

func (fake *fakePostgREST) received() []pgCall {
	fake.mu.Lock()
	defer fake.mu.Unlock()
	return append([]pgCall(nil), fake.calls...)
}

// policy is the default egress policy with the stand-in granted, never
// allow_private_networks.
func (fake *fakePostgREST) policy(t *testing.T, others ...string) safehttp.Policy {
	t.Helper()
	policy := safehttp.DefaultPolicy()
	if policy.AllowPrivateNetworks {
		t.Fatal("the default policy allows private networks, which would make these tests prove nothing")
	}
	policy.AllowedPrivateEndpoints = append([]string{strings.TrimPrefix(fake.URL, "http://")}, others...)
	return policy
}

// pgError answers with PostgREST's error shape.
func pgError(w http.ResponseWriter, status int, code, message string, details, hint any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{"code": code, "message": message, "details": details, "hint": hint})
}

// gatewayRefusal is how the gateway in front of a project turns a key away: no
// code and no details, which PostgREST's own errors always have.
func gatewayRefusal(w http.ResponseWriter, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusUnauthorized)
	_ = json.NewEncoder(w).Encode(map[string]any{"message": message, "hint": "Double check your Supabase `anon` or `service_role` API key."})
}

func pgAnswer(w http.ResponseWriter, status int, rows []map[string]any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if rows == nil {
		rows = []map[string]any{}
	}
	_ = json.NewEncoder(w).Encode(rows)
}

func (fake *fakePostgREST) serve(w http.ResponseWriter, r *http.Request) {
	call := pgCall{Method: r.Method, Path: r.URL.EscapedPath(), RawQuery: r.URL.RawQuery, Header: r.Header.Clone()}
	if r.Body != nil {
		contents, _ := io.ReadAll(r.Body)
		if len(contents) > 0 {
			if err := json.Unmarshal(contents, &call.Body); err != nil {
				call.Body = "unparsable: " + string(contents)
			}
		}
	}
	fake.mu.Lock()
	fake.calls = append(fake.calls, call)
	override, key := fake.override, fake.key
	fake.mu.Unlock()
	if override != nil && override(w, r, call) {
		return
	}
	if r.Header.Get("apikey") != key {
		gatewayRefusal(w, "Invalid API key")
		return
	}
	const prefix = "/rest/v1/"
	if !strings.HasPrefix(r.URL.Path, prefix) {
		pgError(w, http.StatusNotFound, "", "no route", nil, nil)
		return
	}
	table := strings.TrimPrefix(r.URL.Path, prefix)
	schema := r.Header.Get("Accept-Profile")
	if r.Method != http.MethodGet {
		schema = r.Header.Get("Content-Profile")
	}
	if schema == "" {
		schema = "public"
	}

	fake.mu.Lock()
	defer fake.mu.Unlock()
	if !fake.exposed[schema] {
		pgError(w, http.StatusNotAcceptable, "PGRST106", "Invalid schema: "+schema, nil, "Only the following schemas are exposed: public")
		return
	}
	count, isVirtual := fake.virtual[table]
	stored, isTable := fake.tables[schema][table]
	if !isTable && !(isVirtual && schema == "public") {
		pgError(w, http.StatusNotFound, "PGRST205", fmt.Sprintf("Could not find the table '%s.%s' in the schema cache", schema, table), nil, nil)
		return
	}
	query, err := pgParseQuery(r.URL.RawQuery)
	if err != nil {
		pgError(w, http.StatusBadRequest, "PGRST100", "failed to parse filter", err.Error(), nil)
		return
	}
	if isVirtual {
		stored = nil
		for id := 1; id <= count; id++ {
			stored = append(stored, map[string]any{"id": float64(id)})
		}
	}
	matches := func(row map[string]any) (bool, error) {
		for _, condition := range query.filters {
			matched, err := condition.matches(row)
			if err != nil || !matched {
				return false, err
			}
		}
		return true, nil
	}
	selected := []map[string]any{}
	kept := []map[string]any{}
	for _, row := range stored {
		matched, err := matches(row)
		if err != nil {
			pgError(w, http.StatusBadRequest, "42703", err.Error(), nil, nil)
			return
		}
		if matched {
			selected = append(selected, row)
		} else {
			kept = append(kept, row)
		}
	}
	representation := strings.Contains(r.Header.Get("Prefer"), "return=representation")
	switch r.Method {
	case http.MethodGet:
		if query.order != "" {
			column, direction, _ := strings.Cut(query.order, ".")
			sort.SliceStable(selected, func(i, j int) bool {
				less := pgCompare(selected[i][column], selected[j][column]) < 0
				if direction == "desc" {
					return pgCompare(selected[i][column], selected[j][column]) > 0
				}
				return less
			})
		}
		if query.offset >= len(selected) {
			selected = nil
		} else {
			selected = selected[query.offset:]
		}
		limit := fake.maxRows
		if query.limit >= 0 && query.limit < limit {
			limit = query.limit
		}
		if len(selected) > limit {
			selected = selected[:limit]
		}
		pgAnswer(w, http.StatusOK, selected)
	case http.MethodPost:
		record, isRecord := call.Body.(map[string]any)
		if !isRecord {
			pgError(w, http.StatusBadRequest, "PGRST102", "Empty or invalid json", nil, nil)
			return
		}
		row := map[string]any{"id": float64(fake.nextID)}
		fake.nextID++
		for key, value := range record {
			row[key] = value
		}
		fake.tables[schema][table] = append(stored, row)
		if representation {
			pgAnswer(w, http.StatusCreated, []map[string]any{row})
		} else {
			w.WriteHeader(http.StatusCreated)
		}
	case http.MethodPatch:
		record, _ := call.Body.(map[string]any)
		for _, row := range selected {
			for key, value := range record {
				row[key] = value
			}
		}
		pgAnswer(w, http.StatusOK, selected)
	case http.MethodDelete:
		fake.tables[schema][table] = kept
		pgAnswer(w, http.StatusOK, selected)
	default:
		pgError(w, http.StatusMethodNotAllowed, "", "method not allowed", nil, nil)
	}
}

// --- The filter grammar --------------------------------------------------------

type pgQuery struct {
	filters []pgCondition
	limit   int
	offset  int
	order   string
}

// pgCondition is a filter: one comparison, or a logic tree of them.
type pgCondition struct {
	column, operator, value string
	tree                    string
	children                []pgCondition
}

func pgParseQuery(raw string) (pgQuery, error) {
	query := pgQuery{limit: -1}
	if raw == "" {
		return query, nil
	}
	for _, part := range strings.Split(raw, "&") {
		rawKey, rawValue, _ := strings.Cut(part, "=")
		key, err := url.QueryUnescape(rawKey)
		if err != nil {
			return query, err
		}
		value, err := url.QueryUnescape(rawValue)
		if err != nil {
			return query, err
		}
		switch key {
		case "limit":
			if query.limit, err = strconv.Atoi(value); err != nil {
				return query, err
			}
		case "offset":
			if query.offset, err = strconv.Atoi(value); err != nil {
				return query, err
			}
		case "order":
			query.order = value
		case "select":
		case "and", "or":
			children, err := pgParseTree(value)
			if err != nil {
				return query, err
			}
			query.filters = append(query.filters, pgCondition{tree: key, children: children})
		default:
			// A top-level filter's value is everything after the operator,
			// quotes included: PostgREST does not unquote it.
			operator, operand, found := strings.Cut(value, ".")
			if !found {
				return query, fmt.Errorf("%q has no operator", value)
			}
			query.filters = append(query.filters, pgCondition{column: key, operator: operator, value: operand})
		}
	}
	return query, nil
}

// pgParseTree reads "(c1,c2,...)", where each condition is column.op.value
// and a column or value may be double-quoted with backslash escapes.
func pgParseTree(text string) ([]pgCondition, error) {
	if !strings.HasPrefix(text, "(") || !strings.HasSuffix(text, ")") {
		return nil, fmt.Errorf("logic tree %q is not in parentheses", text)
	}
	inner := text[1 : len(text)-1]
	conditions := []pgCondition{}
	for position := 0; position < len(inner); {
		column, next, err := pgToken(inner, position, ".")
		if err != nil {
			return nil, err
		}
		if next >= len(inner) || inner[next] != '.' {
			return nil, fmt.Errorf("condition at %d has no operator", position)
		}
		operator, next, err := pgToken(inner, next+1, ".")
		if err != nil || next >= len(inner) {
			return nil, fmt.Errorf("condition at %d has no value", position)
		}
		value, next, err := pgToken(inner, next+1, ",")
		if err != nil {
			return nil, err
		}
		conditions = append(conditions, pgCondition{column: column, operator: operator, value: value})
		if next < len(inner) {
			if inner[next] != ',' {
				return nil, fmt.Errorf("unexpected %q at %d", inner[next], next)
			}
			next++
		}
		position = next
	}
	return conditions, nil
}

// pgToken reads a quoted or bare token from position up to a stop
// character.
func pgToken(text string, position int, stop string) (string, int, error) {
	if position < len(text) && text[position] == '"' {
		var token strings.Builder
		for index := position + 1; index < len(text); index++ {
			switch text[index] {
			case '\\':
				index++
				if index < len(text) {
					token.WriteByte(text[index])
				}
			case '"':
				return token.String(), index + 1, nil
			default:
				token.WriteByte(text[index])
			}
		}
		return "", 0, fmt.Errorf("unclosed quote in %q", text)
	}
	end := position
	for end < len(text) && !strings.ContainsRune(stop, rune(text[end])) {
		if strings.ContainsRune(`"(),`, rune(text[end])) {
			return "", 0, fmt.Errorf("reserved %q unquoted in %q", text[end], text)
		}
		end++
	}
	return text[position:end], end, nil
}

func (condition pgCondition) matches(row map[string]any) (bool, error) {
	if condition.tree != "" {
		for _, child := range condition.children {
			matched, err := child.matches(row)
			if err != nil {
				return false, err
			}
			if condition.tree == "or" && matched {
				return true, nil
			}
			if condition.tree == "and" && !matched {
				return false, nil
			}
		}
		return condition.tree == "and", nil
	}
	value, present := row[condition.column]
	if !present {
		return false, fmt.Errorf("column %s does not exist", condition.column)
	}
	text := pgText(value)
	switch condition.operator {
	case "eq":
		return value != nil && text == condition.value, nil
	case "neq":
		return value != nil && text != condition.value, nil
	case "gt", "gte", "lt", "lte":
		if value == nil {
			return false, nil
		}
		compared := pgCompare(value, condition.value)
		switch condition.operator {
		case "gt":
			return compared > 0, nil
		case "gte":
			return compared >= 0, nil
		case "lt":
			return compared < 0, nil
		}
		return compared <= 0, nil
	case "like", "ilike":
		pattern := regexp.QuoteMeta(condition.value)
		pattern = strings.NewReplacer(`%`, `.*`, `\*`, `.*`, `_`, `.`).Replace(pattern)
		if condition.operator == "ilike" {
			pattern = "(?i)" + pattern
		}
		matched, err := regexp.MatchString("^"+pattern+"$", text)
		return value != nil && matched, err
	case "is":
		switch condition.value {
		case "null":
			return value == nil, nil
		case "not_null":
			return value != nil, nil
		case "true", "false":
			flag, isBool := value.(bool)
			return isBool && strconv.FormatBool(flag) == condition.value, nil
		}
		return false, fmt.Errorf("is takes null, not_null, true, false or unknown, not %q", condition.value)
	case "fts", "plfts", "phfts", "wfts":
		// Every word of the query in the text, case aside.
		for _, word := range strings.Fields(strings.ToLower(condition.value)) {
			if !strings.Contains(strings.ToLower(text), word) {
				return false, nil
			}
		}
		return value != nil, nil
	}
	return false, fmt.Errorf("unknown operator %q", condition.operator)
}

func pgText(value any) string {
	switch typed := value.(type) {
	case nil:
		return ""
	case string:
		return typed
	case float64:
		return strconv.FormatFloat(typed, 'f', -1, 64)
	}
	return fmt.Sprint(value)
}

// pgCompare compares as numbers when both read as numbers, else as text.
func pgCompare(left, right any) int {
	a, errA := strconv.ParseFloat(pgText(left), 64)
	b, errB := strconv.ParseFloat(pgText(right), 64)
	if errA == nil && errB == nil {
		switch {
		case a < b:
			return -1
		case a > b:
			return 1
		}
		return 0
	}
	return strings.Compare(pgText(left), pgText(right))
}

// --- Running the node ----------------------------------------------------------

// pgCredentials resolves "supa" to a Supabase credential for host, with no
// domains typed: its scope is the host's own.
func pgCredentials(host, key string) chatCredentials {
	return chatCredentials{"supa": {Name: "Supabase project", Type: nodes.SupabaseCredentialType, Fields: map[string]string{
		"host": host, "serviceRole": key,
	}}}
}

func pgIR(parameters map[string]any) workflow.IRNode {
	return workflow.IRNode{
		ID: "supa", Name: "Supabase", Type: nodes.SupabaseNodeType, TypeVersion: workflow.V(1),
		Parameters: parameters, Credentials: map[string]string{nodes.SupabaseCredentialType: "supa"},
	}
}

type pgRun struct {
	request engine.Request
	input   workflow.NodeInput
	policy  *safehttp.Policy
}

func runSupabase(t *testing.T, fake *fakePostgREST, parameters map[string]any, options ...func(*pgRun)) ([]workflow.Item, error) {
	t.Helper()
	run := pgRun{request: engine.Request{Credentials: pgCredentials(fake.URL, pgKey)}, input: oneItem()}
	for _, option := range options {
		option(&run)
	}
	policy := fake.policy(t)
	if run.policy != nil {
		policy = *run.policy
	}
	output, err := nodes.NewSupabaseExecutor(policy).Execute(context.Background(), pgIR(parameters), run.input, run.request)
	if err != nil {
		return nil, err
	}
	return output[0], nil
}

// pgConditions is a built filter's collection.
func pgConditions(rows ...map[string]any) map[string]any {
	list := make([]any, 0, len(rows))
	for _, row := range rows {
		list = append(list, row)
	}
	return map[string]any{"conditions": list}
}

// pgFields is Fields to Send's collection, in pairs of column and value.
func pgFields(pairs ...any) map[string]any {
	list := []any{}
	for index := 0; index+1 < len(pairs); index += 2 {
		list = append(list, map[string]any{"fieldId": pairs[index], "fieldValue": pairs[index+1]})
	}
	return map[string]any{"fieldValues": list}
}

func pgJSON(items []workflow.Item) []map[string]any {
	rows := make([]map[string]any, 0, len(items))
	for _, item := range items {
		rows = append(rows, item.JSON)
	}
	return rows
}

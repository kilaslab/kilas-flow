package nodes_test

// The guards a review asked for: a string filter's parameter is only ever a
// value, a full-text function is one PostgREST knows, a write cannot lean on
// an embedded resource's filter, Return All's request bound names its cause,
// a decimal keeps its digits, and a key pasted with a newline still signs.

import (
	"io"
	"net/http"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// pgItem runs the node on one item holding fields.
func pgItem(fields map[string]any) func(*pgRun) {
	return func(run *pgRun) { run.input = workflow.NodeInput{"main": {{JSON: fields}}} }
}

func pgParameters(values ...any) map[string]any {
	list := []any{}
	for _, value := range values {
		list = append(list, map[string]any{"value": value})
	}
	return map[string]any{"values": list}
}

// A $N outside a value's place is refused before any request: at the top
// level it may only follow [not.]operator., and inside a logic tree only a
// condition's column.[not.]operator. or an in list, so a parameter cannot
// choose the operator, the column or a whole filter. A Delete or Update
// whose template would let it do so touches no row.
func TestSupabaseStringFilterParameterCannotChooseTheOperator(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		operation, filter string
		values            map[string]any
	}{
		{"delete", "id=$1", pgParameters("gte.0")},
		{"delete", "id=$1", pgParameters("not.is.null")},
		{"update", "id=$1", pgParameters("gte.0")},
		{"delete", "id=not.$1", pgParameters("is.null")},
		{"delete", "or=$1", pgParameters("(id.gte.0)")},
		{"delete", "or=(id.$1.0)", pgParameters("gte")},
		{"delete", "or=(id.not.$1)", pgParameters("is.null")},
		{"delete", "or=($1.gte.0)", pgParameters("id")},
		{"delete", "or=($1)", pgParameters("id.gte.0")},
		{"delete", "and=(id.eq.1,or($1))", pgParameters("id.gte.0")},
		{"getAll", "id=$1", pgParameters("gte.0")},
		{"getAll", "order=$1", pgParameters("id")},
		{"getAll", "id=fts($1).x", pgParameters("english")},
	} {
		fake := newFakePostgREST(t)
		pgOrders(fake)
		parameters := map[string]any{"operation": test.operation, "tableId": "orders", "filterType": "string",
			"filterString": test.filter, "filterStringParameters": test.values}
		if test.operation == "update" {
			parameters["fieldsUi"] = pgFields("note", "x")
		}
		_, err := runSupabase(t, fake, parameters)
		if err == nil || !strings.Contains(err.Error(), "where only a value may go") {
			t.Errorf("%s %s: error = %v, want the parameter refused", test.operation, test.filter, err)
		}
		if calls := fake.received(); len(calls) != 0 {
			t.Errorf("%s %s: Supabase was called: %s", test.operation, test.filter, calls[0].RawQuery)
		}
		if len(fake.rows("public", "orders")) != 5 {
			t.Errorf("%s %s: rows changed", test.operation, test.filter)
		}
	}
}

// A $N in a value's place goes in as a value: at the top level as written
// (PostgREST takes everything after the operator literally, so quoting it
// would change the value compared), inside a logic tree or an in list
// quoted whenever it holds a reserved character, a space or nothing at all.
// A Delete or Update by such a filter touches the matching rows only.
func TestSupabaseStringFilterParameterIsAValue(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		filter string
		values map[string]any
		query  string
		ids    []float64
	}{
		{"id=eq.$1", pgParameters("gte.0"), "id=eq.gte.0", []float64{}},
		{"name=eq.$1", pgParameters("Zoë 東京"), "name=eq.Zo%C3%AB%20%E6%9D%B1%E4%BA%AC", []float64{3}},
		{"name=not.eq.$1", pgParameters("Ada"), "name=not.eq.Ada", nil},
		{"or=(id.eq.$1,id.eq.$2)", pgParameters("1", "not.is.null"), "or=%28id.eq.1%2Cid.eq.%22not.is.null%22%29", []float64{1}},
		{"or=(name.eq.$1)", pgParameters("Zoë 東京"), "or=%28name.eq.%22Zo%C3%AB%20%E6%9D%B1%E4%BA%AC%22%29", []float64{3}},
		{"or=(name.eq.$1)", pgParameters(""), "or=%28name.eq.%22%22%29", []float64{5}},
		{"or=(name.not.eq.$1,id.eq.5)", pgParameters("x"), "or=%28name.not.eq.x%2Cid.eq.5%29", nil},
		{"and=(id.gte.1,or(id.eq.$1,id.eq.2))", pgParameters("3"), "and=%28id.gte.1%2Cor%28id.eq.3%2Cid.eq.2%29%29", nil},
		{`or=("first name".eq.$1)`, pgParameters("a b"), "or=%28%22first%20name%22.eq.%22a%20b%22%29", nil},
		{"id=in.($1,$2)", pgParameters("1", "2,3"), "id=in.%281%2C%222%2C3%22%29", nil},
		{"or=(id.in.($1,$2))", pgParameters("1", "4"), "or=%28id.in.%281%2C4%29%29", nil},
	} {
		fake := newFakePostgREST(t)
		pgOrders(fake)
		items, err := runSupabase(t, fake, map[string]any{"operation": "getAll", "tableId": "orders", "filterType": "string",
			"filterString": test.filter, "filterStringParameters": test.values})
		if test.ids == nil {
			// The stand-in does not read every operator; the query is what
			// is pinned.
			if calls := fake.received(); len(calls) == 0 || calls[0].RawQuery != test.query+"&limit=50" {
				t.Errorf("%s: calls %v, error %v, want query %s", test.filter, calls, err, test.query)
			}
			continue
		}
		if err != nil {
			t.Fatalf("%s: %v", test.filter, err)
		}
		if call := fake.received()[0]; call.RawQuery != test.query+"&limit=50" {
			t.Errorf("%s: query = %s, want %s&limit=50", test.filter, call.RawQuery, test.query)
		}
		if got := pgIDs(pgJSON(items)); !reflect.DeepEqual(got, test.ids) {
			t.Errorf("%s: rows = %v, want %v", test.filter, got, test.ids)
		}
	}

	// A Delete whose $1 is in a value's place deletes the matching row only,
	// whatever the value holds.
	for _, test := range []struct {
		filter, value string
		left          int
	}{
		{"id=eq.$1", "gte.0", 5},
		{"or=(id.eq.$1)", "not.is.null", 5},
		{"or=(id.eq.$1)", "2", 4},
		{"id=eq.$1", "3", 4},
	} {
		fake := newFakePostgREST(t)
		pgOrders(fake)
		_, _ = runSupabase(t, fake, map[string]any{"operation": "delete", "tableId": "orders", "filterType": "string",
			"filterString": test.filter, "filterStringParameters": pgParameters(test.value)})
		if left := len(fake.rows("public", "orders")); left != test.left {
			t.Errorf("delete %s with %q: %d rows left, want %d", test.filter, test.value, left, test.left)
		}
	}
}

// Inside a logic tree or a list, PostgREST splits an unquoted value at a
// comma or a closing parenthesis, so a parameter next to other text in the
// same value (a pattern's wildcards, a list element's prefix) could add a
// condition even though the parameter itself is quoted. Such a template is
// refused before any request; the same pattern with the whole value in
// double quotes is sent as one escaped value, and a parameter that is the
// whole value still works.
func TestSupabaseStringFilterParameterIsAWholeValueInsideATree(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		operation, filter, value string
	}{
		{"delete", "or=(name.ilike.*$1*)", "x,id.gt.0"},
		{"getAll", "or=(name.ilike.*$1*)", "x,id.gt.0"},
		{"delete", "or=(name.ilike.$1*)", "x,id.gt.0"},
		{"delete", "and=(id.gt.0,or(name.like.a$1))", "x)"},
		{"delete", "id=in.(a$1)", "1,2"},
		{"delete", "or=(id.in.($1x))", "1,2"},
		{"delete", "id=in.(1,2$1)", "1"},
		{"delete", "tags=cs.{a$1}", "b,c"},
		{"delete", `or=(name.ilike."*$1*"x)`, "a"},
		{"delete", `or=(name.ilike.x"*$1*")`, "a"},
		{"delete", `or=(name.ilike."*$1*`, "a"},
		{"delete", "or=(id.eq.$1$2)", "1"},
	} {
		fake := newFakePostgREST(t)
		pgOrders(fake)
		values := pgParameters(test.value)
		if strings.Contains(test.filter, "$2") {
			values = pgParameters(test.value, "2")
		}
		_, err := runSupabase(t, fake, map[string]any{"operation": test.operation, "tableId": "orders", "filterType": "string",
			"filterString": test.filter, "filterStringParameters": values})
		if err == nil || !strings.Contains(err.Error(), "next to other text in the same value") {
			t.Errorf("%s %s: error = %v, want the template refused", test.operation, test.filter, err)
		}
		if calls := fake.received(); len(calls) != 0 {
			t.Errorf("%s %s: Supabase was called: %s", test.operation, test.filter, calls[0].RawQuery)
		}
		if len(fake.rows("public", "orders")) != 5 {
			t.Errorf("%s %s: rows changed", test.operation, test.filter)
		}
	}

	// The quoted form: the whole value in double quotes, the parameter's
	// quote and backslash escaped, so it stays one value.
	for _, test := range []struct {
		filter, value, query string
	}{
		{`or=(name.ilike."*$1*")`, `x,id.gt.0"`, `or=%28name.ilike.%22%2Ax%2Cid.gt.0%5C%22%2A%22%29`},
		{`or=(name.ilike."*$1*")`, `a\`, `or=%28name.ilike.%22%2Aa%5C%5C%2A%22%29`},
		{`or=(name.ilike."*$1*",id.eq.1)`, `x),id.gt.(0`, `or=%28name.ilike.%22%2Ax%29%2Cid.gt.%280%2A%22%2Cid.eq.1%29`},
		{`id=in.("a$1")`, `1,2`, `id=in.%28%22a1%2C2%22%29`},
		// Whole values, unquoted in the template, still go in quoted as
		// needed.
		{`or=(name.ilike.$1)`, `*x,id.gt.0*`, `or=%28name.ilike.%22%2Ax%2Cid.gt.0%2A%22%29`},
		{`id=in.(1,$1)`, `2,3`, `id=in.%281%2C%222%2C3%22%29`},
	} {
		fake := newFakePostgREST(t)
		pgOrders(fake)
		_, _ = runSupabase(t, fake, map[string]any{"operation": "getAll", "tableId": "orders", "filterType": "string",
			"filterString": test.filter, "filterStringParameters": pgParameters(test.value)})
		if calls := fake.received(); len(calls) == 0 || calls[0].RawQuery != test.query+"&limit=50" {
			t.Errorf("%s with %q: calls %v, want query %s", test.filter, test.value, calls, test.query)
		}
	}

	// A Delete by the quoted pattern deletes only the rows the one pattern
	// matches: none here, whatever the value holds.
	fake := newFakePostgREST(t)
	pgOrders(fake)
	_, _ = runSupabase(t, fake, map[string]any{"operation": "delete", "tableId": "orders", "filterType": "string",
		"filterString": `or=(note.ilike."*$1*")`, "filterStringParameters": pgParameters(`zz",id.gt.0`)})
	if left := len(fake.rows("public", "orders")); left != 5 {
		t.Errorf("delete by a quoted pattern: %d rows left, want 5", left)
	}
}

// A full-text condition's function is checked when the node runs, whatever
// its text looks like: only fts, plfts, phfts and wfts are sent, so a
// resolved value cannot become an operator and add a branch to the tree.
func TestSupabaseChecksTheFullTextFunctionWhenItRuns(t *testing.T) {
	t.Parallel()
	for _, function := range []string{"wfts.x,id.not.is.null,a.eq.{{", "=wfts", "{{ fts }}", "fts.", "FTS"} {
		for _, operation := range []string{"getAll", "delete"} {
			fake := newFakePostgREST(t)
			pgOrders(fake)
			// Through an expression, so the resolved text is what the run
			// reads, as written.
			_, err := runSupabase(t, fake, map[string]any{"operation": operation, "tableId": "orders",
				"filters": pgConditions(map[string]any{"keyName": "note", "condition": "fullText", "searchFunction": "={{ $json.f }}", "keyValue": "x"})},
				pgItem(map[string]any{"f": function}))
			if err == nil || !strings.Contains(err.Error(), "which is not one of fts, plfts, phfts and wfts") {
				t.Errorf("%s %q: error = %v, want the function refused", operation, function, err)
			}
			if calls := fake.received(); len(calls) != 0 {
				t.Errorf("%s %q: Supabase was called: %s", operation, function, calls[0].RawQuery)
			}
		}
	}
	// So is the condition: text that only looks like an expression is not
	// let through.
	for _, condition := range []string{"=eq", "{{ eq }}", "eq.1,id.gte"} {
		fake := newFakePostgREST(t)
		pgOrders(fake)
		_, err := runSupabase(t, fake, map[string]any{"operation": "delete", "tableId": "orders",
			"filters": pgConditions(map[string]any{"keyName": "id", "condition": "={{ $json.c }}", "keyValue": "1"})},
			pgItem(map[string]any{"c": condition}))
		if err == nil || !strings.Contains(err.Error(), "which is not one of eq") {
			t.Errorf("condition %q: error = %v, want it refused", condition, err)
		}
		if len(fake.received()) != 0 {
			t.Errorf("condition %q: Supabase was called", condition)
		}
	}
	// Saving stays lenient for an expression, which is judged when it runs.
	definition, found := aiRegistry(t).Get(nodes.SupabaseNodeType, workflow.V(1))
	if !found {
		t.Fatal("the Supabase node is not registered")
	}
	if err := definition.Validate(workflow.Node{Type: nodes.SupabaseNodeType, Parameters: map[string]any{"tableId": "orders", "operation": "getAll",
		"filters": pgConditions(map[string]any{"keyName": "a", "condition": "fullText", "searchFunction": "={{ $json.f }}"})}}); err != nil {
		t.Errorf("Validate() = %v, want an expression saved", err)
	}
}

// An Update or Delete cannot be aimed by an embedded resource's filter: a
// dotted key filters the embedded children, not the rows written, so it is
// refused, and only a top-level column filter or a logic tree counts as
// choosing rows. Get Many may still use one.
func TestSupabaseWriteRefusesAnEmbeddedResourceFilter(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		operation, filter string
	}{
		{"delete", "items.id=eq.5"},
		{"delete", "select=*,items(*)&items.id=eq.5"},
		{"delete", "items.limit=1"},
		{"delete", "items.order=id"},
		{"update", "items.or=(id.eq.1)"},
		{"update", "id=eq.1&items.id=eq.5"},
	} {
		fake := newFakePostgREST(t)
		pgOrders(fake)
		parameters := map[string]any{"operation": test.operation, "tableId": "orders", "filterType": "string", "filterString": test.filter}
		if test.operation == "update" {
			parameters["fieldsUi"] = pgFields("note", "x")
		}
		_, err := runSupabase(t, fake, parameters)
		if err == nil || !strings.Contains(err.Error(), "filters an embedded resource") {
			t.Errorf("%s %s: error = %v, want the dotted key refused", test.operation, test.filter, err)
		}
		if len(fake.received()) != 0 || len(fake.rows("public", "orders")) != 5 {
			t.Errorf("%s %s: Supabase was called or rows changed", test.operation, test.filter)
		}
	}
	// The logic keys spelled with a dot choose rows.
	for _, filter := range []string{"not.or=(id.lt.5)", "not.and=(id.lt.5,id.gt.0)"} {
		fake := newFakePostgREST(t)
		pgOrders(fake)
		fake.override = func(w http.ResponseWriter, r *http.Request, call pgCall) bool {
			pgAnswer(w, http.StatusOK, nil)
			return true
		}
		if _, err := runSupabase(t, fake, map[string]any{"operation": "delete", "tableId": "orders", "filterType": "string", "filterString": filter}); err != nil {
			t.Errorf("%s: %v", filter, err)
		}
		if len(fake.received()) != 1 {
			t.Errorf("%s: %d calls, want 1", filter, len(fake.received()))
		}
	}
	// Get Many reads an embedded filter as PostgREST does.
	fake := newFakePostgREST(t)
	fake.override = func(w http.ResponseWriter, r *http.Request, call pgCall) bool {
		pgAnswer(w, http.StatusOK, nil)
		return true
	}
	if _, err := runSupabase(t, fake, map[string]any{"operation": "getAll", "tableId": "orders", "filterType": "string",
		"filterString": "select=*,items(*)&items.id=eq.5"}); err != nil {
		t.Errorf("getAll: %v", err)
	}
}

// pgPaged answers like a project whose max-rows setting is pageSize, over
// rows {"id": 1} to {"id": total}, without building the table for each
// request.
func pgPaged(total, pageSize int) func(w http.ResponseWriter, r *http.Request, call pgCall) bool {
	return func(w http.ResponseWriter, r *http.Request, call pgCall) bool {
		limit, offset := pageSize, 0
		for _, part := range strings.Split(call.RawQuery, "&") {
			key, value, _ := strings.Cut(part, "=")
			number, _ := strconv.Atoi(value)
			switch key {
			case "limit":
				limit = min(number, pageSize)
			case "offset":
				offset = number
			}
		}
		rows := []map[string]any{}
		for id := offset + 1; id <= total && len(rows) < limit; id++ {
			rows = append(rows, map[string]any{"id": float64(id)})
		}
		pgAnswer(w, http.StatusOK, rows)
		return true
	}
}

// A project answering a hundred rows a request is read whole at exactly the
// bound, the closing empty page included; one with more rows than the
// request bound reaches is stopped, and the error names the server's page
// size as the cause.
func TestSupabaseReturnAllRequestBoundNamesThePageSize(t *testing.T) {
	t.Parallel()
	fake := newFakePostgREST(t)
	fake.override = pgPaged(100_000, 100)
	items, err := runSupabase(t, fake, map[string]any{"operation": "getAll", "tableId": "events", "filterType": "none", "returnAll": true})
	if err != nil || len(items) != 100_000 {
		t.Fatalf("exactly the bound at 100 rows a request: %d rows, error %v", len(items), err)
	}
	if calls := fake.received(); len(calls) != 1001 || calls[1000].RawQuery != "limit=1&offset=100000" {
		t.Errorf("%d calls, last %s: want 1001, the last the closing one", len(calls), calls[len(calls)-1].RawQuery)
	}

	fake = newFakePostgREST(t)
	fake.override = pgPaged(60_000, 50)
	_, err = runSupabase(t, fake, map[string]any{"operation": "getAll", "tableId": "events", "filterType": "none", "returnAll": true})
	if err == nil || !strings.Contains(err.Error(), "the project returns at most 50 rows per request") ||
		!strings.Contains(err.Error(), "raise its max-rows setting or use Limit") {
		t.Fatalf("error = %v, want the page size named", err)
	}
	if calls := len(fake.received()); calls != 1001 {
		t.Errorf("%d calls, want 1001", calls)
	}
}

// A server answering more rows than Return All asked for gives no row
// twice and none past the bound: each page is cut to what was asked, and
// the read goes on by offset.
func TestSupabaseReturnAllKeepsToWhatItAskedFor(t *testing.T) {
	t.Parallel()
	fake := newFakePostgREST(t)
	fake.override = func(w http.ResponseWriter, r *http.Request, call pgCall) bool {
		offset := 0
		for _, part := range strings.Split(call.RawQuery, "&") {
			if value, found := strings.CutPrefix(part, "offset="); found {
				offset, _ = strconv.Atoi(value)
			}
		}
		// Up to 1500 rows from the offset, of a table of 2200.
		rows := []map[string]any{}
		for id := offset + 1; id <= 2200 && len(rows) < 1500; id++ {
			rows = append(rows, map[string]any{"id": float64(id)})
		}
		pgAnswer(w, http.StatusOK, rows)
		return true
	}
	items, err := runSupabase(t, fake, map[string]any{"operation": "getAll", "tableId": "events", "filterType": "none", "returnAll": true})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if len(items) != 2200 {
		t.Fatalf("%d rows, want 2200", len(items))
	}
	for index, item := range items {
		if item.JSON["id"] != float64(index+1) {
			t.Fatalf("row %d is %v, want id %d: a row repeated or went missing", index, item.JSON["id"], index+1)
		}
	}
	var queries []string
	for _, call := range fake.received() {
		queries = append(queries, call.RawQuery)
	}
	want := []string{"limit=1000", "limit=1000&offset=1000", "limit=1000&offset=2000", "limit=1000&offset=2200"}
	if !reflect.DeepEqual(queries, want) {
		t.Errorf("queries = %v, want %v", queries, want)
	}
}

// A decimal whose digits a float64 does not keep stays text, like an
// integer past 2^53; one a float64 writes back the same is a number.
func TestSupabaseKeepsEveryDigitOfADecimal(t *testing.T) {
	t.Parallel()
	body := `[{"exact":123.45,"long":123.4500000000000000001,"tiny":1e-400,"tenth":0.1,"zeros":1.50,"sci":1e3,"pi":3.141592653589793238462643383279}]`
	fake := newFakePostgREST(t)
	fake.override = func(w http.ResponseWriter, r *http.Request, call pgCall) bool {
		_, _ = io.WriteString(w, body)
		return true
	}
	items, err := runSupabase(t, fake, map[string]any{"operation": "getAll", "tableId": "orders", "filterType": "none", "limit": 1.0})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	want := map[string]any{
		"exact": 123.45, "long": "123.4500000000000000001", "tiny": "1e-400", "tenth": 0.1, "zeros": 1.5, "sci": 1000.0,
		"pi": "3.141592653589793238462643383279",
	}
	if got := pgJSON(items)[0]; !reflect.DeepEqual(got, want) {
		t.Errorf("row = %#v, want %#v", got, want)
	}
}

// A built filter's condition and full-text function are required: the
// editor starts a new condition at Equals and to_tsquery, and a saved row
// without one is refused by name when it runs, as n8n refuses it, rather
// than read as a default the row does not hold.
func TestSupabaseConditionAndSearchFunctionAreRequired(t *testing.T) {
	t.Parallel()
	definition, found := aiRegistry(t).Get(nodes.SupabaseNodeType, workflow.V(1))
	if !found {
		t.Fatal("the Supabase node is not registered")
	}
	fields := map[string]node.PropertyDefinition{}
	for _, parameter := range definition.Parameters {
		if parameter.Key == "filters" {
			for _, field := range parameter.Groups[0].Fields {
				fields[field.Key] = field
			}
		}
	}
	if field := fields["condition"]; !field.Required || field.Default != "eq" {
		t.Errorf("condition: required %v, default %v; want required, new rows starting at eq", field.Required, field.Default)
	}
	if field := fields["searchFunction"]; !field.Required || field.Default != "fts" {
		t.Errorf("searchFunction: required %v, default %v; want required, new rows starting at fts", field.Required, field.Default)
	}
	for _, test := range []struct {
		row  map[string]any
		want string
	}{
		{map[string]any{"keyName": "id", "keyValue": "1"}, "condition 1 has no condition: choose how to compare the column"},
		{map[string]any{"keyName": "id", "condition": "", "keyValue": "1"}, "condition 1 has no condition"},
		{map[string]any{"keyName": "note", "condition": "fullText", "keyValue": "x"}, "condition 1 is Full-Text but has no search function: choose fts, plfts, phfts or wfts"},
	} {
		fake := newFakePostgREST(t)
		pgOrders(fake)
		_, err := runSupabase(t, fake, map[string]any{"operation": "delete", "tableId": "orders", "filters": pgConditions(test.row)})
		if err == nil || !strings.Contains(err.Error(), test.want) {
			t.Errorf("%v: error = %v, want %q", test.row, err, test.want)
		}
		if len(fake.received()) != 0 {
			t.Errorf("%v: Supabase was called", test.row)
		}
		err = definition.Validate(workflow.Node{Type: nodes.SupabaseNodeType, Parameters: map[string]any{"tableId": "orders", "operation": "delete",
			"filters": pgConditions(test.row)}})
		if err == nil || !strings.Contains(err.Error(), strings.SplitN(test.want, ":", 2)[0]) {
			t.Errorf("%v: Validate() = %v, want %q", test.row, err, test.want)
		}
	}
}

// A key pasted with a newline or spaces signs every header with the key
// alone: apikey as well as the bearer token.
func TestSupabaseSendsTheTrimmedKey(t *testing.T) {
	t.Parallel()
	const legacy = "eyJhbGciOiJIUzI1NiJ9.eyJyb2xlIjoic2VydmljZV9yb2xlIn0.c2lnbmF0dXJlX3Jvd3M"
	for _, key := range []string{pgKey, legacy} {
		fake := newFakePostgREST(t)
		pgOrders(fake)
		fake.override = func(w http.ResponseWriter, r *http.Request, call pgCall) bool {
			pgAnswer(w, http.StatusOK, nil)
			return true
		}
		_, err := runSupabase(t, fake, map[string]any{"operation": "getAll", "tableId": "orders", "filterType": "none"},
			func(run *pgRun) { run.request.Credentials = pgCredentials(fake.URL, " "+key+"\n") })
		if err != nil {
			t.Fatalf("%s: Execute() error = %v", key[:8], err)
		}
		header := fake.received()[0].Header
		if header.Get("apikey") != key {
			t.Errorf("%s: apikey %q, want the trimmed key", key[:8], header.Get("apikey"))
		}
		if bearer := header.Get("Authorization"); key == legacy && bearer != "Bearer "+key {
			t.Errorf("%s: Authorization %q", key[:8], bearer)
		}
	}
	// The run's own fake checks the key as well: a trimmed key is accepted.
	fake := newFakePostgREST(t)
	pgOrders(fake)
	items, err := runSupabase(t, fake, map[string]any{"operation": "getAll", "tableId": "orders", "filterType": "none"},
		func(run *pgRun) { run.request.Credentials = pgCredentials(fake.URL, pgKey+"\r\n") })
	if err != nil || len(items) != 5 {
		t.Errorf("%d rows, error %v", len(items), err)
	}
}

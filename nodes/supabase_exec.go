package nodes

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/kilaslab/kilas-flow/internal/awaiting"
	"github.com/kilaslab/kilas-flow/internal/credentials"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

const (
	// supabasePageSize is the most rows one Get Many request asks for, which
	// is also a Supabase project's default max-rows setting.
	supabasePageSize = 1000
	// supabaseMaxRows bounds what one item's Get Many reads, so a table of
	// millions of rows cannot fill the run's memory: Return All past it stops
	// with an error instead of returning a part of the table as if it were
	// all of it.
	supabaseMaxRows = 100_000
	// supabaseMaxPages bounds the requests behind it, for a server whose
	// max-rows setting answers in small pages.
	supabaseMaxPages = 1000
	// supabaseMaxDetail is how much of PostgREST's explanation an error keeps.
	supabaseMaxDetail = 400
	// supabaseStatusPaused is Supabase's own status for a paused project.
	supabaseStatusPaused = 540
)

// supabaseQuoted are the characters PostgREST reads as structure inside a
// filter's value or column name (a list's comma, the dot before an
// operator, a cast's colon, a logic tree's parentheses, a quote and its
// escape, an array's braces). A value holding one is sent double-quoted.
const supabaseQuoted = `,.:()"\{}`

// SupabaseExecutor runs the Supabase node. Each request goes through the
// instance's egress policy to the host of the attached credential, whose
// scope is checked before the key is placed.
type SupabaseExecutor struct {
	policy safehttp.Policy
	// client follows no redirect: a write moved to another address would
	// either be dropped or turned into a read, and the key is meant for the
	// project's own host alone.
	client *http.Client
	// keys serves the OAuth2 sign-in: it reads the projects' keys, and holds
	// those read lately.
	keys *supabaseKeys
}

// NewSupabaseExecutor builds the Supabase node over the egress policy.
func NewSupabaseExecutor(policy safehttp.Policy) *SupabaseExecutor {
	return newSupabaseExecutor(policy, safehttp.NewClient(policy))
}

func newSupabaseExecutor(policy safehttp.Policy, client *http.Client) *SupabaseExecutor {
	bound := *client
	bound.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &SupabaseExecutor{
		policy: policy, client: &bound,
		keys: newSupabaseKeys(credentials.NewSupabaseManagement(policy, client)),
	}
}

// supabaseCall is one item's resolved node and what its requests share.
type supabaseCall struct {
	executor *SupabaseExecutor
	ctx      context.Context
	// authored is the parameters as they were written, and ir has them resolved.
	authored   map[string]any
	ir         workflow.IRNode
	request    engine.Request
	credential engine.Credential
	key        string
	// project is where the key came from under OAuth2, or nil for a pasted
	// one.
	project *supabaseProjectLogin
	base    *url.URL
	table   string
	// schema is the custom schema, or "" for the project's default.
	schema    string
	operation string
}

// supabasePair is one query parameter, kept in order so a request's address
// is the same on every run.
type supabasePair struct{ key, value string }

func (executor *SupabaseExecutor) Execute(ctx context.Context, ir workflow.IRNode, input workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
	if request.FromAIArguments != nil {
		// Run as an agent's tool form: refused before anything is sent. The
		// agent validated the form already; the executor does not take its
		// word.
		if err := refuseWorkspaceToolRun(SupabaseToolNodeType, ir); err != nil {
			return nil, err
		}
	}
	return chatItems(ctx, ir, input, request, func(resolved workflow.IRNode, item workflow.Item) ([]workflow.Item, error) {
		return executor.runItem(ctx, ir.Parameters, resolved, item, request)
	})
}

func (executor *SupabaseExecutor) runItem(ctx context.Context, authored map[string]any, ir workflow.IRNode, item workflow.Item, request engine.Request) ([]workflow.Item, error) {
	parameters := ir.Parameters
	authentication := strings.TrimSpace(textValue(parameters["authentication"], SupabaseSecretKey))
	if authentication != SupabaseSecretKey && authentication != SupabaseOAuth2 {
		return nil, fmt.Errorf("node %q: %w", ir.Name, unsupportedSupabaseAuthentication(authentication))
	}
	resource, operation := chatOperation(ir, SupabaseResourceRow, SupabaseDefaultOperation)
	if !SupabaseSupports(authentication, resource, operation) {
		return nil, unsupportedChatOperation(ir, "Supabase", resource, operation)
	}
	table := strings.TrimSpace(textValue(parameters["tableId"], ""))
	if problem := SupabaseTableProblem(table); problem != "" {
		return nil, fmt.Errorf("node %q: tableId: %s", ir.Name, problem)
	}
	schema := ""
	if gitHubFlag(parameters["useCustomSchema"], false) {
		schema = strings.TrimSpace(textValue(parameters["schema"], ""))
		if problem := supabaseSchemaProblem(schema); problem != "" {
			return nil, fmt.Errorf("node %q: schema: %s", ir.Name, problem)
		}
	}
	call := &supabaseCall{executor: executor, ctx: ctx, authored: authored, ir: ir, request: request, table: table, schema: schema, operation: operation}
	connect := call.connect
	if authentication == SupabaseOAuth2 {
		connect = call.connectAccount
	}
	if err := connect(); err != nil {
		return nil, err
	}
	rows, err := call.run(item)
	if err != nil {
		return nil, err
	}
	produced := make([]workflow.Item, 0, len(rows))
	for _, row := range rows {
		produced = append(produced, workflow.Item{JSON: row, Paired: item.Paired})
	}
	return produced, nil
}

// supabaseSchemaProblem says why a schema name cannot be sent in a profile
// header, or "" when it can.
func supabaseSchemaProblem(schema string) string {
	if schema == "" {
		return "Use custom schema is on but no schema is named"
	}
	if len(schema) > supabaseMaxTableName {
		return fmt.Sprintf("the schema name is %d bytes long, and PostgreSQL names are at most %d", len(schema), supabaseMaxTableName)
	}
	for _, r := range schema {
		if unicode.IsControl(r) || r == ',' {
			return fmt.Sprintf("the schema name %q holds a comma or a control character", schema)
		}
	}
	return ""
}

// connect resolves the attached supabaseApi credential and the project's REST
// address.
func (call *supabaseCall) connect() error {
	credential, found, err := call.request.ResolveAttachedCredential(call.ctx, call.ir, SupabaseCredentialType)
	if err != nil {
		return err
	}
	if !found {
		return fmt.Errorf("node %q: no %s credential is attached to it; attach a Supabase credential holding the project URL and a secret or service role key", call.ir.Name, SupabaseCredentialType)
	}
	if err := credential.CheckType(SupabaseCredentialType); err != nil {
		return fmt.Errorf("node %q: %w", call.ir.Name, err)
	}
	key := strings.TrimSpace(credential.Fields["serviceRole"])
	if key == "" {
		return fmt.Errorf("node %q: the Supabase credential has no key", call.ir.Name)
	}
	base, err := supabaseEndpoint(credential.Fields["host"], nil)
	if err != nil {
		return fmt.Errorf("node %q: the Supabase credential's host: %w", call.ir.Name, err)
	}
	call.credential, call.key, call.base = credential, key, base
	return nil
}

// fail names the node, the operation and the table in an error.
func (call *supabaseCall) fail(err error) error {
	return fmt.Errorf("node %q: could not %s table %q: %w", call.ir.Name, supabaseAction(call.operation), call.table, err)
}

// supabaseAction words an operation for an error.
func supabaseAction(operation string) string {
	switch operation {
	case "create":
		return "create a row in"
	case "delete":
		return "delete rows from"
	case "get":
		return "get a row from"
	case "getAll":
		return "get rows from"
	case "update":
		return "update rows in"
	}
	return operation + " on"
}

// --- The operations ----------------------------------------------------------

func (call *supabaseCall) run(item workflow.Item) ([]map[string]any, error) {
	parameters := call.ir.Parameters
	switch call.operation {
	case "create":
		record, err := supabaseRecord(parameters, item, false)
		if err != nil {
			return nil, call.fail(err)
		}
		return call.send(http.MethodPost, nil, record)
	case "get":
		filter, err := supabaseManualFilter(parameters["filters"], true, true)
		if err != nil {
			return nil, call.fail(err)
		}
		if filter == nil {
			return nil, call.fail(errors.New("Get needs at least one condition naming the row's columns and values"))
		}
		return call.send(http.MethodGet, filter, nil)
	case "getAll":
		filter, err := call.filter(false)
		if err != nil {
			return nil, call.fail(err)
		}
		return call.list(filter)
	case "update":
		filter, err := call.filter(true)
		if err != nil {
			return nil, call.fail(err)
		}
		record, err := supabaseRecord(parameters, item, true)
		if err != nil {
			return nil, call.fail(err)
		}
		return call.send(http.MethodPatch, filter, record)
	case "delete":
		filter, err := call.filter(true)
		if err != nil {
			return nil, call.fail(err)
		}
		return call.send(http.MethodDelete, filter, nil)
	}
	return nil, unsupportedChatOperation(call.ir, "Supabase", SupabaseResourceRow, call.operation)
}

// filter reads the node's filter for Get Many, Update and Delete. required
// refuses one that would select every row, which a write must not do.
func (call *supabaseCall) filter(required bool) ([]supabasePair, error) {
	parameters := call.ir.Parameters
	filterType := strings.TrimSpace(textValue(parameters["filterType"], SupabaseFilterManual))
	modes := SupabaseFilterModes(call.operation)
	if !supabaseIn(filterType, modes) {
		return nil, fmt.Errorf("filterType %q is not one %s takes: use %s", filterType, call.operation, strings.Join(modes, ", "))
	}
	var (
		filter []supabasePair
		err    error
	)
	switch filterType {
	case SupabaseFilterNone:
		return nil, nil
	case SupabaseFilterManual:
		matchType := strings.TrimSpace(textValue(parameters["matchType"], SupabaseMatchAny))
		if matchType != SupabaseMatchAny && matchType != SupabaseMatchAll {
			return nil, fmt.Errorf("matchType %q is not supported: use anyFilter or allFilters", matchType)
		}
		filter, err = supabaseManualFilter(parameters["filters"], matchType == SupabaseMatchAll, false)
	case SupabaseFilterString:
		filter, err = supabaseStringFilter(textValue(parameters["filterString"], ""), parameters["filterStringParameters"], call.operation == "getAll")
	}
	if err != nil {
		return nil, err
	}
	if required {
		for _, pair := range filter {
			if strings.Contains(pair.key, ".") && !supabaseLogicKeys[pair.key] {
				return nil, fmt.Errorf("the filter string's %s filters an embedded resource, which PostgREST applies to the embedded rows only, not to the rows %s writes; "+
					"filter the table's own columns instead", pair.key, call.operation)
			}
		}
		if !supabaseFilters(filter) {
			return nil, fmt.Errorf("the filter selects no rows by any column, so %s would change every row of the table; add a condition", call.operation)
		}
		if call.request.FromAIArguments != nil {
			// Run as an agent's tool: a pattern of wildcards alone matches
			// every row with a value, so the model's * would write them all.
			if conditions := supabaseWildcardConditions(filter); len(conditions) > 0 {
				return nil, fmt.Errorf("the filter's like or ilike condition %s is a pattern made only of wildcards, which matches every row, "+
					"so %s as an agent's tool refuses it; give a pattern with some text in it", conditions[0], call.operation)
			}
		}
		if err := call.refuseEmptyPattern(filterType, filter); err != nil {
			return nil, err
		}
	}
	return filter, nil
}

// refuseEmptyPattern stops an Update or a Delete whose like or ilike pattern an
// expression left with wildcards alone.
func (call *supabaseCall) refuseEmptyPattern(filterType string, filter []supabasePair) error {
	if filterType == SupabaseFilterManual {
		if err := refuseEmptyPattern(call.authored["filters"], call.ir.Parameters["filters"], supabaseMany); err != nil {
			return err
		}
		return refuseEmptyComparison(call.authored["filters"], call.ir.Parameters["filters"], true)
	}
	written := call.authored["filterString"]
	if !holdsExpressionMarker(written) && !holdsExpressionMarker(call.authored["filterStringParameters"]) {
		return nil
	}
	// What the author typed is the filter with a letter in place of each expression: a
	// pattern that is wildcards alone there too is theirs.
	typed, _ := supabaseStringFilter(supabaseTyped(written), supabaseTypedParameters(call.authored["filterStringParameters"], call.ir.Parameters["filterStringParameters"]), false)
	theirs := supabaseWildcardConditions(typed)
	for _, condition := range supabaseWildcardConditions(filter) {
		if index := slices.Index(theirs, condition); index >= 0 {
			theirs = slices.Delete(theirs, index, index+1)
			continue
		}
		return emptyPatternError(condition)
	}
	return nil
}

// supabaseTemplate is an expression inside a text.
var supabaseTemplate = regexp.MustCompile(`(?s)\{\{.*?\}\}`)

// supabaseTyped is a text with a letter where the author wrote an expression.
func supabaseTyped(written any) string {
	if marker, _ := written.(map[string]any); marker != nil {
		source, _ := marker["value"].(string)
		return supabaseTemplate.ReplaceAllString(source, "x")
	}
	return textValue(written, "")
}

// supabaseTypedParameters is the filter string's parameters in the same way.
func supabaseTypedParameters(written, resolved any) any {
	authored, _ := supabaseCollectionRows(written, "values")
	rows, _ := supabaseCollectionRows(resolved, "values")
	typed := make([]any, len(rows))
	for index, row := range rows {
		value := row["value"]
		if index >= len(authored) || holdsExpressionMarker(authored[index]) {
			value = "x"
		}
		typed[index] = map[string]any{"value": value}
	}
	return map[string]any{"values": typed}
}

// supabaseLikeValue reads a [not.]like or ilike comparison: its optional
// (any) or (all) modifier and the value after the dot.
var supabaseLikeValue = regexp.MustCompile(`^(not\.)?(like|ilike)(\([^()]*\))?\.`)

// supabaseLogicTerm is a nested logic tree inside another.
var supabaseLogicTerm = regexp.MustCompile(`^(not\.)?(and|or)\(`)

// supabaseWildcardConditions names each like or ilike condition of a filter, at
// the top level or inside a logic tree, whose pattern (or one of whose
// (any)/(all) patterns) is made only of wildcards.
func supabaseWildcardConditions(filter []supabasePair) []string {
	var found []string
	for _, pair := range filter {
		if supabaseNotFilters[pair.key] {
			continue
		}
		if supabaseLogicKeys[pair.key] {
			inner := strings.TrimSpace(pair.value)
			if strings.HasPrefix(inner, "(") && strings.HasSuffix(inner, ")") {
				found = append(found, supabaseWildcardTree(inner[1:len(inner)-1])...)
			}
			continue
		}
		// At the top level the value is everything after the operator,
		// quotes included.
		if supabaseWildcardComparison(pair.value, false) {
			found = append(found, pair.key+"="+pair.value)
		}
	}
	return found
}

// supabaseWildcardTree looks through a logic tree's conditions.
func supabaseWildcardTree(tree string) []string {
	var found []string
	for _, term := range supabaseSplitTerms(tree) {
		if match := supabaseLogicTerm.FindString(term); match != "" && strings.HasSuffix(term, ")") {
			found = append(found, supabaseWildcardTree(term[len(match):len(term)-1])...)
			continue
		}
		// column.comparison, the column bare or double-quoted.
		rest := term
		if strings.HasPrefix(rest, `"`) {
			closing := supabaseClosingQuote(rest, 1)
			if closing < 0 {
				continue
			}
			rest = rest[closing+1:]
		} else if dot := strings.IndexByte(rest, '.'); dot >= 0 {
			rest = rest[dot:]
		}
		if supabaseWildcardComparison(strings.TrimPrefix(rest, "."), true) {
			found = append(found, term)
		}
	}
	return found
}

// supabaseSplitTerms splits a logic tree's inside at its own commas, not at
// those inside quotes, parentheses or braces.
func supabaseSplitTerms(tree string) []string {
	var (
		terms  []string
		depth  int
		quoted bool
		start  int
	)
	for index := 0; index < len(tree); index++ {
		switch char := tree[index]; {
		case quoted && char == '\\':
			index++
		case char == '"':
			quoted = !quoted
		case quoted:
		case char == '(' || char == '{':
			depth++
		case char == ')' || char == '}':
			depth--
		case char == ',' && depth == 0:
			terms = append(terms, tree[start:index])
			start = index + 1
		}
	}
	return append(terms, tree[start:])
}

// supabaseWildcardComparison reports whether a comparison is like or ilike
// with a pattern of wildcards alone. inTree unquotes a double-quoted value,
// which only a logic tree or a list reads as quotes.
func supabaseWildcardComparison(comparison string, inTree bool) bool {
	match := supabaseLikeValue.FindStringSubmatch(comparison)
	if match == nil {
		return false
	}
	value := comparison[len(match[0]):]
	if match[3] != "" {
		// (any) or (all) take a list of patterns: {a,b}.
		value = strings.TrimSuffix(strings.TrimPrefix(value, "{"), "}")
		for _, element := range supabaseSplitTerms(value) {
			if onlyWildcards(supabaseUnquote(element), supabaseMany) {
				return true
			}
		}
		return false
	}
	if inTree {
		value = supabaseUnquote(value)
	}
	return onlyWildcards(value, supabaseMany)
}

// supabaseUnquote reads a double-quoted value, or returns it as it is.
func supabaseUnquote(value string) string {
	if len(value) < 2 || value[0] != '"' || value[len(value)-1] != '"' {
		return value
	}
	var out strings.Builder
	for index := 1; index < len(value)-1; index++ {
		if value[index] == '\\' && index+1 < len(value)-1 {
			index++
		}
		out.WriteByte(value[index])
	}
	return out.String()
}

// supabaseMany are the characters PostgREST reads as any text in a like pattern.
const supabaseMany = "*%"

// supabaseNotFilters are the query parameters that shape an answer without
// choosing rows.
var supabaseNotFilters = map[string]bool{"select": true, "order": true, "limit": true, "offset": true, "columns": true, "on_conflict": true}

// supabaseLogicKeys are the logic trees, which choose rows by the conditions
// inside them.
var supabaseLogicKeys = map[string]bool{"and": true, "or": true, "not.and": true, "not.or": true}

// supabaseFilters reports whether a query chooses the table's own rows: by a
// top-level column filter or a logic tree. A dotted key filters an embedded
// resource's rows, not the table's, so it chooses none.
func supabaseFilters(query []supabasePair) bool {
	for _, pair := range query {
		if supabaseLogicKeys[pair.key] {
			return true
		}
		if !supabaseNotFilters[pair.key] && !strings.Contains(pair.key, ".") {
			return true
		}
	}
	return false
}

// list is Get Many: pages of at most a thousand rows, by offset, until the
// limit, an empty page or the bound.
//
// A short page does not end the read: a project whose max-rows setting is
// below a thousand answers every page short, and stopping there would
// return part of the table as if it were all of it. An empty page does.
func (call *supabaseCall) list(filter []supabasePair) ([]map[string]any, error) {
	parameters := call.ir.Parameters
	returnAll := gitHubFlag(parameters["returnAll"], false)
	limit := supabaseMaxRows
	if !returnAll {
		value, present, err := wordPressInteger(parameters["limit"])
		if err != nil {
			return nil, call.fail(fmt.Errorf("limit: %w", err))
		}
		if !present {
			value = SupabaseDefaultLimit
		}
		if value < 1 || value > supabaseMaxRows {
			return nil, call.fail(fmt.Errorf("limit must be between 1 and %d, got %d; to read more, narrow the read with a filter", supabaseMaxRows, value))
		}
		limit = int(value)
	}
	order := strings.TrimSpace(textValue(parameters["orderBy"], ""))
	if order != "" {
		for _, pair := range filter {
			if pair.key == "order" {
				return nil, call.fail(errors.New("the filter string sets order and so does Order by; keep one"))
			}
		}
	}
	rows := []map[string]any{}
	// largest is the most rows one answer held, which is the project's
	// max-rows setting once a page comes back short.
	largest := 0
	for page := 0; ; page++ {
		size := min(supabasePageSize, limit-len(rows))
		if returnAll {
			// One more than the bound, so a table of exactly the bound is
			// read whole and a larger one is known to be larger.
			size = min(supabasePageSize, supabaseMaxRows+1-len(rows))
		}
		if page == supabaseMaxPages {
			// One request past the bound, for one row: the closing empty page
			// of a read the bound's requests just finished, or proof that
			// the project's page size leaves more than they can reach.
			size = 1
		}
		query := append([]supabasePair{}, filter...)
		query = append(query, supabasePair{"limit", strconv.Itoa(size)})
		if len(rows) > 0 {
			query = append(query, supabasePair{"offset", strconv.Itoa(len(rows))})
		}
		if order != "" {
			query = append(query, supabasePair{"order", order})
		}
		answer, err := call.send(http.MethodGet, query, nil)
		if err != nil {
			return nil, err
		}
		if len(answer) == 0 {
			return rows, nil
		}
		if len(answer) > size {
			answer = answer[:size]
		}
		if page == supabaseMaxPages && !(returnAll && len(rows) >= supabaseMaxRows) {
			return nil, call.fail(fmt.Errorf("stopped after %d requests with %d rows read: the project returns at most %d rows per request, "+
				"too few to read this in %d requests; raise its max-rows setting or use Limit, or narrow the read with a filter",
				supabaseMaxPages, len(rows), largest, supabaseMaxPages))
		}
		largest = max(largest, len(answer))
		rows = append(rows, answer...)
		if returnAll && len(rows) > supabaseMaxRows {
			return nil, call.fail(fmt.Errorf("the table holds more than %d rows matching the filter, more than one read returns; narrow it with a filter, or turn Return all off and set a limit", supabaseMaxRows))
		}
		if !returnAll && len(rows) >= limit {
			return rows, nil
		}
	}
}

// supabaseKeyVerdict is what an answer says of the key it was asked with.
type supabaseKeyVerdict int

const (
	// supabaseKeyTaken is any answer but a 401, and none at all.
	supabaseKeyTaken supabaseKeyVerdict = iota
	// supabaseKeyRefused is a 401 of the gateway in front of the project, which
	// turned the key away before anything ran.
	supabaseKeyRefused
	// supabaseKeyDoubted is any other 401. A function in the database can set
	// that status on a write PostgREST has committed (response.status).
	supabaseKeyDoubted
)

// send makes one request for the table and reads the rows it answers with.
// Under OAuth2 a 401 may only mean that the project's key was replaced since it
// was read, so it is read again and the request sent once more. A write is sent
// again only when the gateway refused the key; after any other 401 it may have
// been made, so the new key is for the next request.
func (call *supabaseCall) send(method string, query []supabasePair, body map[string]any) ([]map[string]any, error) {
	rows, verdict, err := call.sendOnce(method, query, body)
	if verdict == supabaseKeyTaken || call.project == nil {
		return rows, err
	}
	renewed, renewErr := call.renewKey()
	if verdict == supabaseKeyDoubted && method != http.MethodGet {
		return nil, err
	}
	if renewErr != nil {
		return nil, renewErr
	}
	if renewed {
		rows, _, err = call.sendOnce(method, query, body)
	}
	return rows, err
}

// supabaseVerdict judges the key by an answer. The gateway's refusal is a JSON
// object whose message names the API key, with at most a hint beside it.
// PostgREST's errors always carry a code and details, and its other answers are
// a list of rows with headers of their own. What is neither is doubted.
func supabaseVerdict(status int, header http.Header, contents []byte) supabaseKeyVerdict {
	if status != http.StatusUnauthorized {
		return supabaseKeyTaken
	}
	for _, name := range []string{"Content-Range", "Content-Profile", "Preference-Applied"} {
		if header.Get(name) != "" {
			return supabaseKeyDoubted
		}
	}
	var answer map[string]any
	if json.Unmarshal(contents, &answer) != nil {
		return supabaseKeyDoubted
	}
	for name := range answer {
		if name != "message" && name != "hint" {
			return supabaseKeyDoubted
		}
	}
	message, _ := answer["message"].(string)
	if !strings.Contains(strings.ToLower(message), "api key") {
		return supabaseKeyDoubted
	}
	return supabaseKeyRefused
}

// sendOnce is one attempt of send.
func (call *supabaseCall) sendOnce(method string, query []supabasePair, body map[string]any) ([]map[string]any, supabaseKeyVerdict, error) {
	target := *call.base
	target.Path = call.base.Path + "/" + call.table
	target.RawPath = call.base.EscapedPath() + "/" + url.PathEscape(call.table)
	target.RawQuery = supabaseEncode(query)
	if err := call.executor.policy.CheckURL(&target); err != nil {
		return nil, supabaseKeyTaken, call.fail(call.scrub(safehttp.RedactError(err)))
	}
	var payload io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			return nil, supabaseKeyTaken, call.fail(fmt.Errorf("the row does not encode as JSON: %w", err))
		}
		payload = bytes.NewReader(encoded)
	}
	request, err := http.NewRequestWithContext(call.ctx, method, target.String(), payload)
	if err != nil {
		return nil, supabaseKeyTaken, call.fail(errors.New("the request could not be built"))
	}
	request.Header.Set("Accept", "application/json")
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	if method != http.MethodGet {
		// The rows written or deleted come back, so the node outputs them.
		request.Header.Set("Prefer", "return=representation")
	}
	if call.schema != "" {
		profile := "Accept-Profile"
		if method != http.MethodGet {
			profile = "Content-Profile"
		}
		request.Header.Set(profile, call.schema)
	}
	// Scope first: the key is placed only on a request whose host the
	// credential allows.
	if err := call.credential.ScopeRequest(request); err != nil {
		return nil, supabaseKeyTaken, call.fail(err)
	}
	// The trimmed key, as the bearer token and the scrubbing use: a key
	// pasted with a newline would otherwise be an invalid apikey header.
	fields := make(map[string]string, len(call.credential.Fields))
	for name, value := range call.credential.Fields {
		fields[name] = value
	}
	fields["serviceRole"] = call.key
	// Apply sends the key as apikey and, for a legacy service_role or anon
	// key (a JWT), also as the bearer token; a secret key goes in apikey alone.
	if err := credentials.Apply(request, call.credential.Type, fields); err != nil {
		return nil, supabaseKeyTaken, call.fail(err)
	}
	response, err := awaiting.Do(call.executor.client, request)
	if err != nil {
		hint := ""
		if call.project != nil {
			// A project paused since its key was read has no address left.
			hint = "; check in the Supabase dashboard that the project is not paused"
		}
		return nil, supabaseKeyTaken, call.fail(fmt.Errorf("Supabase could not be reached: %w%s", call.scrub(safehttp.RedactError(err)), hint))
	}
	contents, truncated, err := call.executor.policy.ReadResponse(response)
	_ = response.Body.Close()
	verdict := supabaseVerdict(response.StatusCode, response.Header, contents)
	if err != nil {
		return nil, verdict, call.fail(fmt.Errorf("read Supabase's answer: %w", call.scrub(err)))
	}
	if response.StatusCode >= 300 && response.StatusCode < 400 {
		shown := "an address that could not be read"
		if location, err := request.URL.Parse(strings.TrimSpace(response.Header.Get("Location"))); err == nil && location.Host != "" {
			shown = (&url.URL{Scheme: location.Scheme, Host: location.Host}).String()
		}
		return nil, verdict, call.fail(fmt.Errorf("Supabase answered %d, a redirect to %s, which was not followed: the key only goes to the project's own host. "+
			"%s", response.StatusCode, shown, call.redirectAdvice()))
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return nil, verdict, call.refusal(response.StatusCode, contents, verdict == supabaseKeyDoubted && method != http.MethodGet)
	}
	if truncated {
		return nil, verdict, call.fail(errors.New("Supabase's answer exceeds the configured response size limit; narrow the read with a filter or a smaller limit"))
	}
	rows, err := supabaseAnswerRows(contents)
	if err != nil {
		return nil, verdict, call.fail(err)
	}
	return rows, verdict, nil
}

// scrub takes the key and every secret of the run out of an error's text.
func (call *supabaseCall) scrub(err error) error {
	return errors.New(call.withoutKey(err.Error()))
}

// withoutKey takes the key out of a text, in the forms a request may write it,
// and every secret of the run.
func (call *supabaseCall) withoutKey(text string) string {
	text = credentials.ScrubText(call.request.Scrub(text),
		credentials.SecretValues(SupabaseCredentialType, map[string]string{"serviceRole": call.key}))
	return withoutKey(text, call.key)
}

// refusal describes an answer PostgREST refused, by its status and its own
// explanation: message, details and hint, with its error code. maybeMade marks
// a write that was refused in a way a write that was made can be answered.
func (call *supabaseCall) refusal(status int, contents []byte, maybeMade bool) error {
	var answer struct {
		Code    any    `json:"code"`
		Message string `json:"message"`
		Details any    `json:"details"`
		Hint    any    `json:"hint"`
	}
	parts := []string{}
	code := ""
	if json.Unmarshal(bytes.TrimSpace(contents), &answer) == nil {
		code = strings.TrimSpace(supabaseFilterText(answer.Code))
		for _, part := range []any{answer.Message, answer.Details, answer.Hint} {
			if text := strings.TrimSpace(supabaseFilterText(part)); text != "" {
				parts = append(parts, text)
			}
		}
	} else if text := strings.TrimSpace(string(contents)); text != "" {
		parts = append(parts, text)
	}
	// Scrubbed before the cut, so a cut through the key cannot leave a piece
	// that no longer matches it.
	detail := strings.TrimSpace(call.withoutKey(strings.Join(parts, "; ")))
	if len(detail) > supabaseMaxDetail {
		detail = truncateUTF8(detail, supabaseMaxDetail) + "…"
	}
	said := ""
	if detail != "" {
		said = " Supabase said: " + detail
	}
	where := ""
	if call.schema != "" {
		where = fmt.Sprintf(" in schema %q", call.schema)
	}
	switch {
	case code == "PGRST205" || code == "42P01" || (status == http.StatusNotFound && code == ""):
		advice := "check the name, capitals included"
		if call.schema == "" {
			advice += "; a table outside the public schema needs Use custom schema"
		}
		return fmt.Errorf("node %q: table %q was not found%s (%s).%s", call.ir.Name, call.table, where, advice, said)
	case code == "PGRST106" && call.schema != "":
		return fmt.Errorf("node %q: schema %q is not one the project's API exposes; add it to the exposed schemas in the project's API settings.%s", call.ir.Name, call.schema, said)
	case maybeMade && call.project != nil:
		return call.fail(fmt.Errorf("Supabase answered 401, and not in the way it refuses a key, so the request was not sent again: look in the table whether it was made. "+
			"A function or trigger of the project may set this status.%s", said))
	case status == http.StatusUnauthorized && call.project != nil:
		return call.fail(fmt.Errorf("Supabase answered 401: the project's key was refused, also after it was read again; check the keys under API Keys in the settings of project %s.%s", call.project.ref, said))
	case status == http.StatusUnauthorized:
		return call.fail(fmt.Errorf("Supabase answered 401: the key was refused; check the key in the Supabase credential.%s", said))
	case status == supabaseStatusPaused:
		return call.fail(fmt.Errorf("Supabase answered %d: the project is paused; restore it in the Supabase dashboard.%s", status, said))
	case status == http.StatusForbidden || code == "42501":
		return call.fail(fmt.Errorf("Supabase answered %d: permission denied; the key's role may not touch this table, or row level security refused it. "+
			"A service role or secret key bypasses row level security.%s", status, said))
	}
	shown := strconv.Itoa(status)
	if code != "" {
		shown += " (" + code + ")"
	}
	if detail == "" {
		return call.fail(fmt.Errorf("Supabase answered %s", shown))
	}
	return call.fail(fmt.Errorf("Supabase answered %s: %s", shown, detail))
}

// --- Building the request ----------------------------------------------------

// supabaseRecord is the row a Create or Update sends: the item's fields, less
// the ignored ones, or the columns written out below.
func supabaseRecord(parameters map[string]any, item workflow.Item, update bool) (map[string]any, error) {
	record := map[string]any{}
	dataToSend := strings.TrimSpace(textValue(parameters["dataToSend"], SupabaseDefineBelow))
	switch dataToSend {
	case SupabaseAutoMap:
		ignored := map[string]bool{}
		for _, name := range strings.Split(textValue(parameters["inputsToIgnore"], ""), ",") {
			if name = strings.TrimSpace(name); name != "" {
				ignored[name] = true
			}
		}
		for key, value := range item.JSON {
			if !ignored[key] {
				record[key] = value
			}
		}
	case SupabaseDefineBelow:
		rows, listed := supabaseCollectionRows(parameters["fieldsUi"], "fieldValues")
		if !listed {
			return nil, errors.New("fieldsUi is not a list of columns and values")
		}
		for index, row := range rows {
			column := strings.TrimSpace(textValue(row["fieldId"], ""))
			if column == "" {
				return nil, fmt.Errorf("field %d of Fields to send names no column", index+1)
			}
			record[column] = row["fieldValue"]
		}
	default:
		return nil, fmt.Errorf("dataToSend %q is not supported: use autoMapInputData or defineBelow", dataToSend)
	}
	if update && len(record) == 0 {
		if dataToSend == SupabaseAutoMap {
			return nil, errors.New("the item has no fields to write once the ignored ones are left out, so there is nothing to update")
		}
		return nil, errors.New("Fields to send is empty, so there is nothing to update")
	}
	return record, nil
}

// supabaseManualFilter builds a filter from the node's conditions: one logic
// tree, and=(...) or or=(...), whose every condition is column.operator.value.
// equalsOnly is Get's rule. A filter with no conditions is nil.
func supabaseManualFilter(raw any, matchAll, equalsOnly bool) ([]supabasePair, error) {
	rows, listed := supabaseCollectionRows(raw, "conditions")
	if !listed {
		return nil, errors.New("filters is not a list of conditions")
	}
	if len(rows) == 0 {
		return nil, nil
	}
	conditions := make([]string, 0, len(rows))
	for index, row := range rows {
		column := strings.TrimSpace(textValue(row["keyName"], ""))
		if column == "" {
			return nil, fmt.Errorf("condition %d names no column", index+1)
		}
		condition := strings.TrimSpace(textValue(row["condition"], ""))
		value := supabaseFilterText(row["keyValue"])
		var operator string
		switch {
		case equalsOnly:
			if condition != "" && condition != "eq" {
				return nil, fmt.Errorf("condition %d is %q, and Get matches each column with equals (eq) only", index+1, condition)
			}
			operator = "eq"
		default:
			if err := supabaseCheckCondition(index, condition, row, true); err != nil {
				return nil, errors.New(strings.TrimPrefix(err.Error(), "filters: "))
			}
			operator = supabaseConditions[condition]
			if condition == "fullText" {
				operator = strings.TrimSpace(textValue(row["searchFunction"], ""))
			}
		}
		if operator == "is" {
			// is takes a keyword, never a quoted text.
			keyword := strings.ToLower(strings.TrimSpace(value))
			if keyword == "" {
				keyword = "null"
			}
			if !supabaseIsValues[keyword] {
				return nil, fmt.Errorf("condition %d compares with is, which takes null, not_null, true, false or unknown, not %q", index+1, value)
			}
			conditions = append(conditions, supabaseQuote(column)+".is."+keyword)
			continue
		}
		conditions = append(conditions, supabaseQuote(column)+"."+operator+"."+supabaseQuote(value))
	}
	tree := "or"
	if matchAll {
		tree = "and"
	}
	return []supabasePair{{tree, "(" + strings.Join(conditions, ",") + ")"}}, nil
}

// supabaseQuote double-quotes a column or value that PostgREST would
// otherwise read as structure, escaping its quotes and backslashes. An empty
// value and one with space at an end are quoted too, so they arrive as
// written.
func supabaseQuote(text string) string {
	if text != "" && !strings.ContainsAny(text, supabaseQuoted) && strings.TrimSpace(text) == text {
		return text
	}
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(text) + `"`
}

// supabaseFilterText is a value as a filter writes it: text as it is, a
// number without exponent, a boolean as true or false, null as empty, and
// anything else as its JSON.
func supabaseFilterText(value any) string {
	switch typed := value.(type) {
	case nil:
		return ""
	case json.Number:
		return typed.String()
	}
	return textValue(value, "")
}

// supabaseStringFilter reads a filter written as query parameters. $1, $2
// and so on stand for the parameters' values, which are put in as values:
// one inside a logic tree's parentheses or a list is the whole value and
// quoted where it needs to be, one inside a quoted value is escaped, so a
// value cannot add a condition or a filter.
// paged refuses limit and offset, which Get Many sets itself.
func supabaseStringFilter(text string, rawParameters any, paged bool) ([]supabasePair, error) {
	rows, listed := supabaseCollectionRows(rawParameters, "values")
	if !listed {
		return nil, errors.New("filterStringParameters is not a list of values")
	}
	values := make([]string, 0, len(rows))
	for _, row := range rows {
		values = append(values, supabaseFilterText(row["value"]))
	}
	text = strings.TrimPrefix(strings.TrimSpace(text), "?")
	pairs := []supabasePair{}
	for _, part := range strings.Split(text, "&") {
		if strings.TrimSpace(part) == "" {
			continue
		}
		key, value, found := strings.Cut(part, "=")
		key = strings.TrimSpace(key)
		if !found || key == "" {
			return nil, fmt.Errorf("the filter string's part %q is not a column=operator.value filter", part)
		}
		if paged && (key == "limit" || key == "offset") {
			return nil, fmt.Errorf("the filter string sets %s, which Get many sets itself from Return all and Limit", key)
		}
		if len(values) > 0 {
			substituted, err := supabaseSubstitute(value, values)
			if err != nil {
				return nil, err
			}
			value = substituted
		}
		pairs = append(pairs, supabasePair{key, value})
	}
	return pairs, nil
}

// supabaseOperators are the operators PostgREST reads in a filter.
const supabaseOperators = `eq|neq|gt|gte|lt|lte|like|ilike|match|imatch|in|is|isdistinct|fts|plfts|phfts|wfts|cs|cd|ov|sl|sr|nxr|nxl|adj`

var (
	// supabaseTopValue is what a top-level filter's value starts with before
	// a parameter may follow: [not.]operator, an optional modifier such as
	// (any) or a full-text language, and the dot.
	supabaseTopValue = regexp.MustCompile(`^(not\.)?(` + supabaseOperators + `)(\([^()]*\))?\.`)
	// supabaseTreeValue is the same inside a logic tree, after the
	// condition's column, bare or double-quoted.
	supabaseTreeValue = regexp.MustCompile(`^("(\\.|[^"\\])*"|[^.,()"]+)\.(not\.)?(` + supabaseOperators + `)(\([^()]*\))?\.`)
	// supabaseTreeWholeValue is supabaseTreeValue ending where the value
	// starts, so a parameter after it is the value's first character.
	supabaseTreeWholeValue = regexp.MustCompile(`^("(\\.|[^"\\])*"|[^.,()"]+)\.(not\.)?(` + supabaseOperators + `)(\([^()]*\))?\.$`)
	// supabaseListOpener is what comes before the parenthesis of an in list.
	supabaseListOpener = regexp.MustCompile(`(^|\.)in\.$`)
)

// supabaseSubstitute puts the parameters in for $1, $2 and so on in one
// filter's value. A parameter is only ever a value: at the top level it must
// follow the value's [not.]operator., inside a logic tree a condition's
// column.[not.]operator., or sit in an in list or an array's braces, and
// anywhere else it is refused, so it cannot choose an operator, a column or
// a condition. Inside parentheses or braces it must also be the whole value,
// unless the whole value is in double quotes (supabaseWholeValue). Inside
// quotes it is escaped; inside parentheses or braces it is quoted when it
// holds a reserved character or a space or is empty; at the top level it
// goes in as written, since PostgREST reads everything after a top-level
// operator as the value, quotes included.
func supabaseSubstitute(value string, values []string) (string, error) {
	type frame struct {
		// list is an in list's parentheses or an array's braces, whose
		// elements are values.
		list bool
		// term is where the current condition or element starts.
		term int
	}
	var (
		out        strings.Builder
		stack      []frame
		quoted     bool
		quoteStart int
	)
	term := func() int {
		if len(stack) == 0 {
			return 0
		}
		return stack[len(stack)-1].term
	}
	for index := 0; index < len(value); index++ {
		char := value[index]
		switch {
		case quoted && char == '\\' && index+1 < len(value):
			out.WriteByte(char)
			index++
			out.WriteByte(value[index])
			continue
		case char == '"':
			if !quoted {
				quoteStart = index
			}
			quoted = !quoted
		case !quoted && char == '(':
			stack = append(stack, frame{list: supabaseListOpener.MatchString(value[term():index]), term: index + 1})
		case !quoted && char == '{':
			stack = append(stack, frame{list: true, term: index + 1})
		case !quoted && (char == ')' || char == '}') && len(stack) > 0:
			stack = stack[:len(stack)-1]
		case !quoted && char == ',' && len(stack) > 0:
			stack[len(stack)-1].term = index + 1
		case char == '$':
			end := index + 1
			for end < len(value) && value[end] >= '0' && value[end] <= '9' {
				end++
			}
			if end == index+1 {
				break
			}
			position, err := strconv.Atoi(value[index+1 : end])
			if err != nil || position < 1 || position > len(values) {
				return "", fmt.Errorf("the filter string uses %s, but %d parameter(s) are given", value[index:end], len(values))
			}
			before := value[term():index]
			if quoted {
				before = value[term():quoteStart]
			}
			var allowed bool
			switch {
			case len(stack) == 0:
				allowed = supabaseTopValue.MatchString(before)
			case stack[len(stack)-1].list:
				allowed = true
			default:
				allowed = supabaseTreeValue.MatchString(before)
			}
			if !allowed {
				return "", fmt.Errorf("the filter string puts %s where only a value may go, so a parameter could choose the operator or the filter: "+
					"put it after an operator, as in name=eq.%s, or=(name.eq.%s) or id=in.(%s)", value[index:end], value[index:end], value[index:end], value[index:end])
			}
			if len(stack) > 0 {
				if err := supabaseWholeValue(value, index, end, before, quoted, stack[len(stack)-1].list); err != nil {
					return "", err
				}
			}
			parameter := values[position-1]
			switch {
			case quoted:
				parameter = strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(parameter)
			case len(stack) > 0:
				parameter = supabaseQuoteValue(parameter)
			}
			out.WriteString(parameter)
			index = end - 1
			continue
		}
		out.WriteByte(char)
	}
	return out.String(), nil
}

// supabaseWholeValue checks that a parameter inside parentheses or braces
// is a whole value. PostgREST splits a logic tree's or a list's value at a
// comma or a closing parenthesis unless the whole value is in double quotes,
// so a parameter quoted on its own next to other text (name.ilike.*$1*, or
// in.(a$1)) would let a value holding a comma add a condition. Unquoted, the
// parameter must be the value: the text before it ends at the operator's dot
// or the list's opening or comma, and a comma or closing bracket, or the
// end, follows it. Quoted, the quotes must hold the whole value: they open
// where the value starts and close before a comma, a closing bracket or the
// end, and inside them the parameter is escaped.
func supabaseWholeValue(value string, index, end int, before string, quoted, list bool) error {
	name := value[index:end]
	closes := func(at int) bool { return at >= len(value) || strings.IndexByte(",)}", value[at]) >= 0 }
	whole := closes(end)
	switch {
	case quoted:
		closing := supabaseClosingQuote(value, end)
		whole = closing >= 0 && closes(closing+1)
		if list {
			whole = whole && before == ""
		} else {
			whole = whole && supabaseTreeWholeValue.MatchString(before)
		}
	case list:
		whole = whole && before == ""
	default:
		whole = whole && supabaseTreeWholeValue.MatchString(before)
	}
	if whole {
		return nil
	}
	return fmt.Errorf("the filter string puts %s inside parentheses or braces next to other text in the same value, where PostgREST would "+
		"split a parameter holding a comma or a parenthesis into another condition: make %s the whole value, as in or=(name.eq.%s) or "+
		"id=in.(%s), or put the whole value in double quotes, as in or=(name.ilike.\"*%s*\"), where the parameter is escaped", name, name, name, name, name)
}

// supabaseClosingQuote is the index of the double quote that closes the
// quoted text from, skipping backslash escapes, or -1 when none does.
func supabaseClosingQuote(value string, from int) int {
	for index := from; index < len(value); index++ {
		switch value[index] {
		case '\\':
			index++
		case '"':
			return index
		}
	}
	return -1
}

// supabaseQuoteValue quotes a parameter put in inside parentheses or braces
// whenever it holds a reserved character or any space, or is empty.
func supabaseQuoteValue(text string) string {
	if strings.IndexFunc(text, unicode.IsSpace) >= 0 {
		return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(text) + `"`
	}
	return supabaseQuote(text)
}

// supabaseEncode writes a query with every key and value percent-encoded,
// a space as %20.
func supabaseEncode(query []supabasePair) string {
	parts := make([]string, 0, len(query))
	for _, pair := range query {
		parts = append(parts, supabaseEscape(pair.key)+"="+supabaseEscape(pair.value))
	}
	return strings.Join(parts, "&")
}

func supabaseEscape(text string) string {
	return strings.ReplaceAll(url.QueryEscape(text), "+", "%20")
}

// --- Reading the answer ------------------------------------------------------

// supabaseAnswerRows reads PostgREST's answer: a list of rows, or one row. An
// empty answer is no rows. An integer keeps every digit: one past a
// float64's exact range (a bigint id) comes out as text.
func supabaseAnswerRows(contents []byte) ([]map[string]any, error) {
	trimmed := bytes.TrimSpace(contents)
	if len(trimmed) == 0 {
		return nil, nil
	}
	decoder := json.NewDecoder(bytes.NewReader(trimmed))
	decoder.UseNumber()
	var decoded any
	if err := decoder.Decode(&decoded); err != nil || decoder.More() {
		return nil, errors.New("Supabase answered with something other than JSON rows")
	}
	var list []any
	switch typed := decoded.(type) {
	case []any:
		list = typed
	case map[string]any:
		list = []any{typed}
	default:
		return nil, errors.New("Supabase answered with something other than a list of rows")
	}
	rows := make([]map[string]any, 0, len(list))
	for _, entry := range list {
		row, isRow := entry.(map[string]any)
		if !isRow {
			return nil, errors.New("Supabase answered with a list holding something other than rows")
		}
		rows = append(rows, supabaseExactNumbers(row).(map[string]any))
	}
	return rows, nil
}

// supabaseMaxExact is the largest integer a float64 holds exactly.
const supabaseMaxExact = 1 << 53

// supabaseExactNumbers turns each number into a float64, except an integer
// a float64 cannot hold exactly, which stays as its text.
func supabaseExactNumbers(value any) any {
	switch typed := value.(type) {
	case json.Number:
		text := typed.String()
		if integer, err := strconv.ParseInt(text, 10, 64); err == nil {
			if integer > supabaseMaxExact || integer < -supabaseMaxExact {
				return text
			}
			return float64(integer)
		}
		if !strings.ContainsAny(text, ".eE") {
			// An integer past int64: a numeric column's value.
			return text
		}
		// A decimal is a number only when a float64 writes back the same
		// value: one whose digits it would round (a numeric column's
		// 123.4500000000000000001) or flush to zero stays as its text.
		if number, err := typed.Float64(); err == nil && !math.IsInf(number, 0) &&
			supabaseSameDecimal(text, strconv.FormatFloat(number, 'e', -1, 64)) {
			return number
		}
		return text
	case map[string]any:
		for key, inner := range typed {
			typed[key] = supabaseExactNumbers(inner)
		}
		return typed
	case []any:
		for index, inner := range typed {
			typed[index] = supabaseExactNumbers(inner)
		}
		return typed
	}
	return value
}

// supabaseSameDecimal reports whether two decimal numbers in JSON's notation
// are the same value, digit for digit, without arithmetic on them.
func supabaseSameDecimal(left, right string) bool {
	leftNegative, leftDigits, leftExponent, leftOK := supabaseDecimal(left)
	rightNegative, rightDigits, rightExponent, rightOK := supabaseDecimal(right)
	if !leftOK || !rightOK {
		return false
	}
	if leftDigits == "" || rightDigits == "" {
		// Zero, whatever its sign.
		return leftDigits == rightDigits
	}
	return leftNegative == rightNegative && leftDigits == rightDigits && leftExponent == rightExponent
}

// supabaseDecimal reads a decimal as its sign, its significant digits (no
// leading or trailing zeros, "" for zero) and the power of ten of the last.
func supabaseDecimal(text string) (negative bool, digits string, exponent int, ok bool) {
	text, negative = strings.CutPrefix(text, "-")
	mantissa, power, hasPower := strings.Cut(strings.ToLower(text), "e")
	if hasPower {
		var err error
		if exponent, err = strconv.Atoi(power); err != nil {
			return false, "", 0, false
		}
	}
	whole, fraction, _ := strings.Cut(mantissa, ".")
	digits = strings.TrimLeft(whole+fraction, "0")
	exponent -= len(fraction)
	trimmed := strings.TrimRight(digits, "0")
	exponent += len(digits) - len(trimmed)
	return negative, trimmed, exponent, true
}

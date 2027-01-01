package n8n

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/expression"
	"github.com/kilaslab/kilas-flow/internal/property"
	"github.com/kilaslab/kilas-flow/internal/sqlguard"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// n8n's database nodes have named the columns of a write in three ways. The
// PostgreSQL node from 2.2 has a column mapper, which is this server's own
// shape. Before it, and in every version 2 of the MySQL node, there are a
// dataMode, a valuesToSend list and one column to match on. Version 1 of both
// has a comma-separated list of columns read from the item by name.

// sqlImportVersion lands a version 1 database node on this server's version 2.
//
// The numbers agree and the nodes do not: version 1 here runs written SQL
// (query, execute, transaction) and has none of the operations n8n's version 1
// has, so a node kept at 1 arrived with an operation its node refuses.
func sqlImportVersion(node Node) workflow.TypeVersion {
	if node.TypeVersion > 0 && node.TypeVersion < 2 {
		return workflow.V(2)
	}
	return workflow.TypeVersion{}
}

// sqlWritesColumns reports an operation that maps columns.
func sqlWritesColumns(operation string) bool {
	return operation == nodes.PostgresOperationInsert || operation == nodes.PostgresOperationUpdate || operation == nodes.PostgresOperationUpsert
}

// sqlColumnsToKilas reads the columns of a write in whichever way the node's
// version spells them, as a column mapping. nil is a node that names none.
func sqlColumnsToKilas(node Node, operation string) (any, []Unsupported) {
	if stored, isMapper := node.Parameters["columns"].(map[string]any); isMapper {
		// The stored shape is this node's, schema copy included, and only the
		// values are expressions.
		mapper, _ := sheetsMapper(stored, fromN8NTree).(map[string]any)
		if !sqlWritesColumns(operation) {
			return mapper, nil
		}
		mapped, issues := sqlMapperWithSchema(mapper)
		if strings.HasSuffix(node.Type, "Tool") {
			// A tool may not map its columns by name at all, and
			// postgresToolToKilas says so.
			issues = nil
		}
		return mapped, issues
	}
	if !sqlWritesColumns(operation) {
		return nil, nil
	}
	if node.TypeVersion > 0 && node.TypeVersion < 2 {
		return sqlListedColumns(node, operation)
	}
	if strings.Contains(strings.ToLower(node.Type), "postgres") && node.TypeVersion >= 2.2 {
		// The mapper is there from this version, and this node left it unset:
		// it names no column in n8n either.
		return nil, nil
	}
	return sqlSentColumns(node, operation)
}

// sqlMapperWithSchema completes the mapper's copy of the table's columns.
//
// A write here sends only columns that copy lists. n8n reads the table when it
// runs, so its copy may be empty or older than the values beside it, and a
// column missing from it was left out of the write.
func sqlMapperWithSchema(mapper map[string]any) (any, []Unsupported) {
	mode := defaultString(stringParameter(mapper, "mappingMode"), property.MappingManual)
	mapper["mappingMode"] = mode
	schema, _ := mapper["schema"].([]any)
	if mode != property.MappingManual {
		if len(schema) == 0 {
			return mapper, []Unsupported{sqlAutoMapIssue("columns")}
		}
		return mapper, nil
	}
	listed := make(map[string]bool, len(schema))
	for _, entry := range schema {
		field, _ := entry.(map[string]any)
		listed[stringParameter(field, "id")] = true
	}
	values, _ := mapper["value"].(map[string]any)
	names := sortedKeys(values)
	matching, _ := mapper["matchingColumns"].([]any)
	for _, entry := range matching {
		names = append(names, textOf(entry))
	}
	for _, name := range names {
		if name != "" && !listed[name] {
			listed[name] = true
			schema = append(schema, sqlSchemaField(name))
			mapper["schema"] = schema
		}
	}
	return mapper, nil
}

func sqlSchemaField(name string) map[string]any {
	return map[string]any{"id": name, "displayName": name, "canBeUsedToMatch": true}
}

// sqlAutoMapIssue is about a write that maps the item's fields to the table's
// columns by name, from a node that carries no list of those columns.
func sqlAutoMapIssue(field string) Unsupported {
	return Unsupported{
		Severity: SeverityBlocking, Field: field,
		Reason: "this node writes each of the item's fields to the column of the same name and carries no list of the table's " +
			"columns, which n8n reads when it runs. This server keeps that list in the node: attach the credential, open " +
			"Columns and load them, before activating",
	}
}

// sqlSentColumns reads dataMode, valuesToSend and the one column to match on.
func sqlSentColumns(node Node, operation string) (any, []Unsupported) {
	matching := make([]any, 0, 1)
	match := ""
	if operation != nodes.PostgresOperationInsert {
		raw := any(locatorName(node.Parameters["columnToMatchOn"]))
		name, fixed := constantOrMarker(raw).(string)
		if !fixed || strings.TrimSpace(name) == "" {
			return nil, []Unsupported{{
				Severity: SeverityBlocking, Field: "columnToMatchOn",
				Reason: fmt.Sprintf("the column that picks the rows to write is %s, and a matching column here is a fixed name; "+
					"choose it under Columns before activating", shownText(textOf(raw))),
			}}
		}
		match = strings.TrimSpace(name)
		matching = append(matching, match)
	}
	// Mapping by name is n8n's default, and an export leaves a default out.
	switch mode := defaultString(stringParameter(node.Parameters, "dataMode"), property.MappingAuto); mode {
	case property.MappingAuto:
		return map[string]any{
			"mappingMode": property.MappingAuto, "value": nil, "matchingColumns": matching, "schema": []any{},
		}, []Unsupported{sqlAutoMapIssue("dataMode")}
	case property.MappingManual:
	default:
		return nil, []Unsupported{{
			Severity: SeverityBlocking, Field: "dataMode",
			Reason: fmt.Sprintf("the data mode %s is not one this server knows, so no column was mapped; map them under Columns "+
				"before activating", shownText(mode)),
		}}
	}
	values, issues := map[string]any{}, []Unsupported(nil)
	order := make([]string, 0, 8)
	if match != "" {
		order = append(order, match)
		values[match] = fromN8NValue(node.Parameters["valueToMatchOn"])
	}
	sent, _ := node.Parameters["valuesToSend"].(map[string]any)
	rows, _ := sent["values"].([]any)
	for index, entry := range rows {
		row, _ := entry.(map[string]any)
		name, fixed := constantOrMarker(locatorName(row["column"])).(string)
		if !fixed {
			issues = append(issues, sqlComputedColumnIssue(fmt.Sprintf("valuesToSend.values[%d].column", index), locatorName(row["column"])))
			continue
		}
		if name = strings.TrimSpace(name); name == "" {
			continue
		}
		if _, present := values[name]; !present {
			order = append(order, name)
		}
		values[name] = fromN8NValue(row["value"])
	}
	return sqlManualMapping(order, values, matching), issues
}

// sqlListedColumns reads version 1's comma-separated columns, each written
// from the item's field of the same name, with the update keys to match on.
func sqlListedColumns(node Node, operation string) (any, []Unsupported) {
	var issues []Unsupported
	read := func(key, fallback string) ([]string, bool) {
		text, fixed := constantOrMarker(defaultString(stringParameter(node.Parameters, key), fallback)).(string)
		if !fixed {
			issues = append(issues, sqlComputedColumnIssue(key, stringParameter(node.Parameters, key)))
			return nil, false
		}
		names := splitList(text)
		for index, name := range names {
			// PostgreSQL's list may give a column a type to cast to.
			if bare, cast, hasCast := strings.Cut(name, ":"); hasCast && strings.Contains(strings.ToLower(node.Type), "postgres") {
				names[index] = strings.TrimSpace(bare)
				issues = append(issues, Unsupported{
					Severity: SeverityLossy, Field: key,
					Reason: fmt.Sprintf("the column %q was cast to %q; here PostgreSQL converts the value to the column's own type",
						names[index], cast),
				})
			}
		}
		return names, true
	}
	columns, readable := read("columns", "")
	matching := []any{}
	if operation != nodes.PostgresOperationInsert {
		// n8n's own default, which an export leaves out.
		keys, keysReadable := read("updateKey", "id")
		readable = readable && keysReadable
		for _, key := range keys {
			matching = append(matching, key)
		}
		columns = append(keys, columns...)
	}
	if !readable {
		return nil, issues
	}
	if len(columns) == 0 {
		return nil, append(issues, Unsupported{
			Severity: SeverityBlocking, Field: "columns",
			Reason: "this node names no columns to write; map them under Columns before activating",
		})
	}
	values := map[string]any{}
	order := make([]string, 0, len(columns))
	for _, name := range columns {
		if _, present := values[name]; present {
			continue
		}
		order = append(order, name)
		values[name] = itemFieldExpression(name)
	}
	return sqlManualMapping(order, values, matching), issues
}

// itemFieldExpression reads the item's field of exactly this name.
func itemFieldExpression(name string) map[string]any {
	quoted, _ := json.Marshal(name)
	return expressionValue("{{ $json[" + string(quoted) + "] }}")
}

func sqlManualMapping(order []string, values map[string]any, matching []any) map[string]any {
	schema := make([]any, 0, len(order))
	for _, name := range order {
		schema = append(schema, sqlSchemaField(name))
	}
	return map[string]any{
		"mappingMode": property.MappingManual, "value": values, "matchingColumns": matching, "schema": schema,
	}
}

func sqlComputedColumnIssue(field, name string) Unsupported {
	return Unsupported{
		Severity: SeverityBlocking, Field: field,
		Reason: fmt.Sprintf("the column to write is the expression %s, and a column here is a fixed name, so it was not carried; "+
			"map it under Columns, or write the statement with Execute query, before activating", shownText(name)),
	}
}

// sqlVersionOneOptions puts version 1's extra settings where version 2 keeps
// them: PostgreSQL's additionalFields and returnFields, and MySQL's ignore.
func sqlVersionOneOptions(node Node, operation string, parameters map[string]any) (map[string]any, []Unsupported) {
	stored, _ := node.Parameters["options"].(map[string]any)
	if node.TypeVersion <= 0 || node.TypeVersion >= 2 {
		return stored, nil
	}
	var issues []Unsupported
	options := make(map[string]any, len(stored)+2)
	for key, value := range stored {
		if key == "ignore" {
			options[nodes.SQLOptionSkipOnConflict] = value
			continue
		}
		options[key] = value
	}
	additional, _ := node.Parameters["additionalFields"].(map[string]any)
	for key, value := range additional {
		// The rest are options here under the same names. One this server does
		// not have is dropped with the options, and named there.
		if key != "mode" && key != "queryParams" {
			options[key] = value
		}
	}
	switch mode := stringParameter(additional, "mode"); mode {
	case "", "multiple":
		// One batch, which is the default here as it was there.
	case nodes.BatchingIndependently, nodes.BatchingTransaction:
		options[nodes.SQLOptionQueryBatching] = mode
	default:
		issues = append(issues, Unsupported{
			Severity: SeverityBlocking, Field: "additionalFields.mode",
			Reason: fmt.Sprintf("the query mode %s is not one this server knows; choose Query batching before activating", shownText(mode)),
		})
	}
	if names, _ := additional["queryParams"].(string); operation == nodes.PostgresOperationExecuteQuery && strings.TrimSpace(names) != "" {
		// The names of the item's fields to bind as $1, $2 and so on.
		if fixed, isFixed := constantOrMarker(names).(string); isFixed {
			bound := make([]any, 0, 4)
			for _, name := range splitList(fixed) {
				bound = append(bound, itemFieldExpression(name))
			}
			parameters["queryParameters"] = bound
		} else {
			issues = append(issues, Unsupported{
				Severity: SeverityBlocking, Field: "additionalFields.queryParams",
				Reason: fmt.Sprintf("the fields to bind to the query are named by the expression %s; list their values in Query "+
					"Parameters before activating", shownText(names)),
			})
		}
	}
	if returned := stringParameter(node.Parameters, "returnFields"); sqlWritesColumns(operation) && returned != "" && returned != "*" {
		columns := make([]any, 0, 4)
		for _, name := range splitList(returned) {
			columns = append(columns, name)
		}
		options[nodes.SQLOptionOutputColumns] = columns
	}
	return options, issues
}

// sqlQueryText is the query as the node runs it. From version 2 n8n resolves
// the {{ }} in a query that has no expression marker too, which here would go to
// the database as they stand.
func sqlQueryText(node Node) any {
	query := constantOrMarker(node.Parameters["query"])
	text, fixed := query.(string)
	if !fixed || node.TypeVersion < 2 {
		return query
	}
	bodies, err := expression.Bodies(text)
	if err != nil || !slices.ContainsFunc(bodies, func(body string) bool { return strings.Contains(body, "$") }) {
		return query
	}
	return expressionValue(text)
}

// sqlQueryIssue is about SQL built by an expression, which the node refuses to
// activate with: said here, the report names it before anything is run.
func sqlQueryIssue(node Node, query any) []Unsupported {
	if text, fixed := query.(string); fixed {
		dialect := sqlguard.Postgres
		if strings.Contains(strings.ToLower(node.Type), "mysql") {
			dialect = sqlguard.MySQL
		}
		if err := sqlguard.Check(dialect, text); strings.TrimSpace(text) != "" && err != nil {
			return []Unsupported{{Severity: SeverityBlocking, Field: "query", Reason: "the node does not run this query: " + strings.TrimPrefix(err.Error(), sqlguard.ErrRefused.Error()+": ")}}
		}
		return nil
	}
	if !expression.IsExpression(query) || strings.HasSuffix(node.Type, "Tool") {
		// A tool that builds its SQL is named by postgresToolToKilas.
		return nil
	}
	return []Unsupported{{
		Severity: SeverityBlocking, Field: "query",
		Reason: "this query's text is built by an expression, so a value from an earlier node would become SQL, and the node " +
			"refuses to run it. Write the query with $1, $2 placeholders and put the values in Query parameters before activating",
	}}
}

// mysqlColumnsToN8N writes a column mapping as the MySQL node reads it: n8n's
// has no mapper at any version.
func mysqlColumnsToN8N(parameters map[string]any) []Lossy {
	mapper, isMapper := parameters["columns"].(map[string]any)
	if !isMapper {
		return nil
	}
	delete(parameters, "columns")
	operation := stringParameter(parameters, "operation")
	if !sqlWritesColumns(operation) {
		return nil
	}
	mode := defaultString(stringParameter(mapper, "mappingMode"), property.MappingManual)
	parameters["dataMode"] = mode
	var lossy []Lossy
	match := ""
	if matching, _ := mapper["matchingColumns"].([]any); operation != nodes.PostgresOperationInsert && len(matching) > 0 {
		match = textOf(matching[0])
		parameters["columnToMatchOn"] = match
		if len(matching) > 1 {
			lossy = append(lossy, Lossy{
				Severity: SeverityBlocking, Field: "columns.matchingColumns",
				Reason: fmt.Sprintf("this node matches rows on %d columns and n8n's MySQL node on one; it was written with %q alone, "+
					"which can write to more rows", len(matching), match),
			})
		}
	}
	if mode != property.MappingManual {
		return lossy
	}
	values, _ := mapper["value"].(map[string]any)
	rows := make([]any, 0, len(values))
	for _, name := range sortedKeys(values) {
		if name == match {
			parameters["valueToMatchOn"] = values[name]
			continue
		}
		rows = append(rows, map[string]any{"column": name, "value": values[name]})
	}
	parameters["valuesToSend"] = map[string]any{"values": rows}
	return lossy
}

// postgresMinimumVersion is 2.2 for a node that maps columns: the version the
// mapper it is written with arrived in.
func postgresMinimumVersion(node workflow.Node) float64 {
	if _, mapped := node.Parameters["columns"].(map[string]any); mapped {
		return 2.2
	}
	return 0
}

// writtenSQLExportMapping is the export of this server's version 1 database
// node, which runs SQL somebody wrote and has none of n8n's operations. It goes
// out at the version n8n's own node is written at, since n8n's version 1 cannot
// bind a list of values. A version 1 node with one of n8n's operations was
// imported before they were read, and goes back as it came.
func writtenSQLExportMapping(node workflow.Node, entry mapping) (mapping, bool) {
	if (node.Type != nodes.PostgresNodeType && node.Type != nodes.MySQLNodeType) || node.TypeVersion != workflow.V(1) {
		return mapping{}, false
	}
	switch stringParameter(node.Parameters, "operation") {
	case "", "query", "execute", "transaction":
		return mapping{
			n8nType: entry.n8nType, kilasType: entry.kilasType, kilasVersion: workflow.V(1),
			exportTypeVersion: entry.exportTypeVersion, toN8N: writtenSQLToN8N,
		}, true
	}
	return mapping{}, false
}

// writtenSQLToN8N writes a version 1 database node as n8n's Execute Query,
// which is where that node has SQL somebody wrote.
func writtenSQLToN8N(node workflow.Node) (map[string]any, []Lossy) {
	parameters := map[string]any{"operation": nodes.PostgresOperationExecuteQuery, "options": map[string]any{}}
	bound := node.Parameters["parameters"]
	switch stringParameter(node.Parameters, "operation") {
	case "transaction":
		return writtenTransactionToN8N(node, parameters)
	case "execute":
		parameters["query"] = toN8NValue(node.Parameters["executeStatement"])
	default:
		parameters["query"] = toN8NValue(node.Parameters["statement"])
	}
	replacement, lossy := queryReplacementToN8N(bound)
	for index := range lossy {
		lossy[index].Field = "parameters"
	}
	if replacement == "" {
		return parameters, lossy
	}
	parameters["options"] = map[string]any{nodes.SQLOptionQueryReplacement: replacement}
	if node.Type == nodes.MySQLNodeType {
		numbered, sure := numberedPlaceholders(textOf(parameters["query"]))
		parameters["query"] = numbered
		if !sure {
			lossy = append(lossy, Lossy{
				Severity: SeverityBlocking, Field: "statement",
				Reason: "n8n names a bound value $1, $2 and so on, and this query has a ? for each; change them in n8n before running it",
			})
		}
	}
	return parameters, lossy
}

// numberedPlaceholders names each ? of a query $1, $2 and so on, unless the
// query has a quote or a comment, where a ? may be text. A ? inside {{ }} is
// JavaScript's, not the query's.
func numberedPlaceholders(query string) (string, bool) {
	written, isTemplate := strings.CutPrefix(query, "=")
	placeholders, unsure := 0, false
	numbered, err := expression.RewriteLiterals(written, func(text string) string {
		unsure = unsure || strings.ContainsAny(text, "'\"`#") || strings.Contains(text, "--") || strings.Contains(text, "/*")
		var out strings.Builder
		for index, part := range strings.Split(text, "?") {
			if index > 0 {
				placeholders++
				fmt.Fprintf(&out, "$%d", placeholders)
			}
			out.WriteString(part)
		}
		return out.String()
	})
	if err != nil || unsure {
		return query, placeholders == 0 && err == nil
	}
	if isTemplate {
		numbered = "=" + numbered
	}
	return numbered, true
}

// writtenTransactionToN8N writes a list of statements as one query. Values
// belong to each statement here and to the whole query there, so a transaction
// that binds any goes out without them.
func writtenTransactionToN8N(node workflow.Node, parameters map[string]any) (map[string]any, []Lossy) {
	var statements []struct {
		SQL        string `json:"sql"`
		Parameters []any  `json:"parameters"`
	}
	source := node.Parameters["statements"]
	text, isText := source.(string)
	if !isText {
		encoded, _ := json.Marshal(source)
		text = string(encoded)
	}
	if expression.IsExpression(source) || json.Unmarshal([]byte(text), &statements) != nil || len(statements) == 0 {
		return parameters, []Lossy{{
			Severity: SeverityBlocking, Field: "statements",
			Reason: "the statements of this transaction are not a fixed JSON list, so none was written; enter the SQL in n8n before running it",
		}}
	}
	lines, binds := make([]string, 0, len(statements)), false
	for _, statement := range statements {
		written := strings.TrimSpace(strings.TrimRight(strings.TrimSpace(statement.SQL), ";"))
		if written == "" {
			continue
		}
		if last := written[strings.LastIndexByte(written, '\n')+1:]; strings.Contains(last, "--") || strings.Contains(last, "#") {
			// A comment to the end of the line would take the ; with it.
			written += "\n"
		}
		lines = append(lines, written+";")
		binds = binds || len(statement.Parameters) > 0
	}
	if len(lines) == 0 {
		return parameters, []Lossy{{
			Severity: SeverityBlocking, Field: "statements",
			Reason: "none of this transaction's statements has any SQL, so none was written; enter the SQL in n8n before running it",
		}}
	}
	parameters["query"] = strings.Join(lines, "\n")
	parameters["options"] = map[string]any{nodes.SQLOptionQueryBatching: nodes.BatchingTransaction}
	if !binds {
		return parameters, nil
	}
	return parameters, []Lossy{{
		Severity: SeverityBlocking, Field: "statements",
		Reason: "the statements of this transaction bind values, each its own, and n8n binds one list to the whole query; number the " +
			"placeholders through and enter the values under Query Parameters in n8n before running it",
	}}
}

// isListLiteral is whether an expression is one list as JavaScript writes it,
// [a, b], and not a list that something is taken from or done with, [a, b][0].
func isListLiteral(body string) bool {
	if !strings.HasPrefix(body, "[") {
		return false
	}
	depth, quote := 0, rune(0)
	for index, character := range body {
		switch {
		case quote != 0:
			if character == quote && body[index-1] != '\\' {
				quote = 0
			}
		case strings.ContainsRune("\"'`", character):
			quote = character
		case strings.ContainsRune("[({", character):
			depth++
		case strings.ContainsRune("])}", character):
			if depth--; depth == 0 {
				return index == len(body)-1
			}
		}
	}
	return false
}

package nodes

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"strings"
	"time"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/expression"
	"github.com/kilaslab/kilas-flow/internal/freshcache"
	"github.com/kilaslab/kilas-flow/internal/loadoptions"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/property"
	"github.com/kilaslab/kilas-flow/internal/sqlbuild"
	"github.com/kilaslab/kilas-flow/internal/sqlguard"
	"github.com/kilaslab/kilas-flow/internal/sqlnode"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// PostgresV2 is the n8n operation set.
//
// The values are n8n's, verbatim, because the value string is the contract: an
// imported node's `operation` either lands on a shape that runs or it does not,
// and no amount of matching labels helps if the strings differ.
const (
	PostgresOperationDeleteTable  = "deleteTable"
	PostgresOperationExecuteQuery = "executeQuery"
	PostgresOperationInsert       = "insert"
	PostgresOperationUpsert       = "upsert"
	PostgresOperationSelect       = "select"
	PostgresOperationUpdate       = "update"
)

// PostgresV2ExecutorID binds the operation set's executor.
const PostgresV2ExecutorID = "core.postgres.v2"

// PostgresV2Version is the version the operation set registers at.
//
// Two, not 2.7. The registry resolves the highest version at or below the one a
// document asks for, so every imported node — which keeps n8n's own typeVersion
// of 2.4 or higher — lands here, and the number does not have to chase n8n's.
var PostgresV2Version = workflow.V(2)

// postgresV2Node is the PostgreSQL node at n8n's operation set.
//
// A second version rather than a rewrite of v1. A workflow authored against
// query/execute/transaction keeps running unchanged, because v1 stays
// registered and frozen — it never gains a feature and is never rewritten
// underneath somebody.
func postgresV2Node() node.Definition {
	shownFor := func(operations ...string) []node.VisibilityCondition {
		conditions := make([]node.VisibilityCondition, 0, len(operations))
		for _, operation := range operations {
			conditions = append(conditions, node.VisibilityCondition{Key: "operation", Equals: operation})
		}
		return conditions
	}
	locator := func(key, label, loader string, dependsOn ...string) node.PropertyDefinition {
		return node.PropertyDefinition{
			Key: key, Label: label, Kind: node.PropertyResourceLocator, Required: true,
			Modes: []node.PropertyMode{
				{
					Name: "list", Label: "From list", Kind: node.PropertyOptions, Placeholder: "Choose…",
					LoadOptions: &node.OptionsLoader{
						Source: property.LoaderInternal, Name: loader,
						CredentialType: "postgres", DependsOn: dependsOn,
					},
				},
				{Name: "name", Label: "By name", Kind: node.PropertyString, Placeholder: "public"},
			},
			VisibleWhen: shownFor(PostgresOperationDeleteTable, PostgresOperationInsert,
				PostgresOperationUpsert, PostgresOperationSelect, PostgresOperationUpdate),
		}
	}

	return node.Definition{
		Type:        PostgresNodeType,
		Version:     PostgresV2Version,
		Credentials: []node.CredentialRequirement{{Type: "postgres", Required: true}},
		DisplayName: "PostgreSQL",
		Description: "Selects, inserts, updates and deletes rows, or runs SQL you write.",
		Category:    "Database",
		Group:       []node.NodeGroup{node.GroupInput},
		Icon:        &node.NodeIcon{Light: "builtin:database"},
		IconColor:   "#0284c7",
		Subtitle:    "{{ $parameter.operation }}",
		Inputs:      mainInput(),
		Outputs:     mainOutput(),
		Parameters: []node.PropertyDefinition{
			{
				Key: "operation", Label: "Operation", Kind: node.PropertyOptions, Required: true,
				Default: PostgresOperationExecuteQuery,
				Options: []node.PropertyOption{
					{Label: "Delete", Value: PostgresOperationDeleteTable},
					{Label: "Execute query", Value: PostgresOperationExecuteQuery},
					{Label: "Insert", Value: PostgresOperationInsert},
					{Label: "Insert or update", Value: PostgresOperationUpsert},
					{Label: "Select", Value: PostgresOperationSelect},
					{Label: "Update", Value: PostgresOperationUpdate},
				},
			},
			{
				Key: "query", Label: "Query", Kind: node.PropertyString,
				TypeOptions: &node.TypeOptions{Rows: 5},
				Description: "Consider using query parameters to prevent SQL injection attacks. " +
					"Put the values in Query parameters and reference them as $1, $2 and so on.",
				VisibleWhen: shownFor(PostgresOperationExecuteQuery),
			},
			{
				Key: "queryParameters", Label: "Query parameters", Kind: node.PropertyString,
				Description: "JSON array bound to the query's placeholders, in order. Supports expressions.",
				VisibleWhen: shownFor(PostgresOperationExecuteQuery),
			},
			// Not required: left empty, the table name goes out unqualified
			// (sqlbuild.Target.Qualified) and the connection's search_path
			// picks the schema, which is a statement that runs.
			func() node.PropertyDefinition {
				schema := locator("schema", "Schema", loadoptions.SQLSchemasLoader)
				schema.Required = false
				schema.Description = "The schema the table is in. Left empty, the table name is not qualified " +
					"and the connection's search_path decides (usually public)."
				return schema
			}(),
			locator("table", "Table", loadoptions.SQLTablesLoader, "schema"),
			{
				Key: "columns", Label: "Columns", Kind: node.PropertyResourceMapper,
				Mapper: &node.ResourceMapperDeclaration{
					Schema: &node.OptionsLoader{
						Source: property.LoaderInternal, Name: loadoptions.SQLMappingColumnsLoader,
						CredentialType: "postgres", DependsOn: []string{"schema", "table"},
					},
					SupportsAutoMap: true,
					ValuesLabel:     "Values to send",
				},
				VisibleWhen: shownFor(PostgresOperationInsert, PostgresOperationUpsert, PostgresOperationUpdate),
			},
			{
				Key: "deleteCommand", Label: "Command", Kind: node.PropertyOptions, Default: sqlbuild.DeleteRows,
				Options: []node.PropertyOption{
					{Label: "Delete rows that match", Value: sqlbuild.DeleteRows},
					{Label: "Truncate — empty the table and keep it", Value: sqlbuild.DeleteTruncate},
					{Label: "Drop — remove the table itself", Value: sqlbuild.DeleteDrop},
				},
				VisibleWhen: shownFor(PostgresOperationDeleteTable),
			},
			{
				Key: "where", Label: "Conditions", Kind: node.PropertyConditions,
				TypeOptions: &node.TypeOptions{Operations: sqlWhereOperations},
				Description: "Which rows this acts on. Deleting rows needs at least one; " +
					"use the truncate command to empty the whole table.",
				VisibleWhen: shownFor(PostgresOperationSelect, PostgresOperationDeleteTable),
			},
			{
				Key: "combineConditions", Label: "Combine conditions", Kind: node.PropertyOptions, Default: "AND",
				Options: []node.PropertyOption{
					{Label: "All conditions must match", Value: "AND"},
					{Label: "Any condition may match", Value: "OR"},
				},
				VisibleWhen: shownFor(PostgresOperationSelect, PostgresOperationDeleteTable),
			},
			{
				Key: "returnAll", Label: "Return all", Kind: node.PropertyBoolean, Default: false,
				VisibleWhen: shownFor(PostgresOperationSelect),
			},
			{
				Key: "limit", Label: "Limit", Kind: node.PropertyNumber, Default: 50,
				Description: "The most rows to read. An expression that gives 0 reads none.",
				DisplayOptions: node.Visibility{
					Show: []node.Condition{{Key: "operation", Values: []any{PostgresOperationSelect}}},
					Hide: []node.Condition{{Key: "returnAll", Values: []any{true}}},
				},
			},
			{
				Key: "statementTimeoutSeconds", Label: "Statement timeout (seconds)",
				Kind: node.PropertyNumber, Default: 30,
			},
			{Key: "maxRows", Label: "Maximum rows", Kind: node.PropertyNumber, Default: 10000},
			sqlSortCollection(),
			mustProperty(sqlRestartSequencesProperty(sqlbuild.Postgres)),
			postgresOptionsCollection(),
		},
		SharedSettings: settingsSince020("A Select without a row gives one item with rowsAffected 0, and a written query says 0 whatever it changed. Columns with json or an array are text. A {{ new Date() }} in a DATE column is the day in UTC."),
		ExecutorID:     PostgresV2ExecutorID,
		WholeBatchFor:  sqlIsTransaction,
		Validate:       validatePostgresV2Configuration,
	}
}

// v1Operations are the values version 1 offered.
//
// Named so the v2 validator can recognise a document written for v1 and say so.
var v1Operations = map[string]bool{
	sqlOperationQuery: true, sqlOperationExecute: true, sqlOperationTransaction: true,
}

func validatePostgresV2Configuration(n workflow.Node) error {
	operation := textParameter(n.Parameters, "operation")
	if operation == "" {
		operation = PostgresOperationExecuteQuery
	}

	// The silent flip this version could have caused, made loud. The registry
	// resolves the highest version at or below the one a document asks for, so
	// the moment v2 registered, every stored node carrying n8n's typeVersion of
	// 2.4 or higher stopped resolving to v1 — while still holding parameters
	// written for v1. Without this the first sign would be a run-time error on
	// an unknown operation, with nothing firing at save, at activation, or in
	// the editor.
	if v1Operations[operation] {
		return fmt.Errorf("this node is configured for PostgreSQL version 1, whose operations are query, "+
			"execute and transaction; version 2 uses n8n's set. Either pin the node to typeVersion 1 or "+
			"change the operation to %q and move the SQL into Query", PostgresOperationExecuteQuery)
	}

	// The same rule the version 1 node enforces, on this version's own key.
	// The operation set landed after the rule was written, so it inherited the
	// hole rather than the control: this executor also resolves the whole
	// parameter map per item and hands `query` to the driver as statement
	// text, and it is the version a new node gets by default.
	if err := refuseStatementExpression(n.Parameters, "query"); err != nil {
		return err
	}
	switch operation {
	case PostgresOperationExecuteQuery:
		if statementText(n.Parameters, "query") == "" {
			return fmt.Errorf("an execute query needs a query")
		}
	case PostgresOperationDeleteTable, PostgresOperationInsert, PostgresOperationUpsert,
		PostgresOperationSelect, PostgresOperationUpdate:
		if !property.LocatorIsSet(n.Parameters["table"]) {
			return fmt.Errorf("%s needs a table", operation)
		}
	default:
		return fmt.Errorf("operation %q is not supported", operation)
	}
	// Checked at save rather than at run: an option the server cannot honour
	// is a document defect, and finding it when the workflow next fires means
	// finding it in production.
	return validateSQLOptions(n.Parameters["options"])
}

// SQLOperationExecutor runs the operation set against one dialect.
//
// One executor for both databases rather than two: the operations, the item
// loop, the credential check and the output shape are identical, and only the
// SQL differs — which is exactly what the dialect carries. Two copies would
// have the second one drift on the parts that are not about SQL at all.
type SQLOperationExecutor struct {
	driver         sqlnode.Driver
	credentialType string
	dialect        sqlbuild.Dialect
	guard          sqlnode.Guard
	ceiling        sqlnode.Ceiling
	// columns are those that tables had a moment ago (newColumns).
	columns *freshcache.Cache[[]sqlnode.Column]
	// uniques are the unique indexes of MySQL tables, kept as long.
	uniques *freshcache.Cache[[][]string]
}

// NewSQLOperationExecutor builds the operation set's executor for one dialect.
func NewSQLOperationExecutor(driver sqlnode.Driver, credentialType string, dialect sqlbuild.Dialect, guard sqlnode.Guard, ceiling sqlnode.Ceiling) *SQLOperationExecutor {
	return &SQLOperationExecutor{
		driver: driver, credentialType: credentialType, dialect: dialect,
		guard: guard, ceiling: ceiling, columns: freshcache.New[[]sqlnode.Column](columnsAge, 256),
		uniques: freshcache.New[[][]string](columnsAge, 256),
	}
}

// NewPostgresV2Executor builds the PostgreSQL operation set's executor.
func NewPostgresV2Executor(guard sqlnode.Guard, ceiling sqlnode.Ceiling) *SQLOperationExecutor {
	return NewSQLOperationExecutor(sqlnode.DriverPostgres, "postgres", sqlbuild.Postgres, guard, ceiling)
}

// NewMySQLV2Executor builds the MySQL operation set's executor.
func NewMySQLV2Executor(guard sqlnode.Guard, ceiling sqlnode.Ceiling) *SQLOperationExecutor {
	return NewSQLOperationExecutor(sqlnode.DriverMySQL, "mysql", sqlbuild.MySQL, guard, ceiling)
}

// Execute builds each item's statement and runs them as one batch.
//
// Built here rather than inside the per-item loop the executor used to have:
// one statement per item on its own connection is the serial round trip the
// batching work already unwound, and an operation set makes it N times worse
// because now the statement itself is being constructed too.
func (executor *SQLOperationExecutor) Execute(ctx context.Context, ir workflow.IRNode, input workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
	credentialID := strings.TrimSpace(ir.Credentials[executor.credentialType])
	if credentialID == "" {
		return nil, fmt.Errorf("node %q: a %s credential is required", ir.Name, executor.credentialType)
	}
	if request.Credentials == nil {
		return nil, fmt.Errorf("node %q: credentials are not available in this runtime", ir.Name)
	}
	resolved, err := request.Credentials.ResolveCredential(ctx, credentialID)
	if err != nil {
		return nil, fmt.Errorf("node %q: %w", ir.Name, err)
	}
	if resolved.Type != executor.credentialType {
		return nil, fmt.Errorf("node %q: credential %q is a %s credential, not %s",
			ir.Name, resolved.Name, resolved.Type, executor.credentialType)
	}
	guard := executor.guard.ForTenant(request.Execution.TenantID)
	guard.AllowedDomains = resolved.AllowedDomains
	// Same pre-flight gate as the version 1 database executor: a credential
	// scoped to one host must not open another. sqlnode.Open re-checks every
	// resolved address at dial time; this names the credential up front.
	if host := strings.TrimSpace(resolved.Fields["host"]); host != "" && !resolved.AllowsHost(host) {
		return nil, fmt.Errorf("node %q: %w: credential %q is not allowed for host %q", ir.Name, sqlnode.ErrForbiddenTarget, resolved.Name, host)
	}

	// The backstop for the compile-time refusal, against the unresolved
	// parameters — the only place the marker is still visible. See
	// refuseStatementExpression for why SQL text may not be built this way.
	if err := refuseStatementExpression(ir.Parameters, "query"); err != nil {
		return nil, fmt.Errorf("node %q: %w", ir.Name, err)
	}

	items := input["main"]
	if len(items) == 0 {
		items = []workflow.Item{{JSON: map[string]any{}}}
	}
	// One entry per input item, carrying either the statement or the reason
	// the item never produced one. Kept alongside rather than returned on
	// sight, because whether a failure to build stops the run is exactly what
	// the batching mode decides.
	type built struct {
		statement sqlnode.Statement
		err       error
	}
	statements := make([]built, 0, len(items))
	limits, clamped := executor.ceiling.Apply(sqlnode.Limits{
		Timeout: time.Duration(timeoutParameter(ir.Parameters, "statementTimeoutSeconds") * float64(time.Second)),
		MaxRows: int(numberValue(ir.Parameters["maxRows"])),
	})
	// Read before the loop, from the *unresolved* parameters, and applied to
	// the whole run. Batching is a question about the run — whether these
	// statements share a transaction — so an expression answering it
	// differently per item would be asking for half a transaction, and n8n
	// marks the option noDataExpression for the same reason. Reading it here
	// rather than from the first resolved item also means an item whose own
	// expressions fail is still handled the way the mode says, instead of the
	// mode being unknowable exactly when it is needed.
	//
	// The whole collection is read here rather than only the mode, so that the
	// run-level settings — the connect timeout, the row shaping — have their
	// declared values even when the first item is the one that does not
	// resolve. Under independently that is a case the mode exists to survive,
	// and a zero connect timeout would end the run at the connection instead.
	// The first item's own resolved values replace these when it does resolve.
	batching := readSQLOptions(ir.Parameters["options"])
	mode := batching.QueryBatching
	columns := executor.newColumns(ir, resolved, guard, batching, request)
	defer columns.warn()
	for index, item := range items {
		context := expressionContext(item, input, request, index)
		context.KeepJSDate = !workflow.KeepsOldResults(ir.Settings)
		parameters, err := expression.Resolve(ir.Parameters, context)
		if err != nil {
			if mode != BatchingIndependently {
				return nil, fmt.Errorf("node %q: item %d: %w", ir.Name, request.ItemOffset+index+1, err)
			}
			// An item whose expressions do not resolve never produces a
			// statement, and under this mode that is still that item's failure
			// rather than the run's.
			statements = append(statements, built{err: err})
			continue
		}
		options := readSQLOptions(parameters["options"])
		if index == 0 {
			batching = options
			limits, clamped = executor.ceiling.Apply(sqlnode.Limits{
				Timeout: time.Duration(timeoutParameter(parameters, "statementTimeoutSeconds") * float64(time.Second)),
				MaxRows: int(numberValue(parameters["maxRows"])),
			})
		}
		parameters = columns.addTo(ctx, parameters, item)
		options.dates = columns.dates(ctx, parameters)
		options.matching = columns.matching(ctx)
		// The unresolved conditions go along so a computed one can be told
		// from a row the author left blank (postgresConditions).
		statement, err := buildSQLStatement(executor.dialect, parameters, ir.Parameters, item, options)
		for at, value := range statement.Parameters {
			statement.Parameters[at] = jsDateText(value)
		}
		if unopened := (*notOpened)(nil); errors.As(columns.undated, &unopened) {
			// The statement would wait for the same server once more.
			return nil, unopened.error
		}
		if err == nil && request.FromAIArguments != nil {
			// Run as an agent's tool form: the item is the agent's input,
			// which is not a row anybody asked to write.
			if refusal := refuseToolAutoMapping(parameters); refusal != nil {
				statement, err = sqlnode.Statement{}, refusal
			}
		}
		if err != nil && mode != BatchingIndependently {
			return nil, fmt.Errorf("node %q: item %d: %w", ir.Name, request.ItemOffset+index+1, err)
		}
		statements = append(statements, built{statement: statement, err: err})
	}

	limits.Nested = !workflow.KeepsOldResults(ir.Settings)

	// Bounded separately from the statement timeout, and deliberately: Open
	// pings, so this is a real deadline on reaching the server, and a database
	// that answers slowly is a different problem from one that does not answer
	// at all. The cancel is called before the statements run rather than
	// deferred to the end of Execute — a connect deadline that stayed live
	// would cancel the queries too.
	connection, err := executor.open(ctx, ir, resolved, guard, batching)
	if err != nil {
		return nil, err
	}
	defer connection.Close()

	// A run that was not stored yet may go on without that only while nothing
	// is written. The server is asked as well: what a view hides is not run
	// before the run is stored.
	run := runStatement
	// notStored is why the run could not be stored. It ends the node whatever
	// the mode, and is said as it is: the caller is told to come back.
	var notStored error
	if request.BeforeEffects != nil {
		reads := executor.driver == sqlnode.DriverPostgres && mode != BatchingTransaction
		for _, entry := range statements {
			reads = reads && (entry.err != nil || sqlguard.ReadsOnly(entry.statement.SQL))
		}
		if !reads {
			if err := request.Effects(ctx); err != nil {
				return nil, fmt.Errorf("node %q: %w", ir.Name, err)
			}
		} else {
			run = func(ctx context.Context, connection *sqlnode.Connection, statement sqlnode.Statement, limits sqlnode.Limits) (sqlnode.Result, error) {
				result, err := connection.QueryTables(ctx, statement.SQL, statement.Parameters, limits)
				if !errors.Is(err, sqlnode.ErrMayAct) {
					return result, err
				}
				if notStored = request.Effects(ctx); notStored != nil {
					return sqlnode.Result{}, notStored
				}
				return runStatement(ctx, connection, statement, limits)
			}
		}
	}

	// ends is where the items of each input item end in out.
	out, ends := make([]workflow.Item, 0, len(statements)), make([]int, 0, len(statements))
	// Another operation without a row did its work, and the next step goes on.
	operation, keepsOld := textValue(ir.Parameters["operation"], PostgresOperationExecuteQuery), workflow.KeepsOldResults(ir.Settings)
	endsBranch := operation == PostgresOperationSelect && !keepsOld
	cutAt := 0 // the rows read of a result that had more
	answered := func(result sqlnode.Result) {
		if result.Truncated {
			cutAt = len(result.Rows)
		}
		if keepsOld && operation == PostgresOperationExecuteQuery {
			result.RowsAffected = 0 // An Execute query said so whatever it changed.
		}
		out = appendResultItems(out, result, batching, endsBranch)
		ends = append(ends, len(out))
	}
	failed := func(index int, cause error) {
		// The failure takes the failing item's place, so the output still
		// lines up one-to-one with the input and a downstream node can tell
		// which item did not go through.
		said := map[string]any{}
		cause = sqlnode.Sanitize(cause)
		var answer *sqlnode.Answered
		if errors.As(cause, &answer) {
			maps.Copy(said, answer.ItemErrorFields())
		}
		said["message"], said["node"], said["item"] = cause.Error(), ir.Name, float64(request.ItemOffset+index+1)
		out = append(out, workflow.Item{JSON: map[string]any{engine.ErrorItemKey: said}})
		ends = append(ends, len(out))
	}
	switch mode {
	case BatchingTransaction:
		sending := make([]sqlnode.Statement, 0, len(statements))
		for _, entry := range statements {
			sending = append(sending, entry.statement)
		}
		results, err := connection.Transaction(ctx, sending, limits)
		if err != nil {
			return nil, fmt.Errorf("node %q: %w", ir.Name, sqlnode.Sanitize(err))
		}
		for _, result := range results {
			answered(result)
		}

	case BatchingIndependently:
		// Deliberately never returns an error: continuing past a failure is
		// the whole of what this mode was asked for. It is an item-level
		// answer, and the node's own Continue on fail setting answers a
		// different question — what happens once the node as a whole has
		// failed, which under this mode it does not.
		for index, entry := range statements {
			if entry.err != nil {
				// An item whose parameters would not build never reaches the
				// database, and is still that item's failure rather than the
				// run's.
				failed(index, entry.err)
				continue
			}
			result, err := run(ctx, connection, entry.statement, limits)
			if notStored != nil {
				return nil, fmt.Errorf("node %q: %w", ir.Name, notStored)
			}
			if err != nil {
				failed(index, err)
				continue
			}
			answered(result)
		}

	default:
		for index, entry := range statements {
			result, err := run(ctx, connection, entry.statement, limits)
			if notStored != nil {
				return nil, fmt.Errorf("node %q: %w", ir.Name, notStored)
			}
			if err != nil {
				// No rollback, and none promised: this mode has no transaction,
				// so the statements that already ran have already committed.
				// Saying so is the point of naming the item that stopped it.
				return nil, fmt.Errorf("node %q: item %d: %w", ir.Name, request.ItemOffset+index+1, sqlnode.Sanitize(err))
			}
			answered(result)
		}
	}
	if cutAt > 0 {
		warnOnRun(ir, request, fmt.Sprintf("The database had more rows. This step reads at most %d, and left the rest out: raise Maximum rows, or read them in parts.", cutAt))
	}
	out = appendClamped(out, clamped)
	workflow.PairMade(ir.ID, items, out, ends)
	return workflow.NodeOutput{out}, nil
}

// open connects within the time that the step gives it.
func (executor *SQLOperationExecutor) open(ctx context.Context, ir workflow.IRNode, credential engine.Credential, guard sqlnode.Guard, options sqlOptions) (*sqlnode.Connection, error) {
	ctx, cancel := context.WithTimeout(ctx, time.Duration(options.ConnectionTimeout*float64(time.Second)))
	defer cancel()
	connection, err := sqlnode.Open(ctx, executor.driver, credential.Fields, guard)
	if err != nil {
		// A policy refusal never carries the DSN, so it passes through with
		// its ErrForbiddenTarget chain intact; anything else is redacted.
		if errors.Is(err, sqlnode.ErrForbiddenTarget) {
			return nil, fmt.Errorf("node %q: %s connection failed: %w", ir.Name, executor.driver, err)
		}
		return nil, fmt.Errorf("node %q: %s connection failed: %w", ir.Name, executor.driver, sqlnode.Sanitize(err))
	}
	return connection, nil
}

// runStatement runs one statement on its own, outside any transaction.
//
// The routing is the declared Returning flag rather than a look at the SQL, for
// the reason Connection.Transaction gives: a non-returning statement sent
// through Query comes back as an empty result set whose rows-affected nobody
// can reach, and every write in the installation would quietly report zero.
func runStatement(ctx context.Context, connection *sqlnode.Connection, statement sqlnode.Statement, limits sqlnode.Limits) (sqlnode.Result, error) {
	if statement.Returning {
		return connection.Query(ctx, statement.SQL, statement.Parameters, limits)
	}
	return connection.Execute(ctx, statement.SQL, statement.Parameters, limits)
}

// appendResultItems turns one statement's outcome into items.
func appendResultItems(out []workflow.Item, result sqlnode.Result, options sqlOptions, noRowsNoItem bool) []workflow.Item {
	for _, row := range result.Rows {
		out = append(out, workflow.Item{JSON: shapeRow(row, result.ColumnTypes, options)})
	}
	if len(result.Rows) > 0 || noRowsNoItem {
		return out
	}
	summary := map[string]any{"rowsAffected": float64(result.RowsAffected)}
	// MySQL has no RETURNING, so an insert's generated key comes back on the
	// driver's own OK packet for that statement rather than from the row.
	// Reported only when the driver reported one: a real auto-increment is
	// never zero, and SELECT LAST_INSERT_ID() would give the *previous*
	// statement's id for a table without one — plausible, wrong, and silent.
	if result.LastInsertID != 0 {
		summary["insertId"] = float64(result.LastInsertID)
	}
	return append(out, workflow.Item{JSON: summary})
}

// BuildSQLStatementForTest builds one statement from resolved parameters.
//
// Exported for tests only. What it exists for is the class of defect a round
// trip cannot see: the importer and the exporter map the condition vocabulary
// through inverse tables, so an inversion between them is symmetric and
// invisible until something asserts the SQL that actually runs.
func BuildSQLStatementForTest(dialect sqlbuild.Dialect, parameters map[string]any) (sqlnode.Statement, error) {
	return buildSQLStatement(dialect, parameters, nil, workflow.Item{JSON: map[string]any{}},
		readSQLOptions(parameters["options"]))
}

// buildSQLStatement turns one item's resolved parameters into SQL.
func buildSQLStatement(dialect sqlbuild.Dialect, parameters, authored map[string]any, item workflow.Item, options sqlOptions) (sqlnode.Statement, error) {
	statement, err := buildStatement(dialect, parameters, authored, item, options)
	if err != nil || dialect.Name() != sqlbuild.MySQL.Name() {
		return statement, err
	}
	// MySQL's driver takes no object and no list, and a json column takes the text.
	query := textValue(parameters["operation"], PostgresOperationExecuteQuery) == PostgresOperationExecuteQuery
	for index, value := range statement.Parameters {
		switch value.(type) {
		case []any:
			if query {
				// It could as well be meant for an IN, which would then find nothing.
				return sqlnode.Statement{}, fmt.Errorf("query parameter %d is a list, which MySQL takes as JSON text only: "+
					"write JSON.stringify(...) around it. For an IN, give each value a parameter and a ? of its own", index+1)
			}
		case map[string]any:
		default:
			continue
		}
		text, err := json.Marshal(value)
		if err != nil {
			return sqlnode.Statement{}, fmt.Errorf("value %d: %w", index+1, err)
		}
		statement.Parameters[index] = string(text)
	}
	return statement, nil
}

func buildStatement(dialect sqlbuild.Dialect, parameters, authored map[string]any, item workflow.Item, options sqlOptions) (sqlnode.Statement, error) {
	whereTemplate := authored["where"]
	operation := textValue(parameters["operation"], PostgresOperationExecuteQuery)
	if operation == PostgresOperationExecuteQuery {
		bound, err := boundParameters(parameters["queryParameters"], sqlnode.DriverPostgres)
		if err != nil {
			return sqlnode.Statement{}, err
		}
		if options.ReplaceEmptyStrings {
			for index, value := range bound {
				if text, isText := value.(string); isText && text == "" {
					bound[index] = nil
				}
			}
		}
		query := textValue(parameters["query"], "")
		if strings.TrimSpace(query) == "" {
			return sqlnode.Statement{}, fmt.Errorf("an execute query needs a query")
		}
		// Returning, because a query the user wrote is usually a read and a
		// read that reported only "rows affected" would be useless. A write
		// without RETURNING still says how many rows it changed.
		return sqlnode.Statement{SQL: query, Parameters: bound, Returning: true}, nil
	}

	target := sqlbuild.Target{
		Schema: locatorText(parameters["schema"]),
		Table:  locatorText(parameters["table"]),
	}
	combine := textValue(parameters["combineConditions"], "AND")

	switch operation {
	case PostgresOperationSelect:
		// A typed limit below 0 is none, as 0 is: it must not read as sqlbuild.NoRows.
		limit := max(int(numberValue(parameters["limit"])), 0)
		if truthy(parameters["returnAll"]) {
			limit = 0
		} else if holdsExpression(authored["limit"]) {
			// What an expression gives is what it says: 0, such as what is left of a
			// quota, is no rows, and nothing is not every row.
			count, err := countParameter(authored, parameters, "limit", "Limit", 0, 0)
			if err != nil {
				return sqlnode.Statement{}, err
			}
			if limit = count; count == 0 {
				limit = sqlbuild.NoRows
			}
		}
		where, filterCombine, err := postgresConditions(whereTemplate, parameters["where"])
		if err != nil {
			return sqlnode.Statement{}, err
		}
		options.compareDates(where)
		if filterCombine != "" {
			combine = filterCombine
		}
		return sqlbuild.Select(dialect, target, options.OutputColumns, where, combine,
			readSQLSort(parameters["sort"]), limit)

	case PostgresOperationDeleteTable:
		mode := textValue(parameters["deleteCommand"], sqlbuild.DeleteRows)
		// Truncate and drop take no conditions, so a where left over from
		// deleting rows is not read for them.
		var where []sqlbuild.Comparison
		if mode == sqlbuild.DeleteRows {
			conditions, filterCombine, err := postgresConditions(whereTemplate, parameters["where"])
			if err != nil {
				return sqlnode.Statement{}, err
			}
			if whereTemplate != nil {
				if err := refuseEmptyPattern(whereTemplate, parameters["where"], "%"); err != nil {
					return sqlnode.Statement{}, err
				}
				if err := refuseEmptyComparison(whereTemplate, parameters["where"], false); err != nil {
					return sqlnode.Statement{}, err
				}
			}
			where = conditions
			options.compareDates(where)
			if filterCombine != "" {
				combine = filterCombine
			}
		}
		return sqlbuild.Delete(dialect, target, mode, where, combine, sqlbuild.Removal{
			Cascade:          options.Cascade,
			RestartSequences: truthy(parameters["restartSequences"]),
		})

	case PostgresOperationInsert, PostgresOperationUpdate, PostgresOperationUpsert:
		mapping, ok := property.ReadMapping(parameters["columns"])
		if !ok {
			return sqlnode.Statement{}, fmt.Errorf("%s needs its columns mapped", operation)
		}
		// The stored copy of the columns is what the mapping was built against.
		// It has those that the table got since, if an item needs one
		// (newColumns), and the database itself refuses a column that no
		// longer exists.
		values, _ := property.MappedColumns(options.matching.schema(operation, mapping, item.JSON), mapping, item.JSON)
		if len(mapping.Schema) == 0 {
			// Only the editor stores the copy. A workflow written over the API,
			// with the CLI or by an agent has the mapping alone, and every
			// column it named was left out.
			values = maps.Clone(mapping.Values)
			if mapping.Mode == property.MappingAuto {
				values = maps.Clone(item.JSON)
			}
		}
		if len(values) == 0 {
			return sqlnode.Statement{}, fmt.Errorf("%s has no columns to write", operation)
		}
		values = asTimes(values)
		if options.dates != nil {
			for column, value := range values {
				values[column] = options.dates(column, value, false)
			}
		}
		if options.ReplaceEmptyStrings {
			// After the mapping rather than inside it: the mapping decides
			// which columns are written, and this decides what an empty one
			// means. A column left out entirely is still left out.
			for column, value := range values {
				if text, isText := value.(string); isText && text == "" {
					values[column] = nil
				}
			}
		}
		if err := options.matching.check(operation, parameters, mapping, values); err != nil {
			return sqlnode.Statement{}, err
		}
		switch operation {
		case PostgresOperationInsert:
			return sqlbuild.Insert(dialect, target, values, options.SkipOnConflict)
		case PostgresOperationUpdate:
			return sqlbuild.Update(dialect, target, values, mapping.MatchingColumns)
		default:
			return sqlbuild.Upsert(dialect, target, values, mapping.MatchingColumns)
		}

	default:
		return sqlnode.Statement{}, fmt.Errorf("operation %q is not supported", operation)
	}
}

// refuseToolAutoMapping refuses automatic column mapping on a write made as an
// agent's tool. Automatic mapping writes the incoming item's fields as the
// row; a tool form runs on the agent's input item, so it would write the
// conversation (a chat message, a session id, whatever the trigger carried)
// into the table. A tool writes the columns its author mapped, with $fromAI
// for the values the model supplies.
func refuseToolAutoMapping(parameters map[string]any) error {
	switch textValue(parameters["operation"], PostgresOperationExecuteQuery) {
	case PostgresOperationInsert, PostgresOperationUpdate, PostgresOperationUpsert:
	default:
		return nil
	}
	if mapping, ok := property.ReadMapping(parameters["columns"]); ok && mapping.Mode == property.MappingAuto {
		return fmt.Errorf("as an agent's tool this node cannot map its columns automatically: the item it runs on " +
			"is the agent's input, not a row to write. Map each column below instead, using $fromAI for the values " +
			"the model supplies")
	}
	return nil
}

// postgresConditions reads the WHERE builder's rows, and the combinator when
// the rows came in the editor's filter shape (empty otherwise). template is
// the same parameter unresolved, or nil when the caller has none; it is what
// tells a computed condition from a row the author left blank.
func postgresConditions(template, value any) ([]sqlbuild.Comparison, string, error) {
	rows, combinator, err := checkedConditionRows(template, value)
	if err != nil {
		return nil, "", err
	}
	comparisons := make([]sqlbuild.Comparison, 0, len(rows))
	for _, entry := range rows {
		row, ok := entry.(map[string]any)
		if !ok {
			continue
		}
		column := textValue(row["field"], "")
		if strings.TrimSpace(column) == "" {
			continue
		}
		comparisons = append(comparisons, sqlbuild.Comparison{
			Column:   column,
			Operator: postgresOperator(textValue(row["operator"], "equals")),
			Value:    row["value"],
		})
	}
	return comparisons, combinator, nil
}

// conditionRows reads a `where` in either shape a document holds: this
// node's list of {field, operator, value} rows, which the importer writes, or
// the editor's filter, {combinator, conditions: [{leftValue, operator:
// {operation}, rightValue}]}, which the conditions control writes. ok is false
// for anything else, which is refused rather than read as no conditions.
func conditionRows(value any) (rows []any, combinator string, ok bool) {
	switch typed := value.(type) {
	case nil:
		return nil, "", true
	case string:
		return nil, "", strings.TrimSpace(typed) == ""
	case []any:
		return typed, "", true
	case map[string]any:
		if expression.IsExpression(typed) {
			return nil, "", false
		}
		conditions, isList := typed["conditions"].([]any)
		if !isList {
			return nil, "", false
		}
		rows = make([]any, 0, len(conditions))
		for _, entry := range conditions {
			row, isRow := entry.(map[string]any)
			if !isRow {
				rows = append(rows, entry)
				continue
			}
			operator := row["operator"]
			if described, isDescribed := operator.(map[string]any); isDescribed {
				operator = described["operation"]
			}
			rows = append(rows, map[string]any{"field": row["leftValue"], "operator": operator, "value": row["rightValue"]})
		}
		return rows, strings.ToUpper(textValue(typed["combinator"], "")), true
	default:
		return nil, "", false
	}
}

// checkedConditionRows reads the resolved rows and refuses any condition that
// would otherwise vanish. postgresConditions skips a row with no column, which
// is right for a row the author left blank and wrong for one an expression
// produced: the condition would vanish and the statement match more rows than
// it was written to — every row, for a delete with one condition. So a row
// the author wrote with an expression anywhere inside it, and every row of a
// `where` that is itself an expression, must resolve to a condition naming a
// column; a `where` in a shape this node does not read is refused outright.
func checkedConditionRows(template, resolved any) ([]any, string, error) {
	rows, combinator, ok := conditionRows(resolved)
	if !ok {
		return nil, "", fmt.Errorf("the conditions are not in a shape this node reads (a list of conditions, or the " +
			"editor's condition rows); they are refused rather than ignored, because the statement would then " +
			"match every row")
	}
	if template == nil {
		return rows, combinator, nil
	}
	wholeComputed := expression.IsExpression(template)
	authored, _, authoredOK := conditionRows(template)
	if !authoredOK && !wholeComputed {
		// A shape the resolution turned into conditions: computed as a whole.
		wholeComputed = true
	}
	if wholeComputed && resolved == nil {
		return nil, "", fmt.Errorf("the conditions are computed by an expression that resolved to nothing; they are " +
			"refused rather than dropped, because the statement would then match every row")
	}
	for index, row := range rows {
		computed := wholeComputed || index >= len(authored) || holdsExpressionMarker(authored[index])
		if computed && !isConditionWithColumn(row) {
			return nil, "", fmt.Errorf("condition %d is computed by an expression and did not resolve to a condition "+
				"with a column; it is refused rather than dropped, because the statement would then match more rows "+
				"than it was written to", index+1)
		}
	}
	return rows, combinator, nil
}

// isConditionWithColumn reports whether a resolved WHERE row names a column
// by name.
func isConditionWithColumn(value any) bool {
	row, isRow := value.(map[string]any)
	if !isRow {
		return false
	}
	column, isText := row["field"].(string)
	return isText && strings.TrimSpace(column) != ""
}

// sqlWhereOperations are the condition operations a WHERE row can pick: the
// ones postgresOperator maps onto a comparison internal/sqlbuild builds, for
// MySQL as for PostgreSQL. The editor lists exactly these, so a row never
// picks "starts with" or "is true" and finds out at run time that SQL has no
// such comparison here.
var sqlWhereOperations = []string{"equals", "notEquals", "gt", "gte", "lt", "lte", "like", "ilike", "exists", "notExists"}

// postgresOperator maps the shared condition vocabulary onto the builder's.
func postgresOperator(name string) string {
	switch name {
	case "notEquals":
		return "notEquals"
	case "exists":
		return "isNotNull"
	case "notExists":
		return "isNull"
	default:
		return name
	}
}

// locatorText reads a resource locator's value as text.
func locatorText(value any) string {
	locator, ok := property.ReadLocator(value)
	if !ok {
		return ""
	}
	return textValue(locator.Value, "")
}

func truthy(value any) bool {
	flag, _ := value.(bool)
	return flag
}

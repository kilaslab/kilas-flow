package nodes

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/sqlnode"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// TransactionNodeType runs the steps connected to it as one database
// transaction.
const TransactionNodeType = "kilasflow.databaseTransaction"

// TransactionExecutorID is the server-owned binding for it.
const TransactionExecutorID = "core.databaseTransaction"

const (
	// defaultTransactionSeconds and maxTransactionSeconds are how long the
	// steps may take together. The rows they changed are locked meanwhile.
	defaultTransactionSeconds = 30
	maxTransactionSeconds     = 300
	// transactionConnectTimeout bounds reaching the server.
	transactionConnectTimeout = 30 * time.Second
)

// transactionDrivers are the databases a transaction can run in. Each choice
// is also the type of the credential it takes.
var transactionDrivers = map[string]sqlnode.Driver{
	"postgres": sqlnode.DriverPostgres,
	"mysql":    sqlnode.DriverMySQL,
	"sqlite":   sqlnode.DriverSQLite,
}

func transactionNode() node.Definition {
	databases := []node.PropertyOption{
		{Label: "PostgreSQL", Value: "postgres"},
		{Label: "MySQL", Value: "mysql"},
		{Label: "SQLite", Value: "sqlite"},
	}
	credentials := make([]node.CredentialRequirement, 0, len(databases))
	for _, database := range databases {
		credentials = append(credentials, node.CredentialRequirement{
			Type: database.Value, Required: true,
			VisibleWhen: []node.VisibilityCondition{{Key: "database", Equals: database.Value}},
		})
	}
	return node.Definition{
		Type:        TransactionNodeType,
		Version:     workflow.V(1),
		DisplayName: "Database Transaction",
		Description: "Saves everything the connected steps do in a database, or nothing if one of them fails.",
		Category:    "Database",
		Group:       []node.NodeGroup{node.GroupTransform},
		Icon:        &node.NodeIcon{Light: "builtin:package-check"},
		IconColor:   "#0284c7",
		LoopEntry:   true,
		Transaction: true,
		Credentials: credentials,
		Inputs:      mainInput(),
		Outputs: []workflow.Port{
			{Name: "done", Kind: workflow.ConnectionMain, DisplayName: "Saved"},
			{Name: workflow.StepsPort, Kind: workflow.ConnectionMain, DisplayName: "Steps"},
		},
		Parameters: []node.PropertyDefinition{
			{
				Key: "database", Label: "Database", Kind: node.PropertyOptions, Required: true, Default: "postgres", Options: databases,
				Description: "Connect the first step to Steps and the last one back to this node. The steps' own database nodes take part " +
					"when they use the same credential. A request or a message another step sends is not taken back.",
			},
			{
				Key: "timeLimitSeconds", Label: "Time limit (seconds)", Kind: node.PropertyNumber, Default: defaultTransactionSeconds,
				Description: "How long the steps may take together, 300 at most. After that nothing is saved. Others wait for the rows the steps changed, so keep slow work outside.",
			},
			{
				Key: "isolation", Label: "Isolation level", Kind: node.PropertyOptions, Default: string(sqlnode.IsolationDefault),
				Options: []node.PropertyOption{
					{Label: "Database default", Value: string(sqlnode.IsolationDefault)},
					{Label: "Read committed", Value: string(sqlnode.IsolationReadCommitted)},
					{Label: "Repeatable read", Value: string(sqlnode.IsolationRepeatableRead)},
					{Label: "Serializable", Value: string(sqlnode.IsolationSerializable)},
				},
				Description: "How much the steps see of what others save meanwhile. With the stricter levels the database may refuse a transaction that got in the way of another, which then has to be tried again.",
				VisibleWhen: []node.VisibilityCondition{{Key: "database", Equals: "postgres"}, {Key: "database", Equals: "mysql"}},
			},
		},
		SharedSettings: transactionSettings(),
		ExecutorID:     TransactionExecutorID,
		Validate:       validateTransactionConfiguration,
	}
}

// transactionSettings are the shared settings that mean something here. A time
// limit has a field of its own, trying again would repeat the steps, the ones
// outside the database included, and one that returns nothing is a failure.
func transactionSettings() []node.PropertyDefinition {
	settings := slices.DeleteFunc(sharedSettings(), func(setting node.PropertyDefinition) bool { return setting.Key != "onError" })
	// What leaves on Saved is saved, so an error has no place there.
	settings[0].Options = slices.DeleteFunc(slices.Clone(settings[0].Options), func(option node.PropertyOption) bool {
		return option.Value == "continueRegularOutput"
	})
	settings[0].Description = "What happens when nothing was saved: stop the workflow, or route the items to this node's Error output."
	return settings
}

func validateTransactionConfiguration(n workflow.Node) error {
	if database := textParameter(n.Parameters, "database"); database != "" {
		if _, known := transactionDrivers[database]; !known {
			return fmt.Errorf("database %q is not supported", database)
		}
	}
	if seconds, ok := numericParameter(n.Parameters, "timeLimitSeconds"); ok && (seconds < 1 || seconds > maxTransactionSeconds) {
		return fmt.Errorf("the time limit must be between 1 and %d seconds", maxTransactionSeconds)
	}
	if textParameter(n.Settings, "onError") == "continueRegularOutput" {
		return errors.New("On Error cannot continue on the regular output, which carries only what was saved. Use the error output")
	}
	if isolation := textParameter(n.Parameters, "isolation"); !sqlnode.ValidIsolation(sqlnode.Isolation(isolation)) {
		return fmt.Errorf("isolation level %q is not supported", isolation)
	}
	return nil
}

// transactionExecutor opens the transaction. The runner runs the steps and
// ends it.
type transactionExecutor struct {
	guard sqlnode.Guard
}

func (executor transactionExecutor) Execute(ctx context.Context, ir workflow.IRNode, input workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
	if request.OpenTransaction == nil {
		return nil, fmt.Errorf("node %q: transactions are not available in this runtime", ir.Name)
	}
	database := textValue(ir.Parameters["database"], "postgres")
	driver, known := transactionDrivers[database]
	if !known {
		return nil, fmt.Errorf("node %q: database %q is not supported", ir.Name, database)
	}
	credentialID := strings.TrimSpace(ir.Credentials[database])
	if credentialID == "" {
		return nil, fmt.Errorf("node %q: a %s credential is required", ir.Name, database)
	}
	if request.Credentials == nil {
		return nil, fmt.Errorf("node %q: credentials are not available in this runtime", ir.Name)
	}
	resolved, err := request.Credentials.ResolveCredential(ctx, credentialID)
	if err != nil {
		return nil, fmt.Errorf("node %q: %w", ir.Name, err)
	}
	if resolved.Type != database {
		return nil, fmt.Errorf("node %q: credential %q is a %s credential, not %s", ir.Name, resolved.Name, resolved.Type, database)
	}
	guard := executor.guard.ForTenant(request.Execution.TenantID)
	guard.AllowedDomains = resolved.AllowedDomains
	if host := strings.TrimSpace(resolved.Fields["host"]); host != "" && !resolved.AllowsHost(host) {
		return nil, fmt.Errorf("node %q: %w: credential %q is not allowed for host %q", ir.Name, sqlnode.ErrForbiddenTarget, resolved.Name, host)
	}

	limit := float64(defaultTransactionSeconds)
	if seconds, ok := numericParameter(ir.Parameters, "timeLimitSeconds"); ok && seconds >= 1 {
		limit = min(seconds, maxTransactionSeconds)
	}
	opening, cancel := context.WithTimeout(ctx, transactionConnectTimeout)
	defer cancel()
	shared, err := sqlnode.Begin(opening, driver, resolved.Fields, guard, sqlnode.Isolation(textValue(ir.Parameters["isolation"], "")))
	if err != nil {
		if errors.Is(err, sqlnode.ErrForbiddenTarget) {
			return nil, fmt.Errorf("node %q: %w", ir.Name, err)
		}
		return nil, fmt.Errorf("node %q: %w", ir.Name, sqlnode.Sanitize(err))
	}
	request.OpenTransaction(openTransaction{Shared: shared, limit: time.Duration(limit * float64(time.Second))})
	return workflow.NodeOutput{[]workflow.Item{}, passItems(input["main"])}, nil
}

// openTransaction is a transaction as the runner sees it.
type openTransaction struct {
	*sqlnode.Shared
	limit time.Duration
}

func (transaction openTransaction) TimeLimit() time.Duration { return transaction.limit }

func (transaction openTransaction) Commit() error {
	if err := transaction.Shared.Commit(); err != nil {
		return sqlnode.Sanitize(err)
	}
	return nil
}

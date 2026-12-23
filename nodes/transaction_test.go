package nodes_test

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
	"github.com/kilaslab/kilas-flow/internal/sqlnode"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// transactionBench is a database a transaction is tried on.
type transactionBench struct {
	t          *testing.T
	database   string
	nodeType   string
	driver     sqlnode.Driver
	guard      sqlnode.Guard
	resolver   manyCredentials
	table      string
	catalog    *node.Registry
	executors  *engine.Registry
	bind       func(int) string
	lockedRead string
}

type manyCredentials map[string]engine.Credential

func (credentials manyCredentials) ResolveCredential(_ context.Context, id string) (engine.Credential, error) {
	credential, found := credentials[id]
	if !found {
		return engine.Credential{}, fmt.Errorf("credential %q not found", id)
	}
	return credential, nil
}

// onEachDatabase runs a test on SQLite, and on PostgreSQL and MySQL where the
// environment names one.
func onEachDatabase(t *testing.T, test func(t *testing.T, bench *transactionBench)) {
	t.Helper()
	question := func(int) string { return "?" }
	for _, database := range []string{"sqlite", "postgres", "mysql"} {
		t.Run(database, func(t *testing.T) {
			bench := &transactionBench{t: t, database: database, bind: question, resolver: manyCredentials{}}
			policy := safehttp.Policy{}
			if database == "sqlite" {
				bench.driver, bench.nodeType = sqlnode.DriverSQLite, nodes.SQLiteNodeType
				credential := sqliteCredential(filepath.Join(t.TempDir(), "shop.db")).credential
				bench.resolver["cred-db"] = credential
			} else {
				live := liveDrivers[database]
				credential := liveCredential(t, live.env, live.credential).credential
				bench.driver, bench.nodeType, bench.bind = live.driver, live.nodeType, live.bind
				bench.lockedRead = " FOR UPDATE"
				bench.resolver["cred-db"] = credential
				policy.AllowedPrivateEndpoints = []string{credential.Fields["host"] + ":" + credential.Fields["port"]}
			}
			pool := sqlnode.NewPool(4, 0)
			t.Cleanup(pool.Close)
			bench.guard = sqlnode.Guard{Pool: pool, Policy: policy, SQLite: sqlnode.SQLiteFiles{Unconfined: true}}
			bench.catalog = node.NewRegistry()
			if err := nodes.RegisterAll(bench.catalog); err != nil {
				t.Fatalf("RegisterAll() error = %v", err)
			}
			bench.executors = engine.NewRegistry()
			if err := nodes.RegisterExecutors(bench.executors, localPolicy(), bench.guard, nil, nil, nil); err != nil {
				t.Fatalf("RegisterExecutors() error = %v", err)
			}
			bench.table = "tx_accounts"
			bench.sql("DROP TABLE IF EXISTS " + bench.table)
			engineSuffix := map[string]string{"mysql": " ENGINE=InnoDB"}[database]
			bench.sql("CREATE TABLE " + bench.table + " (id int PRIMARY KEY, balance int NOT NULL)" + engineSuffix)
			t.Cleanup(func() { bench.sql("DROP TABLE IF EXISTS " + bench.table) })
			bench.sql("INSERT INTO " + bench.table + " VALUES (1, 100), (2, 0)")
			test(t, bench)
		})
	}
}

func (bench *transactionBench) sql(statement string) {
	bench.t.Helper()
	connection, err := sqlnode.Open(context.Background(), bench.driver, bench.resolver["cred-db"].Fields, bench.guard)
	if err != nil {
		bench.t.Fatalf("open: %v", err)
	}
	defer connection.Close()
	if _, err := connection.Execute(context.Background(), statement, nil, sqlnode.DefaultLimits()); err != nil {
		bench.t.Fatalf("%s: %v", statement, err)
	}
}

// balances is what is saved, as another client sees it.
func (bench *transactionBench) balances() string {
	bench.t.Helper()
	return bench.saved("SELECT id, balance FROM " + bench.table + " ORDER BY id")
}

func (bench *transactionBench) saved(query string) string {
	bench.t.Helper()
	connection, err := sqlnode.Open(context.Background(), bench.driver, bench.resolver["cred-db"].Fields, bench.guard)
	if err != nil {
		bench.t.Fatalf("open: %v", err)
	}
	defer connection.Close()
	result, err := connection.Query(context.Background(), query, nil, sqlnode.DefaultLimits())
	if err != nil {
		bench.t.Fatalf("read the balances: %v", err)
	}
	var said []string
	for _, row := range result.Rows {
		said = append(said, fmt.Sprintf("%v:%v", row["id"], row["balance"]))
	}
	return strings.Join(said, " ")
}

func (bench *transactionBench) transaction(settings map[string]any) workflow.Node {
	return workflow.Node{ID: "tx", Name: "Transfer", Type: nodes.TransactionNodeType, TypeVersion: workflow.V(1),
		Parameters: map[string]any{"database": bench.database}, Credentials: map[string]string{bench.database: "cred-db"}, Settings: settings}
}

func (bench *transactionBench) execute(id, statement string, parameters ...any) workflow.Node {
	return bench.databaseStep(id, map[string]any{"operation": "execute", "executeStatement": statement, "parameters": parameters})
}

func (bench *transactionBench) query(id, statement string, parameters ...any) workflow.Node {
	return bench.databaseStep(id, map[string]any{"operation": "query", "statement": statement, "parameters": parameters})
}

func (bench *transactionBench) databaseStep(id string, parameters map[string]any) workflow.Node {
	return workflow.Node{ID: id, Name: id, Type: bench.nodeType, TypeVersion: workflow.V(1), Parameters: parameters,
		Credentials: map[string]string{bench.database: "cred-db"}}
}

func plainNode(id, nodeType string, parameters map[string]any) workflow.Node {
	return workflow.Node{ID: id, Name: id, Type: nodeType, TypeVersion: workflow.V(1), Parameters: parameters}
}

// wired is a document of nodes and "source.port>target" connections.
func wired(nodes []workflow.Node, wires ...string) workflow.Document {
	document := workflow.Document{ID: "wf-tx", SchemaVersion: workflow.CurrentSchemaVersion, Name: "Transaction", Nodes: nodes, Settings: map[string]any{}}
	for index, wire := range wires {
		source, target, _ := strings.Cut(wire, ">")
		id, port, found := strings.Cut(source, ".")
		if !found {
			port = "main"
		}
		document.Connections = append(document.Connections, workflow.Connection{ID: fmt.Sprintf("c%d", index), Kind: workflow.ConnectionMain,
			Source: workflow.Endpoint{NodeID: id, Port: port}, Target: workflow.Endpoint{NodeID: target, Port: "main"}})
	}
	return document
}

func (bench *transactionBench) run(ctx context.Context, document workflow.Document, items ...map[string]any) (engine.Result, error) {
	bench.t.Helper()
	ir, err := workflow.Compile(document, bench.catalog)
	if err != nil {
		bench.t.Fatalf("Compile() error = %v", err)
	}
	input := workflow.Item{JSON: map[string]any{}}
	if len(items) > 0 {
		input.JSON = items[0]
	}
	return engine.NewRunner(bench.executors).Run(ctx, ir, engine.Request{Input: input, Credentials: bench.resolver, Execution: engine.ExecutionContext{ID: "exec-tx", TenantID: "acme"}})
}

func lastOutput(result engine.Result, nodeID string, port int) []workflow.Item {
	for index := len(result.NodeRuns) - 1; index >= 0; index-- {
		if run := result.NodeRuns[index]; run.NodeID == nodeID && !run.Skipped && port < len(run.Output) {
			return run.Output[port]
		}
	}
	return nil
}

var trigger = plainNode("start", "kilasflow.manual", nil)

func TestATransactionSavesAllItsStepsOrNone(t *testing.T) {
	onEachDatabase(t, func(t *testing.T, bench *transactionBench) {
		take := bench.execute("take", "UPDATE tx_accounts SET balance = balance - 30 WHERE id = 1")
		give := bench.execute("give", "UPDATE tx_accounts SET balance = balance + 30 WHERE id = 2")
		after := plainNode("after", "kilasflow.noOp", nil)
		wires := []string{"start>tx", "tx.loop>take", "take>give", "give>tx", "tx.done>after"}

		result, err := bench.run(context.Background(), wired([]workflow.Node{trigger, bench.transaction(nil), take, give, after}, wires...))
		if err != nil {
			t.Fatalf("Run() error = %v", err)
		}
		if got := bench.balances(); got != "1:70 2:30" {
			t.Errorf("after a transfer the balances are %s", got)
		}
		if items := lastOutput(result, "after", 0); len(items) != 1 || items[0].JSON["rowsAffected"] != float64(1) {
			t.Errorf("the node after the transaction got %v, want what the last step returned", items)
		}

		// The second account is not there any more: the row already exists.
		broken := bench.execute("give", "INSERT INTO tx_accounts VALUES (2, 30)")
		result, err = bench.run(context.Background(), wired([]workflow.Node{trigger, bench.transaction(nil), take, broken, after}, wires...))
		if err == nil || !strings.Contains(err.Error(), "the transaction was rolled back") || !strings.Contains(err.Error(), `node "give"`) {
			t.Errorf("Run() error = %v, want it to say that the transaction was rolled back and which step failed", err)
		}
		if got := bench.balances(); got != "1:70 2:30" {
			t.Errorf("after a transfer that failed the balances are %s", got)
		}
		if items := lastOutput(result, "after", 0); len(items) != 0 {
			t.Errorf("the node after a failed transaction got %v", items)
		}

		// With its On Error set, the failure leaves on the error output, with
		// what the database said and the items the transaction was given.
		failed := plainNode("failed", "kilasflow.noOp", nil)
		result, err = bench.run(context.Background(), wired([]workflow.Node{trigger,
			bench.transaction(map[string]any{"onError": "continueErrorOutput"}), take, broken, after, failed}, append(wires, "tx.error>failed")...))
		if err != nil {
			t.Fatalf("Run() error = %v", err)
		}
		items := lastOutput(result, "failed", 0)
		if len(items) != 1 {
			t.Fatalf("the error output carried %v", items)
		}
		said, _ := items[0].JSON["error"].(map[string]any)
		if message, _ := said["message"].(string); !strings.Contains(message, "rolled back") || (bench.database != "sqlite" && said["code"] == nil) {
			t.Errorf("the error item says %v", items[0].JSON)
		}
		if got := bench.balances(); got != "1:70 2:30" {
			t.Errorf("after a failure that was handled the balances are %s", got)
		}
		if ran := lastOutput(result, "after", 0); len(ran) != 0 {
			t.Errorf("the saved output carried %v after a rollback", ran)
		}
	})
}

// A step whose own setting says to go on takes back what it did itself, and
// the others are still saved. PostgreSQL would refuse every later statement.
func TestAStepThatMayFailDoesNotSpoilTheTransaction(t *testing.T) {
	onEachDatabase(t, func(t *testing.T, bench *transactionBench) {
		take := bench.execute("take", "UPDATE tx_accounts SET balance = 1 WHERE id = 1")
		may := bench.databaseStep("may", map[string]any{"operation": "transaction",
			"statements": `[{"sql":"UPDATE tx_accounts SET balance = 77 WHERE id = 2"},{"sql":"INSERT INTO tx_accounts VALUES (1, 5)"}]`})
		may.Settings = map[string]any{"onError": "continueRegularOutput"}
		read := bench.query("read", "SELECT balance FROM tx_accounts WHERE id = 1")
		last := bench.execute("last", "INSERT INTO tx_accounts VALUES (3, "+bench.bind(1)+")", map[string]any{"mode": "expression", "value": "{{ $json.balance + 1 }}"})
		_, err := bench.run(context.Background(), wired([]workflow.Node{trigger, bench.transaction(nil), take, may, read, last},
			"start>tx", "tx.loop>take", "take>may", "may>read", "read>last", "last>tx"))
		if err != nil {
			t.Fatalf("Run() error = %v", err)
		}
		if got := bench.balances(); got != "1:1 2:0 3:2" {
			t.Errorf("the balances are %s", got)
		}
	})
}

func TestStepsThatDoNotComeBackSaveNothing(t *testing.T) {
	onEachDatabase(t, func(t *testing.T, bench *transactionBench) {
		take := bench.execute("take", "UPDATE tx_accounts SET balance = 1 WHERE id = 1")
		nobody := bench.query("nobody", "SELECT id FROM tx_accounts WHERE id = 99")
		_, err := bench.run(context.Background(), wired([]workflow.Node{trigger, bench.transaction(nil), take, nobody},
			"start>tx", "tx.loop>take", "take>nobody", "nobody>tx"))
		if err == nil || !strings.Contains(err.Error(), "did not come back") {
			t.Errorf("Run() error = %v", err)
		}
		if got := bench.balances(); got != "1:100 2:0" {
			t.Errorf("the balances are %s", got)
		}
	})
}

// Each batch of a loop is a transaction of its own.
func TestATransactionInALoopIsOneForEachBatch(t *testing.T) {
	onEachDatabase(t, func(t *testing.T, bench *transactionBench) {
		list := plainNode("list", "kilasflow.splitOut", map[string]any{"fieldToSplitOut": "orders"})
		loop := plainNode("loop", nodes.LoopNodeType, nil)
		take := bench.execute("take", "UPDATE tx_accounts SET balance = balance - 1 WHERE id = 1")
		order := bench.execute("order", "INSERT INTO tx_accounts VALUES ("+bench.bind(1)+", 1)", map[string]any{"mode": "expression", "value": "{{ $('loop').item.json.orders }}"})
		_, err := bench.run(context.Background(), wired([]workflow.Node{trigger, list, loop,
			bench.transaction(map[string]any{"onError": "continueErrorOutput"}), take, order},
			"start>list", "list>loop", "loop.loop>tx", "tx.loop>take", "take>order", "order>tx", "tx.done>loop", "tx.error>loop"),
			map[string]any{"orders": []any{float64(10), float64(2), float64(11)}})
		if err != nil {
			t.Fatalf("Run() error = %v", err)
		}
		// Order 2 is taken, so its transaction alone is not saved.
		if got := bench.balances(); got != "1:98 2:0 10:1 11:1" {
			t.Errorf("the balances are %s", got)
		}
	})
}

// Two callers that read, decide and write in a transaction do so one after the
// other: the last pieces are sold once.
func TestTransactionsDoNotSellTheSamePieceTwice(t *testing.T) {
	onEachDatabase(t, func(t *testing.T, bench *transactionBench) {
		bench.sql("UPDATE tx_accounts SET balance = 5 WHERE id = 1")
		read := bench.query("read", "SELECT balance FROM tx_accounts WHERE id = 1"+bench.lockedRead)
		enough := plainNode("enough", "kilasflow.if", map[string]any{"conditions": map[string]any{"combinator": "and", "conditions": []any{map[string]any{
			"leftValue": map[string]any{"mode": "expression", "value": "{{ $json.balance }}"}, "rightValue": 0.0,
			"operator": map[string]any{"type": "number", "operation": "gt"}}}}})
		soldOut := plainNode("soldOut", nodes.StopAndErrorNodeType, map[string]any{"errorType": "errorMessage", "errorMessage": "sold out"})
		sell := bench.execute("sell", "UPDATE tx_accounts SET balance = "+bench.bind(1)+" WHERE id = 1", map[string]any{"mode": "expression", "value": "{{ $json.balance - 1 }}"})
		count := bench.execute("count", "UPDATE tx_accounts SET balance = balance + 1 WHERE id = 2")
		document := wired([]workflow.Node{trigger, bench.transaction(nil), read, enough, soldOut, sell, count},
			"start>tx", "tx.loop>read", "read>enough", "enough.true>sell", "enough.false>soldOut", "sell>count", "count>tx")

		var group sync.WaitGroup
		var mu sync.Mutex
		sold := 0
		for range 12 {
			group.Go(func() {
				_, err := bench.run(context.Background(), document)
				mu.Lock()
				defer mu.Unlock()
				if err == nil {
					sold++
				} else if !strings.Contains(err.Error(), "sold out") {
					t.Errorf("Run() error = %v", err)
				}
			})
		}
		group.Wait()
		if got := bench.balances(); got != "1:0 2:5" || sold != 5 {
			t.Errorf("sold %d pieces of 5, and the balances are %s", sold, got)
		}
	})
}

// A database node with another credential is not part of the transaction, and
// neither is one after it.
func TestOnlyTheSameCredentialTakesPart(t *testing.T) {
	onEachDatabase(t, func(t *testing.T, bench *transactionBench) {
		if bench.database == "sqlite" {
			t.Skip("one file has one writer at a time")
		}
		other := bench.resolver["cred-db"]
		other.ID, other.AllowedDomains = "cred-other", []string{other.Fields["host"]}
		bench.resolver["cred-other"] = other
		apart := bench.execute("apart", "UPDATE tx_accounts SET balance = 9 WHERE id = 2")
		apart.Credentials = map[string]string{bench.database: "cred-other"}
		take := bench.execute("take", "UPDATE tx_accounts SET balance = 1 WHERE id = 1")
		stop := bench.execute("stop", "INSERT INTO tx_accounts VALUES (1, 1)")
		_, err := bench.run(context.Background(), wired([]workflow.Node{trigger, bench.transaction(nil), take, apart, stop, bench.query("never", "SELECT 1 AS one")},
			"start>tx", "tx.loop>take", "take>apart", "apart>stop", "stop>tx", "tx.done>never"))
		if err == nil {
			t.Error("Run() succeeded")
		}
		if got := bench.balances(); got != "1:100 2:9" {
			t.Errorf("the balances are %s", got)
		}
	})
}

// A statement that would end the transaction behind its back.
func TestAStepCannotEndTheTransaction(t *testing.T) {
	onEachDatabase(t, func(t *testing.T, bench *transactionBench) {
		take := bench.execute("take", "UPDATE tx_accounts SET balance = 1 WHERE id = 1")
		for _, statement := range []string{"COMMIT", "ROLLBACK", "BEGIN", "SAVEPOINT x", "RELEASE SAVEPOINT kilasflow_step"} {
			_, err := bench.run(context.Background(), wired([]workflow.Node{trigger, bench.transaction(nil), take, bench.execute("end", statement)},
				"start>tx", "tx.loop>take", "take>end", "end>tx"))
			if err == nil || !strings.Contains(err.Error(), "rolled back") {
				t.Errorf("%s: Run() error = %v", statement, err)
			}
		}
		_, err := bench.run(context.Background(), wired([]workflow.Node{trigger, bench.transaction(nil), take, bench.execute("define", "CREATE TABLE tx_made (n int)")},
			"start>tx", "tx.loop>take", "take>define", "define>tx"))
		if bench.database == "mysql" {
			if err == nil || !strings.Contains(err.Error(), "changes the schema") {
				t.Errorf("Run() error = %v, want MySQL's schema change refused", err)
			}
			if got := bench.balances(); got != "1:100 2:0" {
				t.Errorf("the balances are %s", got)
			}
			return
		}
		bench.sql("DROP TABLE IF EXISTS tx_made")
		if got := bench.balances(); err != nil || got != "1:1 2:0" {
			t.Errorf("a table made in a transaction: %v, and the balances are %s", err, got)
		}
	})
}

func TestTheCompilerRefusesATransactionThatCannotKeepItsWord(t *testing.T) {
	bench := &transactionBench{t: t, database: "postgres", nodeType: nodes.PostgresNodeType}
	catalog := node.NewRegistry()
	if err := nodes.RegisterAll(catalog); err != nil {
		t.Fatalf("RegisterAll() error = %v", err)
	}
	step := bench.query("step", "SELECT 1")
	second := bench.transaction(nil)
	second.ID, second.Name = "tx2", "Second"
	for _, test := range []struct {
		name  string
		nodes []workflow.Node
		wires []string
		want  string
	}{
		{"no steps", nil, []string{"start>tx"}, "has no steps"},
		{"steps that never return", []workflow.Node{step}, []string{"start>tx", "tx.loop>step"}, "never ends"},
		{"a pause", []workflow.Node{plainNode("wait", nodes.WaitNodeType, map[string]any{"resume": "timeInterval", "amount": 1.0, "unit": "seconds"})},
			[]string{"start>tx", "tx.loop>wait", "wait>tx"}, "can pause the run"},
		{"an answer", []workflow.Node{plainNode("answer", nodes.RespondNodeType, nil)}, []string{"start>tx", "tx.loop>answer", "answer>tx"}, "before the transaction"},
		{"a transaction inside", []workflow.Node{second, step}, []string{"start>tx", "tx.loop>tx2", "tx2.loop>step", "step>tx2", "tx2.done>tx"}, "one cannot start inside another"},
		{"a step fed from outside", []workflow.Node{step, plainNode("before", "kilasflow.noOp", nil)},
			[]string{"start>before", "before>tx", "before>step", "tx.loop>step", "step>tx"}, "is outside it"},
		{"a step after the end", []workflow.Node{step}, []string{"start>tx", "tx.loop>step", "step>tx", "tx.done>step"}, "is outside it"},
	} {
		_, err := workflow.Compile(wired(append([]workflow.Node{trigger, bench.transaction(nil)}, test.nodes...), test.wires...), catalog)
		var refused *workflow.ValidationErrors
		if !errors.As(err, &refused) || !strings.Contains(err.Error(), test.want) {
			t.Errorf("%s: Compile() error = %v, want %q", test.name, err, test.want)
		}
	}
}

// shopStep is a database step as the current version of the node has it, which
// hands on an item also where no row matched.
func (bench *transactionBench) shopStep(id, statement string, parameters ...any) workflow.Node {
	switch {
	case bench.database != "sqlite":
		step := bench.databaseStep(id, map[string]any{"operation": "executeQuery", "query": statement, "queryParameters": parameters})
		step.TypeVersion = workflow.V(2)
		return step
	case strings.HasPrefix(statement, "SELECT") || strings.Contains(statement, "RETURNING"):
		return bench.query(id, statement, parameters...)
	default:
		return bench.execute(id, statement, parameters...)
	}
}

// The guide's own example: an order for a product that is sold out, or that does
// not exist, writes nothing, and of those who want the last piece one gets it.
func TestAnOrderForASoldOutProductWritesNothing(t *testing.T) {
	onEachDatabase(t, func(t *testing.T, bench *transactionBench) {
		bench.sql("DROP TABLE IF EXISTS tx_orders")
		bench.sql("DROP TABLE IF EXISTS tx_products")
		bench.sql("CREATE TABLE tx_products (id int PRIMARY KEY, stock int NOT NULL)")
		bench.sql("CREATE TABLE tx_orders (id int PRIMARY KEY, product_id int NOT NULL)")
		field := func(name string) map[string]any {
			return map[string]any{"mode": "expression", "value": "{{ $('start').item.json." + name + " }}"}
		}
		stock := func(operator string) workflow.Node {
			condition := map[string]any{
				"leftValue": map[string]any{"mode": "expression", "value": "{{ $json.stock }}"}, "rightValue": 0.0,
				"operator": map[string]any{"type": "number", "operation": operator},
			}
			return plainNode("left", "kilasflow.if", map[string]any{"conditions": map[string]any{"combinator": "and", "conditions": []any{condition}}})
		}
		soldOut := plainNode("soldOut", nodes.StopAndErrorNodeType, map[string]any{"errorType": "errorMessage", "errorMessage": "sold out"})
		order := bench.shopStep("order", "INSERT INTO tx_orders (id, product_id) VALUES ("+bench.bind(1)+", "+bench.bind(2)+")", field("order"), field("product"))
		read := bench.shopStep("read", "SELECT stock FROM tx_products WHERE id = "+bench.bind(1)+bench.lockedRead, field("product"))
		take := bench.shopStep("take", "UPDATE tx_products SET stock = stock - 1 WHERE id = "+bench.bind(1), field("product"))
		takeOne := bench.shopStep("take", "UPDATE tx_products SET stock = stock - 1 WHERE id = "+bench.bind(1)+" AND stock > 0 RETURNING stock", field("product"))
		examples := map[string]workflow.Document{
			"read, then take": wired([]workflow.Node{trigger, bench.transaction(nil), read, stock("gt"), soldOut, take, order},
				"start>tx", "tx.loop>read", "read>left", "left.true>take", "left.false>soldOut", "take>order", "order>tx"),
		}
		if bench.database != "mysql" {
			examples["ask and take"] = wired([]workflow.Node{trigger, bench.transaction(nil), takeOne, stock("exists"), soldOut, order},
				"start>tx", "tx.loop>take", "take>left", "left.true>order", "left.false>soldOut", "order>tx")
		}
		for name, document := range examples {
			t.Run(name, func(t *testing.T) {
				bench.sql("DELETE FROM tx_orders")
				bench.sql("DELETE FROM tx_products")
				bench.sql("INSERT INTO tx_products VALUES (1, 1), (2, 0)")
				for product, number := range map[int]int{2: 100, 3: 101} {
					if _, err := bench.run(context.Background(), document, map[string]any{"order": number, "product": product}); err == nil {
						t.Errorf("an order for product %d was accepted", product)
					}
				}
				var group sync.WaitGroup
				var sold atomic.Int32
				for number := range 8 {
					group.Go(func() {
						_, err := bench.run(context.Background(), document, map[string]any{"order": number, "product": 1})
						if err == nil {
							sold.Add(1)
						} else if !strings.Contains(err.Error(), "sold out") && !strings.Contains(err.Error(), "did not come back") {
							t.Errorf("Run() error = %v", err)
						}
					})
				}
				group.Wait()
				if got := bench.saved("SELECT count(*) AS id, (SELECT stock FROM tx_products WHERE id = 1) AS balance FROM tx_orders"); sold.Load() != 1 || got != "1:0" {
					t.Errorf("sold %d pieces of 1, and orders:stock is %s, want 1:0", sold.Load(), got)
				}
			})
		}
	})
}

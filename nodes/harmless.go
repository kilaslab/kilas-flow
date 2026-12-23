package nodes

import (
	"strings"

	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/sqlguard"
)

// harmless says which nodes change nothing outside their run, so that losing
// one that was running costs its caller a second request and nobody anything
// else (workflow.NodeDefinition.Harmless).
//
// A node that is not here may do anything: the run is stored before it starts.
// Adding one is a promise about every one of its configurations. A value that
// is an expression is not known before the node runs, and is not harmless.
var harmless = map[string]func(parameters map[string]any) bool{
	APIEndpointNodeType:     always,
	WebhookNodeType:         always,
	RespondNodeType:         always,
	StopAndErrorNodeType:    always,
	NoOpNodeType:            always,
	"kilasflow.set":         always,
	"kilasflow.if":          always,
	"kilasflow.merge":       always,
	SwitchNodeType:          always,
	FilterNodeType:          always,
	LimitNodeType:           always,
	LoopNodeType:            always,
	AggregateNodeType:       always,
	SplitOutNodeType:        always,
	SummarizeNodeType:       always,
	SortNodeType:            always,
	RenameKeysNodeType:      always,
	CompareDatasetsNodeType: always,
	DateTimeNodeType:        always,
	CryptoNodeType:          always,
	JWTNodeType:             always,
	HTMLNodeType:            always,
	XMLNodeType:             always,
	MarkdownNodeType:        always,
	// Code without a helper has nothing to reach the outside with, and without
	// the workflow's static data nothing to leave behind.
	JSCodeNodeType: func(parameters map[string]any) bool {
		source, ok := parameters["jsCode"].(string)
		return ok && !strings.Contains(source, "helpers") && !strings.Contains(source, "StaticData")
	},
	PostgresNodeType:  postgresOnlyReads,
	RedisNodeType:     operationIs(redisOperationGet, redisOperationInfo, redisOperationKeys, redisOperationLlen),
	DatastoreNodeType: operationIs(DatastoreOperationGet, DatastoreOperationIfExists, DatastoreOperationIfNotExists, DatastoreOperationListTables),
}

func always(map[string]any) bool { return true }

// operationIs is harmless for the operations named. One left out of the
// parameters is the node's default, which is not looked up here.
func operationIs(operations ...string) func(map[string]any) bool {
	return func(parameters map[string]any) bool {
		chosen, _ := parameters["operation"].(string)
		for _, operation := range operations {
			if chosen == operation {
				return true
			}
		}
		return false
	}
}

// asksFirst are the nodes that ask engine.Request.Effects themselves at the
// point where they know: Code before a helper sends or stores something, and
// SQL before a statement that may write.
var asksFirst = map[string]bool{JSCodeExecutorID: true, PostgresV2ExecutorID: true}

func markHarmless(definition node.Definition) node.Definition {
	definition.Harmless = harmless[definition.Type]
	definition.AsksFirst = asksFirst[definition.ExecutorID]
	definition.Answers = definition.Type == RespondNodeType
	return definition
}

func postgresOnlyReads(parameters map[string]any) bool {
	switch operation, _ := parameters["operation"].(string); operation {
	case PostgresOperationSelect:
		return true
	case PostgresOperationExecuteQuery, "":
		query, ok := parameters["query"].(string)
		return ok && !strings.Contains(query, "{{") && sqlguard.ReadsOnly(query)
	default:
		return false
	}
}

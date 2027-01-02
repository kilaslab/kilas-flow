package nodes

import (
	"github.com/kilaslab/kilas-flow/internal/node"
)

// harmless says which nodes change nothing outside their run, so that losing
// one that was running costs its caller a second request and nobody anything
// else (workflow.NodeDefinition.Harmless).
//
// A node that is not here may do anything: the run is stored before it starts.
// Adding one is a promise about every one of its configurations. A value that
// is an expression is not known before the node runs, and is not harmless.
var harmless = map[string]func(parameters map[string]any) bool{
	// A trigger hands on what its run was started with. The files that some fetch
	// first go through Request.Binaries, which asks before it stores one. The MCP
	// Server Trigger is missing because it runs tools.
	"kilasflow.manual":            always,
	ScheduleType:                  always,
	APIEndpointNodeType:           always,
	WebhookNodeType:               always,
	FormTriggerNodeType:           always,
	ChatTriggerNodeType:           always,
	ToolTriggerNodeType:           always,
	HostEventNodeType:             always,
	ErrorTriggerNodeType:          always,
	ExecuteWorkflowTriggerType:    always,
	TelegramTriggerNodeType:       always,
	SlackTriggerNodeType:          always,
	WhatsAppTriggerNodeType:       always,
	EmailReadImapNodeType:         always,
	GmailTriggerNodeType:          always,
	GoogleDriveTriggerNodeType:    always,
	GoogleSheetsTriggerNodeType:   always,
	GoogleCalendarTriggerNodeType: always,
	RssFeedReadTriggerNodeType:    always,
	KafkaTriggerNodeType:          always,
	RabbitMQTriggerNodeType:       always,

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
	// Its code reaches nothing but its items.
	PyCodeNodeType:    always,
	JWTNodeType:       always,
	HTMLNodeType:      always,
	XMLNodeType:       always,
	MarkdownNodeType:  always,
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
// SQL before a statement that may do more than read. Beforehand nobody knows,
// whatever their text looks like: a helper's name can be put together, and a
// view can call a function. So they are not harmless, and an answer that leaves
// one of them to run has the run stored first. For a Wait the engine asks, once
// there is memory to keep the run in: until then it can start again.
var asksFirst = map[string]bool{JSCodeExecutorID: true, PostgresV2ExecutorID: true, WaitExecutorID: true}

func markHarmless(definition node.Definition) node.Definition {
	definition.Harmless = harmless[definition.Type]
	definition.AsksFirst = asksFirst[definition.ExecutorID]
	definition.Answers = definition.Type == RespondNodeType
	return definition
}

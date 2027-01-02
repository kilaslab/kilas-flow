// Package nodes registers KilasFlow's built-in node definitions.
package nodes

import (
	"errors"

	"github.com/kilaslab/kilas-flow/internal/codingagent"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// CatalogueOption tells the built-in nodes what this server's operator decided,
// where a node is to be held to it when it is saved.
type CatalogueOption func(*catalogueSettings)

type catalogueSettings struct {
	// codingAgents is nil while no agent runs here, or its ceilings are not
	// known.
	codingAgents *codingagent.Ceilings
}

// WithCodingAgentCeilings holds the Coding Agent node to the operator's.
func WithCodingAgentCeilings(ceilings codingagent.Ceilings) CatalogueOption {
	return func(settings *catalogueSettings) { settings.codingAgents = &ceilings }
}

// RegisterAll installs the built-ins supported by the first graph slice.
// RegisterAll registers every node compiled into this binary.
//
// Order is deterministic and matters: built-ins register first and always win a
// collision, so a pack loaded afterwards can never displace one. Within this
// function the order is the literal order below, so two runs of the same binary
// produce the same catalogue — a catalogue that depended on map iteration or a
// directory listing would change between runs for no reason anyone could see.
func RegisterAll(registry *node.Registry, options ...CatalogueOption) error {
	var settings catalogueSettings
	for _, option := range options {
		option(&settings)
	}
	for _, definition := range []node.Definition{
		manualTrigger(),
		chatTrigger(),
		respondToChatNode(),
		setNode(),
		ifNode(),
		mergeNode(),
		httpRequestNode(),
		webhookTrigger(),
		apiEndpointTrigger(),
		formTrigger(),
		// The pages after a form trigger's own: n8n's Next Form Page and Form
		// Ending.
		formNode(),
		errorTriggerNode(),
		stopAndErrorNode(),
		executionDataNode(),
		// The workspace's own workflows and executions: n8n's "n8n" node,
		// turned inward.
		kilasFlowNode(),
		respondToWebhookNode(),
		sendEventNode(),
		scheduleTrigger(),
		hostEventTrigger(),
		toolTrigger(),
		postgresNode(),
		// Version 2 registers beside version 1, never over it: a workflow
		// authored against query/execute/transaction keeps running unchanged.
		postgresV2Node(),
		mysqlNode(),
		mysqlV2Node(),
		sqliteNode(),
		chatModelNode(),
		// One node type per provider, registered beside the generic one rather
		// than over it: an imported n8n workflow names a provider type, and a
		// saved workflow on the generic type keeps running unchanged.
		openAIChatModelNode(),
		openRouterChatModelNode(),
		// The providers that do not speak OpenAI's protocol as api.openai.com
		// does: Anthropic's Messages API, and Azure's deployments.
		anthropicChatModelNode(),
		azureOpenAIChatModelNode(),
		// Hugging Face's Inference Providers, through the router's
		// OpenAI-compatible chat completions.
		huggingFaceInferenceModelNode(),
		// The provider app nodes: a model named on the node itself rather than
		// wired in as a sub-node, which is the shape most imported templates
		// reach a model through.
		openAIAppNode(),
		googleGeminiAppNode(),
		memoryNode(),
		// The memories over a database or Redis the customer owns, in n8n's
		// shapes, and the node that reads and edits any memory directly.
		memoryPostgresChatNode(),
		memoryRedisChatNode(),
		memoryManagerNode(),
		httpToolNode(),
		agentNode(),
		chainLlmNode(),
		// The root chains: prompt assemblies over the same model port and
		// schema plumbing the Basic LLM Chain runs, each its own type because
		// an imported workflow names each one.
		informationExtractorNode(),
		textClassifierNode(),
		chainSummarizationNode(),
		chainSummarizationV2Node(),
		chainRetrievalQaNode(),
		sentimentAnalysisNode(),
		sentimentAnalysisV2Node(),
		calculatorNode(),
		calculatorToolNode(),
		thinkToolNode(),
		humanReviewNode(),
		agentToolNode(),
		modelSelectorNode(),
		wikipediaToolNode(),
		serpAPIToolNode(),
		codeToolNode(),
		mcpTriggerNode(),
		workflowToolNode(),
		outputParserNode(),
		mcpClientToolNode(),
		documentLoaderNode(),
		textSplitterNode(),
		characterTextSplitterNode(),
		tokenTextSplitterNode(),
		embeddingsNode(),
		extractFromFileNode(),
		vectorStorePGVectorNode(),
		vectorStorePineconeNode(),
		vectorStoreQdrantNode(),
		vectorStoreSupabaseNode(),
		vectorStoreToolNode(),
		retrieverVectorStoreNode(),
		googleDriveNode(),
		googleDriveTrigger(),
		gmailNode(),
		gmailTrigger(),
		googleSheetsNode(),
		googleSheetsTrigger(),
		// Airtable, under n8n's parameter names so an import runs unchanged.
		airtableNode(),
		googleCalendarNode(),
		googleCalendarTrigger(),
		googleDocsNode(),
		// Google Analytics 4 reports, under n8n's version 2 parameter keys.
		googleAnalyticsNode(),
		// Google Tasks, under n8n's parameter keys so an import runs unchanged.
		googleTasksNode(),
		// YouTube Data API v3, under n8n's resource, operation and parameter
		// names so an import runs unchanged.
		youTubeNode(),
		// The email pair: Send Email over SMTP and the IMAP trigger on the
		// leased poll framework. n8n's names, so an import maps by type.
		emailSendNode(),
		emailReadImapNode(),
		// Redis, under n8n's name and operations, behind the same guarded
		// dial the SQL and email nodes connect through.
		redisNode(),
		// The RSS pair: the read node and its feed trigger, both under n8n's
		// names so an import maps by type. The tool form registers with the
		// other tool forms, after the bases.
		rssFeedReadNode(),
		rssFeedReadTriggerNode(),
		// A Kafka topic, consumed for as long as the workflow is active, under
		// n8n's parameter names.
		kafkaTriggerNode(),
		// A message broker's queue, consumed for as long as the workflow is
		// active, under n8n's parameter names.
		rabbitMQTriggerNode(),
		// OpenWeatherMap, under n8n's parameter names and defaults so an
		// import runs unchanged.
		openWeatherMapNode(),
		// Hacker News through its public search API, under n8n's parameter
		// names and defaults so an import runs unchanged.
		hackerNewsNode(),
		// The chat-ops nodes, under n8n's parameter names so an import runs
		// unchanged: Slack, Discord, WhatsApp Business Cloud, and the two
		// triggers that verify their sender before anything runs.
		slackNode(),
		slackTrigger(),
		discordNode(),
		whatsAppNode(),
		whatsAppTrigger(),
		// WordPress posts and pages, under n8n's parameter names so an import
		// runs unchanged.
		wordPressNode(),
		// Outlook mail through Microsoft Graph, under n8n's parameter names so
		// an import runs unchanged.
		microsoftOutlookNode(),
		microsoftExcelNode(),
		// Reddit posts, comments, subreddits, users and the profile, under
		// n8n's parameter names.
		redditNode(),
		// Notion pages, databases and blocks, under n8n's parameter names.
		notionNode(),
		// LinkedIn posts, under n8n's parameter names.
		linkedInNode(),
		// APITemplate.io images and PDFs, under n8n's parameter names.
		apiTemplateIoNode(),
		// GitHub issues, files, releases, reviews and repositories, under
		// n8n's parameter names so an import runs unchanged.
		gitHubNode(),
		// The rows of a Supabase table through the project's REST API, under
		// n8n's parameter names so an import runs unchanged.
		supabaseNode(),
		// The Facebook Graph API, n8n's generic Graph request node under its
		// own parameter names, with the access token credential n8n names.
		facebookGraphAPINode(),
		codeNode(),
		stickyNoteNode(),
		loopNode(),
		transactionNode(),
		telegramTrigger(),
		switchNode(),
		filterNode(),
		limitNode(),
		noOpNode(),
		aggregateNode(),
		splitOutNode(),
		sortNode(),
		summarizeNode(),
		removeDuplicatesNode(),
		renameKeysNode(),
		compareDatasetsNode(),
		cryptoNode(),
		jwtNode(),
		xmlConvertNode(),
		markdownNode(),
		compressionNode(),
		htmlNode(),
		convertToFileNode(),
		// Files on the server's disk, one folder per tenant under files.root,
		// off unless the operator sets it. n8n's parameter names.
		readWriteFileNode(),
		editImageNode(),
		dateTimeNode(),
		datastoreNode(),
		datastoreToolNode(),
		waitNode(),
		executeWorkflowNode(),
		executeWorkflowTrigger(),
		foreignCodeNode(),
		jsCodeNode(),
		pyCodeNode(),
		// Claude Code or OpenCode on a folder, off unless the operator says
		// where they run.
		codingAgentNode(settings.codingAgents),
		executeCommandNode(),
		agentSkillNode(),
	} {
		if err := registry.Register(markHarmless(definition)); err != nil {
			return err
		}
	}
	// The embeddings providers with APIs of their own (embeddings_native.go),
	// one node type each, in the table's order.
	for _, definition := range ProviderEmbeddingsNodes() {
		if err := registry.Register(definition); err != nil {
			return err
		}
	}
	// The Cohere reranker a vector store reranks its matches with
	// (reranker_cohere.go).
	if err := registry.Register(rerankerCohereNode()); err != nil {
		return err
	}
	// The import placeholder is registered once per port arity; see
	// UnsupportedArities for why one definition cannot cover them all.
	for _, arity := range UnsupportedArities {
		if err := registry.Register(unsupportedNode(arity)); err != nil {
			return err
		}
	}
	// After every base they derive from; a pack's forms are registered by
	// RegisterPackToolForms once the packs are loaded.
	return registerToolForms(registry, false)
}

func manualTrigger() node.Definition {
	return node.Definition{
		Type:           "kilasflow.manual",
		Group:          []node.NodeGroup{node.GroupTrigger},
		Icon:           &node.NodeIcon{Light: "builtin:mouse-pointer-click"},
		IconColor:      "#6366f1",
		Version:        workflow.V(1),
		DisplayName:    "Manual Trigger",
		Description:    "Starts the workflow when you run it by hand.",
		Category:       "Triggers",
		Outputs:        mainOutput(),
		SharedSettings: sharedSettings(),
		ExecutorID:     "core.manual",
	}
}

func embeddingsNode() node.Definition {
	return EmbeddingsNode("")
}

func setNode() node.Definition {
	return node.Definition{
		Type:        "kilasflow.set",
		Group:       []node.NodeGroup{node.GroupTransform},
		Icon:        &node.NodeIcon{Light: "builtin:pencil"},
		IconColor:   "#0ea5e9",
		Subtitle:    "{{ $parameter.mode }}",
		Version:     workflow.V(1),
		DisplayName: "Set",
		Description: "Adds or replaces fields on every incoming item.",
		Category:    "Core",
		Inputs:      mainInput(),
		Outputs:     mainOutput(),
		Parameters: []node.PropertyDefinition{
			{
				Key: "mode", Label: "Mode", Kind: node.PropertyOptions, Default: "manual",
				Options: []node.PropertyOption{
					{Label: "Manual mapping", Value: "manual"},
					{Label: "JSON", Value: "raw"},
				},
				Description: "Set fields one at a time, or replace the whole item with a JSON object.",
			},
			{
				Key: "assignments", Label: "Fields to set", Kind: node.PropertyAssignments, Required: true,
				Description: "The fields to add to every item, in order, each with its own type. " +
					"A field set twice takes the value of the later row. A name with {{ }} in it is an expression.",
				Initial:     map[string]any{"assignments": []any{map[string]any{"id": "row-0", "name": "", "type": "string", "value": ""}}},
				VisibleWhen: []node.VisibilityCondition{{Key: "mode", Equals: "manual"}},
			},
			{
				Key: "jsonOutput", Label: "JSON", Kind: node.PropertyJSON, Required: true,
				Description: "The whole output item, as a JSON object. Supports expressions.",
				TypeOptions: &node.TypeOptions{Rows: 6},
				VisibleWhen: []node.VisibilityCondition{{Key: "mode", Equals: "raw"}},
			},
			{
				Key: "include", Label: "Input fields to include", Kind: node.PropertyOptions, Default: "all",
				Options: []node.PropertyOption{
					{Label: "All input fields", Value: "all"},
					{Label: "No input fields", Value: "none"},
					{Label: "Selected input fields", Value: "selected"},
					{Label: "All input fields except", Value: "except"},
				},
				Description: "Which of the incoming item's own fields survive into the output.",
			},
			{
				Key: "includeFields", Label: "Fields to include", Kind: node.PropertyString,
				TypeOptions: &node.TypeOptions{FieldNames: node.FieldNamesList},
				Description: "Comma-separated field names to keep from the incoming item.",
				VisibleWhen: []node.VisibilityCondition{{Key: "include", Equals: "selected"}},
			},
			{
				Key: "excludeFields", Label: "Fields to exclude", Kind: node.PropertyString,
				TypeOptions: &node.TypeOptions{FieldNames: node.FieldNamesList},
				Description: "Comma-separated field names to drop from the incoming item.",
				VisibleWhen: []node.VisibilityCondition{{Key: "include", Equals: "except"}},
			},
			{
				Key: "duplicateItem", Label: "Duplicate item", Kind: node.PropertyBoolean, Default: false,
				Description: "Emit each incoming item several times. Useful for testing; it multiplies everything downstream.",
			},
			{
				Key: "duplicateCount", Label: "Duplicate count", Kind: node.PropertyNumber, Default: 1,
				VisibleWhen: []node.VisibilityCondition{{Key: "duplicateItem", Equals: true}},
			},
			{
				Key: "options", Label: "Options", Kind: node.PropertyCollection,
				Fields: []node.PropertyDefinition{
					{
						Key: "dotNotation", Label: "Support dot notation", Kind: node.PropertyBoolean, Default: true,
						Description: "On, a field named `a.b` writes `{\"a\": {\"b\": …}}`. `items[0].price` writes into a list. Off, it writes a field with that very name.",
					},
					{
						Key: "ignoreConversionErrors", Label: "Ignore type conversion errors", Kind: node.PropertyBoolean, Default: false,
						Description: "Keep a value that does not match its declared type instead of failing the node.",
					},
					{
						Key: "includeBinary", Label: "Include binary file", Kind: node.PropertyBoolean, Default: true,
						Description: "Carry the incoming item's attachments through.",
					},
					{
						Key: "stripBinary", Label: "Strip binary file", Kind: node.PropertyBoolean, Default: false,
						Description: "Drop the incoming item's attachments.",
					},
				},
			},
		},
		SharedSettings: settingsSince020("A switch set to a text counts as not set, a field inside another one, such as address.city, is neither kept nor left out by its name, and a field named items[0].price is written under that name, not into a list."),
		ExecutorID:     "core.set",
		Validate:       validateSetConfiguration,
		ValidateNew:    setDuplicates,
	}
}

func ifNode() node.Definition {
	return node.Definition{
		Type:        "kilasflow.if",
		Group:       []node.NodeGroup{node.GroupTransform},
		Icon:        &node.NodeIcon{Light: "builtin:git-branch"},
		IconColor:   "#f59e0b",
		Version:     workflow.V(1),
		DisplayName: "IF",
		Description: "Routes items to the true or false branch.",
		Category:    "Core",
		Inputs:      mainInput(),
		Outputs: []workflow.Port{
			{Name: "true", Kind: workflow.ConnectionMain},
			{Name: "false", Kind: workflow.ConnectionMain},
		},
		FailedItemOutput: "false",
		Parameters: []node.PropertyDefinition{{
			Key: "conditions", Label: "Conditions", Kind: node.PropertyConditions, Required: true,
			Description: "Conditions evaluated for each incoming item.",
			Initial:     oneBlankCondition(),
		}},
		SharedSettings: settingsSince020(comparedBefore020),
		ExecutorID:     "core.if",
		Validate:       validateIFConfiguration,
	}
}

func mergeNode() node.Definition {
	// Where items are made of several, and where that is by a match.
	combining := []node.VisibilityCondition{
		{Key: "mode", Equals: MergeByFields}, {Key: "mode", Equals: MergeByPosition}, {Key: "mode", Equals: MergeCombineAll},
	}
	paired := []node.VisibilityCondition{
		{Key: "mode", Equals: MergeByFields}, {Key: "joinMode", Equals: "keepMatches"}, {Key: "joinMode", Equals: "keepEverything"},
		{Key: "joinMode", Equals: "enrichInput1"}, {Key: "joinMode", Equals: "enrichInput2"},
	}
	return node.Definition{
		Type:        "kilasflow.merge",
		Group:       []node.NodeGroup{node.GroupTransform},
		Icon:        &node.NodeIcon{Light: "builtin:git-merge"},
		IconColor:   "#f59e0b",
		Subtitle:    "{{ $parameter.mode }}",
		Version:     workflow.V(1),
		DisplayName: "Merge",
		Description: "Combines several item streams.",
		Category:    "Core",
		// Two is what an unconfigured Merge shows. The real count comes from
		// `numberInputs` through PortsFor, because a fixed pair cannot import a
		// workflow that merged three streams.
		Inputs: []workflow.Port{
			{Name: "input1", DisplayName: "Input 1", Kind: workflow.ConnectionMain},
			{Name: "input2", DisplayName: "Input 2", Kind: workflow.ConnectionMain},
		},
		Outputs: mainOutput(),
		Parameters: []node.PropertyDefinition{
			{
				Key: "mode", Label: "Mode", Kind: node.PropertyOptions, Required: true, Default: MergeAppend,
				Options: []node.PropertyOption{
					{Label: "Append", Value: MergeAppend},
					{Label: "Combine by matching fields", Value: MergeByFields},
					{Label: "Combine by position", Value: MergeByPosition},
					{Label: "Combine all (cross join)", Value: MergeCombineAll},
					{Label: "Choose branch", Value: MergeChooseBranch},
				},
			},
			{
				Key: "numberInputs", Label: "Number of inputs", Kind: node.PropertyNumber, Default: 2,
				Description: "How many streams this node takes. Changing it changes the node's input ports.",
			},
			{
				Key: "fieldsToMatch", Label: "Fields to match", Kind: node.PropertyString,
				TypeOptions: &node.TypeOptions{FieldNames: node.FieldNamesList},
				Description: "Comma-separated field names that must be equal for two items to combine.",
				VisibleWhen: []node.VisibilityCondition{{Key: "mode", Equals: MergeByFields}},
			},
			{
				Key: "fieldsInInput2", Label: "Fields in Input 2", Kind: node.PropertyString,
				TypeOptions: &node.TypeOptions{FieldNames: node.FieldNamesList},
				Description: "What Input 2 calls these fields, in the same order, such as user_id where Input 1 has id. Left empty, they have the same names.",
				VisibleWhen: []node.VisibilityCondition{{Key: "mode", Equals: MergeByFields}},
			},
			{
				Key: "fuzzyCompare", Label: "Compare loosely", Kind: node.PropertyBoolean, Default: false,
				Description: "Take the number 1 and the text \"1\" for the same, and true and \"true\".",
				VisibleWhen: []node.VisibilityCondition{{Key: "mode", Equals: MergeByFields}},
			},
			{
				Key: "joinMode", Label: "Output type", Kind: node.PropertyOptions, Default: "keepMatches",
				Options: []node.PropertyOption{
					{Label: "Keep matches", Value: "keepMatches"},
					{Label: "Keep everything", Value: "keepEverything"},
					{Label: "Enrich Input 1", Value: "enrichInput1"},
					{Label: "Enrich Input 2", Value: "enrichInput2"},
					{Label: "Keep non-matches", Value: "keepNonMatches"},
				},
				VisibleWhen: []node.VisibilityCondition{{Key: "mode", Equals: MergeByFields}},
			},
			{
				Key: "outputDataFrom", Label: "Output data from", Kind: node.PropertyOptions, Default: "both",
				Options: []node.PropertyOption{
					{Label: "Both inputs", Value: "both"},
					{Label: "Input 1", Value: "input1"},
					{Label: "Input 2", Value: "input2"},
				},
				Description: "Whose items pass. With one input its items stay as they are: those with a match in the other, or those without.",
				VisibleWhen: []node.VisibilityCondition{
					{Key: "mode", Equals: MergeByFields},
					{Key: "joinMode", Equals: "keepMatches"}, {Key: "joinMode", Equals: "keepNonMatches"},
				},
			},
			{
				Key: "markSource", Label: "Say where an item is from", Kind: node.PropertyBoolean, Default: true,
				Description: "Add a field _source to each item, with input1 or input2 in it.",
				VisibleWhen: []node.VisibilityCondition{
					{Key: "mode", Equals: MergeByFields}, {Key: "joinMode", Equals: "keepNonMatches"}, {Key: "outputDataFrom", Equals: "both"},
				},
			},
			{
				Key: "multipleMatches", Label: "Multiple matches", Kind: node.PropertyOptions, Default: MergeAllMatches,
				Options: []node.PropertyOption{
					{Label: "Include all matches", Value: MergeAllMatches},
					{Label: "Include first match only", Value: MergeFirstMatch},
					{Label: "Include last match only", Value: MergeLastMatch},
				},
				Description: "What an item of Input 1 gives that has several matches: an item for each, or one with the first or the last.",
				VisibleWhen: paired,
			},
			{
				Key: "matchesFirst", Label: "Matches first", Kind: node.PropertyBoolean, Default: true,
				Description: "Give the combined items first, in the order of input 1, and the items without a match after them. Off, each item stays in its place.",
				VisibleWhen: []node.VisibilityCondition{
					{Key: "mode", Equals: MergeByFields},
					{Key: "joinMode", Equals: "keepEverything"}, {Key: "joinMode", Equals: "enrichInput1"}, {Key: "joinMode", Equals: "enrichInput2"},
				},
			},
			{
				Key: "includeUnpaired", Label: "Include unpaired items", Kind: node.PropertyBoolean, Default: false,
				Description: "Also passes on the items of a longer input that have no counterpart.",
				VisibleWhen: []node.VisibilityCondition{{Key: "mode", Equals: MergeByPosition}},
			},
			{
				Key: "clash", Label: "When both have the same field", Kind: node.PropertyOptions, Default: MergeClashUsual,
				Options: []node.PropertyOption{
					{Label: "Usual", Value: MergeClashUsual},
					{Label: "The first input's value stays", Value: MergeClashFirst},
					{Label: "The last input's value stays", Value: MergeClashLast},
					{Label: "Keep both, by the number of the input", Value: MergeClashSuffix},
				},
				Description: "Usual: the last input's value stays, and with Enrich Input 2 that of input 1. Keep both: every field gets the number of its input, such as name_1 and name_2.",
				VisibleWhen: combining,
			},
			{
				Key: "mergeNested", Label: "Merge nested fields", Kind: node.PropertyBoolean, Default: true,
				Description: "Where both have an object in the same field, merge the two objects too. Off, one of them stays whole.",
				VisibleWhen: combining,
			},
			{
				Key: "skipEmpty", Label: "Fill empty fields", Kind: node.PropertyBoolean, Default: false,
				Description: "Where the value that stays is null or an empty text, take the other input's.",
				VisibleWhen: combining,
			},
			{
				Key: "chooseBranch", Label: "Branch to keep", Kind: node.PropertyNumber, Default: 1,
				Description: "Which input's items to pass on, counting from 1.",
				VisibleWhen: []node.VisibilityCondition{{Key: "mode", Equals: MergeChooseBranch}},
			},
		},
		SharedSettings: settingsSince020("Where two items have an object of the same name, the later one replaces it. An item without a match keeps its place among the matches, and has no _source. Output data from counts for nothing."),
		ExecutorID:     "core.merge",
		Validate:       validateMergeConfiguration,
		ValidateNew: func(n workflow.Node) error {
			return errors.Join(validateNewMerge(n), takesNames("Fields to match", "fieldsToMatch", "mode", MergeByFields)(n),
				takesNames("Fields in Input 2", "fieldsInInput2", "mode", MergeByFields)(n))
		},
		PortsFor:          mergePorts,
		RequiredInputsFor: mergeRequiredInputs,
	}
}

func mainInput() []workflow.Port {
	return []workflow.Port{{Name: "main", Kind: workflow.ConnectionMain}}
}

func mainOutput() []workflow.Port {
	return []workflow.Port{{Name: "main", Kind: workflow.ConnectionMain}}
}

// legacyTimeoutKey is the parameter key the database, HTTP and Code nodes each
// used for their own timeout before it was found to collide with the shared
// setting of the same name.
const legacyTimeoutKey = "timeoutSeconds"

// timeoutParameter reads a node's own timeout parameter, falling back to the
// key it used to be stored under.
//
// The rename is deliberately not a stored-document migration: rewriting every
// saved workflow to correct a parameter name is a far larger and riskier change
// than reading both keys here. The new key wins whenever it is present, so a
// node the editor has saved since the rename means exactly what its form says —
// which also means an old document keeps its configured timeout until the first
// time someone saves that node, when the form's own value takes over.
func timeoutParameter(parameters map[string]any, key string) float64 {
	if value, found := parameters[key]; found && value != nil {
		return numberValue(value)
	}
	return numberValue(parameters[legacyTimeoutKey])
}

// settingsSince020 are the shared settings of a node whose results changed in
// 0.2.0. before says what they were. The last setting shows only on a node that
// has it: see workflow.OldResultsSetting.
func settingsSince020(before string) []node.PropertyDefinition {
	return append(sharedSettings(), node.OldResults(before))
}

// looseDates is what the steps that run JavaScript did before.
const looseDates = `Date reads a text that is no date, such as "0812-3456-7890", as some day.`

// nothingFound is what a search puts out without a result: nothing, which ends
// the branch, or an empty item on a node that keeps its old results.
func nothingFound(ir workflow.IRNode, item workflow.Item) []workflow.Item {
	if !workflow.KeepsOldResults(ir.Settings) {
		return nil
	}
	return []workflow.Item{{JSON: map[string]any{}, Paired: item.Paired}}
}

func sharedSettings() []node.PropertyDefinition {
	return []node.PropertyDefinition{
		{
			// The selector replaces the old boolean: a Settings tab that said
			// "Continue on Fail: Disabled" under a node whose failed items were
			// actually routing to an error branch described the opposite of what
			// the workflow did. The values are the runner's own mode strings, so
			// a document saved here reads back identically everywhere.
			Key: "onError", Label: "On error", Kind: node.PropertyOptions, Default: "stopWorkflow",
			Options: []node.PropertyOption{
				{Label: "Stop workflow", Value: "stopWorkflow"},
				{Label: "Continue (regular output)", Value: "continueRegularOutput"},
				{Label: "Continue (using error output)", Value: "continueErrorOutput"},
			},
			Description: "What happens when this node fails: stop the workflow, carry on with an error item in its place, or route the failed items to this node's Error output.",
		},
		{Key: "retryOnFail", Label: "Retry on fail", Kind: node.PropertyBoolean, Default: false},
		{Key: "timeoutSeconds", Label: "Timeout (seconds)", Kind: node.PropertyNumber, Default: 0},
		{
			Key: "maxTries", Label: "Maximum attempts", Kind: node.PropertyNumber, Default: 3,
			VisibleWhen: []node.VisibilityCondition{{Key: "retryOnFail", Equals: true}},
		},
		{
			// Non-zero by default on purpose. Without a delay, the first user
			// who ticks Retry on Fail against a rate-limited API sends every
			// attempt inside a millisecond, which turns one failing request
			// into a burst against an upstream that is already struggling.
			Key: "waitBetweenTries", Label: "Wait between attempts (ms)", Kind: node.PropertyNumber, Default: 1000,
			VisibleWhen: []node.VisibilityCondition{{Key: "retryOnFail", Equals: true}},
		},
		{
			Key: "alwaysOutputData", Label: "Always output data", Kind: node.PropertyBoolean, Default: false,
			Description: "Hand downstream nodes an empty item when this node produced none, so a branch that matched " +
				"nothing still runs — a filtered read with no rows still reaches a Respond to Webhook node.",
		},
	}
}

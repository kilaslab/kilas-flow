package nodes

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"strings"
	"time"

	"github.com/kilaslab/kilas-flow/internal/ai"
	"github.com/kilaslab/kilas-flow/internal/codingagent"
	"github.com/kilaslab/kilas-flow/internal/datastore"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/expression"
	"github.com/kilaslab/kilas-flow/internal/hostcommand"
	"github.com/kilaslab/kilas-flow/internal/jsrun"
	"github.com/kilaslab/kilas-flow/internal/property"
	"github.com/kilaslab/kilas-flow/internal/redisclient"
	"github.com/kilaslab/kilas-flow/internal/runcode"
	"github.com/kilaslab/kilas-flow/internal/runmemory"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
	"github.com/kilaslab/kilas-flow/internal/sqlnode"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// RegisterExecutors installs native implementations for the core definitions.
//
// The HTTP policy and the database guard are both deployment decisions: a
// hosted install must refuse private targets, while a self-hosted one may
// legitimately call services on its own network, and the guard carries the
// install's own database paths so a SQLite credential can never open them.
func RegisterExecutors(registry *engine.Registry, httpPolicy safehttp.Policy, databaseGuard sqlnode.Guard, agentRuntime ai.AgentRuntime, agentMemory ai.Memory, codeCompiler runcode.Compiler, options ...ExecutorOption) error {
	settings := executorSettings{databaseCeiling: sqlnode.DefaultCeiling(), vectorStore: NewDisabledVectorStore("")}
	for _, option := range options {
		option(&settings)
	}
	javaScript := jsCodeExecutorOf(settings, httpPolicy)
	// One agent executor, so a tool runs through the same code wherever it
	// is called from. Code Tools run on the Code node's own executor.
	agent := NewAgentExecutor(agentRuntime, httpPolicy, agentMemory, WithModelTimeoutCeiling(settings.modelTimeoutCeiling), WithDatastoreStore(datastoreStoreOf(settings.datastoreEngine)), WithAgentVectorStore(settings.vectorStore, NewEmbeddingsExecutor(httpPolicy, settings.vectorStore)), WithAgentSQLGuard(databaseGuard), WithAgentToolForms(settings.nodeCatalog, registry), WithAgentJavaScript(javaScript))
	// The root chains share one executor: they are five prompt assemblies over
	// the one model call, repair loop and event publisher. The Q&A chain's
	// retriever searches through the agent's store search, as the Vector
	// Store Tool does.
	rootChains := NewRootChainExecutor(httpPolicy, settings.modelTimeoutCeiling).withRetrieval(agent)
	for id, executor := range map[string]engine.Executor{
		"core.manual":                    engine.ExecutorFunc(executeManual),
		ChatTriggerExecutorID:            engine.ExecutorFunc(executeChatTrigger),
		DatastoreExecutorID:              datastoreExecutorOf(settings),
		DatastoreToolExecutorID:          datastoreToolExecutorOf(settings),
		"core.set":                       engine.ExecutorFunc(executeSet),
		"core.if":                        engine.ExecutorFunc(executeIF),
		"core.merge":                     engine.ExecutorFunc(executeMerge),
		HTTPExecutorID:                   NewHTTPExecutor(httpPolicy),
		WebhookExecutorID:                engine.ExecutorFunc(executeWebhook),
		ErrorTriggerExecutorID:           engine.ExecutorFunc(executeErrorTrigger),
		StopAndErrorExecutorID:           engine.ExecutorFunc(executeStopAndError),
		ExecutionDataExecutorID:          engine.ExecutorFunc(executeExecutionData),
		KilasFlowExecutorID:              engine.ExecutorFunc(executeKilasFlow),
		ScheduleExecutorID:               engine.ExecutorFunc(executeSchedule),
		HostEventExecutorID:              engine.ExecutorFunc(executeHostEvent),
		ToolTriggerExecutorID:            engine.ExecutorFunc(executeToolTrigger),
		RespondExecutorID:                engine.ExecutorFunc(executeRespond),
		PostgresExecutorID:               NewDatabaseExecutor(sqlnode.DriverPostgres, "postgres", databaseGuard, settings.databaseCeiling),
		PostgresV2ExecutorID:             NewPostgresV2Executor(databaseGuard, settings.databaseCeiling),
		MySQLExecutorID:                  NewDatabaseExecutor(sqlnode.DriverMySQL, "mysql", databaseGuard, settings.databaseCeiling),
		MySQLV2ExecutorID:                NewMySQLV2Executor(databaseGuard, settings.databaseCeiling),
		SQLiteExecutorID:                 NewDatabaseExecutor(sqlnode.DriverSQLite, "sqlite", databaseGuard, settings.databaseCeiling),
		ChatModelExecutorID:              engine.ExecutorFunc(executeChatModelNode),
		OpenAIChatModelExecutorID:        engine.ExecutorFunc(executeChatModelNode),
		OpenRouterChatModelExecutorID:    engine.ExecutorFunc(executeChatModelNode),
		AnthropicChatModelExecutorID:     engine.ExecutorFunc(executeChatModelNode),
		AzureOpenAIChatModelExecutorID:   engine.ExecutorFunc(executeChatModelNode),
		ProviderEmbeddingsExecutorID:     engine.ExecutorFunc(executeProviderEmbeddings),
		RerankerCohereExecutorID:         engine.ExecutorFunc(executeRerankerCohere),
		OpenAIAppExecutorID:              NewAppModelExecutor(openAIAppProvider(), httpPolicy, settings.modelTimeoutCeiling).withTools(agent),
		GoogleGeminiAppExecutorID:        NewAppModelExecutor(googleGeminiAppProvider(), httpPolicy, settings.modelTimeoutCeiling),
		MemoryExecutorID:                 engine.ExecutorFunc(executeMemory),
		MemoryPostgresChatExecutorID:     executeExternalMemory(memoryBackendPostgresChat, "postgres"),
		MemoryRedisChatExecutorID:        executeExternalMemory(memoryBackendRedisChat, RedisCredentialType),
		MemoryManagerExecutorID:          NewMemoryManagerExecutor(agentMemory, databaseGuard, httpPolicy),
		RespondToChatExecutorID:          NewRespondToChatExecutor(agentMemory, databaseGuard, httpPolicy),
		HTTPToolExecutorID:               engine.ExecutorFunc(executeHTTPTool),
		ToolFormExecutorID:               engine.ExecutorFunc(executeToolForm),
		AgentExecutorID:                  agent,
		ChainExecutorID:                  NewChainExecutor(httpPolicy, settings.modelTimeoutCeiling),
		InformationExtractorExecutorID:   engine.ExecutorFunc(rootChains.executeInformationExtractor),
		TextClassifierExecutorID:         engine.ExecutorFunc(rootChains.executeTextClassifier),
		ChainSummarizationExecutorID:     engine.ExecutorFunc(rootChains.executeChainSummarization),
		ChainSummarizationV2ExecutorID:   engine.ExecutorFunc(rootChains.executeChainSummarizationV2),
		ChainRetrievalQaExecutorID:       engine.ExecutorFunc(rootChains.executeChainRetrievalQa),
		SentimentAnalysisExecutorID:      engine.ExecutorFunc(rootChains.executeSentimentAnalysis),
		SentimentAnalysisV2ExecutorID:    engine.ExecutorFunc(rootChains.executeSentimentAnalysisV2),
		WorkflowToolExecutorID:           engine.ExecutorFunc(executeWorkflowTool),
		HumanReviewExecutorID:            engine.ExecutorFunc(executeHumanReview),
		AgentToolExecutorID:              engine.ExecutorFunc(executeAgentTool),
		ModelSelectorExecutorID:          engine.ExecutorFunc(executeModelSelector),
		CalculatorExecutorID:             engine.ExecutorFunc(executeCalculator),
		CalculatorToolExecutorID:         engine.ExecutorFunc(executeCalculatorTool),
		ThinkToolExecutorID:              engine.ExecutorFunc(executeThinkTool),
		WikipediaToolExecutorID:          engine.ExecutorFunc(executeWikipediaTool),
		SerpAPIToolExecutorID:            engine.ExecutorFunc(executeSerpAPITool),
		CodeToolExecutorID:               codeToolExecutor{javaScript: javaScript},
		MCPTriggerExecutorID:             mcpTriggerExecutor{agent: agent},
		OutputParserExecutorID:           engine.ExecutorFunc(executeOutputParser),
		EmbeddingsExecutorID:             NewEmbeddingsExecutor(httpPolicy, settings.vectorStore),
		VectorStoreExecutorID:            NewVectorStoreExecutor(settings.vectorStore).WithEmbedder(NewEmbeddingsExecutor(httpPolicy, settings.vectorStore)),
		DocumentLoaderExecutorID:         engine.ExecutorFunc(executeDocumentLoader),
		TextSplitterExecutorID:           engine.ExecutorFunc(executeTextSplitter),
		CharacterTextSplitterExecutorID:  engine.ExecutorFunc(executeCharacterTextSplitter),
		TokenTextSplitterExecutorID:      engine.ExecutorFunc(executeTokenTextSplitter),
		ExtractFromFileExecutorID:        engine.ExecutorFunc(executeExtractFromFile),
		VectorStorePGVectorExecutorID:    NewVectorStorePGVectorExecutor(NewEmbeddingsExecutor(httpPolicy, settings.vectorStore), databaseGuard),
		VectorStorePineconeExecutorID:    NewVectorStorePineconeExecutor(NewEmbeddingsExecutor(httpPolicy, settings.vectorStore), httpPolicy),
		VectorStoreQdrantExecutorID:      NewVectorStoreQdrantExecutor(NewEmbeddingsExecutor(httpPolicy, settings.vectorStore), httpPolicy),
		VectorStoreSupabaseExecutorID:    NewVectorStoreSupabaseExecutor(httpPolicy, NewEmbeddingsExecutor(httpPolicy, settings.vectorStore)),
		VectorStoreToolExecutorID:        engine.ExecutorFunc(executeVectorStoreTool),
		RetrieverVectorStoreExecutorID:   engine.ExecutorFunc(executeRetrieverVectorStore),
		GoogleDriveExecutorID:            NewGoogleDriveExecutor(httpPolicy),
		GoogleDriveTriggerExecutorID:     GoogleDriveTriggerExecutor{},
		GmailExecutorID:                  NewGmailExecutor(httpPolicy),
		GmailTriggerExecutorID:           NewGmailTriggerExecutor(httpPolicy),
		GoogleSheetsExecutorID:           NewGoogleSheetsExecutor(httpPolicy),
		GoogleSheetsTriggerExecutorID:    GoogleSheetsTriggerExecutor{},
		AirtableExecutorID:               NewAirtableExecutor(httpPolicy),
		GoogleCalendarExecutorID:         NewGoogleCalendarExecutor(httpPolicy),
		GoogleCalendarTriggerExecutorID:  GoogleCalendarTriggerExecutor{},
		GoogleDocsExecutorID:             NewGoogleDocsExecutor(httpPolicy),
		GoogleAnalyticsExecutorID:        NewGoogleAnalyticsExecutor(httpPolicy),
		GoogleTasksExecutorID:            NewGoogleTasksExecutor(httpPolicy),
		YouTubeExecutorID:                NewYouTubeExecutor(httpPolicy),
		EmailSendExecutorID:              NewEmailSendExecutor(httpPolicy),
		EmailReadImapExecutorID:          EmailReadImapTriggerExecutor{},
		RedisExecutorID:                  NewRedisExecutor(httpPolicy).WithPool(settings.redisPool),
		RssFeedReadExecutorID:            NewRSSFeedReadExecutor(httpPolicy),
		OpenWeatherMapExecutorID:         NewOpenWeatherMapExecutor(httpPolicy),
		HackerNewsExecutorID:             NewHackerNewsExecutor(httpPolicy),
		SlackExecutorID:                  NewSlackExecutor(httpPolicy),
		SlackTriggerExecutorID:           SlackTriggerExecutor{},
		DiscordExecutorID:                NewDiscordExecutor(httpPolicy),
		WhatsAppExecutorID:               NewWhatsAppExecutor(httpPolicy),
		WhatsAppTriggerExecutorID:        WhatsAppTriggerExecutor{},
		WordPressExecutorID:              NewWordPressExecutor(httpPolicy),
		MicrosoftOutlookExecutorID:       NewMicrosoftOutlookExecutor(httpPolicy),
		MicrosoftExcelExecutorID:         NewMicrosoftExcelExecutor(httpPolicy),
		RedditExecutorID:                 NewRedditExecutor(httpPolicy),
		NotionExecutorID:                 NewNotionExecutor(httpPolicy),
		LinkedInExecutorID:               NewLinkedInExecutor(httpPolicy),
		GitHubExecutorID:                 NewGitHubExecutor(httpPolicy),
		SupabaseExecutorID:               NewSupabaseExecutor(httpPolicy),
		FacebookGraphAPIExecutorID:       NewFacebookGraphAPIExecutor(httpPolicy),
		RssFeedReadTriggerExecutorID:     RSSFeedTriggerExecutor{},
		KafkaTriggerExecutorID:           KafkaTriggerExecutor{},
		RabbitMQTriggerExecutorID:        RabbitMQTriggerExecutor{},
		MCPClientToolExecutorID:          NewMCPClientToolExecutor(httpPolicy),
		CodeExecutorID:                   codeExecutorOf(codeCompiler, settings),
		LoopExecutorID:                   engine.ExecutorFunc(executeLoop),
		TransactionExecutorID:            transactionExecutor{guard: databaseGuard},
		StickyNoteExecutorID:             engine.ExecutorFunc(executeStickyNote),
		TelegramTriggerExecutorID:        NewTelegramTriggerExecutor(NewTelegramFileClient(httpPolicy)),
		SwitchExecutorID:                 engine.ExecutorFunc(executeSwitch),
		FilterExecutorID:                 engine.ExecutorFunc(executeFilter),
		LimitExecutorID:                  engine.ExecutorFunc(executeLimit),
		NoOpExecutorID:                   engine.ExecutorFunc(executeNoOp),
		AggregateExecutorID:              engine.ExecutorFunc(executeAggregate),
		SplitOutExecutorID:               engine.ExecutorFunc(executeSplitOut),
		SortExecutorID:                   sortExecutor{javaScript: javaScript},
		SummarizeExecutorID:              engine.ExecutorFunc(executeSummarize),
		RemoveDuplicatesExecutorID:       engine.ExecutorFunc(executeRemoveDuplicates),
		RenameKeysExecutorID:             engine.ExecutorFunc(executeRenameKeys),
		CompareDatasetsExecutorID:        engine.ExecutorFunc(executeCompareDatasets),
		CryptoExecutorID:                 engine.ExecutorFunc(executeCrypto),
		JWTExecutorID:                    engine.ExecutorFunc(executeJWT),
		XMLExecutorID:                    engine.ExecutorFunc(executeXML),
		MarkdownExecutorID:               engine.ExecutorFunc(executeMarkdown),
		SendEventExecutorID:              engine.ExecutorFunc(executeSendEvent),
		CompressionExecutorID:            engine.ExecutorFunc(executeCompression),
		HTMLExecutorID:                   engine.ExecutorFunc(executeHTML),
		ConvertToFileExecutorID:          engine.ExecutorFunc(executeConvertToFile),
		ReadWriteFileExecutorID:          NewReadWriteFileExecutor(settings.filesRoot, settings.filesMaxBytes),
		EditImageExecutorID:              engine.ExecutorFunc(executeEditImage),
		DateTimeExecutorID:               engine.ExecutorFunc(executeDateTime),
		WaitExecutorID:                   engine.ExecutorFunc(executeWait),
		FormExecutorID:                   engine.ExecutorFunc(executeForm),
		ExecuteWorkflowExecutorID:        engine.ExecutorFunc(executeExecuteWorkflow),
		ExecuteWorkflowTriggerExecutorID: engine.ExecutorFunc(executeExecuteWorkflowTrigger),
		JSCodeExecutorID:                 javaScript,
		CodingAgentExecutorID:            NewCodingAgentExecutor(settings.codingAgents, httpPolicy, agent),
		ExecuteCommandExecutorID:         NewExecuteCommandExecutor(settings.commands),
		AgentSkillExecutorID:             engine.ExecutorFunc(executeAgentSkill),
		ForeignCodeExecutorID:            foreignCodeExecutor{javaScript: javaScript},
		UnsupportedExecutorID:            engine.ExecutorFunc(executeUnsupported),

		// Hugging Face's router, over the OpenAI-compatible adapter.
		HuggingFaceInferenceModelExecutorID: engine.ExecutorFunc(executeChatModelNode),
		APITemplateIoExecutorID:             NewAPITemplateIoExecutor(httpPolicy),
	} {
		if err := registry.Register(id, executor); err != nil {
			return err
		}
	}
	return nil
}

// ExecutorOption carries a deployment decision only some executors need.
//
// Variadic rather than another positional parameter: the signature already
// carries six, every caller in the repository and every host embedding this
// package would have to be edited to pass a value most of them do not care
// about, and the next such decision would repeat the argument.
type ExecutorOption func(*executorSettings)

type executorSettings struct {
	databaseCeiling sqlnode.Ceiling
	// modelTimeoutCeiling is the longest any one chat model node may wait.
	// Zero leaves DefaultModelTimeoutCeiling in force.
	modelTimeoutCeiling time.Duration
	// vectorStore backs the embeddings and vector store nodes. It defaults
	// to the refusing store at construction, so a caller that never sets
	// one gets the documented failure rather than a nil dereference.
	vectorStore VectorStore
	// datastoreEngine backs the data-table node. Nil leaves the executor
	// refusing every run with the install message rather than dereferencing.
	datastoreEngine *datastore.Engine
	// codeArtifacts and codeModules are the Code node's caches: the compiled
	// Go artifacts and the machine code wazero translated them into. Both
	// default to per-process memory caches when a deployment does not supply
	// them, which is what this package did before they were configurable.
	codeArtifacts runcode.Cache
	codeModules   *runcode.ModuleCache
	// jsRunner runs the JavaScript Code node, and jsDisabled is why a
	// deployment turned it off. A nil runner means the shipped defaults, in
	// this process.
	jsRunner   jsrun.Engine
	jsDisabled string
	// nodeCatalog is where the agent finds a tool form's base node: its
	// executor and its credential order. Nil leaves tool forms refusing with
	// that reason.
	nodeCatalog workflow.Catalog
	// filesRoot is the directory the Read/Write Files from Disk node works
	// in, one folder per tenant, and filesMaxBytes the largest file it reads
	// or writes. An empty root leaves the node refusing every run.
	filesRoot     string
	filesMaxBytes int64
	// codingAgents runs the Coding Agent node's work. Nil leaves the node
	// refusing every run.
	codingAgents codingagent.Runner
	// commands runs the Execute Command node's programs. Nil leaves the node
	// refusing every run.
	commands *hostcommand.Runner
	// redisPool keeps the Redis node's connections open between runs. Nil
	// opens one for each run.
	redisPool *redisclient.Pool
}

// WithRedisPool keeps the Redis node's connections open between runs
// (sql.pool_connections). The PostgreSQL nodes' pool is part of their guard.
func WithRedisPool(pool *redisclient.Pool) ExecutorOption {
	return func(settings *executorSettings) { settings.redisPool = pool }
}

// WithNodeCatalog hands the agent the node catalogue it resolves a tool
// form's base node from. Pass the same registry the compiler uses; the agent
// narrows it to the running tenant.
func WithNodeCatalog(catalog workflow.Catalog) ExecutorOption {
	return func(settings *executorSettings) { settings.nodeCatalog = catalog }
}

// WithFilesRoot hands the Read/Write Files from Disk node the directory it
// may use (files.root) and the largest file it reads or writes
// (binary.max_bytes). Without it, or with an empty root, the node refuses.
func WithFilesRoot(root string, maxBytes int64) ExecutorOption {
	return func(settings *executorSettings) {
		settings.filesRoot = root
		settings.filesMaxBytes = maxBytes
	}
}

// WithJSRunner hands the JavaScript Code node the deployment's runtime, with
// the limits the operator configured: the server's worker pool, or a
// jsrun.Runner in this process.
func WithJSRunner(runner jsrun.Engine) ExecutorOption {
	return func(settings *executorSettings) { settings.jsRunner = runner }
}

// WithoutJavaScript turns the JavaScript Code node off: every run refuses
// with reason, which the node catalogue also shows.
func WithoutJavaScript(reason string) ExecutorOption {
	return func(settings *executorSettings) { settings.jsDisabled = reason }
}

// jsCodeExecutorOf binds the JavaScript Code node to the deployment's
// runtime, or to one with the shipped limits when it names none, and its
// helpers' requests to the deployment's egress policy.
func jsCodeExecutorOf(settings executorSettings, httpPolicy safehttp.Policy) *JSCodeExecutor {
	var runner jsrun.Engine = settings.jsRunner
	if runner == nil {
		runner = defaultJSRunner()
	}
	if settings.nodeCatalog != nil {
		runner = tenantScripts{engine: runner, catalog: settings.nodeCatalog}
	}
	return &JSCodeExecutor{runner: runner, http: newCodeHTTP(httpPolicy), disabled: settings.jsDisabled}
}

// WithCodeCaches hands the Code node the caches the deployment built.
//
// They are the difference between a restart costing a recompilation and
// costing nothing: the artifact cache is what survived the toolchain the
// deployment may no longer have, and the module cache is what stops wazero
// translating the same module once per item. Both are optional, and an
// executor built without them behaves exactly as it did before this option
// existed.
func WithCodeCaches(artifacts runcode.Cache, modules *runcode.ModuleCache) ExecutorOption {
	return func(settings *executorSettings) {
		settings.codeArtifacts = artifacts
		settings.codeModules = modules
	}
}

// codeExecutorOf binds the Code node's executor to the deployment's caches.
func codeExecutorOf(compiler runcode.Compiler, settings executorSettings) *CodeExecutor {
	return NewCodeExecutorWith(compiler, settings.codeArtifacts, settings.codeModules, runcode.DefaultLimits())
}

// WithDatastoreEngine hands the data-table node its row store. Without it
// the executor refuses every run rather than dereferencing.
func WithDatastoreEngine(engine *datastore.Engine) ExecutorOption {
	return func(settings *executorSettings) {
		settings.datastoreEngine = engine
	}
}

// datastoreExecutorOf binds the executor, keeping a typed-nil engine from
// becoming a non-nil store interface that panics on first use.
func datastoreExecutorOf(settings executorSettings) engine.Executor {
	var store DatastoreStore
	if settings.datastoreEngine != nil {
		store = settings.datastoreEngine
	}
	return NewDatastoreExecutor(store)
}

// WithDatabaseCeiling bounds what a workflow document may ask a database node
// for. It sits beside the guard: both are things the deployment decides and a
// document cannot override.
func WithDatabaseCeiling(ceiling sqlnode.Ceiling) ExecutorOption {
	return func(settings *executorSettings) {
		settings.databaseCeiling = ceiling
	}
}

// WithVectorStore hands the embeddings and vector store nodes their backing
// implementation. Without it they refuse with the install message through
// the default refusing store.
func WithVectorStore(store VectorStore) ExecutorOption {
	return func(settings *executorSettings) {
		settings.vectorStore = store
	}
}

// WithModelTimeout bounds how long any one chat model node may wait.
//
// The outbound policy's own timeout is the wrong bound for a model: it is
// thirty seconds by default, which a long completion routinely outruns, and
// outrunning it reports a network failure for a model that was still thinking.
// A deployment sets this to say how far a node may go beyond it.
func WithModelTimeout(ceiling time.Duration) ExecutorOption {
	return func(settings *executorSettings) {
		settings.modelTimeoutCeiling = ceiling
	}
}

func executeManual(ctx context.Context, _ workflow.IRNode, _ workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return workflow.NodeOutput{{request.Input}}, nil
}

// executeSet builds each output item from the incoming one.
//
// Parameters are resolved *per item*, not once for the node. That is the whole
// difference between a Set node and a constant: an assignment reading
// `$json.name` has to see the item it is being written onto, and resolving once
// outside the loop writes the first item's value onto all of them.
func executeSet(ctx context.Context, node workflow.IRNode, input workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := validateSetConfiguration(workflow.Node{Parameters: node.Parameters}); err != nil {
		return nil, fmt.Errorf("Set %w", err)
	}

	items := make([]workflow.Item, 0, len(input["main"]))
	gatherer := runmemory.Gatherer{Context: ctx}
	for index, item := range input["main"] {
		scope := expressionContext(item, input, request, index)
		resolved, err := expression.Resolve(node.Parameters, scope)
		if err != nil {
			return nil, fmt.Errorf("node %q: item %d: %w", node.Name, request.ItemOffset+index+1, err)
		}
		built, err := setItem(ctx, node, resolved, item, scope)
		if err != nil {
			return nil, fmt.Errorf("node %q: item %d: %w", node.Name, request.ItemOffset+index+1, err)
		}
		if err := gatherer.Add(runmemory.ItemOf(len(built.JSON))); err != nil {
			return nil, fmt.Errorf("node %q: %w", node.Name, err)
		}
		// Duplicating multiplies everything downstream, which is why it is off
		// by default and named on the parameter.
		copies := 1
		if setSwitch(node, resolved["duplicateItem"], false) {
			if count := numberValue(resolved["duplicateCount"]); count > 1 {
				// More than an int holds would turn negative, and hold and give nothing.
				copies = int(min(count, math.MaxInt32))
			}
		}
		if copies > 1 {
			if err := runmemory.Gather(ctx, int64(copies)*runmemory.Size(built.JSON)); err != nil {
				return nil, fmt.Errorf("node %q: %w", node.Name, err)
			}
		}
		for copy := 0; copy < copies; copy++ {
			items = append(items, passItem(built))
		}
	}
	return workflow.NodeOutput{items}, nil
}

// setSwitch reads a switch of Edit Fields. A step saved before 0.2.0 goes on as if one
// that holds a text were not there.
func setSwitch(node workflow.IRNode, value any, unset bool) bool {
	if typed, isSwitch := value.(bool); isSwitch || workflow.KeepsOldResults(node.Settings) {
		return isSwitch && typed || !isSwitch && unset
	}
	return switchedOn(value, unset)
}

// setItem builds one output item.
func setItem(ctx context.Context, node workflow.IRNode, resolved map[string]any, item workflow.Item, scope expression.Context) (workflow.Item, error) {
	options, _ := resolved["options"].(map[string]any)
	option := func(key string, unset bool) bool { return setSwitch(node, options[key], unset) }
	dotted := option("dotNotation", true)
	nested := dotted && !workflow.KeepsOldResults(node.Settings)

	built := workflow.Item{JSON: map[string]any{}, Paired: item.Paired}
	if textOf(resolved["mode"]) == "raw" {
		// Raw mode replaces the item outright: the JSON *is* the output, and
		// the include choice is about the fields it did not mention.
		body, err := rawSetBody(ctx, resolved["jsonOutput"], node.Parameters["jsonOutput"], scope)
		if err != nil {
			return workflow.Item{}, err
		}
		for key, value := range includedFields(resolved, item, nested) {
			built.JSON[key] = value
		}
		for key, value := range body {
			built.JSON[key] = value
		}
	} else {
		rows, err := readAssignments(resolved["assignments"])
		if err != nil {
			return workflow.Item{}, err
		}
		// A dotted name is written into an object that is already there, which
		// may be another field's value too, or belong to the node an expression
		// read it from. Without one, nothing placed on the item is written to.
		place := func(value any) any { return value }
		for _, row := range rows {
			if dotted && strings.Contains(row.Name, ".") {
				place = cloneValue
				break
			}
		}
		for key, value := range includedFields(resolved, item, nested) {
			built.JSON[key] = place(value)
		}
		ignoreErrors := option("ignoreConversionErrors", false)
		// In order, so two rows writing the same field settle the way the user
		// arranged them rather than the way a map iterated.
		for _, row := range rows {
			if text, isText := row.Value.(string); isText && (row.Type == property.AssignmentArray || row.Type == property.AssignmentObject) {
				if err := runmemory.Gather(ctx, runmemory.Unpacked(text)); err != nil {
					return workflow.Item{}, err
				}
			}
			value, err := row.coerce()
			if err != nil {
				if !ignoreErrors {
					return workflow.Item{}, err
				}
				// Asked to ignore: the value goes through as it arrived, which
				// is the only other honest answer.
				value = row.Value
			}
			if err := writeField(built.JSON, row.Name, place(value), dotted); err != nil {
				return workflow.Item{}, err
			}
		}
	}

	// Attachments follow the item unless told otherwise. n8n has both an
	// include and a strip flag and strip wins, which is what a user who set
	// both meant.
	includeBinary := option("includeBinary", true) && !option("stripBinary", false)
	if includeBinary && len(item.Binary) > 0 {
		built.Binary = item.Binary
	}
	return built, nil
}

// includedFields is the part of the incoming item that survives. With nested, a
// name such as a.b is a field inside another one, and not only one whose own name
// has the dot.
func includedFields(resolved map[string]any, item workflow.Item, nested bool) map[string]any {
	streams := []workflow.Item{item}
	switch textOf(resolved["include"]) {
	case "none":
		return map[string]any{}
	case "selected":
		wanted := fieldNames(textOf(resolved["includeFields"]), streams)
		kept := make(map[string]any, len(wanted))
		for _, name := range wanted {
			if value, present := item.JSON[name]; present {
				kept[name] = value
			} else if value, present := lookupPath(item.JSON, name); present && nested {
				placeNested(kept, strings.Split(name, "."), value)
			}
		}
		return kept
	case "except":
		kept := maps.Clone(item.JSON)
		for _, name := range fieldNames(textOf(resolved["excludeFields"]), streams) {
			if _, own := kept[name]; own || !nested {
				delete(kept, name)
			} else if _, present := lookupPath(kept, name); present {
				kept = withoutNested(kept, strings.Split(name, "."))
			}
		}
		return kept
	default:
		return item.JSON
	}
}

// placeNested writes a value at a path into an object that is being made. The
// objects on the way are its own, unless one was put there whole: that one has the
// value already.
func placeNested(into map[string]any, path []string, value any) {
	for _, name := range path[:len(path)-1] {
		next, there := into[name].(map[string]any)
		if !there {
			next = map[string]any{}
			into[name] = next
		}
		into = next
	}
	if _, there := into[path[len(path)-1]]; !there {
		into[path[len(path)-1]] = value
	}
}

// withoutNested is an object less what is at a path, with new objects on the way:
// other items share these.
func withoutNested(object map[string]any, path []string) map[string]any {
	object = maps.Clone(object)
	if len(path) == 1 {
		delete(object, path[0])
	} else if next, ok := object[path[0]].(map[string]any); ok {
		object[path[0]] = withoutNested(next, path[1:])
	}
	return object
}

// rawSetBody reads the JSON mode's whole-object body. Text that is not JSON is
// read a second time the way it was meant, from the parameter as written.
func rawSetBody(ctx context.Context, value, written any, scope expression.Context) (map[string]any, error) {
	switch typed := value.(type) {
	case map[string]any:
		return typed, nil
	case string:
		if err := runmemory.Gather(ctx, runmemory.Unpacked(typed)); err != nil {
			return nil, err
		}
		var decoded map[string]any
		if err := json.Unmarshal([]byte(strings.TrimSpace(typed)), &decoded); err != nil {
			meant, readable := jsonAsMeant(typed, written, scope)
			if !readable {
				return nil, fmt.Errorf("the JSON body is not a valid object: %w", err)
			}
			if err := runmemory.Gather(ctx, runmemory.Unpacked(meant)); err != nil {
				return nil, err
			}
			decoded = nil
			if json.Unmarshal([]byte(meant), &decoded) != nil || decoded == nil {
				return nil, fmt.Errorf("the JSON body is not a valid object: %w", err)
			}
		}
		return decoded, nil
	case nil:
		return nil, fmt.Errorf("JSON mode needs a body")
	default:
		return nil, fmt.Errorf("the JSON body must be an object")
	}
}

// writeField writes one field, nesting on dots when asked to.
//
// n8n's dot notation defaults to on, so an assignment named `user.email` writes
// a nested object. Defaulting it off would make every imported Set with a
// dotted name subtly wrong in a way nobody notices until an HTTP node sends the
// wrong body.
func writeField(target map[string]any, name string, value any, dotted bool) error {
	if dotted {
		return setPath(target, name, value)
	}
	target[name] = value
	return nil
}

// executeIF routes each item by its condition.
//
// The condition's *value* is resolved per item too. A comparison against
// `{{ $json.tier }}` is the ordinary way to compare two fields of one item, and
// against an unresolved marker it compares against an object and takes the same
// branch every time.
func executeIF(ctx context.Context, node workflow.IRNode, input workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	// Validated once, before any item, so a malformed condition is one error
	// rather than one per row.
	if _, err := readFilter(node.Parameters["conditions"], workflow.Item{}); err != nil {
		return nil, err
	}
	// IF filters, so an output item's position no longer matches its input's.
	// The runner only infers provenance when the counts match, and here they do
	// not — so each item keeps the origin it arrived with, which is the true
	// answer and is what makes a reach-back from either branch land on the
	// right item.
	trueItems, falseItems := []workflow.Item{}, []workflow.Item{}
	for index, item := range input["main"] {
		scope := comparisonContext(item, input, request, index)
		resolved, err := expression.Resolve(node.Parameters, scope)
		if err != nil {
			return nil, fmt.Errorf("node %q: item %d: %w", node.Name, request.ItemOffset+index+1, err)
		}
		filter, err := readFilter(resolved["conditions"], item)
		if err != nil {
			return nil, fmt.Errorf("node %q: item %d: %w", node.Name, request.ItemOffset+index+1, err)
		}
		matched, err := filterPasses(ctx, filter, &scope, node.Settings)
		if err != nil {
			return nil, fmt.Errorf("node %q: item %d: %w", node.Name, request.ItemOffset+index+1, err)
		}
		routed := passItem(item)
		if routed.Paired == nil {
			routed.Paired = &workflow.PairedItem{SourceNodeID: node.ID, SourcePort: "main", ItemIndex: index}
		}
		if matched {
			trueItems = append(trueItems, routed)
		} else {
			falseItems = append(falseItems, routed)
		}
	}
	return workflow.NodeOutput{trueItems, falseItems}, nil
}

// executeMerge combines the streams it was given.
//
// It deliberately does not resolve expressions: its parameters are a mode, a
// count and a field list, and an expression there would name a mode that
// depends on the data, which is not something this node offers.
func executeMerge(ctx context.Context, ir workflow.IRNode, input workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if textOf(ir.Parameters["mode"]) == MergeCombine {
		// n8n's `combine` names a family; `combineBy` says which one.
		ir.Parameters = maps.Clone(ir.Parameters)
		ir.Parameters["mode"] = defaultString(textOf(ir.Parameters["combineBy"]), MergeByFields)
	}
	authored := ir.Parameters
	ir, err := batchParameters(ir, input, request, mergeNode, "mode", "joinMode", "outputDataFrom", "chooseBranch", "includeUnpaired")
	if err != nil {
		return nil, err
	}
	streams := mergeStreams(ir, input)
	mode := textOf(ir.Parameters["mode"])
	nested := !workflow.KeepsOldResults(ir.Settings)

	switch mode {
	case "", MergeAppend:
		// Concatenation says nothing about where an item came from, so each
		// side keeps the provenance it arrived with rather than being
		// renumbered — flattening that would make a later lookup confidently
		// wrong instead of honestly unable.
		combined := []workflow.Item{}
		for _, stream := range streams {
			combined = append(combined, stream...)
		}
		return workflow.NodeOutput{combined}, nil

	case MergeChooseBranch:
		branch, err := countParameter(authored, ir.Parameters, "chooseBranch", "Branch to keep", 1, 1)
		if err != nil {
			return nil, fmt.Errorf("node %q: %w", ir.Name, err)
		}
		if branch < 1 || branch > len(streams) {
			return nil, fmt.Errorf("node %q: branch %d is outside this node's %d inputs", ir.Name, branch, len(streams))
		}
		return workflow.NodeOutput{streams[branch-1]}, nil

	case MergeByPosition:
		unpaired, isSwitch := ir.Parameters["includeUnpaired"].(bool)
		if !isSwitch && holdsExpression(authored["includeUnpaired"]) {
			return nil, fmt.Errorf("node %q: \"Include unpaired items\" must be true or false, not %s", ir.Name, shownValue(ir.Parameters["includeUnpaired"]))
		}
		combined, err := mergeByPosition(ctx, streams, unpaired, nested)
		if err != nil {
			return nil, fmt.Errorf("node %q: %w", ir.Name, err)
		}
		return workflow.NodeOutput{combined}, nil

	case MergeCombineAll:
		combined, err := mergeCombineAll(ctx, streams, nested)
		if err != nil {
			return nil, fmt.Errorf("node %q: %w", ir.Name, err)
		}
		return workflow.NodeOutput{combined}, nil

	case MergeByFields:
		fields := fieldNames(textOf(ir.Parameters["fieldsToMatch"]), streams...)
		if len(fields) == 0 {
			return nil, fmt.Errorf("node %q: combining by fields needs at least one field to match on", ir.Name)
		}
		join := fieldJoin{
			left: fields, right: fields, mode: textOf(ir.Parameters["joinMode"]), from: textOf(ir.Parameters["outputDataFrom"]),
			first: textOf(ir.Parameters["multipleMatches"]) == MergeFirstMatch, nested: nested, inTurn: !nested,
		}
		if others := textOf(ir.Parameters["fieldsInInput2"]); strings.TrimSpace(others) != "" && len(streams) > 1 {
			if join.right = fieldNames(others, streams[1]); len(join.right) != len(fields) {
				return nil, fmt.Errorf("node %q: %q has %d names and %q has %d; each name needs its counterpart", ir.Name, "Fields in Input 2", len(join.right), "Fields to match", len(fields))
			}
		}
		combined, err := mergeByFields(ctx, streams, join)
		if err != nil {
			return nil, fmt.Errorf("node %q: %w", ir.Name, err)
		}
		return workflow.NodeOutput{combined}, nil

	default:
		return nil, fmt.Errorf("node %q: merge mode %q is not supported", ir.Name, mode)
	}
}

// mergeByPosition pairs the nth item of every stream.
//
// The result is as long as the *shortest* stream: pairing position 3 of one
// stream with nothing would produce an item that claims a correspondence
// nobody established. unpaired asks for the rest of the longer ones too, each
// item on its own.
func mergeByPosition(ctx context.Context, streams [][]workflow.Item, unpaired, nested bool) ([]workflow.Item, error) {
	shortest, longest := -1, 0
	for _, stream := range streams {
		if shortest < 0 || len(stream) < shortest {
			shortest = len(stream)
		}
		longest = max(longest, len(stream))
	}
	rows := max(shortest, 0)
	if unpaired {
		rows = longest
	}
	gatherer := runmemory.Gatherer{Context: ctx}
	combined := make([]workflow.Item, 0, rows)
	for index := 0; index < rows; index++ {
		row := make([]workflow.Item, 0, len(streams))
		for _, stream := range streams {
			if index < len(stream) {
				row = append(row, stream[index])
			}
		}
		if len(row) == 1 && len(streams) > 1 {
			// What it is made of is known here, unlike that of a pair.
			combined = append(combined, row[0])
			continue
		}
		merged, bytes := mergeItems(row, nested)
		if err := gatherer.Add(bytes); err != nil {
			return nil, err
		}
		combined = append(combined, merged)
	}
	return combined, nil
}

// mergeCombineAll is the cross join: every item of each stream with every item
// of the next.
func mergeCombineAll(ctx context.Context, streams [][]workflow.Item, nested bool) ([]workflow.Item, error) {
	gatherer := runmemory.Gatherer{Context: ctx}
	combined := []workflow.Item{}
	for index, stream := range streams {
		if index == 0 {
			combined = append(combined, stream...)
			continue
		}
		// Two short lists can make a very long one. Room for all of it is not
		// made before it is asked for.
		var crossed []workflow.Item
		for _, left := range combined {
			for _, right := range stream {
				merged, bytes := mergeItems([]workflow.Item{left, right}, nested)
				if err := gatherer.Add(bytes); err != nil {
					return nil, err
				}
				crossed = append(crossed, merged)
			}
		}
		combined = crossed
	}
	if combined == nil {
		combined = []workflow.Item{}
	}
	return combined, nil
}

// fieldJoin is how two streams are joined on equal values.
type fieldJoin struct {
	// left and right are the names of the fields on either side, in the same order.
	left, right []string
	mode, from  string
	// first takes one match for each item of the first stream, and not all of them.
	first  bool
	nested bool
	// source writes on an item without a match which input it is from.
	source bool
	// inTurn keeps an item without a match where it stood, as up to version 0.1.0.
	// Otherwise the matches come first.
	inTurn bool
}

// turned is the same join seen from the other stream.
func (join fieldJoin) turned() fieldJoin {
	join.left, join.right = join.right, join.left
	return join
}

// named is an item without a match, with the input it is from where both inputs give some.
func (join fieldJoin) named(item workflow.Item, input string) workflow.Item {
	if join.source {
		item.JSON = maps.Clone(item.JSON)
		if item.JSON == nil {
			item.JSON = map[string]any{}
		}
		item.JSON["_source"] = input
	}
	return item
}

// mergeByFields joins streams on equal values of the named fields.
//
// The join is left to right: input 1 against input 2, then that result against
// input 3. That is what n8n does and it is what makes a three-way join mean
// something rather than depending on which pair happened to be compared first.
func mergeByFields(ctx context.Context, streams [][]workflow.Item, join fieldJoin) ([]workflow.Item, error) {
	if len(streams) == 0 {
		return []workflow.Item{}, nil
	}
	// With one input to choose from, its items pass as they came.
	oneSide := (join.from == "input1" || join.from == "input2") && (join.mode == "" || join.mode == "keepMatches" || join.mode == "keepNonMatches")
	if len(streams) > 1 && (join.mode == "enrichInput2" && join.inTurn || oneSide && join.from == "input2") {
		// What input 1 does, seen from the other side: input 2's items are the
		// ones that stay, in their order.
		streams = append([][]workflow.Item{streams[1], streams[0]}, streams[2:]...)
		join = join.turned()
		if join.mode == "enrichInput2" {
			join.mode = "enrichInput1"
		}
	}
	join.source = len(streams) == 2 && join.mode == "keepNonMatches" && !join.inTurn
	combined := streams[0]
	for position, right := range streams[1:] {
		if position == 1 {
			// What the first two became has the names of input 1.
			join.right = join.left
		}
		if oneSide {
			combined = itemsByMatch(combined, right, join, join.mode != "keepNonMatches")
			continue
		}
		joined, err := joinOnFields(ctx, combined, right, join)
		if err != nil {
			return nil, err
		}
		combined = joined
		if join.mode == "enrichInput2" {
			join.mode = "enrichInput1"
		}
	}
	return combined, nil
}

func joinOnFields(ctx context.Context, left, right []workflow.Item, join fieldJoin) ([]workflow.Item, error) {
	index := make(map[string][]int, len(right))
	for position, item := range right {
		if key, ok := matchKey(item, join.right); ok {
			index[key] = append(index[key], position)
		}
	}
	matches := func(item workflow.Item) []int {
		key, ok := matchKey(item, join.left)
		if !ok {
			return nil
		}
		return index[key]
	}
	gatherer := runmemory.Gatherer{Context: ctx}
	combined, alone := []workflow.Item{}, []workflow.Item{}
	used := make([]bool, len(right))
	for _, item := range left {
		partners := matches(item)
		if join.first && join.mode != "keepNonMatches" && len(partners) > 1 {
			partners = partners[:1]
		}
		if len(partners) == 0 {
			// A join drops an item without a match, unless it is asked to keep it.
			switch {
			case join.mode != "keepEverything" && join.mode != "enrichInput1" && join.mode != "keepNonMatches":
			case join.inTurn:
				combined = append(combined, item)
			default:
				alone = append(alone, join.named(item, "input1"))
			}
			continue
		}
		for _, partner := range partners {
			used[partner] = true
			if join.mode == "keepNonMatches" {
				continue
			}
			pair := []workflow.Item{item, right[partner]}
			if join.mode == "enrichInput2" {
				// The items that are enriched give way where both have a field.
				pair[0], pair[1] = pair[1], pair[0]
			}
			merged, bytes := mergeItems(pair, join.nested)
			if err := gatherer.Add(bytes); err != nil {
				return nil, err
			}
			combined = append(combined, merged)
		}
	}
	combined = append(combined, alone...)
	if join.mode == "keepEverything" || join.mode == "enrichInput2" || join.mode == "keepNonMatches" {
		for position, item := range right {
			if !used[position] {
				combined = append(combined, join.named(item, "input2"))
			}
		}
	}
	return combined, nil
}

// itemsByMatch is the items of one stream that have a match in the other one,
// or those that have none, as they came and in their order.
func itemsByMatch(items, others []workflow.Item, join fieldJoin, matching bool) []workflow.Item {
	found := make(map[string]bool, len(others))
	for _, item := range others {
		if key, ok := matchKey(item, join.right); ok {
			found[key] = true
		}
	}
	kept := []workflow.Item{}
	for _, item := range items {
		if key, ok := matchKey(item, join.left); (ok && found[key]) == matching {
			kept = append(kept, item)
		}
	}
	return kept
}

// matchKey renders the values of the join fields. An item missing one of them
// cannot match: a missing field is not a value that happens to be equal to
// another missing field.
func matchKey(item workflow.Item, fields []string) (string, bool) {
	parts := make([]string, 0, len(fields))
	for _, field := range fields {
		value := itemPath(item.JSON, field)
		if value == nil {
			return "", false
		}
		encoded, err := json.Marshal(value)
		if err != nil {
			return "", false
		}
		parts = append(parts, string(encoded))
	}
	return strings.Join(parts, "\x00"), true
}

// mergeItems folds several items into one.
//
// Later fields win, which is what "combine" means everywhere else in this
// product. With nested, an object that both have is combined the same way, and
// not replaced. Binary attachments are carried the same way, so an item that had a
// photo keeps it through a join. bytes is the memory the new item takes besides
// what it shares with them.
func mergeItems(items []workflow.Item, nested bool) (merged workflow.Item, bytes int64) {
	merged.JSON = map[string]any{}
	for _, item := range items {
		if nested {
			bytes += mergeObjects(merged.JSON, item.JSON)
		} else {
			maps.Copy(merged.JSON, item.JSON)
		}
		if len(item.Binary) == 0 {
			continue
		}
		// The list of files is shared where one item has all of them, such as the
		// rows of one file or a list beside items without any.
		files, made := joinFiles(merged.Binary, item.Binary)
		if merged.Binary = files; made {
			bytes += runmemory.FilesOf(len(files))
		}
	}
	bytes += runmemory.ItemOf(len(merged.JSON))
	// The correspondence between a combined item and any one of its sources is
	// genuinely unknown, and saying so is better than pointing at the first.
	// What is known is each item it was made from, which is n8n's pairedItem
	// for a combined item: every source. Their hops are kept, so `$('X').item`
	// follows whichever of them leads to X and refuses when several lead to
	// different items of it. A source whose hop was not recorded leaves the
	// whole list off, because a walk that could not see one of them could not
	// tell that it led to X as well.
	from := make([]workflow.ItemRef, 0, len(items))
	for _, item := range items {
		if item.Paired == nil || len(item.Paired.From) == 0 {
			return merged, bytes
		}
		from = append(from, item.Paired.From...)
	}
	if len(from) > 0 {
		merged.Paired = &workflow.PairedItem{Lost: true, From: from}
	}
	return merged, bytes + int64(max(len(from)-2, 0))*itemRefBytes
}

// mergeObjects adds what an object has to one that is being made, and answers what
// that takes besides its fields. What both items hold is shared with other items, so
// an object in both is a new one. A list is replaced: its places say nothing about
// which of them belong together.
func mergeObjects(into, from map[string]any) (bytes int64) {
	for name, value := range from {
		later, isObject := value.(map[string]any)
		earlier, wasObject := into[name].(map[string]any)
		if !isObject || !wasObject {
			into[name] = value
			continue
		}
		both := maps.Clone(earlier)
		bytes += mergeObjects(both, later) + runmemory.MapOf(len(both))
		into[name] = both
	}
	return bytes
}

// itemRefBytes is one more of the places an item comes from. ItemOf has room for the
// two of a pair.
const itemRefBytes = 64

// joinFiles is two items' files, of which the later win, and whether that is a new
// list: nobody writes into one that an item has.
func joinFiles(earlier, later map[string]workflow.BinaryRef) (files map[string]workflow.BinaryRef, made bool) {
	missing := 0
	for key := range earlier {
		if _, found := later[key]; !found {
			missing++
		}
	}
	if missing == 0 {
		return later, false
	}
	files = maps.Clone(earlier)
	maps.Copy(files, later)
	return files, true
}

func splitFieldList(value string) []string {
	fields := make([]string, 0, 2)
	for _, entry := range strings.Split(value, ",") {
		if trimmed := strings.TrimSpace(entry); trimmed != "" {
			fields = append(fields, trimmed)
		}
	}
	return fields
}

func validateSetConfiguration(node workflow.Node) error {
	switch mode := textOf(node.Parameters["mode"]); mode {
	case "", "manual":
	case "raw":
		// The body may be an expression, which is a marker rather than an
		// object until it is resolved — so only its absence is a save-time
		// error.
		if node.Parameters["jsonOutput"] == nil {
			return fmt.Errorf("JSON mode needs a body")
		}
		return nil
	default:
		return fmt.Errorf("mode %q is not supported", mode)
	}
	switch include := textOf(node.Parameters["include"]); include {
	case "", "all", "none", "selected", "except":
	default:
		return fmt.Errorf("include %q is not supported", include)
	}
	rows, err := readAssignments(node.Parameters["assignments"])
	if err != nil {
		return err
	}
	for _, row := range rows {
		if strings.TrimSpace(row.Name) == "" {
			return fmt.Errorf("a field to set has no name: name it, or remove its row")
		}
		if row.Type != "" && !property.KnownAssignmentType(row.Type) {
			return fmt.Errorf("assignment %q declares type %q, which is not one of %v",
				row.Name, row.Type, property.AssignmentTypes())
		}
	}
	return nil
}

func validateIFConfiguration(node workflow.Node) error {
	_, err := readFilter(node.Parameters["conditions"], workflow.Item{})
	return err
}

func validateMergeConfiguration(node workflow.Node) error {
	return validateMergeMode(node)
}

// passItem is an item an executor hands on as it is, for the ones that choose,
// order or route items and change nothing in them. Its PairedItem is its own,
// which the runner stamps.
//
// Its data is not copied. An executor's input is a deep copy made for it, and
// what it returns is only read from then on (see the runner's shareItems), so
// the same data may even leave on several outputs. An executor that writes into
// an item it returns uses cloneItem.
func passItem(item workflow.Item) workflow.Item {
	if item.Paired != nil {
		paired := *item.Paired
		item.Paired = &paired
	}
	return item
}

func passItems(items []workflow.Item) []workflow.Item {
	passed := make([]workflow.Item, len(items))
	for index, item := range items {
		passed[index] = passItem(item)
	}
	return passed
}

// cloneItem is the twin of the runner's, and carries provenance for the same
// reason: an executor that maps items one to one loses the correspondence the
// moment it appends to a fresh slice unless the clone brings it along.
func cloneItem(item workflow.Item) workflow.Item {
	cloned := workflow.Item{JSON: cloneMap(item.JSON), Binary: item.Binary}
	if item.Paired != nil {
		paired := *item.Paired
		cloned.Paired = &paired
	}
	return cloned
}

func cloneMap(source map[string]any) map[string]any {
	cloned := make(map[string]any, len(source))
	for key, value := range source {
		cloned[key] = cloneValue(value)
	}
	return cloned
}

func cloneValue(value any) any {
	switch typed := value.(type) {
	case map[string]any:
		return cloneMap(typed)
	case []any:
		cloned := make([]any, len(typed))
		for index, item := range typed {
			cloned[index] = cloneValue(item)
		}
		return cloned
	default:
		return value
	}
}

package node

// catalogueAliases holds the extra search terms of every node a default
// install serves: the words a user types when they do not know the node's
// name. That covers plain synonyms ("delay" for Wait), the things a node works
// on ("csv" for Convert to File), and the display name the same node has in
// n8n ("Edit Fields" for Set), so someone arriving from n8n finds it under the
// name they know.
//
// The table lives here, beside the registry, rather than on each definition,
// because registration is the one place every definition passes through,
// whoever supplies it: a compiled node, a tool form derived from one, or an
// embedded pack whose definition is a JSON manifest with no codex block. The
// registry stamps the aliases on as a definition is registered, so the API,
// the CLI's `node describe` and the editor's picker all read the same list.
//
// Every shipped node type has an entry. An entry with no aliases is written
// as an explicit empty list with the reason beside it: "decided to have none"
// and "forgotten" must not look the same. The shipped-catalogue test fails on
// a type with no entry, and on an entry that names no shipped type.
//
// The n8n display names are format facts, written here by hand; nothing in
// this table is copied from n8n's codex files.
var catalogueAliases = map[string][]string{
	// Triggers
	"kilasflow.manual":                 {"trigger manually", "start", "run", "click", "test"},
	"kilasflow.chatTrigger":            {"chat trigger", "chat", "message", "conversation", "bot"},
	"kilasflow.webhook":                {"http", "api", "callback", "endpoint", "url", "hook", "listen", "incoming request"},
	"kilasflow.apiEndpoint":            {"api", "rest", "endpoint", "route", "http", "backend", "crud", "request"},
	"kilasflow.formTrigger":            {"form trigger", "on form submission", "survey", "submit", "input", "questionnaire", "contact form", "lead form", "sign-up"},
	"kilasflow.mcpTrigger":             {"mcp server trigger", "mcp", "model context protocol", "server", "expose tools", "publish tools"},
	"kilasflow.errorTrigger":           {"error workflow", "failure", "failed", "catch", "on error", "alert"},
	"kilasflow.schedule":               {"schedule trigger", "cron", "interval", "timer", "every", "daily", "hourly", "weekly", "recurring", "time", "every day", "every hour", "monthly"},
	"kilasflow.hostEvent":              {"event", "app event", "embed", "sdk"},
	"kilasflow.toolTrigger":            {"tool", "ai agent", "agent tool", "function", "function calling", "app agent", "embed", "sdk"},
	"kilasflow.executeWorkflowTrigger": {"execute workflow trigger", "execute sub-workflow trigger", "sub-workflow", "subworkflow", "called", "input"},
	"kilasflow.telegramTrigger":        {"bot", "chat", "message", "messenger"},
	"kilasflow.slackTrigger":           {"chat", "message", "channel", "mention", "event", "bot"},
	"kilasflow.whatsAppTrigger":        {"chat", "message", "messenger", "received", "wa", "meta"},
	"kilasflow.gmailTrigger":           {"email", "mail", "inbox", "new email", "received", "google mail"},
	"kilasflow.emailReadImap":          {"email", "mail", "imap", "inbox", "new email", "received"},
	"kilasflow.googleDriveTrigger":     {"gdrive", "file", "folder", "upload", "new file"},
	"kilasflow.googleSheetsTrigger":    {"spreadsheet", "sheet", "gsheets", "new row", "row added"},
	"kilasflow.googleCalendarTrigger":  {"gcal", "calendar", "event", "meeting", "new event", "event started"},
	"kilasflow.rssFeedReadTrigger":     {"rss", "atom", "feed", "news", "blog", "new post"},
	"kilasflow.kafkaTrigger":           {"apache kafka", "redpanda", "message broker", "event stream", "topic", "consumer", "subscribe", "new message"},
	"kilasflow.rabbitmqTrigger":        {"amqp", "message broker", "message queue", "queue", "consumer", "subscribe", "new message"},

	// Core and flow
	"kilasflow.set":                 {"edit fields", "edit fields (set)", "assign", "fields", "variable", "map", "mapping", "add field", "set value", "edit data"},
	"kilasflow.if":                  {"condition", "conditional", "branch", "else", "true false", "check", "if else", "compare"},
	"kilasflow.switch":              {"router", "route", "case", "branch", "condition", "rules"},
	"kilasflow.merge":               {"join", "combine", "append", "concatenate", "union"},
	"kilasflow.filter":              {"condition", "where", "keep", "remove items", "exclude"},
	"kilasflow.limit":               {"top", "first", "last", "max", "take", "head"},
	"kilasflow.noOp":                {"no operation, do nothing", "noop", "do nothing", "pass through", "placeholder"},
	"kilasflow.wait":                {"delay", "sleep", "pause", "timeout", "later"},
	"kilasflow.form":                {"n8n form", "next form page", "form ending", "multi-page form", "multi-step form", "survey"},
	"kilasflow.loop":                {"loop over items (split in batches)", "split in batches", "loop", "batch", "iterate", "for each", "foreach", "repeat"},
	"kilasflow.databaseTransaction": {"transaction", "commit", "rollback", "atomic", "all or nothing", "begin"},
	"kilasflow.executeWorkflow":     {"execute workflow", "sub-workflow", "subworkflow", "call workflow", "child workflow", "reuse"},
	"kilasflow.stopAndError":        {"throw", "fail", "abort", "raise", "exception", "stop"},
	"kilasflow.executeCommand":      {"shell", "bash", "terminal", "command line", "cli", "script", "program", "ffmpeg", "run command"},
	"kilasflow.executionData":       {"save custom execution data", "custom data", "execution metadata", "tag execution", "label run", "annotate"},
	"kilasflow.kilasflow":           {"n8n", "n8n api", "workflows", "executions", "list workflows", "activate workflow", "deactivate workflow", "delete execution", "manage workflows", "workspace"},
	"kilasflow.respondToWebhook":    {"response", "reply", "return", "http response"},
	"kilasflow.sendEvent":           {"sse", "server-sent events", "event stream", "live updates", "push", "real time", "notify browser", "publish", "broadcast"},
	"kilasflow.respondToChat":       {"chat reply", "send message", "ask and wait", "respond to chat"},
	"kilasflow.httpRequest":         {"api", "rest", "curl", "fetch", "url", "get", "post", "call", "call api", "webhook out", "request"},
	"kilasflow.code":                {"go", "golang", "script", "function", "custom code"},
	"kilasflow.jsCode":              {"javascript", "js", "script", "function", "custom code"},
	"kilasflow.pyCode":              {"python", "py", "script", "custom code"},
	"kilasflow.calculator":          {"math", "arithmetic", "formula", "compute", "sum"},
	"kilasflow.extractFromFile":     {"pdf", "read file", "parse file", "text", "binary"},
	"kilasflow.rssFeedRead":         {"rss", "atom", "feed", "news", "blog"},
	"kilasflow.stickyNote":          {"note", "comment", "annotation", "memo", "label"},

	// Transform
	"kilasflow.aggregate":        {"combine", "collect", "group", "list", "array", "item lists"},
	"kilasflow.splitOut":         {"flatten", "explode", "unwind", "array", "list", "item lists"},
	"kilasflow.sort":             {"order", "arrange", "rank", "shuffle", "random"},
	"kilasflow.summarize":        {"pivot", "group by", "sum", "count", "average", "total", "min", "max"},
	"kilasflow.removeDuplicates": {"dedupe", "deduplicate", "unique", "distinct"},
	"kilasflow.renameKeys":       {"rename fields", "rename columns", "keys", "field names"},
	"kilasflow.compareDatasets":  {"diff", "difference", "sync", "match", "changes"},
	"kilasflow.crypto":           {"hash", "encrypt", "sign", "hmac", "md5", "sha", "uuid", "random", "password", "bcrypt", "argon2", "login"},
	"kilasflow.jwt":              {"json web token", "token", "bearer", "login", "session", "sign", "verify", "claims", "auth"},
	"kilasflow.xml":              {"convert", "json", "parse"},
	"kilasflow.markdown":         {"md", "html", "convert"},
	"kilasflow.compression":      {"zip", "gzip", "unzip", "archive", "compress", "extract"},
	"kilasflow.html":             {"scrape", "css selector", "extract", "template", "table", "parse", "web page"},
	"kilasflow.convertToFile":    {"csv", "xlsx", "excel", "spreadsheet", "export", "json", "write file", "base64", "binary"},
	"kilasflow.editImage":        {"picture", "photo", "resize", "crop", "rotate", "thumbnail", "watermark"},
	"kilasflow.dateTime":         {"format date", "timezone", "calendar", "now", "duration", "timestamp"},

	// Data
	"kilasflow.datastore": {"database", "storage", "store", "rows", "key value", "counter", "save", "persist", "table", "data store", "leads", "records", "internal database"},
	"kilasflow.postgres":  {"postgres", "sql", "database", "db", "query", "psql"},
	"kilasflow.mysql":     {"sql", "database", "db", "query", "mariadb"},
	"kilasflow.sqlite":    {"sql", "database", "db", "query"},
	"kilasflow.redis":     {"cache", "key value", "queue", "publish", "subscribe", "database"},
	"kilasflow.slack":     {"chat", "message", "channel", "notify", "post", "team chat"},
	"kilasflow.discord":   {"chat", "message", "channel", "notify", "bot", "webhook"},
	"kilasflow.whatsApp":  {"chat", "message", "messenger", "wa", "template", "meta", "send message", "media", "voice note", "download media"},

	// Social
	"kilasflow.facebookGraphApi": {"facebook", "meta", "instagram", "graph", "page", "post", "social media"},

	// Apps
	"kilasflow.gmail":            {"email", "mail", "google mail", "send email", "inbox"},
	"kilasflow.emailSend":        {"email", "mail", "smtp", "message", "notify", "send email"},
	"kilasflow.googleDrive":      {"gdrive", "files", "folder", "upload", "download", "storage"},
	"kilasflow.googleSheets":     {"spreadsheet", "sheet", "gsheets", "excel", "rows", "table"},
	"kilasflow.googleCalendar":   {"gcal", "calendar", "event", "meeting", "schedule meeting", "availability", "free busy"},
	"kilasflow.googleDocs":       {"gdocs", "document", "doc", "word", "text", "write"},
	"kilasflow.googleAnalytics":  {"ga4", "ga", "analytics", "traffic", "visitors", "pageviews", "report"},
	"kilasflow.googleTasks":      {"todo", "to-do", "task list", "checklist", "reminder", "gtasks"},
	"kilasflow.youTube":          {"youtube", "yt", "video", "upload", "playlist", "channel"},
	"kilasflow.airtable":         {"database", "spreadsheet", "base", "table", "records", "rows", "no-code"},
	"pack.telegram":              {"bot", "chat", "message", "messenger", "send message", "notify"},
	"pack.waha":                  {"whatsapp", "wa", "chat", "message", "messenger", "send message"},
	"pack.wahaTrigger":           {"whatsapp", "wa", "chat", "message received", "messenger"},
	"kilasflow.wordpress":        {"wp", "blog", "post", "page", "cms", "publish", "article"},
	"kilasflow.readWriteFile":    {"file", "disk", "read file", "write file", "save file", "local file", "filesystem", "folder"},
	"kilasflow.github":           {"git", "repository", "repo", "issue", "pull request", "release", "commit", "code review"},
	"kilasflow.microsoftExcel":   {"excel", "spreadsheet", "workbook", "sheet", "onedrive", "office 365", "microsoft 365", "graph", "rows", "table"},
	"kilasflow.reddit":           {"reddit", "subreddit", "post", "comment", "social", "forum", "community", "karma"},
	"kilasflow.notion":           {"notion", "wiki", "notes", "database", "page", "block", "docs", "knowledge base", "tasks"},
	"kilasflow.microsoftOutlook": {"outlook", "office 365", "microsoft 365", "exchange", "email", "mail", "graph"},
	"kilasflow.supabase":         {"postgres", "postgrest", "database", "table", "rows", "row", "sql", "db"},

	"kilasflow.linkedIn":       {"linkedin", "social", "post", "share", "publish", "company page"},
	"kilasflow.openWeatherMap": {"weather", "forecast", "temperature", "rain", "climate", "owm"},
	"kilasflow.hackerNews":     {"hn", "ycombinator", "news", "stories", "tech news", "algolia", "show hn", "ask hn"},

	// AI
	"kilasflow.agent":                {"tools agent", "assistant", "llm", "chatbot", "gpt", "tools"},
	"kilasflow.agentSkill":           {"skill", "claude skill", "agent skills", "instructions"},
	"kilasflow.codingAgent":          {"claude code", "opencode", "coding", "code agent", "repository", "code review"},
	"kilasflow.chainLlm":             {"llm", "prompt", "completion", "gpt", "chain"},
	"kilasflow.informationExtractor": {"extract", "entities", "structured", "json", "parse"},
	"kilasflow.textClassifier":       {"classify", "categorize", "category", "label", "intent", "route"},
	"kilasflow.chainSummarization":   {"summarize", "summary", "tldr", "shorten"},
	"kilasflow.chainRetrievalQa":     {"rag", "qa", "q&a", "retrieval", "ask"},
	"kilasflow.sentimentAnalysis":    {"emotion", "tone", "positive", "negative", "classify"},
	"kilasflow.chatModel":            {"llm", "model", "language model", "gpt", "ollama", "local model", "lm studio", "vllm", "self-hosted", "llama"},
	"kilasflow.lmChatOpenAi":         {"llm", "model", "language model", "gpt", "chatgpt"},
	"kilasflow.lmChatOpenRouter":     {"llm", "model", "language model"},
	"kilasflow.lmChatAnthropic":      {"anthropic chat model", "claude", "anthropic", "llm", "model", "language model"},
	"kilasflow.lmChatAzureOpenAi":    {"azure openai chat model", "azure", "openai", "gpt", "llm", "model", "language model"},
	"kilasflow.openAi":               {"gpt", "chatgpt", "llm", "image", "vision", "transcribe", "audio"},
	"kilasflow.googleGemini":         {"llm", "model", "google ai"},
	"kilasflow.memoryBuffer":         {"window buffer memory", "memory", "history", "context", "conversation"},
	"kilasflow.memoryPostgresChat":   {"postgres chat memory", "memory", "history", "conversation", "n8n_chat_histories"},
	"kilasflow.memoryRedisChat":      {"redis chat memory", "memory", "history", "conversation", "session"},
	"kilasflow.memoryManager":        {"chat memory manager", "memory", "history", "clear conversation", "insert messages"},
	"kilasflow.outputParser":         {"json", "schema", "format", "structured"},
	"kilasflow.documentLoader":       {"document", "loader", "load", "ingest", "rag"},
	"kilasflow.textSplitter":         {"chunk", "split", "tokens", "rag"},
	"kilasflow.embeddings":           {"embeddings openai", "embeddings ollama", "embeddings google gemini", "ollama", "gemini", "vector", "embed", "semantic", "rag"},
	"kilasflow.vectorStore":          {"simple vector store", "in-memory vector store", "vector", "rag", "semantic search", "similarity", "knowledge base"},
	"kilasflow.vectorStorePGVector":  {"pgvector", "vector", "rag", "semantic search", "similarity"},
	"kilasflow.vectorStorePinecone":  {"pinecone", "vector", "rag", "semantic search", "similarity"},
	"kilasflow.vectorStoreQdrant":    {"qdrant", "vector", "rag", "semantic search", "similarity"},
	"kilasflow.vectorStoreSupabase":  {"supabase", "vector", "rag", "semantic search", "similarity", "postgrest"},
	// Text splitters beside the recursive one
	"kilasflow.characterTextSplitter": {"chunk", "split", "separator", "rag"},
	"kilasflow.tokenTextSplitter":     {"chunk", "split", "tokens", "token splitter", "rag"},
	// The embeddings providers with APIs of their own
	"kilasflow.embeddingsAzureOpenAi":          {"embeddings azure openai", "azure", "openai", "vector", "embed", "rag"},
	"kilasflow.embeddingsCohere":               {"embeddings cohere", "cohere", "vector", "embed", "rag"},
	"kilasflow.embeddingsMistralCloud":         {"embeddings mistral cloud", "mistral", "vector", "embed", "rag"},
	"kilasflow.embeddingsHuggingFaceInference": {"embeddings hugging face inference", "hugging face", "huggingface", "sentence transformers", "vector", "embed", "rag"},
	"kilasflow.embeddingsAwsBedrock":           {"embeddings aws bedrock", "amazon", "aws", "bedrock", "titan", "vector", "embed", "rag"},
	"kilasflow.embeddingsGoogleVertex":         {"embeddings google vertex", "google", "vertex ai", "gcp", "vector", "embed", "rag"},
	// The reranker a vector store reranks its matches with
	"kilasflow.rerankerCohere": {"reranker cohere", "rerank", "cohere", "relevance", "sort", "rag"},
	// The retriever that hands a vector store to the Question and Answer Chain
	"kilasflow.retrieverVectorStore": {"vector store retriever", "retriever", "retrieval", "rag", "knowledge base", "documents"},

	// AI tools
	"kilasflow.httpTool":           {"api", "rest", "url", "call"},
	"kilasflow.calculatorTool":     {"math", "arithmetic", "formula", "compute"},
	"kilasflow.thinkTool":          {"think", "reason", "scratchpad", "plan", "chain of thought"},
	"kilasflow.modelSelector":      {"model router", "route model", "choose model", "switch model", "rules", "cheap model"},
	"kilasflow.agentTool":          {"sub-agent", "subagent", "multi-agent", "team", "delegate", "specialist", "supervisor", "handoff"},
	"kilasflow.humanReview":        {"human in the loop", "hitl", "approval", "approve", "reject", "permission", "confirm", "ask a person", "review"},
	"kilasflow.wikipediaTool":      {"wikipedia", "wiki", "encyclopedia", "search", "lookup"},
	"kilasflow.serpApiTool":        {"serpapi", "google", "web search", "search", "serp"},
	"kilasflow.codeTool":           {"code", "javascript", "script", "function", "custom tool"},
	"kilasflow.workflowTool":       {"call n8n workflow tool", "sub-workflow", "subworkflow", "call workflow"},
	"kilasflow.mcpClientTool":      {"mcp", "model context protocol", "server", "tools"},
	"kilasflow.vectorStoreTool":    {"rag", "retrieval", "knowledge base", "search", "documents"},
	"kilasflow.datastoreTool":      {"database", "storage", "rows", "memory", "save"},
	"kilasflow.gmailTool":          {"email", "mail", "google mail", "inbox"},
	"kilasflow.googleSheetsTool":   {"spreadsheet", "sheet", "gsheets", "rows"},
	"kilasflow.googleCalendarTool": {"calendar", "gcal", "event", "meeting", "schedule", "availability"},
	"kilasflow.googleDocsTool":     {"document", "gdocs", "doc", "write", "text"},
	"kilasflow.googleTasksTool":    {"todo", "to-do", "task list", "checklist", "gtasks"},
	"kilasflow.airtableTool":       {"airtable", "base", "table", "records", "database"},
	"kilasflow.dateTimeTool":       {"date", "time", "now", "today", "timezone", "format date"},
	"kilasflow.slackTool":          {"slack", "chat", "message", "channel", "send message"},
	"kilasflow.supabaseTool":       {"supabase", "database", "table", "rows", "postgres"},
	"kilasflow.postgresTool":       {"postgres", "sql", "database", "db", "query"},
	"kilasflow.rssFeedReadTool":    {"rss", "atom", "feed", "news", "blog"},
	"pack.telegramTool":            {"bot", "chat", "message", "messenger", "send message"},

	// Later provider and service nodes.
	"kilasflow.lmOpenHuggingFaceInference": {"hugging face inference model", "hugging face", "huggingface", "inference providers", "llm", "model", "language model", "llama", "mistral", "qwen"},
	"kilasflow.apiTemplateIo":              {"apitemplate", "api template", "apitemplate.io", "image", "pdf", "generate image", "generate pdf", "template", "banner", "certificate", "invoice"},

	// Import-only: the picker never offers these, so there is nothing to find.
	"kilasflow.foreignCode": {},
	"kilasflow.unsupported": {},
}

// AliasDecision reports the catalogue's search aliases for a node type, and
// whether the catalogue has decided on them at all. A decided type with no
// aliases answers (nil, true); an unknown type answers (nil, false).
func AliasDecision(nodeType string) (aliases []string, decided bool) {
	aliases, decided = catalogueAliases[nodeType]
	return append([]string(nil), aliases...), decided
}

// AliasedTypes lists every node type the catalogue holds an alias decision
// for, so a test can name an entry whose node no longer ships.
func AliasedTypes() []string {
	types := make([]string, 0, len(catalogueAliases))
	for nodeType := range catalogueAliases {
		types = append(types, nodeType)
	}
	return types
}

// withCatalogueAliases stamps the catalogue's aliases on a definition that
// declares none of its own. A definition that does declare aliases keeps
// them: a converted community node carries its author's.
func withCatalogueAliases(definition Definition) Definition {
	aliases := catalogueAliases[definition.Type]
	if len(aliases) == 0 || (definition.Codex != nil && len(definition.Codex.Aliases) > 0) {
		return definition
	}
	codex := NodeCodex{}
	if definition.Codex != nil {
		codex = *definition.Codex
	}
	codex.Aliases = append([]string(nil), aliases...)
	definition.Codex = &codex
	return definition
}

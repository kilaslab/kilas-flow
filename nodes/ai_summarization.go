// The Summarization Chain at version 2: n8n's chunked summarizer.
//
// Version 1 (ai_chains.go) stays registered and frozen: it summarizes every
// item's text in one call, or each item in one call, and answers under `text`.
// Version 2 is the shape n8n's chain has from its own version 2 on, so an
// imported workflow lands on the behaviour its author saw there:
//
//   - one summary per input item, read from the item's text values (or a text
//     the author names), or, in document-loader mode, from the documents a
//     Default Data Loader hands over the document port;
//   - long text split into chunks, by the chain's own recursive splitter or by
//     a Text Splitter sub-node on the splitter port;
//   - three ways to summarize the chunks: map-reduce (each chunk alone, then
//     the summaries combined), refine (a rolling summary, one chunk at a time)
//     and stuff (every chunk in one prompt);
//   - the summary under `<outputKey>.text` and `<outputKey>.output_text`, the
//     same value under both: LangChain's stuff and map-reduce chains answer
//     `text` and its refine chain `output_text`, so n8n's downstream
//     expressions read either, depending on the method the author picked.
//
// Every model call goes through the Basic LLM Chain's own call path, so its
// events, call log, retries and time bounds are the chain's.
package nodes

import (
	"bytes"
	"context"
	"fmt"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/kilaslab/kilas-flow/internal/ai"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/expression"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/runmemory"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// ChainSummarizationV2ExecutorID binds version 2's executor.
const ChainSummarizationV2ExecutorID = "core.chainSummarization.v2"

// ChainSummarizationV2Version is the version the chunked summarizer registers
// at. n8n's 2 and 2.1 both resolve down to it.
var ChainSummarizationV2Version = workflow.V(2)

// Where version 2 reads its text, under n8n's names.
const (
	SummaryInputJSON      = "nodeInputJson"
	SummaryInputBinary    = "nodeInputBinary"
	SummaryInputDocuments = "documentLoader"
)

// DefaultSummaryBinaryKey is the binary property binary input reads when
// Options > Binary Property names none, as in n8n.
const DefaultSummaryBinaryKey = "data"

// How version 2 splits the text it reads.
const (
	SummaryChunkingSimple   = "simple"
	SummaryChunkingAdvanced = "advanced"
)

// The summarization methods, under n8n's names.
const (
	SummaryMethodMapReduce = "map_reduce"
	SummaryMethodRefine    = "refine"
	SummaryMethodStuff     = "stuff"
)

// The two keys n8n writes the summary under: 2.0 answers `response`, and 2.1
// (which runs its items in batches by default) answers `output`.
const (
	SummaryOutputResponse = "response"
	SummaryOutputOutput   = "output"
)

// Chunk bounds. One chunk can cost a model call or more, so the number of
// chunks one item may split into is bounded before the first call is made.
const (
	DefaultSummaryMaxChunks = 100
	MaxSummaryMaxChunks     = 1000
)

// summaryCombineTokenBudget is how many estimated tokens a combine prompt may
// carry before map-reduce summarizes the chunks one by one first. Below it the
// chunks are combined straight away in one call, which is what the chain n8n
// runs does with its own budget of the same size.
const summaryCombineTokenBudget = 3000

// summaryCollapseRounds bounds how many times map-reduce collapses its
// summaries while they still exceed the budget. A collapse round packs
// consecutive summaries into groups that each fit the budget and combines
// each group in one call, so every round that runs leaves fewer parts than it
// found. After the last round, or once no grouping would leave fewer parts,
// the parts are combined whatever their size.
//
// That bounds the calls for one item of n chunks: n map calls, then rounds of
// at most n-1, n-2 and n-3 calls, then the combine: fewer than 4n in all,
// which is the bound Max Chunks states.
const summaryCollapseRounds = 3

// summaryCallsPerChunk is the most model calls one chunk can cost, by the
// bound above.
const summaryCallsPerChunk = 4

// The placeholders a summarization prompt is filled through.
const (
	summaryTextVariable     = "text"
	summaryExistingVariable = "existing_answer"
)

// The default prompts. Ours, written for this node; an author who wants other
// words sets the prompt on the node. {text} is the chunk (or the chunks, or
// the summaries) and {existing_answer} the summary so far.
const (
	DefaultSummaryPrompt = "Write a short summary of the text between the markers. Keep its key facts, " +
		"names and figures, and leave out repetition.\n\n<<<\n{text}\n>>>\n\nSummary:"
	DefaultSummaryCombinePrompt = "The passages between the markers summarize consecutive parts of one text. " +
		"Merge them into one short summary that keeps their key facts, names and figures and says nothing twice." +
		"\n\n<<<\n{text}\n>>>\n\nSummary:"
	DefaultSummaryRefinePrompt = "Here is a summary of a text so far:\n\n<<<\n{existing_answer}\n>>>\n\n" +
		"Here is the next part of the text:\n\n<<<\n{text}\n>>>\n\nRewrite the summary so that it also covers " +
		"the next part. If the next part adds nothing, return the summary unchanged.\n\nSummary:"
)

func chainSummarizationV2Node() node.Definition {
	fromItems := []node.VisibilityCondition{{Key: "operationMode", Equals: SummaryInputJSON}}
	// The chunking settings apply to the text the chain reads itself, from
	// the items' JSON or from a file they carry; a Default Data Loader chunks
	// its own.
	readsItself := []node.VisibilityCondition{
		{Key: "operationMode", Equals: SummaryInputJSON},
		{Key: "operationMode", Equals: SummaryInputBinary},
	}
	simple := []node.VisibilityCondition{
		{Key: "operationMode", Equals: SummaryInputJSON},
		{Key: "operationMode", Equals: SummaryInputBinary},
		{Key: "chunkingMode", Equals: SummaryChunkingSimple},
	}
	method := func(value string) []node.VisibilityCondition {
		return []node.VisibilityCondition{{Key: "summarizationMethod", Equals: value}}
	}
	prompt := func(key, label, fallback, description string, visible []node.VisibilityCondition) node.PropertyDefinition {
		return node.PropertyDefinition{
			Key: key, Label: label, Kind: node.PropertyString, Default: fallback,
			TypeOptions: &node.TypeOptions{Rows: 6},
			Description: description, VisibleWhen: visible,
		}
	}
	return node.Definition{
		Type:        ChainSummarizationNodeType,
		Version:     ChainSummarizationV2Version,
		DisplayName: "Summarization Chain",
		Description: "Summarizes each item's text with a chat model, splitting long text into chunks and " +
			"summarizing them by map-reduce, refine or stuff.",
		Category:  "AI",
		Group:     []node.NodeGroup{node.GroupTransform},
		Icon:      &node.NodeIcon{Light: "summary"},
		IconLight: chainArtwork("summary"),
		IconColor: "#0ea5e9",
		Subtitle:  "{{ $parameter.summarizationMethod }}",
		Inputs:    summarizationV2Inputs(SummaryInputJSON, SummaryChunkingSimple),
		Outputs:   mainOutput(),
		Parameters: []node.PropertyDefinition{
			{
				Key: "operationMode", Label: "Data to summarize", Kind: node.PropertyOptions, Required: true,
				Default: SummaryInputJSON,
				Options: []node.PropertyOption{
					{Label: "Use node input (JSON)", Value: SummaryInputJSON},
					{Label: "Use node input (binary)", Value: SummaryInputBinary},
					{Label: "Use document loader", Value: SummaryInputDocuments},
				},
				Description: "Summarize each incoming item, the file each item carries (PDF, Word, plain text, CSV, Markdown, " +
					"HTML or JSON), or the documents a Default Data Loader on the document port hands over.",
			},
			{
				Key: "textToSummarize", Label: "Text to summarize", Kind: node.PropertyString, TypeOptions: &node.TypeOptions{Rows: 4},
				Description: "Optional. Supports expressions. Left empty, every text value in the item is summarized.",
				VisibleWhen: fromItems,
			},
			{
				Key: "chunkingMode", Label: "Chunking strategy", Kind: node.PropertyOptions, Default: SummaryChunkingSimple,
				Options: []node.PropertyOption{
					{Label: "Simple (define below)", Value: SummaryChunkingSimple},
					{Label: "Advanced (text splitter sub-node)", Value: SummaryChunkingAdvanced},
				},
				Description: "Split long text with the sizes below, or with the Text Splitter connected to the splitter port.",
				VisibleWhen: readsItself,
			},
			{
				Key: "chunkSize", Label: "Characters per chunk", Kind: node.PropertyNumber, Default: float64(DefaultTextSplitterSize),
				Description: "Longest chunk, in characters. Text is split at paragraphs, then lines, then words.",
				VisibleWhen: simple,
			},
			{
				Key: "chunkOverlap", Label: "Chunk overlap (characters)", Kind: node.PropertyNumber, Default: float64(DefaultTextSplitterOverlap),
				Description: "Characters repeated from the end of one chunk at the start of the next.",
				VisibleWhen: simple,
			},
			{
				Key: "summarizationMethod", Label: "Summarization method", Kind: node.PropertyOptions, Default: SummaryMethodMapReduce,
				Description: "Map reduce summarizes each chunk, then combines the summaries (text that fits one prompt is " +
					"combined in one call; summaries that do not fit are combined in groups first). Refine summarizes the " +
					"first chunk and rewrites the summary with each next one. Stuff sends every chunk in one prompt.",
				Options: []node.PropertyOption{
					{Label: "Map reduce", Value: SummaryMethodMapReduce},
					{Label: "Refine", Value: SummaryMethodRefine},
					{Label: "Stuff", Value: SummaryMethodStuff},
				},
			},
			prompt("mapPrompt", "Individual summary prompt", DefaultSummaryPrompt,
				"The prompt for one chunk. {text} is the chunk.", method(SummaryMethodMapReduce)),
			prompt("combinePrompt", "Final prompt to combine", DefaultSummaryCombinePrompt,
				"The prompt that combines the summaries (or the chunks, when they fit), and each group of summaries when "+
					"they do not fit in one. {text} is them, a blank line apart.",
				method(SummaryMethodMapReduce)),
			prompt("stuffPrompt", "Prompt", DefaultSummaryPrompt,
				"The one prompt. {text} is every chunk, a blank line apart.", method(SummaryMethodStuff)),
			prompt("initialPrompt", "Initial prompt", DefaultSummaryPrompt,
				"The prompt for the first chunk. {text} is the chunk.", method(SummaryMethodRefine)),
			prompt("refinePrompt", "Subsequent (refine) prompt", DefaultSummaryRefinePrompt,
				"The prompt for each next chunk. {existing_answer} is the summary so far and {text} the chunk.",
				method(SummaryMethodRefine)),
			{
				Key: "outputKey", Label: "Output field", Kind: node.PropertyOptions, Default: SummaryOutputResponse,
				Options: []node.PropertyOption{
					{Label: "response", Value: SummaryOutputResponse},
					{Label: "output", Value: SummaryOutputOutput},
				},
				Description: "The field the summary lands in. The summary is written twice under it, as text and as output_text, so " +
					"expressions written for any method (response.text, output.output_text) find it.",
			},
			{
				Key: modelOptionsKey, Label: "Options", Kind: node.PropertyCollection,
				Fields: []node.PropertyDefinition{
					{
						Key: "binaryDataKey", Label: "Binary property", Kind: node.PropertyString, Default: DefaultSummaryBinaryKey,
						Description: "The binary property that holds each item's file. Left at data, an item with no " +
							"file there is read from its only file, if it has one.",
						VisibleWhen: []node.VisibilityCondition{{Key: "operationMode", Equals: SummaryInputBinary}},
					},
					{
						Key: "maxChunks", Label: "Max chunks", Kind: node.PropertyNumber, Default: float64(DefaultSummaryMaxChunks),
						Description: fmt.Sprintf("The most chunks one item may split into, at most %d. An item that splits into "+
							"more fails before any model call is made. One item costs at most %d model calls per chunk "+
							"(Map reduce; Refine makes one per chunk and Stuff one in all).", MaxSummaryMaxChunks, summaryCallsPerChunk),
					},
				},
			},
		},
		SharedSettings: sharedSettings(),
		ExecutorID:     ChainSummarizationV2ExecutorID,
		Validate:       validateChainSummarizationV2,
		PortsFor:       summarizationV2Ports,
	}
}

// summarizationV2Inputs is the port list for one configuration: the chat model
// always; the items on main, or the documents on the document port; and the
// splitter port when the chunking is left to a sub-node.
func summarizationV2Inputs(mode, chunking string) []workflow.Port {
	model := workflow.Port{
		Name: "model", DisplayName: "Chat Model", Kind: workflow.ConnectionLanguageModel,
		Required: true, MaxConnections: 1,
	}
	if mode == SummaryInputDocuments {
		// No main input: as with an insert-mode vector store, the items go
		// into the loader, and the chain reads what the loader made of them.
		return []workflow.Port{
			model,
			{Name: "document", DisplayName: "Document", Kind: workflow.ConnectionDocument, Required: true, MaxConnections: 1},
		}
	}
	ports := []workflow.Port{{Name: "main", Kind: workflow.ConnectionMain}, model}
	if chunking == SummaryChunkingAdvanced {
		ports = append(ports, workflow.Port{
			Name: "splitter", DisplayName: "Text Splitter", Kind: workflow.ConnectionTextSplitter, MaxConnections: 1,
		})
	}
	return ports
}

func summarizationV2Ports(parameters map[string]any, _ workflow.TypeVersion) ([]workflow.Port, []workflow.Port) {
	mode := textValue(parameters["operationMode"], SummaryInputJSON)
	chunking := textValue(parameters["chunkingMode"], SummaryChunkingSimple)
	return summarizationV2Inputs(mode, chunking), mainOutput()
}

// summaryPromptRequirements names the placeholders each prompt cannot do
// without: a prompt missing {text} never shows the model the text, and a refine
// prompt missing {existing_answer} forgets the summary it is refining.
var summaryPromptRequirements = []struct {
	key       string
	label     string
	variables []string
}{
	{"mapPrompt", "the individual summary prompt", []string{summaryTextVariable}},
	{"combinePrompt", "the prompt to combine", []string{summaryTextVariable}},
	{"stuffPrompt", "the prompt", []string{summaryTextVariable}},
	{"initialPrompt", "the initial prompt", []string{summaryTextVariable}},
	{"refinePrompt", "the refine prompt", []string{summaryExistingVariable, summaryTextVariable}},
}

func validateChainSummarizationV2(n workflow.Node) error {
	checks := []struct {
		key     string
		allowed []string
	}{
		{"operationMode", []string{SummaryInputJSON, SummaryInputBinary, SummaryInputDocuments}},
		{"chunkingMode", []string{SummaryChunkingSimple, SummaryChunkingAdvanced}},
		{"summarizationMethod", []string{SummaryMethodMapReduce, SummaryMethodRefine, SummaryMethodStuff}},
		{"outputKey", []string{SummaryOutputResponse, SummaryOutputOutput}},
	}
	for _, check := range checks {
		if err := summaryChoice(statementText(n.Parameters, check.key), check.key, check.allowed); err != nil {
			return err
		}
	}
	if err := summaryChunkSizes(n.Parameters); err != nil {
		return err
	}
	if raw, present := mapValue(n.Parameters[modelOptionsKey])["maxChunks"]; present && raw != nil && !expression.IsExpression(raw) {
		if _, err := summaryMaxChunks(raw); err != nil {
			return err
		}
	}
	for _, requirement := range summaryPromptRequirements {
		template, isText := n.Parameters[requirement.key].(string)
		if !isText {
			continue // absent (the default) or an expression, judged when it resolves
		}
		if err := summaryPromptComplete(template, requirement.label, requirement.variables); err != nil {
			return err
		}
	}
	return nil
}

// summaryChoice refuses a literal outside the allowed values. Empty is the
// default and an expression is judged when it resolves.
func summaryChoice(value, key string, allowed []string) error {
	if value == "" || value == "expression" {
		return nil
	}
	for _, candidate := range allowed {
		if value == candidate {
			return nil
		}
	}
	return fmt.Errorf("%s %q is not supported; use one of %s", key, value, strings.Join(allowed, ", "))
}

// summaryChunkSizes refuses literal chunk sizes the splitter cannot honour.
func summaryChunkSizes(parameters map[string]any) error {
	size, sizeSet := literalNumber(parameters["chunkSize"])
	if sizeSet && size < 1 {
		return fmt.Errorf("chunkSize must be at least 1 character")
	}
	overlap, overlapSet := literalNumber(parameters["chunkOverlap"])
	if overlapSet && overlap < 0 {
		return fmt.Errorf("chunkOverlap cannot be negative")
	}
	if !sizeSet {
		size = DefaultTextSplitterSize
	}
	if overlapSet && overlap >= size {
		return fmt.Errorf("chunkOverlap (%d) must be smaller than chunkSize (%d)", overlap, size)
	}
	return nil
}

// literalNumber reads a number parameter that is set to a literal.
func literalNumber(value any) (int, bool) {
	if value == nil || expression.IsExpression(value) {
		return 0, false
	}
	switch value.(type) {
	case float64, int:
		return int(numberValue(value)), true
	}
	return 0, false
}

func summaryMaxChunks(value any) (int, error) {
	if value == nil {
		return DefaultSummaryMaxChunks, nil
	}
	limit := numberValue(value)
	if limit < 1 || limit > MaxSummaryMaxChunks || limit != float64(int(limit)) {
		return 0, fmt.Errorf("options.maxChunks must be a whole number from 1 to %d", MaxSummaryMaxChunks)
	}
	return int(limit), nil
}

// summaryPromptComplete refuses a prompt that would leave out what it must
// carry. An empty prompt is not refused: it means the default.
func summaryPromptComplete(template, label string, variables []string) error {
	if strings.TrimSpace(template) == "" {
		return nil
	}
	present := summaryPromptVariables(template)
	for _, variable := range variables {
		if !present[variable] {
			return fmt.Errorf("%s has no {%s} placeholder, so the model would never see %s", label, variable,
				map[string]string{summaryTextVariable: "the text", summaryExistingVariable: "the summary so far"}[variable])
		}
	}
	return nil
}

// summaryPromptVariables lists the {name} placeholders a prompt holds. A
// doubled brace is a literal brace, so {{text}} is not a placeholder.
func summaryPromptVariables(template string) map[string]bool {
	found := map[string]bool{}
	for index := 0; index < len(template); index++ {
		switch {
		case strings.HasPrefix(template[index:], "{{"), strings.HasPrefix(template[index:], "}}"):
			index++
		case template[index] == '{':
			if end := strings.IndexByte(template[index+1:], '}'); end >= 0 {
				name := template[index+1 : index+1+end]
				if summaryVariableName(name) {
					found[name] = true
					index += end + 1
				}
			}
		}
	}
	return found
}

func summaryVariableName(name string) bool {
	if name == "" {
		return false
	}
	for _, r := range name {
		if !(r == '_' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9') {
			return false
		}
	}
	return true
}

// fillSummaryPrompt fills a prompt's placeholders in one pass, so text that
// itself contains "{text}" is sent as written rather than filled again. A
// doubled brace becomes one; a placeholder with no value stays as written.
func fillSummaryPrompt(template string, values map[string]string) string {
	var filled strings.Builder
	filled.Grow(len(template))
	for index := 0; index < len(template); index++ {
		switch {
		case strings.HasPrefix(template[index:], "{{"):
			filled.WriteByte('{')
			index++
		case strings.HasPrefix(template[index:], "}}"):
			filled.WriteByte('}')
			index++
		case template[index] == '{':
			if end := strings.IndexByte(template[index+1:], '}'); end >= 0 {
				if value, known := values[template[index+1:index+1+end]]; known {
					filled.WriteString(value)
					index += end + 1
					continue
				}
			}
			filled.WriteByte('{')
		default:
			filled.WriteByte(template[index])
		}
	}
	return filled.String()
}

// summarySettings is one item's resolved configuration.
type summarySettings struct {
	method        string
	mapPrompt     string
	combinePrompt string
	stuffPrompt   string
	initialPrompt string
	refinePrompt  string
	outputKey     string
	maxChunks     int
}

// readSummarySettings reads the settings an item's parameters resolved to,
// refusing a choice or prompt that would not run.
//
// authored holds them as they were written: a prompt made by an expression can
// hold the text itself, {{ $json.text }} in place of {text}, and goes as it is.
func readSummarySettings(resolved, authored map[string]any) (summarySettings, error) {
	settings := summarySettings{
		method:    strings.TrimSpace(textValue(resolved["summarizationMethod"], SummaryMethodMapReduce)),
		outputKey: strings.TrimSpace(textValue(resolved["outputKey"], SummaryOutputResponse)),
	}
	if err := summaryChoice(settings.method, "summarizationMethod",
		[]string{SummaryMethodMapReduce, SummaryMethodRefine, SummaryMethodStuff}); err != nil {
		return summarySettings{}, err
	}
	if err := summaryChoice(settings.outputKey, "outputKey", []string{SummaryOutputResponse, SummaryOutputOutput}); err != nil {
		return summarySettings{}, err
	}
	limit, err := summaryMaxChunks(mapValue(resolved[modelOptionsKey])["maxChunks"])
	if err != nil {
		return summarySettings{}, err
	}
	settings.maxChunks = limit
	prompts := map[string]*string{
		"mapPrompt": &settings.mapPrompt, "combinePrompt": &settings.combinePrompt, "stuffPrompt": &settings.stuffPrompt,
		"initialPrompt": &settings.initialPrompt, "refinePrompt": &settings.refinePrompt,
	}
	defaults := map[string]string{
		"mapPrompt": DefaultSummaryPrompt, "combinePrompt": DefaultSummaryCombinePrompt, "stuffPrompt": DefaultSummaryPrompt,
		"initialPrompt": DefaultSummaryPrompt, "refinePrompt": DefaultSummaryRefinePrompt,
	}
	for _, requirement := range summaryPromptRequirements {
		template := textValue(resolved[requirement.key], "")
		if strings.TrimSpace(template) == "" {
			template = defaults[requirement.key]
		}
		if !expression.IsExpression(authored[requirement.key]) {
			if err := summaryPromptComplete(template, requirement.label, requirement.variables); err != nil {
				return summarySettings{}, err
			}
		}
		*prompts[requirement.key] = template
	}
	return settings, nil
}

// summaryJob is one summary to write: the texts it covers, the item its
// parameters resolve against, and, for documents, the item they came from.
type summaryJob struct {
	item   workflow.Item
	texts  []string
	paired *workflow.PairedItem
	split  bool
	// binary reads the text from the file the item carries.
	binary bool
}

// itemTexts reads every text value in an item, depth first and in key order,
// each one a document of its own. Numbers and booleans are not text.
func itemTexts(value any, texts []string) []string {
	switch typed := value.(type) {
	case string:
		if text := strings.TrimSpace(typed); text != "" {
			texts = append(texts, text)
		}
	case []any:
		for _, member := range typed {
			texts = itemTexts(member, texts)
		}
	case map[string]any:
		keys := make([]string, 0, len(typed))
		for key := range typed {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		for _, key := range keys {
			texts = itemTexts(typed[key], texts)
		}
	}
	return texts
}

// documentJobs groups the loader's documents by the item they came from. The
// loader writes the chunks of one item one after another, and the runner
// records each chunk as made from that item, so a change of item starts the
// next summary. Documents with no lineage at all are one summary, which is
// what a loader that is not tied to items hands over.
//
// A blank document still opens its item's summary, so an item whose
// documents are all blank is refused like an item with no text, rather than
// dropped from the output without a word.
func documentJobs(documents []workflow.Item) []summaryJob {
	jobs := make([]summaryJob, 0)
	last := ""
	for _, document := range documents {
		text := documentText(document.JSON, "pageContent")
		source := documentSource(document.Paired)
		key := originKey(source)
		if len(jobs) == 0 || key != last {
			var paired *workflow.PairedItem
			if source != nil {
				copied := *source
				paired = &copied
			}
			jobs = append(jobs, summaryJob{item: workflow.Item{JSON: document.JSON}, paired: paired})
			last = key
		}
		if strings.TrimSpace(text) != "" {
			jobs[len(jobs)-1].texts = append(jobs[len(jobs)-1].texts, text)
		}
	}
	return jobs
}

// documentSource is the item a document was made from: the origin a fan-out
// records as its parent, or the document's own origin when the loader made one
// document of the item.
func documentSource(paired *workflow.PairedItem) *workflow.PairedItem {
	if paired == nil {
		return nil
	}
	if paired.Parent != nil {
		return paired.Parent
	}
	return paired
}

// originKey names an origin for grouping. The hop is left out: every
// delivered copy records a hop of its own, and the origin is what two chunks
// of one item share.
func originKey(origin *workflow.PairedItem) string {
	if origin == nil {
		return ""
	}
	return fmt.Sprintf("%s|%s|%d|%d|%t", origin.SourceNodeID, origin.SourcePort, origin.RunIndex, origin.ItemIndex, origin.Lost)
}

// executeChainSummarizationV2 writes one summary per item (or per loader
// item), each under the configured output key.
func (executor *RootChainExecutor) executeChainSummarizationV2(ctx context.Context, ir workflow.IRNode, input workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
	model, err := executor.resolveChainModel(ctx, ir, input, request)
	if err != nil {
		return nil, err
	}
	mode := strings.TrimSpace(textValue(ir.Parameters["operationMode"], SummaryInputJSON))
	var jobs []summaryJob
	switch mode {
	case SummaryInputDocuments:
		jobs = documentJobs(input["document"])
	case SummaryInputJSON:
		for _, item := range input["main"] {
			jobs = append(jobs, summaryJob{item: item, split: true})
		}
	case SummaryInputBinary:
		for _, item := range input["main"] {
			jobs = append(jobs, summaryJob{item: item, split: true, binary: true})
		}
	default:
		return nil, fmt.Errorf("node %q: operationMode %q is not supported", ir.Name, mode)
	}

	// splitterPort is the Text Splitter to read for each item, when one of its
	// settings is an expression.
	var splitterPort []workflow.Item
	var splitter *splitterConfig
	if mode != SummaryInputDocuments && textValue(ir.Parameters["chunkingMode"], SummaryChunkingSimple) == SummaryChunkingAdvanced {
		// A Text Splitter on the port decides the chunks. With none
		// connected, nothing splits the text: each text is one chunk.
		descriptor, found, descriptorErr := soleDescriptor(input["splitter"], "splitter")
		if descriptorErr != nil {
			return nil, fmt.Errorf("node %q: %w", ir.Name, descriptorErr)
		}
		if found && textValue(descriptor["kind"], "") == splitterDescriptorKind {
			if readsItem(descriptor) {
				splitterPort = input["splitter"]
			}
			config := splitterConfigOf(input["splitter"])
			splitter = &config
		}
	}

	parameters := ir.Parameters
	if mode == SummaryInputBinary {
		// Text to Summarize is a JSON-mode field; a value left behind from
		// that mode is neither read nor resolved here.
		parameters = make(map[string]any, len(ir.Parameters))
		for key, value := range ir.Parameters {
			if key != "textToSummarize" {
				parameters[key] = value
			}
		}
	}
	out := make([]workflow.Item, 0, len(jobs))
	calls := chainCallLog(request)
	var files engine.HeldFiles
	defer files.Release(ctx)
	var asked int64 // for the text of the item's file, when that is a PDF
	defer func() { runmemory.Return(ctx, asked) }()
	for index, job := range jobs {
		runmemory.Return(ctx, asked)
		asked = 0
		calls.BeginItem(index)
		// How errors name the item: its place in the node's whole input, which
		// the runner's offset gives when it hands over one item at a time.
		number := request.ItemOffset + index + 1
		scope := expressionContext(job.item, input, request, index)
		resolved, err := expression.Resolve(parameters, scope)
		if err != nil {
			return nil, fmt.Errorf("node %q: %w", ir.Name, err)
		}
		answering, err := model.forItem(scope)
		if err != nil {
			return nil, err
		}
		settings, err := readSummarySettings(resolved, ir.Parameters)
		if err != nil {
			return nil, fmt.Errorf("node %q: item %d: %w", ir.Name, number, err)
		}
		chunks := job.texts
		if job.binary {
			text, taken, readErr := summaryFileText(ctx, &files, ir, request, resolved, job.item)
			asked = taken
			if readErr != nil {
				return nil, fmt.Errorf("node %q: item %d: %w", ir.Name, number, readErr)
			}
			// A file with no text is refused here: the chunking below would
			// otherwise fall back to the item's JSON, and summarize (and send
			// the model) fields nobody chose to send.
			if strings.TrimSpace(text) == "" {
				return nil, fmt.Errorf("node %q: item %d has no text to summarize: its file holds none "+
					"(a scanned PDF needs OCR first)", ir.Name, number)
			}
			// The file's text is what the chunking reads, in place of the
			// item's JSON.
			resolved["textToSummarize"] = text
			// The file is not needed any more, and a model takes its time.
			files.Keep(ctx, summaryTextTakes(int64(len(text)))-asked)
		}
		if splitterPort != nil {
			config, err := splitterFor(ctx, splitterPort, request, scope)
			if err != nil {
				return nil, err
			}
			splitter = &config
		}
		if job.split {
			// A file's text is always named; only a JSON item may fall back
			// to its own text values, and only when the author named none.
			named := job.binary || chainParameterSet(parameters["textToSummarize"])
			chunks, err = summaryItemChunks(resolved, named, job.item, splitter)
			if err != nil {
				return nil, fmt.Errorf("node %q: item %d: %w", ir.Name, number, err)
			}
		}
		if len(chunks) == 0 {
			if mode == SummaryInputDocuments {
				return nil, fmt.Errorf("node %q: item %d has no text to summarize: every document the loader handed "+
					"over for it is blank; check the loader's text field", ir.Name, number)
			}
			return nil, fmt.Errorf("node %q: item %d has no text to summarize; set textToSummarize or give the item a text value", ir.Name, number)
		}
		if len(chunks) > settings.maxChunks {
			return nil, fmt.Errorf("node %q: item %d splits into %d chunks, more than the %d this chain may summarize "+
				"for one item; raise Options > Max chunks (at most %d) or the chunk size", ir.Name, number, len(chunks),
				settings.maxChunks, MaxSummaryMaxChunks)
		}
		var finishReason string
		summary, err := executor.summarizeChunks(ctx, ir, request, calls, answering, settings, chunks, &finishReason)
		if err != nil {
			return nil, err
		}
		written := map[string]any{"text": summary, "output_text": summary}
		// Beside the summary, so a workflow can tell a complete one from one
		// the token limit cut.
		if finishReason != "" {
			written["finishReason"] = finishReason
		}
		out = append(out, workflow.Item{
			JSON:   map[string]any{settings.outputKey: written},
			Paired: job.paired,
		})
	}
	return workflow.NodeOutput{out}, nil
}

// summaryFileText reads the text of the file an item carries, for binary
// input: the binary property Options > Binary Property names, or the item's
// only file. A PDF's text layer, and text files (plain, CSV, Markdown, HTML,
// XML, JSON) as they are; any other kind is refused by name, rather than
// summarized as bytes. asked is the memory that the text has besides what files hold.
func summaryFileText(ctx context.Context, files *engine.HeldFiles, ir workflow.IRNode, request engine.Request, resolved map[string]any, item workflow.Item) (text string, asked int64, err error) {
	key := strings.TrimSpace(textValue(mapValue(resolved[modelOptionsKey])["binaryDataKey"], DefaultSummaryBinaryKey))
	if key == "" {
		key = DefaultSummaryBinaryKey
	}
	ref, found := item.Binary[key]
	if !found || ref.ID == "" {
		// Only a property left at its default falls back to the item's one
		// file: a property someone named and the item lacks is a mistake to
		// report, not a file to guess.
		if key != DefaultSummaryBinaryKey || len(item.Binary) != 1 {
			return "", 0, fmt.Errorf("it has no file in binary property %q to summarize; set Options > Binary property "+
				"to the property that holds it", key)
		}
		for _, only := range item.Binary {
			ref = only
		}
		if ref.ID == "" {
			return "", 0, fmt.Errorf("it has no file in binary property %q to summarize", key)
		}
	}
	return itemFileText(ctx, files, ir, request, ref, fileFormatAuto)
}

// itemFileText is the text of one file, and the memory it has besides what
// files hold.
func itemFileText(ctx context.Context, files *engine.HeldFiles, ir workflow.IRNode, request engine.Request, ref workflow.BinaryRef, format string) (text string, asked int64, err error) {
	if request.Binaries == nil {
		return "", 0, fmt.Errorf("binary storage is not configured on this install")
	}
	if err := files.Hold(ctx, request.Binaries, summaryFileCopies, maxSummaryFileBytes, ref); err != nil {
		return "", 0, fmt.Errorf("read its file: %w", err)
	}
	body, meta, err := request.Binaries.Get(ref.ID)
	if err != nil {
		return "", 0, fmt.Errorf("read its file: %w", err)
	}
	defer body.Close()
	payload, err := readWhole(body, meta.Size, maxSummaryFileBytes)
	if err != nil {
		return "", 0, fmt.Errorf("read its file: %w", err)
	}
	if len(payload) > maxSummaryFileBytes {
		return "", 0, fmt.Errorf("its file is larger than the %d MB this step reads", maxSummaryFileBytes>>20)
	}
	mediaType := strings.ToLower(strings.TrimSpace(firstNonEmpty(meta.MediaType, ref.MediaType)))
	if semicolon := strings.Index(mediaType, ";"); semicolon >= 0 {
		mediaType = strings.TrimSpace(mediaType[:semicolon])
	}
	name := strings.ToLower(firstNonEmpty(meta.FileName, ref.FileName))
	untyped := mediaType == "" || mediaType == "application/octet-stream"
	detected := format == fileFormatAuto
	switch {
	case format == fileFormatPDF || detected && (mediaType == "application/pdf" || untyped && (strings.HasSuffix(name, ".pdf") || bytes.HasPrefix(payload, []byte("%PDF-")))):
		return extractPDFText(ctx, payload, summaryTextTakes)
	case format == fileFormatWord || detected && isWordFile(mediaType, name, payload):
		return extractText(ctx, payload, func(memory *stepMemory, payload []byte, then func(letters int64) int64) (string, int64, error) {
			memory.warn = func(text string) { warnOnRun(ir, request, text) }
			return readDocumentText(memory, payload, then)
		}, summaryTextTakes)
	case format == fileFormatText || strings.HasPrefix(mediaType, "text/") || summaryTextTypes[mediaType] || untyped && summaryTextExtension(name):
		if !utf8.Valid(payload) {
			return "", 0, fmt.Errorf("its file (%s) is not valid UTF-8 text", firstNonEmpty(mediaType, name))
		}
		return string(payload), 0, nil
	}
	return "", 0, fmt.Errorf("its file is %s, which this step cannot read text from: it reads PDF, Word (.docx), plain text, "+
		"CSV, Markdown, HTML, XML and JSON. Convert the file to text first (Extract From File)", firstNonEmpty(mediaType, name, "of no known type"))
}

// maxSummaryFileBytes bounds the file binary input reads into memory, and
// summaryFileCopies is how often that is there: the file, its text and the parts.
const (
	maxSummaryFileBytes = 64 << 20
	summaryFileCopies   = 3
)

// summaryTextTakes is what a text takes while the model answers. It is there a second
// time in the parts, or in what is sent.
func summaryTextTakes(letters int64) int64 { return 2 * letters }

// summaryTextTypes are the non-text/* media types binary input reads as text.
var summaryTextTypes = map[string]bool{
	"application/json": true, "application/xml": true, "application/x-yaml": true, "application/yaml": true,
	"application/csv": true, "application/x-ndjson": true,
}

// summaryTextExtension reports a file name binary input reads as text when the
// file came with no media type of its own.
func summaryTextExtension(name string) bool {
	for _, extension := range []string{".txt", ".md", ".markdown", ".csv", ".tsv", ".json", ".xml", ".html", ".htm", ".yaml", ".yml", ".log"} {
		if strings.HasSuffix(name, extension) {
			return true
		}
	}
	return false
}

// summaryItemChunks reads one item's text and splits it: the named text, or
// every text value in the item, each split on its own. named says the text
// was set (chainParameterSet): a set text that resolves to nothing is refused,
// because reading the whole item in its place sends the model every string
// the item holds — ids and email addresses included — that nobody chose.
func summaryItemChunks(resolved map[string]any, named bool, item workflow.Item, splitter *splitterConfig) ([]string, error) {
	var texts []string
	if text := strings.TrimSpace(textValue(resolved["textToSummarize"], "")); text != "" {
		texts = []string{text}
	} else if named {
		return nil, fmt.Errorf("the text to summarize is empty: textToSummarize is set but resolved to no text; check the expression and the field it reads")
	} else {
		texts = itemTexts(item.JSON, nil)
	}
	if textValue(resolved["chunkingMode"], SummaryChunkingSimple) == SummaryChunkingAdvanced {
		if splitter == nil {
			return texts, nil
		}
		chunks := make([]string, 0, len(texts))
		for _, text := range texts {
			chunks = append(chunks, splitter.split(text)...)
		}
		return chunks, nil
	}
	size := DefaultTextSplitterSize
	if raw, present := resolved["chunkSize"]; present && raw != nil {
		size = int(numberValue(raw))
	}
	overlap := DefaultTextSplitterOverlap
	if raw, present := resolved["chunkOverlap"]; present && raw != nil {
		overlap = int(numberValue(raw))
	}
	if size < 1 {
		return nil, fmt.Errorf("chunkSize must be at least 1 character")
	}
	if overlap < 0 || overlap >= size {
		return nil, fmt.Errorf("chunkOverlap (%d) must be from 0 to less than chunkSize (%d)", overlap, size)
	}
	chunks := make([]string, 0, len(texts))
	for _, text := range texts {
		chunks = append(chunks, splitRecursive(text, size, overlap, nil)...)
	}
	return chunks, nil
}

// summarizeChunks runs one summary by the configured method. finish receives
// the finish reason of the call that wrote the summary, the last one, or of one
// before it that the token limit cut: the summary lacks what that one left out.
func (executor *RootChainExecutor) summarizeChunks(ctx context.Context, ir workflow.IRNode, request engine.Request, calls *ai.CallRecorder, model resolvedModel, settings summarySettings, chunks []string, finish *string) (string, error) {
	ask := func(template string, values map[string]string) (string, error) {
		answer, err := executor.chain.completeChainItem(ctx, ir, request, calls, model,
			chainModelRequest(model, []ai.Message{{Role: ai.RoleUser, Content: fillSummaryPrompt(template, values)}}),
			nil, 0, false)
		if err != nil {
			return "", err
		}
		if !ai.CutAtTokenLimit(*finish) {
			*finish, _ = answer.JSON["finishReason"].(string)
		}
		text, _ := answer.JSON["text"].(string)
		return strings.TrimSpace(text), nil
	}
	switch settings.method {
	case SummaryMethodStuff:
		return ask(settings.stuffPrompt, map[string]string{summaryTextVariable: strings.Join(chunks, "\n\n")})
	case SummaryMethodRefine:
		summary, err := ask(settings.initialPrompt, map[string]string{summaryTextVariable: chunks[0]})
		if err != nil {
			return "", err
		}
		for _, chunk := range chunks[1:] {
			summary, err = ask(settings.refinePrompt, map[string]string{
				summaryExistingVariable: summary, summaryTextVariable: chunk,
			})
			if err != nil {
				return "", err
			}
		}
		return summary, nil
	default: // map_reduce
		fits := func(parts []string) bool {
			combined := fillSummaryPrompt(settings.combinePrompt, map[string]string{summaryTextVariable: strings.Join(parts, "\n\n")})
			return len(estimateTokens(combined)) < summaryCombineTokenBudget
		}
		combine := func(parts []string) (string, error) {
			return ask(settings.combinePrompt, map[string]string{summaryTextVariable: strings.Join(parts, "\n\n")})
		}
		if fits(chunks) {
			return combine(chunks)
		}
		parts := make([]string, 0, len(chunks))
		for _, chunk := range chunks {
			summary, err := ask(settings.mapPrompt, map[string]string{summaryTextVariable: chunk})
			if err != nil {
				return "", err
			}
			parts = append(parts, summary)
		}
		for round := 0; round < summaryCollapseRounds && !fits(parts); round++ {
			groups := summaryGroups(parts, fits)
			if len(groups) >= len(parts) {
				break // no grouping would leave fewer parts: combine them as they are
			}
			collapsed := make([]string, 0, len(groups))
			for _, group := range groups {
				summary, err := combine(group)
				if err != nil {
					return "", err
				}
				collapsed = append(collapsed, summary)
			}
			parts = collapsed
		}
		return combine(parts)
	}
}

// summaryGroups packs consecutive parts into groups whose combine prompt fits
// the budget, each group as full as it can be. A part too long to fit even
// alone is a group of its own.
func summaryGroups(parts []string, fits func([]string) bool) [][]string {
	groups := make([][]string, 0, len(parts))
	var current []string
	for _, part := range parts {
		if len(current) > 0 && !fits(append(current[:len(current):len(current)], part)) {
			groups = append(groups, current)
			current = nil
		}
		current = append(current, part)
	}
	if len(current) > 0 {
		groups = append(groups, current)
	}
	return groups
}

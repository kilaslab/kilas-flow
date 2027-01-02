package nodes

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/expression"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/runmemory"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// Executor IDs for the RAG cluster sub-nodes.
const (
	DocumentLoaderExecutorID = "core.documentLoader"
	TextSplitterExecutorID   = "core.textSplitter"
)

// Node types for the RAG cluster sub-nodes.
const (
	DocumentLoaderNodeType = "kilasflow.documentLoader"
	TextSplitterNodeType   = "kilasflow.textSplitter"
)

// Vector store modes that match n8n's Vector Store parameter. Native KilasFlow
// workflows keep using `operation` and stay on the main channel; imported
// graphs write `mode` and attach embeddings / documents on typed ports.
const (
	VectorModeInsert           = "insert"
	VectorModeGetMany          = "getMany"
	VectorModeRetrieveAsTool   = "retrieve-as-tool"
	embeddingsDescriptorKind   = "embeddings"
	splitterDescriptorKind     = "textSplitter"
	DefaultTextSplitterSize    = 1000
	DefaultTextSplitterOverlap = 200
)

// What a data loader reads. Where its files are is under n8n's names, and the
// source is not: an import from before this setting still holds n8n's
// dataType for files, and reads the Text that was written in its place.
const (
	LoaderSourceKey       = "source"
	loaderReadsText       = "text"
	LoaderReadsFiles      = "files"
	loaderFileModeKey     = "binaryMode"
	loaderEveryFile       = "allInputData"
	loaderOneFile         = "specificField"
	loaderFilePropertyKey = "binaryDataKey"
	// LoaderFormatKey is how the files are read. An import from before it also holds
	// n8n's loader, which nothing here reads.
	LoaderFormatKey = "fileFormat"
)

// How a file's text is read.
const (
	fileFormatAuto = "auto"
	fileFormatPDF  = ExtractOperationPDF
	fileFormatWord = ExtractOperationDOCX
	fileFormatText = ExtractOperationText
)

func documentLoaderNode() node.Definition {
	readsText := []node.VisibilityCondition{{Key: LoaderSourceKey, Equals: loaderReadsText}}
	return node.Definition{
		Type:        DocumentLoaderNodeType,
		Version:     workflow.V(1),
		DisplayName: "Default Data Loader",
		Description: "Turns the text or the files of incoming items into documents for a Vector Store. Connect a Text Splitter to chunk them.",
		Category:    "AI",
		Group:       []node.NodeGroup{node.GroupTransform},
		Icon:        &node.NodeIcon{Light: "builtin:layers"},
		IconColor:   "#a855f7",
		Inputs: []workflow.Port{
			{Name: "main", Kind: workflow.ConnectionMain},
			{Name: "splitter", Kind: workflow.ConnectionTextSplitter},
		},
		Outputs: []workflow.Port{{Name: "document", Kind: workflow.ConnectionDocument}},
		Parameters: []node.PropertyDefinition{
			{
				Key: LoaderSourceKey, Label: "Type of data", Kind: node.PropertyOptions, Default: loaderReadsText,
				Options: []node.PropertyOption{
					{Label: "Text", Value: loaderReadsText},
					{Label: "Files", Value: LoaderReadsFiles},
				},
				Description: "Files reads the text of a PDF, a Word document (.docx), a plain text, CSV, Markdown, HTML, XML or JSON file that an item carries.",
			},
			{
				Key: loaderFileModeKey, Label: "Files to read", Kind: node.PropertyOptions, Default: loaderEveryFile,
				Options: []node.PropertyOption{
					{Label: "Every file of the item", Value: loaderEveryFile},
					{Label: "One binary property", Value: loaderOneFile},
				},
				VisibleWhen: []node.VisibilityCondition{{Key: LoaderSourceKey, Equals: LoaderReadsFiles}},
			},
			{
				Key: loaderFilePropertyKey, Label: "Binary property", Kind: node.PropertyString, Default: DefaultSummaryBinaryKey,
				Description: "The binary property that holds the file.",
				VisibleWhen: []node.VisibilityCondition{
					{Key: LoaderSourceKey, Equals: LoaderReadsFiles}, {Key: loaderFileModeKey, Equals: loaderOneFile},
				},
			},
			{
				Key: LoaderFormatKey, Label: "File format", Kind: node.PropertyOptions, Default: fileFormatAuto,
				Options: []node.PropertyOption{
					{Label: "Detect per file", Value: fileFormatAuto},
					{Label: "PDF", Value: fileFormatPDF},
					{Label: "Word document (.docx)", Value: fileFormatWord},
					{Label: "Text", Value: fileFormatText},
				},
				Description: "Detect per file goes by the file's type, and by its name and contents where it has none. Choose a format for files with a wrong type. Text is for plain text, CSV, Markdown, HTML, XML and JSON.",
				VisibleWhen: []node.VisibilityCondition{{Key: LoaderSourceKey, Equals: LoaderReadsFiles}},
			},
			{
				Key: "text", Label: "Text", Kind: node.PropertyString, VisibleWhen: readsText,
				TypeOptions: &node.TypeOptions{Rows: 3},
				Description: "The document text for each item, such as {{ $json.body.text }}. An object or a list is written as JSON. Left empty, the text comes from Text field.",
			},
			{
				Key: "textField", Label: "Text field", Kind: node.PropertyString, Default: "text", VisibleWhen: readsText,
				TypeOptions: &node.TypeOptions{FieldNames: node.FieldNamesOne},
				Description: "The name of the field that holds the document text, not an expression. Also accepts pageContent and content.",
			},
			{
				Key: "metadata", Label: "Metadata", Kind: node.PropertyFixedCollection,
				TypeOptions: &node.TypeOptions{MultipleValues: true, MultipleValueButtonText: "Add metadata"},
				Description: "Values stored beside each document, which a search can filter on. One wins over the same name in Metadata field.",
				Groups: []node.PropertyGroup{{Key: "values", Label: "Metadata", Fields: []node.PropertyDefinition{
					{Key: "name", Label: "Name", Kind: node.PropertyString, Required: true},
					{Key: "value", Label: "Value", Kind: node.PropertyString},
				}}},
			},
			{
				Key: "metadataField", Label: "Metadata field", Kind: node.PropertyString, Default: "metadata",
				Description: "The name of a field that holds an object, not an expression. The object is stored beside every document.",
			},
		},
		SharedSettings: sharedSettings(),
		ExecutorID:     DocumentLoaderExecutorID,
		ValidateNew:    validateDocumentLoaderNames,
		Codex:          &node.NodeCodex{Categories: []string{"AI"}, Subcategories: map[string][]string{"AI": {"Document Loaders"}}},
	}
}

// validateDocumentLoaderNames refuses an expression where the loader takes the name
// of a field: an item has none that is called as the expression reads.
func validateDocumentLoaderNames(n workflow.Node) error {
	readsText := textValue(n.Parameters[LoaderSourceKey], loaderReadsText) == loaderReadsText && blankTemplate(n.Parameters["text"])
	if readsText && refuseExpression("Text field", n.Parameters["textField"]) != nil {
		return fmt.Errorf("%q takes the name of a field, not an expression: switch it to Fixed and write the name, such as body, or put the expression in %q", "Text field", "Text")
	}
	if refuseExpression("Metadata field", n.Parameters["metadataField"]) != nil {
		return fmt.Errorf("%q takes the name of a field, not an expression: switch it to Fixed and write the name, such as details, or put the expression in a value under %q", "Metadata field", "Metadata")
	}
	return nil
}

func textSplitterNode() node.Definition {
	return node.Definition{
		Type:        TextSplitterNodeType,
		Version:     workflow.V(1),
		DisplayName: "Recursive Character Text Splitter",
		Description: "Splits documents into overlapping chunks by paragraph, line, then word.",
		Category:    "AI",
		Group:       []node.NodeGroup{node.GroupTransform},
		Icon:        &node.NodeIcon{Light: "builtin:scissors"},
		IconColor:   "#a855f7",
		Inputs:      nil,
		Outputs:     []workflow.Port{{Name: "splitter", Kind: workflow.ConnectionTextSplitter}},
		Parameters: []node.PropertyDefinition{
			{
				Key: "chunkSize", Label: "Chunk size", Kind: node.PropertyNumber, Default: float64(DefaultTextSplitterSize),
				Description: "Maximum characters in one chunk.",
			},
			{
				Key: "chunkOverlap", Label: "Chunk overlap", Kind: node.PropertyNumber, Default: float64(DefaultTextSplitterOverlap),
				Description: "Characters repeated from the previous chunk so a split does not lose a sentence.",
			},
		},
		SharedSettings: sharedSettings(),
		ExecutorID:     TextSplitterExecutorID,
		ValidateNew:    checkSplitterSizes,
		Codex:          &node.NodeCodex{Categories: []string{"AI"}, Subcategories: map[string][]string{"AI": {"Text Splitters"}}},
	}
}

func executeDocumentLoader(ctx context.Context, ir workflow.IRNode, input workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	items := input["main"]
	if len(items) == 0 {
		return workflow.NodeOutput{[]workflow.Item{}}, nil
	}
	splitter, splitterReadsItem := splitterConfigOf(input["splitter"]), portsReadItem(input)
	documents := make([]workflow.Item, 0, len(items))
	// Only these are evaluated: an imported node also keeps n8n options
	// that nothing here reads, and one of those must not fail the run.
	perItem := map[string]any{}
	readsFiles := textValue(ir.Parameters[LoaderSourceKey], loaderReadsText) == LoaderReadsFiles
	if readsFiles && textValue(ir.Parameters[loaderFileModeKey], loaderEveryFile) == loaderOneFile {
		perItem[loaderFilePropertyKey] = ir.Parameters[loaderFilePropertyKey]
	}
	if format := ir.Parameters[LoaderFormatKey]; readsFiles && format != nil {
		perItem[LoaderFormatKey] = format
	}
	var files engine.HeldFiles
	defer files.Release(ctx)
	writtenText := !readsFiles && !blankTemplate(ir.Parameters["text"])
	if writtenText {
		perItem["text"] = ir.Parameters["text"]
	}
	if ir.Parameters["metadata"] != nil {
		perItem["metadata"] = ir.Parameters["metadata"]
	}
	// The text's field is not read beside a file or a written text.
	if expression.IsExpression(ir.Parameters["textField"]) && !readsFiles && !writtenText {
		perItem["textField"] = ir.Parameters["textField"]
	}
	if expression.IsExpression(ir.Parameters["metadataField"]) {
		perItem["metadataField"] = ir.Parameters["metadataField"]
	}
	// fieldNamed is the field of an item that the text or the metadata is in.
	fieldNamed := func(resolved map[string]any, key, usual string) (string, error) {
		value, computed := resolved[key]
		if computed && textValue(value, "") == "" {
			return "", fmt.Errorf("the expression in %s gave nothing; it must give a field's name", key)
		}
		if !computed {
			value = ir.Parameters[key]
		}
		return strings.TrimSpace(textValue(value, usual)), nil
	}
	for index, item := range items {
		resolved := map[string]any{}
		if len(perItem) > 0 {
			var err error
			if resolved, err = expression.Resolve(perItem, expressionContext(item, input, request, index)); err != nil {
				return nil, fmt.Errorf("node %q: item %d: %w", ir.Name, request.ItemOffset+index+1, err)
			}
		}
		textField, err := fieldNamed(resolved, "textField", "text")
		if err != nil {
			return nil, fmt.Errorf("node %q: item %d: %w", ir.Name, request.ItemOffset+index+1, err)
		}
		textField = cmp.Or(textField, "text")
		metadataField, err := fieldNamed(resolved, "metadataField", "metadata")
		if err != nil {
			return nil, fmt.Errorf("node %q: item %d: %w", ir.Name, request.ItemOffset+index+1, err)
		}
		var text string
		var texts []string
		if readsFiles {
			var err error
			if texts, err = loaderFileTexts(ctx, &files, ir, request, item, resolved); err != nil {
				return nil, fmt.Errorf("node %q: item %d: %w", ir.Name, request.ItemOffset+index+1, err)
			}
		} else if writtenText {
			var err error
			if text, err = loaderText(resolved["text"]); err != nil {
				return nil, fmt.Errorf("node %q: item %d: %w", ir.Name, request.ItemOffset+index+1, err)
			}
			if text == "" {
				return nil, fmt.Errorf("node %q: item %d carries no text: Text is empty for it", ir.Name, request.ItemOffset+index+1)
			}
		} else if text = documentText(item.JSON, textField); strings.TrimSpace(text) == "" {
			return nil, fmt.Errorf("node %q: item %d carries no text in %q, pageContent, content or data", ir.Name, request.ItemOffset+index+1, textField)
		}
		metadata, err := vectorObject(item.JSON[metadataField])
		if err != nil {
			return nil, fmt.Errorf("node %q: item %d carries metadata that is not a JSON object", ir.Name, request.ItemOffset+index+1)
		}
		if metadata == nil {
			metadata = map[string]any{}
		}
		if metadata, err = withLoaderMetadata(metadata, resolved["metadata"]); err != nil {
			return nil, fmt.Errorf("node %q: item %d: %w", ir.Name, request.ItemOffset+index+1, err)
		}
		copyDocumentIdentity(metadata, item.JSON)
		if !readsFiles {
			texts = []string{text}
		}
		if splitterReadsItem {
			if splitter, err = splitterFor(ctx, input["splitter"], request, expressionContext(item, input, request, index)); err != nil {
				return nil, err
			}
		}
		for _, text := range texts {
			for _, chunk := range splitter.split(text) {
				meta, cloneErr := cloneItemJSON(metadata)
				if cloneErr != nil {
					return nil, fmt.Errorf("node %q: item %d metadata is not JSON-serialisable: %w", ir.Name, request.ItemOffset+index+1, cloneErr)
				}
				documents = append(documents, workflow.Item{JSON: map[string]any{
					"pageContent": chunk,
					"text":        chunk,
					"metadata":    meta,
				}, Paired: item.Paired})
			}
		}
	}
	return workflow.NodeOutput{documents}, nil
}

// loaderFileTexts is the text of every file an item carries, or of the one in
// the binary property that the node names.
func loaderFileTexts(ctx context.Context, files *engine.HeldFiles, ir workflow.IRNode, request engine.Request, item workflow.Item, resolved map[string]any) ([]string, error) {
	keys := slices.Sorted(maps.Keys(item.Binary))
	if named, one := resolved[loaderFilePropertyKey]; one {
		keys = []string{strings.TrimSpace(textValue(named, DefaultSummaryBinaryKey))}
	}
	if len(keys) == 0 {
		return nil, fmt.Errorf("it carries no file: connect a step that gives one, such as a download, or set Type of data to Text")
	}
	format := textValue(resolved[LoaderFormatKey], fileFormatAuto)
	switch format {
	case fileFormatAuto, fileFormatPDF, fileFormatWord, fileFormatText:
	default:
		return nil, fmt.Errorf("File format must be %s, %s, %s or %s, not %q", fileFormatAuto, fileFormatPDF, fileFormatWord, fileFormatText, format)
	}
	texts := make([]string, 0, len(keys))
	for _, key := range keys {
		ref, found := item.Binary[key]
		if !found || ref.ID == "" {
			return nil, fmt.Errorf("it has no file in binary property %q; set Binary property to the property that holds it", key)
		}
		text, asked, err := itemFileText(ctx, files, ir, request, ref, format)
		if err != nil {
			return nil, err
		}
		// The chunks are part of what the step gives on, which is counted there.
		runmemory.Return(ctx, asked)
		if strings.TrimSpace(text) == "" {
			return nil, fmt.Errorf("its file in binary property %q holds no text (a scanned PDF needs OCR first)", key)
		}
		texts = append(texts, text)
	}
	return texts, nil
}

// blankTemplate reports a parameter nobody filled in, as text or as an
// expression.
func blankTemplate(value any) bool {
	if expression.IsExpression(value) {
		value = value.(map[string]any)["value"]
	}
	text, isText := value.(string)
	return value == nil || isText && strings.TrimSpace(text) == ""
}

// loaderText is an evaluated Text as a document holds it. An object or a list
// is JSON with its <, > and & as they are, since the text is searched and read
// by a model.
func loaderText(value any) (string, error) {
	switch value.(type) {
	case map[string]any, []any:
		encoded, err := encodeJSONFile(value, nil)
		if err != nil {
			return "", err
		}
		return string(encoded), nil
	}
	return strings.TrimSpace(textValue(value, "")), nil
}

// withLoaderMetadata is an item's metadata with the node's evaluated Metadata
// rows on top. It is a copy, because the item's own object is shared with the
// nodes that read the item. A row whose value is missing for the item adds
// nothing.
func withLoaderMetadata(metadata map[string]any, written any) (map[string]any, error) {
	rows, err := fixedCollectionRows(written, "metadata", "metadata")
	if err != nil || len(rows) == 0 {
		return metadata, err
	}
	merged := maps.Clone(metadata)
	for index, row := range rows {
		name, value := strings.TrimSpace(textValue(row["name"], "")), row["value"]
		if value == nil {
			continue
		}
		if name == "" {
			if value == "" {
				continue
			}
			return nil, fmt.Errorf("metadata %d has a value and no name", index+1)
		}
		merged[name] = value
	}
	return merged, nil
}

func executeTextSplitter(ctx context.Context, ir workflow.IRNode, _ workflow.NodeInput, _ engine.Request) (workflow.NodeOutput, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	chunkSize := int(numberValue(ir.Parameters["chunkSize"]))
	if chunkSize <= 0 {
		chunkSize = DefaultTextSplitterSize
	}
	chunkOverlap := int(numberValue(ir.Parameters["chunkOverlap"]))
	if chunkOverlap < 0 {
		chunkOverlap = 0
	}
	return workflow.NodeOutput{[]workflow.Item{{JSON: map[string]any{
		descriptorKey: map[string]any{
			"kind":         splitterDescriptorKind,
			"nodeName":     ir.Name,
			"chunkSize":    chunkSize,
			"chunkOverlap": chunkOverlap,
		},
	}}}}, nil
}

func splitterSettings(items []workflow.Item) (int, int) {
	chunkSize, chunkOverlap := DefaultTextSplitterSize, DefaultTextSplitterOverlap
	descriptor, found, err := soleDescriptor(items, "splitter")
	if err != nil || !found {
		return chunkSize, chunkOverlap
	}
	if size := int(numberValue(descriptor["chunkSize"])); size > 0 {
		chunkSize = size
	}
	if overlap := int(numberValue(descriptor["chunkOverlap"])); overlap >= 0 {
		chunkOverlap = overlap
		if _, present := descriptor["chunkOverlap"]; !present {
			chunkOverlap = DefaultTextSplitterOverlap
		}
	}
	if chunkOverlap >= chunkSize {
		chunkOverlap = 0
	}
	return chunkSize, chunkOverlap
}

func copyDocumentIdentity(dst, src map[string]any) {
	if dst == nil || src == nil {
		return
	}
	for _, key := range []string{"id", "fileId", "name", "mimeType", "parents", "webViewLink", "driveId"} {
		if _, exists := dst[key]; exists {
			continue
		}
		if value, ok := src[key]; ok && value != nil && value != "" {
			dst[key] = value
		}
	}
}

func vectorInsertOutput(draft vectorDocumentDraft, storedID, extraKey, extraValue string) workflow.Item {
	fields := map[string]any{}
	sourceID := ""
	if draft.Metadata != nil {
		sourceID = strings.TrimSpace(textValue(draft.Metadata["id"], textValue(draft.Metadata["fileId"], "")))
	}
	if sourceID != "" {
		fields["id"] = sourceID
		if storedID != "" && storedID != sourceID {
			fields["vectorId"] = storedID
		}
	} else {
		fields["id"] = storedID
	}
	if extraKey != "" {
		fields[extraKey] = extraValue
	}
	if draft.Metadata != nil {
		if parents := draft.Metadata["parents"]; parents != nil {
			fields["parents"] = parents
		}
		if name := strings.TrimSpace(textValue(draft.Metadata["name"], "")); name != "" {
			fields["name"] = name
		}
	}
	return workflow.Item{JSON: fields}
}

func appendUniqueInsertOutput(output []workflow.Item, seen map[string]struct{}, item workflow.Item) []workflow.Item {
	sourceID := strings.TrimSpace(textValue(item.JSON["id"], ""))
	if sourceID != "" {
		if _, exists := seen[sourceID]; exists {
			return output
		}
		seen[sourceID] = struct{}{}
	}
	return append(output, item)
}

func documentText(fields map[string]any, preferred string) string {
	for _, key := range []string{preferred, "pageContent", "text", "content", "data"} {
		if key == "" {
			continue
		}
		if text := strings.TrimSpace(textValue(itemPath(fields, key), "")); text != "" {
			return text
		}
	}
	return ""
}

func documentsFromItems(items []workflow.Item) []vectorDocumentDraft {
	drafts := make([]vectorDocumentDraft, 0, len(items))
	chunks := map[string]int{}
	for _, item := range items {
		content := documentText(item.JSON, "pageContent")
		if strings.TrimSpace(content) == "" {
			continue
		}
		metadata, _ := vectorObject(item.JSON["metadata"])
		id, _ := item.JSON["id"].(string)
		embedding, _ := vectorNumbers(item.JSON["embedding"])
		documentID := documentIDText(item.JSON["id"])
		if documentID == "" {
			// A data loader keeps a document's id in its metadata, and splits
			// one document into several chunks that all carry it. Each chunk
			// after the first is numbered, so none overwrites another.
			documentID = documentIDText(metadata["id"])
			if documentID == "" {
				documentID = documentIDText(metadata["fileId"])
			}
			if documentID != "" {
				chunk := chunks[documentID]
				chunks[documentID] = chunk + 1
				if chunk > 0 {
					documentID += "#" + strconv.Itoa(chunk)
				}
			}
		}
		drafts = append(drafts, vectorDocumentDraft{
			ID: strings.TrimSpace(id), DocumentID: documentID, Content: content, Metadata: metadata, Embedding: embedding,
		})
	}
	return drafts
}

// documentIDText is an id as text, whether it was written as text or as a
// number, and "" for anything else.
func documentIDText(value any) string {
	switch value.(type) {
	case string, float64, int, int64, json.Number:
		return strings.TrimSpace(textValue(value, ""))
	}
	return ""
}

type vectorDocumentDraft struct {
	// ID is the item's own text id, which every store writes under.
	ID string
	// DocumentID is the same for the same chunk of the same document on every
	// run. It is for a store that replaces what it already holds under an id;
	// one that only inserts would refuse the second run.
	DocumentID string
	Content    string
	Metadata   map[string]any
	Embedding  []float64
}

func embeddingsDescriptorOf(items []workflow.Item) map[string]any {
	descriptor, found, err := soleDescriptor(items, "embedding")
	if err != nil || !found {
		return nil
	}
	if textValue(descriptor["kind"], "") != embeddingsDescriptorKind {
		return nil
	}
	return descriptor
}

const EmbeddingsModeCluster = "cluster"

func embeddingsPortsFor(parameters map[string]any, _ workflow.TypeVersion) ([]workflow.Port, []workflow.Port) {
	if strings.EqualFold(strings.TrimSpace(textValue(parameters["mode"], "")), EmbeddingsModeCluster) {
		return nil, []workflow.Port{{Name: "embedding", Kind: workflow.ConnectionEmbedding}}
	}
	return mainInput(), []workflow.Port{
		{Name: "main", Kind: workflow.ConnectionMain},
		{Name: "embedding", Kind: workflow.ConnectionEmbedding},
	}
}

func embeddingsDescriptorItem(ir workflow.IRNode) workflow.Item {
	descriptor := map[string]any{
		"kind":         embeddingsDescriptorKind,
		"nodeName":     ir.Name,
		"model":        textValue(ir.Parameters["model"], DefaultEmbeddingsModel),
		"baseUrl":      textValue(ir.Parameters["baseUrl"], DefaultEmbeddingsBaseURL),
		"timeout":      ir.Parameters["timeout"],
		"credentialId": embeddingsCredentialID(ir.Credentials),
	}
	if size := ir.Parameters[EmbeddingsDimensionsKey]; size != nil {
		descriptor[EmbeddingsDimensionsKey] = size
	}
	return workflow.Item{JSON: map[string]any{descriptorKey: descriptor}}
}

func vectorStoreModeOf(parameters map[string]any) string {
	mode := strings.TrimSpace(textValue(parameters["mode"], ""))
	// Retrieve is n8n's mode only. A native graph's `operation: retrieve`
	// keeps meaning a search, as it did before the mode existed.
	if strings.EqualFold(mode, VectorModeRetrieve) {
		return VectorModeRetrieve
	}
	if mode == "" {
		mode = strings.TrimSpace(textValue(parameters["operation"], VectorOperationInsert))
	}
	switch strings.ToLower(mode) {
	case "insert":
		return VectorModeInsert
	case VectorModeGetMany, "get_many", "load", "retrieve", VectorOperationSearch:
		return VectorModeGetMany
	case VectorModeRetrieveAsTool, "retrieve_as_tool", "retrieveastool":
		return VectorModeRetrieveAsTool
	case VectorOperationDelete:
		return VectorOperationDelete
	default:
		return mode
	}
}

func vectorStorePortsFor(parameters map[string]any, version workflow.TypeVersion) ([]workflow.Port, []workflow.Port) {
	inputs, outputs := vectorStoreModePorts(parameters, version)
	// A store that searches with Rerank Results on takes a reranker, and
	// requires one, so a store left without it is refused when it is saved.
	switch vectorStoreModeOf(parameters) {
	case VectorModeGetMany, VectorModeRetrieveAsTool, VectorModeRetrieve:
		if storeUsesReranker(parameters) {
			inputs = append(append([]workflow.Port(nil), inputs...), rerankerPort())
		}
	}
	return inputs, outputs
}

func vectorStoreModePorts(parameters map[string]any, _ workflow.TypeVersion) ([]workflow.Port, []workflow.Port) {
	switch vectorStoreModeOf(parameters) {
	case VectorModeInsert:
		if _, hasMode := parameters["mode"]; hasMode {
			return []workflow.Port{
				{Name: "embedding", Kind: workflow.ConnectionEmbedding},
				{Name: "document", Kind: workflow.ConnectionDocument},
			}, mainOutput()
		}
		return mainInput(), mainOutput()
	case VectorModeGetMany:
		if _, hasMode := parameters["mode"]; hasMode {
			return []workflow.Port{
				{Name: "main", Kind: workflow.ConnectionMain},
				{Name: "embedding", Kind: workflow.ConnectionEmbedding},
			}, mainOutput()
		}
		return mainInput(), mainOutput()
	case VectorModeRetrieveAsTool:
		return []workflow.Port{
			{Name: "embedding", Kind: workflow.ConnectionEmbedding},
		}, []workflow.Port{{Name: "tool", Kind: workflow.ConnectionTool}}
	case VectorModeRetrieve:
		// No main port either way: the store is a sub-node of whatever reads
		// the vectorStore port, so it is neither a root nor gated on items.
		return []workflow.Port{
			{Name: "embedding", Kind: workflow.ConnectionEmbedding, Required: true, MaxConnections: 1},
		}, []workflow.Port{
			{Name: "vectorStore", Kind: workflow.ConnectionVectorStore},
		}
	default:
		return mainInput(), mainOutput()
	}
}

// splitRecursive splits text at paragraphs, and a paragraph that is too long
// at its lines, then its words, then anywhere. Neighbouring pieces are joined
// again with what stood between them into chunks of at most chunkSize
// characters, and the next chunk starts with as many whole trailing pieces of
// the last one as fit in overlap (mergePieces). A part that had to be split
// further is chunked on its own, so its overlap is added once.
func splitRecursive(text string, chunkSize, overlap int, separators []string) []string {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil
	}
	if chunkSize <= 0 {
		chunkSize = DefaultTextSplitterSize
	}
	if overlap < 0 || overlap >= chunkSize {
		overlap = 0
	}
	if utf8.RuneCountInString(text) <= chunkSize {
		return []string{text}
	}
	if len(separators) == 0 {
		separators = []string{"\n\n", "\n", " ", ""}
	}
	sep := separators[0]
	rest := separators[1:]
	if sep == "" {
		return splitByRunes(text, chunkSize, overlap)
	}
	pieces := strings.Split(text, sep)
	chunks := make([]string, 0, len(pieces))
	start := 0
	for index, piece := range pieces {
		if utf8.RuneCountInString(piece) <= chunkSize {
			continue
		}
		chunks = append(chunks, mergePieces(pieces[start:index], sep, chunkSize, overlap)...)
		chunks = append(chunks, splitRecursive(piece, chunkSize, overlap, rest)...)
		start = index + 1
	}
	return append(chunks, mergePieces(pieces[start:], sep, chunkSize, overlap)...)
}

func splitByRunes(text string, chunkSize, overlap int) []string {
	runes := []rune(text)
	step := chunkSize - overlap
	if step <= 0 {
		step = chunkSize
	}
	chunks := make([]string, 0, (len(runes)/step)+1)
	for start := 0; start < len(runes); start += step {
		end := start + chunkSize
		if end > len(runes) {
			end = len(runes)
		}
		chunks = append(chunks, string(runes[start:end]))
		if end == len(runes) {
			break
		}
	}
	return chunks
}

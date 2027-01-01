package nodes

import (
	"context"
	"fmt"

	"github.com/kilaslab/kilas-flow/internal/ai"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/sqlnode"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// Test helpers for the RAG cluster. Kept in a test-only export file so the
// production definitions do not grow a public API for the engine callbacks.

func SplitRecursiveForTest(text string, chunkSize, overlap int) []string {
	return splitRecursive(text, chunkSize, overlap, nil)
}

func ExecuteDocumentLoaderForTest(ctx context.Context, ir workflow.IRNode, input workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
	return executeDocumentLoader(ctx, ir, input, request)
}

func ExecuteTextSplitterForTest(ctx context.Context, ir workflow.IRNode, input workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
	return executeTextSplitter(ctx, ir, input, request)
}

// DocumentIDsForTest is the id an upserting store writes each document under.
func DocumentIDsForTest(items []workflow.Item) []string {
	var ids []string
	for _, draft := range documentsFromItems(items) {
		ids = append(ids, draft.DocumentID)
	}
	return ids
}

func VectorStoreToolFromForTest(executor *AgentExecutor, ir workflow.IRNode, descriptor map[string]any, request engine.Request) (ai.Tool, error) {
	return executor.vectorStoreToolFrom(ir, descriptor, request)
}

func ExecuteExtractFromFileForTest(ctx context.Context, ir workflow.IRNode, input workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
	return executeExtractFromFile(ctx, ir, input, request)
}

// XLSXMaxPartBytesForTest is how far one workbook part may unpack.
const XLSXMaxPartBytesForTest = xlsxMaxPartBytes

func CustomerPGVectorErrorForTest(table string, err error) error {
	return customerPGVectorError(table, err)
}

// PGVectorGetManyStatementForTest is the statement a customer store's Get
// Many runs for these parameters, built without opening a connection.
func PGVectorGetManyStatementForTest(ir workflow.IRNode, query []float64) (string, []any, error) {
	cfg, err := parsePGVectorTable(ir)
	if err != nil {
		return "", nil, err
	}
	return customerPGVectorSearchStatement(cfg.searchTool(int(numberValue(ir.Parameters["topK"])), engine.Request{}, sqlnode.Guard{}), query)
}

// PGVectorToolStatementForTest is the statement a retrieve-as-tool tool built
// from a customer store's descriptor runs.
func PGVectorToolStatementForTest(tool ai.Tool, query []float64) (string, []any, error) {
	vector, ok := tool.(*vectorStoreTool)
	if !ok {
		return "", nil, fmt.Errorf("%T is not a vector store tool", tool)
	}
	return customerPGVectorSearchStatement(vector, query)
}

func SplitCharacterForTest(text, separator string, chunkSize, overlap int) []string {
	return splitCharacter(text, separator, chunkSize, overlap)
}

func SplitTokensForTest(text string, chunkSize, overlap int) []string {
	return splitTokens(text, chunkSize, overlap)
}

func EstimateTokensForTest(text string) []string {
	return estimateTokens(text)
}

func ExecuteCharacterTextSplitterForTest(ctx context.Context, ir workflow.IRNode, input workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
	return executeCharacterTextSplitter(ctx, ir, input, request)
}

func ExecuteTokenTextSplitterForTest(ctx context.Context, ir workflow.IRNode, input workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
	return executeTokenTextSplitter(ctx, ir, input, request)
}

// MergeRunePiecesForTest is the generic merge over one piece per character,
// which the separator-less fast path must match.
func MergeRunePiecesForTest(text string, chunkSize, overlap int) []string {
	pieces := make([]string, 0, len(text))
	for _, character := range text {
		pieces = append(pieces, string(character))
	}
	return mergePieces(pieces, "", chunkSize, overlap)
}

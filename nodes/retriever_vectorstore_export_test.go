package nodes

import (
	"context"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// ExecuteRetrieverVectorStoreForTest runs the Vector Store Retriever's
// executor directly, as ExecuteVectorStoreToolForTest does for the tool.
func ExecuteRetrieverVectorStoreForTest(ctx context.Context, ir workflow.IRNode, input workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
	return executeRetrieverVectorStore(ctx, ir, input, request)
}

package nodes

import (
	"context"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

func ExecuteRerankerCohereForTest(ctx context.Context, ir workflow.IRNode, input workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
	return executeRerankerCohere(ctx, ir, input, request)
}

func (executor *EmbeddingsExecutor) RerankItemsForTest(ctx context.Context, nodeName string, descriptor map[string]any, request engine.Request, query string, items []workflow.Item) ([]workflow.Item, error) {
	return executor.rerankItems(ctx, nodeName, descriptor, request, query, items)
}

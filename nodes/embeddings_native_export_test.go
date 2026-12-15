package nodes

import (
	"context"
	"net/http"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// NewEmbeddingsExecutorWithClientForTest builds the executor over a client the
// test supplies, so a provider whose address is fixed (Mistral, Hugging Face,
// a named Azure resource) can be answered by a local server while the policy
// and the credential's host scope are still checked against the real address.
func NewEmbeddingsExecutorWithClientForTest(policy safehttp.Policy, store VectorAvailability, client *http.Client) *EmbeddingsExecutor {
	executor := NewEmbeddingsExecutor(policy, store)
	executor.client = client
	return executor
}

func ExecuteProviderEmbeddingsForTest(ctx context.Context, ir workflow.IRNode, input workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
	return executeProviderEmbeddings(ctx, ir, input, request)
}

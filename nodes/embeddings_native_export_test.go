package nodes

import (
	"context"
	"net/http"
	"time"

	"github.com/kilaslab/kilas-flow/internal/credentials"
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

// WithClockForTest replaces the time a Bedrock request is signed for and the
// wait before a retry.
func (executor *EmbeddingsExecutor) WithClockForTest(now func() time.Time, sleep func(context.Context, time.Duration) error) *EmbeddingsExecutor {
	executor.now, executor.sleep = now, sleep
	return executor
}

// WithGoogleTokensForTest mints service-account tokens at tokenURL.
func (executor *EmbeddingsExecutor) WithGoogleTokensForTest(client *http.Client, tokenURL string) *EmbeddingsExecutor {
	executor.googleTokens = credentials.NewServiceAccountTokens(client, tokenURL)
	return executor
}

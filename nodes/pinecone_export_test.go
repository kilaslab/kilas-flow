package nodes

import (
	"strings"
	"sync"

	"github.com/kilaslab/kilas-flow/internal/safehttp"
)

// PineconeHosts records the index hosts a Pinecone client was sent to, after
// its own checks passed.
type PineconeHosts struct {
	mu    sync.Mutex
	hosts []string
}

// All is every host, in order.
func (recorded *PineconeHosts) All() []string {
	recorded.mu.Lock()
	defer recorded.mu.Unlock()
	return append([]string(nil), recorded.hosts...)
}

// newPineconeAPIAt aims the control plane at a stand-in and sends every
// index host that passed the host check to the stand-in too, recording it.
func newPineconeAPIAt(policy safehttp.Policy, root string) (*pineconeAPI, *PineconeHosts) {
	api := newPineconeAPI(policy)
	root = strings.TrimRight(root, "/")
	api.controlRoot = root
	recorded := &PineconeHosts{}
	api.indexBase = func(host string) string {
		recorded.mu.Lock()
		defer recorded.mu.Unlock()
		recorded.hosts = append(recorded.hosts, host)
		return root + "/index-host"
	}
	return api, recorded
}

// NewVectorStorePineconeExecutorAt is the Pinecone store against a stand-in.
func NewVectorStorePineconeExecutorAt(policy safehttp.Policy, root string) (*VectorStorePineconeExecutor, *PineconeHosts) {
	executor := NewVectorStorePineconeExecutor(NewEmbeddingsExecutor(policy, nil), policy)
	api, hosts := newPineconeAPIAt(policy, root)
	executor.api = api
	return executor, hosts
}

// WithAgentPineconeAt gives an agent's Pinecone retrieval tools a stand-in.
func WithAgentPineconeAt(policy safehttp.Policy, root string) (AgentOption, *PineconeHosts) {
	api, hosts := newPineconeAPIAt(policy, root)
	return func(executor *AgentExecutor) { executor.pinecone = api }, hosts
}

// CheckPineconeHostForTest exposes the index host check.
func CheckPineconeHostForTest(raw string) (string, error) { return checkPineconeHost(raw) }

// PineconeMetadataForTest exposes the metadata flattening.
func PineconeMetadataForTest(content string, metadata map[string]any) map[string]any {
	return pineconeMetadata(content, metadata)
}

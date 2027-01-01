package n8n_test

import "testing"

// A store made for 512 numbers a vector refuses a model's own 1536, so the size
// an n8n step asks for has to reach the setting this server reads.
func TestTheSizeOfAnEmbeddingIsImported(t *testing.T) {
	t.Parallel()
	result := importFixture(t, legacyNodeFixture("@n8n/n8n-nodes-langchain.embeddingsOpenAi", 1.2,
		`{"model":"text-embedding-3-small","options":{"dimensions":512}}`))
	for _, node := range result.Document.Nodes {
		if node.Name == "Legacy" && node.Parameters["dimensions"] != 512.0 {
			t.Errorf("parameters = %#v, want dimensions 512", node.Parameters)
		}
	}
}

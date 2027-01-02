package n8n_test

import (
	"slices"
	"testing"
)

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

// The settings of a request that this server does not read are in the report,
// and those at n8n's own default are not.
func TestAnEmbeddingsRequestsSettingsAreNamed(t *testing.T) {
	t.Parallel()
	for options, want := range map[string][]string{
		`{"batchSize":10,"timeout":30}`:                                         {"dropped options.batchSize", "dropped options.timeout"},
		`{"batchSize":512,"timeout":-1,"stripNewLines":true,"dimensions":1536}`: {},
	} {
		_, own := importOne(t, "@n8n/n8n-nodes-langchain.embeddingsOpenAi", 1.2, `{"model":"text-embedding-3-small","options":`+options+`}`)
		if named := namedFields(own); !slices.Equal(named, want) {
			t.Errorf("%s: the report names %v, want %v", options, named, want)
		}
	}
}

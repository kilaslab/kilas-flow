package n8n_test

// An n8n credential with no local type of the same name still has one that
// holds the same secret, on the node the import lands on. The import names it,
// and the table only names pairs the landing node really takes.

import (
	"slices"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/credentials"
	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

func TestLocalCredentialTypesDependOnWhereTheNodeLands(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		n8nType, kilasType string
		want               []string
	}{
		{"googlePalmApi", "kilasflow.chatModel", []string{"googlePalmApi", "httpBearerAuth"}},
		{"googlePalmApi", "kilasflow.embeddings", []string{"googlePalmApi", "googleGeminiApi"}},
		{"googlePalmApi", "kilasflow.googleGemini", []string{"googlePalmApi", "googleGeminiApi"}},
		// The HTTP Request node sends a Gemini key as a query parameter or a
		// header n8n chooses, not as a bearer token, so nothing is promised.
		{"googlePalmApi", "kilasflow.httpRequest", []string{"googlePalmApi"}},
		{"mistralCloudApi", "kilasflow.chatModel", []string{"mistralCloudApi", "httpBearerAuth"}},
		{"groqApi", "kilasflow.chatModel", []string{"groqApi", "httpBearerAuth"}},
		{"deepSeekApi", "kilasflow.chatModel", []string{"deepSeekApi", "httpBearerAuth"}},
		{"xAiApi", "kilasflow.chatModel", []string{"xAiApi", "httpBearerAuth"}},
		{"mySql", "kilasflow.mysql", []string{"mySql", "mysql"}},
		{"mySql", "kilasflow.postgres", []string{"mySql"}},
		{"telegramApi", "kilasflow.telegram", []string{"telegramApi"}},
		{"", "kilasflow.chatModel", []string{""}},
	} {
		if got := n8n.LocalCredentialTypes(test.n8nType, test.kilasType); !slices.Equal(got, test.want) {
			t.Errorf("LocalCredentialTypes(%q, %q) = %v, want %v", test.n8nType, test.kilasType, got, test.want)
		}
	}
}

// Every equivalent the table promises must be a registered credential the
// landing node declares, or the note would send the user to a credential the
// node then refuses.
func TestEveryNamedEquivalentIsATypeTheNodeTakes(t *testing.T) {
	t.Parallel()
	catalog := registry(t)
	pairs := map[string][]string{
		"kilasflow.chatModel":    {"googlePalmApi", "mistralCloudApi", "groqApi", "deepSeekApi", "xAiApi"},
		"kilasflow.embeddings":   {"googlePalmApi"},
		"kilasflow.googleGemini": {"googlePalmApi"},
		"kilasflow.mysql":        {"mySql"},
	}
	for kilasType, n8nTypes := range pairs {
		definition, found := catalog.Lookup(kilasType, landingVersion(kilasType))
		if !found {
			t.Fatalf("%s is not in the shipped catalogue", kilasType)
		}
		declared := append(slices.Clone(definition.CredentialTypes), definition.RequiredCredentials...)
		for _, n8nType := range n8nTypes {
			local := n8n.LocalCredentialTypes(n8nType, kilasType)
			if len(local) < 2 {
				t.Errorf("%s on %s names no equivalent", n8nType, kilasType)
				continue
			}
			for _, credentialType := range local[1:] {
				if _, registered := credentials.Default().Get(credentialType); !registered {
					t.Errorf("%s on %s names %s, which is not a registered credential type", n8nType, kilasType, credentialType)
				}
				if !slices.Contains(declared, credentialType) {
					t.Errorf("%s on %s names %s, which the node does not take (it takes %v)", n8nType, kilasType, credentialType, declared)
				}
			}
		}
	}
}

// landingVersion is the version an import writes for the node type.
func landingVersion(nodeType string) workflow.TypeVersion {
	switch nodeType {
	case "kilasflow.mysql":
		return workflow.V(2)
	default:
		return workflow.V(1)
	}
}

func TestAProviderChatModelNamesTheBearerCredentialToAttach(t *testing.T) {
	t.Parallel()
	for _, test := range []struct{ n8nType, credentialType string }{
		{"@n8n/n8n-nodes-langchain.lmChatGoogleGemini", "googlePalmApi"},
		{"@n8n/n8n-nodes-langchain.lmChatMistralCloud", "mistralCloudApi"},
		{"@n8n/n8n-nodes-langchain.lmChatGroq", "groqApi"},
		{"@n8n/n8n-nodes-langchain.lmChatDeepSeek", "deepSeekApi"},
	} {
		result := importFixture(t, agentWithModel(`{"id": "c", "name": "Model", "type": "`+test.n8nType+`",
     "typeVersion": 1, "position": [200, 200], "parameters": {"options": {}},
     "credentials": {"`+test.credentialType+`": {"id": "7", "name": "author's key"}}}`))
		want := "attach a local httpBearerAuth credential holding the same secret n8n kept in " + test.credentialType
		named := false
		for _, issue := range result.Unsupported {
			if issue.NodeName == "Model" && issue.Field == "credentials" && issue.Severity == n8n.SeverityLossy {
				named = named || strings.Contains(issue.Reason, want)
			}
		}
		if !named {
			t.Errorf("%s: no note says %q; issues %+v", test.n8nType, want, result.Unsupported)
		}
		// Still imported unbound: the note says what to attach, it does not
		// attach anything.
		blocked := false
		for _, issue := range blockingFor(result, "Model") {
			blocked = blocked || issue.Field == "credentials"
		}
		if !blocked {
			t.Errorf("%s: the credential is no longer reported as unbound", test.n8nType)
		}
		if credentialsOf := nodeByName(result.Document, "Model").Credentials; len(credentialsOf) != 0 {
			t.Errorf("%s: credentials = %v, want none bound", test.n8nType, credentialsOf)
		}
	}
}

func TestAnOllamaModelGetsNoCredentialToAttach(t *testing.T) {
	t.Parallel()
	result := importFixture(t, agentWithModel(`{"id": "c", "name": "Model", "type": "@n8n/n8n-nodes-langchain.lmChatOllama",
     "typeVersion": 1, "position": [200, 200], "parameters": {"options": {}},
     "credentials": {"ollamaApi": {"id": "7", "name": "local"}}}`))
	for _, issue := range result.Unsupported {
		if issue.NodeName == "Model" && strings.Contains(issue.Reason, "attach a local") {
			t.Errorf("Ollama asks for a credential: %+v", issue)
		}
	}
}

func TestAMySQLNodeNamesTheLocalMySQLCredential(t *testing.T) {
	t.Parallel()
	result := importFixture(t, `{
  "name": "MySQL",
  "nodes": [
    {"id": "m", "name": "Manual", "type": "n8n-nodes-base.manualTrigger", "typeVersion": 1, "position": [0, 0], "parameters": {}},
    {"id": "q", "name": "Query", "type": "n8n-nodes-base.mySql", "typeVersion": 2.4, "position": [200, 0],
     "parameters": {"operation": "executeQuery", "query": "SELECT 1"},
     "credentials": {"mySql": {"id": "3", "name": "prod"}}}
  ],
  "connections": {"Manual": {"main": [[{"node": "Query", "type": "main", "index": 0}]]}}
}`)
	want := "attach a local mysql credential holding the same secret n8n kept in mySql"
	named := false
	for _, issue := range result.Unsupported {
		named = named || (issue.NodeName == "Query" && issue.Field == "credentials" && issue.Reason == want)
	}
	if !named {
		t.Errorf("no note says %q; issues %+v", want, result.Unsupported)
	}
}

// The issue that says a node arrived without its credential lists the local
// types that can fill the gap, so the editor can offer credentials of exactly
// those types to attach instead of reading them out of the sentence.
func TestAnUnboundCredentialIssueListsTheTypesToAttach(t *testing.T) {
	t.Parallel()
	result := importFixture(t, `{
  "name": "Attach",
  "nodes": [
    {"id": "m", "name": "Manual", "type": "n8n-nodes-base.manualTrigger", "typeVersion": 1, "position": [0, 0], "parameters": {}},
    {"id": "t", "name": "Send", "type": "n8n-nodes-base.telegram", "typeVersion": 1.2, "position": [200, 0],
     "parameters": {"chatId": "1", "text": "hi"},
     "credentials": {"telegramApi": {"id": "4", "name": "bot"}}},
    {"id": "q", "name": "Query", "type": "n8n-nodes-base.mySql", "typeVersion": 2.4, "position": [400, 0],
     "parameters": {"operation": "executeQuery", "query": "SELECT 1"},
     "credentials": {"mySql": {"id": "3", "name": "prod"}}},
    {"id": "h", "name": "Call", "type": "n8n-nodes-base.httpRequest", "typeVersion": 4.2, "position": [600, 0],
     "parameters": {"url": "https://example.com", "authentication": "predefinedCredentialType", "nodeCredentialType": "someoneElsesApi"},
     "credentials": {"someoneElsesApi": {"id": "9", "name": "theirs"}}}
  ],
  "connections": {"Manual": {"main": [[{"node": "Send", "type": "main", "index": 0}]]},
                  "Send": {"main": [[{"node": "Query", "type": "main", "index": 0}]]},
                  "Query": {"main": [[{"node": "Call", "type": "main", "index": 0}]]}}
}`)
	want := map[string][]string{
		"Send": {"telegramApi"},
		// mySql is not registered here; its equivalent is.
		"Query": {"mysql"},
		// No local type can hold it, so nothing is offered.
		"Call": nil,
	}
	for name, types := range want {
		found := false
		for _, issue := range blockingFor(result, name) {
			if issue.Field != "credentials" {
				continue
			}
			found = true
			if !slices.Equal(issue.CredentialTypes, types) {
				t.Errorf("%s: credentialTypes = %v, want %v", name, issue.CredentialTypes, types)
			}
			if issue.NodeID == "" {
				t.Errorf("%s: the credential issue names no node id", name)
			}
		}
		if !found {
			t.Errorf("%s: no blocking credential issue; issues %+v", name, result.Unsupported)
		}
	}
	// Only the credential issue carries the list.
	for _, issue := range result.Unsupported {
		if issue.Field != "credentials" && len(issue.CredentialTypes) > 0 {
			t.Errorf("%s/%s carries credential types %v", issue.NodeName, issue.Field, issue.CredentialTypes)
		}
	}
}

// A provider chat model offers the same-name type and the bearer credential
// its OpenAI-compatible endpoint takes.
func TestAProviderChatModelOffersItsBearerEquivalent(t *testing.T) {
	t.Parallel()
	result := importFixture(t, agentWithModel(`{"id": "c", "name": "Model", "type": "@n8n/n8n-nodes-langchain.lmChatGroq",
     "typeVersion": 1, "position": [200, 200], "parameters": {"options": {}},
     "credentials": {"groqApi": {"id": "7", "name": "author's key"}}}`))
	for _, issue := range blockingFor(result, "Model") {
		if issue.Field != "credentials" {
			continue
		}
		if !slices.Contains(issue.CredentialTypes, "httpBearerAuth") {
			t.Errorf("credentialTypes = %v, want httpBearerAuth among them", issue.CredentialTypes)
		}
		for _, credentialType := range issue.CredentialTypes {
			if _, registered := credentials.Default().Get(credentialType); !registered {
				t.Errorf("credentialTypes lists %s, which is not registered", credentialType)
			}
		}
		return
	}
	t.Fatalf("no blocking credential issue on the model; issues %+v", result.Unsupported)
}

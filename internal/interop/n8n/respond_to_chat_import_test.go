package n8n_test

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

const respondName = "Respond to Chat"

// memoryIntoRespond is the ai_memory edge n8n draws into a Respond to Chat
// node that adds its message to memory.
const memoryIntoRespond = `,{"node":"Respond to Chat","type":"ai_memory","index":0}`

// respondWorkflow is a public chat answering through Respond to Chat: the
// chat feeds the agent, which feeds a Respond to Chat node at version with
// parameters; extra adds ai_memory targets to the Simple Memory.
func respondWorkflow(version, parameters, extra string) string {
	respond := fmt.Sprintf(`,{"id":"r","name":%q,"type":"@n8n/n8n-nodes-langchain.chat","typeVersion":%s,"position":[440,0],"parameters":%s}`,
		respondName, version, parameters)
	return strings.Replace(chatWorkflow("1.4", `{"public":true,"options":{"responseMode":"responseNodes"}}`, "", respond, extra),
		`"Memory": {"ai_memory"`, `"Agent": {"main": [[{"node":"Respond to Chat","type":"main","index":0}]]},
    "Memory": {"ai_memory"`, 1)
}

func respondNode(t *testing.T, result n8n.ImportResult) workflow.Node {
	t.Helper()
	respond := nodeByName(result.Document, respondName)
	if respond.Type != n8n.RespondToChatNodeType {
		t.Fatalf("Respond to Chat imported as %q, want %s", respond.Type, n8n.RespondToChatNodeType)
	}
	return respond
}

func respondIssues(result n8n.ImportResult) map[string]n8n.ImportIssue {
	issues := map[string]n8n.ImportIssue{}
	for _, issue := range result.Unsupported {
		if issue.NodeName == respondName {
			issues[issue.Field] = issue
		}
	}
	return issues
}

// respondMemoryEdges counts the memory edges into the Respond to Chat node.
func respondMemoryEdges(document workflow.Document) int {
	count := 0
	for _, connection := range document.Connections {
		if connection.Kind == workflow.ConnectionMemory && connection.Target.NodeID == "r" {
			count++
		}
	}
	return count
}

func compileRespondImport(t *testing.T, result n8n.ImportResult) error {
	t.Helper()
	document := result.Document
	document.ID = "wf_respond"
	_, err := workflow.Compile(withAttachedCredentials(t, document), registry(t))
	return err
}

// Each version says whether the node waits in its own key, with its own
// default: 1.0 in waitUserReply, true when the export left it out, and 1.1
// onwards in operation, send when left out. The key the version ignored is
// not carried, since this server reads both.
func TestRespondToChatImportAppliesEachVersionsDefaults(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name, version, parameters string
		want                      map[string]any
	}{
		{"1.0 at its default waits", "1", `{"message":"Hi"}`, map[string]any{"message": "Hi", "waitUserReply": true}},
		{"1.0 that only sends", "1", `{"message":"Hi","waitUserReply":false}`, map[string]any{"message": "Hi", "waitUserReply": false}},
		{"1.0 ignores a stale operation", "1", `{"message":"Hi","waitUserReply":false,"operation":"sendAndWait"}`,
			map[string]any{"message": "Hi", "waitUserReply": false}},
		{"1.1 at its default sends", "1.1", `{"message":"Hi"}`, map[string]any{"message": "Hi", "operation": "send"}},
		{"1.2 ignores a stale waitUserReply", "1.2", `{"message":"Hi","waitUserReply":true}`, map[string]any{"message": "Hi", "operation": "send"}},
		{"1.3 waits", "1.3", `{"message":"Hi","operation":"sendAndWait"}`, map[string]any{"message": "Hi", "operation": "sendAndWait"}},
		{"memory kept", "1.2", `{"message":"Hi","options":{"memoryConnection":true}}`,
			map[string]any{"message": "Hi", "operation": "send", "options": map[string]any{"memoryConnection": true}}},
		{"expression message", "1.2", `{"message":"={{ $json.output }}"}`,
			map[string]any{"message": map[string]any{"mode": "expression", "value": "{{ $json.output }}"}, "operation": "send"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			extra := ""
			if strings.Contains(tc.parameters, "memoryConnection") {
				extra = memoryIntoRespond
			}
			result := importFixture(t, respondWorkflow(tc.version, tc.parameters, extra))
			if got := respondNode(t, result).Parameters; !reflect.DeepEqual(got, tc.want) {
				t.Errorf("parameters = %s, want %s", jsonOf(got), jsonOf(tc.want))
			}
			for _, issue := range result.Unsupported {
				if issue.Severity == n8n.SeverityBlocking {
					t.Errorf("blocking issue %#v, want none", issue)
				}
			}
			if err := compileRespondImport(t, result); err != nil {
				t.Errorf("Compile() error = %v", err)
			}
		})
	}
}

// What a wait here does differently is named field by field, and only where
// it reaches the workflow.
func TestRespondToChatImportReportsWhatDiffers(t *testing.T) {
	t.Parallel()

	limit := `"limitWaitTime":{"values":{"limitType":"afterTimeInterval","resumeAmount":1,"resumeUnit":"hours"}}`
	cases := []struct {
		name, version, parameters, extra string
		field                            string
		severity                         n8n.IssueSeverity
		says                             string
	}{
		{"a wait limit", "1.2", `{"message":"Hi","operation":"sendAndWait","options":{` + limit + `}}`, "",
			"options.limitWaitTime", n8n.SeverityLossy, "24 hours"},
		{"a wait limit on 1.0's flag", "1", `{"message":"Hi","options":{` + limit + `}}`, "",
			"options.limitWaitTime", n8n.SeverityLossy, "24 hours"},
		{"a wait limit on a node that sends", "1.2", `{"message":"Hi","options":{` + limit + `}}`, "",
			"options.limitWaitTime", n8n.SeverityDropped, "did not read it"},
		{"highlighted data", "1.3", `{"message":"Hi","options":{"autoSaveHighlightedData":false}}`, "",
			"options.autoSaveHighlightedData", n8n.SeverityDropped, "highlighted"},
		{"1.1's reply under data", "1.1", `{"message":"Hi","operation":"sendAndWait"}`, "",
			"operation", n8n.SeverityLossy, "$json.data.chatInput"},
		{"1.3 passes on the message", "1.3", `{"message":"Hi"}`, "",
			"operation", n8n.SeverityLossy, "passes its items on"},
		{"the reply is not remembered", "1.2", `{"message":"Hi","operation":"sendAndWait","options":{"memoryConnection":true}}`, memoryIntoRespond,
			"options.memoryConnection", n8n.SeverityLossy, "reply"},
		{"an approval", "1.2", `{"message":"Ok?","operation":"sendAndWait","responseType":"approval"}`, "",
			"responseType", n8n.SeverityBlocking, "free-text"},
		{"an unknown operation", "1.2", `{"message":"Hi","operation":"sendAndForget"}`, "",
			"operation", n8n.SeverityBlocking, "sendAndForget"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			result := importFixture(t, respondWorkflow(tc.version, tc.parameters, tc.extra))
			issue, reported := respondIssues(result)[tc.field]
			if !reported || issue.Severity != tc.severity || !strings.Contains(issue.Reason, tc.says) {
				t.Errorf("%s issue = %#v, want %s saying %q", tc.field, issue, tc.severity, tc.says)
			}
			err := compileRespondImport(t, result)
			if tc.severity == n8n.SeverityBlocking && err == nil {
				t.Errorf("Compile() succeeded, want the blocking %s refused", tc.field)
			}
			if tc.severity != n8n.SeverityBlocking && err != nil {
				t.Errorf("Compile() error = %v", err)
			}
		})
	}

	// Nothing is said of a 1.2 node that waits for a free-text reply, of
	// a highlighted-data setting it does not have, or of an option it lacks.
	result := importFixture(t, respondWorkflow("1.2", `{"message":"Hi","operation":"sendAndWait","responseType":"freeText"}`, ""))
	if issues := respondIssues(result); len(issues) != 0 {
		t.Errorf("issues = %#v, want none", issues)
	}
	if _, carried := respondNode(t, result).Parameters["responseType"]; carried {
		t.Errorf("a free-text responseType was carried; the node waits for free text without it")
	}
}

// The memory edge stays where the node reads it: when it adds its message to
// memory. Without that option n8n's node has no Memory input, so an edge
// drawn there did nothing and is not carried.
func TestRespondToChatImportKeepsTheMemoryEdgeOnlyWhereItIsRead(t *testing.T) {
	t.Parallel()

	kept := importFixture(t, respondWorkflow("1.2", `{"message":"Hi","options":{"memoryConnection":true}}`, memoryIntoRespond))
	if got := respondMemoryEdges(kept.Document); got != 1 {
		t.Errorf("memory edges into Respond to Chat = %d, want 1", got)
	}
	if err := compileRespondImport(t, kept); err != nil {
		t.Errorf("Compile() error = %v", err)
	}

	unread := importFixture(t, respondWorkflow("1.2", `{"message":"Hi"}`, memoryIntoRespond))
	if got := respondMemoryEdges(unread.Document); got != 0 {
		t.Errorf("memory edges into Respond to Chat = %d, want 0", got)
	}
	issue := respondIssues(unread)["connections"]
	if issue.Severity != n8n.SeverityDropped || !strings.Contains(issue.Reason, "add the message to memory") {
		t.Errorf("connections issue = %#v, want a dropped note naming the option", issue)
	}
	if err := compileRespondImport(t, unread); err != nil {
		t.Errorf("Compile() error = %v", err)
	}
}

// A node imported from n8n goes back at its version, saying whether it
// waits in the key that version reads, and imports again unchanged.
func TestRespondToChatRoundTrips(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name, version, parameters, extra string
		wantVersion                      float64
		want                             map[string]any
	}{
		{"1.0 waits by default", "1", `{"message":"Hi"}`, "", 1,
			map[string]any{"message": "Hi", "waitUserReply": true, "options": map[string]any{}}},
		{"1.0 sends", "1", `{"message":"Hi","waitUserReply":false}`, "", 1,
			map[string]any{"message": "Hi", "waitUserReply": false, "options": map[string]any{}}},
		{"1.1 waits", "1.1", `{"message":"Hi","operation":"sendAndWait"}`, "", 1.1,
			map[string]any{"message": "Hi", "operation": "sendAndWait", "options": map[string]any{}}},
		{"1.2 with memory", "1.2", `{"message":"Hi","options":{"memoryConnection":true}}`, memoryIntoRespond, 1.2,
			map[string]any{"message": "Hi", "operation": "send", "options": map[string]any{"memoryConnection": true}}},
		{"1.3 expression", "1.3", `{"message":"={{ $json.output }}","operation":"sendAndWait"}`, "", 1.3,
			map[string]any{"message": "={{ $json.output }}", "operation": "sendAndWait", "options": map[string]any{}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			first := importFixture(t, respondWorkflow(tc.version, tc.parameters, tc.extra))
			document := first.Document
			document.ID = "wf_respond"
			exported := exportFixture(t, document)
			var respond n8n.Node
			for _, candidate := range exported.Nodes {
				if candidate.Name == respondName {
					respond = candidate
				}
			}
			if respond.Type != "@n8n/n8n-nodes-langchain.chat" || respond.TypeVersion != tc.wantVersion {
				t.Errorf("exported %s %v, want n8n's chat at %v", respond.Type, respond.TypeVersion, tc.wantVersion)
			}
			if !reflect.DeepEqual(respond.Parameters, tc.want) {
				t.Errorf("exported parameters = %s, want %s", jsonOf(respond.Parameters), jsonOf(tc.want))
			}
			encoded, err := json.Marshal(exported)
			if err != nil {
				t.Fatalf("Marshal() error = %v", err)
			}
			second := importFixture(t, string(encoded))
			if a, b := jsonOf(respondNode(t, first).Parameters), jsonOf(respondNode(t, second).Parameters); a != b {
				t.Errorf("the node changed across the round trip:\nfirst  = %s\nsecond = %s", a, b)
			}
			if a, b := respondMemoryEdges(first.Document), respondMemoryEdges(second.Document); a != b {
				t.Errorf("memory edges into Respond to Chat: first %d, second %d", a, b)
			}
		})
	}
}

// A node written here goes out at 1.2, whose reply and passed-on items are
// this server's, unless it keeps 1.0's waitUserReply alone; either way it
// waits in n8n exactly when it waits here, and a wait is said to have lost
// its 24-hour end.
func TestRespondToChatExportWritesTheKeyItsVersionReads(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name       string
		parameters map[string]any
		version    float64
		want       map[string]any
		lossy      bool
	}{
		{"sends", map[string]any{"message": "Hi", "operation": "send"}, 1.2,
			map[string]any{"message": "Hi", "operation": "send", "options": map[string]any{}}, false},
		{"no operation sends", map[string]any{"message": "Hi"}, 1.2,
			map[string]any{"message": "Hi", "operation": "send", "options": map[string]any{}}, false},
		{"waits", map[string]any{"message": "Hi", "operation": "sendAndWait", "options": map[string]any{"memoryConnection": true}}, 1.2,
			map[string]any{"message": "Hi", "operation": "sendAndWait", "options": map[string]any{"memoryConnection": true}}, true},
		{"1.0's flag alone", map[string]any{"message": "Hi", "waitUserReply": true}, 1,
			map[string]any{"message": "Hi", "waitUserReply": true, "options": map[string]any{}}, true},
		{"1.0's flag beside an operation", map[string]any{"message": "Hi", "waitUserReply": true, "operation": "send"}, 1.2,
			map[string]any{"message": "Hi", "operation": "sendAndWait", "options": map[string]any{}}, true},
		{"expression", map[string]any{"message": map[string]any{"mode": "expression", "value": "{{ $json.output }}"}, "operation": "send"}, 1.2,
			map[string]any{"message": "={{ $json.output }}", "operation": "send", "options": map[string]any{}}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			document := workflow.Document{
				SchemaVersion: workflow.CurrentSchemaVersion, ID: "wf_native", Name: "Native respond",
				Nodes: []workflow.Node{{ID: "r", Name: respondName, Type: n8n.RespondToChatNodeType, TypeVersion: workflow.V(1), Parameters: tc.parameters}},
			}
			result, err := n8n.Export(document, registry(t))
			if err != nil {
				t.Fatalf("Export() error = %v", err)
			}
			if got := exportedVersion(t, result.Document, respondName); got != tc.version {
				t.Errorf("exported at %v, want %v", got, tc.version)
			}
			if got := result.Document.Nodes[0].Parameters; !reflect.DeepEqual(got, tc.want) {
				t.Errorf("exported parameters = %s, want %s", jsonOf(got), jsonOf(tc.want))
			}
			lossy := false
			for _, issue := range result.Lossy {
				if issue.NodeName == respondName && strings.Contains(issue.Reason, "24 hours") {
					lossy = true
				}
			}
			if lossy != tc.lossy {
				t.Errorf("24-hour note = %v, want %v (lossy: %#v)", lossy, tc.lossy, result.Lossy)
			}
		})
	}
}

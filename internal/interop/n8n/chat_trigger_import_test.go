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

const chatName = "When chat message received"

// chatWorkflow is a chat trigger at version, with parameters, feeding an
// agent with a model and a Simple Memory; extra adds connections.
func chatWorkflow(version, parameters, credentials, extraNodes, extraConnections string) string {
	if credentials != "" {
		credentials = `,"credentials":` + credentials
	}
	return fmt.Sprintf(`{
  "name": "Chat",
  "nodes": [
    {"id":"c","name":%q,"type":"@n8n/n8n-nodes-langchain.chatTrigger","typeVersion":%s,"position":[0,0],
     "webhookId":"0b8d5f3e-1111-4c1e-9a51-6f3d2c7e8a90","parameters":%s%s},
    {"id":"a","name":"Agent","type":"@n8n/n8n-nodes-langchain.agent","typeVersion":2.2,"position":[220,0],"parameters":{"options":{}}},
    {"id":"m","name":"OpenAI","type":"@n8n/n8n-nodes-langchain.lmChatOpenAi","typeVersion":1.2,"position":[100,200],
     "parameters":{"model":{"__rl":true,"mode":"list","value":"gpt-4.1-mini"},"options":{}}},
    {"id":"w","name":"Memory","type":"@n8n/n8n-nodes-langchain.memoryBufferWindow","typeVersion":1.3,"position":[260,200],"parameters":{}}%s
  ],
  "connections": {
    %q: {"main": [[{"node":"Agent","type":"main","index":0}]]},
    "OpenAI": {"ai_languageModel": [[{"node":"Agent","type":"ai_languageModel","index":0}]]},
    "Memory": {"ai_memory": [[{"node":"Agent","type":"ai_memory","index":0}%s]]}
  }
}`, chatName, version, parameters, credentials, extraNodes, chatName, extraConnections)
}

// memoryIntoChat is the second ai_memory target n8n draws for a chat that
// shows earlier messages from memory.
const memoryIntoChat = `,{"node":"When chat message received","type":"ai_memory","index":0}`

func chatIssues(result n8n.ImportResult) map[string]n8n.ImportIssue {
	issues := map[string]n8n.ImportIssue{}
	for _, issue := range result.Unsupported {
		if issue.NodeName == chatName {
			issues[issue.Field] = issue
		}
	}
	return issues
}

func chatParameters(t *testing.T, result n8n.ImportResult) map[string]any {
	t.Helper()
	chat := nodeByName(result.Document, chatName)
	if chat.Type != n8n.ChatTriggerNodeType {
		t.Fatalf("the chat trigger imported as %q, want %s", chat.Type, n8n.ChatTriggerNodeType)
	}
	return chat.Parameters
}

func jsonOf(value any) string {
	encoded, _ := json.Marshal(value)
	return string(encoded)
}

// Every published version imports onto the chat trigger, keeps its version,
// and gets the settings n8n ran it with where the export left them out: a
// private chat answering when the last node finishes, a public one hosted,
// open, and the same; a Chat Hub chat streaming from 1.2, the first version
// that streams.
func TestChatTriggerImportAppliesEachVersionsDefaults(t *testing.T) {
	t.Parallel()

	cases := []struct {
		version    string
		parameters string
		want       string
	}{
		{"1", `{}`, `{"options":{"responseMode":"lastNode"},"public":false}`},
		{"1.1", `{"options":{}}`, `{"options":{"responseMode":"lastNode"},"public":false}`},
		{"1.2", `{}`, `{"options":{"responseMode":"lastNode"},"public":false}`},
		{"1.3", `{}`, `{"options":{"responseMode":"lastNode"},"public":false}`},
		{"1.4", `{}`, `{"options":{"responseMode":"lastNode"},"public":false}`},
		{"1.5", `{}`, `{"options":{"responseMode":"lastNode"},"public":false}`},
		{"1", `{"public":true}`, `{"authentication":"none","mode":"hostedChat","options":{"responseMode":"lastNode"},"public":true}`},
		{"1.4", `{"public":true}`, `{"authentication":"none","mode":"hostedChat","options":{"responseMode":"lastNode"},"public":true}`},
		{"1.5", `{"public":true,"mode":"webhook"}`, `{"authentication":"none","mode":"webhook","options":{"responseMode":"lastNode"},"public":true}`},
		// Chat Hub: streaming is the default from 1.2; 1.1 has no streaming.
		{"1.1", `{"public":true,"availableInChat":true}`, `{"authentication":"none","mode":"hostedChat","options":{"responseMode":"lastNode"},"public":true}`},
		{"1.2", `{"public":true,"availableInChat":true}`, `{"authentication":"none","mode":"hostedChat","options":{"responseMode":"streaming"},"public":true}`},
		{"1.5", `{"availableInChat":true}`, `{"options":{"responseMode":"streaming"},"public":false}`},
		// A chosen mode is never replaced by a default.
		{"1.5", `{"availableInChat":true,"options":{"responseMode":"lastNode"}}`, `{"options":{"responseMode":"lastNode"},"public":false}`},
	}
	for _, tc := range cases {
		t.Run(tc.version+" "+tc.parameters, func(t *testing.T) {
			t.Parallel()
			result := importFixture(t, chatWorkflow(tc.version, tc.parameters, "", "", ""))
			if got := jsonOf(chatParameters(t, result)); got != tc.want {
				t.Errorf("parameters = %s\nwant       %s", got, tc.want)
			}
			if got := nodeByName(result.Document, chatName).TypeVersion.String(); got != tc.version {
				t.Errorf("typeVersion = %s, want the source's %s", got, tc.version)
			}
			for field, issue := range chatIssues(result) {
				if issue.Severity == n8n.SeverityBlocking {
					t.Errorf("blocking issue on %s: %s", field, issue.Reason)
				}
			}
		})
	}
}

// A public hosted chat with every setting n8n has crosses key for key, and
// compiles: the chat's own validator accepts what the import wrote.
func TestChatTriggerImportCarriesEverySetting(t *testing.T) {
	t.Parallel()

	parameters := `{"public":true,"mode":"hostedChat","authentication":"none","initialMessages":"Hi!\nAsk me anything.",
	  "options":{"allowFileUploads":true,"allowedFilesMimeTypes":"image/*,application/pdf","allowedOrigins":"https://shop.example",
	    "inputPlaceholder":"Your question","loadPreviousSession":"memory","responseMode":"streaming","showWelcomeScreen":true,
	    "getStarted":"Start","subtitle":"We answer fast","title":"Support","customCss":":root { --chat--color-primary: #0a0; }"}}`
	result := importFixture(t, chatWorkflow("1.4", parameters, "", "", memoryIntoChat))
	want := `{"authentication":"none","initialMessages":"Hi!\nAsk me anything.","mode":"hostedChat","options":{` +
		`"allowFileUploads":true,"allowedFilesMimeTypes":"image/*,application/pdf","allowedOrigins":"https://shop.example",` +
		`"customCss":":root { --chat--color-primary: #0a0; }","getStarted":"Start","inputPlaceholder":"Your question",` +
		`"loadPreviousSession":"memory","responseMode":"streaming","showWelcomeScreen":true,"subtitle":"We answer fast",` +
		`"title":"Support"},"public":true}`
	if got := jsonOf(chatParameters(t, result)); got != want {
		t.Errorf("parameters = %s\nwant       %s", got, want)
	}
	for field, issue := range chatIssues(result) {
		if field != "webhookId" {
			t.Errorf("unexpected issue on %s (%s): %s", field, issue.Severity, issue.Reason)
		}
	}
	compileImported(t, result.Document, registry(t))
}

// The memory edge into the trigger is kept exactly when the trigger has a
// Memory input, as n8n gives it one: a public chat showing earlier messages
// from memory. Otherwise the edge did nothing in n8n, and the report says so.
func TestChatTriggerImportKeepsTheMemoryEdgeOnlyWhereItIsRead(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name, parameters string
		kept             bool
		settingDropped   bool
	}{
		{"public, from memory", `{"public":true,"options":{"loadPreviousSession":"memory"}}`, true, false},
		{"embedded, from memory", `{"public":true,"mode":"webhook","options":{"loadPreviousSession":"memory"}}`, true, false},
		{"public, off", `{"public":true,"options":{"loadPreviousSession":"notSupported"}}`, false, false},
		{"public, manually", `{"public":true,"options":{"loadPreviousSession":"manually"}}`, false, false},
		{"private, from memory", `{"options":{"loadPreviousSession":"memory"}}`, false, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			result := importFixture(t, chatWorkflow("1.4", tc.parameters, "", "", memoryIntoChat))
			kept := false
			for _, connection := range result.Document.Connections {
				if connection.Target.NodeID == "c" && connection.Kind == workflow.ConnectionMemory {
					kept = connection.Source.NodeID == "w" && connection.Target.Port == "memory"
				}
			}
			if kept != tc.kept {
				t.Errorf("memory edge kept = %t, want %t", kept, tc.kept)
			}
			issues := chatIssues(result)
			edge, edgeReported := issues["connections"]
			if tc.kept && edgeReported {
				t.Errorf("a kept edge was reported: %s", edge.Reason)
			}
			if !tc.kept && (!edgeReported || edge.Severity != n8n.SeverityDropped || !strings.Contains(edge.Reason, `"Memory"`)) {
				t.Errorf("a dropped edge must be reported as dropped, naming the memory: %#v", edge)
			}
			setting, settingReported := issues["options.loadPreviousSession"]
			if settingReported != tc.settingDropped || (tc.settingDropped && setting.Severity != n8n.SeverityDropped) {
				t.Errorf("options.loadPreviousSession reported = %t (%#v), want %t", settingReported, setting, tc.settingDropped)
			}
			if _, present := chatParameters(t, result)["options"].(map[string]any)["loadPreviousSession"]; present == tc.settingDropped {
				t.Errorf("options.loadPreviousSession carried = %t, want %t", present, !tc.settingDropped)
			}
			compileImported(t, result.Document, registry(t))
		})
	}
}

// Each authentication mode crosses as its own, n8n's user auth as this
// server's, with what changed on the way named.
func TestChatTriggerImportAuthenticationModes(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name, version, parameters, credentials string
		want                                   string
		reported                               map[string]n8n.IssueSeverity
	}{
		{name: "none", version: "1.4", parameters: `{"public":true,"authentication":"none"}`, want: "none",
			reported: map[string]n8n.IssueSeverity{}},
		{name: "basic", version: "1.4", parameters: `{"public":true,"authentication":"basicAuth"}`,
			credentials: `{"httpBasicAuth":{"id":"7","name":"Chat login"}}`, want: "basicAuth",
			reported: map[string]n8n.IssueSeverity{"credentials": n8n.SeverityBlocking}},
		{name: "basic without a credential", version: "1.4", parameters: `{"public":true,"authentication":"basicAuth"}`,
			want: "basicAuth", reported: map[string]n8n.IssueSeverity{"credentials": n8n.SeverityBlocking}},
		{name: "user auth at 1.5", version: "1.5", parameters: `{"public":true,"authentication":"n8nUserAuth"}`,
			want: "kilasflowUserAuth", reported: map[string]n8n.IssueSeverity{"authentication": n8n.SeverityLossy}},
		// Below 1.5 n8n left the user off the item unless asked.
		{name: "user auth at 1.4", version: "1.4", parameters: `{"public":true,"authentication":"n8nUserAuth"}`,
			want: "kilasflowUserAuth", reported: map[string]n8n.IssueSeverity{
				"authentication": n8n.SeverityLossy, "includeUserInOutput": n8n.SeverityLossy}},
		{name: "user auth at 1.4, user included", version: "1.4",
			parameters: `{"public":true,"authentication":"n8nUserAuth","includeUserInOutput":true}`,
			want:       "kilasflowUserAuth", reported: map[string]n8n.IssueSeverity{"authentication": n8n.SeverityLossy}},
		{name: "user auth with n8n's extra checks", version: "1.5",
			parameters: `{"public":true,"authentication":"n8nUserAuth","requireExecuteAccess":true,"trustedSource":"okta","includeUserInOutput":false}`,
			want:       "kilasflowUserAuth", reported: map[string]n8n.IssueSeverity{
				"authentication": n8n.SeverityLossy, "requireExecuteAccess": n8n.SeverityLossy,
				"trustedSource": n8n.SeverityDropped, "includeUserInOutput": n8n.SeverityLossy}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			result := importFixture(t, chatWorkflow(tc.version, tc.parameters, tc.credentials, "", ""))
			if got := chatParameters(t, result)["authentication"]; got != tc.want {
				t.Errorf("authentication = %#v, want %q", got, tc.want)
			}
			got := map[string]n8n.IssueSeverity{}
			for field, issue := range chatIssues(result) {
				if field != "webhookId" && !strings.HasPrefix(field, "options.") && field != "initialMessages" {
					got[field] = issue.Severity
				}
			}
			if !reflect.DeepEqual(got, tc.reported) {
				t.Errorf("reported = %v, want %v\n%#v", got, tc.reported, result.Unsupported)
			}
			if tc.credentials != "" {
				issue := chatIssues(result)["credentials"]
				if len(issue.CredentialTypes) == 0 || issue.CredentialTypes[0] != "httpBasicAuth" {
					t.Errorf("the credential issue offers %v, want httpBasicAuth first", issue.CredentialTypes)
				}
				if chat := nodeByName(result.Document, chatName); len(chat.Credentials) != 0 {
					t.Errorf("n8n's credential reference was carried: %v", chat.Credentials)
				}
			}
		})
	}
}

// What has no counterpart is named, one note per setting, and nothing of it
// reaches the imported node.
func TestChatTriggerImportNamesWhatItDoesNotCarry(t *testing.T) {
	t.Parallel()

	parameters := `{"public":true,"mode":"webhook","availableInChat":true,"agentName":"Helper","agentDescription":"Answers",
	  "agentIcon":{"type":"icon","value":"bot"},"suggestedPrompts":{"prompts":[{"text":"Hi"}]},"binaryPropertyName":"upload",
	  "hostedChatNotice":"","futureSetting":1,
	  "options":{"responseMode":"lastNode","autoSaveHighlightedData":true,"somethingNew":"x"}}`
	result := importFixture(t, chatWorkflow("1.5", parameters, "", "", ""))
	issues := chatIssues(result)
	for _, field := range []string{"availableInChat", "agentName", "agentDescription", "agentIcon", "suggestedPrompts",
		"binaryPropertyName", "futureSetting", "options.autoSaveHighlightedData", "options.somethingNew"} {
		issue, reported := issues[field]
		if !reported || issue.Severity != n8n.SeverityDropped {
			t.Errorf("%s: reported = %t, severity %q, want dropped", field, reported, issue.Severity)
		}
	}
	if strings.Contains(issues["availableInChat"].Reason, "editor-only") {
		t.Errorf("the reason still calls the chat editor-only: %s", issues["availableInChat"].Reason)
	}
	if _, reported := issues["hostedChatNotice"]; reported {
		t.Error("n8n's notice, which holds nothing, was reported")
	}
	want := `{"authentication":"none","mode":"webhook","options":{"responseMode":"lastNode"},"public":true}`
	if got := jsonOf(chatParameters(t, result)); got != want {
		t.Errorf("parameters = %s\nwant       %s", got, want)
	}
	// Options that are not a collection cannot be read, and say so.
	unreadable := importFixture(t, chatWorkflow("1.4", `{"public":true,"options":"={{ $json.options }}"}`, "", "", ""))
	if issue := chatIssues(unreadable)["options"]; issue.Severity != n8n.SeverityDropped {
		t.Errorf("unreadable options issue = %#v, want dropped", issue)
	}
	// availableInChat left false is n8n's default and says nothing.
	quiet := importFixture(t, chatWorkflow("1.5", `{"availableInChat":false}`, "", "", ""))
	if issue, reported := chatIssues(quiet)["availableInChat"]; reported {
		t.Errorf("availableInChat false was reported: %s", issue.Reason)
	}
}

// A hosted page whose texts were left at n8n's defaults says so: the page
// shows this server's words, not n8n's, which are not copied.
func TestChatTriggerImportNamesDefaultWording(t *testing.T) {
	t.Parallel()

	result := importFixture(t, chatWorkflow("1.4", `{"public":true,"options":{"title":"Support","showWelcomeScreen":true}}`, "", "", ""))
	issue, reported := chatIssues(result)["initialMessages"]
	if !reported || issue.Severity != n8n.SeverityLossy {
		t.Fatalf("default wording not reported: %#v", chatIssues(result))
	}
	for _, field := range []string{"initialMessages", "options.subtitle", "options.inputPlaceholder", "options.getStarted"} {
		if !strings.Contains(issue.Reason, field) {
			t.Errorf("the note does not name %s: %s", field, issue.Reason)
		}
	}
	if strings.Contains(issue.Reason, "options.title") {
		t.Errorf("the note names options.title, which was set: %s", issue.Reason)
	}
	// An embedded chat has no page, so its wording is the widget's.
	embedded := importFixture(t, chatWorkflow("1.4", `{"public":true,"mode":"webhook"}`, "", "", ""))
	for field, issue := range chatIssues(embedded) {
		if strings.Contains(issue.Reason, "wording") {
			t.Errorf("an embedded chat was told about page wording on %s", field)
		}
	}
}

// responseNodes is kept as written and reported as blocking: the chat
// validator refuses it until Respond to Chat exists here, and a value mapped
// to lastNode would keep answering from the last node after it does.
func TestChatTriggerImportKeepsResponseNodesAndReportsIt(t *testing.T) {
	t.Parallel()

	respond := `,{"id":"r","name":"Respond to Chat","type":"@n8n/n8n-nodes-langchain.chat","typeVersion":1.3,"position":[440,0],
	  "parameters":{"message":"={{ $json.output }}"}}`
	fixture := strings.Replace(chatWorkflow("1.4", `{"public":true,"options":{"responseMode":"responseNodes"}}`, "", respond, ""),
		`"Memory": {"ai_memory"`, `"Agent": {"main": [[{"node":"Respond to Chat","type":"main","index":0}]]},
    "Memory": {"ai_memory"`, 1)
	result := importFixture(t, fixture)
	if got := chatParameters(t, result)["options"].(map[string]any)["responseMode"]; got != "responseNodes" {
		t.Errorf("responseMode = %#v, want responseNodes kept", got)
	}
	issue := chatIssues(result)["options.responseMode"]
	if issue.Severity != n8n.SeverityBlocking || !strings.Contains(issue.Reason, "Respond to Chat") {
		t.Errorf("responseNodes issue = %#v, want blocking and naming Respond to Chat", issue)
	}
	var placeholder n8n.ImportIssue
	for _, candidate := range result.Unsupported {
		if candidate.NodeName == "Respond to Chat" && candidate.Field == "" {
			placeholder = candidate
		}
	}
	if placeholder.Severity != n8n.SeverityBlocking || !strings.Contains(placeholder.Reason, "@n8n/n8n-nodes-langchain.chat") {
		t.Errorf("Respond to Chat placeholder issue = %#v", placeholder)
	}
	if placeholder.ReplacementType != "kilasflow.respondToWebhook" {
		t.Errorf("Respond to Chat suggests %q, want kilasflow.respondToWebhook", placeholder.ReplacementType)
	}

	// The chat's own validator says the same thing at activation.
	document := result.Document
	document.ID = "wf_chat"
	kept := document.Nodes[:0]
	for _, candidate := range document.Nodes {
		if candidate.Name != "Respond to Chat" {
			kept = append(kept, candidate)
		}
	}
	document.Nodes = kept
	edges := document.Connections[:0]
	for _, connection := range document.Connections {
		if connection.Source.NodeID != "r" && connection.Target.NodeID != "r" {
			edges = append(edges, connection)
		}
	}
	document.Connections = edges
	_, err := workflow.Compile(withAttachedCredentials(t, document), registry(t))
	if err == nil || !strings.Contains(err.Error(), "responseNodes") {
		t.Errorf("Compile() error = %v, want the chat's refusal of responseNodes", err)
	}
}

// An expression in a setting the chat reads before any run is carried as
// written, like any trigger's, and reported as blocking, as the validator
// refuses it.
func TestChatTriggerImportReportsExpressionSettings(t *testing.T) {
	t.Parallel()

	result := importFixture(t, chatWorkflow("1.4", `{"public":true,"options":{"title":"={{ $env.CHAT_TITLE }}"}}`, "", "", ""))
	title := chatParameters(t, result)["options"].(map[string]any)["title"]
	if expression, isMap := title.(map[string]any); !isMap || expression["mode"] != "expression" {
		t.Errorf("title = %#v, want the expression carried", title)
	}
	issue := chatIssues(result)["options.title"]
	if issue.Severity != n8n.SeverityBlocking || !strings.Contains(issue.Reason, "expression") {
		t.Errorf("expression issue = %#v, want blocking", issue)
	}
}

// Import, export and import again land on the same chat, its memory edge
// included, and the export writes n8n's keys at a version that has them.
func TestChatTriggerRoundTrips(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name, version, parameters, extra string
		wantVersion                      float64
	}{
		{"hosted with memory", "1.4", `{"public":true,"initialMessages":"Hi","options":{"loadPreviousSession":"memory","responseMode":"streaming","title":"Support","subtitle":"s","inputPlaceholder":"p"}}`, memoryIntoChat, 1.4},
		{"embedded with user auth", "1.5", `{"public":true,"mode":"webhook","authentication":"n8nUserAuth","options":{"allowedOrigins":"https://a.example"}}`, "", 1.5},
		{"private 1.0", "1", `{"options":{"allowFileUploads":true}}`, "", 1.1},
		{"basic auth", "1.3", `{"public":true,"mode":"webhook","authentication":"basicAuth"}`, "", 1.3},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			first := importFixture(t, chatWorkflow(tc.version, tc.parameters, "", "", tc.extra))
			document := first.Document
			document.ID = "wf_chat"
			exported := exportFixture(t, document)
			var chat n8n.Node
			for _, candidate := range exported.Nodes {
				if candidate.Name == chatName {
					chat = candidate
				}
			}
			if chat.Type != "@n8n/n8n-nodes-langchain.chatTrigger" || chat.TypeVersion != tc.wantVersion {
				t.Errorf("exported %s %v, want n8n's chatTrigger at %v", chat.Type, chat.TypeVersion, tc.wantVersion)
			}
			if strings.Contains(tc.parameters, "n8nUserAuth") {
				if chat.Parameters["authentication"] != "n8nUserAuth" || chat.Parameters["includeUserInOutput"] != true {
					t.Errorf("exported user auth = %#v / includeUserInOutput %#v, want n8nUserAuth with the user included",
						chat.Parameters["authentication"], chat.Parameters["includeUserInOutput"])
				}
			}
			encoded, err := json.Marshal(exported)
			if err != nil {
				t.Fatalf("Marshal() error = %v", err)
			}
			second := importFixture(t, string(encoded))
			if a, b := jsonOf(chatParameters(t, first)), jsonOf(chatParameters(t, second)); a != b {
				t.Errorf("the chat changed across the round trip:\nfirst  = %s\nsecond = %s", a, b)
			}
			if a, b := memoryEdges(first.Document), memoryEdges(second.Document); a != b {
				t.Errorf("memory edges into the chat: first %d, second %d", a, b)
			}
		})
	}
}

// A chat written here exports at the oldest version that has its response
// mode: the pin otherwise, 1.2 for a public stream, 1.3 for a private stream
// or Respond to Chat.
func TestChatTriggerExportRaisesTheVersionForItsResponseMode(t *testing.T) {
	t.Parallel()

	cases := []struct {
		parameters map[string]any
		want       float64
	}{
		{map[string]any{"public": true, "options": map[string]any{"responseMode": "lastNode"}}, 1.1},
		{map[string]any{"public": true, "options": map[string]any{"responseMode": "responseNode"}}, 1.1},
		{map[string]any{"public": true, "options": map[string]any{"responseMode": "streaming"}}, 1.2},
		{map[string]any{"public": false, "options": map[string]any{"responseMode": "streaming"}}, 1.3},
		{map[string]any{"public": true, "options": map[string]any{"responseMode": "responseNodes"}}, 1.3},
	}
	for _, tc := range cases {
		document := workflow.Document{
			SchemaVersion: workflow.CurrentSchemaVersion, ID: "wf_native", Name: "Native chat",
			Nodes: []workflow.Node{{ID: "c", Name: chatName, Type: n8n.ChatTriggerNodeType, TypeVersion: workflow.V(1), Parameters: tc.parameters}},
		}
		if got := exportedVersion(t, exportFixture(t, document), chatName); got != tc.want {
			t.Errorf("%v exported at %v, want %v", tc.parameters, got, tc.want)
		}
	}
}

func memoryEdges(document workflow.Document) int {
	count := 0
	for _, connection := range document.Connections {
		if connection.Kind == workflow.ConnectionMemory && connection.Target.NodeID == "c" {
			count++
		}
	}
	return count
}

// withAttachedCredentials attaches a stand-in for every credential a node
// requires, as an author would before activating.
func withAttachedCredentials(t *testing.T, document workflow.Document) workflow.Document {
	t.Helper()
	catalogue := registry(t)
	for index, imported := range document.Nodes {
		definition, found := catalogue.Lookup(imported.Type, imported.TypeVersion)
		if !found || len(definition.RequiredCredentials) == 0 {
			continue
		}
		attached := map[string]string{}
		for _, credentialType := range definition.RequiredCredentials {
			attached[credentialType] = "cred-local"
		}
		document.Nodes[index].Credentials = attached
	}
	return document
}

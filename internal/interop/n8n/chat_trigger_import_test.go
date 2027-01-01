package n8n_test

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
	"github.com/kilaslab/kilas-flow/internal/webhook"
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
// open, greeting with this server's default opening message, and the same; a
// Chat Hub chat streaming, at every version, as n8n's webhook defaults it.
func TestChatTriggerImportAppliesEachVersionsDefaults(t *testing.T) {
	t.Parallel()

	const hosted = `"authentication":"none","initialMessages":"Hello! How can I help?","mode":"hostedChat"`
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
		{"1", `{"public":true}`, `{` + hosted + `,"options":{"responseMode":"lastNode"},"public":true}`},
		{"1.4", `{"public":true}`, `{` + hosted + `,"options":{"responseMode":"lastNode"},"public":true}`},
		{"1.5", `{"public":true,"mode":"webhook"}`, `{"authentication":"none","mode":"webhook","options":{"responseMode":"lastNode"},"public":true}`},
		// Chat Hub: n8n's webhook streams when no mode was chosen, whatever
		// the version, though its options offer streaming only from 1.2.
		{"1", `{"public":true,"availableInChat":true}`, `{` + hosted + `,"options":{"responseMode":"streaming"},"public":true}`},
		{"1.1", `{"public":true,"availableInChat":true}`, `{` + hosted + `,"options":{"responseMode":"streaming"},"public":true}`},
		{"1.2", `{"public":true,"availableInChat":true}`, `{` + hosted + `,"options":{"responseMode":"streaming"},"public":true}`},
		{"1.1", `{"availableInChat":true}`, `{"options":{"responseMode":"streaming"},"public":false}`},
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
		says                                   map[string]string
	}{
		{name: "none", version: "1.4", parameters: `{"public":true,"authentication":"none"}`, want: "none",
			reported: map[string]n8n.IssueSeverity{}},
		{name: "basic", version: "1.4", parameters: `{"public":true,"authentication":"basicAuth"}`,
			credentials: `{"httpBasicAuth":{"id":"7","name":"Chat login"}}`, want: "basicAuth",
			reported: map[string]n8n.IssueSeverity{"credentials": n8n.SeverityBlocking}},
		{name: "basic without a credential", version: "1.4", parameters: `{"public":true,"authentication":"basicAuth"}`,
			want: "basicAuth", reported: map[string]n8n.IssueSeverity{"credentials": n8n.SeverityBlocking}},
		// From 1.5 n8n put the user on the item with their name; KilasFlow
		// puts no name there.
		{name: "user auth at 1.5", version: "1.5", parameters: `{"public":true,"authentication":"n8nUserAuth"}`,
			want: "kilasflowUserAuth", reported: map[string]n8n.IssueSeverity{
				"authentication": n8n.SeverityLossy, "includeUserInOutput": n8n.SeverityLossy},
			says: map[string]string{"includeUserInOutput": "firstName and lastName"}},
		// Below 1.5 n8n left the user off the item unless asked.
		{name: "user auth at 1.4", version: "1.4", parameters: `{"public":true,"authentication":"n8nUserAuth"}`,
			want: "kilasflowUserAuth", reported: map[string]n8n.IssueSeverity{
				"authentication": n8n.SeverityLossy, "includeUserInOutput": n8n.SeverityLossy},
			says: map[string]string{"includeUserInOutput": "for signed-in members"}},
		{name: "user auth at 1.4, user included", version: "1.4",
			parameters: `{"public":true,"authentication":"n8nUserAuth","includeUserInOutput":true}`,
			want:       "kilasflowUserAuth", reported: map[string]n8n.IssueSeverity{
				"authentication": n8n.SeverityLossy, "includeUserInOutput": n8n.SeverityLossy},
			says: map[string]string{"includeUserInOutput": "firstName and lastName"}},
		// An expression decided both checks per message in n8n.
		{name: "user auth with expression checks", version: "1.5",
			parameters: `{"public":true,"authentication":"n8nUserAuth","requireExecuteAccess":"={{ true }}","includeUserInOutput":"={{ $env.WITH_USER }}"}`,
			want:       "kilasflowUserAuth", reported: map[string]n8n.IssueSeverity{
				"authentication": n8n.SeverityLossy, "requireExecuteAccess": n8n.SeverityLossy, "includeUserInOutput": n8n.SeverityLossy},
			says: map[string]string{"requireExecuteAccess": "expression", "includeUserInOutput": "expression"}},
		// n8n never asks a private chat's visitors to sign in, so a leftover
		// mode is not carried.
		{name: "private with basic auth left over", version: "1.4", parameters: `{"authentication":"basicAuth"}`,
			want: "", reported: map[string]n8n.IssueSeverity{"authentication": n8n.SeverityDropped},
			says: map[string]string{"authentication": "never asked a private chat's visitors to sign in"}},
		{name: "private with user auth left over", version: "1.5", parameters: `{"public":false,"authentication":"n8nUserAuth","requireExecuteAccess":true}`,
			want: "", reported: map[string]n8n.IssueSeverity{"authentication": n8n.SeverityDropped}},
		{name: "private with no auth", version: "1.5", parameters: `{"public":false,"authentication":"none"}`,
			want: "", reported: map[string]n8n.IssueSeverity{}},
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
			got, carried := chatParameters(t, result)["authentication"]
			if (tc.want == "" && carried) || (tc.want != "" && got != tc.want) {
				t.Errorf("authentication = %#v (carried %t), want %q", got, carried, tc.want)
			}
			reported := map[string]n8n.IssueSeverity{}
			for field, issue := range chatIssues(result) {
				if field != "webhookId" && !strings.HasPrefix(field, "options.") && field != "initialMessages" {
					reported[field] = issue.Severity
				}
			}
			if !reflect.DeepEqual(reported, tc.reported) {
				t.Errorf("reported = %v, want %v\n%#v", reported, tc.reported, result.Unsupported)
			}
			for field, phrase := range tc.says {
				if reason := chatIssues(result)[field].Reason; !strings.Contains(reason, phrase) {
					t.Errorf("%s note %q does not say %q", field, reason, phrase)
				}
			}
			if strings.Contains(chatIssues(result)["includeUserInOutput"].Reason, "always") {
				t.Errorf("the user note says KilasFlow always includes the user: %s", chatIssues(result)["includeUserInOutput"].Reason)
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

// What has no counterpart is named, one note per setting and one for n8n's
// Chat Hub, and nothing of it reaches the imported node.
func TestChatTriggerImportNamesWhatItDoesNotCarry(t *testing.T) {
	t.Parallel()

	parameters := `{"public":true,"mode":"webhook","availableInChat":true,"agentName":"Helper","agentDescription":"Answers",
	  "agentIcon":{"type":"icon","value":"bot"},"suggestedPrompts":{"prompts":[{"text":"Hi"}]},"binaryPropertyName":"upload",
	  "hostedChatNotice":"","futureSetting":1,
	  "options":{"responseMode":"lastNode","autoSaveHighlightedData":true,"somethingNew":"x","binaryPropertyName":"attachment"}}`
	result := importFixture(t, chatWorkflow("1.5", parameters, "", "", ""))
	issues := chatIssues(result)
	for _, field := range []string{"binaryPropertyName", "futureSetting", "options.autoSaveHighlightedData", "options.somethingNew"} {
		issue, reported := issues[field]
		if !reported || issue.Severity != n8n.SeverityDropped {
			t.Errorf("%s: reported = %t, severity %q, want dropped", field, reported, issue.Severity)
		}
	}
	// n8n reads the files' name from the options, and names them after it.
	if issue := issues["options.binaryPropertyName"]; issue.Severity != n8n.SeverityLossy || !strings.Contains(issue.Reason, "data0") {
		t.Errorf("options.binaryPropertyName issue = %#v, want lossy, naming KilasFlow's file keys", issue)
	}
	// Chat Hub's settings are one note, on availableInChat, naming each.
	hub := issues["availableInChat"]
	if hub.Severity != n8n.SeverityDropped {
		t.Errorf("availableInChat issue = %#v, want dropped", hub)
	}
	for _, field := range []string{"availableInChat", "agentName", "agentDescription", "agentIcon", "suggestedPrompts"} {
		if !strings.Contains(hub.Reason, field) {
			t.Errorf("the Chat Hub note does not name %s: %s", field, hub.Reason)
		}
		if _, separate := issues[field]; separate && field != "availableInChat" {
			t.Errorf("%s has a note of its own beside the Chat Hub note", field)
		}
	}
	if strings.Contains(hub.Reason, "editor-only") {
		t.Errorf("the reason still calls the chat editor-only: %s", hub.Reason)
	}
	if _, reported := issues["hostedChatNotice"]; reported {
		t.Error("n8n's notice, which holds nothing, was reported")
	}
	want := `{"authentication":"none","mode":"webhook","options":{"responseMode":"lastNode"},"public":true}`
	if got := jsonOf(chatParameters(t, result)); got != want {
		t.Errorf("parameters = %s\nwant       %s", got, want)
	}
	// One Chat Hub setting reads as one.
	alone := chatIssues(importFixture(t, chatWorkflow("1.5", `{"public":true,"availableInChat":true}`, "", "", "")))["availableInChat"]
	if !strings.Contains(alone.Reason, "availableInChat lists the workflow") || !strings.Contains(alone.Reason, "it was not carried") {
		t.Errorf("the Chat Hub note for one setting = %q, want it worded for one", alone.Reason)
	}
	// availableInChat left false is n8n's default and says nothing.
	quiet := importFixture(t, chatWorkflow("1.5", `{"availableInChat":false}`, "", "", ""))
	if issue, reported := chatIssues(quiet)["availableInChat"]; reported {
		t.Errorf("availableInChat false was reported: %s", issue.Reason)
	}
}

// Options that are one expression are carried and reported as blocking, as
// the chat refuses them: dropped, the chat would activate on its defaults,
// every origin allowed. Options that are not a collection at all cannot be
// read, and say so.
func TestChatTriggerImportReportsUnreadableOptions(t *testing.T) {
	t.Parallel()

	expression := importFixture(t, chatWorkflow("1.4", `{"public":true,"options":"={{ $json.options }}"}`, "", "", ""))
	if issue := chatIssues(expression)["options"]; issue.Severity != n8n.SeverityBlocking || !strings.Contains(issue.Reason, "expression") {
		t.Errorf("expression options issue = %#v, want blocking", issue)
	}
	options := chatParameters(t, expression)["options"]
	if carried, isMap := options.(map[string]any); !isMap || carried["mode"] != "expression" {
		t.Errorf("options = %#v, want the expression carried", options)
	}
	if err := compileImportedChat(t, expression.Document, false); err == nil || !strings.Contains(err.Error(), "options") {
		t.Errorf("Compile() error = %v, want the chat's refusal of its options", err)
	}
	if reason := chatIssues(expression)["options"].Reason; !strings.Contains(reason, "clear the trigger's Options field") {
		t.Errorf("the options note does not say how to fix it in the editor: %s", reason)
	}
	// initialMessages is top-level, so its default is known whatever the
	// options hold: the note names it, and only it.
	greeting := chatIssues(expression)["initialMessages"]
	if greeting.Severity != n8n.SeverityLossy || !strings.Contains(greeting.Reason, webhook.ChatDefaultInitialMessages) ||
		strings.Contains(greeting.Reason, "options.") {
		t.Errorf("initialMessages issue = %#v, want the default greeting named and no option guessed", greeting)
	}
	if got := chatParameters(t, expression)["initialMessages"]; got != webhook.ChatDefaultInitialMessages {
		t.Errorf("initialMessages = %#v, want the default greeting", got)
	}

	unreadable := importFixture(t, chatWorkflow("1.4", `{"public":true,"options":7}`, "", "", ""))
	if issue := chatIssues(unreadable)["options"]; issue.Severity != n8n.SeverityDropped {
		t.Errorf("unreadable options issue = %#v, want dropped", issue)
	}
}

// A value the chat does not accept is carried as written and reported as
// blocking, as the chat's validator refuses it: n8n's export can hold one only
// by hand, and the n8n chat could not have run on it either.
func TestChatTriggerImportReportsValuesTheChatRefuses(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name, parameters, field string
	}{
		{"public as another text", `{"public":"yes"}`, "public"},
		{"a response mode n8n's chat does not have", `{"public":true,"options":{"responseMode":"onReceived"}}`, "options.responseMode"},
		{"a mode outside the set", `{"public":true,"mode":"popup"}`, "mode"},
		{"a flag as text", `{"public":true,"options":{"allowFileUploads":"yes"}}`, "options.allowFileUploads"},
		{"a title that is not text", `{"public":true,"options":{"title":42}}`, "options.title"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			result := importFixture(t, chatWorkflow("1.4", tc.parameters, "", "", ""))
			issue := chatIssues(result)[tc.field]
			if issue.Severity != n8n.SeverityBlocking || !strings.Contains(issue.Reason, "does not accept") {
				t.Errorf("%s issue = %#v, want blocking", tc.field, issue)
			}
			if err := compileImportedChat(t, result.Document, false); err == nil {
				t.Errorf("Compile() succeeded, want the chat to refuse %s", tc.field)
			}
		})
	}
}

// A flag can be the text "true": it is what it says, and nothing is reported.
func TestChatTriggerImportReadsAFlagWrittenAsText(t *testing.T) {
	t.Parallel()
	result := importFixture(t, chatWorkflow("1.4", `{"public":"true","options":{"allowFileUploads":"false"}}`, "", "", ""))
	if issues := chatIssues(result); len(issues["public"].Reason)+len(issues["options.allowFileUploads"].Reason) > 0 {
		t.Errorf("issues = %v, want none for the flags", issues)
	}
	for _, node := range result.Document.Nodes {
		if options, _ := node.Parameters["options"].(map[string]any); node.Type == "kilasflow.chatTrigger" && (node.Parameters["public"] != true || options["allowFileUploads"] != false) {
			t.Errorf("the chat reads %v", node.Parameters)
		}
	}
	if err := compileImportedChat(t, result.Document, false); err != nil {
		t.Error(err)
	}
}

// A public that is an expression leaves the chat's publicity unknown: what
// n8n reads only for a public chat is kept, the memory edge with it, and the
// chat is refused until public is set.
func TestChatTriggerImportKeepsPublicOnlySettingsWhenPublicIsAnExpression(t *testing.T) {
	t.Parallel()

	result := importFixture(t, chatWorkflow("1.4",
		`{"public":"={{ $env.CHAT_PUBLIC }}","authentication":"basicAuth","options":{"loadPreviousSession":"memory"}}`,
		`{"httpBasicAuth":{"id":"7","name":"Chat login"}}`, "", memoryIntoChat))
	issues := chatIssues(result)
	if issue := issues["public"]; issue.Severity != n8n.SeverityBlocking {
		t.Errorf("public issue = %#v, want blocking", issue)
	}
	parameters := chatParameters(t, result)
	if parameters["authentication"] != "basicAuth" {
		t.Errorf("authentication = %#v, want basicAuth kept", parameters["authentication"])
	}
	if load := parameters["options"].(map[string]any)["loadPreviousSession"]; load != "memory" {
		t.Errorf("loadPreviousSession = %#v, want memory kept", load)
	}
	if memoryEdges(result.Document) != 1 {
		t.Errorf("memory edges into the chat = %d, want the edge kept", memoryEdges(result.Document))
	}
	if issue, reported := issues["connections"]; reported {
		t.Errorf("the kept memory edge was reported: %s", issue.Reason)
	}
	if err := compileImportedChat(t, result.Document, true); err == nil || !strings.Contains(err.Error(), "public") {
		t.Errorf("Compile() error = %v, want the chat's refusal of an expression in public", err)
	}
}

// Basic auth compiles exactly where n8n ran it: a private chat's leftover mode
// is not carried and compiles with nothing attached; a public chat without a
// credential is refused, as the report says; with one attached it compiles.
func TestChatTriggerImportBasicAuthCompilesAsN8NRanIt(t *testing.T) {
	t.Parallel()

	private := importFixture(t, chatWorkflow("1.4", `{"authentication":"basicAuth"}`, "", "", ""))
	if issue := chatIssues(private)["authentication"]; issue.Severity != n8n.SeverityDropped {
		t.Errorf("private basic auth issue = %#v, want dropped", issue)
	}
	if err := compileImportedChat(t, private.Document, false); err != nil {
		t.Errorf("Compile() error = %v, want a private chat with basic auth left over to compile", err)
	}

	// The credential the private chat still names in n8n was never used, so
	// there is nothing to attach and nothing blocks.
	named := importFixture(t, chatWorkflow("1.4", `{"authentication":"basicAuth"}`, `{"httpBasicAuth":{"id":"7","name":"Chat login"}}`, "", ""))
	dropped := false
	for _, issue := range named.Unsupported {
		if issue.NodeName != chatName {
			continue
		}
		if issue.Severity == n8n.SeverityBlocking {
			t.Errorf("a private chat with basic auth left over blocks on %s: %s", issue.Field, issue.Reason)
		}
		dropped = dropped || (issue.Field == "credentials" && issue.Severity == n8n.SeverityDropped)
	}
	if !dropped {
		t.Errorf("the private chat's unused credential is not reported as left behind: %#v", named.Unsupported)
	}
	if err := compileImportedChat(t, named.Document, false); err != nil {
		t.Errorf("Compile() error = %v, want the private chat to compile with nothing attached", err)
	}

	public := importFixture(t, chatWorkflow("1.4", `{"public":true,"authentication":"basicAuth"}`, "", "", ""))
	if issue := chatIssues(public)["credentials"]; issue.Severity != n8n.SeverityBlocking {
		t.Errorf("public basic auth without a credential: issue = %#v, want blocking", issue)
	}
	if err := compileImportedChat(t, public.Document, false); err == nil || !strings.Contains(err.Error(), "httpBasicAuth") {
		t.Errorf("Compile() error = %v, want the chat refused for want of an httpBasicAuth credential", err)
	}
	if err := compileImportedChat(t, public.Document, true); err != nil {
		t.Errorf("Compile() error = %v, want a public basic-auth chat with its credential attached to compile", err)
	}
}

// A hosted public chat that left its opening messages at n8n's default greets
// with this server's default, since the page shows none without one; one set
// to nothing stays silent, and a chat with no page gets none.
func TestChatTriggerImportWritesTheDefaultGreeting(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name, parameters string
		want             any
	}{
		{"hosted, left at the default", `{"public":true}`, webhook.ChatDefaultInitialMessages},
		{"hosted, set", `{"public":true,"initialMessages":"Hi"}`, "Hi"},
		{"hosted, set to nothing", `{"public":true,"initialMessages":""}`, ""},
		{"embedded", `{"public":true,"mode":"webhook"}`, nil},
		{"private", `{}`, nil},
		// A chat that may be public greets like a public one.
		{"public an expression, hosted", `{"public":"={{ $env.CHAT_PUBLIC }}"}`, webhook.ChatDefaultInitialMessages},
		{"public an expression, hosted by name", `{"public":"={{ $env.CHAT_PUBLIC }}","mode":"hostedChat"}`, webhook.ChatDefaultInitialMessages},
		{"public an expression, embedded", `{"public":"={{ $env.CHAT_PUBLIC }}","mode":"webhook"}`, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			result := importFixture(t, chatWorkflow("1.4", tc.parameters, "", "", ""))
			if got := chatParameters(t, result)["initialMessages"]; got != tc.want {
				t.Errorf("initialMessages = %#v, want %#v", got, tc.want)
			}
		})
	}
	result := importFixture(t, chatWorkflow("1.4", `{"public":true}`, "", "", ""))
	if reason := chatIssues(result)["initialMessages"].Reason; !strings.Contains(reason, webhook.ChatDefaultInitialMessages) {
		t.Errorf("the wording note does not say the default greeting was written: %s", reason)
	}
}

// A public chat's address does not carry, and its note says who must act on
// that; a private chat has no address, and its webhook id is only dropped.
func TestChatTriggerImportSaysThePublicAddressChanges(t *testing.T) {
	t.Parallel()

	public := chatIssues(importFixture(t, chatWorkflow("1.4", `{"public":true,"mode":"webhook"}`, "", "", "")))["webhookId"]
	if public.Severity != n8n.SeverityLossy || !strings.Contains(public.Reason, "every page that embeds the chat") {
		t.Errorf("public webhookId issue = %#v, want lossy, naming the embedding pages", public)
	}
	private := chatIssues(importFixture(t, chatWorkflow("1.4", `{}`, "", "", "")))["webhookId"]
	if private.Severity != n8n.SeverityDropped || strings.Contains(private.Reason, "embeds") {
		t.Errorf("private webhookId issue = %#v, want the plain dropped note", private)
	}
}

// compileImportedChat compiles an import as its author would activate it,
// attaching a credential to each node that needs one for its configuration,
// and to the chat trigger only when withChatCredential is set.
func compileImportedChat(t *testing.T, document workflow.Document, withChatCredential bool) error {
	t.Helper()
	catalogue := registry(t)
	document.ID = "wf_chat"
	nodes := make([]workflow.Node, len(document.Nodes))
	copy(nodes, document.Nodes)
	for index, imported := range nodes {
		if imported.Type == n8n.ChatTriggerNodeType {
			if withChatCredential {
				nodes[index].Credentials = map[string]string{"httpBasicAuth": "cred-local"}
			}
			continue
		}
		definition, found := catalogue.Lookup(imported.Type, imported.TypeVersion)
		if !found {
			continue
		}
		required := definition.RequiredCredentials
		if definition.RequiredCredentialsFor != nil {
			required = definition.RequiredCredentialsFor(imported.Parameters, imported.TypeVersion)
		}
		if len(required) == 0 {
			continue
		}
		attached := map[string]string{}
		for _, credentialType := range required {
			attached[credentialType] = "cred-local"
		}
		nodes[index].Credentials = attached
	}
	document.Nodes = nodes
	_, err := workflow.Compile(document, catalogue)
	return err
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

// A chat that answers through Respond to Chat nodes imports as it was, and
// so do its Respond to Chat nodes: nothing blocks it, and it compiles.
func TestChatTriggerImportKeepsResponseNodesWithItsRespondToChatNodes(t *testing.T) {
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
	if issue, reported := chatIssues(result)["options.responseMode"]; reported {
		t.Errorf("responseNodes reported %#v, want no note now that Respond to Chat imports", issue)
	}
	for _, issue := range result.Unsupported {
		if issue.Severity == n8n.SeverityBlocking {
			t.Errorf("blocking issue %#v, want none", issue)
		}
	}
	respondNode := nodeByName(result.Document, "Respond to Chat")
	if respondNode.Type != n8n.RespondToChatNodeType {
		t.Fatalf("Respond to Chat imported as %q, want %s", respondNode.Type, n8n.RespondToChatNodeType)
	}
	if got := respondNode.Parameters["message"]; !reflect.DeepEqual(got, map[string]any{"mode": "expression", "value": "{{ $json.output }}"}) {
		t.Errorf("message = %#v, want the expression carried", got)
	}

	document := result.Document
	document.ID = "wf_chat"
	if _, err := workflow.Compile(withAttachedCredentials(t, document), registry(t)); err != nil {
		t.Errorf("Compile() error = %v, want the chat and its Respond to Chat node to compile", err)
	}
}

// Respond to Chat as an agent's tool has nothing here to stand in for it, so
// it imports as the placeholder with a sentence on doing without it and no
// node to start from.
func TestRespondToChatToolSaysHowToDoWithoutIt(t *testing.T) {
	t.Parallel()

	tool := `,{"id":"r","name":"Tell the visitor","type":"@n8n/n8n-nodes-langchain.chatTool","typeVersion":1.3,"position":[440,200],
	  "parameters":{"message":"={{ $fromAI('message') }}"}}`
	fixture := strings.Replace(chatWorkflow("1.4", `{"public":true}`, "", tool, ""),
		`"Memory": {"ai_memory"`, `"Tell the visitor": {"ai_tool": [[{"node":"Agent","type":"ai_tool","index":0}]]},
    "Memory": {"ai_memory"`, 1)
	result := importFixture(t, fixture)
	var placeholder n8n.ImportIssue
	for _, candidate := range result.Unsupported {
		if candidate.NodeName == "Tell the visitor" && candidate.Field == "" {
			placeholder = candidate
		}
	}
	if placeholder.Severity != n8n.SeverityBlocking || !strings.Contains(placeholder.Replacement, "(kilasflow.chatTrigger)") {
		t.Errorf("Respond to Chat tool issue = %#v, want blocking with a sentence naming the Chat Trigger", placeholder)
	}
	if placeholder.ReplacementType != "" {
		t.Errorf("Respond to Chat tool suggests %q, want no node to start from", placeholder.ReplacementType)
	}
	imported := nodeByName(result.Document, "Tell the visitor")
	if imported.Type != n8n.UnsupportedNodeType || imported.Parameters["replacement"] == nil {
		t.Errorf("Respond to Chat tool imported as %s with %v, want the placeholder carrying the sentence", imported.Type, imported.Parameters)
	}
	if _, typed := imported.Parameters["replacementType"]; typed {
		t.Errorf("the placeholder offers a replacement type: %v", imported.Parameters["replacementType"])
	}
}

// A private chat exports without what no version of n8n's private chat has:
// authentication, the hosted page's options and a Respond to Webhook answer.
// One note names them; a public chat writes them all.
func TestChatTriggerExportLeavesPublicOnlySettingsOffAPrivateChat(t *testing.T) {
	t.Parallel()

	settings := func(public bool) map[string]any {
		return map[string]any{
			"public": public, "mode": "hostedChat", "authentication": "kilasflowUserAuth",
			"options": map[string]any{
				"responseMode": "responseNode", "allowFileUploads": true, "title": "Support", "customCss": "a{}",
			},
		}
	}
	export := func(public bool) (n8n.Node, []n8n.Lossy) {
		document := workflow.Document{
			SchemaVersion: workflow.CurrentSchemaVersion, ID: "wf_native", Name: "Native chat",
			Nodes: []workflow.Node{{ID: "c", Name: chatName, Type: n8n.ChatTriggerNodeType, TypeVersion: workflow.V(1), Parameters: settings(public)}},
		}
		result, err := n8n.Export(document, registry(t))
		if err != nil {
			t.Fatalf("Export() error = %v", err)
		}
		var lossy []n8n.Lossy
		for _, issue := range result.Lossy {
			if issue.NodeName == chatName {
				lossy = append(lossy, issue)
			}
		}
		return result.Document.Nodes[0], lossy
	}

	private, notes := export(false)
	want := `{"mode":"hostedChat","options":{"allowFileUploads":true},"public":false}`
	if got := jsonOf(private.Parameters); got != want {
		t.Errorf("private chat exported as %s\nwant                    %s", got, want)
	}
	if len(notes) != 1 {
		t.Fatalf("private chat notes = %#v, want one", notes)
	}
	for _, field := range []string{"authentication", "options.title", "options.customCss", "options.responseMode", "last node finishes"} {
		if !strings.Contains(notes[0].Reason, field) {
			t.Errorf("the note does not name %s: %s", field, notes[0].Reason)
		}
	}

	public, _ := export(true)
	if public.Parameters["authentication"] != "n8nUserAuth" || public.Parameters["includeUserInOutput"] != true {
		t.Errorf("public chat exported %v, want n8n user auth with the user included", public.Parameters)
	}
	if options := public.Parameters["options"].(map[string]any); options["title"] != "Support" || options["responseMode"] != "responseNode" {
		t.Errorf("public chat options = %v, want every option written", options)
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
	// The chat's validator says the same thing at activation.
	if err := compileImportedChat(t, result.Document, false); err == nil || !strings.Contains(err.Error(), "options.title") {
		t.Errorf("Compile() error = %v, want the chat's refusal of an expression in options.title", err)
	}
}

// n8n's editor marks any field switched to Expression with `=`, and evaluates
// one that holds no {{ }} to the text after the `=`. A chat text written that
// way, such as a template's opening message, arrives as that fixed text with
// nothing to report, the chat activates, and the export writes the text back.
// A text holding {{ }}, a setting that is a choice, allowed origins (which
// n8n reads unevaluated) and a text that starts `==` stay expressions.
func TestChatTriggerImportReadsExpressionTextsWithoutTemplatesAsText(t *testing.T) {
	t.Parallel()

	result := importFixture(t, chatWorkflow("1.4", `{"public":true,"initialMessages":"=Hi there! 👋\nHow can I help?",`+
		`"options":{"title":"=Support","subtitle":"=","customCss":"=.chat { color: red; }","allowedFilesMimeTypes":"=image/*",`+
		`"inputPlaceholder":"={{ $env.HINT }}","getStarted":"==Start","allowedOrigins":"=https://a.example","responseMode":"=lastNode"}}`, "", "", ""))
	parameters := chatParameters(t, result)
	if got := parameters["initialMessages"]; got != "Hi there! 👋\nHow can I help?" {
		t.Errorf("initialMessages = %#v, want the text after the expression marker", got)
	}
	options := parameters["options"].(map[string]any)
	for key, want := range map[string]string{"title": "Support", "subtitle": "", "customCss": ".chat { color: red; }", "allowedFilesMimeTypes": "image/*"} {
		if got := options[key]; got != want {
			t.Errorf("options.%s = %#v, want %q", key, got, want)
		}
	}
	issues := chatIssues(result)
	for _, field := range []string{"initialMessages", "options.title", "options.subtitle", "options.customCss", "options.allowedFilesMimeTypes"} {
		if issue, reported := issues[field]; reported {
			t.Errorf("%s reported %#v, want nothing: it is fixed text", field, issue)
		}
	}
	for key, want := range map[string]string{"inputPlaceholder": "{{ $env.HINT }}", "getStarted": "=Start", "allowedOrigins": "https://a.example", "responseMode": "lastNode"} {
		field := "options." + key
		if expression, isMap := options[key].(map[string]any); !isMap || expression["mode"] != "expression" || expression["value"] != want {
			t.Errorf("%s = %#v, want the expression %q carried", field, options[key], want)
		}
		if issues[field].Severity != n8n.SeverityBlocking {
			t.Errorf("%s issue = %#v, want blocking", field, issues[field])
		}
	}

	// With nothing left but plain-text expressions, the chat activates, and
	// the export writes the fixed texts n8n showed.
	plain := importFixture(t, chatWorkflow("1.4", `{"public":true,"initialMessages":"=Hi there!","options":{"title":"=Support"}}`, "", "", ""))
	for _, issue := range plain.Unsupported {
		if issue.NodeName == chatName && issue.Severity == n8n.SeverityBlocking {
			t.Errorf("blocking issue %#v, want none", issue)
		}
	}
	if err := compileImportedChat(t, plain.Document, false); err != nil {
		t.Errorf("Compile() error = %v, want the chat to activate", err)
	}
	document := plain.Document
	document.ID = "wf_chat"
	exported := exportFixture(t, document)
	var chat n8n.Node
	for _, candidate := range exported.Nodes {
		if candidate.Name == chatName {
			chat = candidate
		}
	}
	exportedOptions, _ := chat.Parameters["options"].(map[string]any)
	if chat.Parameters["initialMessages"] != "Hi there!" || exportedOptions["title"] != "Support" {
		t.Errorf("exported initialMessages %#v, title %#v, want the fixed texts", chat.Parameters["initialMessages"], exportedOptions["title"])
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
		// n8n's defaults: the greeting written on the way in crosses back.
		{"hosted at n8n's defaults", "1.4", `{"public":true}`, "", 1.4},
		// A Chat Hub chat streamed by default at 1.1; written back, it needs
		// the first version whose options offer streaming.
		{"Chat Hub at 1.1", "1.1", `{"public":true,"availableInChat":true}`, "", 1.2},
		// A chat that may be public keeps what n8n reads only for a public
		// one, on the way out as on the way in.
		{"public an expression", "1.4", `{"public":"={{ $env.X }}","authentication":"basicAuth","options":{"title":"T","responseMode":"responseNode"}}`, "", 1.4},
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

// Options that are one expression leave unknown whether the chat shows
// earlier messages from memory, so a memory connected to it is kept, on an
// input that requires none, rather than dropped as unread.
func TestChatTriggerImportKeepsTheMemoryEdgeWhenOptionsAreAnExpression(t *testing.T) {
	t.Parallel()

	result := importFixture(t, chatWorkflow("1.4", `{"public":true,"options":"={{ $json.options }}"}`, "", "", memoryIntoChat))
	if memoryEdges(result.Document) != 1 {
		t.Errorf("memory edges into the chat = %d, want the edge kept", memoryEdges(result.Document))
	}
	if issue, reported := chatIssues(result)["connections"]; reported {
		t.Errorf("the kept memory edge was reported: %s", issue.Reason)
	}
	// Refused for its options, not for the memory.
	if err := compileImportedChat(t, result.Document, false); err == nil || !strings.Contains(err.Error(), "options") {
		t.Errorf("Compile() error = %v, want the chat's refusal of its options", err)
	}
	// No memory is required while the options are unknown.
	bare := importFixture(t, chatWorkflow("1.4", `{"public":true,"options":"={{ $json.options }}"}`, "", "", ""))
	if err := compileImportedChat(t, bare.Document, false); err == nil || !strings.Contains(err.Error(), "options") {
		t.Errorf("Compile() error = %v, want the chat's refusal of its options", err)
	}
}

// chatCredentialIssues splits the chat's credentials notes into the blocking
// one and the importer's note on credentials it left behind, at most one of
// each: a credential is named once.
func chatCredentialIssues(t *testing.T, result n8n.ImportResult) (blocking, unused []n8n.ImportIssue) {
	t.Helper()
	for _, issue := range result.Unsupported {
		if issue.NodeName != chatName || issue.Field != "credentials" {
			continue
		}
		switch issue.Severity {
		case n8n.SeverityBlocking:
			blocking = append(blocking, issue)
		case n8n.SeverityDropped:
			unused = append(unused, issue)
		default:
			t.Errorf("credentials issue with severity %s: %s", issue.Severity, issue.Reason)
		}
	}
	if len(blocking) > 1 || len(unused) > 1 {
		t.Fatalf("want at most one of each, got blocking %+v unused %+v", blocking, unused)
	}
	return blocking, unused
}

// n8n reads the chat's httpBasicAuth credential only for a public chat that
// authenticates with basic auth, so the import asks for it only there and
// where it may be read: an authentication that is an expression, or a public
// that is one. Anywhere else, a private chat or a public one whose
// authentication is none or n8nUserAuth, the credential is left behind with
// the importer's note and nothing to attach; a stale credential of another
// type is left behind the same way while basic auth still blocks on its own.
func TestChatTriggerImportAsksOnlyForTheCredentialItUses(t *testing.T) {
	t.Parallel()

	basic := `{"httpBasicAuth":{"id":"7","name":"Chat login"}}`
	for _, tc := range []struct {
		name, parameters, credentials string
		// used is the types the blocking issue offers; empty means none.
		used []string
		// unused is the type the dropped note names; empty means no note.
		unused string
		// authExpression marks a carried authentication that is an expression.
		authExpression bool
	}{
		{name: "public basic auth", parameters: `{"public":true,"authentication":"basicAuth"}`, credentials: basic,
			used: []string{"httpBasicAuth"}},
		{name: "public an expression, basic auth", parameters: `{"public":"={{ $env.CHAT_PUBLIC }}","authentication":"basicAuth"}`,
			credentials: basic, used: []string{"httpBasicAuth"}},
		{name: "public, authentication an expression", parameters: `{"public":true,"authentication":"={{ $env.CHAT_AUTH }}"}`,
			credentials: basic, used: []string{"httpBasicAuth"}, authExpression: true},
		{name: "public and authentication expressions", parameters: `{"public":"={{ $env.CHAT_PUBLIC }}","authentication":"={{ $env.CHAT_AUTH }}"}`,
			credentials: basic, used: []string{"httpBasicAuth"}, authExpression: true},
		{name: "public none", parameters: `{"public":true,"authentication":"none"}`, credentials: basic, unused: "httpBasicAuth"},
		{name: "public, authentication left at none", parameters: `{"public":true}`, credentials: basic, unused: "httpBasicAuth"},
		{name: "public user auth", parameters: `{"public":true,"authentication":"n8nUserAuth"}`, credentials: basic, unused: "httpBasicAuth"},
		{name: "private basic auth", parameters: `{"authentication":"basicAuth"}`, credentials: basic, unused: "httpBasicAuth"},
		{name: "private, authentication an expression", parameters: `{"public":false,"authentication":"={{ $env.CHAT_AUTH }}"}`,
			credentials: basic, unused: "httpBasicAuth"},
		// Only a leftover of another type: basic auth still blocks, on the
		// importer's note alone, and the leftover goes.
		{name: "public basic auth with only a stale credential", parameters: `{"public":true,"authentication":"basicAuth"}`,
			credentials: `{"httpHeaderAuth":{"id":"8","name":"Old header"}}`, used: []string{"httpBasicAuth"}, unused: "httpHeaderAuth"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			result := importFixture(t, chatWorkflow("1.4", tc.parameters, tc.credentials, "", ""))
			blocking, unused := chatCredentialIssues(t, result)
			switch {
			case len(tc.used) == 0 && len(blocking) != 0:
				t.Errorf("blocking credentials issue = %+v, want none", blocking[0])
			case len(tc.used) != 0 && len(blocking) == 0:
				t.Errorf("no blocking credentials issue, want one offering %v", tc.used)
			case len(tc.used) != 0 && !reflect.DeepEqual(blocking[0].CredentialTypes, tc.used):
				t.Errorf("blocking issue offers %v, want %v: %s", blocking[0].CredentialTypes, tc.used, blocking[0].Reason)
			}
			if len(blocking) != 0 && strings.Contains(blocking[0].Reason, "names no httpBasicAuth credential") {
				t.Errorf("the chat's own note stands in for the importer's on a chat that lists a credential: %s", blocking[0].Reason)
			}
			switch {
			case tc.unused == "" && len(unused) != 0:
				t.Errorf("dropped credentials note = %+v, want none", unused[0])
			case tc.unused != "" && len(unused) == 0:
				t.Errorf("no note on the %s left behind", tc.unused)
			case tc.unused != "" && (!strings.Contains(unused[0].Reason, tc.unused) || !strings.Contains(unused[0].Reason, "needs nothing attached")):
				t.Errorf("dropped note %q, want it to name %s as needing nothing attached", unused[0].Reason, tc.unused)
			}
			if chat := nodeByName(result.Document, chatName); len(chat.Credentials) != 0 {
				t.Errorf("n8n's credential reference was carried: %v", chat.Credentials)
			}
			// The expression that keeps the credential is itself refused
			// until it is replaced, as the report says.
			if tc.authExpression {
				if issue := chatIssues(result)["authentication"]; issue.Severity != n8n.SeverityBlocking || !strings.Contains(issue.Reason, "expression") {
					t.Errorf("authentication issue = %#v, want the expression blocking", issue)
				}
			}
		})
	}
}

// The template scoreboard reads which of a chat's credentials are in use the
// way the import does (n8n.CredentialsInUse), so a chat that never read its
// leftover httpBasicAuth does not count it.
func TestChatTriggerCredentialsInUse(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name       string
		parameters map[string]any
		listed     []string
		want       string
	}{
		{"public basic auth", map[string]any{"public": true, "authentication": "basicAuth"}, []string{"httpBasicAuth"}, "httpBasicAuth"},
		{"public basic auth, only a stale credential", map[string]any{"public": true, "authentication": "basicAuth"}, []string{"httpHeaderAuth"}, "httpBasicAuth"},
		{"public an expression, basic auth", map[string]any{"public": "={{ $env.P }}", "authentication": "basicAuth"}, []string{"httpBasicAuth"}, "httpBasicAuth"},
		{"authentication an expression keeps all", map[string]any{"public": true, "authentication": "={{ $env.A }}"}, []string{"httpHeaderAuth", "httpBasicAuth"}, "httpBasicAuth,httpHeaderAuth"},
		{"public none", map[string]any{"public": true, "authentication": "none"}, []string{"httpBasicAuth"}, ""},
		{"public user auth", map[string]any{"public": true, "authentication": "n8nUserAuth"}, []string{"httpBasicAuth"}, ""},
		{"private basic auth", map[string]any{"authentication": "basicAuth"}, []string{"httpBasicAuth"}, ""},
		{"private, authentication an expression", map[string]any{"public": false, "authentication": "={{ $env.A }}"}, []string{"httpBasicAuth"}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := strings.Join(n8n.CredentialsInUse("@n8n/n8n-nodes-langchain.chatTrigger", 1.4, tc.parameters, tc.listed), ","); got != tc.want {
				t.Errorf("CredentialsInUse() = %q, want %q", got, tc.want)
			}
		})
	}
}

// An expression naming the files' key is not printed as written: the note
// says an expression named them.
func TestChatTriggerImportNamesAnExpressionBinaryPropertyName(t *testing.T) {
	t.Parallel()

	result := importFixture(t, chatWorkflow("1.5", `{"public":true,"options":{"binaryPropertyName":"={{ $json.key }}"}}`, "", "", ""))
	issue := chatIssues(result)["options.binaryPropertyName"]
	if issue.Severity != n8n.SeverityLossy || !strings.Contains(issue.Reason, "an expression named") || strings.Contains(issue.Reason, "{{") {
		t.Errorf("options.binaryPropertyName issue = %#v, want lossy, without the raw expression", issue)
	}
}

// A private chat here may show earlier messages from a connected memory;
// n8n's private chat has no Memory input, no allowed origins and no earlier
// messages, so none of them is written, and the edge is named. Its lastNode
// response mode is n8n's private default and goes unwritten and unnamed. A
// chat that may be public keeps them all.
func TestChatTriggerExportLeavesAPrivateChatsMemoryOut(t *testing.T) {
	t.Parallel()

	export := func(public any) (n8n.Document, []n8n.Lossy) {
		document := workflow.Document{
			SchemaVersion: workflow.CurrentSchemaVersion, ID: "wf_native", Name: "Native chat",
			Nodes: []workflow.Node{
				{ID: "c", Name: chatName, Type: n8n.ChatTriggerNodeType, TypeVersion: workflow.V(1), Parameters: map[string]any{
					"public": public, "options": map[string]any{
						"responseMode": "lastNode", "loadPreviousSession": "memory", "allowedOrigins": "https://a.example",
					},
				}},
				{ID: "w", Name: "Memory", Type: "kilasflow.memoryBufferWindow", TypeVersion: workflow.V(1), Parameters: map[string]any{}},
			},
			Connections: []workflow.Connection{{
				Source: workflow.Endpoint{NodeID: "w", Port: "memory"}, Target: workflow.Endpoint{NodeID: "c", Port: "memory"},
				Kind: workflow.ConnectionMemory,
			}},
		}
		result, err := n8n.Export(document, registry(t))
		if err != nil {
			t.Fatalf("Export() error = %v", err)
		}
		var lossy []n8n.Lossy
		for _, issue := range result.Lossy {
			if issue.NodeName == chatName {
				lossy = append(lossy, issue)
			}
		}
		return result.Document, lossy
	}
	memoryWritten := func(document n8n.Document) bool {
		for _, slot := range document.Connections["Memory"]["ai_memory"] {
			for _, target := range slot {
				if target.Node == chatName {
					return true
				}
			}
		}
		return false
	}
	chatOf := func(document n8n.Document) n8n.Node {
		for _, candidate := range document.Nodes {
			if candidate.Name == chatName {
				return candidate
			}
		}
		t.Fatalf("no chat in %#v", document.Nodes)
		return n8n.Node{}
	}

	private, notes := export(false)
	if got, want := jsonOf(chatOf(private).Parameters), `{"options":{},"public":false}`; got != want {
		t.Errorf("private chat exported as %s\nwant                    %s", got, want)
	}
	if memoryWritten(private) {
		t.Error("the memory edge into a private chat was written")
	}
	byField := map[string]n8n.Lossy{}
	for _, note := range notes {
		byField[note.Field] = note
	}
	if edge := byField["connections"]; edge.Severity != n8n.SeverityDropped || !strings.Contains(edge.Reason, `"Memory"`) {
		t.Errorf("edge note = %#v, want dropped, naming the memory", edge)
	}
	left := byField["options.allowedOrigins"]
	for _, field := range []string{"options.allowedOrigins", "options.loadPreviousSession"} {
		if !strings.Contains(left.Reason, field) {
			t.Errorf("the note does not name %s: %#v", field, notes)
		}
	}
	if strings.Contains(left.Reason, "responseMode") {
		t.Errorf("lastNode, n8n's private default, was named as left out: %s", left.Reason)
	}

	for _, public := range []any{true, map[string]any{"mode": "expression", "value": "{{ $env.CHAT_PUBLIC }}"}} {
		document, notes := export(public)
		options := chatOf(document).Parameters["options"].(map[string]any)
		if options["loadPreviousSession"] != "memory" || options["allowedOrigins"] != "https://a.example" || options["responseMode"] != "lastNode" {
			t.Errorf("public %v: options = %v, want every option written", public, options)
		}
		if !memoryWritten(document) {
			t.Errorf("public %v: the memory edge was not written", public)
		}
		for _, note := range notes {
			if note.Field == "connections" || strings.HasPrefix(note.Field, "options.") {
				t.Errorf("public %v: unexpected note %#v", public, note)
			}
		}
	}
}

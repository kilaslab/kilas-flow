package n8n_test

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// operationNode is a mapped n8n node that says what it does with an operation:
// parameters it runs with, so that an unknown operation is the only thing
// wrong with it in the test below.
type operationNode struct {
	version    float64
	parameters string
	// resource marks a node that also has a resource.
	resource bool
}

// n8nWithOperation is every mapped n8n type that has an operation.
var n8nWithOperation = map[string]operationNode{
	"@aldinokemal2104/n8n-nodes-gowa.gowa":  {1, `{"resource":"send","operation":"sendText","phoneOrGroupId":"628","message":"hi"}`, true},
	"n8n-nodes-gowa.gowa":                   {1, `{"resource":"send","operation":"sendText","phoneOrGroupId":"628","message":"hi"}`, true},
	"@devlikeapro/n8n-nodes-waha.WAHA":      {202502, `{"resource":"Chatting","operation":"Send Text","chatId":"1","text":"hi"}`, true},
	"n8n-nodes-waha.WAHA":                   {202502, `{"resource":"Chatting","operation":"Send Text","chatId":"1","text":"hi"}`, true},
	"@n8n/n8n-nodes-langchain.chat":         {1.2, `{"operation":"send","message":"hi"}`, false},
	"@n8n/n8n-nodes-langchain.googleGemini": {1.2, `{"resource":"text","operation":"message","modelId":"gemini-2.5-flash","messages":{"values":[{"content":"hi"}]}}`, true},
	"@n8n/n8n-nodes-langchain.openAi":       {1.8, `{"resource":"text","operation":"message","modelId":"gpt-4.1-mini","messages":{"values":[{"content":"hi"}]}}`, true},
	"n8n-nodes-base.airtable":               {2.1, `{"operation":"search","base":{"__rl":true,"mode":"id","value":"appAAAAAAAAAAAAAA"},"table":{"__rl":true,"mode":"id","value":"tblAAAAAAAAAAAAAA"}}`, true},
	"n8n-nodes-base.airtableTool":           {2.1, `{"operation":"search","base":{"__rl":true,"mode":"id","value":"appAAAAAAAAAAAAAA"},"table":{"__rl":true,"mode":"id","value":"tblAAAAAAAAAAAAAA"},"toolDescription":"d"}`, true},
	"n8n-nodes-base.apiTemplateIo":          {1, `{"resource":"image","operation":"create","imageTemplateId":"t"}`, true},
	"n8n-nodes-base.compression":            {1.1, `{"operation":"decompress"}`, false},
	"n8n-nodes-base.convertToFile":          {1.1, `{"operation":"csv"}`, false},
	"n8n-nodes-base.dataTable":              {1, `{"resource":"row","operation":"get","dataTableId":{"__rl":true,"mode":"id","value":"dt_1"}}`, true},
	"n8n-nodes-base.dataTableTool":          {1, `{"resource":"row","operation":"get","dataTableId":{"__rl":true,"mode":"id","value":"dt_1"},"toolDescription":"d"}`, true},
	"n8n-nodes-base.dateTime":               {2, `{"operation":"getCurrentDate"}`, false},
	"n8n-nodes-base.dateTimeTool":           {2, `{"operation":"getCurrentDate","toolDescription":"d"}`, false},
	"n8n-nodes-base.discord":                {2, `{"resource":"message","operation":"send","guildId":"1","channelId":"2","content":"hi"}`, true},
	"n8n-nodes-base.editImage":              {1, `{"operation":"information"}`, false},
	"n8n-nodes-base.emailSend":              {2.1, `{"operation":"send","fromEmail":"a@example.test","toEmail":"b@example.test","subject":"s","message":"Approve?","html":"hi"}`, true},
	"n8n-nodes-base.executionData":          {1, `{"operation":"save","dataToSave":{"values":[{"key":"k","value":"v"}]}}`, false},
	"n8n-nodes-base.extractFromFile":        {1, `{"operation":"csv"}`, false},
	"n8n-nodes-base.form":                   {1, `{"operation":"completion","completionTitle":"t"}`, false},
	"n8n-nodes-base.github":                 {1.1, `{"resource":"issue","operation":"get","owner":"o","repository":"r","issueNumber":1}`, true},
	"n8n-nodes-base.gmail":                  {2.1, `{"resource":"message","operation":"send","sendTo":"b@example.test","subject":"s","message":"hi"}`, true},
	"n8n-nodes-base.gmailTool":              {2.1, `{"resource":"message","operation":"send","sendTo":"b@example.test","subject":"s","message":"hi","toolDescription":"d"}`, true},
	"n8n-nodes-base.googleAnalytics":        {2, `{"resource":"report","operation":"get","propertyId":"1"}`, true},
	"n8n-nodes-base.googleCalendar":         {1.3, `{"resource":"event","operation":"getAll","calendar":"primary"}`, true},
	"n8n-nodes-base.googleCalendarTool":     {1.3, `{"resource":"event","operation":"getAll","calendar":"primary","toolDescription":"d"}`, true},
	"n8n-nodes-base.googleDocs":             {2, `{"operation":"get","documentURL":"d"}`, true},
	"n8n-nodes-base.googleDocsTool":         {2, `{"operation":"get","documentURL":"d","toolDescription":"d"}`, true},
	"n8n-nodes-base.googleDrive":            {3, `{"resource":"file","operation":"download","fileId":{"__rl":true,"mode":"id","value":"f"}}`, true},
	"n8n-nodes-base.googleSheets":           {4.5, `{"operation":"read","documentId":{"__rl":true,"mode":"id","value":"d"},"sheetName":{"__rl":true,"mode":"name","value":"S"}}`, true},
	"n8n-nodes-base.googleSheetsTool":       {4.5, `{"operation":"read","documentId":{"__rl":true,"mode":"id","value":"d"},"sheetName":{"__rl":true,"mode":"name","value":"S"},"toolDescription":"d"}`, true},
	"n8n-nodes-base.googleTasks":            {1, `{"operation":"getAll","task":"l"}`, true},
	"n8n-nodes-base.googleTasksTool":        {1, `{"operation":"getAll","task":"l","toolDescription":"d"}`, true},
	"n8n-nodes-base.hackerNews":             {1, `{"resource":"article","operation":"get","articleId":"1"}`, true},
	"n8n-nodes-base.html":                   {1.2, `{"operation":"generateHtmlTemplate","html":"<p>hi</p>"}`, false},
	"n8n-nodes-base.itemLists":              {3, `{"operation":"limit"}`, false},
	"n8n-nodes-base.linkedIn":               {1, `{"operation":"create","person":"p","text":"hi"}`, true},
	"n8n-nodes-base.microsoftExcel":         {2.1, `{"resource":"workbook","operation":"getAll"}`, true},
	"n8n-nodes-base.microsoftOutlook":       {2, `{"resource":"message","operation":"send","toRecipients":"b@example.test","subject":"s","bodyContent":"hi"}`, true},
	"n8n-nodes-base.mySql":                  {2.4, `{"operation":"executeQuery","query":"SELECT 1"}`, false},
	"n8n-nodes-base.n8n":                    {1, `{"resource":"workflow","operation":"getAll"}`, true},
	"n8n-nodes-base.notion":                 {2.2, `{"resource":"page","operation":"archive","pageId":{"__rl":true,"mode":"id","value":"59833787-2cf9-4fdf-8782-e53db20768a5"}}`, true},
	"n8n-nodes-base.openWeatherMap":         {1, `{"operation":"currentWeather","cityName":"Jakarta"}`, false},
	"n8n-nodes-base.postgres":               {2.5, `{"operation":"executeQuery","query":"SELECT 1"}`, false},
	"n8n-nodes-base.postgresTool":           {2.5, `{"operation":"executeQuery","query":"SELECT 1","toolDescription":"d"}`, false},
	"n8n-nodes-base.readWriteFile":          {1, `{"operation":"read","fileSelector":"/tmp/a"}`, false},
	"n8n-nodes-base.reddit":                 {1, `{"resource":"post","operation":"search","subreddit":"golang","keyword":"go"}`, true},
	"n8n-nodes-base.redis":                  {1, `{"operation":"get","key":"k","propertyName":"p"}`, false},
	"n8n-nodes-base.removeDuplicates":       {2, `{"operation":"removeDuplicateInputItems"}`, false},
	"n8n-nodes-base.slack":                  {2.3, `{"resource":"message","operation":"post","select":"channel","channelId":{"__rl":true,"mode":"id","value":"C1"},"text":"hi"}`, true},
	"n8n-nodes-base.slackTool":              {2.3, `{"resource":"message","operation":"post","select":"channel","channelId":{"__rl":true,"mode":"id","value":"C1"},"text":"hi","toolDescription":"d"}`, true},
	"n8n-nodes-base.spreadsheetFile":        {2, `{"operation":"fromFile"}`, false},
	"n8n-nodes-base.supabase":               {1, `{"operation":"getAll","tableId":"t"}`, true},
	"n8n-nodes-base.supabaseTool":           {1, `{"operation":"getAll","tableId":"t","toolDescription":"d"}`, true},
	"n8n-nodes-base.telegram":               {1.2, `{"resource":"message","operation":"sendMessage","chatId":"1","text":"hi"}`, true},
	"n8n-nodes-base.telegramTool":           {1.2, `{"resource":"message","operation":"sendMessage","chatId":"1","text":"hi","toolDescription":"d"}`, true},
	"n8n-nodes-base.whatsApp":               {1.1, `{"resource":"message","operation":"send","phoneNumberId":"1","recipientPhoneNumber":"+628","textBody":"hi"}`, true},
	"n8n-nodes-base.wordpress":              {1, `{"resource":"post","operation":"getAll"}`, true},
	"n8n-nodes-base.youTube":                {1, `{"resource":"video","operation":"getAll"}`, true},
}

// n8nWithoutOperation is every other mapped n8n type that is not an AI root or
// sub-node: it has one job, or picks it with a parameter of another name.
var n8nWithoutOperation = []string{
	"@devlikeapro/n8n-nodes-waha.wahaTrigger", "@n8n/n8n-nodes-base.formTrigger",
	"n8n-nodes-base.aggregate", "n8n-nodes-base.code", "n8n-nodes-base.compareDatasets", "n8n-nodes-base.cron",
	"n8n-nodes-base.crypto", "n8n-nodes-base.emailReadImap", "n8n-nodes-base.errorTrigger",
	"n8n-nodes-base.executeCommand", "n8n-nodes-base.executeWorkflow", "n8n-nodes-base.executeWorkflowTrigger", "n8n-nodes-base.facebookGraphApi",
	"n8n-nodes-base.filter", "n8n-nodes-base.formTrigger", "n8n-nodes-base.function", "n8n-nodes-base.functionItem",
	"n8n-nodes-base.gmailTrigger", "n8n-nodes-base.googleCalendarTrigger", "n8n-nodes-base.googleDriveTrigger",
	"n8n-nodes-base.googleSheetsTrigger", "n8n-nodes-base.httpRequest", "n8n-nodes-base.httpRequestTool",
	"n8n-nodes-base.if", "n8n-nodes-base.interval", "n8n-nodes-base.limit", "n8n-nodes-base.manualTrigger",
	"n8n-nodes-base.markdown", "n8n-nodes-base.merge", "n8n-nodes-base.moveBinaryData", "n8n-nodes-base.noOp", "n8n-nodes-base.rabbitmqTrigger",
	"n8n-nodes-base.renameKeys", "n8n-nodes-base.respondToWebhook", "n8n-nodes-base.rssFeedRead",
	"n8n-nodes-base.rssFeedReadTool", "n8n-nodes-base.rssFeedReadTrigger", "n8n-nodes-base.scheduleTrigger",
	"n8n-nodes-base.kafkaTrigger",
	"n8n-nodes-base.set", "n8n-nodes-base.slackTrigger", "n8n-nodes-base.sort", "n8n-nodes-base.splitInBatches",
	"n8n-nodes-base.splitOut", "n8n-nodes-base.stickyNote", "n8n-nodes-base.stopAndError", "n8n-nodes-base.summarize",
	"n8n-nodes-base.switch", "n8n-nodes-base.telegramTrigger", "n8n-nodes-base.wait", "n8n-nodes-base.webhook",
	"n8n-nodes-base.whatsAppTrigger", "n8n-nodes-base.xml", "n8n-nodes-mcp.mcpClientTool", "n8n-nodes-waha.wahaTrigger",
}

// importOperationNode imports one node with parameters laid over its own, wired
// as its type is used (after a trigger, or on an agent), and returns the
// blocking issues that attaching a credential does not clear and what
// activation says with every credential attached.
func importOperationNode(t *testing.T, catalogue *node.Registry, nodeType string, base operationNode, overlay map[string]any) (workflow.Node, []n8n.ImportIssue, error) {
	t.Helper()
	parameters := map[string]any{}
	if err := json.Unmarshal([]byte(base.parameters), &parameters); err != nil {
		t.Fatalf("%s: %v", nodeType, err)
	}
	for key, value := range overlay {
		parameters[key] = value
	}
	encoded, err := json.Marshal(parameters)
	if err != nil {
		t.Fatal(err)
	}
	name, fixture := "Legacy", legacyNodeFixture(nodeType, base.version, string(encoded))
	if strings.HasSuffix(nodeType, "Tool") {
		name = "Tool"
		fixture = agentWithTool(fmt.Sprintf(`{"id":"d","name":"Tool","type":%q,"typeVersion":%v,"position":[0,0],"parameters":%s}`,
			nodeType, base.version, encoded))
	}
	// Through a tenant's view of the catalogue, as a server imports.
	result, err := n8n.Import([]byte(fixture), catalogue.ForTenant("tenant-import"))
	if err != nil {
		t.Fatalf("Import() error = %v", err)
	}
	var blocking []n8n.ImportIssue
	for _, issue := range blockingFor(result, name) {
		if issue.Field != "credentials" {
			blocking = append(blocking, issue)
		}
	}
	document := result.Document
	document.ID = "wf_imported"
	for index, imported := range document.Nodes {
		if definition, found := catalogue.Resolve(imported.Type, imported.TypeVersion); found {
			attached := map[string]string{}
			for _, requirement := range definition.Credentials {
				attached[requirement.Type] = "cred-local"
			}
			document.Nodes[index].Credentials = attached
		}
	}
	_, compileErr := workflow.Compile(document, catalogue)
	return nodeByName(document, name), blocking, compileErr
}

// A node whose operation KilasFlow does not have must say so in the import
// report and must not activate. The one this is about first is a send and wait
// imported as a plain send: with a body left over in the node, as here, that
// was mailed in place of the question and the run carried on.
func TestAnUnknownOperationNeverImportsAsAnotherOne(t *testing.T) {
	t.Parallel()

	catalogue := registry(t)
	for nodeType, base := range n8nWithOperation {
		t.Run(nodeType, func(t *testing.T) {
			t.Parallel()
			// The control: with the operation it was given, the node activates.
			if _, _, err := importOperationNode(t, catalogue, nodeType, base, nil); err != nil {
				t.Fatalf("the node does not activate as it is, so this proves nothing: %v", err)
			}
			unknown := []map[string]any{{"operation": "somethingNew"}}
			if imported, _, _ := importOperationNode(t, catalogue, nodeType, base, nil); !offers(catalogue, imported, "operation", "sendAndWait") {
				unknown = append(unknown, map[string]any{"operation": "sendAndWait"})
			}
			if base.resource {
				unknown = append(unknown, map[string]any{"resource": "somethingNew"})
			}
			for _, overlay := range unknown {
				imported, blocking, err := importOperationNode(t, catalogue, nodeType, base, overlay)
				if len(blocking) == 0 {
					t.Errorf("%v imported as %s with nothing blocking in the report", overlay, imported.Type)
				}
				if err == nil {
					t.Errorf("%v activates as %s with %v", overlay, imported.Type, imported.Parameters)
				}
			}
		})
	}
}

// A node its author switched off never runs, so nothing about it keeps the
// workflow from activating: not an operation KilasFlow does not have, not a
// setting it refuses, not a type it does not know. It stays switched off, says
// in the report what it is, and goes back to n8n as it came.
func TestASwitchedOffPlaceholderLetsTheWorkflowActivate(t *testing.T) {
	t.Parallel()

	catalogue := registry(t)
	for nodeType, test := range map[string]struct {
		version    float64
		parameters string
	}{
		// An operation the node does not have.
		"n8n-nodes-base.redis":       {1, `{"operation":"zadd","key":"k"}`},
		"n8n-nodes-base.googleDrive": {3, `{"resource":"file","operation":"star"}`},
		"n8n-nodes-base.html":        {1.2, `{"operation":"somethingNew"}`},
		"n8n-nodes-base.dataTable":   {1, `{"resource":"row","operation":"exportCsv"}`},
		// A node its own mapping refuses, and a type with no mapping.
		"n8n-nodes-base.discord":   {1, `{"text":"hi"}`},
		"n8n-nodes-base.pagerDuty": {1, `{"operation":"create"}`},
	} {
		t.Run(nodeType, func(t *testing.T) {
			t.Parallel()
			enabled := legacyNodeFixture(nodeType, test.version, test.parameters)
			disabled := strings.Replace(enabled, `"name":"Legacy"`, `"name":"Legacy","disabled":true`, 1)

			result := importFixture(t, enabled)
			if len(blockingFor(result, "Legacy")) == 0 || nodeByName(result.Document, "Legacy").Disabled {
				t.Fatalf("switched on, it imports with nothing blocking, so this proves nothing: %#v", result.Unsupported)
			}

			result = importFixture(t, disabled)
			imported := nodeByName(result.Document, "Legacy")
			if imported.Type != n8n.UnsupportedNodeType || !imported.Disabled {
				t.Errorf("imported as %s, switched off = %v, want the placeholder, switched off", imported.Type, imported.Disabled)
			}
			if blocking := blockingFor(result, "Legacy"); len(blocking) != 0 {
				t.Errorf("reported as blocking: %#v", blocking)
			}
			reported := false
			for _, issue := range result.Unsupported {
				reported = reported || issue.NodeName == "Legacy" && issue.Severity == n8n.SeverityLossy && issue.Type == nodeType
			}
			if !reported {
				t.Errorf("the report does not name the node: %#v", result.Unsupported)
			}
			document := result.Document
			document.ID = "wf_imported"
			if _, err := workflow.Compile(document, catalogue); err != nil {
				t.Errorf("the workflow does not activate: %v", err)
			}

			exported, err := n8n.Export(result.Document, catalogue)
			if err != nil {
				t.Fatalf("Export() error = %v", err)
			}
			for _, node := range exported.Document.Nodes {
				if node.Name == "Legacy" && (node.Type != nodeType || !node.Disabled) {
					t.Errorf("exported as %s, switched off = %v", node.Type, node.Disabled)
				}
			}
		})
	}
}

func offers(catalogue *node.Registry, imported workflow.Node, key, value string) bool {
	definition, _ := catalogue.Resolve(imported.Type, imported.TypeVersion)
	for _, parameter := range definition.Parameters {
		for _, option := range parameter.Options {
			if parameter.Key == key && option.Value == value {
				return true
			}
		}
	}
	return false
}

// Every mapped type is in one of the two lists above, so a node mapped later
// is asked the same question.
func TestEveryMappedNodeIsAskedAboutAnUnknownOperation(t *testing.T) {
	t.Parallel()

	without := map[string]bool{}
	for _, nodeType := range n8nWithoutOperation {
		without[nodeType] = true
	}
	for _, pair := range n8n.SupportedMappings() {
		nodeType, _, _ := strings.Cut(pair, " ↔ ")
		_, with := n8nWithOperation[nodeType]
		// The AI roots and sub-nodes have no operation, but for the three
		// listed; a HitlTool asks a person whatever its operation says.
		if with || without[nodeType] || strings.HasPrefix(nodeType, "@n8n/n8n-nodes-langchain.") || strings.HasSuffix(nodeType, "HitlTool") {
			continue
		}
		t.Errorf("%s is mapped but in neither n8nWithOperation nor n8nWithoutOperation", nodeType)
	}
}

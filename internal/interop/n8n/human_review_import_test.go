package n8n_test

// n8n asks a person before an agent's tool runs with a node per channel (its
// type ends in HitlTool). Here they are one node, Human Review.

import (
	"strconv"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

func reviewFixture(nodeType, version, parameters string) string {
	return `{"name":"Reviewed","nodes":[
	  {"id":"t","name":"Manual","type":"n8n-nodes-base.manualTrigger","typeVersion":1,"position":[0,0],"parameters":{}},
	  {"id":"a","name":"Agent","type":"@n8n/n8n-nodes-langchain.agent","typeVersion":3.1,"position":[200,0],"parameters":{"promptType":"define","text":"Refund it","options":{}}},
	  {"id":"m","name":"Model","type":"@n8n/n8n-nodes-langchain.lmChatOpenAi","typeVersion":1.2,"position":[100,200],"parameters":{"model":{"__rl":true,"mode":"list","value":"gpt-main"},"options":{}}},
	  {"id":"r","name":"Ask first","type":"` + nodeType + `","typeVersion":` + version + `,"position":[300,200],"parameters":` + parameters + `,"credentials":{"someApi":{"id":"1","name":"Mine"}}},
	  {"id":"c","name":"Calculator","type":"@n8n/n8n-nodes-langchain.toolCalculator","typeVersion":1,"position":[300,400],"parameters":{}}
	],"connections":{
	  "Manual":{"main":[[{"node":"Agent","type":"main","index":0}]]},
	  "Model":{"ai_languageModel":[[{"node":"Agent","type":"ai_languageModel","index":0}]]},
	  "Ask first":{"ai_tool":[[{"node":"Agent","type":"ai_tool","index":0}]]},
	  "Calculator":{"ai_tool":[[{"node":"Ask first","type":"ai_tool","index":0}]]}
	}}`
}

func reviewNodeOf(t *testing.T, document workflow.Document) workflow.Node {
	t.Helper()
	for _, node := range document.Nodes {
		if node.Name == "Ask first" {
			return node
		}
	}
	t.Fatal("the review node is gone")
	return workflow.Node{}
}

func reviewIssue(result n8n.ImportResult, field string) (n8n.ImportIssue, bool) {
	for _, issue := range result.Unsupported {
		if issue.NodeName == "Ask first" && issue.Field == field {
			return issue, true
		}
	}
	return n8n.ImportIssue{}, false
}

func TestAnN8NReviewNodeImportsAndExports(t *testing.T) {
	t.Parallel()

	const limit = `"options":{"limitWaitTime":{"values":{"limitType":"afterTimeInterval","resumeAmount":90,"resumeUnit":"minutes"}}}`
	for name, test := range map[string]struct {
		nodeType, version, parameters string
		want                          map[string]any
		exports                       map[string]any
	}{
		"telegram": {
			"n8n-nodes-base.telegramHitlTool", "1.3",
			`{"resource":"message","operation":"sendAndWait","chatId":"-100200","message":"=Run {{ $tool.name }}?","responseType":"approval","approvalOptions":{"values":{"approvalType":"double","approveLabel":"Yes","disapproveLabel":"No"}},` + limit + `}`,
			map[string]any{"channel": "telegram", "chatId": "-100200", "approveLabel": "Yes", "rejectLabel": "No", "waitHours": 1.5},
			map[string]any{"operation": "sendAndWait", "resource": "message", "chatId": "-100200", "message": "=Run {{ $tool.name }}?"},
		},
		"gmail": {
			"n8n-nodes-base.gmailHitlTool", "2.2",
			`{"resource":"message","operation":"sendAndWait","sendTo":"owner@example.com","subject":"Please look","message":"Run it?",` + limit + `}`,
			map[string]any{"channel": "gmail", "to": "owner@example.com", "subject": "Please look", "message": "Run it?", "waitHours": 1.5},
			map[string]any{"sendTo": "owner@example.com", "subject": "Please look", "message": "Run it?"},
		},
		"chat": {
			"@n8n/n8n-nodes-langchain.chatHitlTool", "1.2",
			`{"operation":"sendAndWait","message":"Run it?",` + limit + `}`,
			map[string]any{"channel": "chat", "message": "Run it?", "waitHours": 1.5},
			map[string]any{"operation": "sendAndWait", "message": "Run it?"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			result := importFixture(t, reviewFixture(test.nodeType, test.version, test.parameters))
			review := reviewNodeOf(t, result.Document)
			if review.Type != nodes.HumanReviewNodeType {
				t.Fatalf("imported as %q", review.Type)
			}
			for key, want := range test.want {
				if review.Parameters[key] != want {
					t.Errorf("%s = %v, want %v", key, review.Parameters[key], want)
				}
			}
			ports := map[string]string{}
			for _, connection := range result.Document.Connections {
				if connection.Kind == workflow.ConnectionTool {
					ports[connection.Source.NodeID] = connection.Target.NodeID + "." + connection.Target.Port
				}
			}
			if ports["c"] != "r.tools" || ports["r"] != "a.tools" {
				t.Errorf("tool connections = %v, want the calculator through the review to the agent", ports)
			}

			exported, err := n8n.Export(result.Document, nil)
			if err != nil {
				t.Fatal(err)
			}
			for _, node := range exported.Document.Nodes {
				if node.Name != "Ask first" {
					continue
				}
				if node.Type != test.nodeType {
					t.Errorf("exported as %q, want %q", node.Type, test.nodeType)
				}
				if text := strconv.FormatFloat(node.TypeVersion, 'g', -1, 64); text != test.version {
					t.Errorf("exported at %s, want %s", text, test.version)
				}
				for key, want := range test.exports {
					if node.Parameters[key] != want {
						t.Errorf("exported %s = %v, want %v", key, node.Parameters[key], want)
					}
				}
				options, _ := node.Parameters["options"].(map[string]any)
				wait, _ := options["limitWaitTime"].(map[string]any)
				values, _ := wait["values"].(map[string]any)
				if values["resumeAmount"] != 1.5 || values["resumeUnit"] != "hours" {
					t.Errorf("exported wait = %v, want 1.5 hours", values)
				}
			}
		})
	}
}

// A service Human Review does not write to still leaves the tool guarded: the
// question moves to the run's page, and the import says that nobody is told.
func TestAReviewOnAnotherServiceAsksOnThePage(t *testing.T) {
	t.Parallel()
	for _, base := range []string{"discord", "emailSend", "googleChat", "microsoftOutlook", "microsoftTeams", "slack", "whatsApp"} {
		result := importFixture(t, reviewFixture("n8n-nodes-base."+base+"HitlTool", "2", `{"message":"Run it?"}`))
		review := reviewNodeOf(t, result.Document)
		if review.Type != nodes.HumanReviewNodeType || review.Parameters["channel"] != "page" {
			t.Errorf("%s imported as %s asking on %v", base, review.Type, review.Parameters["channel"])
		}
		if issue, told := reviewIssue(result, "channel"); !told || issue.Severity != n8n.SeverityLossy || !strings.Contains(issue.Reason, "nobody is notified") {
			t.Errorf("%s: the changed channel was not reported: %+v", base, issue)
		}
		if blocking := blockingFor(result, "Ask first"); len(blocking) > 0 {
			t.Errorf("%s blocks: %v", base, blocking)
		}
		// n8n waits for ever unless told otherwise.
		if review.Parameters["waitHours"] != nodes.MaxWaitDuration.Hours() {
			t.Errorf("%s waits %v hours", base, review.Parameters["waitHours"])
		}
		if _, told := reviewIssue(result, "options.limitWaitTime"); !told {
			t.Errorf("%s: the wait that now ends was not reported", base)
		}
	}
}

// n8n's Telegram review can name who may approve. A link anyone can open is
// not that, so the node must not come out ready to run.
func TestAReviewOnlyNamedPeopleCouldApproveDoesNotOpenUp(t *testing.T) {
	t.Parallel()
	result := importFixture(t, reviewFixture("n8n-nodes-base.telegramHitlTool", "1.3",
		`{"chatId":"-100200","message":"Run it?","chatApproval":true,"approverIds":"11,22"}`))
	if issue, told := reviewIssue(result, "approverIds"); !told || issue.Severity != n8n.SeverityBlocking {
		t.Fatalf("issue = %+v, want a blocking one", issue)
	}
	review := reviewNodeOf(t, result.Document)
	if _, present := review.Parameters["chatId"]; present {
		t.Error("the chat was carried, so the node validates and anybody in the chat could approve")
	}

	open := importFixture(t, reviewFixture("n8n-nodes-base.telegramHitlTool", "1.3",
		`{"chatId":"-100200","message":"Run it?","chatApproval":true}`))
	if issue, told := reviewIssue(open, "chatApproval"); !told || issue.Severity != n8n.SeverityLossy {
		t.Errorf("issue = %+v, want the changed buttons reported", issue)
	}
	if reviewNodeOf(t, open.Document).Parameters["chatId"] != "-100200" {
		t.Error("the chat was dropped although anyone in it could approve in n8n too")
	}
}

func TestAReviewLimitN8NWroteAnotherWay(t *testing.T) {
	t.Parallel()
	for limit, want := range map[string]float64{
		`{"values":{"limitType":"afterTimeInterval","resumeAmount":2,"resumeUnit":"days"}}`: 48,
		`{"values":{}}`: 1,
		`{"values":{"limitType":"afterTimeInterval","resumeAmount":30,"resumeUnit":"days"}}`:         168,
		`{"values":{"limitType":"atSpecifiedTime","maxDateAndTime":"2030-01-01T00:00:00"}}`:          168,
		`{"values":{"limitType":"afterTimeInterval","resumeAmount":"={{ 3 }}","resumeUnit":"days"}}`: 168,
	} {
		result := importFixture(t, reviewFixture("n8n-nodes-base.gmailHitlTool", "2.1", `{"sendTo":"a@example.com","options":{"limitWaitTime":`+limit+`}}`))
		if got := reviewNodeOf(t, result.Document).Parameters["waitHours"]; got != want {
			t.Errorf("%s waits %v hours, want %v", limit, got, want)
		}
		if _, told := reviewIssue(result, "options.limitWaitTime"); told != (want == 168) {
			t.Errorf("%s: reported = %v", limit, told)
		}
	}
}

// The review page and another workflow have no n8n node, and the export says
// so; a tool that is not asked about here would be there.
func TestExportingAReviewSaysWhatN8NLacks(t *testing.T) {
	t.Parallel()
	export := func(parameters map[string]any) (n8n.Node, []n8n.Lossy) {
		result, err := n8n.Export(workflow.Document{Name: "Reviewed", Nodes: []workflow.Node{{
			ID: "r", Name: "Ask first", Type: nodes.HumanReviewNodeType, TypeVersion: workflow.V(1), Parameters: parameters,
		}}}, nil)
		if err != nil {
			t.Fatal(err)
		}
		return result.Document.Nodes[0], result.Lossy
	}
	if node, lossy := export(map[string]any{"channel": "page"}); node.Type != nodes.HumanReviewNodeType || len(lossy) == 0 {
		t.Errorf("the page review exported as %q with %v", node.Type, lossy)
	}
	node, lossy := export(map[string]any{"channel": "telegram", "chatId": "1", "onlyTools": "refund"})
	if node.Type != "n8n-nodes-base.telegramHitlTool" || node.TypeVersion != 1.2 {
		t.Errorf("exported as %s %v", node.Type, node.TypeVersion)
	}
	if message, _ := node.Parameters["message"].(string); !strings.HasPrefix(message, "=") || !strings.Contains(message, "$tool.name") {
		t.Errorf("message = %q, want the default question", message)
	}
	found := false
	for _, entry := range lossy {
		found = found || entry.Field == "onlyTools"
	}
	if !found {
		t.Error("the export did not say n8n asks about every connected tool")
	}
}

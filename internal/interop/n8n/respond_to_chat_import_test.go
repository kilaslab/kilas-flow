package n8n_test

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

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

// respondWorkflowFeeding is respondWorkflow with a step after the Respond to
// Chat node, which reads its output.
func respondWorkflowFeeding(version, parameters, extra string) string {
	return feedAfterRespond(respondWorkflow(version, parameters, extra))
}

func feedAfterRespond(payload string) string {
	payload = strings.Replace(payload, `"nodes": [`,
		`"nodes": [
    {"id":"n","name":"Next","type":"n8n-nodes-base.noOp","typeVersion":1,"position":[660,0],"parameters":{}},`, 1)
	return strings.Replace(payload, `"connections": {`,
		`"connections": {
    "Respond to Chat": {"main": [[{"node":"Next","type":"main","index":0}]]},`, 1)
}

// respondIssue is the note on field whose reason says says, if any.
func respondIssue(result n8n.ImportResult, field, says string) (n8n.ImportIssue, bool) {
	for _, issue := range result.Unsupported {
		if issue.NodeName == respondName && issue.Field == field && strings.Contains(issue.Reason, says) {
			return issue, true
		}
	}
	return n8n.ImportIssue{}, false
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
// onwards in operation, send when left out. Either is written as operation,
// the key this server's editor shows, and the key the version ignored is not
// carried.
func TestRespondToChatImportAppliesEachVersionsDefaults(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name, version, parameters string
		want                      map[string]any
	}{
		{"1.0 at its default waits", "1", `{"message":"Hi"}`, map[string]any{"message": "Hi", "operation": "sendAndWait"}},
		{"1.0 that waits", "1", `{"message":"Hi","waitUserReply":true}`, map[string]any{"message": "Hi", "operation": "sendAndWait"}},
		{"1.0 that only sends", "1", `{"message":"Hi","waitUserReply":false}`, map[string]any{"message": "Hi", "operation": "send"}},
		{"1.0 ignores a stale operation", "1", `{"message":"Hi","waitUserReply":false,"operation":"sendAndWait"}`,
			map[string]any{"message": "Hi", "operation": "send"}},
		{"1.1 at its default sends", "1.1", `{"message":"Hi"}`, map[string]any{"message": "Hi", "operation": "send"}},
		{"1.2 ignores a stale waitUserReply", "1.2", `{"message":"Hi","waitUserReply":true}`, map[string]any{"message": "Hi", "operation": "send"}},
		{"1.3 waits", "1.3", `{"message":"Hi","operation":"sendAndWait"}`, map[string]any{"message": "Hi", "operation": "sendAndWait"}},
		{"memory kept", "1.2", `{"message":"Hi","options":{"memoryConnection":true}}`,
			map[string]any{"message": "Hi", "operation": "send", "options": map[string]any{"memoryConnection": true}}},
		{"a wait limit", "1.2", `{"message":"Hi","operation":"sendAndWait","options":{"limitWaitTime":{"values":{"limitType":"afterTimeInterval","resumeAmount":45,"resumeUnit":"minutes"}}}}`,
			waitsWithLimit(map[string]any{"limitType": "afterTimeInterval", "resumeAmount": 45.0, "resumeUnit": "minutes"})},
		{"a wait limit on 1.0's flag", "1", `{"message":"Hi","options":{"limitWaitTime":{"values":{"resumeAmount":7,"resumeUnit":"days"}}}}`,
			waitsWithLimit(map[string]any{"resumeAmount": 7.0, "resumeUnit": "days"})},
		{"a wait limit from expressions", "1.3", `{"message":"Hi","operation":"sendAndWait","options":{"limitWaitTime":{"values":{"limitType":"atSpecifiedTime","maxDateAndTime":"={{ $json.until }}"}}}}`,
			waitsWithLimit(map[string]any{"limitType": "atSpecifiedTime", "maxDateAndTime": map[string]any{"mode": "expression", "value": "{{ $json.until }}"}})},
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
				// A limit that is carried as it was has nothing to report.
				if issue.Severity == n8n.SeverityBlocking || issue.NodeName == respondName && strings.Contains(tc.parameters, "limitWaitTime") {
					t.Errorf("blocking issue %#v, want none", issue)
				}
			}
			if err := compileRespondImport(t, result); err != nil {
				t.Errorf("Compile() error = %v", err)
			}
		})
	}
}

// waitsWithLimit is an imported node that waits, with a limit's values.
func waitsWithLimit(values map[string]any) map[string]any {
	return map[string]any{"message": "Hi", "operation": "sendAndWait", "options": map[string]any{
		"limitWaitTime": map[string]any{"values": values}}}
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
		{"a wait limit past 7 days", "1.2", `{"message":"Hi","operation":"sendAndWait","options":{"limitWaitTime":{"values":{"resumeAmount":30,"resumeUnit":"days"}}}}`, "",
			"options.limitWaitTime", n8n.SeverityLossy, "up to 30 days for the reply; a wait here lasts 7 days at most"},
		{"a wait limit just past 7 days", "1.2", `{"message":"Hi","operation":"sendAndWait","options":{"limitWaitTime":{"values":{"resumeAmount":169}}}}`, "",
			"options.limitWaitTime", n8n.SeverityLossy, "up to 169 hours"},
		{"a wait limit at a time with no offset", "1.2", `{"message":"Hi","operation":"sendAndWait","options":{"limitWaitTime":{"values":{"limitType":"atSpecifiedTime","maxDateAndTime":"2026-12-25T09:00:00"}}}}`, "",
			"options.limitWaitTime", n8n.SeverityLossy, "read as UTC here"},
		{"a wait limit of nothing", "1.2", `{"message":"Hi","operation":"sendAndWait","options":{"limitWaitTime":{"values":{"resumeAmount":0}}}}`, "",
			"options.limitWaitTime", n8n.SeverityBlocking, "leaves no time to answer"},
		{"a wait limit at no time", "1.2", `{"message":"Hi","operation":"sendAndWait","options":{"limitWaitTime":{"values":{"limitType":"atSpecifiedTime"}}}}`, "",
			"options.limitWaitTime", n8n.SeverityBlocking, "no time set"},
		{"a wait limit with no values is none", "1.2", `{"message":"Hi","operation":"sendAndWait","options":{"limitWaitTime":{}}}`, "",
			"operation", n8n.SeverityLossy, "no time limit"},
		{"a wait limit on a node that sends", "1.2", `{"message":"Hi","options":{` + limit + `}}`, "",
			"options.limitWaitTime", n8n.SeverityDropped, "did not read it"},
		{"highlighted data", "1.3", `{"message":"Hi","options":{"autoSaveHighlightedData":false}}`, "",
			"options.autoSaveHighlightedData", n8n.SeverityDropped, "highlighted"},
		{"a wait with no limit", "1.2", `{"message":"Hi","operation":"sendAndWait"}`, "",
			"operation", n8n.SeverityLossy, "no time limit"},
		{"1.0's default wait with no limit", "1", `{"message":"Hi"}`, "",
			"operation", n8n.SeverityLossy, "no time limit"},
		{"highlighted data left null", "1.2", `{"message":"Hi","options":{"autoSaveHighlightedData":null,` + limit + `}}`, "",
			"options.limitWaitTime", n8n.SeverityDropped, "did not read it"},
		{"no message", "1.2", `{}`, "",
			"message", n8n.SeverityBlocking, "no message"},
		{"an empty message", "1.3", `{"message":""}`, "",
			"message", n8n.SeverityBlocking, "no message"},
		{"options as one expression", "1.2", `{"message":"Hi","options":"={{ $json.options }}"}`, "",
			"options", n8n.SeverityBlocking, "one expression"},
		{"options that are no collection", "1.2", `{"message":"Hi","options":5}`, "",
			"options", n8n.SeverityBlocking, "not a collection"},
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
			issue, reported := respondIssue(result, tc.field, tc.says)
			if !reported || issue.Severity != tc.severity {
				t.Errorf("%s issue = %#v, want %s saying %q (issues: %#v)", tc.field, issue, tc.severity, tc.says, respondIssues(result))
			}
			if tc.name == "highlighted data left null" {
				if _, said := respondIssues(result)["options.autoSaveHighlightedData"]; said {
					t.Errorf("a null autoSaveHighlightedData was reported")
				}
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

	// Of a 1.2 node that waits for a free-text reply with no limit, only the
	// 24 hours its wait ends after are said: nothing of its reply type, of a
	// highlighted-data setting it does not have, or of an option it lacks.
	result := importFixture(t, respondWorkflow("1.2", `{"message":"Hi","operation":"sendAndWait","responseType":"freeText"}`, ""))
	issues := respondIssues(result)
	if issue := issues["operation"]; len(issues) != 1 || issue.Severity != n8n.SeverityLossy || !strings.Contains(issue.Reason, "24 hours") {
		t.Errorf("issues = %#v, want only the lossy note that the wait ends after 24 hours", issues)
	}
	if _, carried := respondNode(t, result).Parameters["responseType"]; carried {
		t.Errorf("a free-text responseType was carried; the node waits for free text without it")
	}
}

// A limit at a written time is judged on the day of the import: what the node
// refuses at every run, what it refuses until the date comes within reach, and
// what it cannot read at all are each said as they are, and the date stays.
func TestRespondToChatImportReportsALimitAtATimeItCannotKeep(t *testing.T) {
	t.Parallel()
	now := n8n.ImportNowForTest
	at := func(moment time.Time) string { return `"` + moment.Format(time.RFC3339) + `"` }
	lossy, blocking := n8n.SeverityLossy, n8n.SeverityBlocking
	type said struct {
		severity n8n.IssueSeverity
		says     string
	}
	for name, tc := range map[string]struct {
		date    string
		want    []said
		refused bool
	}{
		"within reach":              {date: at(now.Add(time.Hour))},
		"with an offset":            {date: `"2026-12-23T09:00:00+07:00"`},
		"7 days away":               {date: at(now.Add(7 * 24 * time.Hour))},
		"an offset with no seconds": {date: `"2026-12-23T09:00+07:00"`, want: []said{{blocking, "cannot be read as a date"}}, refused: true},
		"now":                       {date: at(now), want: []said{{blocking, "already passed"}}},
		"past":                      {date: `"2020-01-01T00:00:00Z"`, want: []said{{blocking, "every run fails at this node before it asks"}}},
		"past in UTC only":          {date: `"2026-12-22T15:30:00+07:00"`, want: []said{{blocking, "already passed"}}},
		"past, with no offset":      {date: `"2020-01-01T00:00:00"`, want: []said{{lossy, "read as UTC here"}, {blocking, "already passed"}}},
		"just past 7 days":          {date: at(now.Add(7*24*time.Hour + time.Second)), want: []said{{lossy, "more than 7 days away"}}},
		"far off":                   {date: `"2027-03-08T09:00:00Z"`, want: []said{{lossy, "before 2027-03-01 09:00 UTC fails before it asks"}}},
		"no date":                   {date: `"soon"`, want: []said{{blocking, `"soon", which cannot be read as a date`}}, refused: true},
		"no kind of date":           {date: `true`, want: []said{{blocking, "cannot be read as a date"}}, refused: true},
	} {
		result := importFixture(t, respondWorkflow("1.2",
			`{"message":"Hi","operation":"sendAndWait","options":{"limitWaitTime":{"values":{"limitType":"atSpecifiedTime","maxDateAndTime":`+tc.date+`}}}}`, ""))
		var got []said
		for _, issue := range result.Unsupported {
			if issue.NodeName == respondName {
				got = append(got, said{issue.Severity, issue.Reason})
			}
		}
		matches := len(got) == len(tc.want)
		for index := 0; matches && index < len(got); index++ {
			matches = got[index].severity == tc.want[index].severity && strings.Contains(got[index].says, tc.want[index].says)
		}
		if !matches {
			t.Errorf("%s: issues = %v, want %v", name, got, tc.want)
		}
		options, _ := respondNode(t, result).Parameters["options"].(map[string]any)
		if carried := jsonOf(options); !strings.Contains(carried, `"maxDateAndTime":`+tc.date) {
			t.Errorf("%s: options = %s, want the date as written", name, carried)
		}
		if err := compileRespondImport(t, result); (err != nil) != tc.refused {
			t.Errorf("%s: Compile() error = %v, want refused %v", name, err, tc.refused)
		}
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

	// Options, or the memory option, as one expression leave unknown whether
	// n8n's node had a Memory input: the edge stays, on an optional input,
	// and the node is refused until the option is set.
	for _, parameters := range []string{
		`{"message":"Hi","options":"={{ $json.options }}"}`,
		`{"message":"Hi","options":{"memoryConnection":"={{ $json.remember }}"}}`,
	} {
		unknown := importFixture(t, respondWorkflow("1.2", parameters, memoryIntoRespond))
		if got := respondMemoryEdges(unknown.Document); got != 1 {
			t.Errorf("%s: memory edges into Respond to Chat = %d, want 1", parameters, got)
		}
		if issue, dropped := respondIssues(unknown)["connections"]; dropped {
			t.Errorf("%s: connections issue = %#v, want the edge kept", parameters, issue)
		}
		blocking := false
		for _, issue := range unknown.Unsupported {
			if issue.NodeName == respondName && issue.Severity == n8n.SeverityBlocking && strings.HasPrefix(issue.Field, "options") {
				blocking = true
			}
		}
		if !blocking {
			t.Errorf("%s: issues = %#v, want the options reported as blocking", parameters, respondIssues(unknown))
		}
		if err := compileRespondImport(t, unknown); err == nil {
			t.Errorf("%s: Compile() succeeded, want the expression refused", parameters)
		}
	}

	// A memory option that is neither true, false nor an expression keeps no
	// input, so the edge is held back, and not said to be off.
	text := importFixture(t, respondWorkflow("1.2", `{"message":"Hi","options":{"memoryConnection":"yes"}}`, memoryIntoRespond))
	if got := respondMemoryEdges(text.Document); got != 0 {
		t.Errorf("memory edges into Respond to Chat = %d, want 0", got)
	}
	if issue, said := respondIssue(text, "connections", "add the message to memory"); said {
		t.Errorf("connections issue = %#v, want no claim that the option is off", issue)
	}
	if issue, said := respondIssue(text, "options.memoryConnection", "held back"); !said || issue.Severity != n8n.SeverityBlocking {
		t.Errorf("memoryConnection issue = %#v, want blocking and saying the memory was held back", issue)
	}
	for _, parameters := range []string{
		`{"message":"Hi","options":"={{ $json.options }}"}`,
		`{"message":"Hi","options":{"memoryConnection":"={{ $json.remember }}"}}`,
	} {
		unknown := importFixture(t, respondWorkflow("1.2", parameters, memoryIntoRespond))
		said := false
		for _, issue := range unknown.Unsupported {
			if issue.NodeName == respondName && strings.Contains(issue.Reason, "was kept") {
				said = true
			}
		}
		if !said {
			t.Errorf("%s: issues = %#v, want the kept memory named", parameters, respondIssues(unknown))
		}
	}
}

// The reply under data at 1.1 and the message passed on at 1.3 are said only
// where a step reads the node's output, and name the workflow's own chat
// trigger.
func TestRespondToChatImportReportsOutputOnlyWhereAStepReadsIt(t *testing.T) {
	t.Parallel()

	cases := []struct{ name, version, parameters, says string }{
		{"1.1's reply under data", "1.1", `{"message":"Hi","operation":"sendAndWait"}`, "$json.data.chatInput"},
		{"1.3 passes on the message", "1.3", `{"message":"Hi"}`, "passes its items on"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			fed := importFixture(t, respondWorkflowFeeding(tc.version, tc.parameters, ""))
			if issue, said := respondIssue(fed, "operation", tc.says); !said || issue.Severity != n8n.SeverityLossy {
				t.Errorf("issue = %#v, want lossy saying %q (issues: %#v)", issue, tc.says, respondIssues(fed))
			}
			if err := compileRespondImport(t, fed); err != nil {
				t.Errorf("Compile() error = %v", err)
			}
			last := importFixture(t, respondWorkflow(tc.version, tc.parameters, ""))
			if issue, said := respondIssue(last, "operation", tc.says); said {
				t.Errorf("issue = %#v, want none: no step reads the node's output", issue)
			}
		})
	}

	renamed := strings.ReplaceAll(respondWorkflowFeeding("1.3", `{"message":"Hi"}`, ""), chatName, "Support chat")
	issue, said := respondIssue(importFixture(t, renamed), "operation", "passes its items on")
	if !said || !strings.Contains(issue.Reason, "$('Support chat').item.json.chatInput") || strings.Contains(issue.Reason, chatName) {
		t.Errorf("issue = %#v, want the workflow's own chat trigger named", issue)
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
		// 1.0 goes back at 1.2, whose output for a free-text reply, and for a
		// node that only sends, is 1.0's.
		{"1.0 waits by default", "1", `{"message":"Hi"}`, "", 1.2,
			map[string]any{"message": "Hi", "operation": "sendAndWait", "options": map[string]any{}}},
		{"1.0 sends", "1", `{"message":"Hi","waitUserReply":false}`, "", 1.2,
			map[string]any{"message": "Hi", "operation": "send", "options": map[string]any{}}},
		{"1.1 waits", "1.1", `{"message":"Hi","operation":"sendAndWait"}`, "", 1.1,
			map[string]any{"message": "Hi", "operation": "sendAndWait", "options": map[string]any{}}},
		{"1.2 with memory", "1.2", `{"message":"Hi","options":{"memoryConnection":true}}`, memoryIntoRespond, 1.2,
			map[string]any{"message": "Hi", "operation": "send", "options": map[string]any{"memoryConnection": true}}},
		{"1.3 expression", "1.3", `{"message":"={{ $json.output }}","operation":"sendAndWait"}`, "", 1.3,
			map[string]any{"message": "={{ $json.output }}", "operation": "sendAndWait", "options": map[string]any{}}},
		{"a wait limit", "1.3", `{"message":"Hi","operation":"sendAndWait","options":{"limitWaitTime":{"values":{"limitType":"atSpecifiedTime","maxDateAndTime":"={{ $json.until }}"}}}}`, "", 1.3,
			map[string]any{"message": "Hi", "operation": "sendAndWait", "options": map[string]any{"limitWaitTime": map[string]any{
				"values": map[string]any{"limitType": "atSpecifiedTime", "maxDateAndTime": "={{ $json.until }}"}}}}},
		{"options as one expression", "1.2", `{"message":"Hi","options":"={{ $json.options }}"}`, memoryIntoRespond, 1.2,
			map[string]any{"message": "Hi", "operation": "send", "options": "={{ $json.options }}"}},
		{"memory option as one expression", "1.2", `{"message":"Hi","options":{"memoryConnection":"={{ $json.remember }}"}}`, memoryIntoRespond, 1.2,
			map[string]any{"message": "Hi", "operation": "send", "options": map[string]any{"memoryConnection": "={{ $json.remember }}"}}},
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
// waits in n8n exactly when it waits here, and a wait with no limit is
// said to have lost its 24-hour end.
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
		{"waits with a limit", waitsWithLimit(map[string]any{"resumeAmount": 45.0, "resumeUnit": "minutes"}), 1.2,
			map[string]any{"message": "Hi", "operation": "sendAndWait", "options": map[string]any{
				"limitWaitTime": map[string]any{"values": map[string]any{"resumeAmount": 45.0, "resumeUnit": "minutes"}}}}, false},
		{"waits with a limit that sets none", map[string]any{"message": "Hi", "operation": "sendAndWait", "options": map[string]any{"limitWaitTime": map[string]any{}}}, 1.2,
			map[string]any{"message": "Hi", "operation": "sendAndWait", "options": map[string]any{"limitWaitTime": map[string]any{}}}, true},
		{"sends with a leftover limit", map[string]any{"message": "Hi", "operation": "send", "options": map[string]any{"limitWaitTime": map[string]any{"values": map[string]any{}}}}, 1.2,
			map[string]any{"message": "Hi", "operation": "send", "options": map[string]any{}}, false},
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

// A node kept at 1.1 or 1.3 whose operation was changed here goes back at
// that version, and the export says where its output then differs.
func TestRespondToChatExportReportsAChangedOperationsOutput(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name, version, parameters, operation, says string
	}{
		{"1.1 made to wait", "1.1", `{"message":"Hi"}`, "sendAndWait", "$json.data.chatInput"},
		{"1.3 made to send", "1.3", `{"message":"Hi","operation":"sendAndWait"}`, "send", "passes on the chat's message"},
		{"1.2 made to wait", "1.2", `{"message":"Hi"}`, "sendAndWait", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			document := importFixture(t, respondWorkflow(tc.version, tc.parameters, "")).Document
			document.ID = "wf_respond"
			for index := range document.Nodes {
				if document.Nodes[index].Name == respondName {
					document.Nodes[index].Parameters["operation"] = tc.operation
				}
			}
			result, err := n8n.Export(document, registry(t))
			if err != nil {
				t.Fatalf("Export() error = %v", err)
			}
			said := false
			for _, issue := range result.Lossy {
				if issue.NodeName == respondName && tc.says != "" && strings.Contains(issue.Reason, tc.says) {
					said = true
				}
				if issue.NodeName == respondName && tc.says == "" && strings.Contains(issue.Reason, "version it came from") {
					t.Errorf("lossy %#v, want no note on 1.2's output", issue)
				}
			}
			if tc.says != "" && !said {
				t.Errorf("lossy = %#v, want a note saying %q", result.Lossy, tc.says)
			}
		})
	}
}

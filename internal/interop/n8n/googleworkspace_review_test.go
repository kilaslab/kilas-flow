package n8n_test

// Review fixes for the Google Calendar and Docs mappings (FEAT-2m24nh): the
// parameter names and defaults real n8n templates carry.

import (
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

func TestAnN8nRecurringEventTemplateImportsOnTheNativeNode(t *testing.T) {
	t.Parallel()

	// n8n's own keys: repeatFrecuency (its spelling) and showMeAs.
	for _, parameters := range []string{
		`{"operation":"create","calendar":"primary","start":"={{ $json.start }}","end":"={{ $json.end }}","additionalFields":{"repeatFrecuency":"weekly","repeatHowManyTimes":4,"showMeAs":"transparent"}}`,
		`{"operation":"update","calendar":"primary","eventId":"e1","updateFields":{"repeatFrecuency":"Daily","showMeAs":"opaque"}}`,
	} {
		imported, result := importNode(t, "n8n-nodes-base.googleCalendar", 1.3, parameters)
		if imported.Type != nodes.GoogleCalendarNodeType {
			t.Errorf("%s imported as %q; issues = %#v", parameters, imported.Type, result.Unsupported)
		}
	}
}

func TestAnN8n13GetManyKeepsN8nsDefaultWindowAndExpansion(t *testing.T) {
	t.Parallel()

	imported, result := importNode(t, "n8n-nodes-base.googleCalendar", 1.3, `{"operation":"getAll","calendar":"primary","options":{"query":"standup"}}`)
	if imported.Type != nodes.GoogleCalendarNodeType {
		t.Fatalf("imported as %q; issues = %#v", imported.Type, result.Unsupported)
	}
	options, _ := imported.Parameters["options"].(map[string]any)
	if imported.Parameters["timeMin"] != "={{ $now }}" || imported.Parameters["timeMax"] != "={{ $now.plus({ week: 1 }) }}" ||
		options["recurringEventHandling"] != "expand" || options["query"] != "standup" {
		t.Errorf("parameters = %#v, want n8n 1.3's defaults written down", imported.Parameters)
	}

	// What the author set stays.
	imported, _ = importNode(t, "n8n-nodes-base.googleCalendar", 1.4,
		`{"operation":"getAll","calendar":"primary","timeMin":"2026-01-01T00:00:00","timeMax":"","options":{"recurringEventHandling":"first"}}`)
	options, _ = imported.Parameters["options"].(map[string]any)
	if imported.Parameters["timeMin"] != "2026-01-01T00:00:00" || imported.Parameters["timeMax"] != "" || options["recurringEventHandling"] != "first" {
		t.Errorf("parameters = %#v, want the author's values", imported.Parameters)
	}
	exported := exportedLegacyNode(t, n8n.ImportResult{Document: workflow.Document{Nodes: []workflow.Node{imported}}})
	if exported.TypeVersion != 1.4 {
		t.Errorf("a 1.4 node went back out at %v", exported.TypeVersion)
	}

	// Before 1.3 After and Before lived in Options with no default, and no
	// series was expanded unless asked.
	imported, _ = importNode(t, "n8n-nodes-base.googleCalendar", 1.2, `{"operation":"getAll","calendar":"primary"}`)
	if _, present := imported.Parameters["timeMin"]; present {
		t.Errorf("a 1.2 node gained %#v", imported.Parameters)
	}
	if options, _ := imported.Parameters["options"].(map[string]any); options["recurringEventHandling"] != nil {
		t.Errorf("a 1.2 node gained %#v", imported.Parameters)
	}
}

func TestANativeGetManyExportsWithoutN8nsDefaultWindow(t *testing.T) {
	t.Parallel()

	export := func(parameters map[string]any) (n8n.Node, n8n.ExportResult) {
		document := workflow.Document{Nodes: []workflow.Node{{
			ID: "b", Name: "Legacy", Type: nodes.GoogleCalendarNodeType, TypeVersion: workflow.V(1), Parameters: parameters,
		}}}
		result, err := n8n.Export(document, registry(t))
		if err != nil {
			t.Fatalf("Export() error = %v", err)
		}
		return result.Document.Nodes[0], result
	}
	exported, result := export(map[string]any{"resource": "event", "operation": "getAll", "calendar": "primary"})
	options, _ := exported.Parameters["options"].(map[string]any)
	if exported.Parameters["timeMin"] != "" || exported.Parameters["timeMax"] != "" || options["recurringEventHandling"] != "first" {
		t.Errorf("exported = %#v, want an unbounded, unexpanded list said explicitly", exported.Parameters)
	}
	lossy := false
	for _, issue := range result.Lossy {
		lossy = lossy || (issue.Field == "options.recurringEventHandling" && issue.Severity == n8n.SeverityLossy)
	}
	if !lossy {
		t.Errorf("issues = %#v, want First occurrence's difference said", result.Lossy)
	}

	exported, _ = export(map[string]any{"operation": "getAll", "calendar": "primary", "timeMin": "2026-01-01", "options": map[string]any{"singleEvents": true}})
	options, _ = exported.Parameters["options"].(map[string]any)
	if exported.Parameters["timeMin"] != "2026-01-01" || options["recurringEventHandling"] != "expand" {
		t.Errorf("exported = %#v", exported.Parameters)
	}
	// Other operations are left as they are.
	exported, _ = export(map[string]any{"operation": "get", "calendar": "primary", "eventId": "e"})
	if _, present := exported.Parameters["timeMin"]; present {
		t.Errorf("a Get gained %#v", exported.Parameters)
	}
}

func TestTheGoogleCalendarTriggerGoesBackOutAtN8nsCurrentVersion(t *testing.T) {
	t.Parallel()

	imported, result := importNode(t, "n8n-nodes-base.googleCalendarTrigger", 1.1, `{"calendarId":"primary","triggerOn":"eventCreated"}`)
	if imported.Type != nodes.GoogleCalendarTriggerNodeType {
		t.Fatalf("imported as %q", imported.Type)
	}
	if exported := exportedLegacyNode(t, result); exported.TypeVersion != 1.1 {
		t.Errorf("exported at %v, want 1.1", exported.TypeVersion)
	}
}

func TestAGoogleDocsActionLeftAtN8nsDefaultObjectImports(t *testing.T) {
	t.Parallel()

	// n8n's export leaves Object out at its default, text.
	imported, result := importNode(t, "n8n-nodes-base.googleDocs", 2,
		`{"operation":"update","documentURL":"doc1","actionsUi":{"actionFields":[{"action":"insert","text":"={{ $json.body }}"}]}}`)
	if imported.Type != nodes.GoogleDocsNodeType {
		t.Fatalf("imported as %q; issues = %#v", imported.Type, result.Unsupported)
	}
	// An action whose default object has no such action is still refused.
	if imported, _ := importNode(t, "n8n-nodes-base.googleDocs", 2,
		`{"operation":"update","documentURL":"doc1","actionsUi":{"actionFields":[{"action":"create"}]}}`); imported.Type != n8n.UnsupportedNodeType {
		t.Errorf("create text imported as %q", imported.Type)
	}
}

func TestADocsContentRangeDeleteIsReportedOnExport(t *testing.T) {
	t.Parallel()

	document := workflow.Document{Nodes: []workflow.Node{{
		ID: "b", Name: "Docs", Type: nodes.GoogleDocsNodeType, TypeVersion: workflow.V(1),
		Parameters: map[string]any{"operation": "update", "documentURL": "doc1", "actionsUi": map[string]any{"actionFields": []any{
			map[string]any{"action": "insert", "object": "text", "text": "x"},
			map[string]any{"action": "delete", "object": "contentRange", "startIndex": 1.0, "endIndex": 3.0},
		}}},
	}}}
	result, err := n8n.Export(document, registry(t))
	if err != nil {
		t.Fatalf("Export() error = %v", err)
	}
	found := false
	for _, issue := range result.Lossy {
		found = found || (issue.Field == "actionsUi.actionFields[1]" && strings.Contains(issue.Reason, "content range"))
	}
	if !found || len(result.Lossy) != 1 {
		t.Errorf("issues = %#v, want the one content-range delete named", result.Lossy)
	}
}

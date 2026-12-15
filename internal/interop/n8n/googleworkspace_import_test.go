package n8n_test

// FEAT-2m24nh: n8n's Google Calendar, Google Calendar Trigger and Google Docs
// import onto the native nodes, a configuration they do not implement arrives
// as the placeholder naming it, and each goes back out as n8n's node.

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
	"github.com/kilaslab/kilas-flow/nodes"
)

func TestGoogleWorkspaceImportAgreesWithTheNodes(t *testing.T) {
	t.Parallel()

	for mirrored, own := range map[string]string{
		n8n.GoogleCalendarNodeType:        nodes.GoogleCalendarNodeType,
		n8n.GoogleCalendarTriggerNodeType: nodes.GoogleCalendarTriggerNodeType,
		n8n.GoogleDocsNodeType:            nodes.GoogleDocsNodeType,
		n8n.GoogleCalendarToolNodeType:    nodes.GoogleCalendarToolNodeType,
		n8n.GoogleDocsToolNodeType:        nodes.GoogleDocsToolNodeType,
	} {
		if mirrored != own {
			t.Errorf("the adapter names %q and the node pack %q", mirrored, own)
		}
	}
	imports := func(nodeType string, version float64, parameters string) bool {
		imported, _ := importNode(t, nodeType, version, parameters)
		return imported.Type != n8n.UnsupportedNodeType
	}
	for _, resource := range []string{"event", "calendar"} {
		for _, operation := range []string{"create", "get", "getAll", "update", "delete", "availability", "move"} {
			parameters := `{"resource":"` + resource + `","operation":"` + operation + `","calendar":"primary"}`
			if got, want := imports("n8n-nodes-base.googleCalendar", 1.3, parameters), nodes.GoogleCalendarSupports(resource, operation); got != want {
				t.Errorf("calendar %s: %s imports as the node = %v, and the node runs it = %v", resource, operation, got, want)
			}
		}
	}
	for _, operation := range []string{"create", "get", "update", "delete"} {
		parameters := `{"operation":"` + operation + `"}`
		if got, want := imports("n8n-nodes-base.googleDocs", 2, parameters), nodes.GoogleDocsSupports("document", operation); got != want {
			t.Errorf("docs %s imports as the node = %v, and the node runs it = %v", operation, got, want)
		}
	}
	for _, action := range []string{"insert", "replaceAll", "delete", "create"} {
		for _, object := range []string{"text", "pageBreak", "contentRange", "table", "paragraphBullets"} {
			parameters := `{"operation":"update","documentURL":"doc1","actionsUi":{"actionFields":[{"action":"` + action + `","object":"` + object + `"}]}}`
			if got, want := imports("n8n-nodes-base.googleDocs", 2, parameters), nodes.GoogleDocsSupportsAction(action, object); got != want {
				t.Errorf("docs action %s %s imports as the node = %v, and the node sends it = %v", action, object, got, want)
			}
		}
	}
}

const googleCalendarCreateParameters = `{
  "calendar": {"__rl": true, "value": "team@example.test", "mode": "list", "cachedResultName": "Team"},
  "start": "={{ $json.start }}",
  "end": "={{ $json.end }}",
  "additionalFields": {
    "summary": "={{ $json.title }}",
    "attendees": ["={{ $json.email }}"],
    "conferenceDataUi": {"conferenceDataValues": {"conferenceSolution": "hangoutsMeet"}}
  }
}`

func TestAGoogleCalendarNodeImportsWithItsCredentialAndGoesBackOutAsWritten(t *testing.T) {
	t.Parallel()

	fixture := strings.Replace(legacyNodeFixture("n8n-nodes-base.googleCalendar", 1.3, googleCalendarCreateParameters),
		`"position":[220,0],"parameters":`, `"position":[220,0],"credentials":{"googleCalendarOAuth2Api":{"id":"4","name":"Calendar account"}},"parameters":`, 1)
	result := importFixture(t, fixture)
	imported := nodeByName(result.Document, "Legacy")
	if imported.Type != nodes.GoogleCalendarNodeType {
		t.Fatalf("imported as %q, want the native node; issues = %#v", imported.Type, result.Unsupported)
	}
	if imported.Parameters["resource"] != "event" || imported.Parameters["operation"] != "create" {
		t.Errorf("parameters = %#v, want n8n's defaults written down", imported.Parameters)
	}
	// The credential arrives unbound, like every imported node's, and the
	// one blocking issue names what n8n used: the same type the node asks for.
	named := false
	for _, issue := range blockingFor(result, "Legacy") {
		if issue.Field != "credentials" || !strings.Contains(issue.Reason, nodes.GoogleCalendarCredentialType+` "Calendar account"`) {
			t.Errorf("unexpected blocking issue %#v", issue)
		}
		named = true
	}
	if !named {
		t.Errorf("issues = %#v, want the unbound credential reported", result.Unsupported)
	}

	exported := exportedLegacyNode(t, result)
	if exported.Type != "n8n-nodes-base.googleCalendar" || exported.TypeVersion != 1.3 {
		t.Fatalf("exported as %s %v", exported.Type, exported.TypeVersion)
	}
	var original map[string]any
	if err := json.Unmarshal([]byte(googleCalendarCreateParameters), &original); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"calendar", "start", "end", "additionalFields"} {
		if !reflect.DeepEqual(exported.Parameters[key], original[key]) {
			t.Errorf("exported %s = %#v, want %#v", key, exported.Parameters[key], original[key])
		}
	}
}

func TestAGoogleCalendarNodeWithAFieldItDoesNotApplyArrivesAsThePlaceholder(t *testing.T) {
	t.Parallel()

	for name, parameters := range map[string]string{
		"create field":  `{"operation":"create","additionalFields":{"summary":"x","sendNotifications":true}}`,
		"get option":    `{"operation":"get","eventId":"e","options":{"returnNextInstance":true}}`,
		"unknown event": `{"resource":"calendar","operation":"list"}`,
	} {
		imported, result := importNode(t, "n8n-nodes-base.googleCalendar", 1.2, parameters)
		if imported.Type != n8n.UnsupportedNodeType {
			t.Errorf("%s: imported as %q, want the placeholder", name, imported.Type)
			continue
		}
		named := false
		for _, issue := range result.Unsupported {
			named = named || strings.Contains(issue.Reason, "Google Calendar")
		}
		if !named {
			t.Errorf("%s: issues = %#v, want the reason to name the node", name, result.Unsupported)
		}
	}
	// Fields narrows Google's answer: it is dropped and said, not refused.
	imported, result := importNode(t, "n8n-nodes-base.googleCalendar", 1.3, `{"operation":"getAll","calendar":"primary","options":{"fields":"items(id)","query":"x"}}`)
	if imported.Type != nodes.GoogleCalendarNodeType {
		t.Fatalf("getAll with fields imported as %q", imported.Type)
	}
	dropped := false
	for _, issue := range result.Unsupported {
		dropped = dropped || (issue.Field == "options.fields" && issue.Severity == n8n.SeverityDropped)
	}
	if options, _ := imported.Parameters["options"].(map[string]any); !dropped || options["query"] != "x" || options["fields"] != nil {
		t.Errorf("options = %#v, issues = %#v", imported.Parameters["options"], result.Unsupported)
	}
}

func TestTheGoogleCalendarTriggerImportsAndGoesBackOut(t *testing.T) {
	t.Parallel()

	parameters := `{"pollTimes":{"item":[{"mode":"everyMinute"}]},"calendarId":{"__rl":true,"value":"primary","mode":"list"},"triggerOn":"eventStarted","options":{"matchTerm":"launch"}}`
	imported, result := importNode(t, "n8n-nodes-base.googleCalendarTrigger", 1, parameters)
	if imported.Type != nodes.GoogleCalendarTriggerNodeType {
		t.Fatalf("imported as %q; issues = %#v", imported.Type, result.Unsupported)
	}
	exported := exportedLegacyNode(t, result)
	if exported.Type != "n8n-nodes-base.googleCalendarTrigger" || exported.Parameters["triggerOn"] != "eventStarted" {
		t.Fatalf("exported = %#v", exported)
	}
	if imported, _ := importNode(t, "n8n-nodes-base.googleCalendarTrigger", 1, `{"triggerOn":"eventStarted","options":{"onlyBusy":true}}`); imported.Type != n8n.UnsupportedNodeType {
		t.Errorf("an unknown trigger option imported as %q", imported.Type)
	}
}

func TestAGoogleDocsNodeImportsAndGoesBackOutSignedInWithOAuth2(t *testing.T) {
	t.Parallel()

	parameters := `{"operation":"update","documentURL":"={{ $json.doc }}","actionsUi":{"actionFields":[{"action":"replaceAll","object":"text","text":"{{name}}","replaceText":"={{ $json.name }}"}]}}`
	imported, result := importNode(t, "n8n-nodes-base.googleDocs", 2, parameters)
	if imported.Type != nodes.GoogleDocsNodeType {
		t.Fatalf("imported as %q; issues = %#v", imported.Type, result.Unsupported)
	}
	if imported.Parameters["resource"] != "document" {
		t.Errorf("parameters = %#v", imported.Parameters)
	}
	exported := exportedLegacyNode(t, result)
	if exported.Type != "n8n-nodes-base.googleDocs" || exported.TypeVersion != 2 || exported.Parameters["authentication"] != "oAuth2" {
		t.Fatalf("exported = %s %v %#v", exported.Type, exported.TypeVersion, exported.Parameters)
	}
	var original map[string]any
	_ = json.Unmarshal([]byte(parameters), &original)
	if !reflect.DeepEqual(exported.Parameters["actionsUi"], original["actionsUi"]) || exported.Parameters["documentURL"] != "={{ $json.doc }}" {
		t.Errorf("exported = %#v", exported.Parameters)
	}

	for name, refused := range map[string]string{
		"service account":    `{"authentication":"serviceAccount","operation":"get","documentURL":"doc1"}`,
		"unknown write mode": `{"operation":"update","documentURL":"doc1","actionsUi":{"actionFields":[]},"updateFields":{"tabId":"t.1"}}`,
	} {
		if imported, _ := importNode(t, "n8n-nodes-base.googleDocs", 2, refused); imported.Type != n8n.UnsupportedNodeType {
			t.Errorf("%s: imported as %q, want the placeholder", name, imported.Type)
		}
	}
}

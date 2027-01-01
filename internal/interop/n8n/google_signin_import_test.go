package n8n_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

func googleSignInFixture(nodeType string, version float64, parameters, credentials string) string {
	return fmt.Sprintf(`{"name":"w","nodes":[{"id":"a","name":"Legacy","type":"n8n-nodes-base.%s","typeVersion":%v,"position":[0,0],
	  "parameters":{%s},"credentials":{%s}}],"connections":{}}`, nodeType, version, parameters, credentials)
}

const googleRobot = `"googleApi":{"id":"2","name":"Robot"}`

// A Google node that signed in with a service account comes over as one, with
// nothing in its way but the credential that no import carries, and goes back
// out as one.
func TestGoogleServiceAccountsComeOverAndGoBack(t *testing.T) {
	t.Parallel()

	explicit := `"authentication":"serviceAccount"`
	for _, test := range []struct {
		nodeType    string
		version     float64
		parameters  string
		credentials string
	}{
		{"googleDrive", 3, explicit + `,"operation":"download","fileId":"f1"`, googleRobot},
		{"googleDrive", 3, `"operation":"download","fileId":"f1"`, googleRobot},
		// Version 1 leaves a service account out of the file, its default.
		{"googleDrive", 1, `"operation":"download","fileId":"f1"`, ""},
		{"googleDriveTrigger", 1, explicit + `,"event":"fileCreated","folderToWatch":"f1"`, googleRobot},
		{"googleDocs", 2, explicit + `,"operation":"get","documentURL":"doc1"`, googleRobot},
		{"googleDocs", 1, `"operation":"get","documentURL":"doc1"`, ""},
		{"gmail", 2.1, explicit + `,"resource":"label","operation":"getAll"`, googleRobot},
		{"gmailTrigger", 1.2, explicit, googleRobot},
		{"gmailTool", 2.1, explicit + `,"resource":"label","operation":"getAll"`, googleRobot},
		{"googleDocsTool", 2, explicit + `,"operation":"get","documentURL":"doc1"`, googleRobot},
	} {
		name := fmt.Sprintf("%s %v %s", test.nodeType, test.version, test.parameters)
		result := importFixture(t, googleSignInFixture(test.nodeType, test.version, test.parameters, test.credentials))
		imported := nodeByName(result.Document, "Legacy")
		if imported.Parameters["authentication"] != "serviceAccount" {
			t.Errorf("%s: imported as %s with %v", name, imported.Type, imported.Parameters)
			continue
		}
		for _, issue := range blockingApartFromCredentials(result) {
			// The fixture is one node and nothing that starts it.
			if issue.Field != "topology" {
				t.Errorf("%s: blocking issue %+v", name, issue)
			}
		}
		for _, issue := range result.Unsupported {
			if issue.Field == "credentials" && !slices.Equal(issue.CredentialTypes, []string{"googleApi"}) {
				t.Errorf("%s: asks for %v, want the service account", name, issue.CredentialTypes)
			}
		}
		for index := range result.Document.Nodes {
			if result.Document.Nodes[index].Name == "Legacy" {
				result.Document.Nodes[index].Credentials = map[string]string{"googleApi": "cred_robot"}
			}
		}
		result.Document.ID = "wf_robot"
		if _, err := workflow.Compile(result.Document, registry(t)); err != nil && strings.Contains(err.Error(), "credential") {
			t.Errorf("%s: Compile() = %v", name, err)
		}
		if exported := exportedLegacyNode(t, result); exported.Parameters["authentication"] != "serviceAccount" {
			t.Errorf("%s: exported %v", name, exported.Parameters)
		}
	}
}

// OAuth2 stays what it was, also beside the name of a credential from before a
// switch, which is not asked for.
func TestAGoogleNodeIsAskedForTheCredentialItSignsInWith(t *testing.T) {
	t.Parallel()

	for _, test := range []struct {
		nodeType   string
		version    float64
		oauth      string
		parameters string
		want       string
	}{
		{"googleDrive", 3, "googleDriveOAuth2Api", "", "googleDriveOAuth2Api"},
		{"googleDrive", 3, "googleDriveOAuth2Api", `"authentication":"serviceAccount"`, "googleApi"},
		{"googleDrive", 1, "googleDriveOAuth2Api", "", "googleApi"},
		{"googleDrive", 1, "googleDriveOAuth2Api", `"authentication":"oAuth2"`, "googleDriveOAuth2Api"},
		{"googleDriveTrigger", 1, "googleDriveOAuth2Api", "", "googleDriveOAuth2Api"},
		{"googleDocs", 2, "googleDocsOAuth2Api", `"operation":"get"`, "googleDocsOAuth2Api"},
		{"gmail", 2.1, "gmailOAuth2", `"operation":"getAll"`, "gmailOAuth2"},
		{"gmailTrigger", 1, "gmailOAuth2", `"authentication":"serviceAccount"`, "googleApi"},
	} {
		result := importFixture(t, googleSignInFixture(test.nodeType, test.version, test.parameters,
			`"`+test.oauth+`":{"id":"1","name":"Me"},`+googleRobot))
		authentication, _ := nodeByName(result.Document, "Legacy").Parameters["authentication"].(string)
		if (authentication == "serviceAccount") != (test.want == "googleApi") {
			t.Errorf("%s %v with %s: authentication = %q", test.nodeType, test.version, test.parameters, authentication)
		}
		var asked []string
		for _, issue := range result.Unsupported {
			if issue.Field == "credentials" && issue.Severity == n8n.SeverityBlocking {
				asked = append(asked, issue.CredentialTypes...)
			}
		}
		if !slices.Equal(asked, []string{test.want}) {
			t.Errorf("%s %v with %s: asked for %v, want %s", test.nodeType, test.version, test.parameters, asked, test.want)
		}
	}
}

// n8n's Calendar and Tasks nodes know OAuth2 alone.
func TestAServiceAccountN8NDoesNotKnowIsSaidOnExport(t *testing.T) {
	t.Parallel()

	for nodeType, parameters := range map[string]map[string]any{
		"kilasflow.googleCalendar":        {"operation": "get", "calendar": "ann@example.test", "eventId": "e"},
		"kilasflow.googleCalendarTrigger": {"calendarId": "ann@example.test", "triggerOn": "eventCreated"},
		"kilasflow.googleTasks":           {"operation": "get", "task": "l", "taskId": "t"},
		"kilasflow.googleTasksTool":       {"operation": "get", "task": "l", "taskId": "t"},
	} {
		for authentication, said := range map[string]int{"serviceAccount": 1, "oAuth2": 0} {
			parameters["authentication"] = authentication
			exported, err := n8n.Export(workflow.Document{SchemaVersion: workflow.CurrentSchemaVersion, ID: "w", Name: "w", Nodes: []workflow.Node{
				{ID: "a", Name: "Legacy", Type: nodeType, TypeVersion: workflow.V(1), Parameters: parameters},
			}}, registry(t))
			if err != nil {
				t.Fatal(err)
			}
			count := 0
			for _, issue := range exported.Lossy {
				if issue.Field == "authentication" {
					count++
				}
			}
			if _, written := exportedNode(t, exported.Document, "Legacy").Parameters["authentication"]; written || count != said {
				t.Errorf("%s with %s: written = %v, said %d times, want %d: %v", nodeType, authentication, written, count, said, exported.Lossy)
			}
		}
	}
}

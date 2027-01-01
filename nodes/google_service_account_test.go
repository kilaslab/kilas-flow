package nodes_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/poller"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
	"github.com/kilaslab/kilas-flow/internal/triggerproblem"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// robotGoogle stands in for every Google API and for the token endpoint. It
// answers each call with status and body.
type robotGoogle struct {
	token  *fakeGoogleToken
	server *httptest.Server
	status int
	body   string

	mu    sync.Mutex
	calls []string
	auth  []string
}

func newRobotGoogle(t *testing.T) *robotGoogle {
	t.Helper()
	google := &robotGoogle{token: newFakeGoogleToken(t), status: http.StatusOK, body: `{"id":"x","files":[],"items":[],"messages":[]}`}
	google.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		google.mu.Lock()
		defer google.mu.Unlock()
		google.calls = append(google.calls, r.Method+" "+r.URL.Path)
		google.auth = append(google.auth, r.Header.Get("Authorization"))
		w.WriteHeader(google.status)
		_, _ = io.WriteString(w, google.body)
	}))
	t.Cleanup(google.server.Close)
	for _, restore := range []func(){
		nodes.SetGoogleServiceAccountTokenURLForTest(google.token.server.URL + "/token"),
		nodes.SetGoogleAPIRootsForTest(google.server.URL+"/drive/v3", google.server.URL+"/gmail/v1"),
		nodes.SetGoogleWorkspaceAPIRootsForTest(google.server.URL+"/calendar/v3", google.server.URL+"/docs/v1"),
		nodes.SetGoogleTasksAPIRootForTest(google.server.URL + "/tasks/v1"),
		nodes.SetGoogleSheetsAPIRootForTest(google.server.URL + "/sheets/v4"),
	} {
		t.Cleanup(restore)
	}
	return google
}

// robotStep is one way a Google node is used.
type robotStep struct {
	name, nodeType, oauth string
	parameters            map[string]any
	scope                 string
	asUser                bool
}

var robotSteps = []robotStep{
	{"drive", nodes.GoogleDriveNodeType, nodes.GoogleDriveCredentialType,
		map[string]any{"resource": "folder", "operation": "create", "name": "New"}, "https://www.googleapis.com/auth/drive", false},
	{"drive trigger", nodes.GoogleDriveTriggerNodeType, nodes.GoogleDriveCredentialType,
		map[string]any{"triggerOn": "specificFolder", "folderToWatch": "f1"}, "https://www.googleapis.com/auth/drive", false},
	{"docs", nodes.GoogleDocsNodeType, nodes.GoogleDocsCredentialType,
		map[string]any{"operation": "get", "documentURL": "doc1"}, "https://www.googleapis.com/auth/documents", false},
	{"docs in a folder", nodes.GoogleDocsNodeType, nodes.GoogleDocsCredentialType,
		map[string]any{"operation": "create", "title": "T", "folderId": "f1"}, "https://www.googleapis.com/auth/drive", false},
	{"calendar", nodes.GoogleCalendarNodeType, nodes.GoogleCalendarCredentialType,
		map[string]any{"operation": "get", "calendar": "ann@example.test", "eventId": "e1"}, "https://www.googleapis.com/auth/calendar", false},
	{"calendar trigger", nodes.GoogleCalendarTriggerNodeType, nodes.GoogleCalendarCredentialType,
		map[string]any{"calendarId": "ann@example.test", "triggerOn": "eventStarted"}, "https://www.googleapis.com/auth/calendar", false},
	{"gmail", nodes.GmailNodeType, nodes.GmailCredentialType,
		map[string]any{"resource": "label", "operation": "getAll"}, "https://www.googleapis.com/auth/gmail.modify", true},
	{"gmail deleting for good", nodes.GmailNodeType, nodes.GmailCredentialType,
		map[string]any{"operation": "delete", "messageId": "m1"}, "https://mail.google.com/", true},
	{"gmail trigger", nodes.GmailTriggerNodeType, nodes.GmailCredentialType,
		map[string]any{}, "https://www.googleapis.com/auth/gmail.modify", true},
	{"tasks", nodes.GoogleTasksNodeType, nodes.GoogleTasksCredentialType,
		map[string]any{"operation": "get", "task": "@default", "taskId": "t1"}, "https://www.googleapis.com/auth/tasks", true},
}

// run runs the step with the credentials attached, a service account acting as
// subject behind every one but an OAuth type's.
func (google *robotGoogle) run(t *testing.T, step robotStep, attached map[string]string, subject string) error {
	t.Helper()
	parameters := map[string]any{"authentication": "serviceAccount"}
	if step.nodeType == nodes.GoogleSheetsNodeType {
		delete(parameters, "authentication")
	}
	for key, value := range step.parameters {
		parameters[key] = value
	}
	policy := safehttp.DefaultPolicy()
	policy.AllowPrivateNetworks = true
	host := httptestHost(google.server.URL)
	request := engine.Request{Credentials: robotCreds{
		serviceAccountCreds{host: host, key: serviceAccountPEM(t), delegated: subject}, googleCreds{typ: step.oauth, host: host},
	}}
	var handler interface {
		Poll(context.Context, poller.Claim) ([]workflow.Item, string, error)
	}
	var executor engine.Executor
	switch step.nodeType {
	case nodes.GoogleDriveTriggerNodeType:
		handler = nodes.NewGoogleDrivePoller(policy)
	case nodes.GoogleCalendarTriggerNodeType:
		handler = nodes.NewGoogleCalendarPoller(policy)
	case nodes.GmailTriggerNodeType:
		handler = nodes.NewGmailPoller(policy)
	case nodes.GoogleDriveNodeType:
		executor = nodes.NewGoogleDriveExecutor(policy)
	case nodes.GoogleDocsNodeType:
		executor = nodes.NewGoogleDocsExecutor(policy)
	case nodes.GoogleCalendarNodeType:
		executor = nodes.NewGoogleCalendarExecutor(policy)
	case nodes.GmailNodeType:
		executor = nodes.NewGmailExecutor(policy)
	case nodes.GoogleTasksNodeType:
		executor = nodes.NewGoogleTasksExecutor(policy)
	case nodes.GoogleSheetsNodeType:
		executor = nodes.NewGoogleSheetsExecutor(policy)
	}
	if handler != nil {
		_, _, err := handler.Poll(context.Background(), poller.Claim{
			Cursor: repository.PollCursor{Cursor: `{"v":1,"cal":"ann@example.test","on":"eventStarted","since":"2026-12-14T00:00:00Z"}`}, Request: request, Now: time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC),
			Node: workflow.Node{ID: "n", Name: "Step", Type: step.nodeType, TypeVersion: workflow.V(1), Parameters: parameters, Credentials: attached},
		})
		return err
	}
	_, err := executor.Execute(context.Background(), workflow.IRNode{
		ID: "n", Name: "Step", Type: step.nodeType, TypeVersion: workflow.V(1), Parameters: parameters, Credentials: attached,
	}, workflow.NodeInput{"main": {{JSON: map[string]any{}}}}, request)
	return err
}

type robotCreds struct {
	robot serviceAccountCreds
	oauth googleCreds
}

func (creds robotCreds) ResolveCredential(ctx context.Context, id string) (engine.Credential, error) {
	if id == "sa" {
		return creds.robot.ResolveCredential(ctx, id)
	}
	return creds.oauth.ResolveCredential(ctx, id)
}

// Each node signs in with a token minted for the scope its call needs.
func TestGoogleNodesSignInWithAServiceAccount(t *testing.T) {
	for _, step := range robotSteps {
		t.Run(step.name, func(t *testing.T) {
			google := newRobotGoogle(t)
			subject := ""
			if step.asUser {
				subject = "ann@example.test"
			}
			if err := google.run(t, step, map[string]string{"googleApi": "sa"}, subject); err != nil {
				t.Fatalf("error = %v", err)
			}
			claims := google.token.exchanges()
			if len(claims) != 1 || claims[0]["iss"] != serviceAccountEmail || claims[0]["scope"] != step.scope {
				t.Fatalf("claims = %v, want one token of the account for %s", claims, step.scope)
			}
			if claims[0]["sub"] != nil && subject == "" || subject != "" && claims[0]["sub"] != subject {
				t.Errorf("sub = %v, want %q", claims[0]["sub"], subject)
			}
			if len(google.auth) == 0 || google.auth[0] != "Bearer sa-token-1" {
				t.Errorf("Authorization = %q, want the minted token", google.auth)
			}
		})
	}
}

// Gmail and Google Tasks have nothing of a service account's own to work on.
func TestGmailAndTasksAskAServiceAccountToActAsAUser(t *testing.T) {
	for _, step := range robotSteps {
		if !step.asUser {
			continue
		}
		google := newRobotGoogle(t)
		err := google.run(t, step, map[string]string{"googleApi": "sa"}, "")
		if err == nil || !strings.Contains(err.Error(), "Impersonate a user") || len(google.calls)+google.token.asked != 0 {
			t.Errorf("%s: error = %v after %v, want the setting named and no call", step.name, err, google.calls)
		}
	}
}

// Until 0.2.0 an imported "authentication": "serviceAccount" was read past. Such
// a workflow has an OAuth credential alone, and goes on with it.
func TestAGoogleNodeThatRanWithOAuthGoesOnWithIt(t *testing.T) {
	registry := node.NewRegistry()
	if err := nodes.RegisterAll(registry); err != nil {
		t.Fatal(err)
	}
	for _, step := range robotSteps {
		google := newRobotGoogle(t)
		if err := google.run(t, step, map[string]string{step.oauth: "cred"}, ""); err != nil {
			t.Errorf("%s: error = %v", step.name, err)
			continue
		}
		if google.auth[0] != "Bearer token" || google.token.asked != 0 {
			t.Errorf("%s: Authorization = %q, want the OAuth credential's token", step.name, google.auth[0])
		}
		if err := google.run(t, step, map[string]string{step.oauth: "cred", "googleApi": "sa"}, "ann@example.test"); err != nil || google.auth[len(google.auth)-1] != "Bearer sa-token-1" {
			t.Errorf("%s with both: %q, %v, want the service account", step.name, google.auth, err)
		}

		definition, found := registry.Lookup(step.nodeType, workflow.V(1))
		if !found || !slices.Equal(definition.RequiredCredentialsFor(map[string]any{"authentication": "serviceAccount"}, workflow.V(1)), []string{"googleApi"}) ||
			!slices.Equal(definition.RequiredCredentialsFor(map[string]any{}, workflow.V(1)), []string{step.oauth}) {
			t.Errorf("%s does not ask for the credential of its Authentication", step.name)
			continue
		}
		for credentialType, runs := range map[string]bool{"googleApi": true, step.oauth: true, "": false} {
			parameters := map[string]any{"authentication": "serviceAccount"}
			for key, value := range step.parameters {
				parameters[key] = value
			}
			document := workflow.Document{SchemaVersion: workflow.CurrentSchemaVersion, ID: "wf", Name: "W", Connections: []workflow.Connection{}, Settings: map[string]any{}, Nodes: []workflow.Node{
				{ID: "n", Name: "Step", Type: step.nodeType, TypeVersion: workflow.V(1), Parameters: parameters},
			}}
			if credentialType != "" {
				document.Nodes[0].Credentials = map[string]string{credentialType: "c"}
			}
			_, err := workflow.Compile(document, registry)
			if asks := err != nil && strings.Contains(err.Error(), "requires a googleApi credential"); asks == runs {
				t.Errorf("%s with %q: Compile() = %v", step.name, credentialType, err)
			}
		}
	}
}

// "primary" is a calendar of the account's own, which nobody sees.
func TestAServiceAccountIsNotLetLooseOnItsOwnCalendar(t *testing.T) {
	for _, step := range []robotStep{
		{nodeType: nodes.GoogleCalendarNodeType, oauth: nodes.GoogleCalendarCredentialType, parameters: map[string]any{"operation": "get", "calendar": "primary", "eventId": "e"}},
		{nodeType: nodes.GoogleCalendarTriggerNodeType, oauth: nodes.GoogleCalendarCredentialType, parameters: map[string]any{"calendarId": "primary"}},
	} {
		google := newRobotGoogle(t)
		if err := google.run(t, step, map[string]string{"googleApi": "sa"}, ""); err == nil || !strings.Contains(err.Error(), serviceAccountEmail) || len(google.calls) != 0 {
			t.Errorf("error = %v after %v, want the address to share a calendar with", err, google.calls)
		}
		if err := google.run(t, step, map[string]string{"googleApi": "sa"}, "ann@example.test"); err != nil {
			t.Errorf("acting as a user: %v", err)
		}
	}
}

// What each refusal says, for a step signed in either way.
func TestGoogleRefusalsSayWhatToDo(t *testing.T) {
	drive, sheets := robotSteps[0], robotStep{nodeType: nodes.GoogleSheetsNodeType, oauth: nodes.GoogleSheetsCredentialType,
		parameters: sheetsParams("read", nil)}
	tasks := robotSteps[len(robotSteps)-1]
	refused := func(code, message, reason string) string {
		return `{"error":{"code":` + code + `,"message":"` + message + `","errors":[{"reason":"` + reason + `"}]}}`
	}
	full := refused("403", "Service Accounts do not have storage quota.", "storageQuotaExceeded")
	for _, test := range []struct {
		name         string
		step         robotStep
		robot        bool
		subject      string
		status       int
		body         string
		want, unwant []string
	}{
		{"no storage", drive, true, "", 403, full, []string{`Google Drive refused "create" on a folder (403): Service Accounts do not have storage quota. `, "shared drive", "OAuth2"}, []string{"{"}},
		{"a user's storage", drive, true, "ann@example.test", 403, full, []string{"storage is full"}, []string{"no storage of its own"}},
		{"not shared", drive, true, "", 404, refused("404", "File not found: f1.", "notFound"), []string{"File not found: f1. ", "not shared with the service account, " + serviceAccountEmail}, nil},
		{"not seen", drive, false, "", 404, refused("404", "File not found: f1.", "notFound"), []string{"signed-in account cannot see it"}, []string{"service account"}},
		{"no access", drive, true, "", 403, refused("403", "Insufficient permissions for the specified parent.", "insufficientFilePermissions"), []string{"Share it with the service account, " + serviceAccountEmail}, nil},
		{"no access as a user", drive, true, "ann@example.test", 403, refused("403", "No.", "forbidden"), []string{"ann@example.test, who may not do this"}, nil},
		{"signed out", drive, false, "", 401, refused("401", "Invalid Credentials", "authError"), []string{"(401): Invalid Credentials. ", "Connect again"}, nil},
		{"refused account", drive, true, "", 401, refused("401", "Invalid Credentials", "authError"), []string{serviceAccountEmail}, []string{"Connect again"}},
		{"scope", drive, false, "", 403, refused("403", "Insufficient Permission: Request had insufficient authentication scopes.", "insufficientPermissions"),
			[]string{"needs the scope https://www.googleapis.com/auth/drive. ", "Connect again"}, nil},
		{"scope by its newer name", sheets, false, "", 403, `{"error":{"code":403,"message":"No.","details":[{"reason":"ACCESS_TOKEN_SCOPE_INSUFFICIENT"}]}}`,
			[]string{`Google Sheets refused "read"`, "https://www.googleapis.com/auth/spreadsheets. "}, nil},
		{"API off", tasks, false, "", 403, `{"error":{"code":403,"message":"Google Tasks API has not been used in project 1 before or it is disabled.","details":[{"reason":"SERVICE_DISABLED"}]}}`,
			[]string{"Google Tasks refused tasks.get (403)", "Enable Google Tasks API in the Google Cloud project of this credential's OAuth client"}, nil},
		{"API off for an account", drive, true, "", 403, refused("403", "Disabled.", "accessNotConfigured"), []string{"project of the service account"}, nil},
		{"a list", drive, false, "", 400, "[" + refused("400", "Bad\\n  thing.", "badRequest") + "]", []string{"(400): Bad thing"}, []string{"[", "{"}},
		{"the sign-in's form", drive, false, "", 400, `{"error":"invalid_grant","error_description":"Bad Request"}`, []string{"(400): invalid_grant: Bad Request"}, []string{"{"}},
		{"a page", drive, false, "", 502, "<!DOCTYPE html><title>Error</title>", []string{"(502): Bad Gateway. ", "Google's side"}, []string{"<"}},
		{"JSON without a message", drive, false, "", 400, `{"odd":1}`, []string{"(400): Bad Request"}, []string{"{"}},
	} {
		google := newRobotGoogle(t)
		google.status, google.body = test.status, test.body
		attached := map[string]string{test.step.oauth: "cred"}
		if test.robot {
			attached = map[string]string{"googleApi": "sa"}
		}
		err := google.run(t, test.step, attached, test.subject)
		var refusal *nodes.GoogleAPIError
		if !errors.As(err, &refusal) || refusal.Status != test.status {
			t.Errorf("%s: error = %v, want a GoogleAPIError", test.name, err)
			continue
		}
		for _, want := range append(test.want, `node "Step": `) {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("%s: error = %q, want %q in it", test.name, err, want)
			}
		}
		for _, unwanted := range append(test.unwant, "Bearer", "PRIVATE KEY", "sa-token") {
			if strings.Contains(err.Error(), unwanted) {
				t.Errorf("%s: error = %q holds %q", test.name, err, unwanted)
			}
		}
	}
}

// A trigger's refusal is said the same way, and keeps the word the editor shows.
func TestAGoogleTriggersRefusalIsReadTheSame(t *testing.T) {
	for _, step := range robotSteps {
		if !strings.HasSuffix(step.nodeType, "Trigger") {
			continue
		}
		google := newRobotGoogle(t)
		google.status, google.body = http.StatusNotFound, `{"error":{"code":404,"message":"Not Found"}}`
		err := google.run(t, step, map[string]string{step.oauth: "cred"}, "")
		if err == nil || !strings.Contains(err.Error(), "(404): Not Found. ") || triggerproblem.Of(err) != triggerproblem.NotFound {
			t.Errorf("%s: %v (%s)", step.name, err, triggerproblem.Of(err))
		}
	}
}

// Who a tool acts as is the author's choice.
func TestTheModelDoesNotChooseHowAGoogleToolSignsIn(t *testing.T) {
	for _, toolType := range []string{nodes.GmailToolNodeType, nodes.GoogleCalendarToolNodeType, nodes.GoogleDocsToolNodeType, nodes.GoogleTasksToolNodeType} {
		if err := nodes.CheckToolForm(toolType, map[string]any{"authentication": "serviceAccount"}); err != nil {
			t.Errorf("%s: %v", toolType, err)
		}
		err := nodes.CheckToolForm(toolType, map[string]any{"authentication": formExpression("{{ $fromAI('who') }}")})
		if err == nil || !strings.Contains(err.Error(), "authentication") {
			t.Errorf("%s: error = %v, want the key refused", toolType, err)
		}
	}
}

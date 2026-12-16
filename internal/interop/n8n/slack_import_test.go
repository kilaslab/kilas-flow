package n8n_test

// The Slack node's version 1 parameters, its OAuth2 sign-in and the
// resources and operations added beside post, update and history. The
// refusals are in chatops_import_test.go with the other chat-ops nodes'.

import (
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
)

// A version 1 post is rewritten onto version 2's names: the channel text
// becomes a locator holding the same text, the attachments list selects the
// attachment message type, and the other options land on version 2's.
func TestSlackVersion1PostImportsOntoTheNativeNames(t *testing.T) {
	t.Parallel()

	slack, result := importNode(t, "n8n-nodes-base.slack", 1, `{
		"channel":"general","text":"=Build {{ $json.id }} failed",
		"attachments":[{"color":"#ff0000","title":"Build","fields":{"item":[{"title":"Branch","value":"main","short":true}]}}],
		"otherOptions":{"thread_ts":"1663233118.856619","reply_broadcast":true,"icon_emoji":":rotating_light:",
			"username":"CI","mrkdwn":true,"unfurl_links":false,"parse":"none"}}`)
	if slack.Type != n8n.SlackNodeType {
		t.Fatalf("imported as %q with %#v, want the Slack node", slack.Type, result.Unsupported)
	}
	if blocking := blockingFor(result, "Legacy"); len(blocking) != 0 {
		t.Fatalf("blocking = %#v, want none", blocking)
	}
	for _, issue := range result.Unsupported {
		if issue.Field == "otherOptions.includeLinkToWorkflow" {
			t.Errorf("version 1 reported n8n's attribution line, which it never added: %#v", issue)
		}
	}
	want := map[string]any{"resource": "message", "operation": "post", "select": "channel", "messageType": "attachment", "authentication": "accessToken"}
	for key, value := range want {
		if slack.Parameters[key] != value {
			t.Errorf("%s = %#v, want %#v", key, slack.Parameters[key], value)
		}
	}
	if locator, _ := slack.Parameters["channelId"].(map[string]any); locator["mode"] != "name" || locator["value"] != "general" {
		t.Errorf("channelId = %#v, want the version 1 channel as a name", slack.Parameters["channelId"])
	}
	if attachments, _ := slack.Parameters["attachments"].([]any); len(attachments) != 1 {
		t.Errorf("attachments = %#v, want the one attachment carried", slack.Parameters["attachments"])
	}
	for _, gone := range []string{"channel", "jsonParameters", "attachmentsJson", "blocksJson"} {
		if _, kept := slack.Parameters[gone]; kept {
			t.Errorf("the version 1 parameter %s was kept beside its version 2 name", gone)
		}
	}
	options, _ := slack.Parameters["otherOptions"].(map[string]any)
	reply, _ := options["thread_ts"].(map[string]any)
	values, _ := reply["replyValues"].(map[string]any)
	if values["thread_ts"] != "1663233118.856619" || values["reply_broadcast"] != true {
		t.Errorf("thread_ts = %#v, want the version 1 thread and broadcast as replyValues", options["thread_ts"])
	}
	photo, _ := options["botProfile"].(map[string]any)
	image, _ := photo["imageValues"].(map[string]any)
	if image["profilePhotoType"] != "emoji" || image["icon_emoji"] != ":rotating_light:" {
		t.Errorf("botProfile = %#v, want the emoji as imageValues", options["botProfile"])
	}
	if options["sendAsUser"] != "CI" || options["mrkdwn"] != true || options["unfurl_links"] != false {
		t.Errorf("otherOptions = %#v, want username as sendAsUser and the flags as they were", options)
	}
	for _, gone := range []string{"username", "icon_emoji", "reply_broadcast", "parse"} {
		if _, kept := options[gone]; kept {
			t.Errorf("otherOptions kept the version 1 name %s", gone)
		}
	}
}

// Version 1's JSON pair selects blocks or attachments from text; a channel
// ID or an expression stays an ID.
func TestSlackVersion1JSONParametersImportAsTheMessageType(t *testing.T) {
	t.Parallel()

	blocks, result := importNode(t, "n8n-nodes-base.slack", 1, `{"channel":"C0123456789","text":"fallback",
		"jsonParameters":true,"blocksJson":"[{\"type\":\"section\",\"text\":{\"type\":\"mrkdwn\",\"text\":\"hi\"}}]",
		"attachments":[{"title":"ignored by version 1 with JSON on"}],"otherOptions":{"icon_url":"https://example.com/a.png"}}`)
	if blocks.Type != n8n.SlackNodeType || len(blockingFor(result, "Legacy")) != 0 {
		t.Fatalf("imported as %q with %#v", blocks.Type, blockingFor(result, "Legacy"))
	}
	if blocks.Parameters["messageType"] != "block" || !strings.Contains(blocks.Parameters["blocksUi"].(string), "section") {
		t.Errorf("messageType = %v, blocksUi = %#v, want the blocks JSON", blocks.Parameters["messageType"], blocks.Parameters["blocksUi"])
	}
	if _, kept := blocks.Parameters["attachments"]; kept {
		t.Error("the attachments version 1 ignored with JSON on were carried")
	}
	if locator, _ := blocks.Parameters["channelId"].(map[string]any); locator["mode"] != "id" || locator["value"] != "C0123456789" {
		t.Errorf("channelId = %#v, want the ID", blocks.Parameters["channelId"])
	}
	options, _ := blocks.Parameters["otherOptions"].(map[string]any)
	photo, _ := options["botProfile"].(map[string]any)
	if image, _ := photo["imageValues"].(map[string]any); image["profilePhotoType"] != "image" || image["icon_url"] != "https://example.com/a.png" {
		t.Errorf("botProfile = %#v, want the picture link as an image", options["botProfile"])
	}

	attachments, _ := importNode(t, "n8n-nodes-base.slack", 1, `{"channel":"={{ $json.channel }}","jsonParameters":true,"attachmentsJson":"[{\"text\":\"a\"}]"}`)
	if attachments.Parameters["messageType"] != "attachment" || attachments.Parameters["attachments"] != `[{"text":"a"}]` {
		t.Errorf("messageType = %v, attachments = %#v, want the attachments JSON", attachments.Parameters["messageType"], attachments.Parameters["attachments"])
	}
	if locator, _ := attachments.Parameters["channelId"].(map[string]any); locator["mode"] != "id" {
		t.Errorf("channelId = %#v, want an expression read as an ID", attachments.Parameters["channelId"])
	}

	text, _ := importNode(t, "n8n-nodes-base.slack", 1, `{"channel":"C0123456789","text":"hi","blocksUi":{"blocksValues":[]},"attachments":[]}`)
	if text.Parameters["messageType"] != "text" {
		t.Errorf("messageType = %v, want text when the builders are empty", text.Parameters["messageType"])
	}
}

// Version 1's update, history, replies and member reads take version 2's
// names; their channel and member become locators.
func TestSlackVersion1ReadsAndUpdatesImport(t *testing.T) {
	t.Parallel()

	for name, test := range map[string]struct {
		parameters string
		check      func(parameters map[string]any) string
	}{
		"update": {`{"operation":"update","channelId":"C0123456789","ts":"1663233118.856619","text":"edited","updateFields":{"link_names":true,"as_user":false}}`,
			func(p map[string]any) string {
				fields, _ := p["updateFields"].(map[string]any)
				if p["ts"] != "1663233118.856619" || p["text"] != "edited" || fields["link_names"] != true || len(fields) != 1 || p["messageType"] != "text" {
					return "the timestamp, text and link_names alone"
				}
				return ""
			}},
		"history": {`{"resource":"channel","operation":"history","channelId":"C0123456789","returnAll":false,"limit":5,"filters":{"oldest":"1663233118"}}`,
			func(p map[string]any) string {
				if p["limit"] != 5.0 || p["returnAll"] != false || p["filters"].(map[string]any)["oldest"] != "1663233118" {
					return "the limit and filters"
				}
				return ""
			}},
		"replies": {`{"resource":"channel","operation":"replies","channelId":"C0123456789","ts":"1663233118.856619","returnAll":true}`,
			func(p map[string]any) string {
				if p["ts"] != "1663233118.856619" || p["returnAll"] != true {
					return "the thread timestamp"
				}
				return ""
			}},
		"user info": {`{"resource":"user","user":"U0123456789"}`,
			func(p map[string]any) string {
				if locator, _ := p["user"].(map[string]any); p["operation"] != "info" || locator["mode"] != "id" || locator["value"] != "U0123456789" {
					return "info with the member as an ID"
				}
				return ""
			}},
		"presence": {`{"resource":"user","operation":"getPresence","user":"U0123456789"}`,
			func(p map[string]any) string {
				if locator, _ := p["user"].(map[string]any); locator["value"] != "U0123456789" {
					return "the member as an ID"
				}
				return ""
			}},
	} {
		imported, result := importNode(t, "n8n-nodes-base.slack", 1, test.parameters)
		if imported.Type != n8n.SlackNodeType || len(blockingFor(result, "Legacy")) != 0 {
			t.Errorf("%s: imported as %q with %#v", name, imported.Type, blockingFor(result, "Legacy"))
			continue
		}
		if want := test.check(imported.Parameters); want != "" {
			t.Errorf("%s: parameters = %#v, want %s", name, imported.Parameters, want)
		}
		if _, isChannelRead := imported.Parameters["channelId"]; isChannelRead {
			if locator, _ := imported.Parameters["channelId"].(map[string]any); locator["value"] != "C0123456789" {
				t.Errorf("%s: channelId = %#v, want the locator", name, imported.Parameters["channelId"])
			}
		}
	}
}

// OAuth2 imports onto the slackOAuth2Api credential. n8n's credential acted
// as the person who connected it and this one acts as the bot, which the
// import says for what that changes; the credential issue names the type to
// create.
func TestSlackOAuth2ImportsOntoTheConnectCredential(t *testing.T) {
	t.Parallel()

	fixture := strings.Replace(legacyNodeFixture("n8n-nodes-base.slack", 2.3,
		`{"authentication":"oAuth2","select":"channel","channelId":{"__rl":true,"mode":"id","value":"C0123456789"},"text":"hi","otherOptions":{"includeLinkToWorkflow":false}}`),
		`"parameters":{"authentication"`, `"credentials":{"slackOAuth2Api":{"id":"7","name":"Slack account"}},"parameters":{"authentication"`, 1)
	result := importFixture(t, fixture)
	slack := nodeByName(result.Document, "Legacy")
	if slack.Type != n8n.SlackNodeType || slack.Parameters["authentication"] != "oAuth2" {
		t.Fatalf("imported as %q with authentication %v, want the node on OAuth2", slack.Type, slack.Parameters["authentication"])
	}
	var lossy, credential bool
	for _, issue := range result.Unsupported {
		switch {
		case issue.Field == "authentication" && issue.Severity == n8n.SeverityLossy:
			lossy = strings.Contains(issue.Reason, "bot")
		case issue.Field == "credentials":
			credential = strings.Contains(issue.Reason, "slackOAuth2Api") && !strings.Contains(issue.Reason, "has no slackOAuth2Api")
		case issue.Severity == n8n.SeverityBlocking:
			t.Errorf("blocking = %#v, want only the credential to attach", issue)
		}
	}
	if !lossy {
		t.Error("the import does not say that the OAuth2 credential acts as the bot")
	}
	if !credential {
		t.Errorf("the credential issue does not name slackOAuth2Api: %#v", result.Unsupported)
	}

	// Search sends the user token either way, so there is nothing to say.
	search, result := importNode(t, "n8n-nodes-base.slack", 2.3, `{"authentication":"oAuth2","resource":"message","operation":"search",
		"query":"incident","sort":"relevance","returnAll":true,"options":{"searchChannel":["C0123456789"]}}`)
	if search.Type != n8n.SlackNodeType || len(result.Unsupported) != 0 {
		t.Errorf("search imported as %q with %#v, want the node and nothing to report", search.Type, result.Unsupported)
	}
}

// The added operations import as they are, and a limit n8n left at its
// default is said to be read as 100.
func TestSlackAddedOperationsImport(t *testing.T) {
	t.Parallel()

	for name, test := range map[string]struct {
		parameters string
		limitNote  bool
	}{
		"replies":      {`{"resource":"channel","operation":"replies","channelId":{"__rl":true,"mode":"id","value":"C0123456789"},"ts":"1663233118.856619","filters":{"inclusive":true}}`, true},
		"get many":     {`{"resource":"user","operation":"getAll","limit":20}`, false},
		"get many all": {`{"resource":"user","operation":"getAll","returnAll":true}`, false},
		"user default": {`{"resource":"user","user":{"__rl":true,"mode":"list","value":"U0123456789"}}`, false},
		"presence":     {`{"resource":"user","operation":"getPresence","user":{"__rl":true,"mode":"id","value":"U0123456789"}}`, false},
		"profile":      {`{"resource":"user","operation":"getProfile","user":{"__rl":true,"mode":"id","value":"U0123456789"},"options":{"include_labels":true}}`, false},
		"search":       {`{"resource":"message","operation":"search","query":"deploy","sort":"desc"}`, true},
	} {
		imported, result := importNode(t, "n8n-nodes-base.slack", 2.3, test.parameters)
		if imported.Type != n8n.SlackNodeType || len(blockingFor(result, "Legacy")) != 0 {
			t.Errorf("%s: imported as %q with %#v", name, imported.Type, blockingFor(result, "Legacy"))
			continue
		}
		note := false
		for _, issue := range result.Unsupported {
			note = note || (issue.Field == "limit" && issue.Severity == n8n.SeverityLossy && strings.Contains(issue.Reason, "100"))
		}
		if note != test.limitNote {
			t.Errorf("%s: limit note = %v, want %v (%#v)", name, note, test.limitNote, result.Unsupported)
		}
		if name == "user default" && imported.Parameters["operation"] != "info" {
			t.Errorf("user default: operation = %v, want n8n's default, info, written down", imported.Parameters["operation"])
		}
	}
}

// A version 1 node goes back out at a version 2 n8n publishes, under the
// names it was rewritten to, and an OAuth2 node keeps its selector.
func TestSlackImportsGoBackOutAsVersion2(t *testing.T) {
	t.Parallel()

	result := importFixture(t, legacyNodeFixture("n8n-nodes-base.slack", 1, `{"channel":"C0123456789","text":"hi","otherOptions":{"username":"CI"}}`))
	returned := exportedLegacyNode(t, result)
	if returned.Type != "n8n-nodes-base.slack" || returned.TypeVersion < 2 {
		t.Fatalf("exported as %s v%v, want a version 2 Slack node", returned.Type, returned.TypeVersion)
	}
	if _, kept := returned.Parameters["channel"]; kept {
		t.Error("the export wrote version 1's channel at version 2")
	}
	if locator, _ := returned.Parameters["channelId"].(map[string]any); locator["value"] != "C0123456789" {
		t.Errorf("channelId = %#v, want the channel", returned.Parameters["channelId"])
	}

	result = importFixture(t, legacyNodeFixture("n8n-nodes-base.slack", 2.3, `{"authentication":"oAuth2","resource":"user","operation":"getAll","returnAll":true}`))
	if returned := exportedLegacyNode(t, result); returned.Parameters["authentication"] != "oAuth2" {
		t.Errorf("authentication = %v, want oAuth2 kept on export", returned.Parameters["authentication"])
	}
}

// slackTemplateShape has the shape of the Slack templates the import report
// counted: a version 1 alert with attachments beside version 2.3 nodes that
// search on OAuth2, read a thread and look a member up. Written here rather
// than copied, since the templates are not in the repository.
const slackTemplateShape = `{
  "name": "Slack incident digest",
  "nodes": [
    {"id":"a","name":"Schedule","type":"n8n-nodes-base.scheduleTrigger","typeVersion":1.2,"position":[0,0],"parameters":{"rule":{"interval":[{"field":"hours"}]}}},
    {"id":"b","name":"Search incidents","type":"n8n-nodes-base.slack","typeVersion":2.3,"position":[220,0],
     "credentials":{"slackOAuth2Api":{"id":"1","name":"Slack OAuth"}},
     "parameters":{"authentication":"oAuth2","resource":"message","operation":"search","query":"incident","limit":10,"options":{"searchChannel":["C0123456789"]}}},
    {"id":"c","name":"Thread","type":"n8n-nodes-base.slack","typeVersion":2.3,"position":[440,0],
     "credentials":{"slackApi":{"id":"2","name":"Slack bot"}},
     "parameters":{"resource":"channel","operation":"replies","channelId":{"__rl":true,"mode":"id","value":"={{ $json.channel.id }}"},"ts":"={{ $json.ts }}","returnAll":true}},
    {"id":"d","name":"Author","type":"n8n-nodes-base.slack","typeVersion":2.3,"position":[660,0],
     "credentials":{"slackApi":{"id":"2","name":"Slack bot"}},
     "parameters":{"resource":"user","user":{"__rl":true,"mode":"id","value":"={{ $json.user }}"}}},
    {"id":"e","name":"Alert","type":"n8n-nodes-base.slack","typeVersion":1,"position":[880,0],
     "credentials":{"slackApi":{"id":"2","name":"Slack bot"}},
     "parameters":{"channel":"incidents","text":"=Incident thread by {{ $json.real_name }}",
       "attachments":[{"color":"#ff0000","fields":{"item":[{"title":"Replies","value":"={{ $('Thread').all().length }}","short":true}]}}],
       "otherOptions":{"icon_emoji":":fire:"}}}
  ],
  "connections": {
    "Schedule": {"main": [[{"node":"Search incidents","type":"main","index":0}]]},
    "Search incidents": {"main": [[{"node":"Thread","type":"main","index":0}]]},
    "Thread": {"main": [[{"node":"Author","type":"main","index":0}]]},
    "Author": {"main": [[{"node":"Alert","type":"main","index":0}]]}
  }
}`

// The template's shape imports with nothing blocking but the credentials to
// attach, and compiles once they are.
func TestSlackTemplateShapeImportsAndCompiles(t *testing.T) {
	t.Parallel()

	catalogue := registry(t)
	result := importFixture(t, slackTemplateShape)
	if blocking := blockingApartFromCredentials(result); len(blocking) != 0 {
		t.Fatalf("blocking issues apart from credentials: %#v", blocking)
	}
	for _, name := range []string{"Search incidents", "Thread", "Author", "Alert"} {
		if got := nodeByName(result.Document, name).Type; got != n8n.SlackNodeType {
			t.Errorf("%s imported as %q, want the Slack node", name, got)
		}
	}
	if search := nodeByName(result.Document, "Search incidents"); search.Parameters["authentication"] != "oAuth2" {
		t.Errorf("Search incidents authentication = %v, want oAuth2", search.Parameters["authentication"])
	}
	compileImported(t, result.Document, catalogue)
}

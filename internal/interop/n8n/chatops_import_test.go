package n8n_test

// The chat-ops mappings (FEAT-wzfz3d), in a file of their own beside the other
// per-node import tests. The closest existing one is
// convert_to_file_import_test.go, whose importNode and blockingFor helpers
// these share; its cases are about a file format and could not hold these.

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
	"github.com/kilaslab/kilas-flow/nodes"
)

// The adapter mirrors the node pack's type names and its list of what runs,
// rather than importing it. This is what keeps the two from drifting: a pair
// the importer lets through and the node refuses would import cleanly and
// fail on its first run, and the reverse would turn a working node into a
// placeholder.
func TestChatOpsImportAgreesWithTheNodes(t *testing.T) {
	t.Parallel()

	for mirrored, own := range map[string]string{
		n8n.SlackNodeType: nodes.SlackNodeType, n8n.SlackTriggerNodeType: nodes.SlackTriggerNodeType,
		n8n.DiscordNodeType: nodes.DiscordNodeType, n8n.WhatsAppNodeType: nodes.WhatsAppNodeType,
		n8n.WhatsAppTriggerNodeType: nodes.WhatsAppTriggerNodeType,
	} {
		if mirrored != own {
			t.Errorf("the adapter names %q and the node pack %q", mirrored, own)
		}
	}

	imports := func(nodeType string, version float64, parameters string) bool {
		imported, _ := importNode(t, nodeType, version, parameters)
		return imported.Type != n8n.UnsupportedNodeType
	}
	for _, resource := range []string{"message", "channel", "file", "reaction", "star", "user", "userGroup"} {
		for _, operation := range []string{"post", "update", "history", "replies", "delete", "getPermalink", "search", "sendAndWait", "create", "archive", "get", "getAll", "info", "getPresence", "getProfile", "updateProfile", "upload"} {
			parameters := `{"resource":"` + resource + `","operation":"` + operation + `"}`
			if got, want := imports("n8n-nodes-base.slack", 2.3, parameters), nodes.SlackSupports(resource, operation); got != want {
				t.Errorf("slack %s: %s imports as the node = %v, and the node runs it = %v", resource, operation, got, want)
			}
		}
	}
	for _, authentication := range []string{"botToken", "webhook", "oAuth2"} {
		for _, resource := range []string{"message", "channel", "member"} {
			for _, operation := range []string{"send", "sendLegacy", "deleteMessage", "get", "getAll", "react", "sendAndWait", "create", "roleAdd"} {
				parameters := `{"authentication":"` + authentication + `","resource":"` + resource + `","operation":"` + operation + `"}`
				want := nodes.DiscordSupports(authentication, resource, operation)
				if authentication == "webhook" {
					// A webhook connection has one operation, whatever the
					// other pickers hold; the node reads it the same way.
					// Except a send and wait, which must not become a send.
					want = operation != "sendAndWait"
				}
				if got := imports("n8n-nodes-base.discord", 2, parameters); got != want {
					t.Errorf("discord %s %s: %s imports as the node = %v, and the node runs it = %v", authentication, resource, operation, got, want)
				}
			}
		}
	}
	for _, resource := range []string{"message", "media"} {
		// Download Media is the node's own operation and n8n's node never
		// names it, so it is not asked here.
		for _, operation := range []string{"send", "sendTemplate", "sendAndWait", "mediaUpload", "mediaUrlGet", "mediaUrlDelete", "mediaDelete"} {
			parameters := `{"resource":"` + resource + `","operation":"` + operation + `"}`
			// n8n's own name for the deletion of media is another.
			native := strings.Replace(operation, "mediaDelete", nodes.WhatsAppOperationMediaDelete, 1)
			if got, want := imports("n8n-nodes-base.whatsApp", 1.1, parameters), nodes.WhatsAppSupports(resource, native); got != want {
				t.Errorf("whatsApp %s: %s imports as the node = %v, and the node runs it = %v", resource, operation, got, want)
			}
		}
	}
	for _, messageType := range []string{"text", "image", "video", "audio", "document", "location", "contacts"} {
		parameters := `{"operation":"send","messageType":"` + messageType + `"}`
		if got, want := imports("n8n-nodes-base.whatsApp", 1.1, parameters), nodes.WhatsAppSendsType(messageType); got != want {
			t.Errorf("whatsApp %s message imports as the node = %v, and the node sends it = %v", messageType, got, want)
		}
	}
	for _, source := range []string{"useMediaLink", "useMediaId", "useMedian8n", "useMediaUrl"} {
		parameters := `{"operation":"send","messageType":"image","mediaPath":"` + source + `"}`
		if got, want := imports("n8n-nodes-base.whatsApp", 1.1, parameters), nodes.WhatsAppSendsMediaFrom(source); got != want {
			t.Errorf("whatsApp media from %s imports as the node = %v, and the node sends it = %v", source, got, want)
		}
	}
	for _, resource := range []string{"message", "media"} {
		if got, want := n8n.WhatsAppDefaultOperation(resource), nodes.WhatsAppDefaultOperation(resource); got != want {
			t.Errorf("whatsApp %s: the adapter's default operation is %q and the node's %q", resource, got, want)
		}
	}
	for _, component := range []map[string]any{
		{"type": "body", "bodyParameters": map[string]any{"parameter": []any{map[string]any{"type": "text", "text": "a"}}}},
		{"type": "body", "bodyParameters": map[string]any{"parameter": []any{map[string]any{"type": "currency"}}}},
		{"type": "body", "bodyParameters": map[string]any{"parameter": []any{map[string]any{"type": "image"}}}},
		{"type": "header", "headerParameters": map[string]any{"parameter": []any{map[string]any{"type": "image", "imageLink": "https://example.test/a.png"}}}},
		{"type": "button", "sub_type": "quick_reply"},
	} {
		encoded := mustJSON(t, map[string]any{"operation": "sendTemplate", "template": "t|en", "components": map[string]any{"component": []any{component}}})
		if got, want := imports("n8n-nodes-base.whatsApp", 1.1, encoded), nodes.WhatsAppComponentRefusal(component) == ""; got != want {
			t.Errorf("whatsApp component %v imports as the node = %v, and the node sends it = %v", component, got, want)
		}
	}
}

// What the native nodes do not implement arrives as the placeholder, and the
// reason names it. Nothing imports as a node that would then send a different
// message from the one that was written.
func TestChatOpsNodesRefuseWhatTheNativeNodesDoNotRun(t *testing.T) {
	t.Parallel()

	for name, test := range map[string]struct {
		nodeType   string
		version    float64
		parameters string
		names      string
	}{
		"slack version 1 as user":   {"n8n-nodes-base.slack", 1, `{"channel":"#general","text":"hi","as_user":true}`, "as_user"},
		"slack version 1 archive":   {"n8n-nodes-base.slack", 1, `{"resource":"channel","operation":"archive","channelId":"C0123456789"}`, "channel: archive"},
		"slack version 1 ephemeral": {"n8n-nodes-base.slack", 1, `{"operation":"postEphemeral","channel":"C0123456789","user":"U1","text":"hi"}`, "message: postEphemeral"},
		"slack version 1 builder":   {"n8n-nodes-base.slack", 1, `{"channel":"C0123456789","blocksUi":{"blocksValues":[{"type":"section"}]}}`, "block builder"},
		"slack version 1 both":      {"n8n-nodes-base.slack", 1, `{"channel":"C0123456789","jsonParameters":true,"blocksJson":"[]x","attachmentsJson":"[{}]"}`, "blocks and attachments together"},
		"slack version 1 unknown":   {"n8n-nodes-base.slack", 1, `{"channel":"C0123456789","text":"hi","otherOptions":{"ephemeral":true}}`, "ephemeral"},
		"slack version 1 parse":     {"n8n-nodes-base.slack", 1, `{"channel":"C0123456789","text":"hi","otherOptions":{"parse":"full"}}`, "parse"},
		"slack version 1 stray key": {"n8n-nodes-base.slack", 1, `{"channel":"C0123456789","text":"hi","icon":"x"}`, "icon"},
		"slack version 1 picked":    {"n8n-nodes-base.slack", 1, `{"operation":"={{ $json.op }}","channel":"C0123456789"}`, "expression"},
		"slack other sign-in":       {"n8n-nodes-base.slack", 2.3, `{"authentication":"webhook","text":"hi"}`, "webhook"},
		"slack member by username":  {"n8n-nodes-base.slack", 2.3, `{"resource":"user","operation":"info","user":{"__rl":true,"mode":"username","value":"ada"}}`, "username"},
		"slack update profile":      {"n8n-nodes-base.slack", 2.3, `{"resource":"user","operation":"updateProfile"}`, "user: updateProfile"},
		"slack search option":       {"n8n-nodes-base.slack", 2.3, `{"resource":"message","operation":"search","query":"x","options":{"highlight":true}}`, "highlight"},
		"slack replies filter":      {"n8n-nodes-base.slack", 2.3, `{"resource":"channel","operation":"replies","ts":"1.2","filters":{"cursor":"x"}}`, "cursor"},
		"slack file upload":         {"n8n-nodes-base.slack", 2.3, `{"resource":"file","operation":"upload"}`, "file"},
		"slack message delete":      {"n8n-nodes-base.slack", 2.3, `{"resource":"message","operation":"delete"}`, "message: delete"},
		"slack send and wait":       {"n8n-nodes-base.slack", 2.3, `{"resource":"message","operation":"sendAndWait"}`, "message: sendAndWait"},
		"slack channel default op":  {"n8n-nodes-base.slack", 2.3, `{"resource":"channel"}`, "channel: create"},
		"slack ephemeral option":    {"n8n-nodes-base.slack", 2.3, `{"text":"hi","otherOptions":{"ephemeral":true}}`, "ephemeral"},
		"discord version 1":         {"n8n-nodes-base.discord", 1, `{"webhookUri":"https://discord.com/api/webhooks/1/t","text":"hi"}`, "version 1"},
		"discord oauth":             {"n8n-nodes-base.discord", 2, `{"authentication":"oAuth2","resource":"message","operation":"send"}`, "oAuth2"},
		"discord default resource":  {"n8n-nodes-base.discord", 2, `{}`, "channel"},
		"discord delete message":    {"n8n-nodes-base.discord", 2, `{"resource":"message","operation":"deleteMessage"}`, "message: deleteMessage"},
		"discord files":             {"n8n-nodes-base.discord", 2, `{"resource":"message","operation":"send","files":{"values":[{"inputFieldName":"data"}]}}`, "files"},
		"whatsapp media download":   {"n8n-nodes-base.whatsApp", 1.1, `{"resource":"media","operation":"mediaDownload"}`, "media: mediaDownload"},
		"whatsapp send and wait":    {"n8n-nodes-base.whatsApp", 1.1, `{"operation":"sendAndWait"}`, "message: sendAndWait"},
		"whatsapp contacts":         {"n8n-nodes-base.whatsApp", 1.1, `{"operation":"send","messageType":"contacts"}`, "contacts"},
		"whatsapp media source":     {"n8n-nodes-base.whatsApp", 1.1, `{"operation":"send","messageType":"image","mediaPath":"useMediaUrl"}`, "useMediaUrl"},
		"whatsapp button component": {"n8n-nodes-base.whatsApp", 1.1, `{"operation":"sendTemplate","template":"t|en","components":{"component":[{"type":"button","sub_type":"url"}]}}`, "button component"},
	} {
		imported, result := importNode(t, test.nodeType, test.version, test.parameters)
		if imported.Type != n8n.UnsupportedNodeType {
			t.Errorf("%s: imported as %q, want the unsupported placeholder", name, imported.Type)
			continue
		}
		blocking := blockingFor(result, "Legacy")
		if len(blocking) != 1 || !strings.Contains(blocking[0].Reason, test.names) || !strings.Contains(blocking[0].Reason, "unsupported placeholder") {
			t.Errorf("%s: blocking = %#v, want one reason naming %q", name, blocking, test.names)
		}
	}
}

// What the native nodes do run imports as the node, with n8n's parameter
// names kept and the defaults an export leaves out written down.
func TestChatOpsNodesImportWithTheirParametersIntact(t *testing.T) {
	t.Parallel()

	slack, result := importNode(t, "n8n-nodes-base.slack", 2.5, `{
		"authentication":"accessToken","select":"channel",
		"channelId":{"__rl":true,"mode":"name","value":"={{ $json.channel }}"},
		"text":"=Deployed {{ $json.version }}","otherOptions":{"includeLinkToWorkflow":true,"mrkdwn":true}}`)
	if slack.Type != n8n.SlackNodeType || len(blockingFor(result, "Legacy")) != 0 {
		t.Fatalf("slack imported as %q with %#v", slack.Type, blockingFor(result, "Legacy"))
	}
	if slack.Parameters["resource"] != "message" || slack.Parameters["operation"] != "post" {
		t.Errorf("slack resource and operation = %v: %v, want n8n's defaults written down", slack.Parameters["resource"], slack.Parameters["operation"])
	}
	if slack.Parameters["authentication"] != "accessToken" {
		t.Errorf("authentication = %v, want the access token kept", slack.Parameters["authentication"])
	}
	if locator, _ := slack.Parameters["channelId"].(map[string]any); locator["mode"] != "name" || locator["value"] != "={{ $json.channel }}" {
		t.Errorf("channelId = %#v, want n8n's locator as written", slack.Parameters["channelId"])
	}
	options, _ := slack.Parameters["otherOptions"].(map[string]any)
	if _, kept := options["includeLinkToWorkflow"]; kept || options["mrkdwn"] != true {
		t.Errorf("otherOptions = %#v, want the attribution switch taken out and the rest kept", options)
	}
	attribution := false
	for _, issue := range result.Unsupported {
		attribution = attribution || (issue.Field == "otherOptions.includeLinkToWorkflow" && issue.Severity == n8n.SeverityDropped)
	}
	if !attribution {
		t.Error("the import does not say that n8n's attribution line is not added")
	}

	history, result := importNode(t, "n8n-nodes-base.slack", 2.3, `{"resource":"channel","operation":"history",
		"channelId":{"__rl":true,"mode":"id","value":"C0123456789"},"returnAll":true,"filters":{"oldest":"2026-01-01T00:00:00"}}`)
	if history.Type != n8n.SlackNodeType || len(result.Unsupported) != 0 {
		t.Errorf("slack history imported as %q with %#v, want the node and nothing to report", history.Type, result.Unsupported)
	}

	webhook, _ := importNode(t, "n8n-nodes-base.discord", 2, `{"authentication":"webhook","content":"hi","options":{"username":"CI"}}`)
	if webhook.Type != n8n.DiscordNodeType || webhook.Parameters["operation"] != "sendLegacy" {
		t.Errorf("discord webhook imported as %q with operation %v, want the webhook send", webhook.Type, webhook.Parameters["operation"])
	}
	bot, result := importNode(t, "n8n-nodes-base.discord", 2, `{"resource":"message",
		"guildId":{"__rl":true,"mode":"list","value":"1"},"channelId":{"__rl":true,"mode":"id","value":"2"},"content":"hi","options":{}}`)
	if bot.Type != n8n.DiscordNodeType || bot.Parameters["authentication"] != "botToken" || bot.Parameters["operation"] != "send" || len(result.Unsupported) != 0 {
		t.Errorf("discord bot imported as %q %#v with %#v", bot.Type, bot.Parameters, result.Unsupported)
	}

	whatsApp, result := importNode(t, "n8n-nodes-base.whatsApp", 1.1, `{"phoneNumberId":"1","recipientPhoneNumber":"+62812","template":"hello_world|en_US"}`)
	if whatsApp.Type != n8n.WhatsAppNodeType || whatsApp.Parameters["operation"] != "sendTemplate" || whatsApp.Parameters["resource"] != "message" || len(result.Unsupported) != 0 {
		t.Errorf("whatsApp imported as %q %#v with %#v, want n8n's default template send", whatsApp.Type, whatsApp.Parameters, result.Unsupported)
	}
}

// The triggers import as triggers that bind a route, and the import says what
// the author still has to do on the vendor's side.
func TestChatOpsTriggersImportBound(t *testing.T) {
	t.Parallel()

	slack, result := importNode(t, "n8n-nodes-base.slackTrigger", 1, `{"trigger":["message","app_mention"],"watchWorkspace":false,
		"channelId":{"__rl":true,"mode":"id","value":"C0123456789"},"downloadFiles":true,"options":{"userIds":["U1"],"resolveIds":true}}`)
	if slack.Type != n8n.SlackTriggerNodeType || len(blockingFor(result, "Legacy")) != 0 {
		t.Fatalf("slack trigger imported as %q with %#v", slack.Type, blockingFor(result, "Legacy"))
	}
	if path, _ := slack.Parameters["path"].(string); strings.TrimSpace(path) == "" {
		t.Error("the imported Slack trigger has no path, so activating it would bind no route")
	}
	options, _ := slack.Parameters["options"].(map[string]any)
	if _, kept := options["resolveIds"]; kept || options["userIds"] == nil {
		t.Errorf("options = %#v, want the ignored users kept and resolveIds reported instead of carried", options)
	}
	reported := map[string]bool{}
	for _, issue := range result.Unsupported {
		reported[issue.Field] = true
	}
	if !reported["downloadFiles"] || !reported["options.resolveIds"] {
		t.Errorf("issues = %#v, want downloadFiles and resolveIds named", result.Unsupported)
	}

	whatsApp, result := importNode(t, "n8n-nodes-base.whatsAppTrigger", 1, `{"updates":["messages"],"options":{"messageStatusUpdates":["read"]}}`)
	if whatsApp.Type != n8n.WhatsAppTriggerNodeType || len(blockingFor(result, "Legacy")) != 0 {
		t.Fatalf("whatsApp trigger imported as %q with %#v", whatsApp.Type, blockingFor(result, "Legacy"))
	}
	if path, _ := whatsApp.Parameters["path"].(string); strings.TrimSpace(path) == "" {
		t.Error("the imported WhatsApp trigger has no path, so activating it would bind no route")
	}
	if options, _ := whatsApp.Parameters["options"].(map[string]any); mustJSON(t, options["messageStatusUpdates"]) != `["read"]` {
		t.Errorf("options = %#v, want the statuses n8n was set to", options)
	}
	manual := false
	for _, issue := range result.Unsupported {
		manual = manual || (issue.Field == "webhook" && strings.Contains(issue.Reason, "verify token"))
	}
	if !manual {
		t.Errorf("issues = %#v, want the manual callback registration named", result.Unsupported)
	}
}

func mustJSON(t *testing.T, value any) string {
	t.Helper()
	encoded, err := json.Marshal(value)
	if err != nil {
		t.Fatalf("Marshal() error = %v", err)
	}
	return string(encoded)
}

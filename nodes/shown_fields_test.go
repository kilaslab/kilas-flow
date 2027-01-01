package nodes_test

import (
	"slices"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/property"
	"github.com/kilaslab/kilas-flow/nodes"
)

// A field that an operation does not read is not asked for: one that is shown
// and required stops the workflow from being run or switched on.
func TestAnOperationShowsTheFieldsItReads(t *testing.T) {
	t.Parallel()
	registry := node.NewRegistry()
	if err := nodes.RegisterAll(registry); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name, nodeType string
		parameters     map[string]any
		shown, hidden  []string
	}{
		{"Notion: a new page in a database", nodes.NotionNodeType, map[string]any{"resource": "databasePage", "operation": "create"}, []string{"databaseId", "title"}, []string{"pageId"}},
		{"Notion: the pages of a database", nodes.NotionNodeType, map[string]any{"resource": "databasePage", "operation": "getAll"}, []string{"databaseId"}, []string{"pageId"}},
		{"Notion: one page of a database", nodes.NotionNodeType, map[string]any{"resource": "databasePage", "operation": "get"}, []string{"pageId"}, []string{"databaseId"}},
		{"Notion: change a page of a database", nodes.NotionNodeType, map[string]any{"resource": "databasePage", "operation": "update"}, []string{"pageId"}, []string{"databaseId"}},
		{"Notion: a database", nodes.NotionNodeType, map[string]any{"resource": "database", "operation": "get"}, []string{"databaseId"}, []string{"pageId"}},
		{"Notion: every database", nodes.NotionNodeType, map[string]any{"resource": "database", "operation": "getAll"}, nil, []string{"databaseId", "pageId"}},
		{"Notion: a new page under a page", nodes.NotionNodeType, map[string]any{"resource": "page", "operation": "create"}, []string{"pageId"}, []string{"databaseId"}},
		{"Slack: to a channel", nodes.SlackNodeType, map[string]any{"operation": "post"}, []string{"channelId"}, []string{"user", "blocksUi"}},
		{"Slack: to a user", nodes.SlackNodeType, map[string]any{"operation": "post", "select": "user"}, []string{"user"}, []string{"channelId"}},
		{"Slack: to whom an expression says", nodes.SlackNodeType, map[string]any{"operation": "post", "select": map[string]any{"mode": "expression", "value": "{{ $json.to }}"}}, []string{"channelId", "user"}, nil},
		{"Slack: a member, after a message was set up", nodes.SlackNodeType, map[string]any{"resource": "user", "operation": "info", "select": "channel", "messageType": "block"}, []string{"user"}, []string{"channelId", "blocksUi"}},
		{"Slack: a channel's messages", nodes.SlackNodeType, map[string]any{"resource": "channel", "operation": "history", "select": "user"}, []string{"channelId"}, []string{"user"}},
		{"WhatsApp: a text", nodes.WhatsAppNodeType, map[string]any{"operation": "send"}, []string{"textBody"}, []string{"mediaPath", "mediaLink", "mediaPropertyName", "template"}},
		{"WhatsApp: a template", nodes.WhatsAppNodeType, map[string]any{"operation": "sendTemplate"}, []string{"template"}, []string{"textBody", "mediaPath", "mediaLink"}},
		{"WhatsApp: a picture by link", nodes.WhatsAppNodeType, map[string]any{"operation": "send", "messageType": "image"}, []string{"mediaPath", "mediaLink"}, []string{"textBody", "mediaId", "mediaPropertyName"}},
		{"WhatsApp: a picture from a file", nodes.WhatsAppNodeType, map[string]any{"operation": "send", "messageType": "image", "mediaPath": "useMedian8n"}, []string{"mediaPropertyName"}, []string{"mediaLink", "mediaId"}},
		{"WhatsApp: upload", nodes.WhatsAppNodeType, map[string]any{"resource": "media", "operation": "mediaUpload"}, []string{"mediaPropertyName"}, []string{"mediaLink", "textBody"}},
	} {
		definition, found := latestOf(registry, test.nodeType)
		if !found {
			t.Fatalf("%s is not registered", test.nodeType)
		}
		filled := property.WithDefaults(definition.Parameters, test.parameters)
		var shown []string
		for _, declared := range definition.Parameters {
			if property.VisibleProperty(declared, filled, "") {
				shown = append(shown, declared.Key)
			}
		}
		for _, key := range test.shown {
			if !slices.Contains(shown, key) {
				t.Errorf("%s: %s is not shown", test.name, key)
			}
		}
		for _, key := range test.hidden {
			if slices.Contains(shown, key) {
				t.Errorf("%s: %s is shown, and the operation does not read it", test.name, key)
			}
		}
	}
}

// latestOf is the version of a node that a new one gets.
func latestOf(registry *node.Registry, nodeType string) (node.Definition, bool) {
	var latest node.Definition
	found := false
	for _, definition := range registry.List() {
		if definition.Type == nodeType && (!found || definition.Version.Compare(latest.Version) > 0) {
			latest, found = definition, true
		}
	}
	return latest, found
}

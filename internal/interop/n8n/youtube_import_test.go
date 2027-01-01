package n8n_test

// The YouTube mapping. Each shape below was written here to match a shape
// n8n saves for its YouTube node at version 1, one per operation the template
// corpus uses and a few beside; none is copied from a template, and the IDs
// and expressions are this file's own.

import (
	"reflect"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

const youTubeN8NType = "n8n-nodes-base.youTube"

func youTubeExpression(value string) map[string]any {
	return map[string]any{"mode": "expression", "value": value}
}

func TestYouTubeImportAgreesWithTheNode(t *testing.T) {
	t.Parallel()
	if n8n.YouTubeNodeType != nodes.YouTubeNodeType {
		t.Errorf("the adapter names %q and the node pack %q", n8n.YouTubeNodeType, nodes.YouTubeNodeType)
	}
	// Every operation the importer lets through is one the node runs, every
	// collection member it lets through is one the node reads, and the
	// defaults it writes down are the node's.
	for _, resource := range []string{"channel", "playlist", "playlistItem", "video", "videoCategory"} {
		for _, operation := range []string{"add", "create", "delete", "get", "getAll", "rate", "update", "upload"} {
			parameters := map[string]any{"resource": resource, "operation": operation}
			_, result := importNode(t, youTubeN8NType, 1, mustJSON(t, parameters))
			refused := false
			for _, issue := range result.Unsupported {
				if issue.NodeName == "Legacy" && strings.Contains(issue.Reason, "does not:") {
					refused = true
				}
			}
			if supported := nodes.YouTubeSupports(resource, operation); supported == refused {
				t.Errorf("%s: %s: the node runs it = %v, the import refuses it = %v", resource, operation, supported, refused)
			}
			if !nodes.YouTubeSupports(resource, operation) {
				continue
			}
			for _, collection := range []string{"filters", "options", "updateFields"} {
				for member := range nodes.YouTubeFieldsRead(resource, operation, collection) {
					parameters := map[string]any{"resource": resource, "operation": operation, collection: map[string]any{member: "x"}}
					if imported, _ := importNode(t, youTubeN8NType, 1, mustJSON(t, parameters)); imported.Type != nodes.YouTubeNodeType {
						t.Errorf("%s: %s: %s.%s, which the node reads, imported as %s", resource, operation, collection, member, imported.Type)
					}
				}
			}
		}
		imported, _ := importNode(t, youTubeN8NType, 1, mustJSON(t, map[string]any{"resource": resource}))
		if got := imported.Parameters["operation"]; got != nodes.YouTubeDefaultOperation(resource) {
			t.Errorf("%s: default operation imported as %v, the node's is %s", resource, got, nodes.YouTubeDefaultOperation(resource))
		}
	}
}

func youTubeValidate(t *testing.T, imported workflow.Node) error {
	t.Helper()
	definition, found := registry(t).Get(nodes.YouTubeNodeType, workflow.V(1))
	if !found {
		t.Fatal("the YouTube node is not registered")
	}
	return definition.Validate(imported)
}

// Each shape the corpus uses imports as the native node with nothing blocking,
// carries its expressions as expressions however deep they sit, writes down
// the defaults the export left out, and goes back out as it came.
func TestYouTubeCorpusShapesImportRunnableAndRoundTrip(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name       string
		parameters string
		want       map[string]any
	}{
		{
			name:       "video get",
			parameters: `{"resource":"video","operation":"get","videoId":"={{ $json.videoId }}","options":{}}`,
			want: map[string]any{
				"resource": "video", "operation": "get", "videoId": youTubeExpression("{{ $json.videoId }}"), "part": []any{"*"},
			},
		},
		{
			name:       "video get of a few parts",
			parameters: `{"resource":"video","operation":"get","videoId":"vid-1","part":["snippet","statistics"],"options":{}}`,
			want:       map[string]any{"part": []any{"snippet", "statistics"}},
		},
		{
			name: "video update",
			parameters: `{"resource":"video","operation":"update","videoId":"={{ $json.id }}","title":"={{ $json.newTitle }}",` +
				`"regionCode":"ID","categoryId":"22","updateFields":{"description":"={{ $json.body }}","tags":"one,two","privacyStatus":"public"}}`,
			want: map[string]any{
				"operation": "update", "categoryId": "22", "title": youTubeExpression("{{ $json.newTitle }}"),
				"updateFields": map[string]any{"description": youTubeExpression("{{ $json.body }}"), "tags": "one,two", "privacyStatus": "public"},
			},
		},
		{
			name:       "video update with a category from the item",
			parameters: `{"resource":"video","operation":"update","videoId":"v","title":"t","categoryId":"={{ $json.category }}","updateFields":{"embeddable":true}}`,
			want:       map[string]any{"categoryId": youTubeExpression("{{ $json.category }}"), "updateFields": map[string]any{"embeddable": true}},
		},
		{
			name:       "video get many by default",
			parameters: `{"resource":"video","limit":10,"filters":{"channelId":"UCchannel"},"options":{"order":"date"}}`,
			want: map[string]any{
				"resource": "video", "operation": "getAll", "returnAll": false, "limit": 10.0,
				"filters": map[string]any{"channelId": "UCchannel"}, "options": map[string]any{"order": "date"},
			},
		},
		{
			name:       "video get many of the account's own",
			parameters: `{"resource":"video","filters":{},"options":{}}`,
			want:       map[string]any{"operation": "getAll", "returnAll": false, "limit": 25.0},
		},
		{
			name:       "video search, all of them",
			parameters: `{"resource":"video","returnAll":true,"filters":{"q":"={{ $json.query }}","publishedAfter":"2026-01-01T00:00:00"},"options":{"safeSearch":"strict"}}`,
			want:       map[string]any{"returnAll": true, "filters": map[string]any{"q": youTubeExpression("{{ $json.query }}"), "publishedAfter": "2026-01-01T00:00:00"}},
		},
		{
			name: "video upload",
			parameters: `{"resource":"video","operation":"upload","title":"={{ $json.title }}","regionCode":"US","categoryId":"28",` +
				`"options":{"description":"={{ $json.caption }}","privacyStatus":"private","tags":"demo","notifySubscribers":false}}`,
			want: map[string]any{
				"operation": "upload", "binaryProperty": "data", "title": youTubeExpression("{{ $json.title }}"),
				"options": map[string]any{"description": youTubeExpression("{{ $json.caption }}"), "privacyStatus": "private", "tags": "demo", "notifySubscribers": false},
			},
		},
		{
			name:       "video upload from another field",
			parameters: `{"resource":"video","operation":"upload","title":"Clip","binaryProperty":"video","options":{}}`,
			want:       map[string]any{"binaryProperty": "video"},
		},
		{
			name:       "video rate",
			parameters: `{"resource":"video","operation":"rate","videoId":"v","rating":"like"}`,
			want:       map[string]any{"operation": "rate", "rating": "like"},
		},
		{
			name:       "video delete",
			parameters: `{"resource":"video","operation":"delete","videoId":"={{ $json.id }}","options":{}}`,
			want:       map[string]any{"operation": "delete", "videoId": youTubeExpression("{{ $json.id }}")},
		},
		{
			name:       "playlist create",
			parameters: `{"resource":"playlist","operation":"create","title":"={{ $json.name }}","options":{"privacyStatus":"unlisted","description":"Clips"}}`,
			want: map[string]any{
				"resource": "playlist", "operation": "create", "title": youTubeExpression("{{ $json.name }}"),
				"options": map[string]any{"privacyStatus": "unlisted", "description": "Clips"},
			},
		},
		{
			name:       "playlist get many by default",
			parameters: `{"resource":"playlist","filters":{},"options":{}}`,
			want:       map[string]any{"operation": "getAll", "part": []any{"*"}, "returnAll": false, "limit": 25.0},
		},
		{
			name:       "playlist update",
			parameters: `{"resource":"playlist","operation":"update","playlistId":"PL1","title":"Renamed","updateFields":{"privacyStatus":"public"}}`,
			want:       map[string]any{"operation": "update", "playlistId": "PL1"},
		},
		{
			name:       "playlist item get many",
			parameters: `{"resource":"playlistItem","operation":"getAll","playlistId":"={{ $json.playlist }}","returnAll":true,"options":{}}`,
			want: map[string]any{
				"resource": "playlistItem", "operation": "getAll", "playlistId": youTubeExpression("{{ $json.playlist }}"),
				"returnAll": true, "part": []any{"*"},
			},
		},
		{
			name:       "playlist item add by default",
			parameters: `{"resource":"playlistItem","playlistId":"PL1","videoId":"={{ $json.id }}","options":{"position":0}}`,
			want:       map[string]any{"operation": "add", "options": map[string]any{"position": 0.0}},
		},
		{
			name:       "channel get many by default",
			parameters: `{"filters":{},"options":{}}`,
			want:       map[string]any{"resource": "channel", "operation": "getAll", "part": []any{"*"}, "returnAll": false, "limit": 25.0},
		},
		{
			name:       "channel get",
			parameters: `{"operation":"get","channelId":"UC1","part":["snippet"]}`,
			want:       map[string]any{"resource": "channel", "operation": "get", "part": []any{"snippet"}},
		},
		{
			name:       "video categories",
			parameters: `{"resource":"videoCategory","regionCode":"ID","limit":5}`,
			want:       map[string]any{"operation": "getAll", "regionCode": "ID", "limit": 5.0},
		},
		{
			name:       "an operation chosen per item",
			parameters: `{"resource":"video","operation":"={{ $json.op }}","videoId":"v"}`,
			want:       map[string]any{"operation": youTubeExpression("{{ $json.op }}")},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			imported, result := importNode(t, youTubeN8NType, 1, test.parameters)
			if imported.Type != nodes.YouTubeNodeType || imported.TypeVersion != workflow.V(1) {
				t.Fatalf("imported as %s@%v, want %s@1: %+v", imported.Type, imported.TypeVersion, nodes.YouTubeNodeType, result.Unsupported)
			}
			if blocking := blockingFor(result, "Legacy"); len(blocking) > 0 {
				t.Errorf("blocking issues: %+v", blocking)
			}
			for key, want := range test.want {
				if got := imported.Parameters[key]; !reflect.DeepEqual(got, want) {
					t.Errorf("%s = %#v, want %#v", key, got, want)
				}
			}
			if _, present := imported.Parameters["limit"]; present && imported.Parameters["returnAll"] == true {
				t.Error("a limit was written for a listing that returns all")
			}
			if err := youTubeValidate(t, imported); err != nil {
				t.Errorf("the node refuses what was imported: %v", err)
			}
			exported := exportedLegacyNode(t, result)
			if exported.Type != youTubeN8NType || exported.TypeVersion != 1 {
				t.Errorf("exported as %s@%v", exported.Type, exported.TypeVersion)
			}
			if want := decodeParameters(t, test.parameters); !reflect.DeepEqual(exported.Parameters, want) {
				t.Errorf("exported parameters = %#v\nwant %#v", exported.Parameters, want)
			}
		})
	}
}

// A video update with no category imports as the YouTube node, not a
// placeholder, and says it needs one: YouTube will not take a video's title
// without it. Nothing is invented in its place.
func TestYouTubeVideoUpdateWithoutACategoryBlocksUntilOneIsSet(t *testing.T) {
	t.Parallel()
	for _, parameters := range []string{
		`{"resource":"video","operation":"update","videoId":"v","title":"t","updateFields":{}}`,
		`{"resource":"video","operation":"update","videoId":"v","title":"t","categoryId":""}`,
		`{"resource":"video","operation":"update","videoId":"v","title":"t","categoryId":"= "}`,
	} {
		imported, result := importNode(t, youTubeN8NType, 1, parameters)
		if imported.Type != nodes.YouTubeNodeType {
			t.Errorf("%s: imported as %s, want the YouTube node", parameters, imported.Type)
			continue
		}
		blocking := blockingFor(result, "Legacy")
		if len(blocking) != 1 || blocking[0].Field != "categoryId" || !strings.Contains(blocking[0].Reason, "no category") {
			t.Errorf("%s: blocking = %+v, want one about the category", parameters, blocking)
		}
		if category, present := imported.Parameters["categoryId"]; present && category != "" && !reflect.DeepEqual(category, youTubeExpression(" ")) {
			t.Errorf("%s: a category %#v was invented", parameters, category)
		}
	}
	// An upload needs none.
	if _, result := importNode(t, youTubeN8NType, 1, `{"resource":"video","operation":"upload","title":"t","options":{}}`); len(blockingFor(result, "Legacy")) > 0 {
		t.Errorf("an upload without a category was blocked: %+v", blockingFor(result, "Legacy"))
	}
}

// n8n sends a video's embeddable, public statistics and made-for-kids
// switches only when they are on, so one saved as off changed nothing there.
// The import leaves it out rather than have the native node switch it off.
func TestYouTubeVideoUpdateLeavesOutTheSwitchesN8NNeverSent(t *testing.T) {
	t.Parallel()
	imported, result := importNode(t, youTubeN8NType, 1,
		`{"resource":"video","operation":"update","videoId":"v","title":"t","categoryId":"1",`+
			`"updateFields":{"embeddable":false,"publicStatsViewable":false,"selfDeclaredMadeForKids":true,"notifySubscribers":false}}`)
	if imported.Type != nodes.YouTubeNodeType || len(blockingFor(result, "Legacy")) > 0 {
		t.Fatalf("imported as %s with %+v", imported.Type, blockingFor(result, "Legacy"))
	}
	want := map[string]any{"selfDeclaredMadeForKids": true, "notifySubscribers": false}
	if got := imported.Parameters["updateFields"]; !reflect.DeepEqual(got, want) {
		t.Errorf("updateFields = %#v, want %#v", got, want)
	}
	// An upload sends them either way, so there they stay.
	imported, _ = importNode(t, youTubeN8NType, 1, `{"resource":"video","operation":"upload","title":"t","options":{"embeddable":false}}`)
	if got := imported.Parameters["options"]; !reflect.DeepEqual(got, map[string]any{"embeddable": false}) {
		t.Errorf("upload options = %#v, want embeddable kept off", got)
	}
}

// What the native node does not do arrives as the placeholder, with the
// reason naming it, and goes back out as n8n wrote it.
func TestYouTubeRefusesWhatTheNodeDoesNotDo(t *testing.T) {
	t.Parallel()
	for _, test := range []struct{ parameters, want string }{
		{`{"operation":"update","channelId":"UC1","updateFields":{"brandingSettingsUi":{}}}`, "runs channel: update"},
		{`{"operation":"uploadBanner","channelId":"UC1","binaryProperty":"data"}`, "runs channel: uploadBanner"},
		{`{"resource":"caption","operation":"getAll"}`, "caption resource"},
		{`{"resource":"video","operation":"get","videoId":"v","options":{"maxHeight":100}}`, "sets options.maxHeight"},
		{`{"resource":"video","filters":{"location":"x","topicId":"y"}}`, "sets filters.location, filters.topicId"},
		{`{"resource":"playlist","operation":"update","playlistId":"PL","title":"t","updateFields":{"localizations":{}}}`, "sets updateFields.localizations"},
		{`{"resource":"playlistItem","operation":"add","playlistId":"PL","videoId":"v","options":{"onBehalfOfContentOwnerChannel":"x"}}`, "does not apply to playlistItem: add"},
		{`{"filters":{"mySubscribers":true}}`, "sets filters.mySubscribers"},
	} {
		imported, result := importNode(t, youTubeN8NType, 1, test.parameters)
		if imported.Type != n8n.UnsupportedNodeType {
			t.Errorf("%s: imported as %s, want the placeholder", test.parameters, imported.Type)
			continue
		}
		blocking := blockingFor(result, "Legacy")
		if len(blocking) == 0 || !strings.Contains(blocking[0].Reason, test.want) {
			t.Errorf("%s: blocking = %+v, want a reason naming %q", test.parameters, blocking, test.want)
		}
		if exported := exportedLegacyNode(t, result); exported.Type != youTubeN8NType ||
			!reflect.DeepEqual(exported.Parameters, decodeParameters(t, test.parameters)) {
			t.Errorf("%s: exported as %s %#v", test.parameters, exported.Type, exported.Parameters)
		}
	}
	// A resource or operation only an item settles passes; the node refuses
	// what it does not run per item.
	for _, parameters := range []string{`{"resource":"={{ $json.kind }}"}`, `{"resource":"channel","operation":"={{ $json.op }}"}`} {
		if imported, _ := importNode(t, youTubeN8NType, 1, parameters); imported.Type != nodes.YouTubeNodeType {
			t.Errorf("%s imported as %s", parameters, imported.Type)
		}
	}
}

// A parameter the node does not read is named and dropped.
func TestYouTubeDropsWhatItDoesNotRead(t *testing.T) {
	t.Parallel()
	imported, result := importNode(t, youTubeN8NType, 1, `{"resource":"video","operation":"get","videoId":"v","maxResults":3}`)
	if imported.Type != nodes.YouTubeNodeType {
		t.Fatalf("imported as %s", imported.Type)
	}
	if _, kept := imported.Parameters["maxResults"]; kept {
		t.Error("an unknown parameter was carried")
	}
	var dropped []n8n.ImportIssue
	for _, issue := range result.Unsupported {
		if issue.NodeName == "Legacy" && issue.Severity == n8n.SeverityDropped {
			dropped = append(dropped, issue)
		}
	}
	if len(dropped) != 1 || dropped[0].Field != "maxResults" {
		t.Errorf("dropped = %+v, want maxResults alone", dropped)
	}
}

// A node built here goes out in n8n's shape: expressions with their `=`,
// n8n's defaults left out, and a content owner on a video update, which
// n8n's node does not offer, named.
func TestYouTubeExportWritesN8NsShape(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		parameters map[string]any
		want       map[string]any
		lossy      string
	}{
		{
			parameters: map[string]any{
				"resource": "channel", "operation": "getAll", "part": []any{"*"}, "returnAll": false, "limit": 25,
				"options": map[string]any{"hl": youTubeExpression("{{ $json.language }}")},
			},
			want: map[string]any{"options": map[string]any{"hl": "={{ $json.language }}"}},
		},
		{
			parameters: map[string]any{"resource": "video", "operation": "upload", "title": "Clip", "binaryProperty": "data", "options": map[string]any{}},
			want:       map[string]any{"resource": "video", "operation": "upload", "title": "Clip", "options": map[string]any{}},
		},
		{
			parameters: map[string]any{
				"resource": "video", "operation": "update", "videoId": "v", "title": "t", "categoryId": "1",
				"updateFields": map[string]any{"onBehalfOfContentOwner": "owner"},
			},
			want: map[string]any{
				"resource": "video", "operation": "update", "videoId": "v", "title": "t", "categoryId": "1",
				"updateFields": map[string]any{"onBehalfOfContentOwner": "owner"},
			},
			lossy: "updateFields.onBehalfOfContentOwner",
		},
		{
			parameters: map[string]any{
				"resource": "video", "operation": "update", "videoId": "v", "title": "t", "categoryId": "1",
				"updateFields": map[string]any{"embeddable": false},
			},
			want: map[string]any{
				"resource": "video", "operation": "update", "videoId": "v", "title": "t", "categoryId": "1",
				"updateFields": map[string]any{"embeddable": false},
			},
			lossy: "updateFields.embeddable",
		},
	} {
		document := workflow.Document{
			SchemaVersion: workflow.CurrentSchemaVersion, ID: "wf", Name: "Built here", Settings: map[string]any{},
			Nodes:       []workflow.Node{{ID: "yt", Name: "Tube", Type: nodes.YouTubeNodeType, TypeVersion: workflow.V(1), Parameters: test.parameters}},
			Connections: []workflow.Connection{},
		}
		exported, err := n8n.Export(document, registry(t))
		if err != nil {
			t.Fatalf("Export() error = %v", err)
		}
		got := exported.Document.Nodes[0]
		if got.Type != youTubeN8NType || got.TypeVersion != 1 || !reflect.DeepEqual(got.Parameters, test.want) {
			t.Errorf("exported %s@%v %#v\nwant %#v", got.Type, got.TypeVersion, got.Parameters, test.want)
		}
		var fields []string
		for _, issue := range exported.Lossy {
			if issue.NodeName == "Tube" {
				fields = append(fields, issue.Field)
			}
		}
		if test.lossy == "" && len(fields) > 0 || test.lossy != "" && (len(fields) != 1 || fields[0] != test.lossy) {
			t.Errorf("%v: export issues on %v, want %q", test.parameters, fields, test.lossy)
		}
	}
}

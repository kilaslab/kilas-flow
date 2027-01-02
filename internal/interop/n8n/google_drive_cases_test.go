package n8n_test

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

const officeFormat = "application/vnd.openxmlformats-officedocument."

func driveFormats(docs, sheets, slides, drawings string) map[string]any {
	return map[string]any{"googleFileConversion": map[string]any{"conversion": map[string]any{
		"docsToFormat": docs, "sheetsToFormat": sheets, "slidesToFormat": slides, "drawingsToFormat": drawings,
	}}}
}

// What an imported step does without a word about it in the file, and the
// settings that n8n's versions keep elsewhere. back is how it goes out again,
// where that is not how it came.
func TestGoogleDriveImportsEachOperationAsN8nRunsIt(t *testing.T) {
	t.Parallel()
	word, excel, slides := officeFormat+"wordprocessingml.document", officeFormat+"spreadsheetml.sheet", officeFormat+"presentationml.presentation"
	for name, test := range map[string]struct {
		version        float64
		parameters     string
		want           map[string]any
		dropped, block string
		back           string
	}{
		"a download without a format": {version: 3, parameters: `{"operation":"download","fileId":{"__rl":true,"mode":"id","value":"X"}}`,
			want: map[string]any{"options": driveFormats(word, excel, slides, "image/jpeg")},
			back: `{"fileId":{"__rl":true,"mode":"id","value":"X"},"operation":"download","options":{}}`},
		"a download with one of them": {version: 3, parameters: `{"operation":"download","options":{"fileName":"a","googleFileConversion":{"conversion":{"docsToFormat":"text/markdown"}}}}`,
			want: map[string]any{"options": map[string]any{"fileName": "a", "googleFileConversion": driveFormats("text/markdown", excel, slides, "image/jpeg")["googleFileConversion"]}},
			back: `{"operation":"download","options":{"fileName":"a","googleFileConversion":{"conversion":{"docsToFormat":"text/markdown"}}}}`},
		"version 2, a spreadsheet": {version: 2, parameters: `{"operation":"download","authentication":"oAuth2"}`,
			want: map[string]any{"options": driveFormats(word, "application/x-vnd.oasis.opendocument.spreadsheet", slides, "image/jpeg")}, back: "-"},
		"a search of every drive": {version: 3, parameters: `{"resource":"fileFolder","queryString":"nota","filter":{}}`,
			want: map[string]any{"corpora": "allDrives", "filter": map[string]any{"includeTrashed": true}, "searchMethod": "name"},
			back: `{"filter":{"includeTrashed":true},"queryString":"nota","resource":"fileFolder","searchMethod":"name"}`},
		"a search with a filter": {version: 3, parameters: `{"resource":"fileFolder","searchMethod":"query","queryString":"starred = true","filter":{"whatToSearch":"files"}}`,
			want: map[string]any{"corpora": "allDrives", "filter": map[string]any{"whatToSearch": "files"}}},
		"a search of My Drive's root": {version: 3, parameters: `{"resource":"fileFolder","searchMethod":"query","queryString":"starred = true","filter":{"folderId":{"__rl":true,"mode":"list","value":"root"}}}`,
			want: map[string]any{"corpora": nil}},
		"a search of one drive": {version: 3, parameters: `{"resource":"fileFolder","searchMethod":"query","queryString":"starred = true","filter":{"driveId":{"__rl":true,"mode":"list","value":"0AToko"}}}`,
			want: map[string]any{"corpora": nil}},
		"a shared drive's new name": {version: 3, parameters: `{"resource":"drive","operation":"update","driveId":{"__rl":true,"mode":"id","value":"0AToko"},"options":{"name":"={{ $json.nama }}","restrictions":{"driveMembersOnly":true}}}`,
			want: map[string]any{"name": driveExpression("{{ $json.nama }}"), "options": map[string]any{"restrictions": map[string]any{"driveMembersOnly": true}}},
			back: `{"driveId":{"__rl":true,"mode":"id","value":"0AToko"},"operation":"update","options":{"name":"={{ $json.nama }}","restrictions":{"driveMembersOnly":true}},"resource":"drive"}`},
		"a shared drive's output-only settings": {version: 3, parameters: `{"resource":"drive","name":"Toko","options":{"capabilities":{"canRename":true},"colorRgb":"#16a765"}}`,
			want: map[string]any{"options": map[string]any{"colorRgb": "#16a765"}}, dropped: "options.capabilities", back: "-"},
		"every field of an upload": {version: 3, parameters: `{"name":"a","options":{"simplifyOutput":false}}`,
			want: map[string]any{"options": map[string]any{"fields": []any{"*"}}}},
		"a few fields of a folder": {version: 3, parameters: `{"resource":"folder","name":"a","options":{"simplifyOutput":true,"folderColorRgb":"#16a765"}}`,
			want: map[string]any{"options": map[string]any{"folderColorRgb": "#16a765"}}, back: `{"name":"a","options":{"folderColorRgb":"#16a765"},"resource":"folder"}`},
		"version 2, a copy": {version: 2, parameters: `{"operation":"copy","fileId":{"__rl":true,"mode":"id","value":"X"},"options":{"name":"=Nota {{ $json.no }}","parents":["F"]}}`,
			want: map[string]any{"name": driveExpression("Nota {{ $json.no }}"), "folderId": "F"}, back: "-"},
		"version 2, a copy beside it": {version: 2, parameters: `{"operation":"copy","options":{"name":"Nota"}}`, want: map[string]any{"name": "Nota", "folderId": nil}, back: "-"},
		"version 1, a folder in one":  {version: 1, parameters: `{"resource":"folder","operation":"create","name":"a","options":{"parents":["F"]}}`, want: map[string]any{"folderId": "F"}, back: "-"},
		"version 2, an update": {version: 2, parameters: `{"operation":"update","fileId":{"__rl":true,"mode":"id","value":"X"},"updateFields":{"fileName":"b.txt","trashed":true,"parentId":"F"}}`,
			want: map[string]any{"name": "b.txt", "options": map[string]any{"trashed": true}, "updateFields": nil}, dropped: "updateFields.parentId", back: "-"},
		"version 2, a list by text": {version: 2, parameters: `{"operation":"list","useQueryString":true,"queryString":"name = 'a'","options":{"corpora":"allDrives"}}`,
			want: map[string]any{"queryString": "name = 'a'", "searchMethod": "query", "filter": map[string]any{"includeTrashed": true}, "limit": 50.0}, back: "-"},
		"version 2, a list by a name": {version: 2, parameters: `{"operation":"list","queryFilters":{"name":[{"operation":"contains","value":"={{ $json.nama }}"}],"mimeType":[{"mimeType":"application/vnd.google-apps.folder"},{"mimeType":"custom","customMimeType":"application/pdf"}]}}`,
			want: map[string]any{"searchMethod": "name", "queryString": driveExpression("{{ $json.nama }}"),
				"filter": map[string]any{"includeTrashed": true, "fileTypes": []any{"application/vnd.google-apps.folder", "application/pdf"}}}, back: "-"},
		"version 2, a list by several names": {version: 2, parameters: `{"operation":"list","queryFilters":{"name":[{"operation":"is","value":"Jum'at"},{"operation":"isNot","value":"b"},{"value":"c"}]}}`,
			want: map[string]any{"searchMethod": "query", "queryString": `name = 'Jum\'at' or name != 'b' or name contains 'c'`}, back: "-"},
		"version 2, a list by a whole name from the item": {version: 2, parameters: `{"operation":"list","queryFilters":{"name":[{"operation":"is","value":"={{ $json.nama }}"}]}}`,
			want: map[string]any{"queryString": nil}, block: "queryFilters", back: "-"},
		"version 1, a list of everything": {version: 1, parameters: `{"operation":"list"}`,
			want: map[string]any{"queryString": nil, "filter": map[string]any{"includeTrashed": true}}, back: "-"},
	} {
		t.Run(name, func(t *testing.T) {
			imported, result := importNode(t, "n8n-nodes-base.googleDrive", test.version, test.parameters)
			if imported.Type != n8n.GoogleDriveNodeType {
				t.Fatalf("imported as %s", imported.Type)
			}
			for key, want := range test.want {
				if got := imported.Parameters[key]; !reflect.DeepEqual(got, want) && (want != nil || got != nil) {
					t.Errorf("%s = %#v\nwant %#v", key, got, want)
				}
			}
			said := map[string]n8n.IssueSeverity{}
			for _, issue := range result.Unsupported {
				if issue.NodeName == "Legacy" && issue.Field != "credentials" {
					said[issue.Field] = issue.Severity
				}
			}
			want := map[string]n8n.IssueSeverity{}
			if test.dropped != "" {
				want[test.dropped] = n8n.SeverityDropped
			}
			if test.block != "" {
				want[test.block] = n8n.SeverityBlocking
			}
			if !reflect.DeepEqual(said, want) {
				t.Errorf("reported %v, want %v", said, want)
			}
			if test.back == "-" {
				return
			}
			if test.back == "" {
				test.back = test.parameters
			}
			got, _ := json.Marshal(exportedLegacyNode(t, result).Parameters)
			var gone, came any
			_ = json.Unmarshal(got, &gone)
			if err := json.Unmarshal([]byte(test.back), &came); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(gone, came) {
				t.Errorf("went back as %s\nwant        %s", got, test.back)
			}
		})
	}
}

// A download made here gives a PDF without a word about it, where n8n gives an
// Office file.
func TestGoogleDriveExportsItsPDFs(t *testing.T) {
	t.Parallel()
	exported, err := n8n.Export(workflow.Document{SchemaVersion: 1, Name: "x", Nodes: []workflow.Node{{
		ID: "d", Name: "D", Type: n8n.GoogleDriveNodeType, TypeVersion: workflow.V(1),
		Parameters: map[string]any{"operation": "download", "fileId": "X", "options": map[string]any{
			"googleFileConversion": map[string]any{"conversion": map[string]any{"sheetsToFormat": officeFormat + "spreadsheetml.sheet"}},
		}},
	}}}, registry(t))
	if err != nil {
		t.Fatal(err)
	}
	got, _ := json.Marshal(exported.Document.Nodes[0].Parameters["options"])
	if want := `{"googleFileConversion":{"conversion":{"docsToFormat":"application/pdf","drawingsToFormat":"application/pdf","slidesToFormat":"application/pdf"}}}`; string(got) != want {
		t.Errorf("options = %s\nwant      %s", got, want)
	}
}

// Get's next occurrence comes over from n8n 1.3, on the node and on its tool.
func TestGoogleCalendarImportsTheNextOccurrence(t *testing.T) {
	t.Parallel()
	imported, result := importNode(t, "n8n-nodes-base.googleCalendar", 1.3,
		`{"operation":"get","calendar":{"__rl":true,"mode":"id","value":"toko@example.test"},"eventId":"senam","options":{"returnNextInstance":true}}`)
	if options, _ := imported.Parameters["options"].(map[string]any); options["returnNextInstance"] != true {
		t.Fatalf("imported as %s with %v; %v", imported.Type, imported.Parameters, result.Unsupported)
	}
	if options, _ := exportedLegacyNode(t, result).Parameters["options"].(map[string]any); options["returnNextInstance"] != true {
		t.Errorf("went back with %v", options)
	}
	for _, issue := range result.Unsupported {
		if strings.Contains(issue.Field, "options") {
			t.Errorf("reported %+v", issue)
		}
	}
}

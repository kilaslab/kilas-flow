package n8n_test

import (
	"strings"
	"testing"
)

// In n8n a string is an expression only with a leading `=`: one without {{ }} says
// its own text, and {{ }} without the `=` is text. Both occur in published
// templates, and both decide what an API is asked for.
func TestAnEqualsSignAloneDecidesWhatIsAnExpression(t *testing.T) {
	t.Parallel()
	drive, _ := importNode(t, "n8n-nodes-base.googleDrive", 3,
		`{"resource":"fileFolder","filter":{"folderId":{"__rl":true,"mode":"id","value":"=1AbC"}},"options":{"fields":["id"]}}`)
	filter, _ := drive.Parameters["filter"].(map[string]any)
	if folder, _ := filter["folderId"].(map[string]any); folder["value"] != "1AbC" {
		t.Errorf("folder = %v, want the id without the =", folder)
	}
	drive, _ = importNode(t, "n8n-nodes-base.googleDrive", 3, `{"operation":"download","fileId":{"__rl":true,"mode":"url","value":"={{ $json.link }}"}}`)
	if file, _ := drive.Parameters["fileId"].(map[string]any); file["value"] != "={{ $json.link }}" {
		t.Errorf("file = %v, want its template kept", file)
	}

	sheets, result := importNode(t, "n8n-nodes-base.googleSheets", 4.5,
		`{"operation":"append","documentId":{"__rl":true,"mode":"id","value":"1AbC"},"sheetName":{"__rl":true,"mode":"list","value":"gid=0"},`+
			`"columns":{"mappingMode":"defineBelow","matchingColumns":[],"schema":[],"value":{"Link":"{{ $('Gone').item.json.x }}","Title":"={{ $json.title }}","State":"DONE"}}}`)
	columns, _ := sheets.Parameters["columns"].(map[string]any)
	values, _ := columns["value"].(map[string]any)
	link, _ := values["Link"].(map[string]any)
	if link["value"] != `{{ "{{ $('Gone').item.json.x }}" }}` || values["State"] != "DONE" {
		t.Errorf("values = %v, want the text kept as text", values)
	}
	found := false
	for _, issue := range result.Unsupported {
		found = found || issue.Field == "columns" && strings.Contains(issue.Reason, "not set to be an expression")
	}
	if !found {
		t.Errorf("the import does not say so: %+v", result.Unsupported)
	}
}

package nodes_test

import (
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// n8n takes a link wherever Drive wants an id, and the link may come from the data:
// a listed file's webViewLink, kept in a sheet until a later step downloads it.
func TestGoogleDriveTakesALinkForAnID(t *testing.T) {
	link := func(value any) map[string]any { return map[string]any{"__rl": true, "mode": "url", "value": value} }
	for name, value := range map[string]any{
		"a file's link":     link("https://drive.google.com/file/d/1aB_c-9/view?usp=drivesdk"),
		"one from the data": link("={{ $json.link }}"),
		"a document's":      link("https://docs.google.com/document/d/1aB_c-9/edit#heading=h.1"),
		"an older one":      link("https://drive.google.com/open?usp=x&id=1aB_c-9"),
		"the id itself":     "1aB_c-9",
	} {
		t.Run(name, func(t *testing.T) {
			fake := newFakeDrive(t, map[string]string{"GET /drive/v3/files/1aB_c-9": `{"id":"1aB_c-9","name":"clip.mp4","mimeType":"video/mp4"}`})
			output := fake.run(t, map[string]any{"operation": "download", "fileId": value, "options": map[string]any{"binaryPropertyName": "clip"}},
				workflow.Item{JSON: map[string]any{"link": "https://drive.google.com/file/d/1aB_c-9/view"}}, binaryStore(t))
			if _, stored := output[0][0].Binary["clip"]; !stored {
				t.Errorf("the file is not in the field its options name: %v", output[0][0].Binary)
			}
		})
	}
	fake := newFakeDrive(t, map[string]string{"GET /drive/v3/files": `{"files":[]}`})
	fake.run(t, map[string]any{"resource": "fileFolder", "operation": "search", "filter": map[string]any{"folderId": link("https://drive.google.com/drive/folders/1Folder?usp=sharing")}},
		workflow.Item{JSON: map[string]any{}}, nil)
	if query := fake.lastCall(t).query.Get("q"); !strings.HasPrefix(query, "'1Folder' in parents") {
		t.Errorf("q = %q, want the folder of the link", query)
	}
}

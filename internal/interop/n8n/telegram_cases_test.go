package n8n_test

import "testing"

// What n8n keeps among the additional fields of a file or a message that must
// not travel on arrives in the node, and goes back.
func TestTelegramFileAndProtectionOptionsImportAndExport(t *testing.T) {
	t.Parallel()

	const fields = `{"protect_content":true,"fileName":"nota.mp3","duration":185,"performer":"Gamelan","title":"Lancaran","width":320,"height":240}`
	node, result := importNode(t, "n8n-nodes-base.telegram", 1.2, `{"operation":"sendAudio","chatId":"1","binaryData":true,"additionalFields":`+fields+`}`)
	for key, want := range map[string]any{
		"protectContent": true, "fileName": "nota.mp3", "duration": 185.0, "performer": "Gamelan", "trackTitle": "Lancaran", "width": 320.0, "height": 240.0,
	} {
		if node.Parameters[key] != want {
			t.Errorf("%s = %v, want %v", key, node.Parameters[key], want)
		}
	}
	if len(result.Unsupported) != 0 {
		t.Errorf("reported %+v", result.Unsupported)
	}
	if back := asJSON(t, exportedLegacyNode(t, result).Parameters["additionalFields"]); back != `{"duration":185,"fileName":"nota.mp3","height":240,"performer":"Gamelan","protect_content":true,"title":"Lancaran","width":320}` {
		t.Errorf("exported with %s", back)
	}
}

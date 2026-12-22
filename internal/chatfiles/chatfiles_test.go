package chatfiles_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/chatfiles"
)

// Strip takes the contents out of an old input and touches nothing else, and
// leaves every input that holds none exactly as it was written.
func TestStripServesAnOldInputWithoutItsFiles(t *testing.T) {
	t.Parallel()
	old := `{"chatInput":"hi","n":12345678901234567890,"$chatFiles":[{"fileName":"a.txt","mimeType":"text/plain","data":"c2VjcmV0"}]}`
	served := string(chatfiles.Strip(json.RawMessage(old)))
	if strings.Contains(served, "c2VjcmV0") || !strings.Contains(served, `"a.txt"`) || !strings.Contains(served, "12345678901234567890") {
		t.Errorf("Strip() = %s, want the file named, its contents gone and the number as written", served)
	}
	for _, input := range []string{
		``, `null`, `not json`, `[1]`, `{"data":"kept"}`,
		`{ "$chatFiles": [{"fileName":"a.txt","id":"bin_1"}] }`,
		`{"$chatFiles":"text"}`, `{"note":"$chatFiles","data":"kept"}`,
	} {
		if served := string(chatfiles.Strip(json.RawMessage(input))); served != input {
			t.Errorf("Strip(%s) = %s, want it unchanged", input, served)
		}
	}
}

// Only a list this package can read is copied for a retry: a workflow whose
// own webhook takes a body with this key is retried as it always was.
func TestCarriedTakesOnlyALikelyFileList(t *testing.T) {
	t.Parallel()
	for input, want := range map[string]bool{
		`{"$chatFiles":[{"fileName":"a","id":"bin_1"}]}`:     true,
		`{"$chatFiles":[{"fileName":"a","data":""}]}`:        true,
		`{"$chatFiles":[{"fileName":"a","id":"bin_1"},"b"]}`: false,
		`{"$chatFiles":[{"fileName":"a","data":"%%%"}]}`:     false,
		`{"$chatFiles":[]}`:                                            false,
		`{"$chatFiles":{"id":"bin_1"}}`:                                false,
		`{"body":{"$chatFiles":[{"fileName":"nested","id":"bin_1"}]}}`: false,
	} {
		if got := chatfiles.Carried(json.RawMessage(input)); got != want {
			t.Errorf("Carried(%s) = %v, want %v", input, got, want)
		}
	}
}

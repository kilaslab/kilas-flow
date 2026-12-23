package n8n_test

import (
	"os"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
)

// TestMigrationGuideNamesEveryMappedType fails when an n8n type the importer
// maps has no row in a table of the n8n nodes reference page, so a new mapping cannot
// ship without the page readers check before they import.
func TestMigrationGuideNamesEveryMappedType(t *testing.T) {
	const guide = "../../../docs/src/content/docs/reference/n8n-nodes.md"
	page, err := os.ReadFile(guide)
	if err != nil {
		t.Fatal(err)
	}
	var rows strings.Builder
	for _, line := range strings.Split(string(page), "\n") {
		if strings.HasPrefix(line, "|") {
			rows.WriteString(line)
		}
	}
	for _, pair := range n8n.SupportedMappings() {
		source, target, _ := strings.Cut(pair, " ↔ ")
		if !strings.Contains(rows.String(), "`"+source+"`") {
			t.Errorf("the importer maps %s onto %s, but no table in %s names it: add a row", source, target, guide)
		}
	}
}

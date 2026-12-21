package templates

import (
	"fmt"
	"os"
	"sort"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
)

// TestDiagnoseShapes prints, for each template, the blocking import issues:
// the n8n node type, the field and the importer's own reason with node names
// replaced by their types. Only ids, type names and importer text are printed.
func TestDiagnoseShapes(t *testing.T) {
	if os.Getenv("KF_DIAG") == "" || !available() {
		t.Skip("diagnostic")
	}
	catalog := shippedCatalog(t)
	for _, current := range loadFixtures(t) {
		imported, err := n8n.Import(current.payload, catalog)
		if err != nil {
			fmt.Printf("DIAG %d error %.160s\n", current.Template, err)
			continue
		}
		typeByName := map[string]string{}
		names := []string{}
		for _, node := range current.Nodes {
			typeByName[node.Name] = node.Type
			names = append(names, node.Name)
		}
		sort.Slice(names, func(i, j int) bool { return len(names[i]) > len(names[j]) })
		for _, issue := range imported.Unsupported {
			if issue.Severity != n8n.SeverityBlocking {
				continue
			}
			message := issue.Reason
			for _, name := range names {
				message = strings.ReplaceAll(message, fmt.Sprintf("%q", name), "<"+typeByName[name]+">")
			}
			fmt.Printf("DIAG %d %s@%v [%s] %.240s\n", current.Template, issue.Type, issue.TypeVersion, issue.Field, message)
		}
	}
}

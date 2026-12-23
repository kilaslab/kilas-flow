// Command n8n-mappings prints, as JSON, the n8n node types each KilasFlow node
// type imports from. The importer owns that table and the HTTP API does not
// serve it, so this is how scripts/generate-node-catalogue.mjs reads it.
package main

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
)

func main() {
	byKilasType := map[string][]string{}
	for _, pair := range n8n.SupportedMappings() {
		n8nType, kilasType, found := strings.Cut(pair, " ↔ ")
		if !found {
			fmt.Fprintf(os.Stderr, "n8n-mappings: %q is not a pair\n", pair)
			os.Exit(1)
		}
		byKilasType[kilasType] = append(byKilasType[kilasType], n8nType)
	}
	if err := json.NewEncoder(os.Stdout).Encode(byKilasType); err != nil {
		fmt.Fprintln(os.Stderr, "n8n-mappings:", err)
		os.Exit(1)
	}
}

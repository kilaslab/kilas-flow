package templates

import (
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
)

// TestExplainBlockers prints, for blocking issues on the n8n types named in
// EXPLAIN (comma separated), the importer's own reason and the shape of what
// fed the node: edge kinds and source node types. No template text is printed
// beyond node types, parameter keys and short enum values.
func TestExplainBlockers(t *testing.T) {
	wanted := strings.TrimSpace(os.Getenv("EXPLAIN"))
	if wanted == "" || !available() {
		t.Skip("EXPLAIN unset or no corpus")
	}
	types := map[string]bool{}
	for _, name := range strings.Split(wanted, ",") {
		types[strings.TrimSpace(name)] = true
	}
	catalog := shippedCatalog(t)
	for _, current := range loadFixtures(t) {
		var raw struct {
			Nodes       []map[string]any          `json:"nodes"`
			Connections map[string]map[string]any `json:"connections"`
		}
		_ = json.Unmarshal(current.payload, &raw)
		typeByName := map[string]string{}
		paramsByName := map[string]map[string]any{}
		for _, node := range raw.Nodes {
			name, _ := node["name"].(string)
			typ, _ := node["type"].(string)
			typeByName[name] = typ
			paramsByName[name], _ = node["parameters"].(map[string]any)
		}
		incoming := map[string][]string{}
		outgoing := map[string][]string{}
		for from, kinds := range raw.Connections {
			for kind, lists := range kinds {
				outputs, _ := lists.([]any)
				for index, list := range outputs {
					targets, _ := list.([]any)
					for _, target := range targets {
						entry, _ := target.(map[string]any)
						to, _ := entry["node"].(string)
						toKind, _ := entry["type"].(string)
						incoming[to] = append(incoming[to], fmt.Sprintf("%s[%d]->%s from %s", kind, index, toKind, typeByName[from]))
						outgoing[from] = append(outgoing[from], fmt.Sprintf("%s[%d]->%s to %s", kind, index, toKind, typeByName[to]))
					}
				}
			}
		}
		for _, node := range raw.Nodes {
			typ, _ := node["type"].(string)
			if !types[typ] {
				continue
			}
			params, _ := node["parameters"].(map[string]any)
			creds, _ := node["credentials"].(map[string]any)
			credKeys := make([]string, 0)
			for k := range creds {
				credKeys = append(credKeys, k)
			}
			sort.Strings(credKeys)
			t.Logf("SHAPE template=%d type=%s v=%v params=%v creds=%v", current.Template, typ, node["typeVersion"], shapeOf(params), credKeys)
		}
		imported, err := n8n.Import(current.payload, catalog)
		if err != nil {
			continue
		}
		for _, issue := range imported.Unsupported {
			if issue.Severity != n8n.SeverityBlocking || !types[typeByName[issue.NodeName]] || issue.Field == "credentials" {
				continue
			}
			sort.Strings(incoming[issue.NodeName])
			sort.Strings(outgoing[issue.NodeName])
			params := paramsByName[issue.NodeName]
			shape := map[string]string{}
			for key, value := range params {
				switch v := value.(type) {
				case string:
					if len(v) <= 40 && !strings.ContainsAny(v, " \n{") {
						shape[key] = v
					} else {
						shape[key] = "string"
					}
				case bool:
					shape[key] = fmt.Sprint(v)
				case float64:
					shape[key] = fmt.Sprint(v)
				case map[string]any:
					keys := make([]string, 0, len(v))
					for k, inner := range v {
						if s, ok := inner.(string); ok && len(s) <= 30 && !strings.ContainsAny(s, " \n{") {
							keys = append(keys, k+"="+s)
						} else {
							keys = append(keys, k)
						}
					}
					sort.Strings(keys)
					shape[key] = "{" + strings.Join(keys, ",") + "}"
				default:
					shape[key] = fmt.Sprintf("%T", v)
				}
			}
			t.Logf("EXPLAIN template=%d type=%s field=%s\n  reason=%s\n  params=%v\n  in=%v\n  out=%v",
				current.Template, typeByName[issue.NodeName], issue.Field, oneLine(issue.Reason), shape,
				incoming[issue.NodeName], outgoing[issue.NodeName])
		}
	}
}

func shapeOf(params map[string]any) map[string]string {
	shape := map[string]string{}
	for key, value := range params {
		switch v := value.(type) {
		case string:
			if len(v) <= 40 && !strings.ContainsAny(v, " \n{") {
				shape[key] = v
			} else {
				shape[key] = "string"
			}
		case bool:
			shape[key] = fmt.Sprint(v)
		case float64:
			shape[key] = fmt.Sprint(v)
		case map[string]any:
			keys := make([]string, 0, len(v))
			for k, inner := range v {
				if s, ok := inner.(string); ok && len(s) <= 30 && !strings.ContainsAny(s, " \n{") {
					keys = append(keys, k+"="+s)
				} else if m, ok := inner.(map[string]any); ok {
					sub := make([]string, 0, len(m))
					for kk := range m {
						sub = append(sub, kk)
					}
					sort.Strings(sub)
					keys = append(keys, k+"{"+strings.Join(sub, ",")+"}")
				} else {
					keys = append(keys, k)
				}
			}
			sort.Strings(keys)
			shape[key] = "{" + strings.Join(keys, ",") + "}"
		default:
			shape[key] = fmt.Sprintf("%T", v)
		}
	}
	return shape
}

package templates

import (
	"encoding/json"
	"regexp"
	"fmt"
	"os"
	"sort"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// TestDiagnoseShapes prints, for each template, the n8n node types on its
// refused loops and the option values behind a few blockers. Only template
// ids, node type names and option values are printed.
func TestDiagnoseShapes(t *testing.T) {
	if os.Getenv("KF_DIAG") == "" || !available() {
		t.Skip("diagnostic")
	}
	catalog := shippedCatalog(t)
	for _, current := range loadFixtures(t) {
		imported, err := n8n.Import(current.payload, catalog)
		if err != nil {
			continue
		}
		typeByName := map[string]string{}
		for _, node := range current.Nodes {
			typeByName[node.Name] = node.Type
		}
		typeByID := map[string]string{}
		for _, node := range imported.Document.Nodes {
			typeByID[node.ID] = typeByName[node.Name]
		}
		short := func(nodeType string) string {
			if index := strings.LastIndex(nodeType, "."); index >= 0 {
				return nodeType[index+1:]
			}
			return nodeType
		}
		for _, cycle := range workflow.IllegalCycles(imported.Document, catalog) {
			path := []string{}
			for _, id := range cycle {
				path = append(path, short(typeByID[id]))
			}
			fmt.Printf("DIAG %d cycle %s\n", current.Template, strings.Join(path, ">"))
		}
		for _, issue := range imported.Unsupported {
			if issue.Severity != n8n.SeverityBlocking {
				continue
			}
			if issue.Field == "topology" {
				message := issue.Reason
				names := []string{}
				for name := range typeByName {
					names = append(names, name)
				}
				sort.Slice(names, func(i, j int) bool { return len(names[i]) > len(names[j]) })
				for _, name := range names {
					message = strings.ReplaceAll(message, fmt.Sprintf("%q", name), "<"+short(typeByName[name])+">")
				}
				if index := strings.Index(message, ". Run and activate"); index > 0 {
					message = message[:index]
				}
				fmt.Printf("DIAG %d topology %.220s\n", current.Template, message)
				if issue.NodeName != "" {
					var wf struct {
						Connections map[string]map[string][][]struct {
							Node string `json:"node"`
							Type string `json:"type"`
						} `json:"connections"`
					}
					_ = json.Unmarshal(current.payload, &wf)
					for kind, slots := range wf.Connections[issue.NodeName] {
						for _, targets := range slots {
							for _, target := range targets {
								fmt.Printf("DIAG %d   out %s -> %s (%s)\n", current.Template, kind, short(typeByName[target.Node]), target.Type)
							}
						}
					}
					for sourceName, kinds := range wf.Connections {
						for kind, slots := range kinds {
							for _, targets := range slots {
								for _, target := range targets {
									if target.Node == issue.NodeName {
										fmt.Printf("DIAG %d   in %s <- %s\n", current.Template, kind, short(typeByName[sourceName]))
									}
								}
							}
						}
					}
					for _, node := range imported.Document.Nodes {
						if node.Name == issue.NodeName {
							fmt.Printf("DIAG %d   imported as %s disabled=%v\n", current.Template, node.Type, node.Disabled)
						}
					}
				}
			}
		}
		var envelope map[string]any
		_ = json.Unmarshal(current.payload, &envelope)
		keys := []string{}
		for key := range envelope {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		workflowID := ""
		if inner, ok := envelope["workflow"].(map[string]any); ok {
			workflowID, _ = inner["id"].(string)
			innerKeys := []string{}
			for key := range inner {
				innerKeys = append(innerKeys, key)
			}
			sort.Strings(innerKeys)
			keys = append(keys, "workflow:"+strings.Join(innerKeys, ","))
		}
		if id, ok := envelope["id"].(string); ok && workflowID == "" {
			workflowID = id
		}
		hasTrigger := false
		for _, node := range current.Nodes {
			if node.Type == "n8n-nodes-base.executeWorkflowTrigger" {
				hasTrigger = true
			}
		}
		quoted := regexp.MustCompile(`"[^"]*"|“[^”]*”`)
		for _, issue := range imported.Unsupported {
			if issue.Severity != n8n.SeverityBlocking || issue.Field == "credentials" || issue.Field == "topology" {
				continue
			}
			switch short(typeByName[issue.NodeName]) {
			case "httpRequest", "chainSummarization", "code", "executeWorkflow", "toolWorkflow", "agent", "gmail", "set", "if", "form", "telegram", "extractFromFile", "googleSheets", "mcpClientTool":
				fmt.Printf("DIAG %d issue %s %s %.140s\n", current.Template, short(typeByName[issue.NodeName]), issue.Field, quoted.ReplaceAllString(issue.Reason, "<q>"))
			}
		}
		for _, node := range current.Nodes {
			switch node.Type {
			case "@n8n/n8n-nodes-langchain.toolWorkflow", "n8n-nodes-base.executeWorkflow":
				mode := ""
				if reference, ok := node.Parameters["workflowId"].(map[string]any); ok {
					mode, _ = reference["mode"].(string)
					if cached, ok := reference["cachedResultUrl"].(string); ok && cached != "" {
						mode += "+cachedUrl"
					}
				} else if value, ok := node.Parameters["workflowId"].(string); ok {
					mode = "string"
					if strings.HasPrefix(value, "=") {
						mode = "expression"
					}
				}
				source, _ := node.Parameters["source"].(string)
				_, inputs := node.Parameters["workflowInputs"]
				value := ""
				if reference, ok := node.Parameters["workflowId"].(map[string]any); ok {
					value = fmt.Sprint(reference["value"])
				} else {
					value = fmt.Sprint(node.Parameters["workflowId"])
				}
				fmt.Printf("DIAG %d subworkflow %s v%s source=%s idmode=%s inputs=%v trigger=%v selfID=%v haveID=%v keys=%s\n", current.Template, short(node.Type), node.TypeVersion, source, mode, inputs, hasTrigger, workflowID != "" && strings.Contains(value, workflowID), workflowID != "", strings.Join(keys, ","))
			case "n8n-nodes-base.spreadsheetFile", "n8n-nodes-base.telegram", "n8n-nodes-base.gmail", "n8n-nodes-base.form":
				keys := []string{}
				for key, value := range node.Parameters {
					if text, ok := value.(string); ok && len(text) <= 24 && !strings.HasPrefix(text, "=") && (key == "operation" || key == "fileFormat" || key == "resource" || key == "responseType" || key == "respondWith" || key == "defineForm") {
						keys = append(keys, key+"="+text)
					} else {
						keys = append(keys, key)
					}
				}
				sort.Strings(keys)
				if options, ok := node.Parameters["options"].(map[string]any); ok {
					for key := range options {
						keys = append(keys, "options."+key)
					}
				}
				fmt.Printf("DIAG %d shape %s v%s %s\n", current.Template, short(node.Type), node.TypeVersion, strings.Join(keys, " "))
			case "n8n-nodes-base.httpRequest":
				auth, _ := node.Parameters["authentication"].(string)
				predefined, _ := node.Parameters["nodeCredentialType"].(string)
				generic, _ := node.Parameters["genericAuthType"].(string)
				if auth != "" && auth != "none" {
					fmt.Printf("DIAG %d http v%s auth=%s predefined=%s generic=%s creds=%v\n", current.Template, node.TypeVersion, auth, predefined, generic, node.Credentials)
				}
			}
		}
	}
}

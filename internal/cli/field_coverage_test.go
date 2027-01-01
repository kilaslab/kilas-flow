package cli

import (
	"encoding/json"
	"flag"
	"io"
	"net/http"
	"slices"
	"sort"
	"strings"
	"testing"
	"unicode"
)

// fieldByAnotherName are the fields a verb takes under another name: in a flag
// named otherwise, or as a positional argument. A flag is written with its
// dashes, and an argument as the verb declares it.
var fieldByAnotherName = map[string]string{
	"add-datastore-column.name":                  "column name",
	"add-datastore-column.options":               "--option",
	"count-datastore-rows.columnName":            "--where",
	"count-datastore-rows.condition":             "--where",
	"count-datastore-rows.value":                 "--where",
	"convert-workflow-fragment.workflow":         "--file",
	"create-api-key.scopes":                      "--scope",
	"create-api-key.workflowId":                  "--workflow",
	"create-datastore.name":                      "datastore name",
	"create-endpoint-key.endpoints":              "--endpoint",
	"create-endpoint-key.rateLimitPerMinute":     "--rate-limit",
	"create-schedule.nodeId":                     "--node",
	"create-schedule.workflowId":                 "workflow id",
	"create-tenant.id":                           "new tenant id",
	"create-variable.key":                        "variable key",
	"eval-expression.expression":                 "expression",
	"eval-expression.nodeId":                     "--node",
	"export-datastore-rows.includeSystemColumns": "--system-columns",
	"get-execution.data":                         "--no-data",
	"get-execution.maxDataBytes":                 "--max-data",
	"import-workflow.workflow":                   "--file",
	"import-workflow.workflowIds":                "--workflow",
	"convert-workflow-fragment.workflowIds":      "--workflow",
	"import-workflows.credentials":               "--credential",
	"import-workflows.files":                     "--file",
	"import-workflows.workflowIds":               "--workflow",
	"increment-datastore-rows.column":            "column name",
	"list-datastore-rows.columnName":             "--where",
	"list-datastore-rows.condition":              "--where",
	"list-datastore-rows.value":                  "--where",
	"list-executions.workflowId":                 "--workflow",
	"load-node-property-options.credentialId":    "--credential",
	"load-node-property-schema.credentialId":     "--credential",
	"publish-event.type":                         "event type",
	"rename-datastore-column.name":               "new column name",
	"rename-datastore.name":                      "new name",
	"reply-to-execution-chat.chatInput":          "--message",
	"reply-to-execution-chat.sessionId":          "--session",
	"retry-execution.useCurrentRevision":         "--current-revision",
	"run-workflow-draft.destinationNodeId":       "--destination-node",
	"run-workflow-draft.document":                "--file",
	"run-workflow-draft.triggerNodeId":           "--trigger",
	"run-workflow.destinationNodeId":             "--destination-node",
	"run-workflow.triggerNodeId":                 "--trigger",
	"run-workflow.workflowVersionId":             "--revision",
	"stage-workflow.versionId":                   "--revision",
	"stage-workflow.credentials":                 "--credential",
	"stage-workflow.dataTables":                  "--data-table",
	"stage-workflow.workflows":                   "--workflow",
	"stage-workflow.collections":                 "--collection",
	"promote-workflow-staging.versionId":         "--revision",
	"rollback-workflow.versionId":                "--revision",
}

// bodyIsTheFile are the operations whose whole body is the document --file
// names, so every field of it is the caller's to write.
var bodyIsTheFile = []string{
	"create-credential", "create-embed-session", "create-tenant-user", "create-workflow", "set-tenant-user-password",
	"test-credential-payload", "update-credential", "update-workflow", "validate-workflow-document",
}

// fieldsWithoutAFlag are the fields no flag sets on purpose, with the reason.
var fieldsWithoutAFlag = map[string]string{
	"convert-workflow-fragment.format":      "n8n is the only format there is, and the verb sends it",
	"import-workflow.format":                "n8n is the only format there is, and the verb sends it",
	"get-execution-binary.download":         "tells a browser to save the file instead of showing it",
	"load-node-property-options.workflowId": "confines an embed session, which is not what the CLI signs in with",
	"load-node-property-schema.workflowId":  "confines an embed session, which is not what the CLI signs in with",
	"set-endpoint-host.host":                "the verb's argument: `endpoint host set <host>`",
	"update-schedule.workflowId":            "the verb reads the schedule and sends its workflow back: a schedule keeps it",
	"update-schedule.nodeId":                "the verb reads the schedule and sends its node back: a schedule keeps it",
}

// TestEveryFieldOfAnOperationHasAFlagOrAReason holds each verb to the whole of
// the operation it drives. TestEveryOperationHasAVerbOrAReason notices a new
// operation; this one notices a new query parameter or a new field of a body,
// which the editor would use the same day and an agent would never hear of.
//
// A field is covered by the flag of its own name in kebab case, by what
// fieldByAnotherName says, or by --file where the file is the whole body.
func TestEveryFieldOfAnOperationHasAFlagOrAReason(t *testing.T) {
	flags, arguments := map[string][]string{}, map[string][]string{}
	for _, verb := range registry() {
		if verb.Operation == "" {
			continue
		}
		set := flag.NewFlagSet(verb.Path, flag.ContinueOnError)
		set.SetOutput(io.Discard)
		registerVerbFlags(set, verb)
		set.VisitAll(func(registered *flag.Flag) {
			flags[verb.Operation] = append(flags[verb.Operation], "--"+registered.Name)
		})
		for _, declared := range verb.Args {
			arguments[verb.Operation] = append(arguments[verb.Operation], declared.Name)
		}
	}

	seen := map[string]bool{}
	var missing []string
	for operation, fields := range operationFields(t) {
		if _, driven := flags[operation]; !driven {
			continue
		}
		for _, field := range fields {
			key := operation + "." + field.name
			seen[key] = true
			_, excused := fieldsWithoutAFlag[key]
			other, renamed := fieldByAnotherName[key]
			wholeFile := !field.query && slices.Contains(bodyIsTheFile, operation) && slices.Contains(flags[operation], "--file")
			switch {
			case renamed:
				if !slices.Contains(flags[operation], other) && !slices.Contains(arguments[operation], other) {
					t.Errorf("fieldByAnotherName says %s is %q, which the verb does not take", key, other)
				}
			case excused, wholeFile, slices.Contains(flags[operation], "--"+kebab(field.name)),
				!field.query && slices.Contains(arguments[operation], field.name):
			default:
				missing = append(missing, key)
			}
		}
	}
	sort.Strings(missing)
	if len(missing) > 0 {
		t.Errorf("no flag sets these: add one to the verb, or say why not in fieldsWithoutAFlag:\n  %s", strings.Join(missing, "\n  "))
	}
	for key := range fieldByAnotherName {
		if !seen[key] {
			t.Errorf("fieldByAnotherName has %s, which the server does not take", key)
		}
	}
	for key := range fieldsWithoutAFlag {
		if !seen[key] {
			t.Errorf("fieldsWithoutAFlag has %s, which the server does not take", key)
		}
	}
}

type operationField struct {
	name  string
	query bool
}

// operationFields are the query parameters and the body's fields of every
// operation in the document a real server publishes. Headers are left out:
// each is its own flag, described where it is registered.
func operationFields(t *testing.T) map[string][]operationField {
	t.Helper()

	srv := bootContractServer(t)
	response, err := http.Get(srv.URL + operationsPath)
	if err != nil {
		t.Fatalf("read the served document: %v", err)
	}
	defer response.Body.Close()
	var document struct {
		Paths      map[string]map[string]json.RawMessage `json:"paths"`
		Components struct {
			Schemas map[string]struct {
				Properties map[string]json.RawMessage `json:"properties"`
			} `json:"schemas"`
		} `json:"components"`
	}
	if err := json.NewDecoder(response.Body).Decode(&document); err != nil {
		t.Fatalf("read the served document: %v", err)
	}

	fields := map[string][]operationField{}
	for _, methods := range document.Paths {
		for _, raw := range methods {
			var operation struct {
				ID         string `json:"operationId"`
				Parameters []struct {
					Name string `json:"name"`
					In   string `json:"in"`
				} `json:"parameters"`
				Body struct {
					Content map[string]struct {
						Schema struct {
							Ref string `json:"$ref"`
						} `json:"schema"`
					} `json:"content"`
				} `json:"requestBody"`
			}
			if json.Unmarshal(raw, &operation) != nil || operation.ID == "" {
				continue
			}
			for _, parameter := range operation.Parameters {
				if parameter.In == "query" {
					fields[operation.ID] = append(fields[operation.ID], operationField{name: parameter.Name, query: true})
				}
			}
			for _, content := range operation.Body.Content {
				schema := content.Schema.Ref[strings.LastIndex(content.Schema.Ref, "/")+1:]
				for name := range document.Components.Schemas[schema].Properties {
					if name != "$schema" {
						fields[operation.ID] = append(fields[operation.ID], operationField{name: name})
					}
				}
			}
		}
	}
	if len(fields) < 40 {
		t.Fatalf("only %d operations with fields were read: the document has another shape than this test expects", len(fields))
	}

	return fields
}

// kebab is a field's name as a flag spells it: startedAfter is started-after.
func kebab(name string) string {
	var out strings.Builder
	for _, letter := range name {
		if unicode.IsUpper(letter) {
			out.WriteByte('-')
		}
		out.WriteRune(unicode.ToLower(letter))
	}

	return out.String()
}

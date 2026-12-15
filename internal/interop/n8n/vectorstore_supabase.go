package n8n

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/property"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// VectorStoreSupabaseNodeType is the Supabase Vector Store's canonical type,
// mirrored from nodes.VectorStoreSupabaseNodeType like every other type here.
const VectorStoreSupabaseNodeType = "kilasflow.vectorStoreSupabase"

// vectorStoreSupabasePublishedVersions are the typeVersions n8n's Supabase
// Vector Store publishes; they share one parameter shape.
var vectorStoreSupabasePublishedVersions = []float64{1, 1.1, 1.2, 1.3}

// supabaseCarriedKeys are the top-level n8n parameters with a counterpart on
// the native store, by the name they take there.
var supabaseCarriedKeys = map[string]string{
	"prompt": "query", "topK": "topK", "includeDocumentMetadata": "includeDocumentMetadata",
	"toolName": "toolName", "toolDescription": "toolDescription",
}

// refuseSupabaseUpdateMode keeps a store in n8n's update mode from importing
// as one that would do something else: no store here replaces a document by
// id.
func refuseSupabaseUpdateMode(node Node) string {
	if strings.TrimSpace(stringParameter(node.Parameters, "mode")) != "update" {
		return ""
	}
	return "this Supabase Vector Store is in update mode, which KilasFlow's vector stores do not implement; " +
		"it was imported as an unsupported placeholder so the workflow does not run a different operation than the one it was written for"
}

// vectorStoreSupabaseToKilas maps n8n's Supabase Vector Store.
//
// n8n omits a parameter left at its default, so the absences are written out
// as n8n reads them: no mode is retrieve, and no query name is
// match_documents (the native default too). The table is a resource locator
// in n8n, chosen from a list or typed by name; the value is the table's name
// either way, and it is carried as a typed name. The metadata filter is
// n8n's list of name/value pairs, which becomes the JSON object the match
// function receives.
func vectorStoreSupabaseToKilas(node Node) (map[string]any, []Unsupported) {
	parameters := map[string]any{}
	switch mode := strings.TrimSpace(stringParameter(node.Parameters, "mode")); mode {
	case "":
		parameters["mode"] = nodes.VectorModeRetrieve
	case "load":
		parameters["mode"] = nodes.VectorModeGetMany
	default:
		parameters["mode"] = mode
	}

	var issues []Unsupported
	table := supabaseTableFromN8N(node.Parameters["tableName"])
	if text, isText := table.(string); isText && strings.TrimSpace(text) == "" {
		issues = append(issues, Unsupported{
			Severity: SeverityLossy, Field: "tableName",
			Reason: fmt.Sprintf("the store names no table; it reads and writes %s, the table Supabase's guide creates, until you name one",
				nodes.DefaultSupabaseTable),
		})
		table = nodes.DefaultSupabaseTable
	}
	parameters["tableName"] = property.WriteLocator(property.Locator{Mode: "id", Value: table})

	for _, name := range sortedKeys(node.Parameters) {
		value := node.Parameters[name]
		if target, carried := supabaseCarriedKeys[name]; carried {
			parameters[target] = fromN8NValue(value)
			continue
		}
		switch {
		case name == "mode" || name == "tableName":
		case name == "options":
			issues = append(issues, supabaseOptionsToKilas(value, parameters)...)
		case name == "useReranker" && value == false:
		case name == "useReranker":
			issues = append(issues, Unsupported{
				Severity: SeverityDropped, Field: name,
				Reason: "reranking has no counterpart here; the store returns its matches in the order the query function ranks them",
			})
		case name == "embeddingBatchSize":
			// How many texts n8n embedded per call. The vectors are the same
			// either way, so nothing changes by leaving it.
		case isEmptyCollection(value):
		default:
			issues = append(issues, Unsupported{
				Severity: SeverityDropped, Field: name,
				Reason: fmt.Sprintf("the %q setting has no counterpart on the Supabase Vector Store and was not carried", name),
			})
		}
	}
	return parameters, issues
}

// supabaseTableFromN8N reads the table's name out of n8n's resource locator,
// or out of the bare string an older document may hold.
func supabaseTableFromN8N(raw any) any {
	switch typed := raw.(type) {
	case map[string]any:
		if value, present := typed["value"]; present && value != nil {
			return fromN8NValue(value)
		}
		return ""
	case string:
		return fromN8NValue(typed)
	default:
		return ""
	}
}

// supabaseOptionsToKilas lifts the options n8n nests under options onto the
// native store's own parameters.
func supabaseOptionsToKilas(raw any, parameters map[string]any) []Unsupported {
	options, _ := raw.(map[string]any)
	var issues []Unsupported
	for _, key := range sortedKeys(options) {
		value := options[key]
		switch key {
		case "queryName":
			if text, isText := value.(string); !isText || strings.TrimSpace(text) != "" {
				parameters["queryName"] = fromN8NValue(value)
			}
		case "metadata":
			filter, filterIssues := supabaseFilterToKilas(value)
			issues = append(issues, filterIssues...)
			if len(filter) > 0 {
				parameters["metadataFilter"] = filter
			}
		default:
			issues = append(issues, Unsupported{
				Severity: SeverityDropped, Field: "options." + key,
				Reason: fmt.Sprintf("the %q option has no counterpart on the Supabase Vector Store and was not carried", key),
			})
		}
	}
	return issues
}

// supabaseFilterToKilas turns n8n's metadataValues rows into one object. Two
// rows naming one field cannot both hold in a containment filter, so the
// later one wins and the import says so.
func supabaseFilterToKilas(raw any) (map[string]any, []Unsupported) {
	collection, _ := raw.(map[string]any)
	rows, _ := collection["metadataValues"].([]any)
	filter := map[string]any{}
	var issues []Unsupported
	for _, entry := range rows {
		row, _ := entry.(map[string]any)
		name, _ := row["name"].(string)
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		if _, seen := filter[name]; seen {
			issues = append(issues, Unsupported{
				Severity: SeverityLossy, Field: "options.metadata",
				Reason: fmt.Sprintf("the metadata filter names %q twice; a match must contain one value, so the last one was kept", name),
			})
		}
		filter[name] = fromN8NValue(row["value"])
	}
	return filter, issues
}

// vectorStoreSupabaseToN8N is the inverse, written at n8n's latest version.
// A store with no mode goes out as insert with the same note the PGVector
// store gets, Get Many is n8n's load, and the table goes out as a typed name.
func vectorStoreSupabaseToN8N(node workflow.Node) (map[string]any, []Lossy) {
	parameters := map[string]any{}
	var issues []Lossy
	mode, _ := toN8NValue(node.Parameters["mode"]).(string)
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "":
		mode = nodes.VectorModeInsert
		issues = append(issues, Lossy{
			Severity: SeverityLossy, Field: "mode",
			Reason: "this store took its documents, with their vectors, on its main input; it goes out in n8n's insert mode, " +
				"which reads documents from a Default Data Loader and embeds them with an Embeddings sub-node, so attach both in n8n",
		})
	case strings.ToLower(nodes.VectorModeGetMany), "get_many", "search":
		mode = "load"
	}
	parameters["mode"] = mode

	table := any(nodes.DefaultSupabaseTable)
	if locator, ok := property.ReadLocator(node.Parameters["tableName"]); ok {
		if text, isText := locator.Value.(string); !isText || strings.TrimSpace(text) != "" {
			table = toN8NValue(locator.Value)
		}
	}
	parameters["tableName"] = map[string]any{"__rl": true, "mode": "id", "value": table}

	for n8nKey, kilasKey := range supabaseCarriedKeys {
		if value, present := node.Parameters[kilasKey]; present && value != nil && value != "" {
			parameters[n8nKey] = toN8NValue(value)
		}
	}

	options := map[string]any{}
	if queryName, present := node.Parameters["queryName"]; present && queryName != nil && queryName != "" {
		options["queryName"] = toN8NValue(queryName)
	}
	if raw := node.Parameters["metadataFilter"]; raw != nil && raw != "" {
		rows, filterIssues := supabaseFilterToN8N(raw)
		issues = append(issues, filterIssues...)
		if len(rows) > 0 {
			options["metadata"] = map[string]any{"metadataValues": rows}
		}
	}
	parameters["options"] = options
	return parameters, issues
}

// supabaseFilterToN8N writes the filter object as n8n's name/value rows.
// n8n's rows hold text, so a value that is not text is written as its JSON
// and the export says the filter now compares text.
func supabaseFilterToN8N(raw any) ([]any, []Lossy) {
	if text, isText := raw.(string); isText {
		var decoded map[string]any
		if json.Unmarshal([]byte(text), &decoded) == nil {
			raw = decoded
		}
	}
	if _, expression := toN8NValue(raw).(string); expression {
		return nil, []Lossy{{
			Severity: SeverityDropped, Field: "metadataFilter",
			Reason: "the metadata filter is an expression, which n8n's list of name/value pairs cannot hold; set the filter in n8n",
		}}
	}
	filter, ok := raw.(map[string]any)
	if !ok {
		return nil, []Lossy{{
			Severity: SeverityDropped, Field: "metadataFilter",
			Reason: "the metadata filter is not a JSON object and was not carried",
		}}
	}
	names := make([]string, 0, len(filter))
	for name := range filter {
		names = append(names, name)
	}
	sort.Strings(names)
	rows := make([]any, 0, len(names))
	var issues []Lossy
	for _, name := range names {
		value := toN8NValue(filter[name])
		if _, isText := value.(string); !isText {
			issues = append(issues, Lossy{
				Severity: SeverityLossy, Field: "metadataFilter." + name,
				Reason: fmt.Sprintf("n8n's metadata filter holds text; %q is written as %q and only matches metadata that holds it as text", name, textOrJSON(value)),
			})
			value = textOrJSON(value)
		}
		rows = append(rows, map[string]any{"name": name, "value": value})
	}
	return rows, issues
}

// textOrJSON is a scalar as text, or any other value as its JSON.
func textOrJSON(value any) string {
	if text := textOf(value); text != "" || value == nil {
		return text
	}
	encoded, err := json.Marshal(value)
	if err != nil {
		return fmt.Sprint(value)
	}
	return string(encoded)
}

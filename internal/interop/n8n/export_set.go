package n8n

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/credentials"
	"github.com/kilaslab/kilas-flow/internal/property"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// SourceWorkflow is one workflow of an n8n export, as it was written, with what
// identifies it among the others.
type SourceWorkflow struct {
	Payload json.RawMessage
	// ID is n8n's, by which the others call it. Empty where the file has none.
	ID   string
	Name string
	// Named is set when the name is the envelope's, and not in Payload.
	Named bool
	// Active and Archived are its state in n8n.
	Active, Archived bool
}

// ErrNoWorkflows is a file that holds no workflow in any of the forms n8n
// writes one.
var ErrNoWorkflows = errors.New("this file holds no n8n workflow")

// SplitExport takes a file apart into the workflows in it: a single workflow, a
// list of them as `n8n export:workflow --all` writes it, the `data` list of n8n's
// API, or a template in its envelope. At most most are read.
func SplitExport(payload json.RawMessage, most int) ([]SourceWorkflow, error) {
	found, err := splitExport(payload, most, 0)
	if err == nil && len(found) == 0 {
		err = ErrNoWorkflows
	}
	return found, err
}

// maxEnvelopes is how deep a workflow may lie in lists and envelopes.
const maxEnvelopes = 4

func splitExport(payload json.RawMessage, most, depth int) ([]SourceWorkflow, error) {
	payload = bytes.TrimSpace(bytes.TrimPrefix(payload, []byte("\xef\xbb\xbf")))
	if depth > maxEnvelopes || len(payload) == 0 {
		return nil, nil
	}
	if payload[0] == '[' {
		var entries []json.RawMessage
		if err := json.Unmarshal(payload, &entries); err != nil {
			return nil, fmt.Errorf("this is not valid JSON: %w", err)
		}
		found := make([]SourceWorkflow, 0, len(entries))
		for _, entry := range entries {
			inside, err := splitExport(entry, most-len(found), depth+1)
			if err != nil {
				return nil, err
			}
			found = append(found, inside...)
			if len(found) > most {
				return nil, fmt.Errorf("this file holds more than %d workflows; import it in parts", most)
			}
		}
		return found, nil
	}
	if payload[0] == '"' {
		// A file that was sent as its text.
		var inside string
		if err := json.Unmarshal(payload, &inside); err != nil {
			return nil, fmt.Errorf("this is not valid JSON: %w", err)
		}
		return splitExport(json.RawMessage(inside), most, depth+1)
	}
	if payload[0] != '{' {
		if !json.Valid(payload) {
			return nil, errors.New("this is not valid JSON")
		}
		return nil, nil
	}
	var head struct {
		ID       any             `json:"id"`
		Name     any             `json:"name"`
		Active   any             `json:"active"`
		Archived any             `json:"isArchived"`
		Nodes    json.RawMessage `json:"nodes"`
		Data     json.RawMessage `json:"data"`
		Inside   json.RawMessage `json:"workflow"`
		Several  json.RawMessage `json:"workflows"`
	}
	if err := json.Unmarshal(payload, &head); err != nil {
		return nil, fmt.Errorf("this is not valid JSON: %w", err)
	}
	if head.Nodes == nil {
		for _, envelope := range []json.RawMessage{head.Inside, head.Several, head.Data} {
			if len(envelope) == 0 {
				continue
			}
			found, err := splitExport(envelope, most, depth+1)
			if err != nil || len(found) > 0 {
				if name := text(head.Name); name != "" && len(found) == 1 && found[0].Name == "" {
					found[0].Name, found[0].Named = name, true
				}
				return found, err
			}
		}
		return nil, nil
	}
	active, _ := head.Active.(bool)
	archived, _ := head.Archived.(bool)
	return []SourceWorkflow{{Payload: payload, ID: text(head.ID), Name: text(head.Name), Active: active, Archived: archived}}, nil
}

// text reads an ID or a name. n8n's first versions numbered their workflows.
func text(value any) string {
	switch value := value.(type) {
	case string:
		return strings.TrimSpace(value)
	case float64:
		return fmt.Sprintf("%.0f", value)
	}
	return ""
}

// CredentialUse is one n8n credential that a node used, by its name. An export
// holds no secrets.
type CredentialUse struct {
	// Type is n8n's credential type. Name is empty where the node has none of
	// that type attached.
	Type, Name string
	// LocalTypes are the credential types here that can stand in for it on the
	// node, the likeliest first. Empty when there is none.
	LocalTypes []string
	NodeID     string
	NodeName   string
}

// CredentialUses lists the credentials that the nodes of an imported workflow
// wait for, in the order of the report's entries about them.
func CredentialUses(payload json.RawMessage, result ImportResult) []CredentialUse {
	var source Document
	if json.Unmarshal(payload, &source) != nil {
		return nil
	}
	byName := make(map[string]Node, len(source.Nodes))
	for index, node := range source.Nodes {
		if strings.TrimSpace(node.Name) == "" {
			node.Name = fmt.Sprintf("Node %d", index+1)
		}
		byName[node.Name] = node
	}
	types := make(map[string]string, len(result.Document.Nodes))
	for _, node := range result.Document.Nodes {
		if !isPlaceholder(node) {
			types[node.ID] = node.Type
		}
	}
	uses := []CredentialUse{}
	for _, issue := range result.Unsupported {
		node, known := byName[issue.NodeName]
		// What a placeholder needs is settled when a node takes its place.
		if !known || types[issue.NodeID] == "" || issue.Field != "credentials" || issue.Severity != SeverityBlocking {
			continue
		}
		for _, credentialType := range CredentialsInUse(node.Type, node.TypeVersion, node.Parameters, sortedKeys(node.Credentials)) {
			if slices.Contains(addressOnlyCredentialTypes, credentialType) {
				continue
			}
			use := CredentialUse{Type: credentialType, NodeID: issue.NodeID, NodeName: issue.NodeName}
			if reference, ok := node.Credentials[credentialType].(map[string]any); ok {
				use.Name = text(reference["name"])
			}
			candidates := LocalCredentialTypes(credentialType, types[issue.NodeID])
			if len(candidates) > 1 {
				candidates = candidates[1:]
			}
			for _, local := range candidates {
				if _, registered := credentials.Default().Get(local); registered {
					use.LocalTypes = append(use.LocalTypes, local)
				}
			}
			uses = append(uses, use)
		}
	}
	return uses
}

// AttachCredentials attaches credentials of this server to the nodes that wait
// for one. pick gives the type and ID of the one that stands in for a use, and
// false for none. What the report said about a node that has all it waited for is
// taken out. It returns the uses that are left.
func AttachCredentials(result *ImportResult, uses []CredentialUse, pick func(CredentialUse) (localType, id string, ok bool)) []CredentialUse {
	left, waiting, attached := []CredentialUse{}, map[string]bool{}, map[string]bool{}
	for _, use := range uses {
		localType, id, ok := pick(use)
		if !ok || !slices.Contains(use.LocalTypes, localType) {
			left = append(left, use)
			waiting[use.NodeID] = true
			continue
		}
		for index := range result.Document.Nodes {
			if node := &result.Document.Nodes[index]; node.ID == use.NodeID {
				if node.Credentials == nil {
					node.Credentials = map[string]string{}
				}
				node.Credentials[localType] = id
				attached[use.NodeID] = true
			}
		}
	}
	result.Unsupported = slices.DeleteFunc(result.Unsupported, func(issue ImportIssue) bool {
		// An HTTP Request says it a second time, where it names the type.
		about := issue.Field == "credentials" && issue.Severity == SeverityBlocking || issue.Field == "genericAuthType"
		return about && attached[issue.NodeID] && !waiting[issue.NodeID]
	})
	return left
}

// TableUse is one node that works with a data table of n8n.
type TableUse struct {
	// Name is the table's, or its ID in n8n where the node has no name for it.
	Name      string
	Connected bool
}

// dataTableField is the parameter that names a data table.
const dataTableField = "dataTableId"

// ConnectTables points each node that works with a data table of n8n at the one
// that pick gives for its name, as a pick from the list would, and answers every
// such node. An expression names none, and neither does an empty field.
func ConnectTables(result *ImportResult, pick func(name string) (id, localName string, ok bool)) []TableUse {
	waiting := map[string]bool{}
	for _, issue := range result.Unsupported {
		if issue.Field == dataTableField && issue.Severity == SeverityBlocking {
			waiting[issue.NodeID] = true
		}
	}
	uses, connected := []TableUse{}, map[string]bool{}
	for index := range result.Document.Nodes {
		node := &result.Document.Nodes[index]
		locator, ok := property.ReadLocator(node.Parameters[dataTableField])
		value, _ := locator.Value.(string)
		if !waiting[node.ID] || !ok || strings.TrimSpace(value) == "" {
			continue
		}
		name := locator.CachedResultName
		if name == "" || locator.Mode == "name" {
			name = value
		}
		id, localName, found := pick(name)
		if found {
			node.Parameters[dataTableField] = property.WriteLocator(property.Locator{Mode: "list", Value: id, CachedResultName: localName})
			connected[node.ID] = true
		}
		uses = append(uses, TableUse{Name: name, Connected: found})
	}
	result.Unsupported = slices.DeleteFunc(result.Unsupported, func(issue ImportIssue) bool {
		return issue.Field == dataTableField && connected[issue.NodeID]
	})
	return uses
}

func isPlaceholder(node workflow.Node) bool {
	return node.Type == UnsupportedNodeType || node.Type == ForeignCodeNodeType
}

// Placeholders lists the n8n node types of an imported workflow that no node here
// stands in for, each with its nodes, by type.
func Placeholders(result ImportResult) []Placeholder {
	placeholders := map[string]string{}
	for _, node := range result.Document.Nodes {
		if isPlaceholder(node) {
			placeholders[node.ID] = node.Type
		}
	}
	byType := map[string]*Placeholder{}
	counted := map[string]bool{}
	for _, issue := range result.Unsupported {
		if issue.Type == "" || placeholders[issue.NodeID] == "" || issue.Severity != SeverityBlocking {
			continue
		}
		entry := byType[issue.Type]
		if entry == nil {
			entry = &Placeholder{Type: issue.Type}
			if placeholders[issue.NodeID] == ForeignCodeNodeType {
				entry.Replacement, entry.ReplacementType = "Write its code again in JavaScript, in a Code (JavaScript) node.", "kilasflow.jsCode"
			}
			byType[issue.Type] = entry
		}
		if entry.Replacement == "" {
			entry.Replacement, entry.ReplacementType = issue.Replacement, issue.ReplacementType
		}
		if !counted[issue.NodeID] {
			counted[issue.NodeID] = true
			entry.Nodes++
		}
	}
	list := make([]Placeholder, 0, len(byType))
	for _, entry := range byType {
		list = append(list, *entry)
	}
	sort.Slice(list, func(a, b int) bool { return list[a].Type < list[b].Type })
	return list
}

// Placeholder is an n8n node type that has no node here.
type Placeholder struct {
	Type                         string
	Nodes                        int
	Replacement, ReplacementType string
}

// CheckDraft is the check a save makes, for a caller that wants to know before it
// saves anything.
func CheckDraft(document workflow.Document) error {
	document.ID = "wf"
	return workflow.ValidateDraft(document)
}

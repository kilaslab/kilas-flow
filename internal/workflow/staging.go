package workflow

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
)

// A workflow can be served twice at once: its published revision in production,
// and one revision its owner chose on staging.
//
// Staging is a workflow of its own in the store, with an id made from the
// production one. Whatever is kept by workflow is therefore kept apart without
// anyone having to remember it: static data, what Remove Duplicates saw, chat
// memory, the compiled graph. What a workflow shares with the rest of its
// workspace, such as credentials and data tables, goes through StagingScope.

// stagingSuffix ends the id of a workflow's staging side. A minted id has no ~.
const stagingSuffix = "~staging"

// StagingID is the id a workflow's staging side is stored under.
func StagingID(workflowID string) string { return workflowID + stagingSuffix }

// ProductionID is the workflow an id belongs to, and whether it was the id of
// its staging side.
func ProductionID(workflowID string) (string, bool) {
	return strings.CutSuffix(workflowID, stagingSuffix)
}

// What a staging run needs its owner's word for, by kind. The values are those
// of the API.
const (
	StagingCredential = "credential"
	StagingDataTable  = "dataTable"
	StagingWorkflow   = "workflow"
	StagingCollection = "collection"
	StagingShared     = "shared"
)

// What nodes share with production and have no second one of.
const (
	// StagingSharesWorkspace is the workspace the KilasFlow node manages.
	StagingSharesWorkspace = "workspace"
	// StagingSharesFiles is the workspace's folder on the server.
	StagingSharesFiles = "files"
	// StagingSharesCommands is the machine that commands and coding agents run on.
	StagingSharesCommands = "commands"
)

// StagingSharedKinds lists what StagingScope.Allow may name.
func StagingSharedKinds() []string {
	return []string{StagingSharesWorkspace, StagingSharesFiles, StagingSharesCommands}
}

// StagingScope is what one staging revision may reach. It is written with the
// revision and never changes: another choice makes another revision.
//
// Each map leads from what the workflow names to what staging uses in its place.
// Something that leads to itself is shared with production because its owner
// chose so. Something that is not there is refused.
type StagingScope struct {
	// VersionID and Revision are the workflow's revision this was made from, the
	// one that promoting it publishes.
	VersionID string `json:"versionId"`
	Revision  int    `json:"revision"`

	Credentials map[string]string `json:"credentials,omitempty"`
	DataTables  map[string]string `json:"dataTables,omitempty"`
	Workflows   map[string]string `json:"workflows,omitempty"`
	Collections map[string]string `json:"collections,omitempty"`
	// Allow names what staging may share that there is only one of.
	Allow []string `json:"allow,omitempty"`
}

// ErrStagingRefused is a staging run that asked for something of production's
// that nobody chose to share with it.
var ErrStagingRefused = errors.New("not available on staging")

// StagingRefusal names what was refused.
type StagingRefusal struct {
	Kind string
	ID   string
}

func (refusal *StagingRefusal) Error() string {
	const choose = ": choose what staging uses in its place under Staging, then update staging"
	switch refusal.Kind {
	case StagingCredential:
		return fmt.Sprintf("this is a staging run, and credential %q has no staging counterpart%s", refusal.ID, choose)
	case StagingDataTable:
		return fmt.Sprintf("this is a staging run, and data table %q has no staging counterpart%s", refusal.ID, choose)
	case StagingWorkflow:
		return fmt.Sprintf("this is a staging run, and workflow %q has no staging counterpart%s", refusal.ID, choose)
	case StagingCollection:
		return fmt.Sprintf("this is a staging run, and vector collection %q has no staging counterpart%s", refusal.ID, choose)
	default:
		return fmt.Sprintf("this is a staging run, and staging may not use %s", refusal.ID)
	}
}

// Unwrap is what makes errors.Is(err, ErrStagingRefused) work.
func (refusal *StagingRefusal) Unwrap() error { return ErrStagingRefused }

// The methods below answer for a run that is not on staging too, whose scope is
// nil: it uses what its workflow names.

// Credential is the credential a run uses where its workflow names id.
func (scope *StagingScope) Credential(id string) (string, error) {
	if scope == nil {
		return id, nil
	}
	return standIn(scope.Credentials, StagingCredential, id)
}

// DataTable is the data table a run uses where its workflow names id.
func (scope *StagingScope) DataTable(id string) (string, error) {
	if scope == nil {
		return id, nil
	}
	return standIn(scope.DataTables, StagingDataTable, id)
}

// Workflow is the workflow a run calls where its own names id.
func (scope *StagingScope) Workflow(id string) (string, error) {
	if scope == nil {
		return id, nil
	}
	return standIn(scope.Workflows, StagingWorkflow, id)
}

// Collection is the built-in vector store's collection a run uses where its
// workflow names one.
func (scope *StagingScope) Collection(name string) (string, error) {
	if scope == nil {
		return name, nil
	}
	return standIn(scope.Collections, StagingCollection, name)
}

// Allows says whether a run may use something there is only one of.
func (scope *StagingScope) Allows(shared string) bool {
	return scope == nil || slices.Contains(scope.Allow, shared)
}

// standIn looks id up. What is already a stand-in stays what it is: a tool is
// handed the one that was looked up for it, and asks again when it is called.
// Validate sees to it that the two readings never disagree.
func standIn(chosen map[string]string, kind, id string) (string, error) {
	if target, found := chosen[id]; found && target != "" {
		return target, nil
	}
	for _, target := range chosen {
		if target == id && id != "" {
			return id, nil
		}
	}
	return "", &StagingRefusal{Kind: kind, ID: id}
}

// Validate refuses a scope that could be read two ways, and one that names
// something nobody knows.
func (scope *StagingScope) Validate() error {
	for _, chosen := range []struct {
		field string
		pairs map[string]string
	}{
		{"credentials", scope.Credentials}, {"dataTables", scope.DataTables},
		{"workflows", scope.Workflows}, {"collections", scope.Collections},
	} {
		for _, from := range slices.Sorted(maps.Keys(chosen.pairs)) {
			to := chosen.pairs[from]
			if strings.TrimSpace(from) == "" || strings.TrimSpace(to) == "" {
				return &StagingScopeError{Field: chosen.field, Detail: "an entry is empty"}
			}
			// A stand-in with a stand-in of its own: production's would be used
			// where the workflow names one, and another where it names the other.
			if next, replaced := chosen.pairs[to]; replaced && next != to {
				return &StagingScopeError{Field: chosen.field, Detail: fmt.Sprintf("%q stands in for %q and is itself replaced by %q", to, from, next)}
			}
		}
	}
	for _, shared := range scope.Allow {
		if !slices.Contains(StagingSharedKinds(), shared) {
			return &StagingScopeError{Field: "allow", Detail: fmt.Sprintf("%q is not one of %s", shared, strings.Join(StagingSharedKinds(), ", "))}
		}
	}
	return nil
}

// StagingScopeError is a choice that cannot be kept.
type StagingScopeError struct {
	// Field is the choice's name in the API.
	Field  string
	Detail string
}

func (err *StagingScopeError) Error() string { return err.Field + ": " + err.Detail }

// OnlyRunning is the document with every node switched off that is not in runs.
func (document Document) OnlyRunning(runs map[string]struct{}) Document {
	nodes := slices.Clone(document.Nodes)
	for index := range nodes {
		if _, found := runs[nodes[index].ID]; !found {
			nodes[index].Disabled = true
		}
	}
	document.Nodes = nodes
	return document
}

// ForStaging is the document as staging runs it: with the credentials scope puts
// in place of the ones its nodes attach.
//
// They are replaced here and not only when a run asks for one, because the
// request to an endpoint is checked with its credential before there is a run.
// What a node that is switched off attaches is taken off it where nothing stands
// in for it.
//
// The workflow that is told of failures is left out: it would tell people about
// a test.
func (document Document) ForStaging(scope StagingScope) (Document, error) {
	nodes := slices.Clone(document.Nodes)
	for index, node := range nodes {
		if len(node.Credentials) == 0 {
			continue
		}
		attached := make(map[string]string, len(node.Credentials))
		for credentialType, id := range node.Credentials {
			if id = strings.TrimSpace(id); id == "" {
				continue
			}
			target, err := scope.Credential(id)
			if err != nil {
				if node.Disabled {
					continue
				}
				return Document{}, err
			}
			attached[credentialType] = target
		}
		nodes[index].Credentials = attached
	}
	document.Nodes = nodes
	settings := maps.Clone(document.Settings)
	delete(settings, "errorWorkflow")
	document.Settings = settings
	document.PinData = nil
	document.Staging = &scope
	return document, nil
}

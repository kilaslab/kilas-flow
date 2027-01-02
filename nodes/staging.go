package nodes

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/property"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// StagingNeed is one thing of the workspace's that a workflow uses and staging
// needs its owner's word for, in the kinds workflow.StagingScope knows.
type StagingNeed struct {
	Kind string
	// ID is the credential, data table or workflow, the collection's name, or for
	// workflow.StagingShared what is shared. Empty for one an expression
	// chooses: which it is is known when the run gets there, and one without a
	// counterpart is refused then.
	ID string
	// ByName says that ID is a data table's name and not its id.
	ByName bool
	// CredentialType is the type a credential is attached as.
	CredentialType string
	Nodes          []StagingNeedNode
}

// StagingNeedNode is a node that uses it.
type StagingNeedNode struct {
	ID   string
	Name string
}

// StagingNeeds lists what the nodes of a document that are switched on use, each
// thing once, in the order of the document. workflow.Document.OnlyRunning leaves
// on the ones that run on staging.
func StagingNeeds(document workflow.Document) []StagingNeed {
	var needs []StagingNeed
	add := func(node workflow.Node, need StagingNeed) {
		user := StagingNeedNode{ID: node.ID, Name: node.Name}
		for index, known := range needs {
			if known.Kind == need.Kind && known.ID == need.ID && known.ByName == need.ByName {
				if !slices.Contains(known.Nodes, user) {
					needs[index].Nodes = append(known.Nodes, user)
				}
				return
			}
		}
		need.Nodes = []StagingNeedNode{user}
		needs = append(needs, need)
	}
	calls := map[string]WorkflowCall{}
	for _, call := range WorkflowCalls(document) {
		calls[call.Node.ID] = call
	}
	for _, node := range document.Nodes {
		if node.Disabled {
			continue
		}
		for _, credentialType := range slices.Sorted(maps.Keys(node.Credentials)) {
			if id := strings.TrimSpace(node.Credentials[credentialType]); id != "" {
				add(node, StagingNeed{Kind: workflow.StagingCredential, ID: id, CredentialType: credentialType})
			}
		}
		if call, found := calls[node.ID]; found && (call.Expression || call.Target != "") {
			need := StagingNeed{Kind: workflow.StagingWorkflow}
			if !call.Expression {
				need.ID = call.Target
			}
			add(node, need)
		}
		switch node.Type {
		case DatastoreNodeType, DatastoreToolNodeType:
			locator, found := property.ReadLocator(node.Parameters["dataTableId"])
			if !found || !property.LocatorIsSet(node.Parameters["dataTableId"]) {
				continue
			}
			need := StagingNeed{Kind: workflow.StagingDataTable}
			if !datastoreValueComesLater(locator.Value) {
				need.ID = strings.TrimSpace(fmt.Sprint(locator.Value))
				need.ByName = strings.EqualFold(strings.TrimSpace(locator.Mode), "name")
			}
			add(node, need)
		case VectorStoreNodeType:
			collection := node.Parameters["collection"]
			if expressionTarget(collection) {
				add(node, StagingNeed{Kind: workflow.StagingCollection})
			} else if name := strings.TrimSpace(textValue(collection, "")); name != "" {
				add(node, StagingNeed{Kind: workflow.StagingCollection, ID: name})
			}
		case KilasFlowNodeType:
			add(node, StagingNeed{Kind: workflow.StagingShared, ID: workflow.StagingSharesWorkspace})
		case ReadWriteFileNodeType:
			add(node, StagingNeed{Kind: workflow.StagingShared, ID: workflow.StagingSharesFiles})
		case ExecuteCommandNodeType, CodingAgentNodeType:
			add(node, StagingNeed{Kind: workflow.StagingShared, ID: workflow.StagingSharesCommands})
		}
	}
	return needs
}

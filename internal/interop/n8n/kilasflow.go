package n8n

import (
	"fmt"
	"sort"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/property"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// KilasFlowNodeType is the KilasFlow node's canonical type, mirrored from the
// nodes package. TestKilasFlowImportAgreesWithTheNode keeps the two in step.
//
// It is n8n's "n8n" node turned inward: where n8n's node calls an n8n
// instance's public API with an API key, this one acts on the workspace the
// workflow belongs to, through the server's own stores, with no credential.
const KilasFlowNodeType = "kilasflow.kilasflow"

const kilasFlowN8NCredential = "n8nApi"

const kilasFlowRefusalTail = "; it was imported as an unsupported placeholder so the workflow does not read or change this workspace differently from how it was written"

const kilasFlowRuns = "it lists, reads, activates and deactivates workflows, and lists, reads and deletes executions, of the workspace the workflow belongs to"

var (
	// kilasFlowDefaultOperation is the operation each resource starts on in
	// n8n's editor, and so the one an export that names none means.
	kilasFlowDefaultOperation = map[string]string{"workflow": "getAll", "execution": "getAll"}

	// kilasFlowParameters are what each operation n8n's version 1 offers
	// reads at its top level, beside resource, operation and requestOptions.
	kilasFlowParameters = map[string]map[string]bool{
		"workflow.getAll":     {"returnAll": true, "limit": true, "filters": true},
		"workflow.get":        {"workflowId": true},
		"workflow.activate":   {"workflowId": true, "additionalFields": true},
		"workflow.deactivate": {"workflowId": true},
		"execution.getAll":    {"returnAll": true, "limit": true, "filters": true, "options": true},
		"execution.get":       {"executionId": true, "options": true},
		"execution.delete":    {"executionId": true},
	}
	// kilasFlowCollections are the keys of each operation's collections that
	// the node reads. projectId and excludePinnedData are n8n's too, and are
	// judged on their own below.
	kilasFlowCollections = map[string]map[string]map[string]bool{
		"workflow.getAll":  {"filters": {"activeWorkflows": true, "tags": true, "name": true, "projectId": true, "excludePinnedData": true}},
		"execution.getAll": {"filters": {"workflowId": true, "status": true}, "options": {"activeWorkflows": true}},
		"execution.get":    {"options": {"activeWorkflows": true}},
	}

	// kilasFlowRefusedOperations names what each workflow operation n8n has
	// and this node does not would do, and why it is not done here.
	kilasFlowRefusedOperations = map[string]string{
		"workflow.create": "creates a workflow from JSON, and a workflow here cannot write another workflow's document: a run acts with " +
			"no caller behind it, so a document it wrote would skip the checks the API makes of whoever saves one; " +
			"create the workflow through the API or by importing it",
		"workflow.update": "replaces a workflow's document, and a workflow here cannot write another workflow's document: a run acts with " +
			"no caller behind it, so a document it wrote would skip the checks the API makes of whoever saves one",
		"workflow.delete": "deletes a workflow, which only the workspace's own tenant-wide key may do, through the API",
		"workflow.getVersion": "reads one saved version of a workflow, which the node does not do; " +
			"the API's GET /workflows/{id}/versions/{versionId} does",
	}

	// kilasFlowRefusedResources are n8n's other resources: each acts on an
	// n8n instance's own administration, which this workspace has no
	// counterpart for, or reads what no workflow here may read.
	kilasFlowRefusedResources = map[string]string{
		"audit":      "generates n8n's security audit of the instance, which this server has no counterpart for",
		"credential": "creates, deletes or reads the schema of credentials, and no workflow here may manage credentials",
		"project":    "manages n8n projects, which this server does not have: a workspace is one tenant",
		"user":       "manages the instance's users, which this server does not have",
	}

	// kilasFlowStatuses are the status filter values n8n's version 1 offers,
	// which the node reads under the same names.
	kilasFlowStatuses = map[string]bool{"error": true, "success": true, "waiting": true}
)

// kilasFlowSelection reads the resource and operation, with the defaults an
// export leaves out written in.
func kilasFlowSelection(node Node) (resource, operation string, expression bool) {
	resource, resourceIsExpression := chatSelector(node, "resource", "workflow")
	if resourceIsExpression {
		return resource, "", true
	}
	operation, operationIsExpression := chatSelector(node, "operation", kilasFlowDefaultOperation[resource])
	return resource, operation, operationIsExpression
}

// refuseUnsupportedKilasFlow names what the native node does not do. A
// version other than 1, a resource or operation it lacks, a value it does not
// run or a parameter it would not honour arrives as the placeholder.
func refuseUnsupportedKilasFlow(node Node) string {
	if node.TypeVersion != 0 && node.TypeVersion != 1 {
		return fmt.Sprintf("this n8n node is version %v, and KilasFlow's node reads version 1's parameters", node.TypeVersion) + kilasFlowRefusalTail
	}
	resource, operation, expression := kilasFlowSelection(node)
	if expression {
		// Not left to the run, as some nodes' are: an expression could pick
		// workflow create or delete, and which parameters to carry, and how,
		// depends on the operation.
		return "this n8n node picks its resource or operation by expression, and the import has to know which to carry its parameters; " +
			"set them to fixed values: " + kilasFlowRuns + kilasFlowRefusalTail
	}
	if reason, refused := kilasFlowRefusedResources[resource]; refused {
		return fmt.Sprintf("this n8n node's %s resource %s: %s", resource, reason, kilasFlowRuns) + kilasFlowRefusalTail
	}
	selected := resource + "." + operation
	if reason, refused := kilasFlowRefusedOperations[selected]; refused {
		return fmt.Sprintf("this n8n node runs %s: %s, which %s; KilasFlow's node does not: %s", resource, operation, reason, kilasFlowRuns) + kilasFlowRefusalTail
	}
	if _, runs := kilasFlowParameters[selected]; !runs {
		return fmt.Sprintf("this n8n node runs %s: %s, which KilasFlow's node does not: %s", resource, operation, kilasFlowRuns) + kilasFlowRefusalTail
	}
	var unknown []string
	for _, key := range sortedKeys(node.Parameters) {
		if key != "resource" && key != "operation" && key != "requestOptions" && !kilasFlowParameters[selected][key] {
			unknown = append(unknown, key)
		}
	}
	for _, collection := range []string{"filters", "options", "additionalFields"} {
		for _, key := range unknownKeys(node.Parameters[collection], kilasFlowCollections[selected][collection]) {
			unknown = append(unknown, collection+"."+key)
		}
	}
	if len(unknown) > 0 {
		sort.Strings(unknown)
		return fmt.Sprintf("this n8n node sets %s, which KilasFlow's node does not read for %s %s: %s",
			strings.Join(unknown, ", "), resource, operation, kilasFlowRuns) + kilasFlowRefusalTail
	}
	filters, _ := node.Parameters["filters"].(map[string]any)
	if project := filters["projectId"]; selected == "workflow.getAll" && !ignorableMarkdownOption(project) {
		return "this n8n node lists the workflows of one n8n project, and this server has no projects: a workspace is one tenant, " +
			"so the listing would return every workflow of it instead" + kilasFlowRefusalTail
	}
	if status, isText := filters["status"].(string); selected == "execution.getAll" && isText && status != "" &&
		!strings.HasPrefix(status, "=") && !kilasFlowStatuses[status] {
		return fmt.Sprintf("this n8n node filters executions by status %q, which KilasFlow's node does not: it filters by success, error and waiting, "+
			"and by running, queued and cancelled", status) + kilasFlowRefusalTail
	}
	return ""
}

// kilasFlowToKilas carries version 1's parameters across under their own
// names, with three changes: the execution option n8n calls activeWorkflows
// (its label is Include Execution Details) is includeData, the workflow
// filter of an execution listing is a plain ID, and n8n's request options
// are dropped. The n8nApi credential is left behind with a note: the node
// needs none, because it acts on this workspace.
func kilasFlowToKilas(node Node) (map[string]any, []Unsupported) {
	resource, operation, _ := kilasFlowSelection(node)
	selected := resource + "." + operation
	issues := []Unsupported{}
	parameters := make(map[string]any, len(node.Parameters)+2)
	for _, key := range sortedKeys(node.Parameters) {
		switch key {
		case "requestOptions", "additionalFields":
			continue
		}
		parameters[key] = fromN8NTree(node.Parameters[key])
	}
	parameters["resource"] = resource
	parameters["operation"] = operation
	if _, present := parameters["returnAll"]; !present && selected == "workflow.getAll" {
		// n8n's workflow listing returns everything unless told otherwise;
		// this node's default is a limit, so the import writes n8n's.
		parameters["returnAll"] = true
	}

	if _, present := node.Parameters["workflowId"]; present {
		locator, issue := kilasFlowWorkflowLocator(node.Parameters["workflowId"], "workflowId")
		parameters["workflowId"] = locator
		issues = append(issues, issue...)
	}
	if filters, isObject := parameters["filters"].(map[string]any); isObject {
		source, _ := node.Parameters["filters"].(map[string]any)
		if _, present := source["workflowId"]; present {
			value, issue := kilasFlowWorkflowFilter(source["workflowId"])
			if value == nil {
				delete(filters, "workflowId")
			} else {
				filters["workflowId"] = value
			}
			issues = append(issues, issue...)
		}
		delete(filters, "projectId")
		if excluded, present := source["excludePinnedData"]; present {
			delete(filters, "excludePinnedData")
			if excluded != true {
				issues = append(issues, Unsupported{
					Severity: SeverityLossy, Field: "filters.excludePinnedData",
					Reason: "n8n's listing could include each workflow's pinned data; KilasFlow's never does, so a later node that read it gets nothing",
				})
			}
		}
	}
	if options, isObject := parameters["options"].(map[string]any); isObject {
		if value, present := options["activeWorkflows"]; present {
			delete(options, "activeWorkflows")
			options["includeData"] = value
		}
	}

	if requestOptions, isObject := node.Parameters["requestOptions"].(map[string]any); isObject {
		for _, key := range sortedKeys(requestOptions) {
			if ignorableRequestOption(requestOptions[key]) {
				continue
			}
			issues = append(issues, Unsupported{
				Severity: SeverityDropped, Field: "requestOptions." + key,
				Reason: fmt.Sprintf("n8n's request option %q is not carried: the node makes no HTTP request, it reads this workspace directly", key),
			})
		}
	}
	if _, used := node.Credentials[kilasFlowN8NCredential]; used {
		issues = append(issues, Unsupported{
			Severity: SeverityLossy, Field: "credentials",
			Reason: "the n8nApi credential is not carried and none is needed: the node now acts on this workspace, the one the workflow " +
				"is imported into, rather than on the n8n instance the credential pointed at",
		})
	}
	issues = append(issues, Unsupported{
		Severity: SeverityLossy, Field: "operation",
		Reason: "the node returns this server's own workflow and execution objects rather than n8n's: a workflow's tags are names, its nodes " +
			"and connections are KilasFlow's document form, and an execution's status reads succeeded, failed, waiting, running, queued or " +
			"cancelled, with its run data under data when Include execution details is on; check the expressions that read its output",
	})
	return parameters, issues
}

// kilasFlowWorkflowLocator imports the workflow a workflow operation acts on.
// It arrives by ID, whatever mode it left n8n in: a list selection or a URL
// holds an ID from that instance. A reference to the workflow itself carries
// across as one; any other ID is n8n's, and says so until it is set or
// mapped.
func kilasFlowWorkflowLocator(value any, field string) (map[string]any, []Unsupported) {
	if n8nSelfWorkflowReference(value) {
		return property.WriteLocator(property.Locator{Mode: "id", Value: expressionValue(n8nSelfWorkflowTemplate)}), nil
	}
	raw := value
	if locator, ok := property.ReadLocator(value); ok {
		raw = locator.Value
	} else if object, isObject := value.(map[string]any); isObject {
		raw = object["value"]
	}
	if id := n8nWorkflowReferenceID(value); id != "" {
		raw = id
	}
	converted := fromN8NValue(raw)
	issues := []Unsupported(nil)
	if text, isText := converted.(string); isText && text != "" {
		issues = append(issues, Unsupported{
			Severity: SeverityBlocking, Field: field,
			Reason: "the workflow is identified by its n8n workflow ID, which does not exist on this server; " +
				"set it to the KilasFlow workflow this node should act on, or map the ID when importing",
		})
	}
	return property.WriteLocator(property.Locator{Mode: "id", Value: converted}), issues
}

// kilasFlowWorkflowFilter imports an execution listing's workflow filter, a
// locator in n8n, as the plain ID the node reads.
func kilasFlowWorkflowFilter(value any) (any, []Unsupported) {
	locator, issues := kilasFlowWorkflowLocator(value, "filters.workflowId")
	read, _ := property.ReadLocator(locator)
	if read.Value == "" || read.Value == nil {
		return nil, nil
	}
	return read.Value, issues
}

// kilasFlowToN8N writes the parameters back as n8n's version 1 saves them,
// with the n8nApi credential the n8n node needs left for the user to attach.
func kilasFlowToN8N(node workflow.Node) (map[string]any, []Lossy) {
	parameters := make(map[string]any, len(node.Parameters))
	for key, value := range node.Parameters {
		parameters[key] = toN8NTree(value)
	}
	lossy := []Lossy{{
		Severity: SeverityLossy, Field: "credentials",
		Reason: "n8n's node calls an n8n instance's API, so it needs an n8nApi credential for the instance it should act on: attach one in n8n",
	}}
	resource, _ := parameters["resource"].(string)
	if resource == "" {
		resource = "workflow"
	}
	operation, isText := parameters["operation"].(string)
	if !isText {
		return parameters, lossy
	}
	if operation == "" {
		operation = kilasFlowDefaultOperation[resource]
	}
	selected := resource + "." + operation
	if locator, ok := property.ReadLocator(node.Parameters["workflowId"]); ok {
		parameters["workflowId"] = map[string]any{"__rl": true, "mode": "id", "value": toN8NValue(locator.Value)}
	}
	if filters, isObject := parameters["filters"].(map[string]any); isObject {
		if value, present := filters["workflowId"]; present {
			if text, _ := value.(string); text == "" {
				delete(filters, "workflowId")
			} else {
				filters["workflowId"] = map[string]any{"__rl": true, "mode": "id", "value": value}
			}
		}
		if status, _ := filters["status"].(string); status != "" && !strings.HasPrefix(status, "=") && !kilasFlowStatuses[status] {
			lossy = append(lossy, Lossy{
				Severity: SeverityLossy, Field: "filters.status",
				Reason: fmt.Sprintf("n8n's node filters executions by success, error and waiting only; the status %q was written as it is and n8n will not accept it", status),
			})
		}
	}
	if options, isObject := parameters["options"].(map[string]any); isObject {
		if value, present := options["includeData"]; present {
			delete(options, "includeData")
			options["activeWorkflows"] = value
		}
	}
	returnAll, _ := parameters["returnAll"].(bool)
	switch selected {
	case "workflow.getAll":
		// n8n's default here is every workflow, this node's a limit, so a
		// limited listing says so outright.
		if returnAll {
			delete(parameters, "returnAll")
		} else if _, present := parameters["returnAll"]; !present {
			parameters["returnAll"] = false
		}
	case "execution.getAll":
		if value, present := parameters["returnAll"]; present && value == false {
			delete(parameters, "returnAll")
		}
	}
	if kilasFlowParameters[selected] != nil {
		keepRead(parameters, kilasFlowParameters[selected], kilasFlowCollections[selected])
	}
	if resource == "workflow" {
		delete(parameters, "resource")
	}
	if operation == kilasFlowDefaultOperation[resource] {
		delete(parameters, "operation")
	}
	return parameters, lossy
}

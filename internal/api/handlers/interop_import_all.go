package handlers

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/danielgtaylor/huma/v2"

	"github.com/kilaslab/kilas-flow/internal/credentials"
	"github.com/kilaslab/kilas-flow/internal/datastore"
	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

const (
	// importAllWorkflows is the most workflows one import takes.
	importAllWorkflows = 1000
	// importAllMappings is the most entries its workflowIds and credentials take.
	importAllMappings = 1000
)

// What became of one workflow of an import.
const (
	importedStatus = "imported"
	readyStatus    = "ready"
	failedStatus   = "failed"
	skippedStatus  = "skipped"
)

type importWorkflowsInput struct {
	SkillsUsed string `header:"X-KilasFlow-Skills-Used" doc:"Comma-separated names of the skills an agent used to make this call, recorded on the revisions it creates"`
	Body       struct {
		Files           []ImportFile             `json:"files" minItems:"1" maxItems:"1000" doc:"What n8n exported"`
		Preview         bool                     `json:"preview,omitempty" doc:"Answer with the report only, and save nothing"`
		WorkflowIDs     map[string]string        `json:"workflowIds,omitempty" maxProperties:"1000" doc:"Maps an n8n workflow ID to a KilasFlow workflow that is here already. Calls to it are connected to that workflow, and if the files hold it, it is skipped. The workflowIds of an earlier answer fit here, to go on where it ended"`
		Credentials     []ImportCredentialChoice `json:"credentials,omitempty" maxItems:"1000" doc:"Which credential of this workspace takes the place of an n8n credential"`
		ConnectByName   bool                     `json:"connectByName,omitempty" doc:"Also attach the credentials and use the data tables of this workspace that have the same name as in n8n. A credential needs a type that fits too, and there must be only one"`
		IncludeArchived bool                     `json:"includeArchived,omitempty" doc:"Import the workflows that are archived in n8n too"`
	}
}

// ImportFile is one file of an n8n export.
type ImportFile struct {
	Name    string          `json:"name,omitempty" doc:"The file's name, for the report"`
	Content json.RawMessage `json:"content" doc:"The file as n8n wrote it: one workflow, a list of workflows, the answer of n8n's API or a template. Its text in a string works too"`
}

// ImportCredentialChoice stands a credential of the workspace in for one of n8n.
type ImportCredentialChoice struct {
	Type         string `json:"type" doc:"The credential's type in n8n, as the report gives it"`
	Name         string `json:"name" doc:"The credential's name in n8n, as the report gives it"`
	CredentialID string `json:"credentialId" doc:"The credential of this workspace to attach instead"`
}

type importWorkflowsOutput struct{ Body ImportAllResource }

// ImportAllResource reports an import of several workflows.
type ImportAllResource struct {
	Preview bool `json:"preview" doc:"Whether nothing was saved"`
	// Found counts the workflows in the files, and the others what became of
	// them.
	Found    int `json:"found" doc:"The workflows that the files hold"`
	Imported int `json:"imported" doc:"How many were saved as drafts, or would be"`
	Blocked  int `json:"blocked" doc:"How many of those can't run before something is settled"`
	Failed   int `json:"failed"`
	Skipped  int `json:"skipped"`
	// Workflows is in the order they need attention.
	Workflows        []ImportAllWorkflow    `json:"workflows" doc:"Every workflow, in the order they need attention: first those that failed, then those with the most blocking issues"`
	Credentials      []ImportAllCredential  `json:"credentials" doc:"The n8n credentials that the workflows use. Their secrets are not in an export"`
	DataTables       []ImportAllTable       `json:"dataTables" doc:"The n8n data tables that the workflows use. An export doesn't hold them"`
	UnsupportedNodes []ImportAllPlaceholder `json:"unsupportedNodes" doc:"The n8n node types that have no node here, each with how many nodes wait for a replacement"`
	MissingWorkflows []ImportAllMissing     `json:"missingWorkflows" doc:"The workflows that are called but were not imported"`
	WorkflowIDs      map[string]string      `json:"workflowIds" doc:"Each n8n workflow ID with the KilasFlow workflow it became or stood for"`
}

// ImportAllWorkflow is what became of one workflow.
type ImportAllWorkflow struct {
	File          string `json:"file,omitempty"`
	N8NWorkflowID string `json:"n8nWorkflowId,omitempty"`
	Name          string `json:"name"`
	Status        string `json:"status" enum:"imported,ready,failed,skipped" doc:"imported is saved as a draft; ready would be, in a preview"`
	Reason        string `json:"reason,omitempty" doc:"Why it failed or was skipped, or what is wrong beside its issues"`
	WorkflowID    string `json:"workflowId,omitempty" doc:"The KilasFlow workflow it became"`
	ActiveInN8N   bool   `json:"activeInN8n" doc:"Whether it was active in n8n. An import activates nothing"`
	Archived      bool   `json:"archived" doc:"Whether it is archived in n8n"`
	NameTaken     bool   `json:"nameTaken" doc:"Whether the workspace had a workflow of this name already"`
	Blocking      int    `json:"blocking"`
	Lossy         int    `json:"lossy"`
	Dropped       int    `json:"dropped"`
	// Issues is the workflow's import report, which is saved with it too.
	Issues   []n8n.ImportIssue      `json:"issues"`
	Webhooks []WebhookRouteResource `json:"webhooks"`
}

// ImportAllCredential is one n8n credential and the nodes that wait for it.
type ImportAllCredential struct {
	Type       string   `json:"type" doc:"The type in n8n"`
	Name       string   `json:"name" doc:"The name in n8n"`
	LocalTypes []string `json:"localTypes" doc:"The credential types here that can take its place, the likeliest first. Empty if KilasFlow has none"`
	Nodes      int      `json:"nodes" doc:"How many nodes use it"`
	Attached   int      `json:"attached" doc:"How many of them have a credential of this workspace now"`
	Workflows  []string `json:"workflows" doc:"The names of the workflows that use it"`
	// SameName are this workspace's credentials that could be attached.
	SameName []ImportAllCredentialMatch `json:"sameName" doc:"The credentials of this workspace with the same name and a type that fits"`
}

// ImportAllCredentialMatch is a credential of the workspace.
type ImportAllCredentialMatch struct {
	ID   string `json:"id"`
	Type string `json:"type"`
}

// ImportAllTable is a data table of n8n and the nodes that work with it.
type ImportAllTable struct {
	Name      string   `json:"name" doc:"The name in n8n, or its ID there if the file doesn't say"`
	Nodes     int      `json:"nodes" doc:"How many nodes use it"`
	Connected int      `json:"connected" doc:"How many of them use the data table of this workspace with that name now"`
	Workflows []string `json:"workflows" doc:"The names of the workflows that use it"`
}

// ImportAllPlaceholder is an n8n node type without a node here.
type ImportAllPlaceholder struct {
	Type            string   `json:"type"`
	Nodes           int      `json:"nodes"`
	Workflows       []string `json:"workflows"`
	Replacement     string   `json:"replacement,omitempty" doc:"What to use instead"`
	ReplacementType string   `json:"replacementType,omitempty"`
}

// ImportAllMissing is a workflow that is called and is not there.
type ImportAllMissing struct {
	N8NWorkflowID string   `json:"n8nWorkflowId"`
	Name          string   `json:"name,omitempty" doc:"Its name, if the files hold it"`
	CalledBy      []string `json:"calledBy" doc:"The names of the workflows that call it or name it as their error workflow"`
}

func (handler *Interop) registerImportAll(api huma.API) {
	huma.Register(api, huma.Operation{
		OperationID: "import-workflows", Method: http.MethodPost, Path: "/workflows/import-all",
		Summary: "Import every workflow of an n8n export",
		Description: "Imports all workflows of one or more n8n export files in one go, as drafts. Calls between them, and the error " +
			"workflows they name, are connected to the imported workflows. A workflow that can't be imported is listed with its reason " +
			"and the others are imported all the same, so the answer is 200 either way. Nothing is activated, and credentials are " +
			"listed by name, for an export holds no secrets. With preview the answer is the same report and nothing is saved. " +
			"The body may be 16 MiB and hold 1,000 workflows.",
		Tags:            []string{"Interop"},
		MaxBodyBytes:    importAsyncMaxBodyBytes,
		BodyReadTimeout: importBodyReadTimeout,
		Middlewares: huma.Middlewares{func(ctx huma.Context, next func(huma.Context)) {
			holdImportFile(handler.api, handler.importMemory, ctx, next)
		}},
		// The check reads the whole body into values, which take many times its
		// size. ImportAll makes the same checks.
		SkipValidateBody: true,
	}, handler.ImportAll)
}

// importItem is one workflow of an import, before it has a result.
type importItem struct {
	file   string
	source n8n.SourceWorkflow
	// id is the KilasFlow workflow it will be. Empty once it can't be one.
	id     string
	report ImportAllWorkflow
}

// ImportAll imports the workflows of several files together.
func (handler *Interop) ImportAll(ctx context.Context, input *importWorkflowsInput) (*importWorkflowsOutput, error) {
	if handler.workflows == nil {
		return nil, huma.Error503ServiceUnavailable("workflow storage unavailable")
	}
	body := &input.Body
	switch {
	case len(body.Files) == 0:
		return nil, huma.Error422UnprocessableEntity("files: send at least one file that n8n exported")
	case len(body.Files) > importAllWorkflows:
		return nil, huma.Error422UnprocessableEntity(fmt.Sprintf("files: at most %d in one import", importAllWorkflows))
	case len(body.WorkflowIDs) > importAllMappings:
		return nil, huma.Error422UnprocessableEntity(fmt.Sprintf("workflowIds: at most %d entries", importAllMappings))
	case len(body.Credentials) > importAllMappings:
		return nil, huma.Error422UnprocessableEntity(fmt.Sprintf("credentials: at most %d entries", importAllMappings))
	}
	tenant := handler.tenants.Resolve(ctx)
	options, err := handler.importOptions(ctx, body.WorkflowIDs)
	if err != nil {
		return nil, err
	}
	wallet, err := handler.importWallet(ctx, tenant, body.Credentials, body.ConnectByName)
	if err != nil {
		return nil, err
	}
	names, err := handler.workflowNames(ctx, tenant)
	if err != nil {
		return nil, err
	}

	items, err := splitImportFiles(body.Files)
	if err != nil {
		return nil, err
	}
	body.Files = nil

	// Every workflow gets its ID before the first is saved, so that a call finds
	// its target whatever the order, in a circle too.
	here := options.WorkflowIDs
	connected := make(map[string]string, len(items)+len(here))
	for from, to := range here {
		connected[from] = to
	}
	sourceNames := map[string]string{}
	for index := range items {
		item := &items[index]
		if item.report.Status == failedStatus {
			continue
		}
		n8nID := item.source.ID
		if n8nID != "" && sourceNames[n8nID] == "" {
			sourceNames[n8nID] = item.source.Name
		}
		if target, ok := here[n8nID]; ok && n8nID != "" {
			item.skip("it is here already")
			item.report.WorkflowID = target
			continue
		}
		if _, twice := connected[n8nID]; twice && n8nID != "" {
			item.skip("the files hold another workflow with the same n8n ID")
			continue
		}
		if item.source.Archived && !body.IncludeArchived {
			item.skip("it is archived in n8n")
			continue
		}
		if item.id, err = workflow.NewID("wf"); err != nil {
			return nil, serverProblem(ctx, "could not name the imported workflows", err)
		}
		if n8nID != "" {
			connected[n8nID] = item.id
		}
	}

	// One that can't be imported is found before any is saved, so that no other
	// is connected to it. Each is translated twice rather than kept, for an
	// export of hundreds takes many times its size as values.
	catalog := workflow.CatalogFor(handler.catalog, tenant.ID)
	for index := range items {
		item := &items[index]
		if item.id == "" {
			continue
		}
		result, err := item.translate(catalog, connected)
		if err == nil {
			err = n8n.CheckDraft(result.Document)
		}
		if err != nil {
			item.fail(err)
			if item.source.ID != "" {
				delete(connected, item.source.ID)
			}
		}
	}

	// A client that gives up halfway must not leave workflows that call ones
	// which were never saved.
	ctx = context.WithoutCancel(ctx)
	sum := newImportSum(body.Preview, wallet, sourceNames)
	for index := range items {
		item := &items[index]
		if item.id == "" {
			continue
		}
		result, err := item.translate(catalog, connected)
		if err != nil {
			item.fail(err)
			continue
		}
		uses := n8n.CredentialUses(item.source.Payload, result)
		left := n8n.AttachCredentials(&result, uses, wallet.pick)
		tables := n8n.ConnectTables(&result, wallet.pickTable)
		result.Document.ID = item.id
		report := &item.report
		report.Name = result.Document.Name
		report.NameTaken = names[report.Name]
		report.Issues = result.Unsupported
		if report.Issues == nil {
			report.Issues = []n8n.ImportIssue{}
		}
		report.Status = readyStatus
		if !body.Preview {
			stored, webhooks, err := handler.saveImported(ctx, input.SkillsUsed, result.Document, report.Issues)
			if err != nil && stored.ID == "" {
				item.fail(err)
				delete(connected, item.source.ID)
				continue
			}
			if err != nil {
				report.Reason = failureReason(err)
			}
			report.Status, report.WorkflowID = importedStatus, item.id
			report.Webhooks = append(report.Webhooks, webhooks...)
		}
		for _, issue := range report.Issues {
			switch issue.Severity {
			case n8n.SeverityBlocking:
				report.Blocking++
			case n8n.SeverityLossy:
				report.Lossy++
			case n8n.SeverityDropped:
				report.Dropped++
			}
		}
		sum.add(report.Name, result, uses, left, tables)
		item.source.Payload = nil
	}
	return &importWorkflowsOutput{Body: sum.resource(items, connected)}, nil
}

// splitImportFiles takes the files apart into workflows. A file that can't be
// read is an item of its own, which failed.
func splitImportFiles(files []ImportFile) ([]importItem, error) {
	items := []importItem{}
	for index := range files {
		file := files[index]
		files[index].Content = nil
		found, err := n8n.SplitExport(file.Content, importAllWorkflows)
		if err != nil {
			items = append(items, importItem{file: file.Name, report: ImportAllWorkflow{File: file.Name}})
			items[len(items)-1].fail(err)
			continue
		}
		for _, source := range found {
			items = append(items, importItem{file: file.Name, source: source, report: ImportAllWorkflow{
				File: file.Name, N8NWorkflowID: source.ID, Name: source.Name, ActiveInN8N: source.Active, Archived: source.Archived,
				Issues: []n8n.ImportIssue{}, Webhooks: []WebhookRouteResource{},
			}})
		}
		if len(items) > importAllWorkflows {
			return nil, huma.Error422UnprocessableEntity(fmt.Sprintf("the files hold more than %d workflows; import them in parts", importAllWorkflows))
		}
	}
	return items, nil
}

func (item *importItem) skip(reason string) {
	item.report.Status, item.report.Reason = skippedStatus, reason
}

// fail records why the workflow is not imported, and takes it out of the import.
func (item *importItem) fail(err error) {
	item.id, item.source.Payload = "", nil
	item.report = ImportAllWorkflow{
		File: item.file, N8NWorkflowID: item.source.ID, Name: item.source.Name, ActiveInN8N: item.source.Active, Archived: item.source.Archived,
		Status: failedStatus, Reason: failureReason(err),
		Issues: []n8n.ImportIssue{}, Webhooks: []WebhookRouteResource{},
	}
}

// failureReason is the sentence of a problem answer without its status.
func failureReason(err error) string {
	var problem *huma.ErrorModel
	if errors.As(err, &problem) && problem.Detail != "" {
		return problem.Detail
	}
	return err.Error()
}

func (item *importItem) translate(catalog workflow.Catalog, connected map[string]string) (n8n.ImportResult, error) {
	result, err := n8n.ImportWith(item.source.Payload, catalog, n8n.ImportOptions{ID: item.source.ID, WorkflowIDs: connected})
	if err == nil && item.source.Named {
		result.Document.Name = item.source.Name
	}
	return result, err
}

// workflowNames are the names that the workspace's workflows have.
func (handler *Interop) workflowNames(ctx context.Context, tenant repository.TenantScope) (map[string]bool, error) {
	names := map[string]bool{}
	for filter := (repository.WorkflowFilter{Limit: 200}); ; {
		page, err := handler.workflows.ListSummaries(ctx, tenant, filter)
		if err != nil {
			return nil, serverProblem(ctx, "could not list the workflows of this workspace", err)
		}
		for _, summary := range page.Workflows {
			names[summary.Name] = true
		}
		if page.NextCursor == "" || page.NextCursor == filter.Cursor {
			return names, nil
		}
		filter.Cursor = page.NextCursor
	}
}

// importCredential names an n8n credential, as the report and the choices do.
type importCredential struct{ kind, name string }

// importTables lists a workspace's data tables.
type importTables interface {
	ListDatastores(ctx context.Context, tenantID string) ([]datastore.Datastore, error)
}

// importWallet is what the workspace has to attach.
type importWallet struct {
	chosen map[importCredential]credentials.Record
	byName map[string][]credentials.Record
	// tables are its data tables by their name in lower case, which no two share.
	tables map[string]datastore.Datastore
	// attach is whether what has the same name is used without being chosen.
	attach bool
}

func (handler *Interop) importWallet(ctx context.Context, tenant repository.TenantScope, choices []ImportCredentialChoice, attach bool) (importWallet, error) {
	wallet := importWallet{chosen: map[importCredential]credentials.Record{}, byName: map[string][]credentials.Record{}, attach: attach}
	if attach && handler.tables != nil {
		tables, err := handler.tables.ListDatastores(ctx, tenant.ID)
		if err != nil {
			return wallet, serverProblem(ctx, "could not list the data tables of this workspace", err)
		}
		wallet.tables = make(map[string]datastore.Datastore, len(tables))
		for _, table := range tables {
			wallet.tables[strings.ToLower(table.Name)] = table
		}
	}
	if handler.credentials == nil {
		if len(choices) > 0 {
			return wallet, huma.Error503ServiceUnavailable("credential storage unavailable: no credential can be attached")
		}
		return wallet, nil
	}
	records, err := handler.credentials.List(ctx, tenant)
	if err != nil {
		return wallet, serverProblem(ctx, "could not list the credentials of this workspace", err)
	}
	byID := make(map[string]credentials.Record, len(records))
	for _, record := range records {
		byID[record.ID] = record
		wallet.byName[record.Name] = append(wallet.byName[record.Name], record)
	}
	for _, choice := range choices {
		record, ok := byID[strings.TrimSpace(choice.CredentialID)]
		if !ok {
			return wallet, huma.Error422UnprocessableEntity(fmt.Sprintf("credentials: there is no credential %q in this workspace", choice.CredentialID))
		}
		wallet.chosen[importCredential{choice.Type, choice.Name}] = record
	}
	return wallet, nil
}

// pick is the credential to attach for a use, if there is one.
func (wallet importWallet) pick(use n8n.CredentialUse) (localType, id string, ok bool) {
	if record, chosen := wallet.chosen[importCredential{use.Type, use.Name}]; chosen {
		return record.Type, record.ID, true
	}
	if !wallet.attach {
		return "", "", false
	}
	if same := wallet.sameName(use); len(same) == 1 {
		return same[0].Type, same[0].ID, true
	}
	return "", "", false
}

// pickTable is the data table to use for one of n8n's.
func (wallet importWallet) pickTable(name string) (id, localName string, ok bool) {
	table, ok := wallet.tables[strings.ToLower(strings.TrimSpace(name))]
	return table.ID, table.Name, ok
}

func (wallet importWallet) sameName(use n8n.CredentialUse) []credentials.Record {
	if use.Name == "" {
		return nil
	}
	fitting := []credentials.Record{}
	for _, record := range wallet.byName[use.Name] {
		if slices.Contains(use.LocalTypes, record.Type) {
			fitting = append(fitting, record)
		}
	}
	return fitting
}

// importSum collects what the workflows of an import have in common.
type importSum struct {
	preview      bool
	wallet       importWallet
	sourceNames  map[string]string
	credentials  map[importCredential]*ImportAllCredential
	tables       map[string]*ImportAllTable
	placeholders map[string]*ImportAllPlaceholder
	// calls are the workflows that name an n8n workflow, by its ID.
	calls map[string][]string
}

func newImportSum(preview bool, wallet importWallet, sourceNames map[string]string) *importSum {
	return &importSum{
		preview: preview, wallet: wallet, sourceNames: sourceNames,
		credentials:  map[importCredential]*ImportAllCredential{},
		tables:       map[string]*ImportAllTable{},
		placeholders: map[string]*ImportAllPlaceholder{},
		calls:        map[string][]string{},
	}
}

// add counts one workflow that is imported, or would be.
func (sum *importSum) add(name string, result n8n.ImportResult, uses, left []n8n.CredentialUse, tables []n8n.TableUse) {
	waiting := map[string]bool{}
	for _, use := range left {
		waiting[use.NodeID+" "+use.Type] = true
	}
	for _, use := range uses {
		key := importCredential{use.Type, use.Name}
		entry := sum.credentials[key]
		if entry == nil {
			entry = &ImportAllCredential{Type: use.Type, Name: use.Name, LocalTypes: []string{}, Workflows: []string{}, SameName: []ImportAllCredentialMatch{}}
			sum.credentials[key] = entry
		}
		entry.Nodes++
		if !waiting[use.NodeID+" "+use.Type] {
			entry.Attached++
		}
		entry.Workflows = appendOnce(entry.Workflows, name)
		for _, local := range use.LocalTypes {
			entry.LocalTypes = appendOnce(entry.LocalTypes, local)
		}
		for _, record := range sum.wallet.sameName(use) {
			entry.SameName = appendOnce(entry.SameName, ImportAllCredentialMatch{ID: record.ID, Type: record.Type})
		}
	}
	for _, use := range tables {
		entry := sum.tables[use.Name]
		if entry == nil {
			entry = &ImportAllTable{Name: use.Name}
			sum.tables[use.Name] = entry
		}
		entry.Nodes++
		if use.Connected {
			entry.Connected++
		}
		entry.Workflows = appendOnce(entry.Workflows, name)
	}
	for _, found := range n8n.Placeholders(result) {
		entry := sum.placeholders[found.Type]
		if entry == nil {
			entry = &ImportAllPlaceholder{Type: found.Type, Replacement: found.Replacement, ReplacementType: found.ReplacementType}
			sum.placeholders[found.Type] = entry
		}
		entry.Nodes += found.Nodes
		entry.Workflows = appendOnce(entry.Workflows, name)
	}
	for _, reference := range result.WorkflowReferences {
		sum.calls[reference.N8NWorkflowID] = appendOnce(sum.calls[reference.N8NWorkflowID], name)
	}
}

func appendOnce[T comparable](list []T, value T) []T {
	if slices.Contains(list, value) {
		return list
	}
	return append(list, value)
}

// resource is the answer, what needs attention most first.
func (sum *importSum) resource(items []importItem, connected map[string]string) ImportAllResource {
	answer := ImportAllResource{
		Preview: sum.preview, Found: len(items), Workflows: make([]ImportAllWorkflow, 0, len(items)),
		Credentials: []ImportAllCredential{}, DataTables: []ImportAllTable{}, UnsupportedNodes: []ImportAllPlaceholder{}, MissingWorkflows: []ImportAllMissing{},
		WorkflowIDs: connected,
	}
	if sum.preview {
		// The IDs of a preview name nothing.
		answer.WorkflowIDs = map[string]string{}
	}
	for _, item := range items {
		report := item.report
		if report.Name == "" {
			report.Name = cmp.Or(report.File, "Imported workflow")
		}
		switch report.Status {
		case failedStatus:
			answer.Failed++
		case skippedStatus:
			answer.Skipped++
		default:
			answer.Imported++
			if report.Blocking > 0 {
				answer.Blocked++
			}
		}
		answer.Workflows = append(answer.Workflows, report)
	}
	rank := func(report ImportAllWorkflow) int {
		switch {
		case report.Status == failedStatus:
			return 0
		case report.Status == skippedStatus:
			return 2
		}
		return 1
	}
	slices.SortStableFunc(answer.Workflows, func(a, b ImportAllWorkflow) int {
		return cmp.Or(cmp.Compare(rank(a), rank(b)), cmp.Compare(b.Blocking, a.Blocking),
			cmp.Compare(b.Lossy+b.Dropped, a.Lossy+a.Dropped))
	})
	for _, entry := range sum.credentials {
		answer.Credentials = append(answer.Credentials, *entry)
	}
	slices.SortFunc(answer.Credentials, func(a, b ImportAllCredential) int {
		return cmp.Or(cmp.Compare(b.Nodes-b.Attached, a.Nodes-a.Attached), cmp.Compare(b.Nodes, a.Nodes),
			cmp.Compare(a.Name, b.Name), cmp.Compare(a.Type, b.Type))
	})
	for _, entry := range sum.tables {
		answer.DataTables = append(answer.DataTables, *entry)
	}
	slices.SortFunc(answer.DataTables, func(a, b ImportAllTable) int {
		return cmp.Or(cmp.Compare(b.Nodes-b.Connected, a.Nodes-a.Connected), cmp.Compare(a.Name, b.Name))
	})
	for _, entry := range sum.placeholders {
		answer.UnsupportedNodes = append(answer.UnsupportedNodes, *entry)
	}
	slices.SortFunc(answer.UnsupportedNodes, func(a, b ImportAllPlaceholder) int {
		return cmp.Or(cmp.Compare(b.Nodes, a.Nodes), cmp.Compare(a.Type, b.Type))
	})
	for id, callers := range sum.calls {
		if _, there := connected[id]; !there {
			answer.MissingWorkflows = append(answer.MissingWorkflows, ImportAllMissing{N8NWorkflowID: id, Name: sum.sourceNames[id], CalledBy: callers})
		}
	}
	slices.SortFunc(answer.MissingWorkflows, func(a, b ImportAllMissing) int {
		return cmp.Or(cmp.Compare(len(b.CalledBy), len(a.CalledBy)), cmp.Compare(a.N8NWorkflowID, b.N8NWorkflowID))
	})
	return answer
}

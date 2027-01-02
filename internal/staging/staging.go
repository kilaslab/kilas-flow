// Package staging serves one revision of a workflow's API beside the one in
// production, at an address of its own and with credentials and data of its own,
// and moves it to production or production back.
//
// Nothing moves on its own: saving a draft changes neither side, staging changes
// when somebody stages, and production when somebody promotes or goes back.
package staging

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/activation"
	"github.com/kilaslab/kilas-flow/internal/credentials"
	"github.com/kilaslab/kilas-flow/internal/datastore"
	"github.com/kilaslab/kilas-flow/internal/endpointaddr"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/webhook"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// Store is the workflow store: *repository.GORMWorkflowStore.
type Store interface {
	repository.StagingRepository
	repository.EndpointRepository
	Get(ctx context.Context, tenant repository.TenantScope, workflowID string) (workflow.StoredWorkflow, error)
	GetVersionByID(ctx context.Context, tenant repository.TenantScope, workflowID, versionID string) (workflow.Version, error)
}

// Credentials reads a credential's name and type, never its secret.
type Credentials interface {
	Get(ctx context.Context, tenant repository.TenantScope, credentialID string) (credentials.Record, error)
}

// DataTables lists a workspace's data tables.
type DataTables interface {
	ListDatastores(ctx context.Context, tenantID string) ([]datastore.Datastore, error)
}

// Variables reads a workspace's variables.
type Variables interface {
	ListVariables(ctx context.Context, tenant repository.TenantScope) ([]repository.Variable, error)
}

// Service stages, promotes and goes back.
type Service struct {
	store       Store
	catalog     workflow.Catalog
	activation  *activation.Manager
	credentials Credentials
	tables      DataTables
	variables   Variables
	address     endpointaddr.Address
	guard       Guard
}

// New composes the service. tables may be nil on a server without data tables,
// and variables on one without variables.
func New(store Store, catalog workflow.Catalog, manager *activation.Manager, credentials Credentials, tables DataTables, variables Variables, address endpointaddr.Address) *Service {
	return &Service{store: store, catalog: catalog, activation: manager, credentials: credentials, tables: tables, variables: variables, address: address}
}

// ErrNotStaged is a promote of a workflow that has nothing on staging.
var ErrNotStaged = errors.New("nothing is on staging: stage a revision first")

// ErrStagingChanged is a promote of a revision that staging no longer runs.
var ErrStagingChanged = errors.New("staging runs another revision by now: look at it again, then promote it")

// ErrNoPrevious is going back where there is nothing to go back to.
var ErrNoPrevious = errors.New("there is no earlier published revision to go back to")

// Need is something the workflow uses, and what staging uses in its place.
type Need struct {
	nodes.StagingNeed
	// Name is what people call it, empty when it is gone or has no name.
	Name string
	// Using is its counterpart on staging, and UsingName what that is called.
	// Using equal to ID is production's own, shared on purpose. Empty is not
	// chosen yet.
	Using     string
	UsingName string
}

// Chosen says whether staging knows what to use. What an expression chooses is
// known only when a run gets there.
func (need Need) Chosen() bool { return need.Using != "" }

// Status is a workflow's two sides.
type Status struct {
	WorkflowID string
	// Active says whether staging answers.
	Active bool
	// Staged is the revision that is on staging, or was last. Its CreatedAt is
	// when it was staged.
	Staged *workflow.Version
	// BaseURL is where staging answers. Empty while nothing was ever staged.
	BaseURL   string
	Endpoints []repository.WebhookBinding
	// Needs is what staging the latest revision takes.
	Needs []Need
	// Latest is the newest saved revision, and Live the one in production, nil
	// when the workflow is not published.
	Latest workflow.Version
	Live   *workflow.Version
	// Previous is the revision that going back goes back to, if there is one.
	Previous *workflow.VersionSummary
	// Stageable is false for a workflow without an API endpoint.
	Stageable bool
}

// Status reads a workflow's two sides.
func (service *Service) Status(ctx context.Context, tenant repository.TenantScope, workflowID string) (Status, error) {
	stored, err := service.store.Get(ctx, tenant, workflowID)
	if err != nil {
		return Status{}, err
	}
	state, err := service.store.Staging(ctx, tenant, workflowID)
	if err != nil {
		return Status{}, err
	}
	status := Status{WorkflowID: workflowID, Active: state.Active, Staged: state.Version, Latest: stored.LatestVersion}
	if stored.Active {
		status.Live = stored.ActiveVersion
	}
	if status.Previous, err = service.store.PreviousPublished(ctx, tenant, workflowID); err != nil {
		return Status{}, err
	}
	if state.Version != nil {
		handle, err := service.store.StagingHandle(ctx, tenant)
		if err != nil {
			return Status{}, err
		}
		status.BaseURL = service.address.StagingBase(ctx, tenant.ID, handle)
	}
	if state.Active {
		bindings, err := service.store.StagingEndpoints(ctx, tenant)
		if err != nil {
			return Status{}, err
		}
		for _, binding := range bindings {
			if binding.WorkflowID == workflow.StagingID(workflowID) {
				status.Endpoints = append(status.Endpoints, binding)
			}
		}
	}
	part, err := service.store.EndpointPart(stored.LatestVersion.Document, workflow.CatalogFor(service.catalog, tenant.ID))
	if errors.Is(err, repository.ErrNothingToStage) {
		return status, nil
	}
	if err != nil {
		return Status{}, err
	}
	status.Stageable = true
	look, err := service.look(ctx, tenant)
	if err != nil {
		return Status{}, err
	}
	status.Needs, err = look.needs(ctx, part, scopeOf(state))
	return status, err
}

// scopeOf is what was chosen for the revision on staging.
func scopeOf(state repository.StagingState) workflow.StagingScope {
	if state.Version == nil || state.Version.Document.Staging == nil {
		return workflow.StagingScope{}
	}
	return *state.Version.Document.Staging
}

// Choices is what staging uses in place of what the workflow names. Nil leaves
// that kind as it was chosen last.
type Choices struct {
	Credentials map[string]string
	DataTables  map[string]string
	Workflows   map[string]string
	Collections map[string]string
	Allow       *[]string
}

// over is the choices on top of what was chosen before. An entry that is empty
// takes the earlier one away.
func (choices Choices) over(before workflow.StagingScope) workflow.StagingScope {
	merged := func(before, now map[string]string) map[string]string {
		both := make(map[string]string, len(before)+len(now))
		maps.Copy(both, before)
		for id, target := range now {
			id, target = strings.TrimSpace(id), strings.TrimSpace(target)
			if target == "" {
				delete(both, id)
				continue
			}
			both[id] = target
		}
		return both
	}
	scope := workflow.StagingScope{
		Credentials: merged(before.Credentials, choices.Credentials),
		DataTables:  merged(before.DataTables, choices.DataTables),
		Workflows:   merged(before.Workflows, choices.Workflows),
		Collections: merged(before.Collections, choices.Collections),
		Allow:       before.Allow,
	}
	if choices.Allow != nil {
		scope.Allow = slices.Compact(slices.Sorted(slices.Values(*choices.Allow)))
	}
	return scope
}

// Guard holds a caller with less than the whole workspace's authority to its own.
// It is asked about exactly what is staged or published, after every other check,
// so nothing can change in between.
type Guard interface {
	// Stage may refuse a document with the choices of scope. before is what was
	// chosen earlier, by whoever it was.
	Stage(ctx context.Context, document workflow.Document, before, scope workflow.StagingScope) error
	// Publish may refuse a document that a promote or a rollback makes live.
	Publish(ctx context.Context, document workflow.Document) error
}

// Guarded is the service for a caller that a guard holds.
func (service *Service) Guarded(guard Guard) *Service {
	held := *service
	held.guard = guard
	return &held
}

// MissingError is a revision that uses something nobody has chosen a counterpart
// for. Nothing was staged.
type MissingError struct{ Needs []Need }

func (missing *MissingError) Error() string {
	sentences := make([]string, 0, len(missing.Needs))
	for _, need := range missing.Needs {
		sentences = append(sentences, need.Sentence())
	}
	return strings.Join(sentences, " ")
}

// Sentence says what has to be chosen for which nodes.
func (need Need) Sentence() string {
	users := make([]string, 0, len(need.Nodes))
	for _, node := range need.Nodes {
		users = append(users, fmt.Sprintf("%q", node.Name))
	}
	by := "node " + strings.Join(users, ", ")
	if len(users) > 1 {
		by = "nodes " + strings.Join(users, ", ")
	}
	if need.Kind == workflow.StagingShared {
		return fmt.Sprintf("The %s shares %s with production: add %q to allow if staging may use it.", by, sharedNames[need.ID], need.ID)
	}
	named := need.ID
	if need.Name != "" && need.Name != need.ID {
		named = fmt.Sprintf("%q (%s)", need.Name, need.ID)
	}
	return fmt.Sprintf("The %s uses the %s %s: choose the one staging uses in its place, or the same one to share it.", by, kindNames[need.Kind], named)
}

var (
	kindNames = map[string]string{
		workflow.StagingCredential: "credential", workflow.StagingDataTable: "data table",
		workflow.StagingWorkflow: "workflow", workflow.StagingCollection: "vector collection",
	}
	sharedNames = map[string]string{
		workflow.StagingSharesWorkspace: "the workspace it manages",
		workflow.StagingSharesFiles:     "the files on the server",
		workflow.StagingSharesCommands:  "the machine commands run on",
	}
)

// TargetError is a counterpart that cannot stand in for what it was chosen for.
type TargetError struct {
	Kind, ID, Target string
	Detail           string
}

func (target *TargetError) Error() string {
	return fmt.Sprintf("%s %q cannot stand in for %q on staging: %s", kindNames[target.Kind], target.Target, target.ID, target.Detail)
}

// Stage puts a revision on staging, the latest one when versionID is empty.
func (service *Service) Stage(ctx context.Context, tenant repository.TenantScope, workflowID, versionID string, choices Choices, reason string) ([]webhook.Notice, error) {
	stored, err := service.store.Get(ctx, tenant, workflowID)
	if err != nil {
		return nil, err
	}
	version := stored.LatestVersion
	if versionID != "" && versionID != version.ID {
		if version, err = service.store.GetVersionByID(ctx, tenant, workflowID, versionID); err != nil {
			return nil, err
		}
	}
	state, err := service.store.Staging(ctx, tenant, workflowID)
	if err != nil {
		return nil, err
	}
	scope := choices.over(scopeOf(state))
	part, err := service.store.EndpointPart(version.Document, workflow.CatalogFor(service.catalog, tenant.ID))
	if err != nil {
		return nil, err
	}
	look, err := service.look(ctx, tenant)
	if err != nil {
		return nil, err
	}
	needs, err := look.needs(ctx, part, scope)
	if err != nil {
		return nil, err
	}
	notices, err := look.check(ctx, needs, &scope)
	if err != nil {
		return nil, err
	}
	if service.guard != nil {
		if err := service.guard.Stage(ctx, version.Document, scopeOf(state), scope); err != nil {
			return nil, err
		}
	}
	notices = append(notices, unused(needs, choices)...)
	same, err := service.sameVariables(ctx, tenant, part)
	if err != nil {
		return nil, err
	}
	notices = append(notices, same...)
	// The revision is named, so what was checked is what is staged.
	if _, err := service.store.StageRevision(ctx, tenant, repository.StageRequest{
		WorkflowID: workflowID, VersionID: version.ID, Scope: scope, Reason: reason,
	}, workflow.CatalogFor(service.catalog, tenant.ID)); err != nil {
		return nil, err
	}
	return notices, nil
}

// Stop takes the workflow off staging. Production is not touched.
func (service *Service) Stop(ctx context.Context, tenant repository.TenantScope, workflowID string) error {
	_, err := service.store.StopStaging(ctx, tenant, workflowID)
	return err
}

// Promote publishes the revision that is on staging. versionID, when given, is
// the revision the caller looked at. Staging goes on with the same revision.
func (service *Service) Promote(ctx context.Context, tenant repository.TenantScope, workflowID, versionID, reason string) (workflow.StoredWorkflow, []webhook.Notice, error) {
	state, err := service.store.Staging(ctx, tenant, workflowID)
	if err != nil {
		return workflow.StoredWorkflow{}, nil, err
	}
	if !state.Active {
		return workflow.StoredWorkflow{}, nil, ErrNotStaged
	}
	source := scopeOf(state).VersionID
	if versionID != "" && versionID != source {
		return workflow.StoredWorkflow{}, nil, ErrStagingChanged
	}
	return service.publish(ctx, tenant, workflowID, source, reason)
}

// Rollback publishes the revision that production ran before this one. versionID,
// when given, is the revision the caller expects to go back to.
func (service *Service) Rollback(ctx context.Context, tenant repository.TenantScope, workflowID, versionID, reason string) (workflow.StoredWorkflow, []webhook.Notice, error) {
	previous, err := service.store.PreviousPublished(ctx, tenant, workflowID)
	if err != nil {
		return workflow.StoredWorkflow{}, nil, err
	}
	if versionID != "" && (previous == nil || previous.ID != versionID) {
		// A repeated request, whose first one went through.
		stored, err := service.store.Get(ctx, tenant, workflowID)
		if err != nil {
			return workflow.StoredWorkflow{}, nil, err
		}
		if stored.Active && stored.ActiveVersion != nil && stored.ActiveVersion.ID == versionID {
			return stored, nil, nil
		}
		return workflow.StoredWorkflow{}, nil, ErrPreviousChanged
	}
	if previous == nil {
		return workflow.StoredWorkflow{}, nil, ErrNoPrevious
	}
	return service.publish(ctx, tenant, workflowID, previous.ID, reason)
}

// ErrPreviousChanged is going back to a revision that is not the one before this
// one by now.
var ErrPreviousChanged = errors.New("production changed meanwhile, so this is not the revision before it: look again, or publish the revision you want")

// publish pins a revision, and does nothing where it runs already: a promote that
// is sent again writes no second entry in the history.
func (service *Service) publish(ctx context.Context, tenant repository.TenantScope, workflowID, versionID, reason string) (workflow.StoredWorkflow, []webhook.Notice, error) {
	stored, err := service.store.Get(ctx, tenant, workflowID)
	if err != nil {
		return workflow.StoredWorkflow{}, nil, err
	}
	if stored.Active && stored.ActiveVersion != nil && stored.ActiveVersion.ID == versionID {
		return stored, nil, nil
	}
	if service.guard != nil {
		version, err := service.store.GetVersionByID(ctx, tenant, workflowID, versionID)
		if err != nil {
			return workflow.StoredWorkflow{}, nil, err
		}
		if err := service.guard.Publish(ctx, version.Document); err != nil {
			return workflow.StoredWorkflow{}, nil, err
		}
	}
	return service.activation.Publish(ctx, tenant, workflowID, versionID, reason)
}

// look reads what a workspace has, for the names and the checks of one call.
func (service *Service) look(ctx context.Context, tenant repository.TenantScope) (*workspace, error) {
	found := &workspace{service: service, tenant: tenant}
	if service.tables != nil {
		tables, err := service.tables.ListDatastores(ctx, tenant.ID)
		if err != nil {
			return nil, fmt.Errorf("list the data tables: %w", err)
		}
		found.tables = tables
	}
	return found, nil
}

type workspace struct {
	service *Service
	tenant  repository.TenantScope
	tables  []datastore.Datastore
}

func (found *workspace) table(id string) *datastore.Datastore {
	for index := range found.tables {
		if found.tables[index].ID == id {
			return &found.tables[index]
		}
	}
	return nil
}

// name is what the thing with this id is called, and whether it is there.
func (found *workspace) name(ctx context.Context, kind, id string) (string, bool, error) {
	var name string
	var err error
	switch kind {
	case workflow.StagingCredential:
		var record credentials.Record
		record, err = found.service.credentials.Get(ctx, found.tenant, id)
		name = record.Name
	case workflow.StagingDataTable:
		table := found.table(id)
		if table == nil {
			return "", false, nil
		}
		name = table.Name
	case workflow.StagingWorkflow:
		if _, staging := workflow.ProductionID(id); staging {
			return "", false, nil
		}
		var stored workflow.StoredWorkflow
		stored, err = found.service.store.Get(ctx, found.tenant, id)
		name = stored.Name
	default:
		name = id
	}
	if errors.Is(err, repository.ErrNotFound) {
		return "", false, nil
	}
	return name, err == nil, err
}

// needs reads what a document uses and what scope puts in its place.
func (found *workspace) needs(ctx context.Context, part workflow.Document, scope workflow.StagingScope) ([]Need, error) {
	var needs []Need
	for _, read := range nodes.StagingNeeds(part) {
		need := Need{StagingNeed: read}
		if need.Kind == workflow.StagingDataTable && need.ByName && need.ID != "" {
			// The choices go by id, so that a table can be renamed. A name that
			// is nobody's or two tables' stays a name, and its run says so.
			if id, err := datastore.ResolveByName(found.tables, need.ID); err == nil {
				need.ID, need.ByName = id, false
			}
		}
		if index := slices.IndexFunc(needs, func(other Need) bool {
			return other.Kind == need.Kind && other.ID == need.ID && other.ByName == need.ByName
		}); index >= 0 {
			needs[index].Nodes = append(needs[index].Nodes, need.Nodes...)
			continue
		}
		if need.ID != "" && !need.ByName {
			name, _, err := found.name(ctx, need.Kind, need.ID)
			if err != nil {
				return nil, err
			}
			need.Name = name
			switch need.Kind {
			case workflow.StagingCredential:
				need.Using = scope.Credentials[need.ID]
			case workflow.StagingDataTable:
				need.Using = scope.DataTables[need.ID]
			case workflow.StagingWorkflow:
				need.Using = scope.Workflows[need.ID]
			case workflow.StagingCollection:
				need.Using = scope.Collections[need.ID]
			case workflow.StagingShared:
				if slices.Contains(scope.Allow, need.ID) {
					need.Using = need.ID
				}
			}
			if need.Using != "" {
				if need.UsingName, _, err = found.name(ctx, need.Kind, need.Using); err != nil {
					return nil, err
				}
			}
		}
		needs = append(needs, need)
	}
	return needs, nil
}

// check refuses what cannot work, and names what may not. It takes out of scope
// what nothing uses and is gone.
func (found *workspace) check(ctx context.Context, needs []Need, scope *workflow.StagingScope) ([]webhook.Notice, error) {
	missing := &MissingError{}
	for _, need := range needs {
		if need.ID != "" && !need.ByName && !need.Chosen() {
			missing.Needs = append(missing.Needs, need)
		}
	}
	if len(missing.Needs) > 0 {
		return nil, missing
	}
	used := func(kind, id string) *Need {
		for index := range needs {
			if needs[index].Kind == kind && needs[index].ID == id {
				return &needs[index]
			}
		}
		return nil
	}
	var notices []webhook.Notice
	for _, chosen := range []struct {
		kind  string
		pairs map[string]string
	}{
		{workflow.StagingCredential, scope.Credentials}, {workflow.StagingDataTable, scope.DataTables},
		{workflow.StagingWorkflow, scope.Workflows}, {workflow.StagingCollection, scope.Collections},
	} {
		for _, id := range slices.Sorted(maps.Keys(chosen.pairs)) {
			target := chosen.pairs[id]
			need := used(chosen.kind, id)
			_, there, err := found.name(ctx, chosen.kind, target)
			if err != nil {
				return nil, err
			}
			if !there {
				if need == nil {
					delete(chosen.pairs, id)
					continue
				}
				return nil, &TargetError{Kind: chosen.kind, ID: id, Target: target, Detail: "it does not exist in this workspace"}
			}
			if need == nil || id == target {
				continue
			}
			switch chosen.kind {
			case workflow.StagingCredential:
				record, err := found.service.credentials.Get(ctx, found.tenant, target)
				if err != nil {
					return nil, err
				}
				// By the type it is attached as: the one in production may be gone.
				if need.CredentialType != record.Type {
					return nil, &TargetError{Kind: chosen.kind, ID: id, Target: target, Detail: fmt.Sprintf("it is a %s credential, and this needs %s", record.Type, need.CredentialType)}
				}
			case workflow.StagingDataTable:
				if lacking := lackingColumns(found.table(id), found.table(target)); len(lacking) > 0 {
					notices = append(notices, webhook.Notice{NodeID: need.Nodes[0].ID, Message: fmt.Sprintf(
						"data table %q lacks columns that %q has: %s. A step that uses one fails on staging.",
						found.table(target).Name, need.Name, strings.Join(lacking, ", "))})
				}
			}
		}
	}
	for _, need := range needs {
		if need.ID == "" {
			notices = append(notices, webhook.Notice{NodeID: need.Nodes[0].ID, Message: fmt.Sprintf(
				"node %q chooses its %s with an expression. On staging it may use only what has a counterpart: add one for each it can choose.",
				need.Nodes[0].Name, kindNames[need.Kind])})
		}
	}
	return notices, nil
}

// unused names what this call chooses a counterpart for and the revision does not
// use, which is how a mistyped id shows. With an expression that chooses the id
// nobody can tell. What was chosen for an earlier revision is not named.
func unused(needs []Need, choices Choices) []webhook.Notice {
	var notices []webhook.Notice
	for _, chosen := range []struct {
		kind  string
		pairs map[string]string
	}{
		{workflow.StagingCredential, choices.Credentials}, {workflow.StagingDataTable, choices.DataTables},
		{workflow.StagingWorkflow, choices.Workflows}, {workflow.StagingCollection, choices.Collections},
	} {
		for _, id := range slices.Sorted(maps.Keys(chosen.pairs)) {
			if chosen.pairs[id] == "" || slices.ContainsFunc(needs, func(need Need) bool {
				return need.Kind == chosen.kind && (need.ID == "" || need.ID == id || need.ByName)
			}) {
				continue
			}
			notices = append(notices, webhook.Notice{Message: fmt.Sprintf(
				"the %s %q is not used by this revision, so its counterpart changes nothing.", kindNames[chosen.kind], id)})
		}
	}
	return notices
}

// readVariable finds `$vars.KEY` and `$vars["KEY"]` in parameters written as JSON.
var readVariable = regexp.MustCompile(`\$vars\s*(?:\??\.\s*([A-Za-z_][A-Za-z0-9_]*)|(?:\?\.)?\[\s*(?:\\?"|'|` + "`" + `)([A-Za-z_][A-Za-z0-9_]*))`)

// sameVariables names the variables this revision reads that are the same on
// staging, because one of them may be the address of a production server.
func (service *Service) sameVariables(ctx context.Context, tenant repository.TenantScope, part workflow.Document) ([]webhook.Notice, error) {
	if service.variables == nil {
		return nil, nil
	}
	read := map[string]bool{}
	for _, node := range part.Nodes {
		if node.Disabled {
			continue
		}
		parameters, err := json.Marshal(node.Parameters)
		if err != nil {
			return nil, fmt.Errorf("read the parameters of node %q: %w", node.Name, err)
		}
		for _, match := range readVariable.FindAllStringSubmatch(string(parameters), -1) {
			read[match[1]+match[2]] = true
		}
	}
	if len(read) == 0 {
		return nil, nil
	}
	variables, err := service.variables.ListVariables(ctx, tenant)
	if err != nil {
		return nil, err
	}
	var same []string
	for _, variable := range variables {
		if read[variable.Key] && variable.StagingValue == "" {
			same = append(same, "$vars."+variable.Key)
		}
	}
	if len(same) == 0 {
		return nil, nil
	}
	return []webhook.Notice{{Message: fmt.Sprintf(
		"staging reads the same value as production for %s. Give a variable a staging value if it should read another.", strings.Join(same, ", "))}}, nil
}

func lackingColumns(production, stage *datastore.Datastore) []string {
	if production == nil || stage == nil {
		return nil
	}
	var lacking []string
	for _, column := range production.Columns {
		if !slices.ContainsFunc(stage.Columns, func(other datastore.ColumnDef) bool { return strings.EqualFold(other.Name, column.Name) }) {
			lacking = append(lacking, column.Name)
		}
	}
	return lacking
}

package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/kilaslab/kilas-flow/internal/api/middleware"
	"github.com/kilaslab/kilas-flow/internal/auth"
	"github.com/kilaslab/kilas-flow/internal/datastore"
	"github.com/kilaslab/kilas-flow/internal/embed"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/nodes"
)

// EmbedSessionResource is what a host integration needs and nothing more.
//
// It carries no workflow content, no credential, and no tenant detail: the
// host's browser receives only a token, where to load, and how long it lasts.
type EmbedSessionResource struct {
	Token     string    `json:"token"`
	EmbedURL  string    `json:"embedUrl"`
	ExpiresAt time.Time `json:"expiresAt"`
	Scopes    []string  `json:"scopes"`
	// Origin echoes the one origin this token may be used from, so a host can
	// assert the postMessage target rather than guessing it.
	Origin   string         `json:"origin"`
	Branding embed.Branding `json:"branding,omitempty"`
	// DatastoreID names the one datastore a datastore-scoped session may
	// touch. Empty on every workflow session. A datastore session opens the
	// embedded data table grid, so its EmbedURL is /embed/datastores/{id}.
	DatastoreID string `json:"datastoreId,omitempty"`
	// Workspace echoes the folder a workspace session is confined to. It
	// opens no frame, so its EmbedURL is empty.
	Workspace *EmbedWorkspace `json:"workspace,omitempty"`
	// TestRuns echoes that every run this session queues is a test run, so
	// the frame shows it.
	TestRuns bool `json:"testRuns,omitempty"`
}

// EmbedWorkspace is a workspace session's folder as the API spells it: one
// host metadata key and the exact value a workflow carries under it.
type EmbedWorkspace struct {
	Key   string `json:"key" minLength:"1" maxLength:"64" pattern:"^[A-Za-z0-9_.:-]+$" doc:"Host metadata key the folder is filed under, with the same rules as a metadata key: 1 to 64 characters from A-Z, a-z, 0-9, _ . : and -."`
	Value string `json:"value" minLength:"1" maxLength:"512" doc:"The value a workflow carries under the key to be in the folder, compared exactly. 1 to 512 bytes."`
}

// EmbedSessions mints short-lived iframe authorizations.
type EmbedSessions struct {
	issuer      *embed.Issuer
	workflows   repository.WorkflowRepository
	datastores  *datastore.Engine
	credentials repository.CredentialRepository
	tenants     TenantResolver
}

// NewEmbedSessions constructs the embed-session handler.
func NewEmbedSessions(issuer *embed.Issuer, workflows repository.WorkflowRepository, tenants TenantResolver) *EmbedSessions {
	if tenants == nil {
		tenants = defaultTenantResolver{}
	}
	return &EmbedSessions{issuer: issuer, workflows: workflows, tenants: tenants}
}

// WithDatastores lets a datastore-scoped session prove its subject exists in
// this tenant before a token is minted, the way the workflow check below
// does. Without an engine the check is skipped, exactly as a nil workflow
// repository skips its own.
func (handler *EmbedSessions) WithDatastores(store *datastore.Engine) *EmbedSessions {
	handler.datastores = store
	return handler
}

// WithCredentials lets a declared credential id be checked against the
// tenant before it is minted into a token. Without a store, a mint that
// declares credential ids is refused rather than trusted: the check is the
// whole point of the field.
func (handler *EmbedSessions) WithCredentials(store repository.CredentialRepository) *EmbedSessions {
	handler.credentials = store
	return handler
}

type embedSessionBody struct {
	WorkflowID  string          `json:"workflowId,omitempty" doc:"Workflow this session may open; exactly one of workflowId, datastoreId and workspace"`
	DatastoreID string          `json:"datastoreId,omitempty" doc:"Datastore this session may touch; exactly one of workflowId, datastoreId and workspace"`
	Workspace   *EmbedWorkspace `json:"workspace,omitempty" doc:"Host metadata folder this session may list, read, create and duplicate workflows in; exactly one of workflowId, datastoreId and workspace. A workspace session carries workflow:read and workflow:write only, sees no host metadata, and cannot save, run, publish or activate a workflow: mint a workflow session for that."`
	Scopes      []string        `json:"scopes" doc:"workflow:read, workflow:write, workflow:run, workflow:publish, workflow:activate, datastore:read, datastore:write. workflow:publish pins a revision as the version production traffic runs and workflow:activate turns the workflow on and off; neither is implied by write."`
	Origin      string          `json:"origin" minLength:"1" doc:"Exact origin of the page that will frame the editor"`
	TTLSeconds  int             `json:"ttlSeconds,omitempty" doc:"Session lifetime; capped by the server"`
	Branding    embed.Branding  `json:"branding,omitempty" doc:"Validated white-label values; never markup"`
	Actor       *embed.Actor    `json:"actor,omitempty" doc:"The host user this session acts for. Signed into the token and recorded as an embed actor on the revisions, publish events, and manual runs the session causes. Host-asserted: KilasFlow does not verify it. Omit it for an unnamed session."`
	TestRuns    bool            `json:"testRuns,omitempty" doc:"Make every run this session queues, retries included, a test run: node pack requests carry X-KilasFlow-Execution-Test: true and the editor shows test mode on, with no way to turn it off. Workflow sessions only. Runs that triggers start are not affected."`
	Allow       *EmbedAllow     `json:"allow,omitempty" doc:"What the session's document may reference beyond what the workflow's published revision already uses. Workflow and workspace sessions only; a workspace session's creates are held to it. Each id is checked against this tenant at mint (an unknown or foreign id answers 404); \"tenant\" opens the whole kind and needs a tenant-wide key. Omit it to confine the session to the published revision alone."`
}

// EmbedAllow is the host-declared half of a workflow session's confinement.
//
// The derived half comes from the revision the workflow's owner published, so
// it cannot know about a credential or data table the host provisioned for its
// end user after that — and a blank workflow references nothing at all. The
// host is the one party that knows what its user is entitled to, and it is the
// tenant's own key that mints, so it may name more. The token carries the
// union of the two halves.
type EmbedAllow struct {
	Credentials *EmbedAllowList `json:"credentials,omitempty" doc:"Credential ids the document may attach, or \"tenant\" for every credential in the tenant. The embedded credential picker lists exactly these plus the ones the published revision uses."`
	Datastores  *EmbedAllowList `json:"datastores,omitempty" doc:"Data table ids the document may address (by id, or by the table's name), or \"tenant\" for every data table in the tenant. No session may create, rename, list, clear or drop a table whatever this says."`
	Workflows   *EmbedAllowList `json:"workflows,omitempty" doc:"Workflow ids an Execute Sub-workflow or Workflow Tool node may call, or \"tenant\" for every workflow in the tenant. A called workflow runs with what its own document uses."`
	NodeTypes   []string        `json:"nodeTypes,omitempty" maxItems:"100" doc:"The only node types the document may contain: exact types (\"kilasflow.httpRequest\") or a prefix ending in \"*\" (\"kilasflow.*\"). Omit it for the whole catalogue. The node picker lists only these, and a save, publish or run of a document with any other type answers 403. The types the published revision already uses are added, so the owner's document always saves back; a sticky note is always allowed."`
}

// maxDeclaredIDs bounds one kind's id list. The ids travel inside the token,
// which a browser sends on every request in a header; past this many, a host
// should declare the kind "tenant" instead of growing every request.
const maxDeclaredIDs = 50

// tenantAllowKeyword is the one string an allow list accepts in place of ids.
const tenantAllowKeyword = "tenant"

// EmbedAllowList is either a list of ids or the keyword "tenant".
type EmbedAllowList struct {
	// Tenant is true when the host sent "tenant": the whole kind is open.
	Tenant bool
	// IDs is what the host listed when it did not.
	IDs []string
}

// UnmarshalJSON accepts an array of ids or the string "tenant", nothing else.
func (list *EmbedAllowList) UnmarshalJSON(data []byte) error {
	var keyword string
	if err := json.Unmarshal(data, &keyword); err == nil {
		if keyword != tenantAllowKeyword {
			return fmt.Errorf("an allow list is an array of ids or the string %q", tenantAllowKeyword)
		}
		*list = EmbedAllowList{Tenant: true}
		return nil
	}
	var ids []string
	if err := json.Unmarshal(data, &ids); err != nil {
		return fmt.Errorf("an allow list is an array of ids or the string %q", tenantAllowKeyword)
	}
	*list = EmbedAllowList{IDs: ids}
	return nil
}

// MarshalJSON writes the list back in the shape it was accepted in.
func (list EmbedAllowList) MarshalJSON() ([]byte, error) {
	if list.Tenant {
		return json.Marshal(tenantAllowKeyword)
	}
	if list.IDs == nil {
		return []byte("[]"), nil
	}
	return json.Marshal(list.IDs)
}

// Schema publishes the union to OpenAPI as what it is on the wire, so a
// generated client types it `string[] | "tenant"` rather than as an object.
func (EmbedAllowList) Schema(huma.Registry) *huma.Schema {
	minLength, maxLength, maxItems := 1, 128, maxDeclaredIDs
	return &huma.Schema{
		OneOf: []*huma.Schema{
			{
				Type:     "array",
				MaxItems: &maxItems,
				Items:    &huma.Schema{Type: "string", MinLength: &minLength, MaxLength: &maxLength},
			},
			{Type: "string", Enum: []any{tenantAllowKeyword}},
		},
	}
}

var _ huma.SchemaProvider = EmbedAllowList{}

type createEmbedSessionInput struct {
	Body embedSessionBody
}

type embedSessionOutput struct {
	Status int `status:"201"`
	Body   EmbedSessionResource
}

// Register wires embed-session creation.
func (handler *EmbedSessions) Register(api huma.API) {
	huma.Register(api, huma.Operation{
		OperationID: "create-embed-session", Method: http.MethodPost, Path: "/embed-sessions",
		DefaultStatus: http.StatusCreated,
		Summary:       "Create an embed session",
		Description: "Mints a short-lived token for one host origin, scoped to one workflow, one datastore, " +
			"or one workspace folder (a host metadata key=value whose workflows it may list, read, create and duplicate). " +
			"The host passes it to the iframe over postMessage, or uses it from its page.",
		Tags: []string{"Embed"},
	}, handler.Create)
}

// Create mints a session after checking its subject exists in this tenant.
func (handler *EmbedSessions) Create(ctx context.Context, input *createEmbedSessionInput) (*embedSessionOutput, error) {
	if handler.issuer == nil {
		return nil, huma.Error503ServiceUnavailable("embed sessions are not configured on this instance")
	}
	tenant := handler.tenants.Resolve(ctx)

	// The subject is confirmed before a token is minted, so a session can
	// never point at something that does not exist or belongs elsewhere. A
	// datastore the tenant does not own reads as unknown, never as another
	// tenant's table.
	subjects := 0
	for _, named := range []bool{input.Body.WorkflowID != "", input.Body.DatastoreID != "", input.Body.Workspace != nil} {
		if named {
			subjects++
		}
	}
	if subjects != 1 {
		return nil, huma.Error422UnprocessableEntity("an embed session is scoped to exactly one of workflowId, datastoreId and workspace")
	}
	var workspace *embed.Workspace
	if input.Body.Workspace != nil {
		workspace = &embed.Workspace{Key: input.Body.Workspace.Key, Value: input.Body.Workspace.Value}
	}
	// A workflow session's confinement is derived here, from the revision its
	// owner published, and travels inside the token. Deriving it per request
	// instead would let a poisoned revision authorise itself, and the whole
	// point of the confinement is that the document is not its own authority.
	confinement := embed.Confinement{}
	var publishedNodeTypes []string
	if input.Body.WorkflowID != "" && handler.workflows != nil {
		stored, err := handler.workflows.Get(ctx, tenant, input.Body.WorkflowID)
		if err != nil {
			return nil, huma.Error404NotFound("workflow not found")
		}
		confinement = embedConfinementOf(stored)
		publishedNodeTypes = nodes.DocumentNodeTypes(embedRevisionOf(stored).Document)
	}
	if input.Body.DatastoreID != "" && handler.datastores != nil {
		if _, err := handler.datastores.GetDatastore(ctx, tenant.ID, input.Body.DatastoreID); err != nil {
			return nil, huma.Error404NotFound("datastore not found")
		}
	}
	// The host's declared half is added to the derived one, never the other
	// way round: what the owner's revision uses stays granted, and the host
	// may only add what this tenant owns.
	declared, err := handler.declaredConfinement(ctx, tenant, input.Body)
	if err != nil {
		return nil, err
	}
	confinement = confinement.Union(declared)
	// A node-type list restricts rather than grants, so the union above, which
	// only widens, drops it whenever the derived half has none — which is
	// always. It is set here instead, widened by the types the published
	// revision uses so that document always saves back.
	if declared.RestrictsNodeTypes() {
		confinement.NodeTypes = append(append([]string(nil), declared.NodeTypes...), publishedNodeTypes...)
	}

	scopes := make([]embed.Scope, 0, len(input.Body.Scopes))
	for _, scope := range input.Body.Scopes {
		scopes = append(scopes, embed.Scope(scope))
	}

	session, token, err := handler.issuer.Issue(embed.Request{
		TenantID: tenant.ID, WorkflowID: input.Body.WorkflowID, DatastoreID: input.Body.DatastoreID,
		Workspace: workspace,
		Scopes:    scopes, Origin: input.Body.Origin,
		Lifetime:    time.Duration(input.Body.TTLSeconds) * time.Second,
		Branding:    input.Body.Branding,
		Confinement: confinement,
		Actor:       input.Body.Actor,
		TestRuns:    input.Body.TestRuns,
	})
	if err != nil {
		return nil, huma.Error422UnprocessableEntity(err.Error())
	}

	granted := make([]string, 0, len(session.Scopes))
	for _, scope := range session.Scopes {
		granted = append(granted, string(scope))
	}
	// Each subject opens its own frame: a workflow the editor, a datastore
	// the data table grid (FEAT-9ep5pw). A workspace session opens no frame
	// and carries no URL: a fabricated /embed/ would send the host's iframe
	// at a route this very token is refused on.
	embedURL := ""
	switch {
	case session.WorkflowID != "":
		embedURL = "/embed/" + session.WorkflowID
	case session.DatastoreID != "":
		embedURL = "/embed/datastores/" + url.PathEscape(session.DatastoreID)
	}
	var echoed *EmbedWorkspace
	if session.Workspace != nil {
		echoed = &EmbedWorkspace{Key: session.Workspace.Key, Value: session.Workspace.Value}
	}
	return &embedSessionOutput{
		Status: http.StatusCreated,
		Body: EmbedSessionResource{
			Token:     token,
			EmbedURL:  embedURL,
			ExpiresAt: session.ExpiresAt, Scopes: granted,
			Origin: session.Origin, Branding: session.Branding,
			DatastoreID: session.DatastoreID,
			Workspace:   echoed,
			TestRuns:    session.TestRuns,
		},
	}, nil
}

// declaredConfinement turns a mint body's allow set into the confinement it
// grants, after checking every id belongs to the minting tenant.
//
// An id this tenant does not own answers 404 whether it is unknown or another
// tenant's, so the answer cannot be used to probe for ids elsewhere. The first
// refusal stops the mint: a token is never issued with part of what the host
// asked for silently dropped.
func (handler *EmbedSessions) declaredConfinement(ctx context.Context, tenant repository.TenantScope, body embedSessionBody) (embed.Confinement, error) {
	allow := body.Allow
	if allow == nil {
		return embed.Confinement{}, nil
	}
	// A workspace session takes an allow set too: its creates are documents,
	// and the next session the host mints for a created workflow derives its
	// grants — node types included — from that first revision. A host that
	// confines its editor sessions confines its workspace sessions the same
	// way, or a create would be the door round the editor's list.
	if body.WorkflowID == "" && body.Workspace == nil {
		return embed.Confinement{}, huma.Error422UnprocessableEntity(
			"allow applies to a workflow or workspace session only: a datastore session has no document to confine")
	}
	declared := embed.Confinement{}
	if allow.NodeTypes != nil {
		if len(allow.NodeTypes) == 0 {
			return embed.Confinement{}, huma.Error422UnprocessableEntity(
				"allow.nodeTypes is empty: omit it for the whole catalogue, or list the types the session may use")
		}
		if len(allow.NodeTypes) > embed.MaxNodeTypePatterns {
			return embed.Confinement{}, huma.Error422UnprocessableEntity(fmt.Sprintf(
				"allow.nodeTypes lists %d entries, more than %d: use a prefix ending in \"*\"", len(allow.NodeTypes), embed.MaxNodeTypePatterns))
		}
		for _, pattern := range allow.NodeTypes {
			if !embed.ValidNodeTypePattern(strings.TrimSpace(pattern)) {
				return embed.Confinement{}, huma.Error422UnprocessableEntity(fmt.Sprintf(
					"allow.nodeTypes: %q is not a node type or a prefix ending in \"*\"", pattern))
			}
			declared.NodeTypes = append(declared.NodeTypes, strings.TrimSpace(pattern))
		}
	}
	kinds := []struct {
		field string
		list  *EmbedAllowList
		open  *bool
	}{
		{"allow.credentials", allow.Credentials, &declared.TenantCredentials},
		{"allow.datastores", allow.Datastores, &declared.TenantDatastores},
		{"allow.workflows", allow.Workflows, &declared.TenantWorkflows},
	}
	for _, kind := range kinds {
		if kind.list == nil {
			continue
		}
		if kind.list.Tenant {
			if !mintsWithTenantAuthority(ctx) {
				return embed.Confinement{}, huma.Error403Forbidden(fmt.Sprintf(
					"%s: %q needs a tenant-wide key; a caller confined to part of the tenant must list ids", kind.field, tenantAllowKeyword))
			}
			*kind.open = true
			continue
		}
		if len(kind.list.IDs) > maxDeclaredIDs {
			return embed.Confinement{}, huma.Error422UnprocessableEntity(fmt.Sprintf(
				"%s lists %d ids, more than %d: declare it %q instead", kind.field, len(kind.list.IDs), maxDeclaredIDs, tenantAllowKeyword))
		}
		for _, raw := range kind.list.IDs {
			if strings.TrimSpace(raw) == "" {
				return embed.Confinement{}, huma.Error422UnprocessableEntity(kind.field + " contains a blank id")
			}
		}
	}

	if allow.Credentials != nil {
		for _, id := range allow.Credentials.IDs {
			id = strings.TrimSpace(id)
			if handler.credentials == nil {
				return embed.Confinement{}, huma.Error503ServiceUnavailable(
					"credential storage unavailable: allow.credentials cannot be checked")
			}
			if _, err := handler.credentials.Get(ctx, tenant, id); err != nil {
				if errors.Is(err, repository.ErrNotFound) {
					return embed.Confinement{}, huma.Error404NotFound(fmt.Sprintf("allow.credentials: credential %s not found", id))
				}
				return embed.Confinement{}, serverProblem(ctx, "declared credential check failed", err)
			}
			declared.Credentials = append(declared.Credentials, id)
		}
	}
	if allow.Datastores != nil {
		for _, id := range allow.Datastores.IDs {
			id = strings.TrimSpace(id)
			if handler.datastores == nil {
				return embed.Confinement{}, huma.Error503ServiceUnavailable(
					"datastores unavailable: allow.datastores cannot be checked")
			}
			found, err := handler.datastores.GetDatastore(ctx, tenant.ID, id)
			if err != nil || found == nil {
				return embed.Confinement{}, huma.Error404NotFound(fmt.Sprintf("allow.datastores: data table %s not found", id))
			}
			// The name is granted beside the id because an editor may address
			// the table By Name, and that locator is checked by its name. It
			// is the name the table has now, read from this tenant's catalogue.
			declared.Datastores = append(declared.Datastores, embed.DatastoreRef{ID: found.ID, Name: found.Name})
		}
	}
	if allow.Workflows != nil {
		for _, id := range allow.Workflows.IDs {
			id = strings.TrimSpace(id)
			if handler.workflows == nil {
				return embed.Confinement{}, huma.Error503ServiceUnavailable(
					"workflow storage unavailable: allow.workflows cannot be checked")
			}
			if _, err := handler.workflows.Get(ctx, tenant, id); err != nil {
				if errors.Is(err, repository.ErrNotFound) {
					return embed.Confinement{}, huma.Error404NotFound(fmt.Sprintf("allow.workflows: workflow %s not found", id))
				}
				return embed.Confinement{}, serverProblem(ctx, "declared workflow check failed", err)
			}
			declared.Workflows = append(declared.Workflows, id)
		}
	}
	return declared, nil
}

// mintsWithTenantAuthority reports whether the caller minting a session holds
// the whole tenant's authority, which is what opening a kind to "tenant" hands
// on to the session.
//
// A tenant-wide API key and a dashboard user do. A scoped key, a key bound to
// one workflow, and an embed session do not: each is confined to part of the
// tenant, and a session it minted with "tenant" would reach further than its
// minter. The routing middleware already refuses the embed-session endpoint to
// all three; this is the handler's own answer, so the rule does not rest on a
// route table alone. With authentication off there is no principal, and the
// caller is the installation's operator.
func mintsWithTenantAuthority(ctx context.Context) bool {
	if _, embedded := middleware.EmbedSessionFrom(ctx); embedded {
		return false
	}
	principal, found := auth.PrincipalFrom(ctx)
	if !found {
		return true
	}
	return !principal.Scoped() && principal.WorkflowID == ""
}

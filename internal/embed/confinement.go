package embed

import (
	"sort"
	"strings"
)

// DatastoreRef names one data table a session may address.
//
// Both halves are needed. An editor may address a table by its catalogue id or
// by its name, and a By-Name locator is resolved against the tenant's live list
// at run time — so the name, not the id, is the only value a confinement check
// can compare when the document names a table that way.
type DatastoreRef struct {
	ID   string `json:"id"`
	Name string `json:"name,omitempty"`
}

// Confinement is the set of tenant resources one workflow session's document
// may reference.
//
// It exists because scopes alone cannot express the guarantee the embed model
// sells. A session holding workflow:write may save any document into its own
// workflow, and the Datastore node and a node's credential reference then act
// with the *tenant's* authority rather than the session's: a guest editor could
// point a save at a sibling data table, list every table in the tenant, or
// attach a credential the workflow never referenced, and run it.
//
// The confinement is minted into the token when the session is created, derived
// from the revision the *owner* published — the last document a trusted caller
// authored. An empty confinement is therefore the strict reading, not the loose
// one: a session whose workflow has never been published may reference no
// credential and no data table at all.
//
// The host may widen it at mint (the `allow` field of the mint body): the ids
// it names, which the mint has checked belong to the tenant, are added to the
// derived set, and a kind it declares "tenant" opens that whole kind of the
// session's tenant. Either way the token carries the union, so every check
// downstream still asks one value.
type Confinement struct {
	// Credentials are the credential ids the document may attach.
	Credentials []string `json:"crd,omitempty"`
	// Datastores are the data tables the document may address, by id and name.
	Datastores []DatastoreRef `json:"dst,omitempty"`
	// Workflows are the workflow ids an Execute Sub-workflow node may call.
	// The session's own workflow is added when the session is issued, so
	// recursion into itself never needs a second entry.
	Workflows []string `json:"wfw,omitempty"`

	// TenantCredentials, TenantDatastores and TenantWorkflows open one kind to
	// every resource of that kind the session's tenant owns. They are flags
	// rather than the tenant's ids expanded into the token, so the token stays
	// small and a resource the tenant adds after the mint is covered too.
	//
	// The flags only ever widen, so a server that predates them and ignores
	// the fields reads the token as narrower, never broader. Every resource is
	// still looked up inside the session's tenant when it is used, so a flag
	// cannot reach another tenant's id: it reads as unknown there.
	TenantCredentials bool `json:"tcr,omitempty"`
	TenantDatastores  bool `json:"tds,omitempty"`
	TenantWorkflows   bool `json:"twf,omitempty"`

	// NodeTypes, when not empty, is the only node types the document may
	// contain: exact types ("kilasflow.httpRequest") or a prefix ending in
	// "*" ("kilasflow.*", "@acme/*"). It is how a host keeps a Code node or an
	// HTTP Request out of its customers' editor.
	//
	// Unlike the three kinds above it restricts rather than grants, so empty
	// reads as "no node-type restriction", not as "nothing": every token
	// minted before this field existed, and every host that never declares a
	// list, keeps the full catalogue. A node type reaches no tenant resource by
	// itself; the kinds above still bound what an allowed node may touch.
	NodeTypes []string `json:"ntp,omitempty"`
}

// MaxNodeTypePatterns bounds a declared node-type list, for the same reason
// the id lists are bounded: the token travels on every request.
const MaxNodeTypePatterns = 100

// ValidNodeTypePattern reports whether a declared entry is a node type or a
// prefix ending in "*". It admits the characters node types are spelled with
// and nothing that could read as a second wildcard.
func ValidNodeTypePattern(pattern string) bool {
	if pattern == "" || len(pattern) > 128 {
		return false
	}
	body := strings.TrimSuffix(pattern, "*")
	if body == "" && pattern != "*" {
		return false
	}
	for _, char := range body {
		switch {
		case char >= 'a' && char <= 'z', char >= 'A' && char <= 'Z', char >= '0' && char <= '9':
		case char == '.', char == '-', char == '_', char == '/', char == '@':
		default:
			return false
		}
	}
	return true
}

// RestrictsNodeTypes reports whether the confinement narrows the catalogue.
func (confinement Confinement) RestrictsNodeTypes() bool {
	return len(confinement.NodeTypes) > 0
}

// AllowsNodeType reports whether a document may contain a node of this type.
// With no declared list every type is allowed.
func (confinement Confinement) AllowsNodeType(nodeType string) bool {
	if !confinement.RestrictsNodeTypes() {
		return true
	}
	nodeType = strings.TrimSpace(nodeType)
	if nodeType == "" {
		return false
	}
	for _, pattern := range confinement.NodeTypes {
		if prefix, wildcard := strings.CutSuffix(pattern, "*"); wildcard {
			if strings.HasPrefix(nodeType, prefix) {
				return true
			}
			continue
		}
		if pattern == nodeType {
			return true
		}
	}
	return false
}

// AllowsCredential reports whether the confinement grants a credential id.
func (confinement Confinement) AllowsCredential(id string) bool {
	if confinement.TenantCredentials {
		return strings.TrimSpace(id) != ""
	}
	return containsExact(confinement.Credentials, id)
}

// AllowsDatastoreID reports whether the confinement names a data table id.
//
// A blank id never matches, not even a blank entry: a node whose table is not
// chosen yet addresses nothing, and reading it as allowed would let the one
// locator the check cannot interpret through.
func (confinement Confinement) AllowsDatastoreID(id string) bool {
	if strings.TrimSpace(id) == "" {
		return false
	}
	if confinement.TenantDatastores {
		return true
	}
	for _, datastore := range confinement.Datastores {
		if datastore.ID == id {
			return true
		}
	}
	return false
}

// AllowsWorkflow reports whether the confinement grants a workflow id.
func (confinement Confinement) AllowsWorkflow(id string) bool {
	if confinement.TenantWorkflows {
		return strings.TrimSpace(id) != ""
	}
	return containsExact(confinement.Workflows, id)
}

// Empty reports whether the confinement grants nothing at all.
func (confinement Confinement) Empty() bool {
	return len(confinement.Credentials) == 0 && len(confinement.Datastores) == 0 && len(confinement.Workflows) == 0 &&
		!confinement.TenantCredentials && !confinement.TenantDatastores && !confinement.TenantWorkflows
}

// Union returns a confinement that grants whatever either one grants. Neither
// input is modified; the result is normalized when the session is issued.
func (confinement Confinement) Union(other Confinement) Confinement {
	return Confinement{
		Credentials:       append(append([]string(nil), confinement.Credentials...), other.Credentials...),
		Datastores:        append(append([]DatastoreRef(nil), confinement.Datastores...), other.Datastores...),
		Workflows:         append(append([]string(nil), confinement.Workflows...), other.Workflows...),
		TenantCredentials: confinement.TenantCredentials || other.TenantCredentials,
		TenantDatastores:  confinement.TenantDatastores || other.TenantDatastores,
		TenantWorkflows:   confinement.TenantWorkflows || other.TenantWorkflows,
		NodeTypes:         unionNodeTypes(confinement.NodeTypes, other.NodeTypes),
	}
}

// unionNodeTypes widens like the kinds above: a side with no list allows every
// type, so the union does too; two lists allow what either allows.
func unionNodeTypes(left, right []string) []string {
	if len(left) == 0 || len(right) == 0 {
		return nil
	}
	return append(append([]string(nil), left...), right...)
}

// normalized returns the confinement with duplicates, blanks, and stray
// whitespace removed and a deterministic order, so two tokens minted from the
// same workflow are byte-identical and a test can compare them directly.
//
// A kind opened to the whole tenant drops its list: the flag already grants
// every entry, and carrying both would only make the token longer.
func (confinement Confinement) normalized(selfWorkflowID string) Confinement {
	normalized := Confinement{
		TenantCredentials: confinement.TenantCredentials,
		TenantDatastores:  confinement.TenantDatastores,
		TenantWorkflows:   confinement.TenantWorkflows,
		NodeTypes:         trimSorted(confinement.NodeTypes),
	}
	if !confinement.TenantCredentials {
		normalized.Credentials = trimSorted(confinement.Credentials)
	}
	if confinement.TenantWorkflows {
		return normalized.withDatastores(confinement.Datastores)
	}
	normalized.Workflows = trimSorted(confinement.Workflows)
	normalized = normalized.withDatastores(confinement.Datastores)

	// A workflow may always call itself: recursion is the one sub-workflow
	// reference a session cannot be confined out of, because the workflow it
	// names is the one the session already owns.
	if self := strings.TrimSpace(selfWorkflowID); self != "" {
		normalized.Workflows = trimSorted(append(normalized.Workflows, self))
	}
	return normalized
}

// withDatastores sets the normalized data table list, unless the kind is open
// to the whole tenant.
func (normalized Confinement) withDatastores(datastores []DatastoreRef) Confinement {
	if normalized.TenantDatastores {
		return normalized
	}
	seen := map[string]bool{}
	for _, datastore := range datastores {
		id := strings.TrimSpace(datastore.ID)
		name := strings.TrimSpace(datastore.Name)
		if id == "" && name == "" {
			continue
		}
		key := id + "\x00" + strings.ToLower(name)
		if seen[key] {
			continue
		}
		seen[key] = true
		normalized.Datastores = append(normalized.Datastores, DatastoreRef{ID: id, Name: name})
	}
	sort.Slice(normalized.Datastores, func(left, right int) bool {
		if normalized.Datastores[left].ID != normalized.Datastores[right].ID {
			return normalized.Datastores[left].ID < normalized.Datastores[right].ID
		}
		return normalized.Datastores[left].Name < normalized.Datastores[right].Name
	})
	return normalized
}

func trimSorted(values []string) []string {
	seen := map[string]bool{}
	cleaned := make([]string, 0, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" || seen[value] {
			continue
		}
		seen[value] = true
		cleaned = append(cleaned, value)
	}
	if len(cleaned) == 0 {
		return nil
	}
	sort.Strings(cleaned)
	return cleaned
}

func containsExact(values []string, want string) bool {
	want = strings.TrimSpace(want)
	if want == "" {
		return false
	}
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

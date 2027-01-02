// Package n8n converts between n8n workflow JSON and KilasFlow's canonical
// document.
//
// This is a boundary adapter and nothing more. KilasFlow never executes n8n
// JSON and takes no runtime dependency on any n8n package: an import is
// translated into canonical nodes that the existing registry and compiler
// validate exactly as they would a hand-built workflow.
//
// A node type outside the advertised subset is never guessed at. It is
// imported as an explicit unsupported placeholder that keeps its original
// type and parameters, so it stays visible on the canvas — and it fails
// compilation, so a workflow containing one can be inspected and edited but
// never activated or run. Silently mapping an unknown node onto a similar one
// would be far worse than refusing it.
package n8n

import (
	"encoding/json"
	"fmt"
	"github.com/kilaslab/kilas-flow/internal/credentials"
	"maps"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// UnsupportedNodeType is the canonical placeholder an unmappable n8n node
// becomes. It is registered in the node catalogue so the editor can render it.
const UnsupportedNodeType = "kilasflow.unsupported"

// StickyNoteNodeType is the canvas annotation an n8n sticky note becomes.
//
// Mirrored from nodes.StickyNoteNodeType rather than imported, for the same
// reason UnsupportedNodeType is: the adapter must not depend on the node pack.
// TestMirroredNodeTypesMatchTheNodePack keeps the two in step.
const StickyNoteNodeType = "kilasflow.stickyNote"

// Document is the subset of n8n workflow JSON this adapter reads and writes.
//
// Fields outside it are ignored on import and never invented on export; the
// lossy report names what was dropped.
type Document struct {
	Name        string         `json:"name"`
	Nodes       []Node         `json:"nodes"`
	Connections Connections    `json:"connections"`
	Settings    map[string]any `json:"settings,omitempty"`
	PinData     map[string]any `json:"pinData,omitempty"`
	Meta        map[string]any `json:"meta,omitempty"`
	// StaticData is n8n's per-workflow persisted scratch space. It was not even
	// a field, so it was dropped before anything could report it.
	StaticData map[string]any `json:"staticData,omitempty"`
	// Tags is the workflow's tags as raw JSON, read and written by tags.go: a
	// value that is not a well-formed list must cost its tags, not the file.
	Tags json.RawMessage `json:"tags,omitempty"`
}

// Node is one n8n node.
type Node struct {
	ID          string         `json:"id,omitempty"`
	Name        string         `json:"name"`
	Type        string         `json:"type"`
	TypeVersion float64        `json:"typeVersion"`
	Position    []float64      `json:"position,omitempty"`
	Parameters  map[string]any `json:"parameters,omitempty"`
	Credentials map[string]any `json:"credentials,omitempty"`
	Disabled    bool           `json:"disabled,omitempty"`
	Notes       string         `json:"notes,omitempty"`
	// NotesInFlow shows the note under the node on n8n's canvas.
	NotesInFlow bool `json:"notesInFlow,omitempty"`
	// WebhookID is n8n's per-node webhook identity. A node imported as a
	// placeholder must carry it back out, or the exported workflow claims a
	// different endpoint than the one it came from.
	WebhookID string `json:"webhookId,omitempty"`
	// The error-handling set. KilasFlow does not honour these yet — that is a
	// separate ticket — but the placeholder must not lose them, because a node
	// that round-trips without its retry policy silently changes behaviour in
	// the instance it returns to.
	ContinueOnFail   bool    `json:"continueOnFail,omitempty"`
	RetryOnFail      bool    `json:"retryOnFail,omitempty"`
	MaxTries         float64 `json:"maxTries,omitempty"`
	WaitBetweenTries float64 `json:"waitBetweenTries,omitempty"`
	AlwaysOutputData bool    `json:"alwaysOutputData,omitempty"`
	ExecuteOnce      bool    `json:"executeOnce,omitempty"`
	OnError          string  `json:"onError,omitempty"`

	// unreadable is what the export wrote in a numeric field that could not be
	// read as a number. It is filled by UnmarshalJSON and reported on import;
	// the field itself reads as absent.
	unreadable []unreadableField

	// workflowZone is the time zone the node's workflow names in its settings,
	// and empty when it names none. Import fills it for the translators.
	workflowZone string
}

// Connections is n8n's shape: source node *name* → connection kind → one slot
// per output index → the targets on that output.
type Connections map[string]map[string][][]Target

// Target is one end of an n8n connection.
type Target struct {
	Node  string `json:"node"`
	Type  string `json:"type"`
	Index int    `json:"index"`
}

// Unsupported reports one element the adapter refused to map.
// IssueSeverity says what an import or export diagnostic actually costs the
// user, which is the difference between "fix this before activating" and "we
// noticed and moved on".
type IssueSeverity string

const (
	// SeverityBlocking means the workflow cannot run as imported.
	SeverityBlocking IssueSeverity = "blocking"
	// SeverityLossy means the element was carried, but differently.
	SeverityLossy IssueSeverity = "lossy"
	// SeverityDropped means the element was not carried at all. It is not
	// lossy: nothing about it survived, and saying otherwise would imply a
	// setting was applied when it was ignored.
	SeverityDropped IssueSeverity = "dropped"
)

// ImportIssue is one thing the importer could not carry faithfully.
//
// It was called Unsupported when it only ever described a node type with no
// equivalent. It now also reports fields that were dropped or carried
// differently, so the name would have been actively misleading — a `notes`
// field is not "unsupported", it is simply not carried.
type ImportIssue struct {
	// Severity says whether this stops the workflow running.
	Severity IssueSeverity `json:"severity" enum:"blocking,lossy,dropped" doc:"blocking stops the workflow running; lossy was carried differently; dropped was not carried at all"`
	// NodeName is the n8n node's name, which is what a user sees in n8n.
	NodeName string `json:"nodeName,omitempty"`
	NodeID   string `json:"nodeId,omitempty"`
	// Field names the specific element, where there is one — `pinData`,
	// `retryOnFail`. Empty when the issue is about the node as a whole.
	Field string `json:"field,omitempty"`
	// Type and TypeVersion are the original n8n identity, preserved so the
	// message can name exactly what was not supported.
	Type string `json:"type,omitempty"`
	// TypeVersion is the source version exactly as n8n wrote it. It was an int
	// and truncated through a cast, so a node on version 4.2 was reported as
	// version 4 — which is a different node with a different parameter shape,
	// and the diagnostic pointed at the wrong one.
	//
	// It is left out of the JSON when the issue is about no node, or the
	// source node named no version: a zero rendered as "v0", which is no
	// version n8n has.
	TypeVersion workflow.TypeVersion `json:"typeVersion,omitempty,omitzero"`
	Reason      string               `json:"reason"`
	// Replacement is what to use instead of a node the import kept as the
	// unsupported placeholder, when a KilasFlow node does its work: the
	// importer's suggestion, in English, as the replacements table words it.
	//
	// It is a field of its own rather than a sentence appended to Reason. The
	// reason is the diagnosis, and a reader that sorts issues by what their
	// reason says (a report counting credential gaps apart from unsupported
	// nodes) would otherwise read the advice as the diagnosis: a suggestion
	// to "use the HTTP Request node with an OAuth2 credential" is not a
	// missing credential.
	Replacement string `json:"replacement,omitempty" doc:"What to use instead of a node imported as the unsupported placeholder, when a KilasFlow node does its work. Advice, kept apart from reason."`
	// ReplacementType is the KilasFlow node type Replacement starts from, the
	// stable part of the suggestion. Empty when the suggestion names no
	// single node, or there is none.
	ReplacementType string `json:"replacementType,omitempty" doc:"The KilasFlow node type the suggested replacement starts from."`
	// CredentialTypes are the credential types registered here that can stand
	// in for the credential a node used in n8n, on the node type it imported
	// as: the type of the same name first, then the equivalents
	// LocalCredentialTypes lists. Set only on the issue that says a node was
	// imported without its credential, so a client can offer the credentials
	// of exactly those types to attach. Empty when KilasFlow has none.
	CredentialTypes []string `json:"credentialTypes,omitempty" doc:"On an issue saying a node was imported without its credential: the credential types this server registers that can hold what the n8n credential held, on the node type it imported as. A client offers credentials of these types to attach to the node."`
}

// Unsupported is the previous name for ImportIssue.
//
// Kept as an alias so the mapping table's converter signatures, which are
// written once per node type, did not all have to change in the same commit
// that widened the type.
type Unsupported = ImportIssue

// ExportIssue is one thing the exporter could not carry faithfully. It mirrors
// ImportIssue so the two directions read the same way.
type ExportIssue struct {
	Severity IssueSeverity `json:"severity" enum:"blocking,lossy,dropped" doc:"blocking stops the workflow running; lossy was carried differently; dropped was not carried at all"`
	NodeName string        `json:"nodeName,omitempty"`
	Field    string        `json:"field,omitempty"`
	Reason   string        `json:"reason"`
}

// Lossy is the previous name for ExportIssue.
type Lossy = ExportIssue

// mapping is one entry in the advertised node subset.
type mapping struct {
	n8nType   string
	kilasType string
	// kilasVersion is the target version when the source names none.
	kilasVersion workflow.TypeVersion
	// toKilas translates n8n parameters. A nil translator means the node has
	// no parameters worth carrying.
	toKilas func(node Node) (map[string]any, []Unsupported)
	// toN8N translates back. A nil translator exports no parameters.
	toN8N func(node workflow.Node) (map[string]any, []Lossy)
	// kilasTypeFor picks the target type from a variant selector in the source
	// node, for an n8n type that becomes one of two KilasFlow types: n8n's Code
	// node is JavaScript or Python, and only JavaScript runs. Nil means
	// kilasType. It is read on import only; export finds a node by its own
	// type, so each target has an entry of its own.
	kilasTypeFor func(node Node) string
	// refuseKilas names why a source node must not import as this mapping's
	// target, or empty when it may. It exists for mappings whose source
	// carries a variant selector this server does not implement: importing
	// the variant as the target would run a workflow the author never wrote.
	refuseKilas func(node Node) string
	// alsoRuns are operation names the target node runs without offering them
	// in its picker, so unknownOperation lets them through.
	alsoRuns map[string]bool
	// refusesUnknown marks a mapping that carries an unknown resource or
	// operation as written, with a blocking issue saying what to use instead,
	// onto a node whose own validation refuses it. unknownOperation leaves it
	// alone.
	refusesUnknown bool
	// exportTypeVersion is the n8n typeVersion written on export.
	exportTypeVersion float64
	// publishedVersions are the n8n typeVersions the mapped node actually has,
	// transcribed from n8n's own registration.
	//
	// It exists so an imported node can go back out at the version it was
	// authored at instead of being rewritten to one number. n8n's own
	// getNodeType is an exact map lookup with no resolve-down — see
	// packages/workflow/src/versioned-node-type.ts — so a typeVersion it does
	// not publish makes it throw NodeVersionNotFoundError when the file is
	// opened. A version outside this list therefore falls back to
	// exportTypeVersion rather than being written through.
	//
	// Empty means "do not carry the node's own version", which is the right
	// answer for a mapping whose two sides number their versions differently.
	publishedVersions []float64
	// minimumExportVersion raises the written typeVersion for a node whose
	// parameters need a newer n8n version than the pin.
	//
	// It only ever raises: a node imported at a version n8n publishes keeps
	// that version, and one whose configuration would be meaningless at the pin
	// — a Webhook answering several methods exists only from 2.1 — is written
	// at the version that publishes it instead of one that cannot represent it.
	// Zero means the pin applies.
	minimumExportVersion func(node workflow.Node) float64
	// exportVersionFor settles the written typeVersion, in either direction,
	// for a node whose configuration only some of its versions express: an
	// Airtable read flattens its records before 2.2 and nests them from 2.2,
	// so the layout chosen decides the version. Nil leaves the version alone.
	exportVersionFor func(node workflow.Node, version float64) float64
	// importSettings adds node settings an import needs beyond the ones n8n
	// wrote: an n8n version that ran an operation once for the whole input
	// imports with executeOnce. Nil adds none.
	importSettings func(node Node) map[string]any
	// versionFor names the version written for a node whose parameters
	// record which of n8n's versions it behaves as, and replaces the pin and
	// the published-version rules when it is set.
	//
	// It is for a mapping whose n8n versions differ in one behaviour that a
	// parameter carries across: the Facebook Graph API node reads a % in its
	// path literally from 1.1 and as an escape at 1, so the version written
	// is the one whose reading the node has, however it was authored.
	versionFor func(node workflow.Node) float64
	// importVersionFor overrides the version an imported node lands at, for
	// an n8n version whose behaviour only another of this server's versions
	// has: n8n's Summarization Chain 1 always read a document loader, which
	// only this server's version 2 does. A zero version keeps the source's.
	// Nil keeps the source's.
	importVersionFor func(node Node) workflow.TypeVersion
	// sharedVersion marks a mapping whose two sides use the same version
	// numbers, so export writes the node's own version rather than a fixed one.
	//
	// It is what a generated pack needs: the WAHA node is registered at 202409
	// and 202502 because the package it mirrors publishes those, and exporting
	// both as one number would send a workflow back claiming a version it was
	// not authored at.
	sharedVersion bool
	// exportOnly marks a canonical node with no n8n equivalent to import from.
	exportOnly bool
	// importOnly marks an n8n node with no faithful export.
	importOnly bool
	// releasedCredentials are n8n credential types the target needs no
	// counterpart of, because it acts without one here: the KilasFlow node
	// acts on its own workspace where n8n's called an instance with an API
	// key. They are left behind without the blocking issue an unbound
	// credential otherwise raises; the translator says what became of each.
	releasedCredentials []string
	// credentialsInUse names which of the node's listed n8n credential types
	// its parameters actually read. n8n keeps a stale entry in a node's
	// credentials map when the author switches authentication mode or type,
	// and runs with only the one the selected mode names; asking for every
	// listed type would block an import on a credential the workflow never
	// used. It returns a subset of the listed types, and all of them when the
	// parameters cannot say (a mode chosen by an expression). Nil means every
	// listed type is in use.
	credentialsInUse func(node Node) []string
}

// SupportedMappings is the advertised subset, in stable order.
//
// It is deliberately explicit rather than derived: interoperability claims are
// only meaningful if the exact list is written down and testable. The tool
// forms are the one derived part — one toolVariants line each — and the test
// still names every pair they add.
func SupportedMappings() []string {
	names := make([]string, 0, len(mappings))
	for _, entry := range mappings {
		names = append(names, entry.n8nType+" ↔ "+entry.kilasType)
	}
	// The agent-tool forms n8n derives from a mapped node, one pair each.
	for _, baseType := range sortedToolVariantKeys() {
		if base, ok := byKilasType(baseType); ok {
			names = append(names, base.n8nType+"Tool ↔ "+toolVariants[baseType].kilasType)
		}
	}
	// The nodes that ask a person before an agent's tool runs.
	for _, nodeType := range humanReviewSourceTypes() {
		names = append(names, nodeType+" ↔ "+humanReviewNodeType)
	}
	sort.Strings(names)
	return names
}

var mappings = []mapping{
	{
		n8nType: "n8n-nodes-base.manualTrigger", kilasType: "kilasflow.manual", kilasVersion: workflow.V(1),
		exportTypeVersion: 1,
	},
	{
		n8nType: "n8n-nodes-base.set", kilasType: "kilasflow.set", kilasVersion: workflow.V(1),
		exportTypeVersion: 3.4, toKilas: setToKilas, toN8N: setToN8N,
	},
	{
		n8nType: "n8n-nodes-base.if", kilasType: "kilasflow.if", kilasVersion: workflow.V(1),
		exportTypeVersion: 2, toKilas: ifToKilas, toN8N: ifToN8N,
		// Every 2.x reads the filter shape the translator writes, and the filter
		// options it carried (their own version, the type validation) come back
		// with it. Version 1 is a different shape the import rewrites, so it is
		// not listed and goes back at the pin.
		publishedVersions: []float64{2, 2.1, 2.2, 2.3},
	},
	{
		n8nType: "n8n-nodes-base.merge", kilasType: "kilasflow.merge", kilasVersion: workflow.V(1),
		exportTypeVersion: 3, toKilas: mergeToKilas, toN8N: mergeToN8N,
	},
	{
		n8nType: "n8n-nodes-base.httpRequest", kilasType: "kilasflow.httpRequest", kilasVersion: workflow.V(1),
		exportTypeVersion: 4.2, toKilas: httpToKilas, toN8N: httpToN8N,
		credentialsInUse: httpCredentialsInUse,
	},
	{
		n8nType: "n8n-nodes-base.webhook", kilasType: "kilasflow.webhook", kilasVersion: workflow.V(1),
		exportTypeVersion: 2, toKilas: webhookToKilas, toN8N: webhookToN8N,
		minimumExportVersion: webhookMinimumVersion,
	},
	{
		n8nType: "n8n-nodes-base.respondToWebhook", kilasType: "kilasflow.respondToWebhook", kilasVersion: workflow.V(1),
		exportTypeVersion: 1.1, toKilas: respondToKilas, toN8N: respondToN8N,
	},
	// The error workflow pair. An error workflow is what n8n runs when another
	// workflow fails, and both halves of it had no mapping — so a workflow that
	// was *about* handling failures imported as unsupported placeholders.
	{
		n8nType: "n8n-nodes-base.errorTrigger", kilasType: ErrorTriggerNodeType, kilasVersion: workflow.V(1),
		exportTypeVersion: 1, toKilas: errorTriggerToKilas, toN8N: errorTriggerToN8N,
	},
	{
		n8nType: "n8n-nodes-base.stopAndError", kilasType: StopAndErrorNodeType, kilasVersion: workflow.V(1),
		exportTypeVersion: 1, toKilas: stopAndErrorToKilas, toN8N: stopAndErrorToN8N,
	},
	// Execution Data ("save custom execution data"). Both of n8n's versions
	// read the same dataToSave rows, so a node imported at 1.1 goes back at
	// 1.1. Every other node is written at 1, the version the published
	// templates use, so the common import comes back unchanged.
	{
		n8nType: "n8n-nodes-base.executionData", kilasType: ExecutionDataNodeType, kilasVersion: workflow.V(1),
		exportTypeVersion: 1, publishedVersions: []float64{1, 1.1},
		toKilas: executionDataToKilas, toN8N: executionDataToN8N,
		refuseKilas: refuseUnsupportedExecutionDataOperation,
	},
	// The Form Trigger. Both spellings: the community package published it as
	// `n8n-nodes-base.formTrigger` before it was folded into core, and an
	// exported workflow may name either.
	{
		n8nType: "n8n-nodes-base.formTrigger", kilasType: FormTriggerType, kilasVersion: workflow.V(1),
		exportTypeVersion: 2.2, toKilas: formTriggerToKilas, toN8N: formTriggerToN8N,
	},
	{
		n8nType: "@n8n/n8n-nodes-base.formTrigger", kilasType: FormTriggerType, kilasVersion: workflow.V(1),
		exportTypeVersion: 2.2, toKilas: formTriggerToKilas, toN8N: formTriggerToN8N, importOnly: true,
	},
	// The pages after a form trigger: n8n's Form node, whose "Next Form Page"
	// and "Form Ending" continue the same execution in the same browser.
	// Exported at 1, the one version known to read these parameters as
	// written; an imported node keeps no other version, for the reason
	// publishedVersions gives.
	{
		n8nType: "n8n-nodes-base.form", kilasType: FormNodeType, kilasVersion: workflow.V(1),
		exportTypeVersion: 1, publishedVersions: []float64{1}, toKilas: formToKilas, toN8N: formToN8N,
	},
	{
		n8nType: "n8n-nodes-base.scheduleTrigger", kilasType: "kilasflow.schedule", kilasVersion: workflow.V(1),
		exportTypeVersion: 1.2, toKilas: scheduleToKilas, toN8N: scheduleToN8N,
	},
	// The legacy Cron and Interval triggers. n8n hides both — the Schedule
	// Trigger replaced them — but the workflows that use them are still among
	// the most-viewed templates, and kilasflow.schedule runs every schedule
	// either of them could express. importOnly: an imported trigger exports as
	// a Schedule Trigger, which is n8n's own replacement and the node a
	// re-import there shows.
	{
		n8nType: "n8n-nodes-base.cron", kilasType: "kilasflow.schedule", kilasVersion: workflow.V(1),
		exportTypeVersion: 1, toKilas: cronToKilas, importOnly: true,
	},
	{
		n8nType: "n8n-nodes-base.interval", kilasType: "kilasflow.schedule", kilasVersion: workflow.V(1),
		exportTypeVersion: 1, toKilas: intervalToKilas, importOnly: true,
	},
	{
		// Version 2, which is where the operation set lives. Every Postgres
		// node n8n exports carries a typeVersion of 2.4 or higher, and the
		// registry resolves the highest version at or below what a document
		// asks for — so an imported node lands here and its operation carries
		// across as itself rather than being flattened to an empty query.
		n8nType: "n8n-nodes-base.postgres", kilasType: "kilasflow.postgres", kilasVersion: workflow.V(2),
		refusesUnknown: true,
		// 2.7 rather than a lower pin, because 2.7 is the version whose
		// behaviour matches this server's. Below it n8n hands DATE and
		// date-array columns back as JS Date objects where this server returns
		// RFC3339 strings, and below 2.5 it binds query replacements through
		// its own unvalidated legacy path.
		exportTypeVersion: 2.7,
		// Transcribed from Postgres.node.ts at 2.34.0, which registers exactly
		// these. The reference checkout is never a build input, so this is a
		// literal and the test below is what keeps it honest.
		publishedVersions: []float64{1, 2, 2.1, 2.2, 2.3, 2.4, 2.5, 2.6, 2.7},
		toKilas:           postgresToKilas, toN8N: postgresToN8N,
		importVersionFor: sqlImportVersion, minimumExportVersion: postgresMinimumVersion,
	},
	{
		// Version 2, for the same reason PostgreSQL is: every MySQL node n8n
		// exports carries a typeVersion of 2 or higher and would otherwise land
		// on v1 with v2's parameters.
		n8nType: "n8n-nodes-base.mySql", kilasType: "kilasflow.mysql", kilasVersion: workflow.V(2),
		refusesUnknown: true,
		// 2.5 is the highest MySql.node.ts registers, and the one above whose
		// gate n8n validates that every $n placeholder a query names actually
		// has a bound value.
		exportTypeVersion: 2.5,
		publishedVersions: []float64{1, 2, 2.1, 2.2, 2.3, 2.4, 2.5},
		toKilas:           mysqlToKilas, toN8N: mysqlToN8N,
		importVersionFor: sqlImportVersion,
	},
	{
		n8nType: "n8n-nodes-base.stickyNote", kilasType: StickyNoteNodeType, kilasVersion: workflow.V(1),
		exportTypeVersion: 1, toKilas: stickyToKilas, toN8N: stickyToN8N,
	},

	// Data shaping. Aggregate and Split Out are inverses; the rest are the
	// transforms the corpus actually reaches for.
	{
		n8nType: "n8n-nodes-base.aggregate", kilasType: AggregateNodeType, kilasVersion: workflow.V(1),
		exportTypeVersion: 1, toKilas: aggregateToKilas, toN8N: aggregateToN8N,
	},
	{
		n8nType: "n8n-nodes-base.splitOut", kilasType: SplitOutNodeType, kilasVersion: workflow.V(1),
		exportTypeVersion: 1, toKilas: splitOutToKilas, toN8N: splitOutToN8N,
	},
	{
		n8nType: "n8n-nodes-base.sort", kilasType: SortNodeType, kilasVersion: workflow.V(1),
		exportTypeVersion: 1, toKilas: sortToKilas, toN8N: sortToN8N,
	},
	{
		n8nType: "n8n-nodes-base.summarize", kilasType: SummarizeNodeType, kilasVersion: workflow.V(1),
		exportTypeVersion: 1.1, exportVersionFor: summarizeVersionFor, toKilas: summarizeToKilas, toN8N: summarizeToN8N,
	},
	{
		n8nType: "n8n-nodes-base.removeDuplicates", kilasType: RemoveDuplicatesNodeType, kilasVersion: workflow.V(1),
		exportTypeVersion: 2, toKilas: removeDuplicatesToKilas, toN8N: removeDuplicatesToN8N,
	},
	// The data-utility pair: Rename Keys is a Set subset, Compare Datasets a
	// Merge variant with four outputs. Neither node's typeVersions are carried
	// back (publishedVersions is empty): the pin is the version whose
	// parameters the translators write.
	{
		n8nType: "n8n-nodes-base.renameKeys", kilasType: RenameKeysNodeType, kilasVersion: workflow.V(1),
		exportTypeVersion: 1, toKilas: renameKeysToKilas, toN8N: renameKeysToN8N,
	},
	{
		n8nType: "n8n-nodes-base.compareDatasets", kilasType: CompareDatasetsNodeType, kilasVersion: workflow.V(1),
		exportTypeVersion: 2, toKilas: compareDatasetsToKilas, toN8N: compareDatasetsToN8N,
		refuseKilas: refuseUnsupportedCompareDatasetsOption,
	},
	// The file and format family: pure-Go nodes over item data and the binary
	// store. Their parameter names are n8n's own, so the translators copy.
	{
		n8nType: "n8n-nodes-base.crypto", kilasType: CryptoNodeType, kilasVersion: workflow.V(1),
		exportTypeVersion: 1, toKilas: cryptoToKilas, toN8N: cryptoToN8N,
		refuseKilas: refuseUnsupportedCrypto,
	},
	{
		n8nType: "n8n-nodes-base.xml", kilasType: XMLNodeType, kilasVersion: workflow.V(1),
		exportTypeVersion: 1, toKilas: xmlToKilas, toN8N: xmlToN8N,
		refuseKilas: refuseUnsupportedXMLOption,
	},
	{
		n8nType: "n8n-nodes-base.markdown", kilasType: MarkdownNodeType, kilasVersion: workflow.V(1),
		exportTypeVersion: 1, toKilas: markdownToKilas, toN8N: markdownToN8N,
		refuseKilas: refuseUnsupportedMarkdownOption,
	},
	{
		n8nType: "n8n-nodes-base.compression", kilasType: CompressionNodeType, kilasVersion: workflow.V(1),
		exportTypeVersion: 1.1, toKilas: compressionToKilas, toN8N: compressionToN8N,
	},
	{
		n8nType: "n8n-nodes-base.html", kilasType: HTMLNodeType, kilasVersion: workflow.V(1),
		exportTypeVersion: 1.2, toKilas: htmlToKilas, toN8N: htmlToN8N,
		importVersionFor: htmlImportVersion, exportVersionFor: htmlExportVersion,
		refuseKilas: refuseUnsupportedHTMLOption,
	},
	{
		n8nType: "n8n-nodes-base.convertToFile", kilasType: ConvertToFileNodeType, kilasVersion: workflow.V(1),
		exportTypeVersion: 1.1, toKilas: convertToFileToKilas, toN8N: convertToFileToN8N,
		refuseKilas: refuseUnsupportedConvertToFile,
	},
	// Files on the server's disk, confined to the tenant's folder under
	// files.root. Both published versions share one parameter shape.
	{
		n8nType: "n8n-nodes-base.readWriteFile", kilasType: ReadWriteFileNodeType, kilasVersion: workflow.V(1),
		exportTypeVersion: 1.1, publishedVersions: []float64{1, 1.1},
		toKilas: readWriteFileToKilas, toN8N: readWriteFileToN8N,
		refuseKilas: refuseUnsupportedReadWriteFile,
	},
	// Commands on the server's own machine, for its owner's workspace.
	{
		n8nType: executeCommandN8NType, kilasType: ExecuteCommandNodeType, kilasVersion: workflow.V(1),
		exportTypeVersion: 1, toKilas: executeCommandToKilas, toN8N: executeCommandToN8N,
	},
	{
		n8nType: "n8n-nodes-base.editImage", kilasType: EditImageNodeType, kilasVersion: workflow.V(1),
		exportTypeVersion: 1, toKilas: editImageToKilas, toN8N: editImageToN8N,
		refuseKilas: refuseUnsupportedEditImage,
	},
	// The legacy Spreadsheet File node is two native nodes: reading is Extract
	// From File and writing is Convert to File, picked from the node's own
	// operation. The advertised pair names the writing half; importOnly,
	// because an imported node exports as the native node it became.
	{
		n8nType: "n8n-nodes-base.spreadsheetFile", kilasType: ConvertToFileNodeType, kilasVersion: workflow.V(1),
		kilasTypeFor: spreadsheetFileKilasType, toKilas: spreadsheetFileToKilas,
		refuseKilas: refuseUnsupportedSpreadsheetFile, importOnly: true,
	},
	// The legacy Move Binary Data node is the same split by direction: a file
	// read into a JSON field is Extract From File, and JSON written to a file
	// is Convert to File. The advertised pair names the default direction.
	{
		n8nType: "n8n-nodes-base.moveBinaryData", kilasType: ExtractFromFileNodeType, kilasVersion: workflow.V(1),
		kilasTypeFor: moveBinaryDataKilasType, toKilas: moveBinaryDataToKilas,
		refuseKilas: refuseUnsupportedMoveBinaryData, importOnly: true,
	},
	// The Item Lists node: one selector, six operations, each a native node.
	// kilasTypeFor picks the target from the selector the way it does for the
	// Code node's languages; the advertised pair names the default operation's
	// target, because a type-to-type list can only name one. importOnly: the
	// imported node exports as the standalone node it became.
	{
		n8nType: "n8n-nodes-base.itemLists", kilasType: SplitOutNodeType, kilasVersion: workflow.V(1),
		kilasTypeFor: itemListsKilasType, toKilas: itemListsToKilas,
		refuseKilas: refuseUnknownItemListsOperation, importOnly: true,
	},

	// Code. JavaScript runs, as JavaScript, on the embedded engine; Python is
	// kept as a first-class placeholder that refuses to run, or runs where the
	// operator switched it on (pythonMapping). The other entries exist so that
	// each exports back as the n8n node it came from.
	{
		n8nType: "n8n-nodes-base.code", kilasType: JSCodeNodeType, kilasVersion: workflow.V(1),
		kilasTypeFor: codeKilasType, exportTypeVersion: 2, toKilas: codeToKilas, toN8N: codeToN8N,
	},
	{
		n8nType: "n8n-nodes-base.code", kilasType: ForeignCodeNodeType, kilasVersion: workflow.V(1),
		exportTypeVersion: 2, toN8N: codeToN8N, exportOnly: true,
	},
	{
		n8nType: "n8n-nodes-base.code", kilasType: PyCodeNodeType, kilasVersion: workflow.V(1),
		exportTypeVersion: 2, toN8N: codeToN8N, exportOnly: true,
	},
	// The legacy Function nodes. Their JavaScript is real JavaScript written
	// against a sandbox the Code node does not provide, so they land on the
	// same placeholder a Python Code node does: source preserved, one refusal,
	// named replacement. importOnly: the export side finds them through
	// legacyFunctionMapping, because the placeholder type is shared with the
	// Code node.
	{
		n8nType: "n8n-nodes-base.function", kilasType: ForeignCodeNodeType, kilasVersion: workflow.V(1),
		exportTypeVersion: 1, toKilas: functionToKilas, importOnly: true,
	},
	{
		n8nType: "n8n-nodes-base.functionItem", kilasType: ForeignCodeNodeType, kilasVersion: workflow.V(1),
		exportTypeVersion: 1, toKilas: functionItemToKilas, importOnly: true,
	},

	// Workflow composition. Every corpus workflow that factored shared logic
	// into a sub-workflow imported as the unsupported placeholder before.
	{
		n8nType: "n8n-nodes-base.executeWorkflow", kilasType: ExecuteWorkflowNodeType, kilasVersion: workflow.V(1),
		exportTypeVersion: 1.2, toKilas: executeWorkflowToKilas, toN8N: executeWorkflowToN8N,
	},
	{
		n8nType: "n8n-nodes-base.executeWorkflowTrigger", kilasType: ExecuteWorkflowTriggerType, kilasVersion: workflow.V(1),
		exportTypeVersion: 1.1, toKilas: executeWorkflowTriggerToKilas, toN8N: executeWorkflowTriggerToN8N,
	},

	// Time. Both were the unsupported placeholder before, so a single Wait or
	// a single date calculation blocked a whole imported workflow.
	{
		n8nType: "n8n-nodes-base.dateTime", kilasType: DateTimeNodeType, kilasVersion: workflow.V(1),
		refusesUnknown:    true,
		exportTypeVersion: 2, toKilas: dateTimeToKilas, toN8N: dateTimeToN8N,
	},
	{
		n8nType: "n8n-nodes-base.wait", kilasType: WaitNodeType, kilasVersion: workflow.V(1),
		exportTypeVersion: 1.1, toKilas: waitToKilas, toN8N: waitToN8N,
	},

	// Flow control. Every one of these used to become the unsupported
	// placeholder, so a single Switch made an entire imported workflow
	// unactivatable.
	{
		n8nType: "n8n-nodes-base.switch", kilasType: SwitchNodeType, kilasVersion: workflow.V(1),
		exportTypeVersion: 3.2, toKilas: switchToKilas, toN8N: switchToN8N,
	},
	{
		n8nType: "n8n-nodes-base.filter", kilasType: FilterNodeType, kilasVersion: workflow.V(1),
		exportTypeVersion: 2.2, toKilas: filterNodeToKilas, toN8N: filterNodeToN8N,
	},
	{
		n8nType: "n8n-nodes-base.limit", kilasType: LimitNodeType, kilasVersion: workflow.V(1),
		exportTypeVersion: 1, toKilas: limitToKilas, toN8N: limitToN8N,
	},
	{
		n8nType: "n8n-nodes-base.noOp", kilasType: NoOpNodeType, kilasVersion: workflow.V(1),
		exportTypeVersion: 1,
	},
	{
		n8nType: "n8n-nodes-base.splitInBatches", kilasType: LoopNodeType, kilasVersion: workflow.V(1),
		exportTypeVersion: 3, toKilas: splitInBatchesToKilas, toN8N: splitInBatchesToN8N,
	},

	// Telegram. The action node is a pack; the trigger is a built-in, because
	// its registration, its file downloads and its polling mode are behaviour
	// rather than data.
	{
		n8nType: "n8n-nodes-base.telegram", kilasType: TelegramNodeType, kilasVersion: workflow.V(1),
		exportTypeVersion: 1.2, toKilas: telegramToKilas, toN8N: telegramToN8N,
	},
	{
		n8nType: "n8n-nodes-base.telegramTrigger", kilasType: TelegramTriggerNodeType, kilasVersion: workflow.V(1),
		exportTypeVersion: 1.2, toKilas: telegramTriggerToKilas, toN8N: packToN8N,
	},

	// WAHA. Four entries for two nodes: the published package is scoped and an
	// older one was not, and a workflow authored against either has to find the
	// same node.
	//
	// The capitalisation is not a typo and must not be normalised. One package
	// ships `WAHA` in caps for the action node and `wahaTrigger` in camel case
	// for the trigger; these strings are matched byte for byte, exactly as
	// `n8n-nodes-base.mySql` already is, and being helpful about case here
	// would break both mappings at once.
	{
		n8nType: "@devlikeapro/n8n-nodes-waha.WAHA", kilasType: WAHANodeType,
		kilasVersion: workflow.V(202502), sharedVersion: true,
		toKilas: packToKilas, toN8N: packToN8N,
	},
	{
		n8nType: "@devlikeapro/n8n-nodes-waha.wahaTrigger", kilasType: WAHATriggerNodeType,
		kilasVersion: workflow.V(202502), sharedVersion: true,
		toKilas: packToKilas, toN8N: packToN8N,
	},
	// The legacy unscoped forms, listed rather than prefix-matched: an explicit
	// entry is greppable and cannot accidentally capture a package that merely
	// begins with the same characters.
	{
		n8nType: "n8n-nodes-waha.WAHA", kilasType: WAHANodeType,
		kilasVersion: workflow.V(202502), sharedVersion: true,
		toKilas: packToKilas, toN8N: packToN8N, importOnly: true,
	},
	{
		n8nType: "n8n-nodes-waha.wahaTrigger", kilasType: WAHATriggerNodeType,
		kilasVersion: workflow.V(202502), sharedVersion: true,
		toKilas: packToKilas, toN8N: packToN8N, importOnly: true,
	},

	// GOWA (@aldinokemal2104/n8n-nodes-gowa). Mapped onto HTTP against the GOWA
	// REST API for the operations this suite uses; see gowa.go and packs/gowa/GAPS.md.
	{
		n8nType: "@aldinokemal2104/n8n-nodes-gowa.gowa", kilasType: "kilasflow.httpRequest", kilasVersion: workflow.V(1),
		exportTypeVersion: 1, toKilas: gowaToHTTP, toN8N: gowaToN8N,
		refuseKilas: refuseUnknownGOWAOperation,
	},
	{
		n8nType: "n8n-nodes-gowa.gowa", kilasType: "kilasflow.httpRequest", kilasVersion: workflow.V(1),
		exportTypeVersion: 1, toKilas: gowaToHTTP, toN8N: gowaToN8N, importOnly: true,
		refuseKilas: refuseUnknownGOWAOperation,
	},
	// The LangChain cluster. These are the AI node types, which until now had no
	// entry at all and so arrived as the unsupported placeholder — an imported
	// agent was a graph that could be looked at and never activated.
	//
	// The connection direction needs no translation. n8n keys a connection by
	// its source node, and for a typed channel the source is the sub-node and
	// the target is the root agent, which is the direction workflow.Connection
	// already uses. See the cluster translators in parameters.go.
	{
		n8nType: "@n8n/n8n-nodes-langchain.agent", kilasType: "kilasflow.agent", kilasVersion: workflow.V(1),
		exportTypeVersion: 3.1, toKilas: agentToKilas, toN8N: agentToN8N,
		refuseKilas: refuseNonToolsAgent,
	},
	{
		// The same agent offered to another agent as a tool. Its versions are
		// its own: n8n's agent has a 3.1 this one does not.
		n8nType: "@n8n/n8n-nodes-langchain.agentTool", kilasType: "kilasflow.agentTool", kilasVersion: workflow.V(1),
		exportTypeVersion: 3, publishedVersions: []float64{2.2, 3}, toKilas: agentToolToKilas, toN8N: agentToolToN8N,
	},
	{
		n8nType: "@n8n/n8n-nodes-langchain.modelSelector", kilasType: "kilasflow.modelSelector", kilasVersion: workflow.V(1),
		exportTypeVersion: 1, toKilas: modelSelectorToKilas, toN8N: modelSelectorToN8N,
	},
	{
		n8nType: "@n8n/n8n-nodes-langchain.chainLlm", kilasType: "kilasflow.chainLlm", kilasVersion: workflow.V(1),
		exportTypeVersion: 1.9, toKilas: chainToKilas, toN8N: chainToN8N,
	},
	{
		// The chat's settings cross under n8n's own keys, the hosted page,
		// the embedded widget and their auth included; see chat_trigger.go.
		// Every published version lands here, and a chat that streams or
		// answers through Respond to Chat goes back at a version that has it.
		n8nType: n8nChatTriggerType, kilasType: ChatTriggerNodeType, kilasVersion: workflow.V(1),
		exportTypeVersion: 1.1, publishedVersions: []float64{1, 1.1, 1.2, 1.3, 1.4, 1.5},
		minimumExportVersion: chatTriggerMinimumVersion, credentialsInUse: chatCredentialsInUse,
		toKilas: chatTriggerToKilas, toN8N: chatTriggerToN8N,
	},
	{
		// Respond to Chat keeps n8n's keys; see respond_to_chat.go. Every
		// published version lands here. A node goes back at the version it
		// came in at, at 1.0 only while it keeps that version's waitUserReply,
		// and at 1.2, whose behaviour this server's node has, when written here.
		n8nType: n8nRespondToChatType, kilasType: RespondToChatNodeType, kilasVersion: workflow.V(1),
		exportTypeVersion: respondToChatExportVersion, publishedVersions: respondToChatPublishedVersions,
		versionFor: respondToChatVersion, toKilas: respondToChatToKilas, toN8N: respondToChatToN8N,
	},
	{
		n8nType: "@n8n/n8n-nodes-langchain.lmChatOpenAi", kilasType: "kilasflow.lmChatOpenAi", kilasVersion: workflow.V(1),
		// 1.2 rather than the published 1.3: 1.3 switches to OpenAI's Responses
		// API, which is a different wire protocol, and 1.2 is the highest
		// version whose model locator is the shape written here.
		exportTypeVersion: 1.2, toKilas: openAIModelToKilas, toN8N: openAIModelToN8N,
	},
	{
		n8nType: "@n8n/n8n-nodes-langchain.lmChatOpenRouter", kilasType: "kilasflow.lmChatOpenRouter", kilasVersion: workflow.V(1),
		exportTypeVersion: 1, toKilas: openRouterModelToKilas, toN8N: openRouterModelToN8N,
	},
	{
		n8nType: "@n8n/n8n-nodes-langchain.lmChatAnthropic", kilasType: "kilasflow.lmChatAnthropic", kilasVersion: workflow.V(1),
		// 1.3 is the first version whose model is a resource locator, the
		// shape written here.
		exportTypeVersion: 1.3, toKilas: anthropicModelToKilas, toN8N: anthropicModelToN8N,
	},
	{
		n8nType: "@n8n/n8n-nodes-langchain.lmChatAzureOpenAi", kilasType: "kilasflow.lmChatAzureOpenAi", kilasVersion: workflow.V(1),
		exportTypeVersion: 1, toKilas: azureOpenAIModelToKilas, toN8N: azureOpenAIModelToN8N,
	},
	// Hugging Face's text-completion model, on the native node that calls the
	// router's OpenAI-compatible chat completions (huggingface_model.go).
	// n8n publishes version 1 alone.
	{
		n8nType: "@n8n/n8n-nodes-langchain.lmOpenHuggingFaceInference", kilasType: "kilasflow.lmOpenHuggingFaceInference", kilasVersion: workflow.V(1),
		exportTypeVersion: 1, publishedVersions: []float64{1},
		toKilas: huggingFaceModelToKilas, toN8N: huggingFaceModelToN8N,
	},
	{
		n8nType: "@n8n/n8n-nodes-langchain.memoryBufferWindow", kilasType: "kilasflow.memoryBuffer", kilasVersion: workflow.V(1),
		exportTypeVersion: 1.3, toKilas: memoryToKilas, toN8N: memoryToN8N,
	},
	// The durable chat memories and the manager that edits them
	// (FEAT-mj2nek). Each reads and writes the same LangChain history n8n's
	// does, so a workflow moved either way keeps its conversations.
	{
		n8nType: "@n8n/n8n-nodes-langchain.memoryPostgresChat", kilasType: "kilasflow.memoryPostgresChat", kilasVersion: workflow.V(1),
		exportTypeVersion: 1.3, publishedVersions: []float64{1, 1.1, 1.2, 1.3},
		toKilas: memoryPostgresChatToKilas, toN8N: memoryPostgresChatToN8N,
	},
	{
		n8nType: "@n8n/n8n-nodes-langchain.memoryRedisChat", kilasType: "kilasflow.memoryRedisChat", kilasVersion: workflow.V(1),
		exportTypeVersion: 1.5, publishedVersions: []float64{1, 1.1, 1.2, 1.3, 1.4, 1.5},
		toKilas: memoryRedisChatToKilas, toN8N: memoryRedisChatToN8N,
	},
	{
		n8nType: "@n8n/n8n-nodes-langchain.memoryManager", kilasType: "kilasflow.memoryManager", kilasVersion: workflow.V(1),
		exportTypeVersion: 1.1, publishedVersions: []float64{1, 1.1},
		toKilas: memoryManagerToKilas, toN8N: memoryManagerToN8N,
	},
	{
		n8nType: "@n8n/n8n-nodes-langchain.toolHttpRequest", kilasType: "kilasflow.httpTool", kilasVersion: workflow.V(1),
		exportTypeVersion: 1.1, toKilas: httpToolToKilas, toN8N: httpToolToN8N,
		credentialsInUse: httpCredentialsInUse,
	},
	// The tool and model nodes this server already implements, whose n8n
	// equivalents had no entry at all — so they arrived as unsupported
	// placeholders and blocked the whole workflow, although the native node
	// was sitting right there. Every entry below is a mapping between two
	// nodes that both exist; none of them needed new node code.
	{
		n8nType: "@n8n/n8n-nodes-langchain.toolCalculator", kilasType: "kilasflow.calculatorTool", kilasVersion: workflow.V(1),
		exportTypeVersion: 1, toKilas: toolCalculatorToKilas, toN8N: toolCalculatorToN8N,
	},
	{
		n8nType: "@n8n/n8n-nodes-langchain.toolThink", kilasType: "kilasflow.thinkTool", kilasVersion: workflow.V(1),
		exportTypeVersion: 1.1, toKilas: toolThinkToKilas, toN8N: toolThinkToN8N,
	},
	{
		n8nType: "@n8n/n8n-nodes-langchain.toolWikipedia", kilasType: "kilasflow.wikipediaTool", kilasVersion: workflow.V(1),
		exportTypeVersion: 1, toKilas: toolWikipediaToKilas, toN8N: toolWikipediaToN8N,
	},
	{
		n8nType: "@n8n/n8n-nodes-langchain.toolSerpApi", kilasType: "kilasflow.serpApiTool", kilasVersion: workflow.V(1),
		exportTypeVersion: 1, toKilas: toolSerpAPIToKilas, toN8N: toolSerpAPIToN8N,
	},
	{
		n8nType: "@n8n/n8n-nodes-langchain.toolCode", kilasType: "kilasflow.codeTool", kilasVersion: workflow.V(1),
		exportTypeVersion: 1.1, toKilas: toolCodeToKilas, toN8N: toolCodeToN8N,
	},
	{
		n8nType: "@n8n/n8n-nodes-langchain.mcpTrigger", kilasType: "kilasflow.mcpTrigger", kilasVersion: workflow.V(1),
		exportTypeVersion: 2, toKilas: mcpTriggerToKilas, toN8N: mcpTriggerToN8N,
	},
	{
		n8nType: "@n8n/n8n-nodes-langchain.mcpClientTool", kilasType: "kilasflow.mcpClientTool", kilasVersion: workflow.V(1),
		exportTypeVersion: 1.2, toKilas: mcpClientToolToKilas, toN8N: mcpClientToolToN8N,
	},
	// The community package n8n-nodes-mcp's MCP Client tool, onto the same
	// tool (mcp_community.go). importOnly: the official node above is the
	// export, so a round trip lands on n8n's own MCP Client tool.
	{
		n8nType: communityMCPClientToolType, kilasType: "kilasflow.mcpClientTool", kilasVersion: workflow.V(1),
		exportTypeVersion: 1, toKilas: communityMCPClientToolToKilas, importOnly: true,
	},
	{
		n8nType: "@n8n/n8n-nodes-langchain.embeddingsOpenAi", kilasType: EmbeddingsNodeType, kilasVersion: workflow.V(1),
		exportTypeVersion: 1.2, toKilas: embeddingsOpenAiToKilas, toN8N: embeddingsOpenAiToN8N,
	},
	{
		n8nType: "@n8n/n8n-nodes-langchain.vectorStorePGVector", kilasType: VectorStorePGVectorNodeType, kilasVersion: workflow.V(1),
		exportTypeVersion: 1.3, toKilas: vectorStorePGVectorToKilas, toN8N: vectorStorePGVectorToN8N,
	},
	// n8n's Qdrant store, over Qdrant's REST API. A store in update mode is
	// held back: nothing here replaces one document by id.
	{
		n8nType: "@n8n/n8n-nodes-langchain.vectorStoreQdrant", kilasType: VectorStoreQdrantNodeType, kilasVersion: workflow.V(1),
		exportTypeVersion: n8nQdrantExportVersion, toKilas: vectorStoreQdrantToKilas, toN8N: vectorStoreQdrantToN8N,
		refuseKilas: refuseQdrantUpdateMode,
	},
	// n8n's Supabase Vector Store, onto the native store over the project's
	// REST API. Update mode has no counterpart and imports as a placeholder.
	{
		n8nType: "@n8n/n8n-nodes-langchain.vectorStoreSupabase", kilasType: VectorStoreSupabaseNodeType, kilasVersion: workflow.V(1),
		exportTypeVersion: 1.3, publishedVersions: vectorStoreSupabasePublishedVersions,
		toKilas: vectorStoreSupabaseToKilas, toN8N: vectorStoreSupabaseToN8N, refuseKilas: refuseSupabaseUpdateMode,
	},
	{
		n8nType: "@n8n/n8n-nodes-langchain.vectorStorePinecone", kilasType: VectorStorePineconeNodeType, kilasVersion: workflow.V(1),
		exportTypeVersion: pineconeExportVersion, publishedVersions: pineconePublishedVersions, toKilas: vectorStorePineconeToKilas, toN8N: vectorStorePineconeToN8N,
		refuseKilas: refusePineconeUpdateMode,
	},
	{
		n8nType: "@n8n/n8n-nodes-langchain.toolVectorStore", kilasType: VectorStoreToolNodeType, kilasVersion: workflow.V(1),
		exportTypeVersion: 1, toKilas: toolVectorStoreToKilas, toN8N: toolVectorStoreToN8N,
	},
	// n8n's Vector Store Retriever, the sub-node between a retrieve-mode
	// store and the Question and Answer Chain. n8n publishes version 1 only.
	{
		n8nType: "@n8n/n8n-nodes-langchain.retrieverVectorStore", kilasType: RetrieverVectorStoreNodeType, kilasVersion: workflow.V(1),
		exportTypeVersion: 1, publishedVersions: []float64{1},
		toKilas: retrieverVectorStoreToKilas, toN8N: retrieverVectorStoreToN8N,
	},
	// n8n's Simple Vector Store, onto this server's own store. The version
	// written on export is the last one whose memory key is a plain string.
	{
		n8nType: "@n8n/n8n-nodes-langchain.vectorStoreInMemory", kilasType: VectorStoreNodeType, kilasVersion: workflow.V(1),
		exportTypeVersion: 1.1, toKilas: vectorStoreInMemoryToKilas, toN8N: vectorStoreToN8N,
		refuseKilas: refuseInMemoryUpdateMode,
	},
	{
		n8nType: "@n8n/n8n-nodes-langchain.embeddingsOllama", kilasType: EmbeddingsNodeType, kilasVersion: workflow.V(1),
		exportTypeVersion: 1, importOnly: true, toKilas: embeddingsOllamaToKilas,
	},
	{
		n8nType: "@n8n/n8n-nodes-langchain.embeddingsGoogleGemini", kilasType: EmbeddingsNodeType, kilasVersion: workflow.V(1),
		exportTypeVersion: 1, importOnly: true, toKilas: embeddingsGoogleGeminiToKilas,
	},
	// The embeddings providers with APIs of their own (FEAT-gcq50s), each on
	// a native node of the same name whose parameters are n8n's.
	{
		n8nType: "@n8n/n8n-nodes-langchain.embeddingsAzureOpenAi", kilasType: "kilasflow.embeddingsAzureOpenAi", kilasVersion: workflow.V(1),
		exportTypeVersion: 1, toKilas: embeddingsAzureOpenAiToKilas, toN8N: embeddingsAzureOpenAiToN8N,
	},
	{
		n8nType: "@n8n/n8n-nodes-langchain.embeddingsCohere", kilasType: "kilasflow.embeddingsCohere", kilasVersion: workflow.V(1),
		exportTypeVersion: 1, toKilas: embeddingsCohereToKilas, toN8N: embeddingsCohereToN8N,
	},
	{
		n8nType: "@n8n/n8n-nodes-langchain.embeddingsMistralCloud", kilasType: "kilasflow.embeddingsMistralCloud", kilasVersion: workflow.V(1),
		exportTypeVersion: 1, toKilas: embeddingsMistralCloudToKilas, toN8N: embeddingsMistralCloudToN8N,
	},
	{
		n8nType: "@n8n/n8n-nodes-langchain.embeddingsHuggingFaceInference", kilasType: "kilasflow.embeddingsHuggingFaceInference", kilasVersion: workflow.V(1),
		exportTypeVersion: 1, toKilas: embeddingsHuggingFaceInferenceToKilas, toN8N: embeddingsHuggingFaceInferenceToN8N,
	},
	// The two that sign with a cloud account (FEAT-gt1dor).
	{
		n8nType: "@n8n/n8n-nodes-langchain.embeddingsAwsBedrock", kilasType: "kilasflow.embeddingsAwsBedrock", kilasVersion: workflow.V(1),
		exportTypeVersion: 1, toKilas: embeddingsAwsBedrockToKilas, toN8N: embeddingsAwsBedrockToN8N,
	},
	{
		n8nType: "@n8n/n8n-nodes-langchain.embeddingsGoogleVertex", kilasType: "kilasflow.embeddingsGoogleVertex", kilasVersion: workflow.V(1),
		exportTypeVersion: 1, toKilas: embeddingsGoogleVertexToKilas, toN8N: embeddingsGoogleVertexToN8N,
	},
	// n8n's Cohere reranker (FEAT-gt1dor), on the native node of the same
	// name that a store with useReranker on reranks its matches with.
	{
		n8nType: "@n8n/n8n-nodes-langchain.rerankerCohere", kilasType: "kilasflow.rerankerCohere", kilasVersion: workflow.V(1),
		exportTypeVersion: 1, toKilas: rerankerCohereToKilas, toN8N: rerankerCohereToN8N,
	},
	{
		n8nType: "@n8n/n8n-nodes-langchain.documentDefaultDataLoader", kilasType: DocumentLoaderNodeType, kilasVersion: workflow.V(1),
		exportTypeVersion: 1.1, toKilas: documentLoaderToKilas, toN8N: documentLoaderToN8N,
	},
	{
		n8nType: "@n8n/n8n-nodes-langchain.textSplitterRecursiveCharacterTextSplitter", kilasType: TextSplitterNodeType, kilasVersion: workflow.V(1),
		exportTypeVersion: 1, toKilas: packToKilas, toN8N: packToN8N,
	},
	{
		n8nType: "@n8n/n8n-nodes-langchain.textSplitterCharacterTextSplitter", kilasType: CharacterTextSplitterNodeType, kilasVersion: workflow.V(1),
		exportTypeVersion: 1, toKilas: packToKilas, toN8N: packToN8N,
	},
	// n8n counts tokens with cl100k_base; this server estimates them, so the
	// import says the chunk boundaries move.
	{
		n8nType: "@n8n/n8n-nodes-langchain.textSplitterTokenSplitter", kilasType: TokenTextSplitterNodeType, kilasVersion: workflow.V(1),
		exportTypeVersion: 1, toKilas: tokenSplitterToKilas, toN8N: packToN8N,
	},
	{
		n8nType: "n8n-nodes-base.extractFromFile", kilasType: ExtractFromFileNodeType, kilasVersion: workflow.V(1),
		refusesUnknown:    true,
		exportTypeVersion: 1, toKilas: extractFromFileToKilas, toN8N: extractFromFileToN8N,
	},
	{
		n8nType: "n8n-nodes-base.googleDrive", kilasType: GoogleDriveNodeType, kilasVersion: workflow.V(1),
		alsoRuns:          map[string]bool{"deleteFile": true, "deleteFolder": true},
		exportTypeVersion: 3, toKilas: googleDriveToKilas, toN8N: googleDriveToN8N,
		credentialsInUse: googleCredentialInUse(credentials.GoogleDriveOAuthType, atVersionOne),
	},
	{
		n8nType: "n8n-nodes-base.googleDriveTrigger", kilasType: GoogleDriveTriggerNodeType, kilasVersion: workflow.V(1),
		exportTypeVersion: 1, toKilas: googleDriveTriggerToKilas, toN8N: packToN8N,
		credentialsInUse: googleCredentialInUse(credentials.GoogleDriveOAuthType, never),
	},
	{
		n8nType: "n8n-nodes-base.gmail", kilasType: GmailNodeType, kilasVersion: workflow.V(1),
		exportTypeVersion: 2.1, toKilas: gmailToKilas, toN8N: gmailToN8N,
		minimumExportVersion: gmailMinimumExportVersion,
		credentialsInUse:     googleCredentialInUse(credentials.GmailOAuthType, never),
		// The version-2 implementation's versions: export writes that shape
		// (sendTo, emailType), which version 1 does not read. 2.3 is the
		// same implementation with the same parameters; only its custom
		// form changes, keying an answer by a field's custom name and no
		// longer offering a multiple-choice dropdown (gmailToN8N names that).
		publishedVersions: []float64{2, 2.1, 2.2, 2.3},
	},
	{
		n8nType: "n8n-nodes-base.gmailTrigger", kilasType: GmailTriggerNodeType, kilasVersion: workflow.V(1),
		exportTypeVersion: 1.2, toKilas: gmailTriggerToKilas, toN8N: gmailTriggerToN8N,
		credentialsInUse: googleCredentialInUse(credentials.GmailOAuthType, never),
	},
	// Google Sheets and its trigger. The action node imports at the version it
	// was authored at and goes back out at it; 4.7 is the pin because it is the
	// newest n8n publishes. Version 3 has a different parameter shape and is not
	// listed, so an import of it is blocked and an export never writes it.
	{
		n8nType: "n8n-nodes-base.googleSheets", kilasType: GoogleSheetsNodeType, kilasVersion: workflow.V(1),
		refusesUnknown:    true,
		exportTypeVersion: 4.7, publishedVersions: googleSheetsPublishedVersions,
		toKilas: googleSheetsToKilas, toN8N: googleSheetsToN8N, importSettings: googleSheetsSettings,
	},
	{
		n8nType: "n8n-nodes-base.googleSheetsTrigger", kilasType: GoogleSheetsTriggerNodeType, kilasVersion: workflow.V(1),
		exportTypeVersion: 1, publishedVersions: []float64{1},
		toKilas: googleSheetsTriggerToKilas, toN8N: googleSheetsTriggerToN8N,
	},
	// Airtable. Version 2 and its revisions cross as they are; version 1 is
	// rewritten onto the version 2 names and goes back out at 2.2. A read's
	// record layout is a version difference in n8n, so it decides the
	// version written.
	{
		n8nType: "n8n-nodes-base.airtable", kilasType: AirtableNodeType, kilasVersion: workflow.V(1),
		refusesUnknown:    true,
		exportTypeVersion: 2.2, publishedVersions: airtablePublishedVersions,
		toKilas: airtableToKilas, toN8N: airtableToN8N,
		exportVersionFor: airtableExportVersion, importSettings: airtableSettings,
	},
	// Google Calendar, its trigger and Google Docs (FEAT-2m24nh), on the native
	// nodes that read n8n's own parameter names; see googleworkspace.go. The
	// calendar node's 1.x versions share one parameter shape (1.3 moved After
	// and Before out of Options, and the node reads both places; 1.4 and the
	// trigger's 1.1 stop URL-decoding the calendar ID, which the node never
	// does).
	{
		n8nType: "n8n-nodes-base.googleCalendar", kilasType: "kilasflow.googleCalendar", kilasVersion: workflow.V(1),
		exportTypeVersion: 1.3, publishedVersions: []float64{1, 1.1, 1.2, 1.3, 1.4},
		toKilas: googleCalendarToKilas, toN8N: withoutGoogleSignIn(googleCalendarToN8N), refuseKilas: refuseUnsupportedGoogleCalendar,
	},
	{
		n8nType: "n8n-nodes-base.googleCalendarTrigger", kilasType: "kilasflow.googleCalendarTrigger", kilasVersion: workflow.V(1),
		exportTypeVersion: 1, publishedVersions: []float64{1, 1.1},
		toKilas: packToKilas, toN8N: withoutGoogleSignIn(packToN8N), refuseKilas: refuseUnsupportedGoogleCalendarTrigger,
	},
	{
		n8nType: "n8n-nodes-base.googleDocs", kilasType: "kilasflow.googleDocs", kilasVersion: workflow.V(1),
		exportTypeVersion: 2, publishedVersions: []float64{1, 2},
		toKilas: googleDocsToKilas, toN8N: googleDocsToN8N, refuseKilas: refuseUnsupportedGoogleDocs,
		credentialsInUse: googleCredentialInUse(credentials.GoogleDocsOAuthType, atVersionOne),
	},
	// Google Analytics, on the native node that reads n8n's version 2 GA4
	// report keys; see googleanalytics.go. Version 1 spoke Universal
	// Analytics only and is refused at import, so only 2 goes back out.
	{
		n8nType: "n8n-nodes-base.googleAnalytics", kilasType: "kilasflow.googleAnalytics", kilasVersion: workflow.V(1),
		exportTypeVersion: 2, publishedVersions: []float64{2},
		toKilas: googleAnalyticsToKilas, toN8N: packToN8N, refuseKilas: refuseUnsupportedGoogleAnalytics,
	},
	// Google Tasks, on the native node that reads n8n's own parameter keys;
	// see googletasks.go. n8n has published one version.
	{
		n8nType: "n8n-nodes-base.googleTasks", kilasType: "kilasflow.googleTasks", kilasVersion: workflow.V(1),
		exportTypeVersion: 1, publishedVersions: []float64{1},
		toKilas: googleTasksToKilas, toN8N: withoutGoogleSignIn(googleTasksToN8N), refuseKilas: refuseUnsupportedGoogleTasks,
	},
	// The email pair. Send Email's parameter keys are n8n's own on both sides
	// of the version split — v1's top-level ccEmail, bccEmail and attachments
	// and v2's options members are all read by the target node — so the
	// translator carries them and reports only the one thing this server
	// genuinely drops: n8n's attribution footer.
	{
		n8nType: "n8n-nodes-base.emailSend", kilasType: EmailSendNodeType, kilasVersion: workflow.V(1),
		exportTypeVersion: 2.1, publishedVersions: []float64{1, 2, 2.1, 2.2}, minimumExportVersion: emailSendMinimumExportVersion,
		toKilas: emailSendToKilas, toN8N: emailSendToN8N, refuseKilas: refuseUnsupportedEmailSend,
	},
	{
		n8nType: "n8n-nodes-base.emailReadImap", kilasType: EmailReadImapNodeType, kilasVersion: workflow.V(1),
		exportTypeVersion: 2.2, publishedVersions: []float64{2, 2.1, 2.2},
		toKilas: emailReadImapToKilas, toN8N: emailReadImapToN8N,
	},
	// Redis. The node reads n8n's own operations and parameter keys, and an
	// export leaves a parameter out when it is at its default, which the node
	// reads the same way, so the parameters cross as they are. n8n publishes
	// one version of it.
	{
		n8nType: "n8n-nodes-base.redis", kilasType: RedisNodeType, kilasVersion: workflow.V(1),
		exportTypeVersion: 1, toKilas: packToKilas, toN8N: redisToN8N,
	},
	// The RabbitMQ Trigger, as long as it asks for nothing the native one does
	// not do; see rabbitmq.go. n8n publishes one version of it.
	{
		n8nType: "n8n-nodes-base.rabbitmqTrigger", kilasType: RabbitMQTriggerNodeType, kilasVersion: workflow.V(1),
		exportTypeVersion: 1, toKilas: rabbitMQTriggerToKilas, toN8N: rabbitMQTriggerToN8N, refuseKilas: refuseUnsupportedRabbitMQTrigger,
	},
	// The chat-ops nodes (FEAT-wzfz3d). The native nodes read n8n's own
	// parameter names, so the translators carry the parameters across as they
	// are and only write down the defaults an export leaves out. What a native
	// node does not implement never reaches it: a resource, an operation or an
	// option outside its list makes the source node arrive as the unsupported
	// placeholder, with the reason naming it, because a chat message sent
	// differently from how it was written (publicly instead of to one person,
	// without its attachment) is worse than one that is not sent.
	{
		n8nType: "n8n-nodes-base.slack", kilasType: SlackNodeType, kilasVersion: workflow.V(2),
		// The version-2 implementation's versions. Version 1 has another
		// parameter shape, which slackToKilas rewrites onto version 2's
		// names, so it lands at 2 and goes back out there.
		exportTypeVersion: 2.3, publishedVersions: []float64{2, 2.1, 2.2, 2.3, 2.4, 2.5},
		toKilas: slackToKilas, toN8N: slackToN8N, refuseKilas: refuseUnsupportedSlack,
		importVersionFor: slackImportVersion,
	},
	{
		n8nType: "n8n-nodes-base.slackTrigger", kilasType: SlackTriggerNodeType, kilasVersion: workflow.V(1),
		exportTypeVersion: 1, publishedVersions: []float64{1},
		toKilas: slackTriggerToKilas, toN8N: packToN8N,
	},
	{
		n8nType: "n8n-nodes-base.discord", kilasType: DiscordNodeType, kilasVersion: workflow.V(2),
		exportTypeVersion: 2, publishedVersions: []float64{2},
		toKilas: discordToKilas, toN8N: discordToN8N, refuseKilas: refuseUnsupportedDiscord,
	},
	{
		n8nType: "n8n-nodes-base.whatsApp", kilasType: WhatsAppNodeType, kilasVersion: workflow.V(1),
		exportTypeVersion: 1, publishedVersions: []float64{1, 1.1},
		toKilas: whatsAppToKilas, toN8N: whatsAppToN8N, refuseKilas: refuseUnsupportedWhatsApp,
	},
	{
		n8nType: "n8n-nodes-base.whatsAppTrigger", kilasType: WhatsAppTriggerNodeType, kilasVersion: workflow.V(1),
		exportTypeVersion: 1, publishedVersions: []float64{1},
		toKilas: whatsAppTriggerToKilas, toN8N: packToN8N,
	},
	// WordPress posts and pages, under n8n's own parameter names. The user
	// resource, OAuth2 and switching certificate checks off are refused by
	// name; see wordpress.go.
	{
		n8nType: "n8n-nodes-base.wordpress", kilasType: WordPressNodeType, kilasVersion: workflow.V(1),
		exportTypeVersion: 1, publishedVersions: []float64{1},
		toKilas: wordPressToKilas, toN8N: wordPressToN8N, refuseKilas: refuseUnsupportedWordPress,
	},
	// Microsoft Outlook mail through Microsoft Graph, under version 2's
	// parameter names. Version 1 is rewritten into them where the reading is
	// the same, so it goes back out at 2.1; other sign-ins, resources and
	// options are refused by name. See microsoft_outlook.go.
	{
		n8nType: "n8n-nodes-base.microsoftOutlook", kilasType: MicrosoftOutlookNodeType, kilasVersion: workflow.V(1),
		exportTypeVersion: 2.1, publishedVersions: []float64{2, 2.1, 2.2},
		toKilas: microsoftOutlookToKilas, toN8N: microsoftOutlookToN8N, refuseKilas: refuseUnsupportedOutlook,
	},
	// Microsoft Excel workbooks in the signed-in account's OneDrive, under
	// version 2's parameter names. Version 1's operations are rewritten onto
	// version 2's and go back out at 2.3; other sign-ins, operations and
	// parameters are refused by name. See microsoft_excel.go.
	{
		n8nType: "n8n-nodes-base.microsoftExcel", kilasType: MicrosoftExcelNodeType, kilasVersion: workflow.V(1),
		exportTypeVersion: 2.3, publishedVersions: []float64{2, 2.1, 2.2, 2.3},
		toKilas: microsoftExcelToKilas, toN8N: microsoftExcelToN8N, refuseKilas: refuseUnsupportedExcel,
	},
	// Reddit posts, comments, subreddits, users and the signed-in profile,
	// under version 1's names, its only version. Image posts, the profile's
	// blocked users, friends and saved items, and any parameter the node does
	// not read are refused by name. See reddit.go.
	{
		n8nType: "n8n-nodes-base.reddit", kilasType: RedditNodeType, kilasVersion: workflow.V(1),
		exportTypeVersion: 1, publishedVersions: []float64{1},
		toKilas: redditToKilas, toN8N: redditToN8N, refuseKilas: refuseUnsupportedReddit,
	},
	// n8n's own node, which calls an n8n instance's API, turned inward: the
	// workflows and executions of the workspace the workflow is imported
	// into, with no credential. Workflow create, update, delete and
	// getVersion, every other resource, and any parameter the node does not
	// read are refused by name. See kilasflow.go.
	{
		n8nType: "n8n-nodes-base.n8n", kilasType: KilasFlowNodeType, kilasVersion: workflow.V(1),
		exportTypeVersion: 1, publishedVersions: []float64{1},
		toKilas: kilasFlowToKilas, toN8N: kilasFlowToN8N, refuseKilas: refuseUnsupportedKilasFlow,
		releasedCredentials: []string{kilasFlowN8NCredential},
	},
	// APITemplate.io image and PDF creation under version 1's names, its
	// only version. The account resource and any parameter the node does not
	// read are refused by name. See apitemplateio.go.
	{
		n8nType: "n8n-nodes-base.apiTemplateIo", kilasType: "kilasflow.apiTemplateIo", kilasVersion: workflow.V(1),
		exportTypeVersion: 1, publishedVersions: []float64{1},
		toKilas: apiTemplateIoToKilas, toN8N: apiTemplateIoToN8N, refuseKilas: refuseUnsupportedAPITemplateIo,
	},
	// Notion pages, databases and blocks under version 2's parameter names
	// (2 to 2.2), signed with an internal integration's secret. Version 1, an
	// OAuth2 sign-in, the user resource, and any parameter, property type,
	// block type or filter the native node would not honour are refused by
	// name. See notion.go.
	{
		n8nType: "n8n-nodes-base.notion", kilasType: "kilasflow.notion", kilasVersion: workflow.V(1),
		exportTypeVersion: 2.2, publishedVersions: []float64{2, 2.1, 2.2},
		toKilas: notionToKilas, toN8N: notionToN8N, refuseKilas: refuseUnsupportedNotion,
		minimumExportVersion: notionMinimumVersion,
	},
	// LinkedIn posts. The native node reads n8n's names and defaults; another
	// resource, operation or media category, or an additional field it does
	// not send, arrives as the placeholder; see linkedin.go.
	{
		n8nType: "n8n-nodes-base.linkedIn", kilasType: "kilasflow.linkedIn", kilasVersion: workflow.V(1),
		exportTypeVersion: 1, publishedVersions: []float64{1},
		toKilas: linkedInToKilas, toN8N: linkedInToN8N, refuseKilas: refuseUnsupportedLinkedIn,
	},
	// YouTube channels, playlists, playlist items, videos and video
	// categories, under n8n's own parameter names. Channel update, banner
	// upload and any member a collection does not apply to an operation are
	// refused by name; see youtube.go.
	{
		n8nType: "n8n-nodes-base.youTube", kilasType: YouTubeNodeType, kilasVersion: workflow.V(1),
		exportTypeVersion: 1, publishedVersions: []float64{1},
		toKilas: youTubeToKilas, toN8N: youTubeToN8N, refuseKilas: refuseUnsupportedYouTube,
	},
	// GitHub, under n8n's own parameter names. Versions 1 and 1.1 share one
	// shape but for the owner and the repository, text at 1 and locators from
	// 1.1, which the import reads either way and the export writes as 1.1.
	// OAuth2 imports with a blocking issue to attach a token; a resource, an
	// operation or a field the node does not send is refused by name. See
	// github.go.
	{
		n8nType: "n8n-nodes-base.github", kilasType: GitHubNodeType, kilasVersion: workflow.V(1),
		exportTypeVersion: 1.1, publishedVersions: []float64{1, 1.1},
		toKilas: gitHubToKilas, toN8N: gitHubToN8N, refuseKilas: refuseUnsupportedGitHub,
	},
	// Supabase rows, under n8n's own parameter names; n8n publishes version 1
	// alone. OAuth2 imports with a blocking issue to attach a secret key; a
	// resource, an operation, a filter mode or a condition the node does not
	// send is refused by name. Its agent-tool form, supabaseTool, arrives
	// through toolVariants. See supabase.go.
	{
		n8nType: "n8n-nodes-base.supabase", kilasType: SupabaseNodeType, kilasVersion: workflow.V(1),
		exportTypeVersion: 1, publishedVersions: []float64{1},
		toKilas: supabaseToKilas, toN8N: supabaseToN8N, refuseKilas: refuseUnsupportedSupabase,
	},
	// The Facebook Graph API node. The native node reads n8n's names, so the
	// parameters cross as written, with the defaults an export leaves out
	// written down on import and left out again on export. A node the native
	// one cannot run as written (OAuth2, skipped TLS checks) imports with a
	// blocking issue rather than as a placeholder, because the fix is one
	// setting. The version written is the one whose path reading the node has
	// (facebookGraphVersionFor).
	{
		n8nType: "n8n-nodes-base.facebookGraphApi", kilasType: "kilasflow.facebookGraphApi", kilasVersion: workflow.V(1),
		exportTypeVersion: 1.1, publishedVersions: []float64{1, 1.1}, versionFor: facebookGraphVersionFor,
		toKilas: facebookGraphToKilas, toN8N: facebookGraphToN8N,
	},
	// The RSS pair. Both nodes carry n8n's own keys, so the translators are
	// thin; the read node's agent-tool form arrives through toolVariants,
	// one line beside its entry in nodes.toolForms.
	{
		n8nType: "n8n-nodes-base.rssFeedRead", kilasType: RssFeedReadNodeType, kilasVersion: workflow.V(1),
		exportTypeVersion: 1.2, publishedVersions: []float64{1, 1.1, 1.2},
		toKilas: rssFeedReadToKilas, toN8N: rssFeedReadToN8N,
	},
	{
		n8nType: "n8n-nodes-base.rssFeedReadTrigger", kilasType: RssFeedReadTriggerNodeType, kilasVersion: workflow.V(1),
		exportTypeVersion: 1, publishedVersions: []float64{1},
		toKilas: rssFeedReadTriggerToKilas, toN8N: rssFeedReadToN8N,
	},
	// Kafka Trigger, under n8n's parameter names. Written back at 1.3, the first
	// version that says in a parameter when an offset is committed. See kafka.go.
	{
		n8nType: kafkaTriggerN8NType, kilasType: KafkaTriggerNodeType, kilasVersion: workflow.V(1),
		exportTypeVersion: 1.3,
		toKilas:           kafkaTriggerToKilas, toN8N: kafkaTriggerToN8N,
		refuseKilas: refuseUnsupportedKafkaTrigger,
	},
	// OpenWeatherMap. Both versions share one parameter shape, which the
	// native node reads under n8n's keys and defaults.
	{
		n8nType: "n8n-nodes-base.openWeatherMap", kilasType: "kilasflow.openWeatherMap", kilasVersion: workflow.V(1),
		refusesUnknown:    true,
		exportTypeVersion: 1, publishedVersions: openWeatherMapPublishedVersions,
		toKilas: openWeatherMapToKilas, toN8N: openWeatherMapToN8N,
	},
	// Hacker News through its public search API, under n8n's keys and
	// defaults; n8n publishes version 1 alone. See hacker_news.go.
	{
		n8nType: "n8n-nodes-base.hackerNews", kilasType: "kilasflow.hackerNews", kilasVersion: workflow.V(1),
		refusesUnknown:    true,
		exportTypeVersion: 1, publishedVersions: hackerNewsPublishedVersions,
		toKilas: hackerNewsToKilas, toN8N: hackerNewsToN8N,
	},
	// The OpenAI-compatible providers. Each publishes an endpoint that speaks
	// OpenAI's protocol, so the native node is the same one in every case and
	// only the base URL differs.
	{
		n8nType: "@n8n/n8n-nodes-langchain.lmChatOllama", kilasType: "kilasflow.chatModel", kilasVersion: workflow.V(1),
		exportTypeVersion: 1, importOnly: true, toKilas: providerModelToKilas("@n8n/n8n-nodes-langchain.lmChatOllama"),
	},
	{
		n8nType: "@n8n/n8n-nodes-langchain.lmOllama", kilasType: "kilasflow.chatModel", kilasVersion: workflow.V(1),
		exportTypeVersion: 1, importOnly: true, toKilas: providerModelToKilas("@n8n/n8n-nodes-langchain.lmOllama"),
	},
	{
		n8nType: "@n8n/n8n-nodes-langchain.lmChatGoogleGemini", kilasType: "kilasflow.chatModel", kilasVersion: workflow.V(1),
		exportTypeVersion: 1, importOnly: true, toKilas: providerModelToKilas("@n8n/n8n-nodes-langchain.lmChatGoogleGemini"),
	},
	{
		n8nType: "@n8n/n8n-nodes-langchain.lmChatDeepSeek", kilasType: "kilasflow.chatModel", kilasVersion: workflow.V(1),
		exportTypeVersion: 1, importOnly: true, toKilas: providerModelToKilas("@n8n/n8n-nodes-langchain.lmChatDeepSeek"),
	},
	{
		n8nType: "@n8n/n8n-nodes-langchain.lmChatGroq", kilasType: "kilasflow.chatModel", kilasVersion: workflow.V(1),
		exportTypeVersion: 1, importOnly: true, toKilas: providerModelToKilas("@n8n/n8n-nodes-langchain.lmChatGroq"),
	},
	{
		n8nType: "@n8n/n8n-nodes-langchain.lmChatMistralCloud", kilasType: "kilasflow.chatModel", kilasVersion: workflow.V(1),
		exportTypeVersion: 1, importOnly: true, toKilas: providerModelToKilas("@n8n/n8n-nodes-langchain.lmChatMistralCloud"),
	},
	{
		n8nType: "@n8n/n8n-nodes-langchain.lmChatXAiGrok", kilasType: "kilasflow.chatModel", kilasVersion: workflow.V(1),
		exportTypeVersion: 1, importOnly: true, toKilas: providerModelToKilas("@n8n/n8n-nodes-langchain.lmChatXAiGrok"),
	},
	{
		// Versions 1 through 2.2: v1 is [1, 1.1, 1.2, 1.3] and v2 is
		// [2, 2.1, 2.2], transcribed from the two versionDescriptions.
		// 2.2 is the export pin because it is the newest version whose
		// resourceMapper inputs this translator writes.
		n8nType: "@n8n/n8n-nodes-langchain.toolWorkflow", kilasType: "kilasflow.workflowTool", kilasVersion: workflow.V(1),
		exportTypeVersion: 2.2, toKilas: workflowToolToKilas, toN8N: workflowToolToN8N,
	},
	{
		n8nType: "@n8n/n8n-nodes-langchain.outputParserStructured", kilasType: "kilasflow.outputParser", kilasVersion: workflow.V(1),
		exportTypeVersion: 1.3, toKilas: outputParserToKilas, toN8N: outputParserToN8N,
	},
	// n8n's Auto-fixing Output Parser wraps another parser and calls a model
	// to repair its failures; this server's parser carries that repair loop
	// in its own retries, so the wrapper imports as the parser it wraps and
	// the splice in Import merges the two (see parserWrapperInner).
	{
		n8nType: n8nOutputParserAutofixing, kilasType: "kilasflow.outputParser", kilasVersion: workflow.V(1),
		exportTypeVersion: 1, importOnly: true, toKilas: autofixParserToKilas,
	},
	// n8n's Item List Output Parser splits a separator-separated answer into
	// items and counts them; this server's item-list schema source holds the
	// model to a JSON array of items — the same list read a different way,
	// with the count and separator named as the difference.
	{
		n8nType: n8nOutputParserItemList, kilasType: "kilasflow.outputParser", kilasVersion: workflow.V(1),
		exportTypeVersion: 1, importOnly: true, toKilas: itemListParserToKilas,
	},
	// The provider app nodes: an OpenAI or Gemini model named on the node
	// itself. v1's OpenAI family is the shape the target node mirrors; v2
	// renamed the wire protocol, and the refusal names what cannot run.
	{
		n8nType: "@n8n/n8n-nodes-langchain.openAi", kilasType: OpenAIAppNodeType, kilasVersion: workflow.V(1),
		exportTypeVersion: 1.8, publishedVersions: []float64{1, 1.1, 1.2, 1.3, 1.4, 1.5, 1.6, 1.7, 1.8, 2, 2.1, 2.2, 2.3},
		toKilas: openAiAppToKilas, toN8N: openAiAppToN8N,
		refuseKilas: refuseUnsupportedOpenAiOperation,
	},
	{
		n8nType: "@n8n/n8n-nodes-langchain.googleGemini", kilasType: GoogleGeminiAppNodeType, kilasVersion: workflow.V(1),
		exportTypeVersion: 1.2, publishedVersions: []float64{1, 1.1, 1.2},
		toKilas: geminiAppToKilas, toN8N: geminiAppToN8N,
		refuseKilas: refuseUnsupportedGeminiOperation,
	},
	// The root chains. Each is a thin rename onto the node PR #36 landed,
	// with the refusals for the shapes that node does not run.
	{
		n8nType: "@n8n/n8n-nodes-langchain.informationExtractor", kilasType: InformationExtractorType, kilasVersion: workflow.V(1),
		exportTypeVersion: 1.2, publishedVersions: []float64{1, 1.1, 1.2},
		minimumExportVersion: extractorExportVersion,
		toKilas:              informationExtractorToKilas, toN8N: informationExtractorToN8N,
	},
	{
		n8nType: "@n8n/n8n-nodes-langchain.textClassifier", kilasType: TextClassifierType, kilasVersion: workflow.V(1),
		exportTypeVersion: 1.1, publishedVersions: []float64{1, 1.1},
		toKilas: textClassifierToKilas, toN8N: textClassifierToN8N,
		refuseKilas: refuseMultiClassClassification,
	},
	{
		// Every n8n version lands on this server's version 2, which chunks
		// and summarizes by map-reduce, refine or stuff as n8n's does; n8n's
		// version 1 always read a document loader, so it is moved up to 2 as
		// well. The version written back is the one whose output field the
		// node has: 2 answers under response, 2.1 under output.
		n8nType: "@n8n/n8n-nodes-langchain.chainSummarization", kilasType: ChainSummarizationType, kilasVersion: workflow.V(2),
		exportTypeVersion: 2.1, publishedVersions: []float64{1, 2, 2.1},
		toKilas: chainSummarizationToKilas, toN8N: chainSummarizationToN8N,
		refuseKilas: refuseUnsupportedSummarizationInput, importVersionFor: summarizationImportVersion,
		versionFor: summarizationExportVersion,
	},
	{
		n8nType: "@n8n/n8n-nodes-langchain.chainRetrievalQa", kilasType: ChainRetrievalQaType, kilasVersion: workflow.V(1),
		exportTypeVersion: 1.7, publishedVersions: []float64{1, 1.1, 1.2, 1.3, 1.4, 1.5, 1.6, 1.7},
		toKilas: chainRetrievalQaToKilas, toN8N: chainRetrievalQaToN8N,
	},
	{
		// Both n8n versions route each item to one output per category,
		// which only this server's version 2 does, so both land on it; the
		// version written back is 1, which reads every option it carries and
		// runs the items in order, as this server does (1.1 batches them).
		n8nType: "@n8n/n8n-nodes-langchain.sentimentAnalysis", kilasType: SentimentAnalysisType, kilasVersion: sentimentTargetVersion,
		exportTypeVersion: 1, publishedVersions: []float64{1, 1.1},
		toKilas: sentimentAnalysisToKilas, toN8N: sentimentAnalysisToN8N,
		refuseKilas: refuseUnbuildableSentimentCategories, importVersionFor: sentimentImportVersion,
		versionFor: sentimentExportVersion,
	},
	// The Data Table family. Twelve operations across two resources — seven
	// row operations and five table ones, with the table update surfaced as
	// Rename — and the same resource locator and column-mapping surface on
	// both the node and its tool variant. The tool is its own entry rather
	// than a derivation: KilasFlow has no usableAsTool concept to derive
	// from, and the HTTP tool beside it is already a separately registered
	// type. See the translators in parameters.go.
	{
		n8nType: DataTableNodeType, kilasType: DatastoreNodeType, kilasVersion: workflow.V(1),
		exportTypeVersion: 1, toKilas: dataTableToKilas, toN8N: dataTableToN8N,
	},
	{
		n8nType: DataTableToolNodeType, kilasType: DatastoreToolNodeType, kilasVersion: workflow.V(1),
		exportTypeVersion: 1, toKilas: dataTableToolToKilas, toN8N: dataTableToolToN8N,
	},
}

// The WAHA pack's node types, named here so the mapping table and the pack
// cannot disagree about them without a compile error somewhere.
// The flow-control family's node types, named here so the mapping table and
// the node package cannot disagree about them without a compile error.
const (
	AggregateNodeType        = "kilasflow.aggregate"
	SplitOutNodeType         = "kilasflow.splitOut"
	SortNodeType             = "kilasflow.sort"
	SummarizeNodeType        = "kilasflow.summarize"
	RemoveDuplicatesNodeType = "kilasflow.removeDuplicates"
	RenameKeysNodeType       = "kilasflow.renameKeys"
	CompareDatasetsNodeType  = "kilasflow.compareDatasets"
)

// The time family's node types.
const (
	DateTimeNodeType = "kilasflow.dateTime"
	WaitNodeType     = "kilasflow.wait"
)

// The Code node's two targets: JavaScript, which runs, and the placeholder a
// Python Code node becomes.
const (
	JSCodeNodeType      = "kilasflow.jsCode"
	ForeignCodeNodeType = "kilasflow.foreignCode"
)

// The workflow-composition family's node types.
const (
	ExecuteWorkflowNodeType    = "kilasflow.executeWorkflow"
	ExecuteWorkflowTriggerType = "kilasflow.executeWorkflowTrigger"
)

// FormTriggerType is the form trigger's canonical type. Mirrored from
// nodes.FormTriggerType rather than imported, for the same reason every other
// type here is; TestMirroredNodeTypesMatchTheNodePack keeps them in step.
const FormTriggerType = "kilasflow.formTrigger"

// FormNodeType is the Form node's canonical type, the pages after a form
// trigger, mirrored from nodes.FormNodeType.
const FormNodeType = "kilasflow.form"

// ChatTriggerNodeType is the chat start, mirrored from
// nodes.ChatTriggerNodeType: the canvas chat, a hosted page or an embedded
// widget, all imported with their n8n settings.
const ChatTriggerNodeType = "kilasflow.chatTrigger"

const (
	EmbeddingsNodeType          = "kilasflow.embeddings"
	VectorStoreNodeType         = "kilasflow.vectorStore"
	VectorStorePGVectorNodeType = "kilasflow.vectorStorePGVector"
	DocumentLoaderNodeType      = "kilasflow.documentLoader"
	TextSplitterNodeType        = "kilasflow.textSplitter"
	ExtractFromFileNodeType     = "kilasflow.extractFromFile"
	GoogleDriveNodeType         = "kilasflow.googleDrive"
	GoogleDriveTriggerNodeType  = "kilasflow.googleDriveTrigger"
	GmailNodeType               = "kilasflow.gmail"
	GmailTriggerNodeType        = "kilasflow.gmailTrigger"
)

// CharacterTextSplitterNodeType and TokenTextSplitterNodeType are n8n's
// character and token splitters, mirrored from the node pack.
const (
	CharacterTextSplitterNodeType = "kilasflow.characterTextSplitter"
	TokenTextSplitterNodeType     = "kilasflow.tokenTextSplitter"
)

// The email pair's canonical types, mirrored from nodes.EmailSendNodeType and
// nodes.EmailReadImapNodeType for the same reason every other type here is:
// the adapter must not depend on the node pack. The RSS pair's follow.
const (
	EmailSendNodeType     = "kilasflow.emailSend"
	EmailReadImapNodeType = "kilasflow.emailReadImap"

	RedisNodeType = "kilasflow.redis"

	RssFeedReadNodeType        = "kilasflow.rssFeedRead"
	RssFeedReadTriggerNodeType = "kilasflow.rssFeedReadTrigger"
	RssFeedReadToolNodeType    = "kilasflow.rssFeedReadTool"
)

// The provider app nodes and the root chains PR #36 landed, mirrored from
// nodes/openai_app.go and nodes/ai_chains.go for the same reason every other
// type here is: the adapter must not depend on the node pack.
const (
	OpenAIAppNodeType        = "kilasflow.openAi"
	GoogleGeminiAppNodeType  = "kilasflow.googleGemini"
	InformationExtractorType = "kilasflow.informationExtractor"
	TextClassifierType       = "kilasflow.textClassifier"
	ChainSummarizationType   = "kilasflow.chainSummarization"
	ChainRetrievalQaType     = "kilasflow.chainRetrievalQa"
	SentimentAnalysisType    = "kilasflow.sentimentAnalysis"
)

// The n8n output-parser types the kilasflow.outputParser node answers to:
// n8n's structured parser was already mapped; the auto-fixing wrapper and
// the item-list parser are the two the PR #36 follow-up adds.
const (
	n8nOutputParserAutofixing = "@n8n/n8n-nodes-langchain.outputParserAutofixing"
	n8nOutputParserItemList   = "@n8n/n8n-nodes-langchain.outputParserItemList"
)

// The error-workflow pair's canonical types, mirrored from
// nodes.ErrorTriggerNodeType and nodes.StopAndErrorNodeType.
const (
	ErrorTriggerNodeType = "kilasflow.errorTrigger"
	StopAndErrorNodeType = "kilasflow.stopAndError"
)

const (
	SwitchNodeType = "kilasflow.switch"
	FilterNodeType = "kilasflow.filter"
	LimitNodeType  = "kilasflow.limit"
	NoOpNodeType   = "kilasflow.noOp"
	LoopNodeType   = "kilasflow.loop"
)

const (
	WAHANodeType        = "pack.waha"
	WAHATriggerNodeType = "pack.wahaTrigger"
	// TelegramNodeType is the pack; TelegramTriggerNodeType is a built-in.
	TelegramNodeType        = "pack.telegram"
	TelegramTriggerNodeType = "kilasflow.telegramTrigger"
)

// The Data Table family's node types, named here so the mapping table cannot
// drift from them without a compile error somewhere. The capitalisation is
// n8n's own — dataTable in camel case for both the node and its tool variant
// — and is matched byte for byte, never normalised.
const (
	DataTableNodeType     = "n8n-nodes-base.dataTable"
	DataTableToolNodeType = "n8n-nodes-base.dataTableTool"
)

// The datastore family's canonical types, mirrored from nodes.DatastoreNodeType
// and the datastore tool registration rather than imported, for the same
// reason UnsupportedNodeType is: the adapter must not depend on the node pack.
// TestDatastoreTypesMatchTheNodePack keeps them in step.
const (
	DatastoreNodeType     = "kilasflow.datastore"
	DatastoreToolNodeType = "kilasflow.datastoreTool"
)

func byN8NType(nodeType string, catalog workflow.Catalog) (mapping, bool) {
	for _, entry := range mappings {
		if entry.n8nType == nodeType && !entry.exportOnly {
			return entry, true
		}
	}
	if entry, ok := humanReviewMapping(nodeType); ok {
		return entry, true
	}
	if entry, ok := toolVariantMapping(nodeType); ok {
		return entry, true
	}
	// Only for a type the table does not know: a community package
	// this installation runs through the sidecar or a covering pack. The
	// static table stays the authority for everything with a native
	// equivalent, so a package can never override a mapping written here.
	if entry, ok := communityMapping(nodeType, catalog); ok {
		return entry, true
	}
	return ownMapping(nodeType, catalog)
}

// ownTypePrefix starts the type of every built-in node. A pack picks its own.
const ownTypePrefix = "kilasflow."

// ownMapping reads back a node that Export wrote under its own type, because
// n8n has no equivalent of it. Its parameters are this server's already, so
// they are carried as they stand; the compiler checks them like any others.
func ownMapping(nodeType string, catalog workflow.Catalog) (mapping, bool) {
	if nodeType == UnsupportedNodeType {
		return mapping{}, false
	}
	typed, ok := catalog.(workflow.TypeCatalog)
	if !ok || !typed.HasType(nodeType) {
		return mapping{}, false
	}
	return mapping{
		n8nType: nodeType, kilasType: nodeType, kilasVersion: workflow.V(1), sharedVersion: true, importOnly: true,
		toKilas: func(node Node) (map[string]any, []Unsupported) { return node.Parameters, nil },
	}, true
}

// n8nSourceCatalog is implemented by a catalogue whose definitions record the
// community n8n node they were installed from — every sidecar node, and a pack
// that declares its source package. It is an optional extension for the same
// reason TypeCatalog is: a stub catalogue a test passes need not answer.
type n8nSourceCatalog interface {
	ResolveN8NType(packageName, nodeName string) (node.Definition, bool)
	N8NIdentity(nodeType string) (packageName, nodeName string, ok bool)
}

// communityMapping resolves a community n8n node type — "<npm package>.<node>"
// — onto the definition this installation runs for it, when the catalogue has
// one (FEAT-mq412g). The definition's parameters are the package's own, under
// the names the n8n node reads, so the import carries them as themselves; the
// mapping is shared-version, because the sidecar registers the package's own
// node versions and a workflow asking for one it does not have is named rather
// than silently resolved onto a different node.
func communityMapping(nodeType string, catalog workflow.Catalog) (mapping, bool) {
	packageName, nodeName, community := communityTypeParts(nodeType)
	if !community || catalog == nil {
		return mapping{}, false
	}
	resolver, answers := catalog.(n8nSourceCatalog)
	if !answers {
		return mapping{}, false
	}
	definition, found := resolver.ResolveN8NType(packageName, nodeName)
	if !found {
		return mapping{}, false
	}
	return mapping{
		n8nType: nodeType, kilasType: definition.Type, kilasVersion: definition.Version,
		toKilas: packToKilas, sharedVersion: true, importOnly: true,
	}, true
}

// communityTypeParts splits a community n8n node type into its npm package and
// node name — "@apify/n8n-nodes-apify.apify" into "@apify/n8n-nodes-apify" and
// "apify" — and reports whether the type is a community one at all. n8n's own
// packages are not: there is no sidecar to install n8n-nodes-base into, and a
// placeholder for one of those is a gap in this server, not a missing package.
//
// The split is at the last dot, because a package name may contain dots while
// a node name inside it may not.
func communityTypeParts(nodeType string) (packageName, nodeName string, community bool) {
	index := strings.LastIndex(nodeType, ".")
	if index <= 0 || index == len(nodeType)-1 {
		return "", "", false
	}
	packageName, nodeName = nodeType[:index], nodeType[index+1:]
	switch {
	case packageName == "n8n-nodes-base", packageName+"." == ownTypePrefix:
		// Neither n8n's own packages nor this server is installed in a sidecar.
		return "", "", false
	case strings.HasPrefix(packageName, "@n8n/"):
		return "", "", false
	}
	return packageName, nodeName, true
}

// communityExportMapping is the export half of community resolution: a node
// the import resolved onto a sidecar or pack definition goes back out as the
// community n8n node it came from, with its parameters carried as themselves.
// Without this the fallback would write the server's own type — a string n8n
// shows as an unrecognised node — for a workflow n8n itself authored.
func communityExportMapping(node workflow.Node, catalog workflow.Catalog) (mapping, bool) {
	if catalog == nil {
		return mapping{}, false
	}
	resolver, answers := catalog.(n8nSourceCatalog)
	if !answers {
		return mapping{}, false
	}
	packageName, nodeName, ok := resolver.N8NIdentity(node.Type)
	if !ok {
		return mapping{}, false
	}
	return mapping{
		n8nType: packageName + "." + nodeName, kilasType: node.Type,
		exportTypeVersion: 1, sharedVersion: true, toN8N: packToN8N,
	}, true
}

// toolVariant is the KilasFlow tool a mapped node's agent-tool form becomes.
type toolVariant struct {
	kilasType string
	// toKilas is the base node's translator plus the tool's own naming and
	// description, so the request the tool makes is read exactly as the
	// node's would be. Nil derives it from the base mapping (toolFormToKilas).
	toKilas func(node Node) (map[string]any, []Unsupported)
	// toN8N is the export translator. Nil derives it from the base mapping
	// (toolFormToN8N).
	toN8N func(node workflow.Node) (map[string]any, []Lossy)
	// publishedVersions are the n8n versions the tool has, when they are not
	// the base node's: n8n offers a node as a tool only from the version
	// whose implementation declares it usable as one.
	publishedVersions []float64
}

// toolVariants is keyed by the KilasFlow type the base node imports as. n8n
// exports every usableAsTool node as its own type with Tool appended,
// carrying the base node's parameters plus toolDescription, so one entry here
// covers that whole family instead of one mapping per n8n type. A base node
// with no entry has no tool form on this server yet. The Data Table tool is
// not here: it has an explicit mapping of its own, found first.
//
// Every entry but the HTTP tool's is a tool form (nodes/tool_form.go), which
// imports and exports through the derived translators. Adding one is a line
// here beside its entry in nodes.toolForms.
var toolVariants = map[string]toolVariant{
	"kilasflow.httpRequest": {kilasType: "kilasflow.httpTool", toKilas: httpToolToKilas},
	GmailNodeType:           {kilasType: GmailToolNodeType, toKilas: gmailToolToKilas},
	"kilasflow.postgres": {
		kilasType: PostgresToolNodeType, toKilas: postgresToolToKilas,
		// The version-2 implementation is the one usable as a tool.
		publishedVersions: []float64{2, 2.1, 2.2, 2.3, 2.4, 2.5, 2.6, 2.7},
	},
	TelegramNodeType: {kilasType: TelegramToolNodeType, toKilas: telegramToolToKilas},
	// The RSS Read tool: the read node with the tool's own naming, which is
	// what n8n's onboarding template 6270 asks an agent for.
	RssFeedReadNodeType: {kilasType: RssFeedReadToolNodeType, toKilas: rssFeedReadToolToKilas},
	// The Google Sheets tool has the base node's versions (4 to 4.7).
	GoogleSheetsNodeType: {kilasType: GoogleSheetsToolNodeType, toKilas: googleSheetsToolToKilas},
	// The Google Calendar tool has its base node's versions (1 to 1.4).
	GoogleCalendarNodeType: {kilasType: GoogleCalendarToolNodeType, toKilas: googleCalendarToolToKilas},
	// The Google Docs tool is version 2 only: n8n's version-1 Docs node is
	// not usable as a tool.
	GoogleDocsNodeType: {kilasType: GoogleDocsToolNodeType, toKilas: googleDocsToolToKilas, publishedVersions: []float64{2}},
	// The Google Tasks tool has its base node's one version.
	GoogleTasksNodeType: {kilasType: GoogleTasksToolNodeType, toKilas: googleTasksToolToKilas},
	// The Airtable tool has its base node's versions (2 to 2.2, and 1).
	AirtableNodeType: {kilasType: AirtableToolNodeType, toKilas: airtableToolToKilas},
	// The Date & Time tool is version 2 only: n8n's version-1 node is not
	// usable as a tool.
	DateTimeNodeType: {kilasType: DateTimeToolNodeType, toKilas: dateTimeToolToKilas, publishedVersions: []float64{2}},
	// The Slack tool is the version-2 implementation's: version 1 is not
	// usable as a tool.
	SlackNodeType: {
		kilasType: SlackToolNodeType, toKilas: slackToolToKilas,
		publishedVersions: []float64{2, 2.1, 2.2, 2.3, 2.4, 2.5},
	},
	// The Supabase tool has its base node's one version.
	SupabaseNodeType: {kilasType: SupabaseToolNodeType, toKilas: supabaseToolToKilas},
}

// toolVariantMapping derives the import mapping of an n8n <type>Tool from
// its base node's. It is import-only: export finds the KilasFlow tool through
// toolVariantExportMapping, or through its own explicit entry where it has one
// (the HTTP tool's), so a round trip lands on the n8n node that tool is
// mapped to.
func toolVariantMapping(nodeType string) (mapping, bool) {
	base, ok := toolVariantBase(nodeType)
	if !ok {
		return mapping{}, false
	}
	variant, ok := toolVariants[base.kilasType]
	if !ok {
		return mapping{}, false
	}
	toKilas := variant.toKilas
	if toKilas == nil {
		toKilas = toolFormToKilas(base)
	}
	if variant.publishedVersions != nil {
		toKilas = withToolVersionIssue(toKilas, variant.publishedVersions)
	}
	return mapping{
		n8nType: nodeType, kilasType: variant.kilasType, kilasVersion: base.kilasVersion,
		toKilas: toKilas, refuseKilas: base.refuseKilas, importOnly: true,
		alsoRuns: base.alsoRuns, refusesUnknown: base.refusesUnknown,
		// The tool form reads the base node's parameters, its authentication
		// among them, so the same credentials are in use.
		credentialsInUse: base.credentialsInUse,
	}, true
}

// withToolVersionIssue reports a tool at a version n8n never published as a
// tool: its base node has that version, but not as an agent's tool, so the
// workflow did not come from an n8n this server mirrors.
func withToolVersionIssue(toKilas func(node Node) (map[string]any, []Unsupported), published []float64) func(node Node) (map[string]any, []Unsupported) {
	return func(node Node) (map[string]any, []Unsupported) {
		parameters, issues := toKilas(node)
		version := sourceTypeVersion(node.TypeVersion)
		if version.IsZero() {
			return parameters, issues
		}
		for _, known := range published {
			if known == version.Float() {
				return parameters, issues
			}
		}
		return parameters, append(issues, Unsupported{
			Severity: SeverityBlocking, Field: "typeVersion",
			Reason: fmt.Sprintf("this workflow uses %s version %s, which n8n does not publish as a tool. It was imported "+
				"at that version and will not run until the node is changed.", node.Type, version),
		})
	}
}

// toolVariantExportMapping is the export mapping of a tool form: n8n's
// <base>Tool, at the base node's versions, through the derived translator.
func toolVariantExportMapping(kilasType string) (mapping, bool) {
	for _, baseType := range sortedToolVariantKeys() {
		variant := toolVariants[baseType]
		if variant.kilasType != kilasType {
			continue
		}
		base, ok := byKilasType(baseType)
		if !ok {
			return mapping{}, false
		}
		toN8N := variant.toN8N
		if toN8N == nil {
			toN8N = toolFormToN8N(base)
		}
		published := variant.publishedVersions
		if published == nil {
			published = base.publishedVersions
		}
		return mapping{
			n8nType: base.n8nType + "Tool", kilasType: kilasType, kilasVersion: base.kilasVersion,
			exportTypeVersion: base.exportTypeVersion, publishedVersions: published,
			minimumExportVersion: base.minimumExportVersion, exportVersionFor: base.exportVersionFor, toN8N: toN8N,
			refuseKilas: base.refuseKilas,
		}, true
	}
	return mapping{}, false
}

// toolVariantBase is the mapping of the node an n8n <type>Tool is the agent
// form of, when that node imports.
func toolVariantBase(nodeType string) (mapping, bool) {
	baseType, isTool := strings.CutSuffix(nodeType, "Tool")
	if !isTool || baseType == "" {
		return mapping{}, false
	}
	for _, entry := range mappings {
		if entry.n8nType == baseType && !entry.exportOnly {
			return entry, true
		}
	}
	return mapping{}, false
}

// placeholderSentence is what every unmapped placeholder's report reason says
// after its cause.
const placeholderSentence = "It was imported as an unsupported placeholder: the workflow can be edited, but it cannot run until this node is replaced."

// unmappedReason is the placeholder's diagnostic for a type with no mapping,
// as the import report gives it before any suggestion: the cause, then what
// the placeholder means. cause is the same without that second part, which is
// what the placeholder keeps for its panel, where the consequence is already
// said.
//
// A tool variant whose base node imports is not "no equivalent": the node is
// here, its agent-tool form is what is missing, and saying so tells the
// author the step node is the way to keep the work.
func unmappedReason(nodeType string) (reason, cause string) {
	if base, ok := toolVariantBase(nodeType); ok {
		cause = fmt.Sprintf("KilasFlow imports the n8n node %q, but not its agent-tool form %q: there is no %s tool here yet.",
			base.n8nType, nodeType, base.kilasType)
		return cause + " It was imported as an unsupported placeholder: the workflow can be edited, but it cannot run until this tool is replaced.", cause
	}
	if refusal, ok := deliberatelyUnavailable[nodeType]; ok {
		cause = refusal.cause(nodeType)
		return cause + " " + placeholderSentence, cause
	}
	cause = fmt.Sprintf("KilasFlow has no equivalent of the n8n node %q.", nodeType)
	// A community package this installation does not run is not a gap in this
	// server — it is an install the operator can make, and the reason says
	// which one rather than leaving the author to guess.
	if packageName, _, community := communityTypeParts(nodeType); community {
		cause += fmt.Sprintf(" Install npm package %s in the sidecar and import the workflow again to run it here.", packageName)
	}
	return cause + " " + placeholderSentence, cause
}

// deliberateRefusal is why an n8n node is absent on purpose. Where the work
// goes instead is its entry in replacements, which every one of them has.
type deliberateRefusal struct {
	// does is what the node does, as the clause after "It ".
	does string
	// exposes is the host resource a workflow would reach through it.
	exposes string
}

// cause says what was refused and that the refusal is a decision rather than
// a gap.
func (refusal deliberateRefusal) cause(nodeType string) string {
	return fmt.Sprintf("KilasFlow deliberately does not offer the n8n node %q. It %s, and a workflow here runs inside a shared, multi-tenant engine "+
		"that must not hand its host's %s to any one workflow.",
		nodeType, refusal.does, refusal.exposes)
}

// deliberatelyUnavailable is the reason table for the server-local nodes:
// the ones whose whole job is to touch the machine the engine runs on. They
// are not gaps to be filled — a hosted, multi-tenant engine that read its own disk
// for a workflow would be handing every tenant the host — so the diagnostic says
// that, and points at the nodes that do the
// legitimate part of the work through a boundary the engine controls: Google
// Drive for files, HTTP Request for services, and the Data table for records.
//
// Only a node whose purpose is the host belongs here. A node that is merely
// not built yet keeps the plain "no equivalent" sentence (and, where a native
// node covers part of it, an entry in replacements), so this table never
// excuses a gap.
var deliberatelyUnavailable = map[string]deliberateRefusal{
	"n8n-nodes-base.writeBinaryFile": {
		does:    "writes workflow binary data to a file on the host's disk",
		exposes: "filesystem",
	},
	"n8n-nodes-base.localFileTrigger": {
		does:    "watches a folder on the host's disk and starts the workflow when a file changes",
		exposes: "filesystem",
	},
	"n8n-nodes-base.ssh": {
		does:    "opens an SSH session from the engine's host to another machine and runs commands there",
		exposes: "network position and keys",
	},
	"n8n-nodes-base.ftp": {
		does:    "connects to FTP and SFTP servers from the engine's host",
		exposes: "network position",
	},
}

func byKilasType(nodeType string) (mapping, bool) {
	for _, entry := range mappings {
		if entry.kilasType == nodeType && !entry.importOnly {
			return entry, true
		}
	}
	// A tool form exports as its base node's n8n tool. After the table, so a
	// tool with an explicit entry of its own (the HTTP tool) keeps it.
	return toolVariantExportMapping(nodeType)
}

// ImportFragment converts nodes pasted from an n8n canvas.
//
// It is Import, not a second translator: a paste has to produce exactly what
// importing the same JSON would, and two translators would drift the day one
// of them learned a node. What differs is the report. n8n's clipboard carries
// its instance metadata, and a paste lands in a workflow that keeps its own
// settings and static data, so the document-level entries saying those were
// not carried describe nothing the user did. Pinned data stays reported: a
// paste lands under names the workflow it joins may already use — the editor
// renames a colliding node — and a pin keyed by the old name would point at
// nothing. So does a loop, which the paste brings with it whole; the rest of
// the fragment's shape — no trigger, an input nothing feeds yet — is the shape
// of a piece of a workflow, and is not.
func ImportFragment(payload []byte, catalog workflow.Catalog) (ImportResult, error) {
	// Nothing is switched off for being unreached: a paste is wired into the
	// workflow it lands in, so whether a trigger reaches its nodes is decided
	// there, not by the fragment on its own.
	result, err := importDocument(payload, catalog, false)
	if err != nil {
		return ImportResult{}, err
	}
	kept := make([]ImportIssue, 0, len(result.Unsupported))
	pinDropped := len(result.Document.PinData) > 0
	for _, issue := range result.Unsupported {
		if issue.NodeID == "" && issue.NodeName == "" && workflowOnlyField(issue.Field) {
			continue
		}
		if issue.Field == "topology" {
			continue
		}
		// Replaced by one paste-level entry below: whatever the pin was, a
		// paste cannot carry it.
		if issue.Field == "pinData" {
			pinDropped = true
			continue
		}
		kept = append(kept, issue)
	}
	result.Unsupported = kept
	if pinDropped {
		result.Unsupported = append(result.Unsupported, ImportIssue{
			Severity: SeverityDropped, Field: "pinData",
			Reason: "pinned data is keyed by node name, and a paste renames its nodes to the names the workflow it lands in has room for; " +
				"it was not carried, so the nodes that had it pinned will run for real",
		})
		result.Document.PinData = nil
	}
	return result, nil
}

// workflowOnlyField reports a document-level element a pasted fragment has no
// use for, because the workflow it lands in keeps its own.
func workflowOnlyField(field string) bool {
	return field == "meta" || field == "settings" || field == "staticData" || field == "tags" || strings.HasPrefix(field, "settings.")
}

// ImportResult is one converted workflow plus everything the adapter refused.
type ImportResult struct {
	Document    workflow.Document
	Unsupported []Unsupported
	// WorkflowReferences is every n8n workflow ID the document's sub-workflow
	// calls name, as ImportWith and ImportFragmentWith read it before any map
	// is applied. Import and ImportFragment leave it empty.
	WorkflowReferences []WorkflowReference
}

// Import converts n8n workflow JSON into a canonical KilasFlow document.
//
// The result is a *draft*. The caller saves it through the normal repository
// path, and the existing compiler is what decides whether it can be activated
// or run. That keeps one validation authority rather than a second, weaker one
// inside the adapter: the report's cycle and topology entries are that
// compiler's own verdict on the saved document, asked for, never restated.
//
// The catalogue is read, never validated against. n8n identifies a connection
// endpoint by kind and index; KilasFlow identifies it by port name, and the
// only authority on what ports a node type declares is the registry. Asking it
// is what lets a typed AI edge land on the right port without a second
// hardcoded table to drift from the definitions. A nil catalogue falls back to
// the positional names, which can only resolve the item channel.
func Import(payload []byte, catalog workflow.Catalog) (ImportResult, error) {
	return importDocument(payload, catalog, true)
}

// importDocument is Import, and ImportFragment without switchOffStranded.
func importDocument(payload []byte, catalog workflow.Catalog, switchOff bool) (ImportResult, error) {
	if len(payload) == 0 {
		return ImportResult{}, fmt.Errorf("no workflow JSON was supplied")
	}
	payload, title := unwrapTemplate(payload)
	var source Document
	decoder := json.NewDecoder(strings.NewReader(string(payload)))
	if err := decoder.Decode(&source); err != nil {
		return ImportResult{}, fmt.Errorf("this is not valid n8n workflow JSON: %w", plainDecodeError("the workflow", err))
	}
	if len(source.Nodes) == 0 {
		return ImportResult{}, fmt.Errorf("the workflow contains no nodes")
	}

	name := strings.TrimSpace(source.Name)
	if name == "" {
		name = title
	}
	if name == "" {
		name = "Imported workflow"
	}

	// Before anything reads the connections: an appending Merge's unwired
	// inputs are closed up, which renumbers edges into it.
	mergeCompacted := compactMergeInputs(&source)
	// A Sentiment Analysis list's trailing blank categories, with no wire on
	// their outputs, are dropped, which moves its error output down too.
	sentimentTrimmed := trimSentimentTrailingBlanks(&source)
	// And a reranker wire n8n ignores is dropped, as n8n treats it.
	rerankerIssues := rerankerWireIssues(&source)
	// Code that gathers the batches of an older loop run by run finds the last only.
	rerankerIssues = append(rerankerIssues, splitInBatchesRunIssues(&source)...)
	// And a tool wired to an OpenAI node that hides its tools input is one
	// n8n never called.
	rerankerIssues = append(rerankerIssues, openAiHiddenToolWireIssues(&source)...)

	// A placeholder's declared ports must cover the edges the source workflow
	// drew, so the arity has to be known before the node is converted — which
	// means reading the connections first. Getting this wrong is not a subtle
	// failure: the compiler rejects the edge for an unknown port before the
	// placeholder's own validator runs, so the user is told their topology is
	// broken rather than that a node is unsupported.
	arityByName := observedArity(source.Connections)

	// A List Tools node of the community MCP client whose server an Execute
	// Tool node on the same agent offers is switched off, not imported twice.
	coveredMCPListings := communityMCPListingsCovered(source)

	unsupported := append(make([]Unsupported, 0), rerankerIssues...)
	nodes := make([]workflow.Node, 0, len(source.Nodes))
	// n8n connections are keyed by node *name*; KilasFlow's are keyed by ID.
	idByName := make(map[string]string, len(source.Nodes))
	seenName := make(map[string]bool, len(source.Nodes))
	// sourceByID is the n8n node each imported one came from, so a diagnostic
	// raised about the whole graph can still name the node's n8n identity.
	sourceByID := make(map[string]Node, len(source.Nodes))

	settings, settingIssues := importSettings(source.Settings)
	workflowZone, _ := settings["timezone"].(string)

	for index, node := range source.Nodes {
		node.workflowZone = workflowZone
		// Verbatim, never trimmed. n8n keys connections by the name as written,
		// and a name with a trailing space is legal there — so trimming here and
		// looking the raw name up below dropped every edge of a node called
		// "Get ScreenShot ". Only a name that is *entirely* whitespace needs a
		// substitute, because nothing can refer to it.
		name := node.Name
		if strings.TrimSpace(name) == "" {
			name = fmt.Sprintf("Node %d", index+1)
		}
		if seenName[name] {
			// n8n keys connections by name, so duplicates would make the graph
			// ambiguous. Refusing beats importing something that routes wrongly.
			return ImportResult{}, fmt.Errorf("two nodes are both named %q; n8n connections are keyed by name, so this workflow cannot be imported unambiguously", name)
		}
		seenName[name] = true

		// n8n keeps an id of any length. Here one that no node may have gives way
		// like a missing one: nothing in an export refers to a node by its id.
		id := strings.TrimSpace(node.ID)
		if _, taken := sourceByID[id]; id == "" || taken || !workflow.StorableNodeID(id) {
			// n8n connects nodes by name, so a file with two nodes of one ID, as
			// scripts and models write them, runs there.
			for id = fmt.Sprintf("n8n-%d", index+1); ; id += "-n8n" {
				if !slices.ContainsFunc(source.Nodes, func(other Node) bool { return strings.TrimSpace(other.ID) == id }) {
					break
				}
			}
		}
		idByName[name] = id
		sourceByID[id] = node

		converted := workflow.Node{
			ID: id, Name: name,
			Position: positionFrom(node.Position),
		}
		// Before the branches below, because an unsupported node reads these
		// fields too: its capsule is rebuilt from the decoded node, so what
		// could not be read is not in it either.
		unsupported = append(unsupported, unreadableIssues(name, id, node)...)
		if note, compacted := mergeCompacted[node.Name]; compacted {
			unsupported = append(unsupported, ImportIssue{
				Severity: SeverityLossy, NodeName: name, NodeID: id, Field: "numberInputs",
				Type: node.Type, TypeVersion: sourceTypeVersion(node.TypeVersion), Reason: note,
			})
		}
		if note, trimmed := sentimentTrimmed[node.Name]; trimmed {
			unsupported = append(unsupported, ImportIssue{
				Severity: SeverityLossy, NodeName: name, NodeID: id, Field: "options.categories",
				Type: node.Type, TypeVersion: sourceTypeVersion(node.TypeVersion), Reason: note,
			})
		}

		entry, supported := byN8NType(node.Type, catalog)
		if !supported {
			// Preserved rather than dropped: the node stays visible with its
			// original identity, and the placeholder refuses to compile.
			//
			// The capsule is the whole source node, not a summary of it. A
			// placeholder exists so a node "came from n8n and belongs there",
			// and a round trip that returned it stripped of its credentials,
			// its notes or its retry policy would defeat exactly that.
			reason, cause := unmappedReason(node.Type)
			unsupported = append(unsupported, placeholderFor(&converted, name, id, node, arityByName, reason, cause, unmappedReplacement(node.Type)))
			nodes = append(nodes, converted)
			continue
		}
		entry = pythonMapping(entry, node, catalog)
		// A mapped node the source variant disqualifies: imported as the
		// target it would run a workflow the author never wrote, so it
		// arrives as the same placeholder an unmapped node does.
		if entry.refuseKilas != nil {
			if reason := entry.refuseKilas(node); reason != "" {
				// The refusal names the setting this node's own mapping does
				// not carry, and that is the advice; the suggestion is only
				// the native node itself, set up again.
				unsupported = append(unsupported, placeholderFor(&converted, name, id, node, arityByName, reason, reason, refusedReplacement(entry, node)))
				nodes = append(nodes, converted)
				continue
			}
		}

		reported := len(unsupported)
		// Node-level elements the mapping does not carry. This runs only for a
		// *mapped* node: an unsupported one keeps the whole source node in its
		// capsule and returns it on export, so reporting these there would say
		// something was lost when it was preserved.
		unsupported = append(unsupported, nodeIssues(name, id, node)...)
		settings := errorHandlingSettings(node)
		if entry.importSettings != nil {
			for key, value := range entry.importSettings(node) {
				settings[key] = value
			}
		}
		if len(settings) > 0 {
			converted.Settings = settings
		}
		converted.Settings = withNotes(converted.Settings, node)

		converted.Type = entry.kilasType
		if entry.kilasTypeFor != nil {
			converted.Type = entry.kilasTypeFor(node)
		}
		// n8n's own typeVersion is preserved rather than replaced with the
		// mapping's target. KilasFlow's node versions mirror n8n's, so keeping
		// the source version means an imported node lands on the right
		// parameter shape the moment that shape is registered — and until then
		// the registry resolves down to the highest version it does have.
		converted.TypeVersion = entry.kilasVersion
		if sourceVersion := sourceTypeVersion(node.TypeVersion); !sourceVersion.IsZero() {
			converted.TypeVersion = sourceVersion
		}
		if entry.importVersionFor != nil {
			if version := entry.importVersionFor(node); !version.IsZero() {
				converted.TypeVersion = version
			}
		}
		if restricted, known := catalog.(workflow.RestrictedCatalog); known && restricted.Restricted(converted.Type) {
			// The compiler refuses it too; said here, the reader of the report
			// learns why before running anything.
			unsupported = append(unsupported, ImportIssue{
				Severity: SeverityBlocking, NodeName: name, NodeID: id, Field: "type",
				Type: node.Type, TypeVersion: sourceTypeVersion(node.TypeVersion),
				Reason: "this workspace may not use this node, so the workflow cannot run here with it. Whoever runs this server decides which nodes a workspace has",
			})
		} else if issue, mismatched := versionIssue(catalog, entry, name, id, node, converted); mismatched {
			unsupported = append(unsupported, issue)
		}
		// A covered MCP listing is imported switched off, so it runs nothing and
		// asks for no credential.
		executor, coveredListing := coveredMCPListings[node.Name]
		if node.Type != communityMCPClientToolType {
			coveredListing = false
		}
		inUse, unused := splitCredentialsInUse(entry, withoutCredentials(node, entry.releasedCredentials))
		if notice, left := unusedCredentialsIssue(name, id, node, unused); left && !coveredListing {
			unsupported = append(unsupported, notice)
		}
		if issue, referenced := credentialIssue(name, id, converted.Type, inUse); referenced && !coveredListing {
			// Blocking, including for GOWA. An unbound credential on a node that
			// had one in n8n is a node that will call somebody's service
			// unauthenticated or not at all, and downgrading it to lossy let a
			// GOWA automation activate against a host it was never pointed at.
			unsupported = append(unsupported, issue)
			// The reference itself is never carried. An n8n credential id
			// names a row in somebody else's database; storing it would leave
			// a node that looks configured and fails at run time.
			converted.Credentials = nil
		}
		translate := entry.toKilas
		if coveredListing {
			translate = func(node Node) (map[string]any, []Unsupported) { return coveredCommunityMCPListing(node, executor) }
		}
		if translate != nil {
			parameters, issues := translate(node)
			converted.Parameters = parameters
			for _, issue := range issues {
				issue.NodeName = name
				issue.NodeID = id
				unsupported = append(unsupported, issue)
			}
		}
		// A resource or operation the target node does not have, once the
		// translator has put both in the target's own names. The placeholder
		// keeps the whole source node, so what was reported about carrying it
		// is taken back.
		if field, reason := unknownOperation(catalog, entry, node, converted); reason != "" {
			unsupported = unsupported[:reported]
			converted.Credentials, converted.Settings = nil, nil
			issue := placeholderFor(&converted, name, id, node, arityByName, reason+". "+placeholderSentence, reason+".", refusedReplacement(entry, node))
			issue.Field = field
			unsupported = append(unsupported, issue)
			nodes = append(nodes, converted)
			continue
		}
		// After the translator, never before: a translator returns the whole
		// parameter map and would overwrite anything written ahead of it.
		if issue, invented := webhookPathIssue(catalog, name, id, node, &converted); invented {
			unsupported = append(unsupported, issue)
		}
		if issue, withheld := withheldIssue(catalog, converted); withheld {
			issue.NodeName, issue.NodeID, issue.Type, issue.TypeVersion = name, id, node.Type, sourceTypeVersion(node.TypeVersion)
			unsupported = append(unsupported, issue)
		}
		if !coveredListing {
			// Last, so it sees the node as it will be saved and everything
			// already said about it.
			settleExpressions(node, &converted)
			for _, issue := range lostExpressionIssues(definitionFor(catalog, entry, converted), node, converted, unsupported[reported:]) {
				issue.NodeName, issue.NodeID = name, id
				unsupported = append(unsupported, issue)
			}
			if !node.Disabled {
				for _, issue := range unreadableExpressionIssues(converted, unsupported[reported:]) {
					issue.NodeName, issue.NodeID = name, id
					unsupported = append(unsupported, issue)
				}
			}
		}
		// Carried as itself. A disabled node is one the author switched off, and
		// the runtime skips it — passing its input through and never starting a
		// disabled trigger — so importing it as active would start side effects
		// nobody asked for. Nothing is reported: the flag crossed intact.
		converted.Disabled = node.Disabled || coveredListing
		nodes = append(nodes, converted)
	}

	// The auto-fixing parser splice: n8n's wrapper takes the parser it
	// repairs and a model to repair with, and this server's parser carries
	// that repair loop in its own retries. A wrapper with an inner parser is
	// therefore merged into it — the inner node reaches the chain, the
	// wrapper's own model is not connected (and is left out when it fed
	// nothing else), and the wrapper itself has nothing left to be — while a
	// wrapper standing alone stays, and its own validator names the schema it
	// never had.
	parserWrappers := parserWrapperInner(source, listedSources(payload), nameByN8NType(source, n8nOutputParserAutofixing))
	nodes, spliceAdjustments := mergeParserWrappers(nodes, idByName, parserWrappers)
	unsupported = append(unsupported, spliceAdjustments...)
	nodes, unsupported, droppedModels := dropRepairOnlyModels(source, nodes, unsupported, idByName, parserWrappers)

	typeByID := make(map[string]string, len(nodes))
	versionByID := make(map[string]workflow.TypeVersion, len(nodes))
	parametersByID := make(map[string]map[string]any, len(nodes))
	settingsByID := make(map[string]map[string]any, len(nodes))
	for _, converted := range nodes {
		typeByID[converted.ID] = converted.Type
		versionByID[converted.ID] = converted.TypeVersion
		parametersByID[converted.ID] = converted.Parameters
		settingsByID[converted.ID] = converted.Settings
	}
	connections, connectionIssues := importConnections(source.Connections, listedSources(payload), idByName, typeByID, versionByID, parametersByID, settingsByID, catalog, parserWrappers, droppedModels)
	unsupported = append(unsupported, connectionIssues...)
	// An OpenAI node older than its tool bound looped with none; it needs
	// the connections to know whether it calls tools at all.
	unsupported = append(unsupported, boundUnversionedToolLoops(nodes, connections, sourceByID)...)
	unsupported = append(unsupported, respondToChatOutputIssues(nodes, connections, sourceByID)...)
	// A hasOutputParser flag whose parser survived as its own node with an
	// ai_outputParser edge is answered by that edge: the converter reports
	// the flag because it sees one node, but the workflow as a whole kept
	// its parser. Leaving the blocking diagnostic in place would claim a
	// wired-up agent returns unparsed text.
	unsupported = dropResolvedParserFlags(unsupported, connections)
	unsupported = settleUnconnectedParserFlags(unsupported, source.Connections)
	unsupported = append(unsupported, settingIssues...)
	tags, tagIssues := importTags(source.Tags)
	unsupported = append(unsupported, tagIssues...)
	names := make(map[string]bool, len(nodes))
	for _, converted := range nodes {
		names[converted.Name] = true
	}
	pinData, pinIssues := importPinData(source.PinData, names, droppedModels)
	unsupported = append(unsupported, pinIssues...)
	unsupported = append(unsupported, documentIssues(source)...)
	if catalog != nil && switchOff {
		// Before the graph checks below, which then measure the workflow
		// with its stranded nodes already switched off.
		nodes, unsupported = switchOffStranded(nodes, connections, source.Connections, catalog, unsupported)
	}
	for index, place := range moveToMiddle(nodes, connections, catalog, false) {
		nodes[index].Position = place
	}

	document := workflow.Document{
		SchemaVersion: workflow.CurrentSchemaVersion,
		Name:          name,
		Nodes:         nodes,
		Connections:   connections,
		Settings:      settings,
		Tags:          tags,
		PinData:       pinData,
	}
	if catalog != nil {
		unsupported = append(unsupported, cycleIssues(document, catalog, sourceByID)...)
		unsupported = append(unsupported, topologyIssues(document, catalog, sourceByID)...)
	}

	return ImportResult{
		Document:    document,
		Unsupported: withDefaultSeverity(withSourceIdentity(unsupported, sourceByID, idByName)),
	}, nil
}

// withSourceIdentity stamps the n8n type and typeVersion of the node an issue
// is about on every issue that names one and does not already say what it is.
//
// The per-node translators, the connection pass and the graph checks raise
// their issues knowing only the node's name or id. Without the type the report
// had nothing to show but a version of zero ("CheckCommand · v0"), and a
// reader could not tell which n8n node, at which version, the issue was about
// (FEAT-s99vdp). Stamping it here, once, keeps the thirty-odd raising sites
// from each having to carry the source node along.
//
// The node is found by id first and then by name, because a connection issue
// often names its node without an id. An issue about no node (a workflow
// setting, a tag, a connection from a name that is no node) stays without a
// type and without a version, so the report shows neither. A version is only
// filled under the type it belongs to: an issue that already names a type
// other than its node's keeps whatever version it had.
func withSourceIdentity(issues []ImportIssue, sourceByID map[string]Node, idByName map[string]string) []ImportIssue {
	for index := range issues {
		issue := &issues[index]
		node, found := sourceByID[issue.NodeID]
		if !found && issue.NodeName != "" {
			if id, named := idByName[issue.NodeName]; named {
				node, found = sourceByID[id]
			}
		}
		if !found || strings.TrimSpace(node.Type) == "" {
			continue
		}
		if issue.Type == "" {
			issue.Type = node.Type
		}
		if issue.Type == node.Type && issue.TypeVersion.IsZero() {
			issue.TypeVersion = sourceTypeVersion(node.TypeVersion)
		}
	}
	return issues
}

// cycleIssues names each cycle run and activate will refuse.
//
// n8n runs a workflow whose nodes loop back on one another — a poll that
// waits and asks again, a branch that returns to the If that decided it — and
// KilasFlow refuses a loop that neither closes onto a Loop Over Items node,
// passes through a Wait, nor goes back through a branch that can leave it. A
// poll that waits, and a retry that ends when an If sends its answer on, run
// as they did in n8n.
// Without this the import said nothing blocking and the first run failed with
// workflow.invalid_topology, while the migration guide promises that no
// blocking entries means the workflow activates (BUG-gk7mf5).
//
// The import stays a translation and the compiler stays the one authority:
// the rule is the compiler's own, asked through workflow.IllegalCycles on the
// document the import saves, so the report cannot name a loop the run would
// accept or miss one it would refuse. It needs the catalogue, because only
// the registry says which node is a loop entry.
func cycleIssues(document workflow.Document, catalog workflow.Catalog, sourceByID map[string]Node) []ImportIssue {
	cycles := workflow.IllegalCycles(document, catalog)
	if len(cycles) == 0 {
		return nil
	}
	nameByID := make(map[string]string, len(document.Nodes))
	for _, node := range document.Nodes {
		nameByID[node.ID] = node.Name
	}
	issues := make([]ImportIssue, 0, len(cycles))
	for _, cycle := range cycles {
		// The first node is named again at the end, so the loop reads closed.
		named := make([]string, 0, len(cycle)+1)
		for _, nodeID := range cycle {
			named = append(named, strconv.Quote(nameByID[nodeID]))
		}
		named = append(named, named[0])
		start := sourceByID[cycle[0]]
		issues = append(issues, ImportIssue{
			Severity: SeverityBlocking,
			NodeName: nameByID[cycle[0]], NodeID: cycle[0], Field: "connections",
			Type: start.Type, TypeVersion: sourceTypeVersion(start.TypeVersion),
			Reason: fmt.Sprintf("these nodes connect in a loop: %s. KilasFlow runs a loop only when it closes back "+
				"onto a Loop Over Items (Split In Batches) node, passes through a Wait, or goes through a branch "+
				"such as an If whose other output leaves the loop, with no Merge on it, so run and activate refuse "+
				"this workflow until the loop is removed, rebuilt around Loop Over Items, or given a Wait or a way "+
				"out.", strings.Join(named, " → ")),
		})
	}
	return issues
}

// topologyIssues names every other refusal of the graph's shape that run and
// activate will make: a node no trigger reaches, no trigger at all, a missing
// required input or sub-node, a second chat trigger, a tool name two nodes
// share.
//
// Like cycleIssues it asks the compiler rather than restating its rules, so
// the report and the run cannot disagree: workflow.ShapeRefusals compiles the
// document the import saves, and each refusal of its graph's wiring becomes a
// blocking entry (BUG-t9e3k5). A cycle is left to cycleIssues, which names
// the loop's path. The compiler names nodes by id, which an n8n workflow
// never shows its author, so each one is renamed in the reason.
//
// An import never carries credentials — they belong to the instance it came
// from — and the compiler checks the graph's shape only once every node's
// configuration passes. Compiled as saved, nearly every real import would
// stop at its missing credentials and say nothing about its shape, so the
// check compiles a copy whose required credentials are attached as stand-ins.
func topologyIssues(document workflow.Document, catalog workflow.Catalog, sourceByID map[string]Node) []ImportIssue {
	refusals := workflow.ShapeRefusals(withStandInCredentials(document, catalog), catalog)
	if len(refusals) == 0 {
		return nil
	}
	nameByID := make(map[string]string, len(document.Nodes))
	for _, node := range document.Nodes {
		nameByID[node.ID] = node.Name
	}
	named := func(message string) string {
		for id, name := range nameByID {
			message = strings.ReplaceAll(message, strconv.Quote(id), strconv.Quote(name))
		}
		return message
	}
	var issues []ImportIssue
	seen := map[string]bool{}
	for _, refusal := range refusals {
		reason := named(refusal.Message)
		key := refusal.NodeID + "\x00" + reason
		if seen[key] {
			continue
		}
		seen[key] = true
		issue := ImportIssue{
			Severity: SeverityBlocking, Field: "topology",
			Reason: reason + ". Run and activate refuse this workflow until it is fixed.",
		}
		if refusal.NodeID != "" {
			// The node's n8n type and version are stamped afterwards by
			// withSourceIdentity, like every other issue that names a node.
			issue.NodeName, issue.NodeID = nameByID[refusal.NodeID], refusal.NodeID
		}
		issues = append(issues, issue)
	}
	return issues
}

// withStandInCredentials is a copy of the document in which every credential a
// node requires and lacks is attached under a stand-in id, the way the person
// importing it will attach their own. Nothing saved is touched.
func withStandInCredentials(document workflow.Document, catalog workflow.Catalog) workflow.Document {
	nodes := make([]workflow.Node, len(document.Nodes))
	for index, node := range document.Nodes {
		definition, found := catalog.Lookup(node.Type, node.TypeVersion)
		if found && len(definition.RequiredCredentials) > 0 {
			attached := make(map[string]string, len(node.Credentials)+len(definition.RequiredCredentials))
			maps.Copy(attached, node.Credentials)
			for _, credentialType := range definition.RequiredCredentials {
				if strings.TrimSpace(attached[credentialType]) == "" {
					attached[credentialType] = "import-stand-in"
				}
			}
			node.Credentials = attached
		}
		nodes[index] = node
	}
	document.Nodes = nodes
	return document
}

// withDefaultSeverity fills in the severity of issues raised by the per-node
// parameter converters.
//
// Those describe a parameter that could not be carried faithfully while the
// node itself still imported, which is exactly `lossy`. Defaulting here rather
// than restating it at each of the thirty-odd converter sites keeps the meaning
// in one place; the two severities that are *not* lossy — a node type with no
// equivalent is blocking, a field nothing reads is dropped — are set explicitly
// where they are raised.
func withDefaultSeverity(issues []ImportIssue) []ImportIssue {
	for index := range issues {
		if issues[index].Severity == "" {
			issues[index].Severity = SeverityLossy
		}
	}
	return issues
}

func withDefaultExportSeverity(issues []ExportIssue) []ExportIssue {
	for index := range issues {
		if issues[index].Severity == "" {
			issues[index].Severity = SeverityLossy
		}
	}
	return issues
}

// documentIssues reports the workflow-level elements KilasFlow does not carry.
//
// FEAT-chxkvq shipped on the principle that an unsupported element is named
// rather than silently applied. The node-level mapping honoured it; these did
// not — `settings` and `meta` were read into the struct and then discarded
// without a word, and `staticData` was not even a field. `pinData` left this
// list when the document grew a pinData of its own: it is carried by
// importPinData, and a manual run feeds a pinned node's items as its output
// instead of executing the node.
// importSettings carries the workflow settings this product understands: the
// timezone, the workflow's own run budget, the error workflow, and the four
// settings that decide which runs are kept.
//
// The timezone matters because a scheduled workflow whose zone was dropped runs
// at the wrong hour every day, and nothing anywhere says why; it was reported
// as uncarried until the Schedule Trigger learned to read it, and the
// diagnostic outlived the gap it described.
func importSettings(source map[string]any) (map[string]any, []ImportIssue) {
	settings := map[string]any{}
	issues := make([]ImportIssue, 0)
	// The order n8n runs a workflow's branches in. This server always runs the
	// v1 order, which is also what an export declares, so v1 describes this
	// server exactly and needs no issue. Anything else asks for an order that
	// will not be honoured and is named rather than ignored. An absent key stays
	// silent: it is what n8n reads as its legacy order, but the file did not ask
	// for anything, and every KilasFlow export states the key.
	if order, present := source["executionOrder"]; present && order != "v1" {
		// Quoted and cut: the value is the file's, and a hostile one must not
		// make the message enormous.
		encoded, _ := json.Marshal(order)
		issues = append(issues, ImportIssue{
			Severity: SeverityLossy, Field: "settings.executionOrder",
			Reason: fmt.Sprintf("this workflow asked for the execution order %s; KilasFlow always runs the v1 order, "+
				"so the order its branches run in may differ", preview(encoded)),
		})
	}
	zone, _ := source["timezone"].(string)
	zone = strings.TrimSpace(zone)
	if zone == "" || strings.EqualFold(zone, "DEFAULT") {
		// n8n writes the sentinel "DEFAULT" for "use the instance's zone", and
		// the instance's zone is what applies here too. Carried verbatim it was
		// a literal this server's document validation refuses — so a workflow
		// that relied on n8n's default zone could not even be activated.
	} else if _, err := time.LoadLocation(zone); err != nil {
		// Named rather than carried. A zone this server cannot resolve would
		// fall back to UTC at run time with nothing reporting it, which is the
		// same silent wrong hour by a different route.
		return settings, append(issues, ImportIssue{
			Severity: SeverityLossy, Field: "settings.timezone",
			Reason: fmt.Sprintf("the workflow's timezone %q is not a zone this server knows, so it was not "+
				"carried and schedules will run in UTC", zone),
		})
	} else {
		settings["timezone"] = zone
	}

	// The workflow's own run budget. n8n's -1 means "no timeout", which is not
	// a duration this server can honour — the absence of the key is what means
	// the instance default applies, so -1 is left uncarried and named.
	if timeout, ok := numberParameter(source, "executionTimeout"); ok {
		if timeout > 0 {
			settings["executionTimeout"] = timeout
		} else if timeout < 0 {
			issues = append(issues, ImportIssue{
				Severity: SeverityLossy, Field: "settings.executionTimeout",
				Reason: "this workflow disabled n8n's execution timeout, and this server always applies " +
					"one; the instance's limit applies instead",
			})
		}
	}

	// The workflow to run when this one fails. The engine reads the same
	// setting and starts that workflow from its Error Trigger, so the value is
	// carried as the ID n8n held. What the import cannot know is whether that
	// workflow came into this workspace too — n8n's IDs do not survive the trip
	// unless the whole export was imported — so the caveat is named rather than
	// discovered later as a failure that quietly alerts nobody.
	if target, _ := source["errorWorkflow"].(string); strings.TrimSpace(target) != "" {
		settings["errorWorkflow"] = strings.TrimSpace(target)
		issues = append(issues, ImportIssue{
			Severity: SeverityLossy, Field: "settings.errorWorkflow",
			Reason: "n8n's error workflow is carried as the workflow ID it named; unless that workflow " +
				"was imported into this workspace as well, the reference resolves to nothing",
		})
	}

	// Which runs are kept (FEAT-5xp08w): the engine honours all four, so each
	// is carried in the form n8n writes it. "DEFAULT" — what n8n's dialog
	// writes for a field left alone — and an absent key both mean the instance
	// default, and are left out so the document says nothing it did not mean.
	// A value n8n would not have written is named and dropped rather than
	// carried, because the compiler refuses it and the workflow could not then
	// be activated.
	for _, key := range workflow.ExecutionSavingKeys {
		value, present := source[key]
		if !present {
			continue
		}
		canonical, set, valid := workflow.CanonicalSaveSetting(key, value)
		switch {
		case !valid:
			encoded, _ := json.Marshal(value)
			issues = append(issues, ImportIssue{
				Severity: SeverityLossy, Field: "settings." + key,
				Reason: fmt.Sprintf("the value %s is not one n8n writes for %s, so it was not carried and "+
					"the instance default applies (every run is kept)", preview(encoded), key),
			})
		case set:
			settings[key] = canonical
		}
	}
	return settings, issues
}

// hasUncarriedSettings reports settings beyond the ones importSettings keeps.
func hasUncarriedSettings(source map[string]any) bool {
	for key := range source {
		switch key {
		case "timezone", "executionTimeout", "errorWorkflow", "executionOrder",
			workflow.SaveDataSuccessSetting, workflow.SaveDataErrorSetting,
			workflow.SaveManualSetting, workflow.SaveProgressSetting:
		default:
			return true
		}
	}
	return false
}

func documentIssues(source Document) []ImportIssue {
	var issues []ImportIssue
	for _, element := range []struct {
		field   string
		present bool
		reason  string
	}{
		{"settings", hasUncarriedSettings(source.Settings),
			"n8n workflow settings beyond the timezone, the execution timeout, the error workflow, the execution order " +
				"and the four execution-saving settings — the caller policy and the rest — have no KilasFlow equivalent " +
				"yet and were not carried"},
		{"meta", len(source.Meta) > 0,
			"n8n instance metadata describes where the workflow came from and has no meaning here; it was not carried"},
		{"staticData", len(source.StaticData) > 0,
			"n8n's per-workflow static data is scratch space its nodes persist between runs; it was not carried, so the imported workflow's Code nodes start from empty static data"},
	} {
		if !element.present {
			continue
		}
		issues = append(issues, ImportIssue{
			Severity: SeverityDropped, Field: element.field, Reason: element.reason,
		})
	}
	return issues
}

// importPinData carries n8n's pinData into the document's, by node name.
//
// An entry is carried when it reads as a list of items n8n would recognize —
// objects with a `json` payload — and names a node the import kept. Anything
// else is dropped and named rather than parked: data nothing reads is the
// silent-drop problem the dropped-element report exists to prevent. Only each
// item's `json` payload is carried; n8n also pins binary attachments, which
// have no shape in a document (a BinaryRef is a runtime store key, not data).
//
// A node in leftOut was left out on purpose and its own note already says its
// pin went with it, so its pin is dropped without a second entry.
func importPinData(source map[string]any, known, leftOut map[string]bool) (map[string][]workflow.Item, []ImportIssue) {
	if len(source) == 0 {
		return nil, nil
	}
	var issues []ImportIssue
	pinned := make(map[string][]workflow.Item, len(source))
	for name, value := range source {
		if !known[name] && leftOut[name] {
			continue
		}
		if !known[name] {
			issues = append(issues, ImportIssue{
				Severity: SeverityDropped, Field: "pinData", NodeName: name,
				Reason: fmt.Sprintf("the workflow pins data for %q, which is not a node in this workflow; the pin was not carried", name),
			})
			continue
		}
		if value == nil {
			// The dashboard and the command line take the pins out of a file that is
			// larger than a request may be, and leave the names.
			issues = append(issues, ImportIssue{
				Severity: SeverityDropped, Field: "pinData", NodeName: name,
				Reason: fmt.Sprintf("the data pinned to node %q made the file larger than an import takes, so it was left out; "+
					"the node runs for real until you pin its output again", name),
			})
			continue
		}
		items, files, err := pinnedItems(value)
		if err != nil {
			issues = append(issues, ImportIssue{
				Severity: SeverityDropped, Field: "pinData", NodeName: name,
				Reason: fmt.Sprintf("the data pinned to node %q could not be read as a list of items and was not carried", name),
			})
			continue
		}
		pinned[name] = items
		if files {
			issues = append(issues, ImportIssue{
				Severity: SeverityDropped, Field: "pinData", NodeName: name,
				Reason: "the pinned items had files, which were not carried: a step that reads one fails until this node runs or its pin is set again",
			})
		}
	}
	if len(pinned) == 0 {
		// Nothing was carried, so the document gets no pinData at all — an
		// empty map would claim the field belongs in the saved JSON.
		return nil, issues
	}
	return pinned, issues
}

// pinnedItems reads one node's pinned data: a list of `{json: …}` items, or of
// objects that are the items themselves, which n8n's editor takes too. files says
// whether any had a file.
func pinnedItems(value any) (items []workflow.Item, files bool, err error) {
	list, ok := value.([]any)
	if !ok {
		return nil, false, fmt.Errorf("not a list")
	}
	items = make([]workflow.Item, 0, len(list))
	for _, entry := range list {
		object, ok := entry.(map[string]any)
		if !ok {
			return nil, false, fmt.Errorf("not a list of items")
		}
		attached, _ := object["binary"].(map[string]any)
		payload, wrapped := object["json"].(map[string]any)
		if !wrapped && attached == nil {
			payload = object
		}
		items = append(items, workflow.Item{JSON: payload})
		files = files || len(attached) > 0
	}
	return items, files, nil
}

// importConnections converts n8n's name-keyed connection map into canonical
// edges.
//
// n8n keys connections by the *source* node's name, and for a typed AI channel
// the source is the sub-node and the target is the node it configures — a chat
// model emits ai_languageModel, an agent receives it. KilasFlow declares the
// same shape, so the loop is already directionally correct for every kind; what
// it needed was the kind itself and ports that exist on both endpoints.
//
// The edges come out source by source in the order the workflow listed its
// sources (listed, read from the JSON because the map forgets it). n8n walks
// the connections into one input in that order to find which output of a node
// `$('X')` reads, and the engine walks the document's order the same way.
func importConnections(source Connections, listed []string, idByName, typeByID map[string]string, versionByID map[string]workflow.TypeVersion, parametersByID, settingsByID map[string]map[string]any, catalog workflow.Catalog, parserWrappers map[string]string, droppedModels map[string]bool) ([]workflow.Connection, []Unsupported) {
	connections := make([]workflow.Connection, 0)
	issues := make([]Unsupported, 0)
	spliced := map[string]bool{}

	sourceNames := make([]string, 0, len(source))
	seen := make(map[string]bool, len(source))
	for _, name := range listed {
		if _, present := source[name]; present && !seen[name] {
			seen[name] = true
			sourceNames = append(sourceNames, name)
		}
	}
	// Only a payload the order could not be read from leaves any behind; they
	// follow by name, which is at least the same order on every import.
	unlisted := make([]string, 0)
	for name := range source {
		if !seen[name] {
			unlisted = append(unlisted, name)
		}
	}
	sort.Strings(unlisted)
	sourceNames = append(sourceNames, unlisted...)
	// The loader serving a store is found in name order, as its doc says.
	byName := append([]string(nil), sourceNames...)
	sort.Strings(byName)
	loaderByStore := documentLoadersByStore(source, byName)

	listedBefore := map[workflow.Connection]bool{}
	for _, sourceName := range sourceNames {
		sourceID, known := idByName[sourceName]
		if !known {
			issues = append(issues, Unsupported{
				NodeName: sourceName,
				Reason:   fmt.Sprintf("a connection starts at %q, which is not a node in this workflow; it was dropped", sourceName),
			})
			continue
		}
		kinds := source[sourceName]
		kindNames := make([]string, 0, len(kinds))
		for kind := range kinds {
			kindNames = append(kindNames, kind)
		}
		sort.Strings(kindNames)

		for _, kindName := range kindNames {
			// n8n's connection-kind strings are exactly KilasFlow's
			// ConnectionKind values, so this is an identity check against a
			// closed set rather than a translation. The casing matters:
			// ai_languageModel is camel-cased after the underscore, and nothing
			// in this adapter may normalise a kind or type string.
			kind := workflow.ConnectionKind(kindName)
			if !workflow.KnownConnectionKind(kind) {
				for _, targets := range kinds[kindName] {
					for _, target := range targets {
						issues = append(issues, Unsupported{
							NodeName: sourceName,
							Reason: fmt.Sprintf("the connection from %q to %q on channel %q has no equivalent in KilasFlow and was dropped",
								sourceName, target.Node, kindName),
						})
					}
				}
				continue
			}

			for outputIndex, targets := range kinds[kindName] {
				for _, target := range targets {
					// An auto-fixing parser wrapper receives the parser it
					// wraps and a model to repair with; both edges are
					// superseded by the splice that merged the wrapper into
					// the parser, and neither would resolve onto the merged
					// node's ports anyway.
					if kind == workflow.ConnectionOutputParser && parserWrappers[target.Node] != "" {
						continue
					}
					if kind == workflow.ConnectionLanguageModel && parserWrappers[target.Node] != "" {
						// A model left out by dropRepairOnlyModels already
						// has its one note; a second on the wrapper would
						// tell the same story twice.
						if droppedModels[sourceName] {
							continue
						}
						issues = append(issues, Unsupported{
							Severity: SeverityLossy,
							NodeName: target.Node, NodeID: idByName[target.Node],
							Field: "connections",
							Reason: fmt.Sprintf("the model %q powered this Auto-fixing Output Parser's repair loop. This "+
								"server's parser repairs with the schema's own validation errors through the chain's model, "+
								"so the separate repair model is not connected", sourceName),
						})
						continue
					}
					targetID, found := idByName[target.Node]
					if !found {
						issues = append(issues, Unsupported{
							NodeName: sourceName,
							Reason:   fmt.Sprintf("a connection points at %q, which is not a node in this workflow; it was dropped", target.Node),
						})
						continue
					}

					// The wrapper's own outgoing parser edge leaves from the
					// parser it wrapped, which is the node carrying the
					// schema the chain is held to.
					edgeSourceName, edgeSourceID, edgeOutputIndex := sourceName, sourceID, outputIndex
					if kind == workflow.ConnectionOutputParser && parserWrappers[sourceName] != "" {
						if !spliced[sourceName] {
							spliced[sourceName] = true
							issues = append(issues, Unsupported{
								Severity: SeverityLossy,
								NodeName: sourceName, NodeID: idByName[sourceName],
								Field: "connections",
								Reason: fmt.Sprintf("the Auto-fixing Output Parser %q was merged into the parser it wrapped (%q): "+
									"this server's parser carries its own repair loop, so the wrapper's retries run inside it",
									sourceName, parserWrappers[sourceName]),
							})
						}
						edgeSourceName = parserWrappers[sourceName]
						edgeSourceID = idByName[edgeSourceName]
						edgeOutputIndex = 0
					}

					sourcePort, sourceOK := resolvePort(catalog, typeByID[edgeSourceID], versionByID[edgeSourceID], parametersByID[edgeSourceID], kind, edgeOutputIndex, portOutput)
					if !sourceOK {
						// A node that continues on a separate error branch has
						// one more output than its type declares, and n8n writes
						// it in the slot just past them. The compiler adds that
						// port to the definition for exactly this reason, so the
						// edge resolves to it rather than being held back.
						if mode, _ := settingsByID[edgeSourceID]["onError"].(string); mode == "continueErrorOutput" &&
							kind == workflow.ConnectionMain &&
							edgeOutputIndex == mainOutputCount(catalog, typeByID[edgeSourceID], versionByID[edgeSourceID], parametersByID[edgeSourceID]) {
							sourcePort, sourceOK = errorPortName, true
						}
					}
					targetPort, targetOK := resolvePort(catalog, typeByID[targetID], versionByID[targetID], parametersByID[targetID], kind, target.Index, portInput)
					if sourceOK && !targetOK && kind == workflow.ConnectionMain {
						// An insert-mode vector store takes its items on main
						// in n8n; in KilasFlow they reach it through its data
						// loader, so the edge lands on the loader instead.
						if loaderName := loaderByStore[target.Node]; loaderName != "" {
							if loaderID, port, rerouted := documentLoaderInput(catalog, loaderName, targetID, idByName, typeByID, versionByID, parametersByID); rerouted {
								targetID, targetPort, targetOK = loaderID, port, true
								issues = append(issues, Unsupported{
									Severity: SeverityLossy,
									NodeName: target.Node,
									NodeID:   idByName[target.Node],
									Reason: fmt.Sprintf("the items %q sends to %q arrive on its data loader %q instead: in KilasFlow an insert-mode vector store receives documents from its loader rather than items on main",
										sourceName, target.Node, loaderName),
								})
							}
						}
					}
					if sourceOK && !targetOK && kind == workflow.ConnectionMemory && typeByID[targetID] == RespondToChatNodeType &&
						respondToChatMemoryOff(parametersByID[targetID]) {
						// Respond to Chat has a Memory input only while it adds
						// its message to memory, in n8n as here. Any other
						// value is reported on the node and the edge is held
						// back below, or kept on the input an expression gives.
						issues = append(issues, Unsupported{
							Severity: SeverityDropped,
							NodeName: target.Node, NodeID: targetID, Field: "connections",
							Reason: fmt.Sprintf("the memory %q connected to this Respond to Chat node was not carried: the node reads a memory "+
								"only when its option to add the message to memory is on, which it is not here, "+
								"so n8n did not read it either", sourceName),
						})
						continue
					}
					if sourceOK && !targetOK && kind == workflow.ConnectionMemory && typeByID[targetID] == ChatTriggerNodeType {
						// The trigger has a Memory input only while it shows a
						// public chat's earlier messages from memory, in n8n
						// as here, so this edge did nothing there either.
						issues = append(issues, Unsupported{
							Severity: SeverityDropped,
							NodeName: target.Node, NodeID: targetID, Field: "connections",
							Reason: fmt.Sprintf("the memory %q connected to this chat trigger was not carried: the trigger reads a memory "+
								"only when the chat is public and shows earlier messages from memory, which this chat does not, "+
								"so n8n did not read it either", sourceName),
						})
						continue
					}
					if sourceOK && !targetOK && kind == workflow.ConnectionLanguageModel && target.Index > 0 &&
						takesFallbackModel(typeByID[targetID]) {
						// n8n keeps the wire when the fallback model is
						// switched off again, and does not use it either.
						issues = append(issues, Unsupported{
							Severity: SeverityDropped,
							NodeName: target.Node, NodeID: targetID, Field: "connections",
							Reason: fmt.Sprintf("the model %q was connected as a fallback, but the fallback model is switched off on this node, "+
								"so n8n did not use it either; the connection was not carried", sourceName),
						})
						continue
					}
					if !sourceOK || !targetOK {
						// Held back rather than dropped silently: recording an
						// edge onto a port that does not exist would fail
						// compilation with an unknown-port error, which reads
						// as a broken graph rather than as a missing node type.
						// The source named as lacking the port is the node it
						// was looked up on, which for a spliced parser wrapper
						// is the parser it wrapped, not the wrapper.
						missing := edgeSourceName
						if !targetOK {
							missing = target.Node
						}
						issues = append(issues, Unsupported{
							NodeName: sourceName,
							Reason: fmt.Sprintf("the %q connection from %q to %q was held back because %q declares no %s port for it",
								kindName, sourceName, target.Node, missing, kindName),
						})
						continue
					}

					built := workflow.Connection{
						Kind:   kind,
						Source: workflow.Endpoint{NodeID: edgeSourceID, Port: sourcePort},
						Target: workflow.Endpoint{NodeID: targetID, Port: targetPort},
					}
					if listedBefore[built] {
						// Kept twice, it would keep the workflow from running.
						issues = append(issues, Unsupported{
							Severity: SeverityLossy, NodeName: target.Node, NodeID: targetID, Field: "connections",
							Reason: fmt.Sprintf("this step is connected to %q twice by the same line; n8n runs it once for each, and here one is kept, so it runs once", sourceName),
						})
						continue
					}
					listedBefore[built] = true
					connections = append(connections, built)
				}
			}
		}
	}
	for index := range connections {
		connections[index].ID = fmt.Sprintf("n8n-c%d", index+1)
	}
	return connections, issues
}

// documentLoadersByStore maps each node that receives an ai_document edge to
// the node that sends it, by n8n name.
//
// n8n wires an ingest path with the items on the vector store's own main input
// and the Default Data Loader hanging off the store as a sub-node; KilasFlow's
// loader is where the items go in. Knowing which loader serves which store is
// what lets importConnections move the main edge there instead of holding it
// back. n8n allows one document sub-node per store, so the first, in name
// order, is the one.
func documentLoadersByStore(source Connections, sourceNames []string) map[string]string {
	loaders := map[string]string{}
	for _, sourceName := range sourceNames {
		for _, targets := range source[sourceName][string(workflow.ConnectionDocument)] {
			for _, target := range targets {
				if _, taken := loaders[target.Node]; !taken {
					loaders[target.Node] = sourceName
				}
			}
		}
	}
	return loaders
}

// documentLoaderInput resolves the main input of the loader serving storeID,
// but only when the store really takes documents on a typed port. A store
// that declares no document input has no loader to stand in for it, and
// moving the edge would wire the items somewhere the store never reads.
func documentLoaderInput(catalog workflow.Catalog, loaderName, storeID string, idByName, typeByID map[string]string, versionByID map[string]workflow.TypeVersion, parametersByID map[string]map[string]any) (string, string, bool) {
	if _, takesDocuments := resolvePort(catalog, typeByID[storeID], versionByID[storeID], parametersByID[storeID], workflow.ConnectionDocument, 0, portInput); !takesDocuments {
		return "", "", false
	}
	loaderID, known := idByName[loaderName]
	if !known {
		return "", "", false
	}
	port, found := resolvePort(catalog, typeByID[loaderID], versionByID[loaderID], parametersByID[loaderID], workflow.ConnectionMain, 0, portInput)
	return loaderID, port, found
}

// listedSources is the source node names of a workflow's connections object
// in the order its JSON lists them, which a Go map does not keep. n8n reads
// the object in that order. It is read on its own pass so the document keeps
// decoding into the plain map; a payload it cannot read gives nil, and the
// sources then follow by name.
func listedSources(payload []byte) []string {
	var document struct {
		Connections json.RawMessage `json:"connections"`
	}
	if err := json.NewDecoder(strings.NewReader(string(payload))).Decode(&document); err != nil {
		return nil
	}
	decoder := json.NewDecoder(strings.NewReader(string(document.Connections)))
	if open, err := decoder.Token(); err != nil || open != json.Delim('{') {
		return nil
	}
	names := make([]string, 0)
	for decoder.More() {
		key, err := decoder.Token()
		if err != nil {
			return names
		}
		name, _ := key.(string)
		names = append(names, name)
		var skipped json.RawMessage
		if err := decoder.Decode(&skipped); err != nil {
			return names
		}
	}
	return names
}

// dropResolvedParserFlags removes a hasOutputParser diagnostic when the
// parser it names survived the import as its own node with an ai_outputParser
// edge onto the flagged node. The per-node converter reports the flag
// because it sees one node; only the whole graph knows the parser made it.
func dropResolvedParserFlags(issues []Unsupported, connections []workflow.Connection) []Unsupported {
	wired := make(map[string]bool, len(connections))
	for _, connection := range connections {
		if connection.Kind == workflow.ConnectionOutputParser {
			wired[connection.Target.NodeID] = true
		}
	}
	if len(wired) == 0 {
		return issues
	}
	kept := issues[:0]
	for _, issue := range issues {
		if issue.Field == "hasOutputParser" && wired[issue.NodeID] {
			continue
		}
		kept = append(kept, issue)
	}
	return kept
}

// settleUnconnectedParserFlags turns a hasOutputParser diagnostic into a note
// when the n8n workflow connected no output parser to the flagged node at
// all. n8n's output-parser input is optional: with the switch on and nothing
// connected, the agent or chain answers with the model's text unparsed, which
// is exactly what the imported node does. Only a parser that existed and did
// not make it across changes the answer, and that one stays blocking.
func settleUnconnectedParserFlags(issues []Unsupported, source Connections) []Unsupported {
	fed := map[string]bool{}
	for _, kinds := range source {
		for _, targets := range kinds[string(workflow.ConnectionOutputParser)] {
			for _, target := range targets {
				fed[target.Node] = true
			}
		}
	}
	for index, issue := range issues {
		if issue.Field != "hasOutputParser" || issue.Severity != SeverityBlocking || fed[issue.NodeName] {
			continue
		}
		issues[index].Severity = SeverityDropped
		issues[index].Reason = "the node's output-parser switch was on with no parser connected, which n8n runs as plain text; " +
			"the switch was not carried and the node answers the same way here"
	}
	return issues
}

// nameByN8NType collects the n8n names of the source nodes of one type, so a
// whole-graph question — which nodes are wrappers — can be answered before
// the per-node translation has run.
func nameByN8NType(source Document, nodeType string) map[string]bool {
	names := map[string]bool{}
	for _, node := range source.Nodes {
		if node.Type == nodeType && strings.TrimSpace(node.Name) != "" {
			names[node.Name] = true
		}
	}
	return names
}

// parserWrapperInner maps each auto-fixing wrapper's n8n name to the n8n name
// of the parser it wraps, read from the ai_outputParser edges in the order the
// workflow lists its sources. n8n allows one parser per wrapper, so the first
// edge wins and a second would be n8n's own drawing error.
func parserWrapperInner(source Document, listed []string, wrappers map[string]bool) map[string]string {
	inner := map[string]string{}
	if len(wrappers) == 0 {
		return inner
	}
	sourceNames := append([]string(nil), listed...)
	unlisted := make([]string, 0)
	seen := map[string]bool{}
	for name := range source.Connections {
		if !seen[name] {
			unlisted = append(unlisted, name)
		}
	}
	sort.Strings(unlisted)
	sourceNames = append(sourceNames, unlisted...)
	for _, sourceName := range sourceNames {
		if wrappers[sourceName] {
			continue
		}
		for _, targets := range source.Connections[sourceName][string(workflow.ConnectionOutputParser)] {
			for _, target := range targets {
				if wrappers[target.Node] {
					if _, taken := inner[target.Node]; !taken {
						inner[target.Node] = sourceName
					}
				}
			}
		}
	}
	return inner
}

// mergeParserWrappers removes the wrappers that wrapped a parser and turns
// the wrapped parser's repair loop on: the wrapper's whole contribution is
// the fixing, and this server's parser carries that in its own retries. A
// wrapper standing alone is kept — its own validator names the schema it
// never had, which is the honest refusal.
func mergeParserWrappers(nodes []workflow.Node, idByName map[string]string, parserWrappers map[string]string) ([]workflow.Node, []ImportIssue) {
	if len(parserWrappers) == 0 {
		return nodes, nil
	}
	wrappedIDs := map[string]bool{}
	innerIDs := map[string]bool{}
	for wrapper, innerName := range parserWrappers {
		if id, known := idByName[wrapper]; known {
			wrappedIDs[id] = true
		}
		if id, known := idByName[innerName]; known {
			innerIDs[id] = true
		}
	}
	kept := make([]workflow.Node, 0, len(nodes))
	for index, converted := range nodes {
		if wrappedIDs[converted.ID] {
			continue
		}
		if innerIDs[converted.ID] {
			if retries, isNumber := converted.Parameters["maxRetries"].(float64); !isNumber || retries < 1 {
				if converted.Parameters == nil {
					converted.Parameters = map[string]any{}
				}
				converted.Parameters["maxRetries"] = float64(2)
			}
			nodes[index].Parameters = converted.Parameters
		}
		kept = append(kept, converted)
	}
	return kept, nil
}

// dropRepairOnlyModels leaves out a model whose every connection went to an
// auto-fixing wrapper that mergeParserWrappers folded into its parser. The
// wrapper's repair loop now runs through the chain's own model, so such a
// model has nothing left to power: kept, it would stand on the canvas wired
// to nothing, and run and activate refuse a node cut off from the trigger.
// Its own diagnostics (a credential to attach, say) go with it, and one note
// says it was left out (and that its pinned data went too, when it had any).
// A model that also feeds anything else stays.
//
// A model is matched by node, not by connection key: a key that names no
// node is importConnections' to report, and an all-whitespace name was
// renamed on conversion, so only idByName says which node a key means. The
// returned set holds the n8n names (connection keys) of the models left out,
// for the connection and pin passes to stay quiet about them.
func dropRepairOnlyModels(source Document, nodes []workflow.Node, issues []ImportIssue, idByName map[string]string, parserWrappers map[string]string) ([]workflow.Node, []ImportIssue, map[string]bool) {
	if len(parserWrappers) == 0 {
		return nodes, issues, nil
	}
	droppedByID := map[string]string{}
	for sourceName, kinds := range source.Connections {
		if parserWrappers[sourceName] != "" {
			continue
		}
		id, known := idByName[sourceName]
		if !known {
			continue
		}
		feedsWrapper, feedsOther := false, false
		for kind, slots := range kinds {
			for _, targets := range slots {
				for _, target := range targets {
					if kind == string(workflow.ConnectionLanguageModel) && parserWrappers[target.Node] != "" {
						feedsWrapper = true
					} else {
						feedsOther = true
					}
				}
			}
		}
		if feedsWrapper && !feedsOther && !receivesAnything(source.Connections, sourceName) {
			droppedByID[id] = sourceName
		}
	}
	if len(droppedByID) == 0 {
		return nodes, issues, nil
	}
	kept := make([]workflow.Node, 0, len(nodes))
	for _, converted := range nodes {
		if _, dropped := droppedByID[converted.ID]; !dropped {
			kept = append(kept, converted)
		}
	}
	droppedNames := make(map[string]bool, len(droppedByID))
	for _, name := range droppedByID {
		droppedNames[name] = true
	}
	keptIssues := make([]ImportIssue, 0, len(issues))
	for _, issue := range issues {
		if _, dropped := droppedByID[issue.NodeID]; dropped {
			continue
		}
		if issue.NodeID == "" && droppedNames[issue.NodeName] {
			continue
		}
		keptIssues = append(keptIssues, issue)
	}
	ids := make([]string, 0, len(droppedByID))
	for id := range droppedByID {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return droppedByID[ids[i]] < droppedByID[ids[j]] })
	for _, id := range ids {
		name := droppedByID[id]
		reason := "this model only powered an Auto-fixing Output Parser's repair loop, which the parser it wrapped now runs " +
			"through the chain's own model, so it was left out: it would have stood wired to nothing"
		if _, pinned := source.PinData[name]; pinned {
			reason += "; the data pinned to it was not carried either"
		}
		keptIssues = append(keptIssues, ImportIssue{
			Severity: SeverityDropped,
			NodeName: name, NodeID: id,
			Reason: reason,
		})
	}
	return kept, keptIssues, droppedNames
}

// receivesAnything reports whether any connection in the source ends at name.
func receivesAnything(connections Connections, name string) bool {
	for _, kinds := range connections {
		for _, slots := range kinds {
			for _, targets := range slots {
				for _, target := range targets {
					if target.Node == name {
						return true
					}
				}
			}
		}
	}
	return false
}

// portDirection selects which side of a definition resolvePort reads.
type portDirection int

const (
	portOutput portDirection = iota
	portInput
)

// resolvePort finds the canonical port an n8n endpoint refers to.
//
// n8n identifies an endpoint by kind and index. For the item channel the index
// is positional and meaningful — IF's second output is its false branch. For a
// typed AI channel it is not: a node has exactly one port per AI kind, and n8n
// itself always writes index 0, so the first declared port of that kind is the
// answer.
//
// It asks the registry rather than a table. The adapter already has to know
// canonical port names to be correct, and a second hardcoded table is how the
// existing pair of helpers came to need a comment explaining that one is the
// inverse of the other. Going through the catalogue is also what keeps this
// working when generated node packs arrive with ports nobody hardcoded.
func resolvePort(catalog workflow.Catalog, nodeType string, version workflow.TypeVersion, parameters map[string]any, kind workflow.ConnectionKind, index int, direction portDirection) (string, bool) {
	// A source node whose outputs changed meaning between its own versions
	// cannot be resolved from the canonical port list alone: the list
	// describes the *current* node, and the edge was drawn against an older
	// one. This is asked before the catalogue, so it holds with or without
	// one.
	if name, remapped := legacyOutputPort(nodeType, version, kind, direction, index); remapped {
		return name, true
	}
	if catalog == nil {
		// No catalogue: fall back to the positional names, which is what the
		// adapter did before it could ask. Only the item channel is nameable
		// this way.
		if kind != workflow.ConnectionMain {
			return "", false
		}
		if direction == portOutput {
			return outputPortName(nodeType, index), true
		}
		return inputPortName(nodeType, index), true
	}
	definition, found := catalog.Lookup(nodeType, version)
	if !found {
		return "", false
	}
	// A node whose ports depend on its own configuration is asked, exactly as
	// the compiler asks it. A Switch's static list is the one port a picker
	// shows for an unconfigured node; the rules decide the real count, and
	// resolving against the static list would collapse every branch onto the
	// first wire.
	if definition.PortsFor != nil {
		inputs, outputs := definition.PortsFor(parameters, version)
		definition.Inputs, definition.Outputs = inputs, outputs
	}
	declared := definition.Outputs
	if direction == portInput {
		declared = definition.Inputs
	}
	matching := make([]workflow.Port, 0, len(declared))
	for _, port := range declared {
		if port.Kind == kind {
			matching = append(matching, port)
		}
	}
	if len(matching) == 0 {
		return "", false
	}
	if kind != workflow.ConnectionMain && len(matching) == 1 && index == 0 {
		return matching[0].Name, true
	}
	if index < 0 || index >= len(matching) {
		return "", false
	}
	return matching[index].Name, true
}

// legacyOutputPort resolves an n8n output index whose meaning changed between
// versions of the source node, for the mappings where it did.
//
// It is a small, explicit table rather than a per-mapping hook, because there
// is exactly one such node today and the table is the place a second one is
// added — with the version comparison that makes it right, next to the comment
// that says why. A remap that a mapping forgot to declare is a silently
// rewired workflow, which is the defect this exists to close.
func legacyOutputPort(kilasType string, version workflow.TypeVersion, kind workflow.ConnectionKind, direction portDirection, index int) (string, bool) {
	if kind != workflow.ConnectionMain || direction != portOutput {
		return "", false
	}
	switch kilasType {
	case LoopNodeType:
		// n8n's Split In Batches v1 and v2 have a single output carrying each
		// batch; v3 split it into `done` (index 0) and `loop` (index 1).
		// Resolving positionally put the loop body on `done`, so the body ran
		// once at the end — when it ran at all: the compiler usually refused
		// the graph first, with a message about scheduling rather than about
		// the loop.
		if version.Compare(workflow.V(3)) < 0 && index == 0 {
			return "loop", true
		}
	}
	return "", false
}

// outputPortName maps an n8n output index onto a canonical port name.
//
// n8n identifies outputs positionally; KilasFlow names them, and the names
// differ per node — IF has `true`/`false` where everything else has `main`.
// The mapping is therefore driven by the node's canonical type rather than by
// the index alone, so a branch cannot be wired to a port that does not exist.
// It is the exact inverse of outputIndexesFor, used on export.
func outputPortName(kilasType string, index int) string {
	ports := outputPortsFor(kilasType)
	if index >= 0 && index < len(ports) {
		return ports[index]
	}
	return fmt.Sprintf("output%d", index)
}

func outputPortsFor(kilasType string) []string {
	if kilasType == "kilasflow.if" {
		return []string{"true", "false"}
	}
	return []string{"main"}
}

func inputPortName(kilasType string, index int) string {
	ports := inputPortsFor(kilasType)
	if index >= 0 && index < len(ports) {
		return ports[index]
	}
	return fmt.Sprintf("input%d", index+1)
}

func inputPortsFor(kilasType string) []string {
	if kilasType == "kilasflow.merge" {
		return []string{"input1", "input2"}
	}
	return []string{"main"}
}

func positionFrom(position []float64) workflow.Position {
	if len(position) < 2 {
		return workflow.Position{}
	}
	return workflow.Position{X: position[0], Y: position[1]}
}

// ExportResult is one converted document plus everything it could not carry.
type ExportResult struct {
	Document Document
	Lossy    []Lossy
}

// Export converts a canonical KilasFlow document into n8n workflow JSON.
//
// The catalogue is what turns a named output port back into n8n's positional
// index. A hardcoded table could only ever describe the nodes somebody wrote it
// for: a generated pack's trigger has twenty-six outputs nobody hardcoded, and
// collapsing them onto slot zero would send every branch of an exported
// workflow to the same wire. A nil catalogue falls back to the positional
// names, which is what this did before it could ask.
func Export(document workflow.Document, catalog workflow.Catalog) (ExportResult, error) {
	// Pinned data is keyed by node name on both sides, so it crosses as
	// itself: a workflow exported to n8n keeps its pins, and one brought back
	// keeps them too.
	pinData := make(map[string]any, len(document.PinData))
	for name, items := range document.PinData {
		pinData[name] = items
	}
	if len(pinData) == 0 {
		pinData = nil
	}
	result := ExportResult{
		Document: Document{
			Name:        document.Name,
			Nodes:       make([]Node, 0, len(document.Nodes)),
			Connections: Connections{},
			Settings:    exportSettings(document.Settings),
			Tags:        exportTags(document.Tags),
			PinData:     pinData,
		},
		Lossy: make([]Lossy, 0),
	}

	nameByID := make(map[string]string, len(document.Nodes))
	typeByID := make(map[string]string, len(document.Nodes))
	versionByID := make(map[string]workflow.TypeVersion, len(document.Nodes))
	parametersByID := make(map[string]map[string]any, len(document.Nodes))
	portIndex := make(map[string]map[string]int, len(document.Nodes))
	inputIndex := make(map[string]map[string]int, len(document.Nodes))

	for _, node := range document.Nodes {
		nameByID[node.ID] = node.Name
		typeByID[node.ID] = node.Type
		versionByID[node.ID] = node.TypeVersion
		parametersByID[node.ID] = node.Parameters

		if node.Type == UnsupportedNodeType {
			// Round-tripping the placeholder back to its original n8n identity
			// is the honest thing: the node came from n8n and belongs there.
			// Everything the capsule kept is handed back, not just the
			// parameters — a node that returns without its credentials, its
			// notes or its retry policy is a node that quietly changed.
			originalType, _ := node.Parameters["originalType"].(string)
			originalVersion, _ := node.Parameters["originalTypeVersion"].(float64)
			exported := restoreCapsule(node.Parameters["original"])
			exported.ID = node.ID
			exported.Name = node.Name
			exported.Position = []float64{node.Position.X, node.Position.Y}
			if exported.Type == "" {
				exported.Type = originalType
			}
			if exported.TypeVersion == 0 {
				exported.TypeVersion = originalVersion
			}
			result.Document.Nodes = append(result.Document.Nodes, exported)
			result.Lossy = append(result.Lossy, Lossy{
				NodeName: node.Name,
				Reason:   fmt.Sprintf("this node was imported from n8n as unsupported; it was exported back as %q with everything the import preserved", originalType),
			})
			// The placeholder's own ports, so a multi-output node keeps its
			// branches. Falling through without this sent every outgoing edge
			// to n8n output 0, silently rewiring a Switch so that all its
			// branches left the first slot.
			portIndex[node.ID] = placeholderOutputIndexes(node)
			inputIndex[node.ID] = inputIndexesFor(catalog, node.Type, node.TypeVersion, node.Parameters)
			continue
		}

		if len(node.Credentials) > 0 {
			// Credential *references* are KilasFlow IDs and mean nothing in an
			// n8n instance, so they are named as lost rather than emitted as
			// broken references.
			result.Lossy = append(result.Lossy, Lossy{
				NodeName: node.Name, Field: "credentials",
				Reason: "credential references are KilasFlow identifiers and were not exported; reattach credentials in n8n",
			})
		}
		entry, supported := exportMappingFor(node, catalog)
		if entry.refuseKilas != nil {
			node = withoutHiddenFields(node, catalog)
		}
		if !supported {
			// Emitted under its own type rather than omitted. n8n does not
			// know this type and will show it as unrecognised and refuse to
			// run the workflow, which is the honest outcome: the graph keeps
			// its shape and its edges, and the one node that cannot work says
			// so where it is.
			//
			// Omitting it was worse in a way nobody would notice. Every edge
			// touching the node went with it, so a linear workflow came out as
			// two disconnected halves and an n8n user would see a workflow
			// that looked complete and ran only the first part.
			own := Node{
				ID: node.ID, Name: node.Name, Type: node.Type,
				TypeVersion: node.TypeVersion.Float(),
				Position:    []float64{node.Position.X, node.Position.Y},
				Parameters:  node.Parameters,
				Disabled:    node.Disabled,
			}
			// Importing the file here reads the node back, so its settings go too.
			applyErrorHandling(&own, node)
			applyNotes(&own, node.Settings)
			result.Document.Nodes = append(result.Document.Nodes, own)
			result.Lossy = append(result.Lossy, Lossy{
				NodeName: node.Name,
				Reason: fmt.Sprintf("n8n has no equivalent of the KilasFlow node %q; it was exported under its "+
					"own type so the workflow keeps its shape, and n8n will not recognise it — replace it "+
					"there before running the workflow", node.Type),
			})
			// Its own ports, so a multi-output node keeps its branches rather
			// than sending every outgoing edge to n8n output 0.
			portIndex[node.ID] = outputIndexesFor(catalog, node.Type, node.TypeVersion, node.Parameters)
			inputIndex[node.ID] = inputIndexesFor(catalog, node.Type, node.TypeVersion, node.Parameters)
			continue
		}

		version := exportVersion(entry, node)
		exported := Node{
			ID: node.ID, Name: node.Name, Type: entry.n8nType, TypeVersion: version,
			Position: []float64{node.Position.X, node.Position.Y},
		}
		// A node that arrived at a version this mapping cannot write back is
		// named, not silently re-versioned. The two sides' version numbers mean
		// different things for a core node, so the comparison is only meaningful
		// for a node carrying its own n8n version — which is exactly the case
		// where a version change is a behaviour change nobody asked for.
		// A mapping that picks the version from the node's parameters writes
		// the version whose behaviour the node has, which is what this warns
		// about not doing.
		if !entry.sharedVersion && entry.versionFor == nil && !node.TypeVersion.IsZero() && node.TypeVersion != entry.kilasVersion &&
			version != node.TypeVersion.Float() {
			result.Lossy = append(result.Lossy, Lossy{
				NodeName: node.Name, Field: "typeVersion", Severity: SeverityLossy,
				Reason: fmt.Sprintf("this node was authored at n8n typeVersion %s and was exported at %s: "+
					"the translator writes that version's parameter shape, and n8n does not publish the "+
					"original. Check the node's settings in n8n after importing the file.",
					node.TypeVersion.String(), strconv.FormatFloat(version, 'g', -1, 64)),
			})
		}
		// The error handling goes back out with it. It used to be left behind,
		// and the asymmetry was the sharp part: a node with no n8n equivalent
		// round-tripped faithfully because its capsule kept everything, while
		// a node this server *supports* came back having quietly lost its
		// retry policy. A workflow whose HTTP node retried three times and
		// continued on failure returned to n8n as one that fails the whole run
		// on the first error.
		applyErrorHandling(&exported, node)
		applyNotes(&exported, node.Settings)
		// A node the author switched off goes back switched off.
		exported.Disabled = node.Disabled
		if entry.toN8N != nil {
			written := writeNode(node, entry, document.Settings)
			exported.Parameters = written.parameters
			issues := append(written.lossy, unwrittenSettings(node, written, document.Settings, catalog)...)
			for _, issue := range issues {
				issue.NodeName = node.Name
				result.Lossy = append(result.Lossy, issue)
			}
		}
		result.Document.Nodes = append(result.Document.Nodes, exported)
		portIndex[node.ID] = outputIndexesFor(catalog, node.Type, node.TypeVersion, node.Parameters)
		inputIndex[node.ID] = inputIndexesFor(catalog, node.Type, node.TypeVersion, node.Parameters)
	}

	exported := map[string]bool{}
	for _, node := range result.Document.Nodes {
		exported[node.Name] = true
	}

	// The AI sub-node flags are decided by the graph, not by the node, so they
	// are written after every node exists. n8n computes a root node's inputs
	// from hasOutputParser and needsFallback, and its default is false — so an
	// exported agent with an ai_outputParser edge but no flag offers no input
	// for that edge, and n8n drops the parser on open. The import side already
	// reports the flag; this is the other half.
	applySubnodeFlags(result.Document.Nodes, typeByID, document.Connections)

	// The inverse of the import's ingest re-route: n8n's data loader has no
	// main input, so items KilasFlow feeds the loader go back onto the store
	// it serves, which is where n8n takes them.
	storeByLoader := map[string]string{}
	for _, connection := range document.Connections {
		if connection.Kind == workflow.ConnectionDocument && typeByID[connection.Source.NodeID] == DocumentLoaderNodeType {
			storeByLoader[connection.Source.NodeID] = connection.Target.NodeID
		}
	}

	// A private chat's Memory input is this server's own; n8n's private chat
	// has none, so the edge into it is named and not written.
	privateChats := map[string]bool{}
	for _, node := range document.Nodes {
		if node.Type == ChatTriggerNodeType && !chatMayBePublic(node.Parameters) {
			privateChats[node.ID] = true
		}
	}
	for _, connection := range document.Connections {
		if store, served := storeByLoader[connection.Target.NodeID]; served && connection.Kind == workflow.ConnectionMain {
			connection.Target = workflow.Endpoint{NodeID: store, Port: "main"}
		}
		sourceName, sourceKnown := nameByID[connection.Source.NodeID]
		targetName, targetKnown := nameByID[connection.Target.NodeID]
		if !sourceKnown || !targetKnown || !exported[sourceName] || !exported[targetName] {
			result.Lossy = append(result.Lossy, Lossy{
				Reason: "a connection referenced a node that was not exported and was dropped with it",
			})
			continue
		}
		if !workflow.KnownConnectionKind(connection.Kind) || connection.Kind == workflow.ConnectionSkill {
			result.Lossy = append(result.Lossy, Lossy{
				NodeName: sourceName,
				Reason: fmt.Sprintf("the connection from %q to %q on channel %q has no n8n equivalent and was dropped",
					sourceName, targetName, connection.Kind),
			})
			continue
		}

		if connection.Kind == workflow.ConnectionMemory && privateChats[connection.Target.NodeID] {
			result.Lossy = append(result.Lossy, chatPrivateMemoryEdge(targetName, sourceName))
			continue
		}

		channel := string(connection.Kind)
		// A typed AI channel leaves its sub-node by its one output, so only
		// the item channel has output positions. It can arrive at one of
		// several inputs: an agent's fallback model is its second.
		index := 0
		targetIndex := typedInputIndex(catalog, connection, typeByID, versionByID, parametersByID)
		if connection.Kind == workflow.ConnectionMain {
			if indexes, known := portIndex[connection.Source.NodeID]; known {
				if position, found := indexes[connection.Source.Port]; found {
					index = position
				}
			}
			if connection.Source.Port == errorPortName {
				// One past the declared outputs, which is where n8n writes the
				// error branch of a node that continues on a separate output.
				// The map holds exactly the positional item ports, so its
				// length is the index of the slot after them.
				if indexes, known := portIndex[connection.Source.NodeID]; known {
					index = len(indexes)
				}
			}
			targetIndex = inputIndexFor(typeByID[connection.Target.NodeID], connection.Target.Port)
			if indexes, known := inputIndex[connection.Target.NodeID]; known {
				if position, found := indexes[connection.Target.Port]; found {
					targetIndex = position
				}
			}
		}
		if result.Document.Connections[sourceName] == nil {
			result.Document.Connections[sourceName] = map[string][][]Target{}
		}
		slots := result.Document.Connections[sourceName][channel]
		for len(slots) <= index {
			slots = append(slots, []Target{})
		}
		slots[index] = append(slots[index], Target{
			Node: targetName, Type: channel, Index: targetIndex,
		})
		result.Document.Connections[sourceName][channel] = slots
	}

	// The nodes went out in the order of the document, one for one.
	for index, place := range moveToMiddle(document.Nodes, document.Connections, catalog, true) {
		result.Document.Nodes[index].Position = []float64{place.X, place.Y}
	}
	result.Lossy = withDefaultExportSeverity(result.Lossy)
	return result, nil
}

// exportMappingFor is the mapping a node goes back out with. Its type names most
// of them, and its settings the rest: one node here can be several of n8n's.
func exportMappingFor(node workflow.Node, catalog workflow.Catalog) (mapping, bool) {
	entry, supported := byKilasType(node.Type)
	if !supported {
		// An imported provider model goes back as its provider's node.
		entry, supported = providerModelMapping(node)
	}
	if !supported {
		entry, supported = humanReviewExportMapping(node)
	}
	if supported && node.Type == ForeignCodeNodeType {
		// A Function node's placeholder is the same type as a Code node's;
		// only the parameters say which n8n node it must go back to.
		if legacy, ok := legacyFunctionMapping(node); ok {
			entry = legacy
		}
	}
	if supported {
		// Detecting the format per file is the legacy Spreadsheet File
		// node's reading, not n8n's Extract From File's.
		if legacy, ok := spreadsheetFileExportMapping(node); ok {
			entry = legacy
		}
		// One node here is several of n8n's, and its settings say which.
		if own, ok := embeddingsExportMapping(node); ok {
			entry = own
		}
		if own, ok := itemListParserExportMapping(node); ok {
			entry = own
		}
		if own, ok := writtenSQLExportMapping(node, entry); ok {
			entry = own
		}
	}
	if !supported {
		// A node this installation runs for a community n8n package goes
		// back as the n8n node it came from, not under this server's own
		// type: the type string is what the instance it returns to reads.
		entry, supported = communityExportMapping(node, catalog)
	}
	return entry, supported
}

// applySubnodeFlags writes the boolean flags n8n derives a root node's inputs
// from.
//
// An n8n agent or chain declares its Output Parser input only when
// hasOutputParser is true. It defaults to false, so a node exported with the
// wired-up sub-node but without the flag comes back in n8n with an edge onto an
// input that does not exist — and structured output silently stops working.
// (needsFallback, which does the same for the second model, is a setting of the
// node itself on both sides and crosses with its parameters.)
//
// The nodes are the exported ones, already carrying n8n's types, so what a
// node is here is read from typeByID.
func applySubnodeFlags(nodes []Node, typeByID map[string]string, connections []workflow.Connection) {
	parsers := map[string]bool{}
	for _, connection := range connections {
		if connection.Kind == workflow.ConnectionOutputParser {
			parsers[connection.Target.NodeID] = true
		}
	}
	for index := range nodes {
		parameters := nodes[index].Parameters
		if parameters == nil {
			continue
		}
		switch typeByID[nodes[index].ID] {
		case "kilasflow.agent", agentToolNodeType, "kilasflow.chainLlm":
		default:
			continue
		}
		if parsers[nodes[index].ID] {
			parameters["hasOutputParser"] = true
		}
	}
}

// exportVersion is the typeVersion written back out.
//
// A shared-version mapping writes the node's own: the WAHA node is registered
// at the versions the package it mirrors publishes, and exporting both as one
// number would send a workflow back claiming a version it was not authored at.
func exportVersion(entry mapping, node workflow.Node) float64 {
	if entry.versionFor != nil {
		return raiseVersion(entry, node, entry.versionFor(node))
	}
	version := raiseVersion(entry, node, pinnedVersion(entry, node))
	if entry.exportVersionFor != nil {
		version = entry.exportVersionFor(node, version)
	}
	return version
}

// pinnedVersion is the version the mapping's own rules choose.
func pinnedVersion(entry mapping, node workflow.Node) float64 {
	if node.TypeVersion.IsZero() {
		return entry.exportTypeVersion
	}
	if entry.sharedVersion {
		return node.TypeVersion.Float()
	}
	// A node sitting at exactly the version this server registers was authored
	// here, and gets the pin — the version whose n8n behaviour matches what
	// this server does. Anything else came in from n8n carrying its own
	// number, which is preserved: a node imported at 2.7 and exported at the
	// pin would go back with different DATE handling than it arrived with, a
	// silent behaviour change with nothing in the diff to show for it.
	if node.TypeVersion == entry.kilasVersion {
		return entry.exportTypeVersion
	}
	// Only if n8n actually publishes it. n8n's getNodeType is an exact map
	// lookup with no resolve-down, so a version it does not have makes it
	// refuse to open the file rather than fall back.
	for _, published := range entry.publishedVersions {
		if published == node.TypeVersion.Float() {
			return published
		}
	}
	return entry.exportTypeVersion
}

// raiseVersion lifts the written version to the oldest one whose n8n node can
// represent this configuration.
//
// Raising only, never lowering: a node imported at a version n8n publishes goes
// back at that version, and the configuration that needs a newer node than the
// pin is the only thing that moves the number.
func raiseVersion(entry mapping, node workflow.Node, version float64) float64 {
	if entry.minimumExportVersion == nil {
		return version
	}
	if required := entry.minimumExportVersion(node); required > version {
		return required
	}
	return version
}

// errorPortName is the extra output a node that continues on a separate error
// branch declares. Mirrored from the compiler's own name so an imported error
// edge lands on the port the runner fills.
const errorPortName = "error"

// mainOutputCount is how many positional item outputs a node type declares.
//
// The error output sits in the slot just past them, which is how n8n numbers
// it: a node with one output writes its error branch at index 1.
func mainOutputCount(catalog workflow.Catalog, nodeType string, version workflow.TypeVersion, parameters map[string]any) int {
	return len(outputIndexesFor(catalog, nodeType, version, parameters))
}

// outputIndexesFor maps a canonical node's named output ports onto n8n's
// positional ones. It is the inverse of outputPortsFor, so a round trip lands
// on the same branch it started from.
func outputIndexesFor(catalog workflow.Catalog, nodeType string, version workflow.TypeVersion, parameters map[string]any) map[string]int {
	indexes := map[string]int{}
	if catalog != nil {
		if definition, found := catalog.Lookup(nodeType, version); found {
			if definition.PortsFor != nil {
				_, definition.Outputs = definition.PortsFor(parameters, version)
			}
			position := 0
			for _, port := range definition.Outputs {
				// Only the item channel is positional; a typed AI channel
				// always writes slot zero.
				if port.Kind != workflow.ConnectionMain {
					continue
				}
				indexes[port.Name] = position
				position++
			}
			return indexes
		}
	}
	for index, port := range outputPortsFor(nodeType) {
		indexes[port] = index
	}
	return indexes
}

// inputIndexesFor maps a canonical node's named input ports onto n8n's
// positional ones.
//
// It asks the catalogue for the same reason the output side does, and the
// defect it closes is the same shape: the static table only knew input1 and
// input2, so every edge into a Merge's third and later inputs was written to
// slot 0. A nine-input Merge exported as a Merge with one input carrying all
// nine wires — a workflow that looks complete and combines the wrong items.
func inputIndexesFor(catalog workflow.Catalog, nodeType string, version workflow.TypeVersion, parameters map[string]any) map[string]int {
	indexes := map[string]int{}
	if catalog != nil {
		if definition, found := catalog.Lookup(nodeType, version); found {
			if definition.PortsFor != nil {
				definition.Inputs, _ = definition.PortsFor(parameters, version)
			}
			position := 0
			for _, port := range definition.Inputs {
				// Only the item channel is positional; a typed AI channel
				// always reads slot zero.
				if port.Kind != workflow.ConnectionMain {
					continue
				}
				indexes[port.Name] = position
				position++
			}
			return indexes
		}
	}
	for index, port := range inputPortsFor(nodeType) {
		indexes[port] = index
	}
	return indexes
}

// takesFallbackModel reports a node type that can be given a second model.
func takesFallbackModel(kilasType string) bool {
	return kilasType == "kilasflow.agent" || kilasType == agentToolNodeType || kilasType == "kilasflow.chainLlm"
}

// typedInputIndex is the position of a typed connection's target port among the
// target's inputs of the same kind, which is how n8n numbers them. The item
// channel has its own reading and is answered zero here.
func typedInputIndex(catalog workflow.Catalog, connection workflow.Connection, typeByID map[string]string, versionByID map[string]workflow.TypeVersion, parametersByID map[string]map[string]any) int {
	if catalog == nil || connection.Kind == workflow.ConnectionMain {
		return 0
	}
	target := connection.Target.NodeID
	definition, found := catalog.Lookup(typeByID[target], versionByID[target])
	if !found {
		return 0
	}
	if definition.PortsFor != nil {
		definition.Inputs, _ = definition.PortsFor(parametersByID[target], versionByID[target])
	}
	position := 0
	for _, port := range definition.Inputs {
		if port.Kind != connection.Kind {
			continue
		}
		if port.Name == connection.Target.Port {
			return position
		}
		position++
	}
	return 0
}

func inputIndexFor(nodeType, port string) int {
	for index, candidate := range inputPortsFor(nodeType) {
		if candidate == port {
			return index
		}
	}
	return 0
}

// nodeArity is how many input and output slots a workflow's connections
// actually use on one node.
type nodeArity struct {
	inputs  int
	outputs int
}

// observedArity counts the slots each node is wired on.
//
// n8n identifies a slot positionally, so the only evidence of how many a node
// has is the highest index some edge uses. A node wired on outputs 0 and 2 has
// at least three, even though nothing touches output 1.
func observedArity(connections Connections) map[string]nodeArity {
	arity := make(map[string]nodeArity, len(connections))
	widen := func(name string, inputs, outputs int) {
		current := arity[name]
		if inputs > current.inputs {
			current.inputs = inputs
		}
		if outputs > current.outputs {
			current.outputs = outputs
		}
		arity[name] = current
	}
	for sourceName, kinds := range connections {
		for _, slots := range kinds {
			for outputIndex, targets := range slots {
				if len(targets) > 0 {
					widen(sourceName, 0, outputIndex+1)
				}
				for _, target := range targets {
					widen(target.Node, target.Index+1, 0)
				}
			}
		}
	}
	return arity
}

// unsupportedArities mirrors nodes.UnsupportedArities. The adapter must not
// depend on the node pack, so the family is duplicated and pinned by
// TestPlaceholderArityFamilyMatchesTheNodePack.
var unsupportedArities = []int{1, 2, 4, 8}

// unsupportedArityFor is the smallest registered placeholder arity covering a
// node wired on this many slots. A node beyond the largest member is clamped;
// import reports the truncation rather than emitting an edge the compiler will
// reject.
func unsupportedArityFor(inputs, outputs int) int {
	needed := inputs
	if outputs > needed {
		needed = outputs
	}
	if needed < 1 {
		needed = 1
	}
	for _, arity := range unsupportedArities {
		if arity >= needed {
			return arity
		}
	}
	return unsupportedArities[len(unsupportedArities)-1]
}

// capsule is the whole source node as a structured value.
//
// It is stored as an object rather than a marshalled string: the previous shape
// escaped JSON inside JSON, which made the value unreadable in the editor and
// bought nothing. Round-tripping through the node's own JSON tags keeps the
// field names identical to what n8n wrote, so an export can hand them straight
// back.
func capsule(node Node) map[string]any {
	encoded, err := json.Marshal(node)
	if err != nil {
		// Node holds only JSON-native types, so this cannot fail; falling back
		// to identity alone still preserves more than dropping the node.
		return map[string]any{"type": node.Type, "typeVersion": node.TypeVersion}
	}
	var decoded map[string]any
	if err := json.Unmarshal(encoded, &decoded); err != nil {
		return map[string]any{"type": node.Type, "typeVersion": node.TypeVersion}
	}
	return decoded
}

// placeholderFor preserves a node that cannot run here as a visible
// placeholder that blocks activation. The whole source node stays in the
// capsule so a round trip returns it intact; the reason names what was
// refused and why, and the replacement, when there is one, rides beside it in
// fields of its own.
//
// The placeholder also keeps what the editor's panel shows about it: the
// cause (the reason without the sentence on what a placeholder is, which the
// panel says itself) and the replacement, so the panel says what the import
// report said without a second table to drift from this one. Export reads
// only the capsule, so these never reach n8n.
func placeholderFor(converted *workflow.Node, name, id string, node Node, arityByName map[string]nodeArity, reason, cause string, replacement Replacement) ImportIssue {
	arity := arityByName[name]
	converted.Type = UnsupportedNodeType
	converted.TypeVersion = workflow.V(unsupportedArityFor(arity.inputs, arity.outputs))
	converted.Parameters = map[string]any{
		"originalType":        node.Type,
		"originalTypeVersion": node.TypeVersion,
		"original":            capsule(node),
		placeholderReasonKey:  cause,
	}
	if replacement.Hint != "" {
		converted.Parameters[placeholderReplacementKey] = replacement.Hint
	}
	if replacement.Type != "" {
		converted.Parameters[placeholderReplacementTypeKey] = replacement.Type
		if parameters := replacement.parametersFor(node); len(parameters) > 0 {
			converted.Parameters[placeholderReplacementParametersKey] = parameters
		}
	}
	// A node its author switched off stays off, and one that never runs keeps
	// nothing from activating, so the report does not call it blocking. The
	// import's own switching off reads the same (switchOffStranded).
	severity := SeverityBlocking
	if node.Disabled {
		converted.Disabled, severity = true, SeverityLossy
	}
	return ImportIssue{
		Severity: severity,
		NodeName: name, NodeID: id, Type: node.Type, TypeVersion: sourceTypeVersion(node.TypeVersion),
		Reason:      reason,
		Replacement: replacement.Hint, ReplacementType: replacement.Type,
	}
}

// restoreCapsule turns a stored capsule back into the node n8n wrote.
//
// It round-trips through the same JSON tags the capsule was built from, so a
// field added to Node is carried in both directions without a second list to
// keep in step. An unreadable capsule yields a zero Node and the caller falls
// back to the identity parameters, which is why those are still stored
// separately.
func restoreCapsule(stored any) Node {
	if stored == nil {
		return Node{}
	}
	// Workflows imported before the capsule became structured hold it as a
	// JSON *string*. Reading both shapes costs one type switch and is the
	// difference between those workflows exporting whole and exporting
	// stripped of their parameters.
	if text, ok := stored.(string); ok {
		var node Node
		if err := json.Unmarshal([]byte(text), &node); err != nil {
			return Node{}
		}
		return node
	}
	encoded, err := json.Marshal(stored)
	if err != nil {
		return Node{}
	}
	var node Node
	if err := json.Unmarshal(encoded, &node); err != nil {
		return Node{}
	}
	return node
}

// placeholderOutputIndexes maps a placeholder's port names back to n8n output
// slots. Its arity is its type version, which is how the family is registered.
func placeholderOutputIndexes(node workflow.Node) map[string]int {
	arity, err := strconv.Atoi(node.TypeVersion.String())
	if err != nil || arity < 1 {
		arity = 1
	}
	indexes := make(map[string]int, arity)
	for index := 0; index < arity; index++ {
		indexes[outputPortName(UnsupportedNodeType, index)] = index
	}
	return indexes
}

// formatN8NVersion renders an n8n typeVersion as the decimal text
// workflow.ParseTypeVersion reads.
//
// n8n's typeVersion arrives as a JSON number and is held as a float64, which is
// the one place a float is unavoidable. Formatting it with %g rather than
// reading the float directly keeps 4.2 from becoming 4.199999999999999 on the
// way into a fixed-point version.
func formatN8NVersion(version float64) string {
	if version <= 0 {
		return ""
	}
	return strconv.FormatFloat(version, 'g', -1, 64)
}

// sourceTypeVersion reads an n8n typeVersion into KilasFlow's fixed-point form,
// yielding the unset version when n8n gave nothing usable.
func sourceTypeVersion(version float64) workflow.TypeVersion {
	parsed, err := workflow.ParseTypeVersion(formatN8NVersion(version))
	if err != nil {
		return workflow.TypeVersion{}
	}
	return parsed
}

// nodeIssues reports the per-node elements a mapped node loses on import.
//
// The error-handling set is `dropped`, not `lossy`, and the distinction is the
// point: the runner does not honour continueOnFail or retryOnFail yet, so
// calling them lossy would imply a retry policy was applied in some reduced
// form when it was ignored entirely. When the runner learns them, these become
// carried and the diagnostics go away — which is exactly the signal a later
// ticket wants.
func nodeIssues(name, id string, node Node) []ImportIssue {
	var issues []ImportIssue
	add := func(field, reason string) {
		issues = append(issues, ImportIssue{
			Severity: SeverityDropped,
			NodeName: name, NodeID: id, Field: field,
			Type: node.Type, TypeVersion: sourceTypeVersion(node.TypeVersion),
			Reason: reason,
		})
	}

	switch {
	case strings.TrimSpace(node.WebhookID) == "":
	case chatAddressMoves(node):
		// A public chat's address is what its visitors hold: losing it is a
		// change they see, not an internal identity left behind.
		issues = append(issues, ImportIssue{
			Severity: SeverityLossy,
			NodeName: name, NodeID: id, Field: "webhookId",
			Type: node.Type, TypeVersion: sourceTypeVersion(node.TypeVersion),
			Reason: chatAddressReason,
		})
	default:
		add("webhookId", "n8n's per-node webhook identity is meaningless in this installation; KilasFlow assigns its own webhook binding on activation")
	}

	// continueOnFail, retryOnFail, maxTries, waitBetweenTries, alwaysOutputData,
	// executeOnce, onError and the disabled flag are all carried onto the
	// canonical node — the settings by errorHandlingSettings, the flag on the
	// node itself — so none of them is reported here. A diagnostic that says a
	// setting was dropped when it crossed intact is worse than no diagnostic.
	return issues
}

// errorHandlingSettings carries n8n's error handling onto the canonical
// settings the runner now honours.
//
// Mapping these before the runner read them would have turned a silent drop
// into a documented lie, which is why the importer deliberately did not read
// them until this point.
func errorHandlingSettings(node Node) map[string]any {
	settings := map[string]any{}
	if node.ContinueOnFail {
		settings["continueOnFail"] = true
	}
	// Current n8n writes `onError` instead of the legacy boolean. The mode
	// crosses verbatim — the runner executes all three — and continueOnFail
	// keeps its own key for a document that carries the old boolean.
	if mode := strings.TrimSpace(node.OnError); mode != "" {
		settings["onError"] = mode
		if mode == "continueRegularOutput" {
			settings["continueOnFail"] = true
		}
	}
	if node.AlwaysOutputData {
		settings["alwaysOutputData"] = true
	}
	if node.ExecuteOnce {
		settings["executeOnce"] = true
	}
	if node.RetryOnFail {
		settings["retryOnFail"] = true
	}
	if node.MaxTries > 0 {
		// Clamped rather than refused: an n8n workflow with a higher retry
		// budget should still import, and the cap is what stops one typo
		// becoming thousands of calls.
		tries := node.MaxTries
		if tries > workflow.MaxRetryAttempts {
			tries = workflow.MaxRetryAttempts
		}
		settings["maxTries"] = tries
	}
	if node.WaitBetweenTries > 0 {
		wait := node.WaitBetweenTries
		if wait > workflow.MaxRetryWaitMilliseconds {
			wait = workflow.MaxRetryWaitMilliseconds
		}
		settings["waitBetweenTries"] = wait
	}
	return settings
}

// exportSettings writes the workflow settings n8n understands.
//
// Only the timezone, which is the one the importer deliberately carries — a
// scheduled workflow whose zone is dropped runs at the wrong hour, every day,
// and nothing about the file says why. Export initialised this map empty and
// never filled it, so the zone survived the journey in and was thrown away on
// the journey out.
//
// Keys this server invented are not written back: n8n would ignore them, and a
// document carrying settings the receiving system does not understand is how
// two formats start diverging.
//
// executionOrder is the exception, and it is not invented: it says which order
// this server already runs every workflow in. n8n opens a file without the key
// as a legacy workflow and runs it in its v0 order, so leaving it out sent a
// workflow back that ran differently there than it did here.
func exportSettings(settings map[string]any) map[string]any {
	exported := map[string]any{"executionOrder": "v1"}
	if zone, _ := settings["timezone"].(string); strings.TrimSpace(zone) != "" {
		exported["timezone"] = zone
	}
	if timeout := numberSetting(settings["executionTimeout"]); timeout > 0 {
		exported["executionTimeout"] = timeout
	}
	// The error workflow, as the ID this workspace holds. n8n reads it the same
	// way it wrote it; a workflow that references a workflow of this workspace
	// is only meaningful to an n8n instance that holds it, which is the same
	// caveat the import reports in the other direction.
	if target, _ := settings["errorWorkflow"].(string); strings.TrimSpace(target) != "" {
		exported["errorWorkflow"] = strings.TrimSpace(target)
	}
	// The execution-saving settings are n8n's own and mean the same there, so
	// a workflow that keeps none of its webhook runs here keeps none of them
	// after the round trip. A setting left on the default is left out, which
	// n8n reads as its instance default, exactly as it reads its own
	// "DEFAULT".
	for _, key := range workflow.ExecutionSavingKeys {
		if canonical, set, valid := workflow.CanonicalSaveSetting(key, settings[key]); set && valid {
			exported[key] = canonical
		}
	}
	return exported
}

// withNotes carries a node's note in its settings, beside its error policy: the
// note is documentation its author wrote on the node, and the canonical node has
// no other place for it (BUG-6gkd12). applyNotes is the inverse on export.
func withNotes(settings map[string]any, node Node) map[string]any {
	if strings.TrimSpace(node.Notes) == "" && !node.NotesInFlow {
		return settings
	}
	if settings == nil {
		settings = map[string]any{}
	}
	if strings.TrimSpace(node.Notes) != "" {
		settings["notes"] = node.Notes
	}
	if node.NotesInFlow {
		settings["notesInFlow"] = true
	}
	return settings
}

// applyNotes writes a node's note back onto the n8n node it came from.
func applyNotes(exported *Node, settings map[string]any) {
	if note, _ := settings["notes"].(string); note != "" {
		exported.Notes = note
	}
	if inFlow, _ := settings["notesInFlow"].(bool); inFlow {
		exported.NotesInFlow = true
	}
}

// applyErrorHandling writes the canonical error settings back onto an n8n node.
//
// The exact inverse of errorHandlingSettings, and deliberately next to it: the
// two read and write the same four keys, and a rename in one that missed the
// other would lose a retry policy silently — which is the defect this pair
// exists to close.
func applyErrorHandling(exported *Node, node workflow.Node) {
	settings := node.Settings
	if settings == nil {
		return
	}
	if mode, _ := settings["onError"].(string); mode != "" {
		exported.OnError = mode
	}
	if flag, _ := settings["continueOnFail"].(bool); flag {
		// n8n 1.x reads the legacy boolean and 2.x reads onError. Writing the
		// modern spelling as well is what makes the round trip a no-op on a
		// current instance: a node that arrived with continueRegularOutput must
		// not go back with a setting current n8n ignores.
		exported.ContinueOnFail = true
		if exported.OnError == "" {
			exported.OnError = "continueRegularOutput"
		}
	}
	// The setting nearest to a step from before 0.2.0 that goes on with nothing.
	if flag, _ := settings["alwaysOutputData"].(bool); flag || goesOnWithNothing(node) {
		exported.AlwaysOutputData = true
	}
	if flag, _ := settings["executeOnce"].(bool); flag {
		exported.ExecuteOnce = true
	}
	if flag, _ := settings["retryOnFail"].(bool); flag {
		exported.RetryOnFail = true
	}
	if tries := numberSetting(settings["maxTries"]); tries > 0 {
		exported.MaxTries = tries
	}
	if wait := numberSetting(settings["waitBetweenTries"]); wait > 0 {
		exported.WaitBetweenTries = wait
	}
}

// goesOnWithNothing reports a step that keeps its results from before 0.2.0 and
// does something that can find nothing. The rest of its type, sending a mail or
// running a statement, puts out an item either way.
func goesOnWithNothing(node workflow.Node) bool {
	if !workflow.KeepsOldResults(node.Settings) {
		return false
	}
	operation, _ := node.Parameters["operation"].(string)
	operation = strings.ToLower(strings.TrimSpace(operation))
	switch node.Type {
	case "kilasflow.httpRequest":
		return true
	case "kilasflow.gmail":
		options, _ := node.Parameters["options"].(map[string]any)
		messages, _ := options["returnOnlyMessages"].(bool)
		return operation == "getall" || operation == "getmany" || messages
	case "kilasflow.googleDrive":
		return operation == "" || operation == "search" || operation == "list"
	case "kilasflow.postgres", "kilasflow.mysql":
		return operation == "select"
	}
	return false
}

// numberSetting reads a stored number whatever shape JSON left it in.
//
// A document that has been through storage carries float64; one built in
// memory may carry an int. Reading only one of them would work in a test and
// lose the value in production, which is the wrong way round.
func numberSetting(value any) float64 {
	switch typed := value.(type) {
	case float64:
		return typed
	case int:
		return float64(typed)
	case int64:
		return float64(typed)
	}
	return 0
}

// withheldIssue reports a node this workspace may use, set up in a way it may
// not: with a script, where it has no Code node. The compiler refuses it with the
// same words.
func withheldIssue(catalog workflow.Catalog, converted workflow.Node) (ImportIssue, bool) {
	if catalog == nil {
		return ImportIssue{}, false
	}
	definition, found := catalog.Lookup(converted.Type, converted.TypeVersion)
	if !found || definition.Withheld == nil {
		return ImportIssue{}, false
	}
	key, reason := definition.Withheld(converted.Parameters, converted.TypeVersion)
	return ImportIssue{Severity: SeverityBlocking, Field: key, Reason: reason + ". Whoever runs this server decides which nodes a workspace has"}, key != ""
}

// versionIssue reports a source typeVersion the catalogue does not register.
//
// Only for a shared-version mapping, and that restriction is the whole design.
// KilasFlow's core nodes are registered at 1 while the n8n nodes they mirror are
// at 3.4 and 1.2, so the numbers mean different things and resolving down is
// exactly right there — reporting it would put a blocking issue on every
// perfectly good import. A shared-version mapping is the case where the two
// sides use the *same* numbering, so a version the catalogue does not have is a
// genuinely different node: a WAHA workflow authored at 202409 that quietly
// landed on 202502 would be wired against a different event order.
func versionIssue(catalog workflow.Catalog, entry mapping, name, id string, node Node, converted workflow.Node) (ImportIssue, bool) {
	if catalog == nil || !entry.sharedVersion || converted.TypeVersion.IsZero() {
		return ImportIssue{}, false
	}
	// Lookup resolves *down* to the highest registered version, which is right
	// for a workflow authored against a newer minor of an unchanged node and
	// silently wrong for one registered at distinct, non-additive versions. The
	// returned definition's own version is what says which happened.
	if definition, found := catalog.Lookup(converted.Type, converted.TypeVersion); found &&
		definition.Version.Compare(converted.TypeVersion) == 0 {
		return ImportIssue{}, false
	}
	typed, reports := catalog.(workflow.TypeCatalog)
	if !reports || !typed.HasType(converted.Type) {
		// The type itself is unknown here; the unsupported branch already
		// reported that, or the catalogue is too thin to say more.
		return ImportIssue{}, false
	}
	return ImportIssue{
		Severity: SeverityBlocking,
		NodeName: name, NodeID: id, Field: "typeVersion",
		Type: node.Type, TypeVersion: sourceTypeVersion(node.TypeVersion),
		Reason: fmt.Sprintf(
			"this workflow uses %s version %s, which this installation does not have. It was imported at that version and will not run until the version is installed or the node is changed.",
			node.Type, converted.TypeVersion),
	}, true
}

// credentialIssue names the credential a node expected without carrying it.
//
// An n8n credential reference is `{id, name}` scoped to the instance it came
// from: the id names a row in somebody else's database and means nothing here.
// Dropping it is right. Dropping it *silently* is not — the node then looks
// configured and fails at run time — so the name the workflow was authored
// against is reported, and the node arrives visibly unbound.
//
// The issue also lists the local credential types that can fill the gap on
// the node type the import landed on (kilasType), so a client can offer the
// user's credentials of those types without reading them out of the reason.
func credentialIssue(name, id, kilasType string, node Node) (ImportIssue, bool) {
	if len(node.Credentials) == 0 {
		return ImportIssue{}, false
	}
	described := make([]string, 0, len(node.Credentials))
	advice := make([]string, 0, len(node.Credentials))
	attachable := make([]string, 0, len(node.Credentials))
	for _, credentialType := range sortedKeys(node.Credentials) {
		value := node.Credentials[credentialType]
		if slices.Contains(addressOnlyCredentialTypes, credentialType) {
			// Holds an address and no secret, so leaving it behind
			// unbinds nothing; the translator notes the address.
			continue
		}
		// Where the node takes the same secret in a credential of another
		// type, n8n's own type is one it refuses, even where a type of that
		// name exists here for other nodes: a Gemini key on a chat model is a
		// bearer token.
		equivalents := LocalCredentialTypes(credentialType, kilasType)[1:]
		candidates := equivalents
		if len(candidates) == 0 {
			candidates = []string{credentialType}
		}
		for _, local := range candidates {
			if _, registered := credentials.Default().Get(local); registered && !slices.Contains(attachable, local) {
				attachable = append(attachable, local)
			}
		}
		display := ""
		if reference, ok := value.(map[string]any); ok {
			display, _ = reference["name"].(string)
		}
		// n8n's credential type names are KilasFlow's, so the type to create
		// is named outright — the dashboard lists types by display name, and
		// "attach a credential" alone left the user guessing which.
		if len(equivalents) > 0 {
			options := make([]string, 0, len(equivalents))
			for _, local := range equivalents {
				options = append(options, credentialToCreate(local))
			}
			advice = append(advice, "create "+strings.Join(options, " or ")+" and attach it")
		} else if _, registered := credentials.Default().Get(credentialType); registered {
			advice = append(advice, "create "+credentialToCreate(credentialType)+" and attach it")
		} else {
			advice = append(advice, fmt.Sprintf("KilasFlow has no %s credential type, so attach a local credential the node accepts", credentialType))
		}
		if _, unlisted := value.(unlistedCredential); unlisted {
			described = append(described, credentialType+" (which its authentication setting names, with no credential of that type attached)")
			continue
		}
		if display == "" {
			described = append(described, credentialType)
			continue
		}
		described = append(described, fmt.Sprintf("%s %q", credentialType, display))
	}
	if len(described) == 0 {
		return ImportIssue{}, false
	}
	sort.Strings(described)
	sort.Strings(advice)
	return ImportIssue{
		Severity: SeverityBlocking,
		NodeName: name, NodeID: id, Field: "credentials",
		Type: node.Type, TypeVersion: sourceTypeVersion(node.TypeVersion),
		Reason: fmt.Sprintf(
			"this node used %s in n8n. Credential identifiers belong to the instance they came from, so the node was imported unbound: %s before activating.",
			strings.Join(described, ", "), strings.Join(advice, "; ")),
		CredentialTypes: attachable,
	}, true
}

// CredentialsInUse returns which of the n8n credential types listed on a node
// its parameters actually use, sorted: the ones the imported node asks the
// user to create and attach. n8n keeps a stale entry in a node's credentials
// map after the author switches authentication mode or credential type, and
// only the credential the selected mode names is read when the node runs.
//
// A node type whose mapping does not say which it reads, or whose deciding
// parameter is an expression, has every listed type in use. typeVersion is
// the node's n8n version, for a mapping whose modes differ between versions.
func CredentialsInUse(nodeType string, typeVersion float64, parameters map[string]any, listed []string) []string {
	node := Node{Type: nodeType, TypeVersion: typeVersion, Parameters: parameters, Credentials: map[string]any{}}
	for _, credentialType := range listed {
		node.Credentials[credentialType] = map[string]any{}
	}
	entry, found := staticN8NMapping(nodeType)
	if !found {
		return sortedKeys(node.Credentials)
	}
	inUse, _ := splitCredentialsInUse(entry, withoutCredentials(node, entry.releasedCredentials))
	return sortedKeys(inUse.Credentials)
}

// staticN8NMapping is byN8NType without the community fallback, which needs a
// catalogue: a community node's credentials are all in use.
func staticN8NMapping(nodeType string) (mapping, bool) {
	for _, entry := range mappings {
		if entry.n8nType == nodeType && !entry.exportOnly {
			return entry, true
		}
	}
	if entry, ok := humanReviewMapping(nodeType); ok {
		return entry, true
	}
	return toolVariantMapping(nodeType)
}

// splitCredentialsInUse splits a node's listed credentials into the node with
// only the ones its parameters read, and the sorted types it lists but does
// not read. A type its parameters read that it does not list, beside one it
// does (a credential attached under an earlier setting and none of the type
// the current one names), is added as unlistedCredential, so the node still
// blocks on it as it did when every listed type was asked for; a type the
// mapping releases is not. A node that lists no credential at all is left as
// it is: its translator names the type to create, without blocking, as an
// n8n node that carried no credential always imported.
func splitCredentialsInUse(entry mapping, node Node) (Node, []string) {
	if entry.credentialsInUse == nil || len(node.Credentials) == 0 {
		return node, nil
	}
	reads := entry.credentialsInUse(node)
	kept := make(map[string]any, len(reads))
	var unused []string
	for _, credentialType := range sortedKeys(node.Credentials) {
		if slices.Contains(reads, credentialType) {
			kept[credentialType] = node.Credentials[credentialType]
			continue
		}
		unused = append(unused, credentialType)
	}
	for _, credentialType := range reads {
		if _, listed := kept[credentialType]; !listed && !slices.Contains(entry.releasedCredentials, credentialType) {
			kept[credentialType] = unlistedCredential{}
		}
	}
	node.Credentials = kept
	return node, unused
}

// unlistedCredential stands, in a node's credentials, for a type its
// parameters read that its n8n credentials map did not list.
type unlistedCredential struct{}

// unusedCredentialsIssue notes the credential types a node listed and did not
// use, so leaving them behind is said rather than silent. It does not block:
// the node never read them in n8n either.
func unusedCredentialsIssue(name, id string, node Node, unused []string) (ImportIssue, bool) {
	if len(unused) == 0 {
		return ImportIssue{}, false
	}
	leftBehind := "it was left behind and needs nothing attached"
	if len(unused) > 1 {
		leftBehind = "they were left behind and need nothing attached"
	}
	return ImportIssue{
		Severity: SeverityDropped,
		NodeName: name, NodeID: id, Field: "credentials",
		Type: node.Type, TypeVersion: sourceTypeVersion(node.TypeVersion),
		Reason: fmt.Sprintf(
			"this node listed %s in n8n, which its authentication setting does not read (n8n keeps a credential chosen under an earlier setting); %s.",
			strings.Join(unused, ", "), leftBehind),
	}, true
}

// withoutCredentials is a node with the named credential types taken off, the
// node itself left as it was.
func withoutCredentials(node Node, released []string) Node {
	if len(released) == 0 || len(node.Credentials) == 0 {
		return node
	}
	kept := make(map[string]any, len(node.Credentials))
	for credentialType, reference := range node.Credentials {
		if !slices.Contains(released, credentialType) {
			kept[credentialType] = reference
		}
	}
	node.Credentials = kept
	return node
}

// webhookPathIssue gives an imported trigger the route label KilasFlow needs.
//
// n8n mints its own webhook route and stores it as an opaque `webhookId`, so a
// trigger imported from it carries no path at all — and a KilasFlow trigger with
// no path binds no route, which means the workflow activates and receives
// nothing. That is the exact failure this whole phase is about, so a label is
// invented from the node's own name rather than left empty.
//
// The label is only a label: the public URL is a minted opaque route either way.
// It is reported because a value the user did not write should never appear in
// their workflow silently.
func webhookPathIssue(catalog workflow.Catalog, name, id string, node Node, converted *workflow.Node) (ImportIssue, bool) {
	if catalog == nil {
		return ImportIssue{}, false
	}
	definition, found := catalog.Lookup(converted.Type, converted.TypeVersion)
	if !found || definition.WebhookPathParameter == "" {
		return ImportIssue{}, false
	}
	key := definition.WebhookPathParameter
	if existing, present := converted.Parameters[key]; present {
		if text, ok := existing.(string); !ok || strings.TrimSpace(text) != "" {
			return ImportIssue{}, false
		}
	}
	label := routeLabel(name)
	if label == "" {
		label = routeLabel(id)
	}
	if label == "" {
		return ImportIssue{}, false
	}
	if converted.Parameters == nil {
		converted.Parameters = map[string]any{}
	}
	converted.Parameters[key] = label
	return ImportIssue{
		Severity: SeverityDropped,
		NodeName: name, NodeID: id, Field: key,
		Type: node.Type, TypeVersion: sourceTypeVersion(node.TypeVersion),
		Reason: fmt.Sprintf(
			"n8n mints its own webhook route and carries no path, so this trigger was given the label %q. The public URL is a route KilasFlow mints on activation; rename the label freely.",
			label),
	}, true
}

// routeLabel turns a node name into a path-shaped label.
func routeLabel(name string) string {
	var builder strings.Builder
	previousDash := true
	for _, char := range strings.ToLower(strings.TrimSpace(name)) {
		switch {
		case char >= 'a' && char <= 'z', char >= '0' && char <= '9':
			builder.WriteRune(char)
			previousDash = false
		case !previousDash:
			builder.WriteByte('-')
			previousDash = true
		}
	}
	return strings.Trim(builder.String(), "-")
}

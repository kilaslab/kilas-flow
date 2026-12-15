package n8n

import (
	"fmt"
	"strings"

	"github.com/kilaslab/kilas-flow/nodes"
)

// Replacement is what the importer suggests in place of an n8n node it keeps as
// the unsupported placeholder: the KilasFlow node that does that node's work,
// and a sentence saying how far it goes.
//
// A replacement is a pointer for the author, never a translation. The node
// still imports as the placeholder and still blocks the run; the suggestion
// only saves the author the search for what to put there instead.
type Replacement struct {
	// Type is the KilasFlow node type the editor's Replace action offers
	// first. Empty when the sentence names no single node to start from.
	Type string
	// Hint is the sentence the import report gives as the issue's replacement,
	// beside its reason, and the node's panel shows under the reason.
	Hint string
	// keepsVectorStoreMode marks the suggestion for an n8n vector store: its
	// mode decides its ports (a store in Retrieve as Tool mode is an agent's
	// tool, not a step), so the placeholder keeps that mode, spelled as the
	// native stores spell it, for Replace to build the suggestion in the same
	// role. Without it the suggestion arrives in its default mode and the
	// agent and embeddings wires have no port to land on.
	keepsVectorStoreMode bool
}

// The placeholder's parameters that carry the importer's explanation, beside
// the capsule (originalType, originalTypeVersion, original). They are written
// once, on import, for the editor to read; export reads only the capsule, so
// none of them can change what goes back to n8n.
const (
	// placeholderReasonKey holds why the node cannot run, as the import report
	// gave it, without the suggestion.
	placeholderReasonKey = "reason"
	// placeholderReplacementKey holds Replacement.Hint.
	placeholderReplacementKey = "replacement"
	// placeholderReplacementTypeKey holds Replacement.Type.
	placeholderReplacementTypeKey = "replacementType"
	// placeholderReplacementParametersKey holds the parameters the suggestion
	// is to be created with, so it plays the role the n8n node played: today
	// only a vector store's mode. Absent when there are none.
	placeholderReplacementParametersKey = "replacementParameters"
)

// The stored reason and replacement are a snapshot: the words the importer
// used on the day the workflow was imported, in English. A later release may
// word a reason differently, suggest another node, or import the node outright,
// and the placeholder still says what it was told; importing the workflow
// again refreshes them. replacementType is the stable part, a node type the
// editor resolves against the catalogue it has now. Translating the
// importer's prose is out of scope: the report is English everywhere.

// workflowToolType is the node an agent tool with no tool form here is rebuilt
// as: a Workflow Tool whose sub-workflow runs the step node that does exist.
const workflowToolType = "kilasflow.workflowTool"

// replacements is the one table of what to use instead of an n8n node that
// imports as the placeholder. The import report's reason and the placeholder
// the editor shows both read it, so the two can never suggest different
// things.
//
// Only a node whose work a native node genuinely does belongs here, and the
// sentence says how much of it: a suggestion that sends the author to a node
// that cannot do the job is worse than the honest absence. Every Type must be
// a node this repository registers, which TestEveryReplacementNamesARegisteredNode
// checks against the real catalogue. A node that is absent on purpose (see
// deliberatelyUnavailable) must have an entry, because its reason promises one.
var replacements = map[string]Replacement{
	// --- Absent on purpose: the nodes that work on the engine's own host. ---
	"n8n-nodes-base.executeCommand": {
		Type: "kilasflow.httpRequest",
		Hint: "To run the work somewhere, call a service that does it with the HTTP Request node (kilasflow.httpRequest); for pure data shaping, the Code node (kilasflow.jsCode) runs JavaScript without leaving the engine.",
	},
	"n8n-nodes-base.writeBinaryFile": {
		Type: "kilasflow.googleDrive",
		Hint: "Store the file with the Google Drive node (kilasflow.googleDrive) or send it on with the HTTP Request node (kilasflow.httpRequest); rows that only need to persist belong in a Data table (kilasflow.datastore).",
	},
	"n8n-nodes-base.localFileTrigger": {
		Type: "kilasflow.googleDriveTrigger",
		Hint: "Start from the Google Drive Trigger node (kilasflow.googleDriveTrigger) for files in Drive, or from a Webhook node (kilasflow.webhook) that the system producing the files calls.",
	},
	"n8n-nodes-base.ssh": {
		Type: "kilasflow.httpRequest",
		Hint: "Call an HTTP API on the target machine with the HTTP Request node (kilasflow.httpRequest) instead of a shell session.",
	},
	"n8n-nodes-base.ftp": {
		Type: "kilasflow.googleDrive",
		Hint: "Exchange the files through the Google Drive node (kilasflow.googleDrive), or through an HTTP API on the file host with the HTTP Request node (kilasflow.httpRequest).",
	},

	// --- Legacy nodes whose work a current native node does. ---
	"n8n-nodes-base.readBinaryFile": {
		Type: "kilasflow.extractFromFile",
		Hint: "The closest native node is Extract From File (kilasflow.extractFromFile), which parses every format this node read once the bytes are in the workflow; the path-reading half needs an HTTP Request node beside it.",
	},
	// The plural form of Read Binary File: the same node over a list of paths,
	// and the same answer. (The disk is the part with no equivalent: see
	// deliberatelyUnavailable.)
	"n8n-nodes-base.readBinaryFiles": {
		Type: "kilasflow.extractFromFile",
		Hint: "The closest native node is Extract From File (kilasflow.extractFromFile), which parses every format this node read once the bytes are in the workflow; the path-reading half needs an HTTP Request node beside it.",
	},
	// The pre-trigger Start node did nothing but begin a run by hand, which is
	// what the Manual Trigger is.
	"n8n-nodes-base.start": {
		Type: "kilasflow.manual",
		Hint: "The closest native node is the Manual Trigger (kilasflow.manual), which is where a run started by hand begins: replace this node with it and keep its wire.",
	},

	// --- Services with no node of their own here, ordered by how often the
	// most-viewed templates use them (templates/COVERAGE.md). Each has a public
	// HTTP API that the HTTP Request node reaches with one of its generic
	// credentials (basic, header, bearer, query or OAuth2).
	"n8n-nodes-base.linkedIn": {
		Type: "kilasflow.httpRequest",
		Hint: "Post through LinkedIn's REST API with the HTTP Request node (kilasflow.httpRequest) and an OAuth2 credential for your LinkedIn app.",
	},
	"n8n-nodes-base.twitter": {
		Type: "kilasflow.httpRequest",
		Hint: "Call the X API with the HTTP Request node (kilasflow.httpRequest) and an OAuth2 credential for your X app.",
	},
	"n8n-nodes-base.notion": {
		Type: "kilasflow.httpRequest",
		Hint: "Call Notion's API with the HTTP Request node (kilasflow.httpRequest), signed by a bearer credential holding a Notion integration token, with the Notion-Version header set.",
	},
	"n8n-nodes-base.microsoftOutlook": {
		Type: "kilasflow.httpRequest",
		Hint: "Call Microsoft Graph's mail API with the HTTP Request node (kilasflow.httpRequest) and an OAuth2 credential; where the mailbox allows SMTP and IMAP, Send Email (kilasflow.emailSend) and the Email Trigger (kilasflow.emailReadImap) also work.",
	},
	"n8n-nodes-base.microsoftExcel": {
		Type: "kilasflow.httpRequest",
		Hint: "Call Microsoft Graph's workbook API with the HTTP Request node (kilasflow.httpRequest) and an OAuth2 credential.",
	},
	"n8n-nodes-base.reddit": {
		Type: "kilasflow.httpRequest",
		Hint: "Call Reddit's API with the HTTP Request node (kilasflow.httpRequest) and an OAuth2 credential for your Reddit app.",
	},
	"n8n-nodes-base.twilio": {
		Type: "kilasflow.httpRequest",
		Hint: "Call Twilio's REST API with the HTTP Request node (kilasflow.httpRequest), signed by a basic credential holding the account SID and auth token.",
	},
	"n8n-nodes-base.hackerNews": {
		Type: "kilasflow.httpRequest",
		Hint: "Read Hacker News's public API with the HTTP Request node (kilasflow.httpRequest); it needs no credential.",
	},
	// The n8n node that manages an n8n instance's own workflows and runs.
	"n8n-nodes-base.n8n": {
		Type: "kilasflow.httpRequest",
		Hint: "Call the instance's REST API with the HTTP Request node (kilasflow.httpRequest), signed by a header credential holding its API key.",
	},
	// Supabase's database is PostgreSQL, so the database node reads and writes
	// its tables directly.
	"n8n-nodes-base.supabase": {
		Type: "kilasflow.postgres",
		Hint: "A Supabase database is PostgreSQL: the PostgreSQL node (kilasflow.postgres) reads and writes its tables with the project's database connection details.",
	},
	"n8n-nodes-base.supabaseTool": {
		Type: "kilasflow.postgresTool",
		Hint: "A Supabase database is PostgreSQL: the PostgreSQL Tool (kilasflow.postgresTool) gives an agent its tables with the project's database connection details.",
	},
	// n8n's tutorial node: it returns a fixed list of sample customers.
	"n8n-nodes-base.n8nTrainingCustomerDatastore": {
		Type: "kilasflow.jsCode",
		Hint: "This node only returns n8n's built-in sample customers: a Code node (kilasflow.jsCode) that returns the records you need, or a Data table (kilasflow.datastore) holding them, gives the workflow the same input.",
	},
	// Airtable's trigger polls; so does a schedule in front of the Airtable node.
	"n8n-nodes-base.airtableTrigger": {
		Type: "kilasflow.schedule",
		Hint: "n8n's Airtable Trigger polls the table: a Schedule node (kilasflow.schedule) followed by the Airtable node (kilasflow.airtable) searching for recently changed records does the same.",
	},

	// --- AI sub-nodes. ---
	"@n8n/n8n-nodes-langchain.vectorStoreWeaviate": {
		Type: "kilasflow.vectorStoreQdrant",
		Hint: vectorStoreHint, keepsVectorStoreMode: true,
	},
	"@n8n/n8n-nodes-langchain.vectorStoreMongoDBAtlas": {
		Type: "kilasflow.vectorStoreQdrant",
		Hint: vectorStoreHint, keepsVectorStoreMode: true,
	},
	"@n8n/n8n-nodes-langchain.lmOpenHuggingFaceInference": {
		Type: "kilasflow.chatModel",
		Hint: "The OpenAI-Compatible Chat Model (kilasflow.chatModel) reaches Hugging Face's OpenAI-compatible endpoint with its Base URL and a bearer credential holding a Hugging Face token; it is a chat model, so choose a chat model there.",
	},
	// The community MCP client: KilasFlow has its own, over streamable HTTP.
	"n8n-nodes-mcp.mcpClientTool": {
		Type: "kilasflow.mcpClientTool",
		Hint: "KilasFlow's MCP Client Tool (kilasflow.mcpClientTool) gives an agent an MCP server's tools over streamable HTTP; a server this node started as a local command, or reached over SSE, has to be served over streamable HTTP first.",
	},
}

// vectorStoreHint is the suggestion for a vector store KilasFlow has no node
// for. An index lives in its store, so the documents are inserted again.
const vectorStoreHint = "Keep the documents in a vector store KilasFlow has: Qdrant Vector Store (kilasflow.vectorStoreQdrant), Pinecone Vector Store (kilasflow.vectorStorePinecone), Postgres PGVector Store (kilasflow.vectorStorePGVector) or Supabase Vector Store (kilasflow.vectorStoreSupabase); an index does not move between stores, so insert the documents there again."

// unmappedReplacement is the suggestion for an n8n type with no mapping, or
// the zero Replacement when there is none.
//
// An agent-tool form whose step node imports has one even without a table
// entry: a Workflow Tool whose sub-workflow runs that step node gives the
// agent the same action. Only an unmapped tool form gets it; a mapped tool
// refused for one setting would be refused the same way inside the
// sub-workflow, so the refusal's own reason is the advice there.
func unmappedReplacement(nodeType string) Replacement {
	if replacement, ok := replacements[nodeType]; ok {
		return replacement
	}
	if base, ok := toolVariantBase(nodeType); ok {
		return Replacement{
			Type: workflowToolType,
			Hint: fmt.Sprintf("A Workflow Tool (%s) whose sub-workflow runs the %s node gives the agent the same action, with the parameters it chooses passed in as the sub-workflow's inputs.", workflowToolType, base.kilasType),
		}
	}
	return Replacement{}
}

// parametersFor is what the suggestion is to be created with for this source
// node, or nil when it is created as it comes.
func (replacement Replacement) parametersFor(node Node) map[string]any {
	if !replacement.keepsVectorStoreMode {
		return nil
	}
	if mode, ok := nativeVectorStoreMode(node); ok {
		return map[string]any{"mode": mode}
	}
	return nil
}

// nativeVectorStoreMode is an n8n LangChain vector store's mode as KilasFlow's
// stores spell it, the way the native stores' own importers read it: no mode
// is n8n's default, retrieve; load is Get Many. A mode no native store runs
// (update) or one an expression decides has no spelling here, and the
// suggestion is then created in its default mode.
func nativeVectorStoreMode(node Node) (string, bool) {
	raw, present := node.Parameters["mode"]
	if !present {
		return nodes.VectorModeRetrieve, true
	}
	mode, ok := raw.(string)
	if !ok {
		return "", false
	}
	switch strings.TrimSpace(mode) {
	case "", nodes.VectorModeRetrieve:
		return nodes.VectorModeRetrieve, true
	case "load", nodes.VectorModeGetMany:
		return nodes.VectorModeGetMany, true
	case nodes.VectorModeInsert:
		return nodes.VectorModeInsert, true
	case nodes.VectorModeRetrieveAsTool:
		return nodes.VectorModeRetrieveAsTool, true
	}
	return "", false
}

// refusedReplacement is the suggestion for a mapped node refused for one
// setting: its own native node, which the author sets up again with what that
// node supports. It has no sentence, because the refusal names the setting
// and that is the advice; the type only puts the native node first when the
// author replaces the placeholder. A source variant the importer would turn
// into a placeholder or into foreign code has no native node to suggest.
func refusedReplacement(entry mapping, node Node) Replacement {
	target := entry.kilasType
	if entry.kilasTypeFor != nil {
		if chosen := entry.kilasTypeFor(node); chosen != "" {
			target = chosen
		}
	}
	if target == "" || target == UnsupportedNodeType || target == ForeignCodeNodeType {
		return Replacement{}
	}
	return Replacement{Type: target}
}

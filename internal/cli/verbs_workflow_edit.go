package cli

import (
	"encoding/json"
	"flag"
	"fmt"
	"net/http"
	"strings"
)

// workflowEditVerbs are the verbs that move a workflow between revisions:
// `update` appends one from a document, `restore` appends one from an older
// revision, `publish` pins one as the revision production traffic runs, and
// `webhooks` reads the public addresses its triggers answer on.
//
// `update` and `restore` are ordinary verbs: history is append-only, so
// neither destroys anything, and neither changes what an active workflow runs.
// `publish` is guarded for the reason `activate` is.
func workflowEditVerbs() []Verb {
	return []Verb{
		{
			Path:      "workflow update",
			NotBlank:  []string{"base-version"},
			Example:   `kilasflow workflow update "$WORKFLOW_ID" --file workflow.json --quiet`,
			Operation: "update-workflow",
			Summary: "save an edited document as the workflow's new revision (`--file <path>|-`); " +
				"what an active workflow runs does not change until it is published",
			Args:  []Arg{arg("workflow id")},
			Flags: registerWorkflowUpdateFlags,
			Run:   runWorkflowUpdate,
			Human: humanWorkflowResource,
		},
		{
			Path:      "workflow restore",
			Example:   `kilasflow workflow restore "$WORKFLOW_ID" "$VERSION_ID" --reason "bad mapping"`,
			Operation: "restore-workflow-version",
			Summary:   "append a new revision carrying an older revision's document (`--reason`)",
			Args:      []Arg{arg("workflow id"), arg("revision id")},
			Flags:     registerReasonFlag,
			Run:       runWorkflowRestore,
			Human:     humanWorkflowResource,
		},
		{
			Path:      "workflow publish",
			Example:   `kilasflow workflow publish "$WORKFLOW_ID" "$VERSION_ID" --reason "roll back" --yes`,
			Operation: "publish-workflow-version",
			Summary:   "make one revision the version production traffic runs, activating the workflow if it was not (`--reason`, guarded)",
			Args:      []Arg{arg("workflow id"), arg("revision id")},
			Flags:     registerReasonFlag,
			Guarded:   true,
			Refusal:   "changes the version a public endpoint runs",
			Run:       runWorkflowPublish,
			Human:     humanWorkflowResource,
		},
		{
			Path:      "workflow webhooks",
			Example:   `kilasflow workflow webhooks "$WORKFLOW_ID"`,
			Operation: "list-workflow-webhooks",
			Summary:   "list the public address of every webhook trigger in the workflow; an address answers once the workflow is active",
			Args:      []Arg{arg("workflow id")},
			Run:       runWorkflowWebhooks,
			Human:     humanResourceList("nodeId", "method", "url"),
		},
		{
			Path:      "workflow triggers",
			Example:   `kilasflow workflow triggers "$WORKFLOW_ID"`,
			Operation: "list-workflow-triggers",
			Summary:   "list how the triggers that poll a service or hold a connection open are doing, and why one does not work",
			Args:      []Arg{arg("workflow id")},
			Run:       runWorkflowTriggers,
			Human:     humanResourceList("nodeId", "state", "problem"),
		},
		{
			Path:      "workflow listen",
			Example:   `kilasflow workflow listen "$WEBHOOK_WORKFLOW_ID" "$NODE_ID"`,
			Operation: "listen-for-webhook-request",
			Summary: "let a webhook trigger of a workflow that is not active take one real request, without running anything " +
				"(`--wait` to stay until it comes, `--seconds`, `--restart` for another one)",
			Args:  []Arg{arg("workflow id"), arg("node id")},
			Flags: registerListenFlags,
			Run:   runWorkflowListen,
		},
		{
			Path:      "workflow listen-status",
			Example:   `kilasflow workflow listen-status "$WEBHOOK_WORKFLOW_ID" "$NODE_ID"`,
			Operation: "get-webhook-listen",
			Summary:   "say whether the trigger still waits for its test request, and print the request once it came",
			Args:      []Arg{arg("workflow id"), arg("node id")},
			Run:       runWorkflowListenStatus,
		},
		{
			Path:      "workflow listen-stop",
			Example:   `kilasflow workflow listen-stop "$WEBHOOK_WORKFLOW_ID" "$NODE_ID"`,
			Operation: "stop-webhook-listen",
			Summary:   "stop waiting for a test request, and delete the one that came",
			Args:      []Arg{arg("workflow id"), arg("node id")},
			Run:       runWorkflowListenStop,
		},
	}
}

// workflowUpdateFlags carry the edited document and the revision it was edited
// from.
type workflowUpdateFlags struct {
	file        string
	baseVersion string
}

// registerWorkflowUpdateFlags attaches --file and --base-version.
func registerWorkflowUpdateFlags(fs *flag.FlagSet) any {
	flags := &workflowUpdateFlags{}
	fs.StringVar(&flags.file, "file", "", "workflow document to save: a path, or - for stdin")
	fs.StringVar(&flags.baseVersion, "base-version", "",
		"revision the edit was made from: the save is refused when a newer one exists (default: the revision the document was read with, when it names one)")

	return flags
}

// reasonFlag carries why a revision was restored or published.
type reasonFlag struct {
	reason string
}

// registerReasonFlag attaches --reason.
func registerReasonFlag(fs *flag.FlagSet) any {
	flags := &reasonFlag{}
	fs.StringVar(&flags.reason, "reason", "", "why, recorded in the workflow's publish audit trail")

	return flags
}

// runWorkflowUpdate appends a revision.
//
// The document may be the whole answer `workflow get` printed, and then the
// revision that answer was read at goes along as If-Match: a workflow somebody
// saved in the meantime answers 409 instead of being overwritten by an edit of
// something older.
func runWorkflowUpdate(ctx *Context, args []string) error {
	id, err := requireOneID(args, "workflow id")
	if err != nil {
		return err
	}
	flags, err := verbFlags[workflowUpdateFlags](ctx)
	if err != nil {
		return err
	}
	if strings.TrimSpace(flags.file) == "" {
		return usageError("no document: pass --file <path>, or --file - to read it from stdin")
	}
	raw, err := readDocument(ctx.Env.localFS(), flags.file, ctx.Env.Stdin)
	if err != nil {
		return err
	}
	source, err := workflowDocumentOf(raw)
	if err != nil {
		return err
	}
	ctx.warnAbout(source)
	if source.workflowID != "" && source.workflowID != id {
		return usageError("the file is what `kilasflow workflow get` printed for %s, not for %s: to save its document over another "+
			"workflow, pass the document on its own", source.workflowID, id)
	}

	base := strings.TrimSpace(flags.baseVersion)
	if base == "" {
		base = source.versionID
	}
	var header http.Header
	if base != "" {
		header = http.Header{"If-Match": []string{base}}
	}

	if err := ctx.send(apiRequest{
		method: http.MethodPut, path: apiPathOf("workflows", id), header: header, body: source.document,
	}, id); err != nil {
		return err
	}
	ctx.Primary = latestVersionID(ctx.Data, id)

	return nil
}

// runWorkflowRestore appends a revision carrying an older one's document.
func runWorkflowRestore(ctx *Context, args []string) error {
	id, err := sendRevisionAction(ctx, args, "restore")
	if err != nil {
		return err
	}
	ctx.Primary = latestVersionID(ctx.Data, id)

	return nil
}

// runWorkflowPublish pins one revision as the active one.
func runWorkflowPublish(ctx *Context, args []string) error {
	_, err := sendRevisionAction(ctx, args, "publish")

	return err
}

// sendRevisionAction posts to one of a revision's two actions.
func sendRevisionAction(ctx *Context, args []string, action string) (string, error) {
	id, versionID, err := requireTwoIDs(args, "workflow id", "revision id")
	if err != nil {
		return "", err
	}
	flags, err := verbFlags[reasonFlag](ctx)
	if err != nil {
		return "", err
	}

	var body []byte
	if reason := strings.TrimSpace(flags.reason); reason != "" {
		if body, err = json.Marshal(map[string]string{"reason": reason}); err != nil {
			return "", err
		}
	}

	return id, ctx.send(apiRequest{
		method: http.MethodPost, path: apiPathOf("workflows", id, "versions", versionID, action), body: body,
	}, id)
}

// runWorkflowWebhooks lists the addresses of a workflow's webhook triggers.
//
// The server mints a trigger's opaque route the first time it is asked for and
// answers the same one ever after, so the call is a read a caller may repeat:
// it publishes nothing, because the address answers only while the workflow is
// active.
func runWorkflowWebhooks(ctx *Context, args []string) error {
	id, err := requireOneID(args, "workflow id")
	if err != nil {
		return err
	}
	list, err := ctx.listPage(apiPathOf("workflows", id, "webhooks"), nil)
	if err != nil {
		return err
	}

	return listPageResultField(ctx, list, "url")
}

// runWorkflowTriggers lists how the triggers of an active workflow that ask a
// service for work, or wait for it there, are doing.
func runWorkflowTriggers(ctx *Context, args []string) error {
	id, err := requireOneID(args, "workflow id")
	if err != nil {
		return err
	}
	list, err := ctx.listPage(apiPathOf("workflows", id, "triggers"), nil)
	if err != nil {
		return err
	}

	return listPageResultField(ctx, list, "nodeId")
}

// latestVersionID is the revision a save created, which is what the next step
// takes: a run pinned to it, a publish, or the next edit's --base-version.
func latestVersionID(data any, fallback string) string {
	raw, ok := data.(json.RawMessage)
	if !ok {
		return fallback
	}
	var resource struct {
		LatestVersion struct {
			ID string `json:"id"`
		} `json:"latestVersion"`
	}
	if json.Unmarshal(raw, &resource) != nil || resource.LatestVersion.ID == "" {
		return fallback
	}

	return resource.LatestVersion.ID
}

// workflowDocument is a document a caller gave a verb, and where it came from
// when it said so.
type workflowDocument struct {
	document []byte
	// workflowID and versionID name the workflow and the revision the document
	// was read from. Both are empty for a document given on its own.
	workflowID string
	versionID  string
	// warning is what the caller should hear about the file, or empty.
	warning string
}

// workflowDocumentOf finds the workflow document in what a caller read back.
//
// An agent edits what the CLI printed, and the CLI prints a document in four
// shapes: on its own, inside a revision (`workflow get-version`), inside a
// workflow (`workflow get`, under latestVersion), and inside the envelope
// around either. The write operations take the document alone, so each shape is
// unwrapped here rather than left for every caller to know to do. A document
// that carries nothing to drop is sent byte for byte as it was read.
func workflowDocumentOf(raw []byte) (workflowDocument, error) {
	members := jsonMembers(raw)
	if data := jsonMembers(members["data"]); data != nil && members["ok"] != nil {
		raw, members = members["data"], data
	}

	source := workflowDocument{}
	name, named := members["name"]
	wrapped := false
	if latest := jsonMembers(members["latestVersion"]); latest != nil {
		source.workflowID = fieldValue(raw, "id")
		wrapped = true
		raw, members = members["latestVersion"], latest
	}
	if document := jsonMembers(members["document"]); document != nil && members["nodes"] == nil {
		if source.workflowID == "" {
			source.workflowID = fieldValue(raw, "workflowId")
		}
		if source.workflowID != "" {
			source.versionID = fieldValue(raw, "id")
		}
		raw, members = members["document"], document
	}

	// The workflow's name is the document's, printed twice, and only the
	// document's is saved. The file cannot say which of the two was edited, so
	// the caller is told which one counted.
	if saved := jsonText(members["name"]); wrapped && named && jsonText(name) != saved {
		source.warning = fmt.Sprintf("the file names the workflow %q outside its document and %q inside it: "+
			"the document's name is the one used", jsonText(name), saved)
	}

	source.document = raw
	if _, carriesID := members["id"]; carriesID {
		// The write schema refuses the id as server-owned: the workflow a
		// request acts on is the one its path names (BUG-6gkd12).
		delete(members, "id")
		encoded, err := json.Marshal(members)
		if err != nil {
			return workflowDocument{}, usageError("could not render the workflow document: %v", err)
		}
		source.document = encoded
	}

	return source, nil
}

// jsonMembers is a JSON object's members, or nil for anything else.
func jsonMembers(raw json.RawMessage) map[string]json.RawMessage {
	var members map[string]json.RawMessage
	if len(raw) == 0 || json.Unmarshal(raw, &members) != nil {
		return nil
	}

	return members
}

// jsonText is a JSON string's text, or "" for anything else.
func jsonText(raw json.RawMessage) string {
	var text string
	_ = json.Unmarshal(raw, &text)

	return text
}

// readWorkflowDocument reads a workflow document for a verb that sends one, in
// any shape workflowDocumentOf unwraps.
func (ctx *Context) readWorkflowDocument(path string) ([]byte, error) {
	raw, err := readDocument(ctx.Env.localFS(), path, ctx.Env.Stdin)
	if err != nil {
		return nil, err
	}
	source, err := workflowDocumentOf(raw)
	if err != nil {
		return nil, err
	}

	ctx.warnAbout(source)

	return source.document, nil
}

// warnAbout tells the caller what a document's file left open.
func (ctx *Context) warnAbout(source workflowDocument) {
	if source.warning != "" {
		ctx.warn("%s", source.warning)
	}
}

package cli

import (
	"encoding/json"
	"flag"
	"net/http"
	"strings"
)

// workflowDocumentVerbs are the workflow verbs around a document rather than
// its revisions: running one without saving it, translating pasted n8n nodes,
// and reading or writing what a host keeps beside a workflow.
//
// None is guarded. A draft run needs the same scopes as a save and a run
// together, a conversion saves nothing, and metadata is the host's own labels,
// which change nothing a workflow does; the server refuses a scoped token that
// tries to set them.
func workflowDocumentVerbs() []Verb {
	return []Verb{
		{
			Path:      "workflow run-draft",
			NotBlank:  []string{"trigger", "destination-node", "destination-mode"},
			Example:   `kilasflow workflow run-draft "$WORKFLOW_ID" --file patch.json --wait`,
			Operation: "run-workflow-draft",
			Summary:   "run a document as this workflow without saving it (`--file <path>|-`, `--wait` to watch it finish)",
			Args:      []Arg{arg("workflow id")},
			Flags:     registerRunDraftFlags,
			Choices:   map[string]Choice{"destination-mode": choice("inclusive", "exclusive")},
			Run:       runWorkflowDraft,
			Human:     humanExecution,
		},
		{
			Path:      "workflow convert",
			Example:   `kilasflow workflow convert --file n8n.json`,
			Operation: "convert-workflow-fragment",
			Summary:   "translate n8n nodes or a whole n8n export into canonical nodes and connections, saving nothing (`--file <path>|-`)",
			Flags:     registerConvertFlags,
			Run:       runWorkflowConvert,
			Human:     printResponse,
		},
		{
			Path:      "workflow contract",
			Example:   `kilasflow workflow contract "$WORKFLOW_ID"`,
			Operation: "get-workflow-contract",
			Summary:   "read the input and output schemas a workflow declares to its callers",
			Args:      []Arg{arg("workflow id")},
			Run:       runWorkflowContract,
			Human:     printResponse,
		},
		{
			Path:      "workflow set-metadata",
			Example:   `kilasflow workflow set-metadata "$WORKFLOW_ID" --metadata '{"folder":"billing"}'`,
			Operation: "set-workflow-metadata",
			Summary:   "replace a workflow's host metadata, the labels your own system keeps on it (`--metadata`)",
			Args:      []Arg{arg("workflow id")},
			Flags:     registerMetadataFlags,
			Run:       runWorkflowSetMetadata,
			Human:     humanWorkflowResource,
		},
	}
}

// runDraftFlags are the run verb's parameters, with the document in place of
// the revision, and how far to run it.
type runDraftFlags struct {
	runFlags
	file            string
	destination     string
	destinationMode string
	test            bool
}

// registerRunDraftFlags attaches the draft run's parameters.
func registerRunDraftFlags(fs *flag.FlagSet) any {
	flags := &runDraftFlags{}
	fs.StringVar(&flags.file, "file", "", "workflow document to run: a path, or - for stdin")
	fs.StringVar(&flags.input, "input", "", "manual-run input: a JSON object, or @<file>")
	fs.StringVar(&flags.inputFile, "input-file", "", "read the input from a file, or - for stdin")
	fs.StringVar(&flags.trigger, "trigger", "", "trigger node to start from; omit to run every trigger")
	fs.StringVar(&flags.destination, "destination-node", "", "run only up to this node; without --input and --trigger it starts as the last manual run did")
	fs.StringVar(&flags.destinationMode, "destination-mode", "", "with --destination-node: inclusive (the default) runs that node, exclusive stops before it")
	fs.BoolVar(&flags.test, "test", false, "mark the run as a test run")
	fs.BoolVar(&flags.wait, "wait", false, "watch the run until it reaches a terminal state")
	durationFlag(fs, &flags.poll, "poll", runPollDefault, "how often to read a waited-for execution back")

	return flags
}

// runWorkflowDraft queues a document as a manual run of a workflow, and waits
// for it when asked, the way `run` does.
func runWorkflowDraft(ctx *Context, args []string) error {
	id, err := requireOneID(args, "workflow id")
	if err != nil {
		return err
	}
	flags, err := verbFlags[runDraftFlags](ctx)
	if err != nil {
		return err
	}
	if strings.TrimSpace(flags.file) == "" {
		return usageError("no document: pass --file <path>, or --file - to read it from stdin")
	}
	if strings.TrimSpace(flags.file) == "-" && strings.TrimSpace(flags.inputFile) == "-" {
		return usageError("--file and --input-file cannot both read stdin")
	}
	mode, destination := strings.TrimSpace(flags.destinationMode), strings.TrimSpace(flags.destination)
	if mode != "" && destination == "" {
		return usageError("--destination-mode says how to treat --destination-node: pass that too")
	}

	document, err := ctx.readWorkflowDocument(flags.file)
	if err != nil {
		return err
	}
	input, err := flags.inputJSON(ctx)
	if err != nil {
		return err
	}
	body, err := json.Marshal(struct {
		Document          json.RawMessage `json:"document"`
		Input             json.RawMessage `json:"input,omitempty"`
		TriggerNodeID     string          `json:"triggerNodeId,omitempty"`
		DestinationNodeID string          `json:"destinationNodeId,omitempty"`
		DestinationMode   string          `json:"destinationMode,omitempty"`
		Test              bool            `json:"test,omitempty"`
	}{document, input, strings.TrimSpace(flags.trigger), destination, mode, flags.test})
	if err != nil {
		return usageError("could not render the run request: %v", err)
	}

	if err := ctx.send(apiRequest{method: http.MethodPost, path: apiPathOf("workflows", id, "run-draft"), body: body}, ""); err != nil {
		return err
	}
	if !flags.wait {
		return nil
	}

	return waitForRun(ctx, &flags.runFlags, ctx.Primary)
}

// convertFlags carry the n8n JSON to translate.
type convertFlags struct {
	file      string
	workflows *pairFlags
}

// registerConvertFlags attaches --file and --workflow.
func registerConvertFlags(fs *flag.FlagSet) any {
	flags := &convertFlags{workflows: newPairFlags()}
	fs.StringVar(&flags.file, "file", "", "n8n JSON to translate: a path, or - for stdin")
	fs.Var(flags.workflows, "workflow", "replace one n8n workflow id with a KilasFlow one in Execute Workflow nodes, as n8nId=workflowId (repeatable)")

	return flags
}

// runWorkflowConvert translates n8n JSON, wrapped for the operation the way
// `workflow import` wraps an export.
func runWorkflowConvert(ctx *Context, args []string) error {
	if err := refusePositional(args, "workflow convert"); err != nil {
		return err
	}
	flags, err := verbFlags[convertFlags](ctx)
	if err != nil {
		return err
	}
	if strings.TrimSpace(flags.file) == "" {
		return usageError("no document: pass --file <path>, or --file - to read it from stdin")
	}
	document, err := readDocument(ctx.Env.localFS(), flags.file, ctx.Env.Stdin)
	if err != nil {
		return err
	}
	body, err := json.Marshal(struct {
		Format      string            `json:"format"`
		Workflow    json.RawMessage   `json:"workflow"`
		WorkflowIDs map[string]string `json:"workflowIds,omitempty"`
	}{"n8n", document, flags.workflows.first()})
	if err != nil {
		return usageError("could not render the convert request: %v", err)
	}

	return ctx.send(apiRequest{method: http.MethodPost, path: "/workflows/convert", body: body}, "")
}

// runWorkflowContract reads what a workflow declares to its callers.
func runWorkflowContract(ctx *Context, args []string) error {
	id, err := requireOneID(args, "workflow id")
	if err != nil {
		return err
	}

	return ctx.send(apiRequest{method: http.MethodGet, path: apiPathOf("workflows", id, "contract")}, id)
}

// metadataFlags carry the whole metadata object.
type metadataFlags struct{ metadata string }

// registerMetadataFlags attaches --metadata.
func registerMetadataFlags(fs *flag.FlagSet) any {
	flags := &metadataFlags{}
	fs.StringVar(&flags.metadata, "metadata", "", "the whole metadata as a JSON object of strings, @<file>, or - for stdin; a key it leaves out is removed, and {} clears it")

	return flags
}

// runWorkflowSetMetadata replaces a workflow's host metadata.
func runWorkflowSetMetadata(ctx *Context, args []string) error {
	id, err := requireOneID(args, "workflow id")
	if err != nil {
		return err
	}
	flags, err := verbFlags[metadataFlags](ctx)
	if err != nil {
		return err
	}
	metadata, err := ctx.jsonObjectFlag("metadata", flags.metadata)
	if err != nil {
		return err
	}
	body, err := json.Marshal(map[string]json.RawMessage{"metadata": metadata})
	if err != nil {
		return usageError("could not render the metadata request: %v", err)
	}

	return ctx.send(apiRequest{method: http.MethodPut, path: apiPathOf("workflows", id, "metadata"), body: body}, id)
}

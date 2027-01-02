// The MCP adapter: `kilasflow mcp serve` publishes this binary's command tree
// as Model Context Protocol tools over stdio.
//
// Design §6 is the contract, and it is short: tools map to CLI verbs, a tool's
// description comes from the verb's own summary and from the skills bundle, and
// a guarded verb becomes a tool that needs `confirm: true` where the CLI needs
// `--yes`. The escape hatch (`api`) is the one exception that proves it: it is
// not itself guarded, but an operation id a guarded verb wraps asks its own
// tool for `confirm: true` exactly the same way (BUG-r1m83f), so `api` also
// publishes the property and is always annotated destructive — the id is not
// known until the call is made. Everything below follows from the command tree
// being the only definition of what this binary can do:
//
//   - one tool per verb, named after the verb's path, generated once at startup;
//   - a tool's properties are the verb's own flags — read back out of the
//     FlagSet the verb's Flags function registered, so a flag added to a verb
//     appears as a property with no second list to update — and the positional
//     arguments the verb declares (Verb.Args);
//   - a tool call is turned back into argv and dispatched through run(), so it
//     resolves to the same Verb the CLI dispatches, with the same guard, the
//     same configuration chain and the same envelope;
//   - `confirm: true` adds `--yes` and nothing else does: without it the CLI's
//     own guard refuses with `confirmation_required`, which stays the single
//     implementation of that refusal;
//   - a tool's answer is the CLI's own JSON envelope, verbatim, so an agent
//     reads one output contract whether it drove the CLI or the protocol.
//
// It is a verb of this binary rather than a second executable, so the shipped
// image carries one command (design §4.1 and §6).
//
// What the schema says beyond the flags (FEAT-0hdfzd): every tool carries the
// MCP annotations — readOnlyHint, destructiveHint, idempotentHint — derived from
// what the verb does (verb_effects.go), so a client can auto-approve a read and
// flag a write; a flag with a closed set of values publishes it as an enum; a
// verb that sends a document takes it inline as `document` beside `file`, so a
// client that cannot write to this server's disk can still create something;
// and a verb that changes this machine's files rather than the server's asks for
// `confirm` too, because a model deciding to delete a token file is not the
// person typing `auth logout`. `auth login` is not a tool at all: it stores a
// token, and the token a tool call uses is the one this server was started
// with.
//
// Deliberately not here: the `initialize`-less modern protocol revisions (see
// internal/mcp), and the global flags — --url, --token, --config and the rest
// are how the server was started, not something a tool call gets to change.
package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/kilaslab/kilas-flow/internal/mcp"
	"github.com/kilaslab/kilas-flow/internal/skills"
)

// mcpServeVerb is the verb's path, spelled once: it is both a registered verb
// and a name the adapter must not publish as a tool.
const mcpServeVerb = "mcp serve"

// mcpServerModes are the verbs that are not tools: the two ways this process
// runs as a server rather than as a client of one. Publishing them would offer a
// caller the server's own boot path, and `mcp serve` inside a tool call would
// nest a protocol loop inside the protocol.
var mcpServerModes = map[string]bool{ServeVerb: true, mcpServeVerb: true}

// mcpWithheldVerbs are verbs this adapter does not publish, with the sentence a
// call naming one is refused with.
//
// `auth login` validates a token and writes it into the CLI's configuration
// file. Over MCP that is a model writing a credential to this machine's disk,
// and it would not even take effect: every tool call uses the credential this
// server resolved when it started. A person stores a token from a terminal.
//
// `pack install` and `pack uninstall` decide which third-party code runs for
// every tenant of a deployment. What makes an install safe is a person reading
// the manifest and approving its digest, and a tool call has no such person in
// it: `confirm: true` is a value a model writes, and a model that has read a
// hostile page or pack README can be talked into writing it. So neither is a
// tool over stdio, where the machine is the client's own, nor over HTTP, where
// it is not. An agent prepares the command, `pack validate` and `pack list`
// included, and the operator runs it.
//
// `credential import-n8n` reads a file with every secret of an n8n server in it. What
// it prints holds none of them, and a model that is asked to run it is a model that was
// told where the file is.
var mcpWithheldVerbs = map[string]string{
	"pack install": "it puts third-party code in front of every tenant, so a person runs it: `kilasflow pack install <directory>` " +
		"in a terminal on the server's machine; pack_validate checks the directory first",
	"pack uninstall": "it takes node types away from every tenant, so a person runs it: `kilasflow pack uninstall <name>` " +
		"in a terminal on the server's machine",
	"credential import-n8n": "its file holds every secret of an n8n server, which a model has no need to touch, so a person runs it: " +
		"`kilasflow credential import-n8n --file <path>` in a terminal; credential_list then shows what is there",
	"auth login": "storing a token is done from a terminal: run `kilasflow auth login` there, or start this server " +
		"with KILASFLOW_TOKEN set; every tool call uses the credential this server was started with",
}

// mcpLocalRefusals are the sentences a tool that changes this machine's files
// is refused with when the call carries no confirm. Each local mutator in
// verb_effects.go has one; a test holds the two together.
var mcpLocalRefusals = map[string]string{
	"auth logout":    "deletes the token stored in the CLI's configuration file on the machine this server runs on",
	"skills install": "writes the skills bundle into a directory on the machine this server runs on, and with force overwrites files there",
}

// mcpInstructions is what the client shows the model beside the tool list. It
// says the three things a model cannot read off a schema: where the credential
// comes from, what a result is, and what `confirm` means.
const mcpInstructions = `Every tool is one verb of the kilasflow command line: its arguments are that verb's own ` +
	`flags and positional arguments, and a call runs the same command the CLI would. A result is the CLI's own ` +
	`JSON envelope, {"ok":true,"data":…} or {"ok":false,"error":{"code":…,"message":…}}, with isError set when the ` +
	`command failed. The endpoint and credential are the environment this server was started with, not tool ` +
	`arguments. A tool whose description says Guarded publishes, destroys or stores something a user has to decide: ` +
	`pass confirm: true only on an explicit instruction from the user. A tool that writes takes skills_used: name ` +
	`the skills you read before the call. Read the skill a tool's description names before using it.`

// mcpVerbs is the adapter's own verb.
func mcpVerbs() []Verb {
	return []Verb{
		{
			Path:    mcpServeVerb,
			Example: "kilasflow mcp serve",
			Summary: "serve the Model Context Protocol on stdin and stdout, or over HTTP with --http, one tool per verb",
			Flags:   registerMCPServeFlags,
			Choices: map[string]Choice{"tools": choice(mcpToolsAll, mcpToolsAgent)},
			Run:     runMCPServe,
		},
	}
}

// runMCPServe answers MCP requests on the process's own stdin and stdout, or
// over HTTP when --http names an address.
//
// Over stdio the protocol owns stdout: the frames are the output, so the CLI
// writes no envelope over them and reports a failure on stderr instead, which is
// what ctx.Streamed asks for.
func runMCPServe(ctx *Context, args []string) error {
	if err := refusePositional(args, mcpServeVerb); err != nil {
		return err
	}

	flags, _ := ctx.VerbFlags.(*mcpServeFlags)
	if flags == nil {
		flags = &mcpServeFlags{}
	}
	if flags.tools != "" && flags.tools != mcpToolsAll && flags.tools != mcpToolsAgent {
		return usageError("--tools takes %s or %s", mcpToolsAll, mcpToolsAgent)
	}
	if flags.http == "" {
		if err := flags.checkStdioFlags(ctx.Flags.wasProvided); err != nil {
			return err
		}
	}

	handler, err := newMCPHandler(ctx)
	if err == nil && flags.tools == mcpToolsAgent {
		handler.agent = true
		handler.catalogue, err = handler.catalogue.forAgents()
	}
	if err != nil {
		return &ExitError{Code: ExitFailure, ErrCode: "mcp_catalogue", Message: mcpServeVerb + ": " + err.Error()}
	}

	if flags.http != "" {
		return runMCPServeHTTP(ctx, handler, flags)
	}

	ctx.Streamed = true

	if err := mcp.NewServer(handler.info(), handler).Serve(stdin(ctx.Env), stdout(ctx.Env)); err != nil {
		return &ExitError{Code: ExitFailure, ErrCode: "mcp_transport", Message: mcpServeVerb + ": " + err.Error()}
	}

	return nil
}

// stdin is the reader the protocol reads, with the same discard fallback stdout
// has, so a caller that only wants the exit code supplies neither.
func stdin(env Env) io.Reader {
	if env.Stdin == nil {
		return strings.NewReader("")
	}

	return env.Stdin
}

// mcpHandler answers the protocol with the command tree.
type mcpHandler struct {
	// catalogue is the command tree as tools, generated once: a tools/list is
	// the same list every time, and a call resolves through the same index.
	catalogue *mcpCatalogue
	// forward is what every tool call inherits from this server's own command
	// line: the JSON output mode, so a result is always an envelope, and the
	// deadline the operator gave this server.
	forward []string
	// getenv resolves the configuration chain for a tool call. It answers the
	// two variables the server itself resolved, so the operator configures an
	// endpoint and a credential once, at launch, and a tool call cannot change
	// either — nor put a token in its arguments, where a client would keep it.
	getenv func(string) string
	// log is where the adapter's own diagnostics go: never stdout, which is
	// the protocol's. It is nil unless the operator asked for --verbose.
	log io.Writer
	// version is the binary version a tool call reports, so `version` answers
	// with the same number the CLI would.
	version string
	// paths is how this server treats an argument that names a file: the
	// caller's own over stdio, refused or confined over HTTP (mcp_paths.go).
	paths mcpPaths
	// files is where a tool call opens the paths its arguments name: nil, the
	// operating system, over stdio; deniedFiles or rootedFiles over HTTP.
	files localFiles
	// agent marks a server that publishes the agent set (mcp_agent.go), whose
	// answers are cut to what the next step needs.
	agent bool
	// ctx, http and editor are how the server itself answers a caller at /mcp:
	// what ends a call, what carries it to the API in this process, and where a
	// person opens this server. All are zero for the command line's own server.
	ctx    context.Context
	http   *http.Client
	editor string
	// timeout bounds a call of an agent, and maxAnswer is Client.MaxAnswer.
	timeout   time.Duration
	maxAnswer int64
}

// newMCPHandler generates the tool list and the dispatch index for one run of
// `mcp serve`.
func newMCPHandler(ctx *Context) (*mcpHandler, error) {
	catalogue, err := buildMCPCatalogue(registry())
	if err != nil {
		return nil, err
	}

	handler := &mcpHandler{
		catalogue: catalogue,
		forward:   []string{"--json", "--timeout", ctx.Flags.Timeout.String()},
		getenv:    serverGetenv(ctx),
		version:   ctx.Env.Version,
	}
	if ctx.Flags.Verbose {
		handler.log = stderr(ctx.Env)
	}

	return handler, nil
}

// info is what the server reports about itself in the initialize answer.
func (h *mcpHandler) info() mcp.Info {
	instructions := mcpInstructions + mcpHTTPInstructions[h.paths]
	if h.agent {
		instructions = mcpAgentInstructions
	}

	return mcp.Info{Name: "kilasflow", Title: "KilasFlow", Version: h.version, Instructions: instructions}
}

// Tools is the tool list tools/list publishes.
func (h *mcpHandler) Tools() []mcp.Tool { return h.catalogue.descriptors }

// serverGetenv pins every tool call to the configuration this server resolved
// at launch.
//
// The chain a verb walks is --url/--token, then KILASFLOW_URL/KILASFLOW_TOKEN,
// then the configuration file; answering those two variables with the values
// this process already resolved is what makes `kilasflow mcp serve --url …` and
// a KILASFLOW_URL in the environment mean the same thing to a tool call as they
// do to the command that started the server. A token travels in a closure
// rather than in each call's argv, which is where the CLI's own documentation
// asks it not to be.
func serverGetenv(ctx *Context) func(string) string {
	base, token := "", ""
	if ctx.Client != nil {
		base, token = ctx.Client.BaseURL, ctx.Client.Token
	}

	return func(name string) string {
		switch name {
		case envURLVar:
			return base
		case envTokenVar:
			return token
		default:
			return getenv(ctx.Env, name)
		}
	}
}

// Call runs one tool: the arguments become the arguments of the verb the tool
// names, and the invocation goes through run(), the same entry point the
// process's own command line uses.
func (h *mcpHandler) Call(name string, arguments map[string]any) (mcp.Result, error) {
	tool, known := h.catalogue.byName[name]
	if !known {
		if reason, withheld := h.catalogue.withheld[name]; withheld {
			return mcp.Result{}, mcp.BadParamsf("%s is not an MCP tool: %s", name, reason)
		}
		// A name from before tool names lost their hyphens
		// (`workflow_get-version`) is answered with the name it has now, so a
		// client configured with the old one learns what to change instead of
		// being told the tool does not exist. The renamed tool is not run: an
		// old name stays refused, so no caller relies on it.
		if renamed, exists := h.catalogue.byName[mcpToolName(name)]; exists {
			return mcp.Result{}, mcp.BadParamsf("%s is now called %s: MCP tool names use underscores only", name, renamed.name)
		}

		return mcp.Result{}, mcp.ErrUnknownTool
	}

	if h.paths == mcpPathsRefused {
		if refusal, refused := tool.pathRefusal(arguments); refused {
			return refusal, nil
		}
	}

	call, err := tool.argv(arguments, h.forward)
	if err != nil {
		return mcp.Result{}, err
	}

	if refusal, local := mcpLocalRefusals[tool.verb.Path]; local && !call.confirmed && !call.dryRun {
		return localRefusal(tool.verb, refusal), nil
	}

	var out, errOut bytes.Buffer

	// A verb that reads standard input would consume the protocol's: the
	// reader refuses instead of swallowing the next request. An inline
	// document is the one thing a call may hand the verb that way, and it is
	// handed over in memory, so a credential sent inline is never written to
	// this machine's disk.
	var input io.Reader = mcpStdin{pathsRefused: h.paths == mcpPathsRefused}
	if call.stdin != nil {
		input = bytes.NewReader(call.stdin)
	}

	env := Env{
		Args:    call.argv,
		Stdin:   input,
		Stdout:  &out,
		Stderr:  &errOut,
		Getenv:  h.getenv,
		TTY:     false,
		Version: h.version,
		files:   h.files,
		overMCP: true,
		agent:   h.agent,
		ctx:     h.ctx,
		http:    h.http,
		editor:  h.editor,

		maxAnswer: h.maxAnswer,
	}
	if h.ctx != nil && h.timeout > 0 {
		// A run that is waited for ends by itself at h.timeout and says how to
		// go on. This is for every other call.
		bounded, cancel := context.WithTimeout(h.ctx, h.timeout+2*time.Second)
		defer cancel()
		env.ctx = bounded
	}

	code, _ := run(registry(), env)

	if h.log != nil {
		fmt.Fprintf(h.log, "kilasflow mcp: tools/call %s exit %d\n", name, code)
		if errOut.Len() > 0 {
			_, _ = h.log.Write(errOut.Bytes())
		}
	}

	// A verb writes its envelope to stdout, and a verb that streams writes its
	// payload there instead: both are what the caller should read. A verb that
	// failed before it wrote anything (a usage error is written to stderr in
	// the non-JSON modes) is reported from stderr rather than as an empty
	// result.
	text := out.String()
	if text == "" {
		text = errOut.String()
	}
	if h.agent {
		text = h.cutAnswer(tool.verb.Path, text)
	}

	return mcp.Text(text, code != ExitOK), nil
}

// localRefusal answers a tool call that would change this machine's files
// without confirm: the same envelope, code and exit a guarded verb refuses
// with, so an agent handles both refusals with one rule.
//
// The message names confirm rather than --yes, as every failure a tool answers
// with does (mcpWording): a tool caller has no command line to add a flag to.
func localRefusal(verb Verb, refusal string) mcp.Result {
	var out bytes.Buffer

	writeEnvelope(&out, Envelope{
		OK: false,
		Error: &ErrorEnvelope{
			Code:    confirmationCode,
			Message: verb.Path + " " + refusal + "; " + mcpConfirmNext,
		},
		Meta: Meta{Operation: verb.Path},
	})

	return mcp.Text(out.String(), true)
}

// mcpStdin refuses a verb that tries to read the process's standard input.
//
// On `mcp serve` that stream is the protocol's: a verb reading it would swallow
// the next request and answer with nothing. The failure names the way out, so an
// agent that asked for `--file -` learns to pass a path — or, over an HTTP
// server that refuses paths, learns that inline is the one way.
type mcpStdin struct {
	pathsRefused bool
}

// Read implements io.Reader by refusing.
func (stdin mcpStdin) Read([]byte) (int, error) {
	if stdin.pathsRefused {
		return 0, errors.New("standard input is not available to a tool call: pass the content inline instead of -")
	}

	return 0, errors.New("standard input is the MCP transport here: pass the content inline, or a file path, instead of -")
}

// mcpCatalogue is the command tree as tools: the descriptors tools/list
// publishes and the index a tools/call resolves through.
type mcpCatalogue struct {
	descriptors []mcp.Tool
	byName      map[string]*mcpTool
	// withheld are the tool names of verbs this adapter does not publish,
	// with the reason a call naming one is told.
	withheld map[string]string
}

// mcpTool is one verb as a tool: what the protocol publishes, and what turning
// a call back into argv needs.
type mcpTool struct {
	name string
	verb Verb
	// args are the verb's positional arguments, in the order the verb takes
	// them.
	args []mcpArg
	// flags are the verb's own flags, in name order.
	flags []mcpFlag
	// skills are the bundle's skills that teach this verb, in name order.
	skills []string
	// schema is the input schema tools/list publishes.
	schema map[string]any
	// document is set on a verb that sends a document from --file: the tool
	// also takes the document inline, as this property.
	document bool
	// only are the properties a narrowed tool takes, nil when it takes every
	// one its verb has.
	only map[string]any
	// confirmable is a tool that publishes confirm: a guarded verb, the
	// escape hatch, or a verb that changes this machine's files.
	confirmable bool
}

// mcpDocumentProperty is the inline counterpart of a document verb's file.
const mcpDocumentProperty = "document"

// mcpCall is one tool call turned back into a command line.
type mcpCall struct {
	argv []string
	// stdin is the inline document, handed to the verb as --file -.
	stdin []byte
	// confirmed is the call's confirm: true.
	confirmed bool
	// dryRun is a call that set dry_run: true, which writes nothing and so
	// needs no confirm even from a tool that otherwise would.
	dryRun bool
}

// mcpArg is one positional argument as a schema property.
type mcpArg struct {
	property string
	name     string
	optional bool
}

// mcpFlag is one flag as a schema property.
type mcpFlag struct {
	property string
	name     string
	usage    string
	defValue string
	kind     mcpFlagKind
	// choice is the flag's closed set of values, when the verb declares one.
	choice *Choice
}

// mcpFlagKind is how a flag's value maps onto a JSON Schema type.
type mcpFlagKind int

const (
	mcpFlagString mcpFlagKind = iota
	mcpFlagBool
	mcpFlagInteger
	mcpFlagNumber
	mcpFlagDuration
	// mcpFlagList is a repeatable flag this adapter cannot type — a flag.Value
	// that is not a flag.Getter, which today is the escape hatch's name=value
	// flags and `exec list --status`. It is published as an array of strings,
	// one command-line occurrence per element, which is exactly what a
	// repeatable flag takes.
	mcpFlagList
)

// buildMCPCatalogue renders the command tree as tools.
//
// It refuses rather than guesses: a verb whose flag this adapter cannot describe
// as a JSON Schema property, or whose argument has no name a schema can use,
// ends the generation with the verb and the flag named. A tool that quietly
// dropped a flag would be a capability the CLI has and the protocol cannot
// reach, which is the drift this adapter exists to avoid.
func buildMCPCatalogue(verbs []Verb) (*mcpCatalogue, error) {
	globals := globalFlagNames()
	index, err := mcpSkillIndex()
	if err != nil {
		return nil, err
	}
	catalogue := &mcpCatalogue{
		descriptors: make([]mcp.Tool, 0, len(verbs)),
		byName:      make(map[string]*mcpTool, len(verbs)),
		withheld:    make(map[string]string, len(mcpWithheldVerbs)),
	}

	for _, verb := range verbs {
		if mcpServerModes[verb.Path] {
			continue
		}
		if reason, withheld := mcpWithheldVerbs[verb.Path]; withheld {
			catalogue.withheld[mcpToolName(verb.Path)] = reason

			continue
		}

		tool, err := mcpToolFor(verb, globals, index[verb.Path])
		if err != nil {
			return nil, err
		}
		if _, taken := catalogue.byName[tool.name]; taken {
			// Two paths that differ only by a space or a hyphen would collide
			// once both become underscores; refusing is cheaper than finding
			// out which one a client reached.
			return nil, fmt.Errorf("verb %q renders as tool %q, which another verb already has", verb.Path, tool.name)
		}

		catalogue.descriptors = append(catalogue.descriptors, tool.descriptor())
		catalogue.byName[tool.name] = tool
	}

	return catalogue, nil
}

// mcpToolFor renders one verb as a tool.
func mcpToolFor(verb Verb, globals map[string]bool, skillNames []string) (*mcpTool, error) {
	tool := &mcpTool{name: mcpToolName(verb.Path), verb: verb, skills: skillNames}

	properties := make(map[string]any, len(verb.Args)+8)
	required := make([]string, 0, len(verb.Args))

	for _, declared := range verb.Args {
		property := mcpProperty(declared.Name)
		if property == "" {
			return nil, fmt.Errorf("verb %q has an argument named %q, which no schema property can carry", verb.Path, declared.Name)
		}

		tool.args = append(tool.args, mcpArg{property: property, name: declared.Name, optional: declared.Optional})
		properties[property] = map[string]any{
			"type":        "string",
			"description": mcpArgDescription(declared.Name),
		}
		if !declared.Optional {
			required = append(required, property)
		}
	}

	flags, err := mcpFlagsFor(verb, globals)
	if err != nil {
		return nil, err
	}
	tool.flags = flags

	for _, flag := range flags {
		properties[flag.property] = flag.schema()

		if flag.name == "file" {
			// The document verbs read --file, and a path names a file on
			// the machine this server runs on, which a remote client cannot
			// write to. The document itself is accepted inline instead.
			tool.document = true
			properties[flag.property] = map[string]any{
				"type": "string",
				"description": "path to the document on the machine this MCP server runs on; " +
					"pass " + mcpDocumentProperty + " instead to send it inline",
			}
			properties[mcpDocumentProperty] = mcpDocumentSchema(verb, flag.usage, true)
		}
	}

	switch {
	case mcpLocalRefusals[verb.Path] != "":
		properties[mcpConfirmProperty] = map[string]any{
			"type": "boolean",
			"description": "confirms what the tool does — it " + mcpLocalRefusals[verb.Path] + ". " +
				"Pass it only on an explicit instruction from the user.",
		}
	case verb.Guarded:
		// Not required: the CLI's own guard is what refuses a call without
		// consent, and it has to be reachable for that refusal to be the one
		// an agent sees.
		properties[mcpConfirmProperty] = map[string]any{
			"type": "boolean",
			"description": "confirms what the verb does — " + verb.Refusal + ". " +
				"Pass it only on an explicit instruction from the user.",
		}
	case verb.Path == apiVerbPath:
		// The escape hatch is not itself guarded — most operations it reaches
		// need no confirmation — but an operation id that a guarded verb
		// wraps asks this tool's own confirm for the same consent that
		// verb's tool would (BUG-r1m83f), checked once the id is resolved.
		properties[mcpConfirmProperty] = map[string]any{
			"type": "boolean",
			"description": "confirms an operation id that a guarded verb wraps, exactly as that verb's own tool " +
				"would need confirm: true. Pass it only on an explicit instruction from the user. " +
				"Ignored for an operation id nothing guards.",
		}
	}

	_, tool.confirmable = properties[mcpConfirmProperty]

	schema := map[string]any{
		"type":                 "object",
		"properties":           properties,
		"additionalProperties": false,
	}
	if len(required) > 0 {
		schema["required"] = required
	}
	tool.schema = schema

	return tool, nil
}

// mcpConfirmProperty is the property a guarded tool carries.
const mcpConfirmProperty = "confirm"

// mcpFlagsFor reads a verb's own flags back out of the FlagSet its Flags
// function registers.
//
// Registering them is the only way to see them: a flag's type, its default and
// its usage sentence live in the FlagSet, and asking it is what keeps a flag
// added to a verb from needing a second description here. The global flags are
// dropped — they are the server's own configuration — and the verb's own are
// returned in name order, so the schema is stable between runs.
func mcpFlagsFor(verb Verb, globals map[string]bool) ([]mcpFlag, error) {
	set := flag.NewFlagSet(verb.Path, flag.ContinueOnError)
	set.SetOutput(io.Discard)
	registerVerbFlags(set, verb)

	for name := range verb.Choices {
		if set.Lookup(name) == nil {
			return nil, fmt.Errorf("verb %q declares choices for --%s, which it does not register", verb.Path, name)
		}
	}

	flags := make([]mcpFlag, 0, 8)
	var err error

	set.VisitAll(func(registered *flag.Flag) {
		if err != nil || globals[registered.Name] {
			return
		}

		property := mcpProperty(registered.Name)
		if property == "" {
			err = fmt.Errorf("verb %q has a flag named %q, which no schema property can carry", verb.Path, registered.Name)

			return
		}

		kind, known := mcpKindOf(registered.Value)
		if !known {
			err = fmt.Errorf("verb %q has a flag --%s this adapter cannot describe as a JSON Schema property", verb.Path, registered.Name)

			return
		}

		described := mcpFlag{
			property: property,
			name:     registered.Name,
			usage:    registered.Usage,
			defValue: registered.DefValue,
			kind:     kind,
		}
		if declared, has := verb.Choices[registered.Name]; has {
			described.choice = &declared
		}
		flags = append(flags, described)
	})
	if err != nil {
		return nil, err
	}

	// One usage sentence may name another flag of the verb, so they are
	// reworded once all of them are known.
	usages := make([]string, len(flags))
	for index, described := range flags {
		usages[index] = mcpWording(described.usage, flags)
	}
	for index, usage := range usages {
		flags[index].usage = usage
	}

	return flags, nil
}

// globalFlagNames returns the names registerGlobalFlags installs, asked of the
// function itself so the set cannot drift from it.
func globalFlagNames() map[string]bool {
	set := flag.NewFlagSet("globals", flag.ContinueOnError)
	set.SetOutput(io.Discard)
	registerGlobalFlags(set)

	names := make(map[string]bool, 8)
	set.VisitAll(func(registered *flag.Flag) { names[registered.Name] = true })

	return names
}

// mcpKindOf classifies a flag's value by what it holds, which is the only
// description the flag package gives.
//
// A flag.Value that is not a flag.Getter holds something this adapter cannot
// ask about, and the only thing it can say about itself is how it is written on
// a command line: it becomes a list of strings.
func mcpKindOf(value flag.Value) (mcpFlagKind, bool) {
	getter, ok := value.(flag.Getter)
	if !ok {
		return mcpFlagList, true
	}

	switch getter.Get().(type) {
	case bool:
		return mcpFlagBool, true
	case string:
		return mcpFlagString, true
	case int, int64, uint, uint64:
		return mcpFlagInteger, true
	case float64:
		return mcpFlagNumber, true
	case time.Duration:
		return mcpFlagDuration, true
	default:
		return 0, false
	}
}

// schema is the flag as a JSON Schema property.
func (f mcpFlag) schema() map[string]any {
	property := map[string]any{"description": f.usage}

	switch f.kind {
	case mcpFlagBool:
		property["type"] = "boolean"
	case mcpFlagInteger:
		property["type"] = "integer"
	case mcpFlagNumber:
		property["type"] = "number"
	case mcpFlagDuration:
		// The flag takes what time.ParseDuration takes, so the schema says
		// string rather than inventing a unit the CLI does not accept. The
		// usage (durationFlag) says how one is written; the backquotes in it
		// are for the usage text.
		property["type"] = "string"
		property["description"] = strings.ReplaceAll(f.usage, "`", "")
	case mcpFlagList:
		property["type"] = "array"
		items := map[string]any{"type": "string"}
		f.choice.constrain(items)
		property["items"] = items
	case mcpFlagString:
		property["type"] = "string"
		f.choice.constrain(property)
	}

	if value, ok := mcpDefault(f); ok {
		property["default"] = value
	}

	return property
}

// constrain writes a choice into a string schema: an enum for a closed set,
// and for a set that also takes any value after a prefix, the enum or a
// pattern — `dir:` followed by something — as alternatives.
func (c *Choice) constrain(schema map[string]any) {
	if c == nil || len(c.Values) == 0 {
		return
	}

	values := append([]string(nil), c.Values...)
	if c.OpenPrefix == "" {
		schema["enum"] = values

		return
	}

	schema["anyOf"] = []any{
		map[string]any{"enum": values},
		map[string]any{"pattern": "^" + regexp.QuoteMeta(c.OpenPrefix) + ".+"},
	}
}

// mcpDefault is a flag's default as the schema's own type, when saying it adds
// anything.
func mcpDefault(f mcpFlag) (any, bool) {
	if f.defValue == "" {
		return nil, false
	}

	switch f.kind {
	case mcpFlagBool:
		value, err := strconv.ParseBool(f.defValue)

		return value, err == nil
	case mcpFlagInteger:
		value, err := strconv.Atoi(f.defValue)

		return value, err == nil
	case mcpFlagNumber:
		value, err := strconv.ParseFloat(f.defValue, 64)

		return value, err == nil
	case mcpFlagDuration, mcpFlagString:
		return f.defValue, true
	default:
		return nil, false
	}
}

// descriptor is the tool as tools/list publishes it.
func (t *mcpTool) descriptor() mcp.Tool {
	description := []string{sentence(mcpSummary(t.verb.Summary, t.flags))}
	if t.verb.Guarded {
		description = append(description, "Guarded: "+sentence(t.verb.Refusal))
	}
	if refusal := mcpLocalRefusals[t.verb.Path]; refusal != "" {
		description = append(description, "Needs confirm: it "+sentence(refusal))
	}
	if t.verb.Path == apiVerbPath {
		description = append(description, "Destructive: an operation id that a guarded verb wraps needs "+
			"confirm: true, exactly as that verb's own tool would.")
	}
	if len(t.skills) == 1 {
		description = append(description, "KilasFlow skill: "+t.skills[0]+".")
	} else if len(t.skills) > 1 {
		description = append(description, "KilasFlow skills: "+strings.Join(t.skills, ", ")+".")
	}

	return mcp.Tool{
		Name:        t.name,
		Description: strings.Join(description, " "),
		InputSchema: t.schema,
		Annotations: mcpAnnotations(effectOf(t.verb)),
	}
}

// mcpAnnotations renders a verb's effect as the MCP behavioural hints.
//
// Every hint is stated, true or false, rather than left to the specification's
// defaults: an unset destructiveHint means true, so a write that only adds
// something has to say false or a client will warn about it as loudly as about
// a delete. The write hints mean nothing on a read, so a read states only that
// it is one.
func mcpAnnotations(effect verbEffect) *mcp.ToolAnnotations {
	readOnly := effect.readOnly
	if readOnly {
		return &mcp.ToolAnnotations{ReadOnlyHint: &readOnly}
	}

	destructive, idempotent := effect.destructive, effect.idempotent

	return &mcp.ToolAnnotations{ReadOnlyHint: &readOnly, DestructiveHint: &destructive, IdempotentHint: &idempotent}
}

// summaryParenthetical is one parenthesised aside of a verb's summary.
var summaryParenthetical = regexp.MustCompile(`\s*\(([^()]*)\)`)

// summaryCode is one backticked span of a verb's summary.
var summaryCode = regexp.MustCompile("`([^`]*)`")

// summaryWords finds what a parenthetical says once its command-line syntax is
// gone: a word that is not a conjunction.
var summaryWords = regexp.MustCompile(`[A-Za-z]{2,}`)

// mcpSummary is a verb's summary as a tool's description reads it.
//
// The summaries are written for a shell: they list flags as `--limit`, give
// argument syntax as `<datastoreId> <name>`, and append "guarded". None of that
// is how a tool is called. An aside that is only syntax is dropped — the schema
// already lists every property — and a flag a sentence explains is renamed to
// the property it becomes, `force: true` for a switch, so the sentence still
// reads. "guarded" is dropped because the description says Guarded on its own.
func mcpSummary(summary string, flags []mcpFlag) string {
	kinds := make(map[string]mcpFlagKind, len(flags))
	for _, flag := range flags {
		kinds[flag.name] = flag.kind
	}

	property := func(code string) string {
		names := make([]string, 0, 2)
		for _, word := range strings.Fields(code) {
			name, isFlag := strings.CutPrefix(word, "--")
			if !isFlag {
				continue
			}
			if kinds[name] == mcpFlagBool {
				names = append(names, mcpProperty(name)+": true")
			} else {
				names = append(names, mcpProperty(name))
			}
		}

		return strings.Join(names, " with ")
	}

	summary = mcpPhrases.Replace(summary)
	summary = summaryParenthetical.ReplaceAllStringFunc(summary, func(aside string) string {
		inner := summaryParenthetical.FindStringSubmatch(aside)[1]
		inner = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(inner), "guarded"))
		inner = strings.TrimSpace(strings.TrimSuffix(inner, ","))

		prose := summaryCode.ReplaceAllString(inner, "")
		meaningful := false
		for _, word := range summaryWords.FindAllString(prose, -1) {
			if word != "or" && word != "and" {
				meaningful = true

				break
			}
		}
		if !meaningful {
			return ""
		}

		return " (" + summaryCode.ReplaceAllStringFunc(inner, func(code string) string {
			return property(strings.Trim(code, "`"))
		}) + ")"
	})

	return strings.TrimSpace(summaryCode.ReplaceAllStringFunc(summary, func(code string) string {
		if rendered := property(strings.Trim(code, "`")); rendered != "" {
			return rendered
		}

		return strings.Trim(code, "`")
	}))
}

// mcpArgDescriptions describe the positional arguments by the name the
// command tree gives them. A tool's argument is described by what it is and
// where a caller finds one — not by the command line it would have been typed
// on, which a tool caller never sees. Every declared argument has an entry; a
// test refuses one that does not.
var mcpArgDescriptions = map[string]string{
	"query":                       "What the node should do, in a few words, such as send telegram message or read rss.",
	"operation id":                "An operation id of the running server's API, such as get-workflow; call this tool with list: true to print every id the server serves.",
	"workflow id":                 "The workflow's identifier, as workflow_list returns it.",
	"node":                        "The node's name, or its id, as the workflow's document has it.",
	"new node name":               "The node's new name. No other node of the workflow may have it.",
	"revision id":                 "The revision's identifier, as workflow_versions returns it.",
	"execution id":                "The execution's identifier, as exec_list or run returns it.",
	"node id":                     "The webhook trigger's node id in the workflow, as workflow_get and workflow_webhooks return it.",
	"expression":                  "The expression to evaluate, such as {{ $json.id }}, as a node parameter would hold it.",
	"node type":                   "A node type name, such as kilasflow.httpRequest, as node_list returns it.",
	"credential id":               "The credential's identifier, as credential_list returns it.",
	"datastore id":                "The data table's identifier, as datastore_list returns it.",
	"row id":                      "The row's id, a whole number written as text, as datastore_rows returns it.",
	"import job id":               "The import job's identifier, as datastore_rows_import returns it when async is true.",
	"schedule id":                 "The schedule's identifier, as schedule_list returns it.",
	"datastore name":              "The name of the data table to create.",
	"new name":                    "The data table's new name.",
	"column name":                 "The column's name, as datastore_get lists it.",
	"new column name":             "The column's new name.",
	"tenant id":                   "The tenant's identifier, as tenant_list returns it.",
	"new tenant id":               "The identifier the new tenant gets. It appears in URLs and on every row of that tenant, and it cannot be changed.",
	"user id":                     "The account's identifier, as tenant_users returns it.",
	"api key id":                  "The key's identifier, as api_key_list returns it, never the key itself.",
	"endpoint key id":             "The endpoint key's identifier, as endpoint_keys_list returns it, never the key itself.",
	"host":                        "A host name of the workspace's own, such as api.acme.com, with no scheme, port or path.",
	"endpoint host":               "The host to take away, as tenant_hosts_list returns it.",
	"pack directory":              "A pack directory on the server's machine.",
	"pack name":                   "The name a pack is installed under in the server's packs directory.",
	"pack directory or pack.json": "A pack directory or its pack.json, as a path on the machine this MCP server runs on.",
	"skill name":                  "A skill's name, as skills_list returns it.",
	"binary id":                   "The identifier of a file on one of the execution's items, as exec_get returns it in the item's binary data.",
	"tool name":                   "The tool's name, as tool_list answers it.",
	"event type":                  "The event's type, exactly as the workflows' event triggers subscribe to it.",
	"credential type":             "A credential type name, such as httpHeaderAuth, as credential_types returns it.",
	"variable id":                 "The variable's identifier, as variable_list returns it.",
	"variable key":                "The name a workflow reads the variable by, as in $vars.KEY: letters, digits and underscores, not starting with a digit.",
}

// mcpArgDescription describes one positional argument.
func mcpArgDescription(name string) string {
	if description, known := mcpArgDescriptions[name]; known {
		return description
	}

	return "The " + name + "."
}

// mcpDocumentSchema is the inline document's property: an object, or an array
// of objects for a verb whose document is one.
func mcpDocumentSchema(verb Verb, usage string, withFile bool) map[string]any {
	description := mcpDocumentDescription(usage, withFile)
	if verb.DocumentArray {
		return map[string]any{
			"type":        "array",
			"items":       map[string]any{"type": "object"},
			"description": strings.Replace(description, "as a JSON object", "as a JSON array of objects", 1),
		}
	}

	return map[string]any{"type": "object", "description": description}
}

// mcpDocumentDescription describes the inline document from the file flag's
// own usage sentence, which names the kind of document the verb takes.
//
// The usage reads "workflow document to send: a path, or - for stdin"; the
// part before " to " is the kind. withFile says whether the tool also offers
// file, which an HTTP server that refuses paths does not.
func mcpDocumentDescription(usage string, withFile bool) string {
	kind, _, _ := strings.Cut(usage, ":")
	kind, _, _ = strings.Cut(kind, " to ")
	kind = strings.TrimPrefix(strings.TrimSpace(kind), "the ")
	if kind == "" {
		kind = "document"
	}

	description := "The " + kind + " itself, as a JSON object, instead of file; nothing is written to disk."
	if !withFile {
		description = "The " + kind + " itself, as a JSON object; nothing is written to disk."
	}
	if secret, carries := mcpSecretDocuments[strings.TrimSuffix(kind, " document")]; carries {
		// A document that carries a secret puts it in an argument, and an
		// argument is part of the client's transcript. Inline is still
		// offered — a client that cannot reach this disk has no other way —
		// but the choice is the client's to make knowingly.
		description += " " + secret + " become part of the client's transcript"
		if withFile {
			description += "; file keeps them out of it"
		}
		description += "."
	}

	return description
}

// mcpSecretDocuments are the kinds of document that carry a secret, with what
// in them is one. A test holds the list to the verbs that send one.
var mcpSecretDocuments = map[string]string{
	"credential":         "Its secret fields",
	"credential payload": "Its secret fields",
	"account":            "Its contents, the person's password included,",
	"password":           "Its contents, the person's new password,",
}

// sentence ends a summary or a refusal the way a description reads: the tree's
// own sentences carry no full stop, and a description that ran two of them
// together would be one sentence to whoever reads it.
func sentence(text string) string {
	if text == "" {
		return ""
	}
	if strings.HasSuffix(text, ".") || strings.HasSuffix(text, "!") || strings.HasSuffix(text, "?") {
		return text
	}

	return text + "."
}

// argv turns one tool call into the arguments the CLI would have been given.
//
// Every property is consumed exactly once and an unknown one is refused: the
// schema says additionalProperties is false, and a server that silently ignored
// an argument would answer a question nobody asked. A missing required argument
// is refused here rather than sent as an empty string, because the verb would
// read the empty string as a real identifier.
func (t *mcpTool) argv(arguments map[string]any, forward []string) (mcpCall, error) {
	if t.only != nil {
		for property := range arguments {
			// confirm means nothing to a tool that needs none, here as below.
			if _, offered := t.only[property]; !offered && property != mcpConfirmProperty {
				return mcpCall{}, mcp.BadParamsf("%s has no argument %q", t.name, property)
			}
		}
	}

	known := make(map[string]bool, len(t.args)+len(t.flags)+2)
	argv := strings.Fields(t.verb.Path)
	var call mcpCall

	for _, argument := range t.args {
		known[argument.property] = true

		value, present := arguments[argument.property]
		if !present {
			if argument.optional {
				continue
			}

			return mcpCall{}, mcp.BadParamsf("%s takes its %s: pass %s", t.verb.Path, argument.name, argument.property)
		}

		text, ok := value.(string)
		if !ok {
			return mcpCall{}, mcp.BadParamsf("%s must be a string", argument.property)
		}

		// "--" before every positional: a value that starts with a dash is
		// still the argument, never a flag. Without it the CLI's parser,
		// which reads flags anywhere after the verb, took a workflow id of
		// "--url=http://elsewhere" or "--token-file=<path>" as the global
		// flag — the server's own endpoint and credential, chosen by the
		// caller — and "--yes" as the consent confirm exists to ask for.
		// parseFlags ends flag parsing for the one token after each "--".
		argv = append(argv, "--", text)
	}

	for _, flag := range t.flags {
		known[flag.property] = true

		value, present := arguments[flag.property]
		if !present {
			continue
		}

		if list, isList := value.([]any); isList && len(list) == 0 && slices.Contains(t.verb.NotBlank, flag.name) {
			return mcpCall{}, mcp.BadParamsf("%s is an empty list: name at least one, or leave it out", flag.property)
		}
		if t.takesJSON(flag) {
			// The value is JSON carried as text. A client that sends the
			// object itself means the same thing.
			switch value.(type) {
			case map[string]any, []any:
				encoded, err := json.Marshal(value)
				if err != nil {
					return mcpCall{}, mcp.BadParamsf("%s cannot be encoded: %v", flag.property, err)
				}
				value = string(encoded)
			}
		}

		rendered, err := flag.argv(value)
		if err != nil {
			return mcpCall{}, err
		}
		if flag.name == "dry-run" && value == true {
			call.dryRun = true
		}

		argv = append(argv, rendered...)
	}

	if t.document {
		known[mcpDocumentProperty] = true

		if value, present := arguments[mcpDocumentProperty]; present {
			if _, both := arguments["file"]; both {
				return mcpCall{}, mcp.BadParamsf("%s takes file or %s, not both", t.verb.Path, mcpDocumentProperty)
			}
			_, isObject := value.(map[string]any)
			_, isArray := value.([]any)
			switch {
			case t.verb.DocumentArray && !isArray:
				return mcpCall{}, mcp.BadParamsf("%s must be a JSON array of objects", mcpDocumentProperty)
			case !t.verb.DocumentArray && !isObject:
				return mcpCall{}, mcp.BadParamsf("%s must be a JSON object", mcpDocumentProperty)
			}

			encoded, err := json.Marshal(value)
			if err != nil {
				return mcpCall{}, mcp.BadParamsf("%s cannot be encoded: %v", mcpDocumentProperty, err)
			}

			// The verb reads --file -, and Call hands it the document as
			// its standard input: the same bytes a shell would pipe in.
			call.stdin = encoded
			argv = append(argv, "--file", "-")
		}
	}

	// confirm is accepted on every tool, the way --yes is: an unguarded verb
	// ignores it, and refusing it here would make this adapter stricter than
	// the command line it adapts.
	known[mcpConfirmProperty] = true

	if value, present := arguments[mcpConfirmProperty]; present {
		confirmed, ok := value.(bool)
		if !ok {
			return mcpCall{}, mcp.BadParamsf("%s must be a boolean", mcpConfirmProperty)
		}
		if confirmed {
			call.confirmed = true
			argv = append(argv, "--yes")
		}
	}

	for property := range arguments {
		if !known[property] {
			return mcpCall{}, mcp.BadParamsf("%s has no argument %q", t.verb.Path, property)
		}
	}

	call.argv = append(argv, forward...)

	return call, nil
}

// takesJSON reports whether a flag of the tool holds JSON written as text.
func (t *mcpTool) takesJSON(flag mcpFlag) bool {
	return flag.kind == mcpFlagString &&
		(flag.name == "filter" || mcpPathArguments[t.verb.Path][flag.property].use == mcpPathAtFile)
}

// argv is one flag and the value the caller gave it, spelled the way the
// command line spells them.
//
// A flag the caller set is always passed, even when it holds the flag's own
// default: the caller's word is what the command line should carry, and a flag
// whose default is not the zero value would otherwise be unsettable.
func (f mcpFlag) argv(value any) ([]string, error) {
	switch f.kind {
	case mcpFlagBool:
		held, ok := value.(bool)
		if !ok {
			return nil, mcp.BadParamsf("%s takes true or false", f.property)
		}

		// Go's flag package never takes the next token as a boolean's value —
		// "--wait true" leaves "true" as a stray positional and the flag at its
		// default — so a boolean must be spelled as one "--name=value" token.
		return []string{"--" + f.name + "=" + strconv.FormatBool(held)}, nil
	case mcpFlagInteger:
		held, ok := mcpWholeNumber(value)
		if !ok {
			return nil, mcp.BadParamsf("%s takes a whole number", f.property)
		}

		return []string{"--" + f.name, strconv.FormatInt(held, 10)}, nil
	case mcpFlagNumber:
		switch held := value.(type) {
		case json.Number:
			return []string{"--" + f.name, held.String()}, nil
		case float64:
			return []string{"--" + f.name, strconv.FormatFloat(held, 'g', -1, 64)}, nil
		default:
			return nil, mcp.BadParamsf("%s takes a number", f.property)
		}
	case mcpFlagList:
		held, ok := value.([]any)
		if !ok {
			return nil, mcp.BadParamsf("%s takes a list of strings", f.property)
		}

		argv := make([]string, 0, len(held)*2)
		for _, element := range held {
			text, ok := element.(string)
			if !ok {
				return nil, mcp.BadParamsf("%s takes a list of strings", f.property)
			}

			argv = append(argv, "--"+f.name, text)
		}

		return argv, nil
	default:
		held, ok := value.(string)
		if !ok {
			return nil, mcp.BadParamsf("%s takes a string", f.property)
		}

		return []string{"--" + f.name, held}, nil
	}
}

// mcpWholeNumber accepts a JSON number that is whole, which is what an integer
// property is: a number arrives as the text the client wrote, or as a float64, so an integer
// property has to be read back out of one.
func mcpWholeNumber(value any) (int64, bool) {
	switch held := value.(type) {
	case json.Number:
		if whole, err := held.Int64(); err == nil {
			return whole, true
		}
		number, err := held.Float64()
		if err != nil {
			return 0, false
		}

		return mcpWholeNumber(number)
	case float64:
		whole := int64(held)
		if float64(whole) != held {
			return 0, false
		}

		return whole, true
	case int64:
		return held, true
	case int:
		return int64(held), true
	case uint64:
		if held > math.MaxInt64 {
			return 0, false
		}

		return int64(held), true
	case uint:
		if uint64(held) > math.MaxInt64 {
			return 0, false
		}

		return int64(held), true
	default:
		return 0, false
	}
}

// mcpToolName is a verb's path as a tool name: the words joined with an
// underscore, and a verb's own hyphen (`get-version`) an underscore too.
//
// The specification's tool-name rule allows letters, digits, underscore, hyphen
// and dot, and no spaces. Keeping the hyphen was allowed, but it gave one name
// two separators (`workflow_get-version`), which a model spelling a tool from
// memory gets wrong; one separator throughout is the convention its property
// names already follow. Names stay unique, and the catalogue refuses to build
// if two verbs ever render the same.
func mcpToolName(path string) string {
	return strings.NewReplacer(" ", "_", "-", "_").Replace(path)
}

// mcpProperty is a name as a JSON Schema property: lower case, with everything
// that is not a letter or a digit collapsed into one underscore.
func mcpProperty(name string) string {
	var property []rune

	pending := false
	for _, r := range strings.ToLower(name) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			if pending && len(property) > 0 {
				property = append(property, '_')
			}
			pending = false
			property = append(property, r)
		default:
			pending = true
		}
	}

	return string(property)
}

// mcpSkillIndex maps a verb path to the skills whose declarations name it.
//
// The bundle is the single source of truth for what an agent should read before
// driving a verb, so the tool description points at it instead of repeating it:
// a skill renamed or a declaration changed shows up in the tool list without
// anything here being edited. A bundle that cannot be read is an error rather
// than an empty index — the bundle is embedded in this binary and gated by
// tests, so a failure here is a broken build, not a caller's mistake.
func mcpSkillIndex() (map[string][]string, error) {
	index := map[string][]string{}

	bundle, err := skills.LoadBundle()
	if err != nil {
		return nil, fmt.Errorf("read the skills bundle: %w", err)
	}

	for _, skill := range bundle {
		for _, command := range skill.Commands {
			path := strings.TrimPrefix(command, "kilasflow ")
			if path == command || path == "" {
				continue
			}

			index[path] = append(index[path], skill.Name)
		}
	}

	return index, nil
}

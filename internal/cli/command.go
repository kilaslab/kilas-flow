package cli

import (
	"errors"
	"flag"
	"io"
	"strings"
)

// Verb is one command in the command tree.
//
// Path is space-separated ("workflow get") and is also the human name of the
// verb; Operation is the API operation id the verb drives, or "" when the verb
// is local (version, help, auth login). Guarded marks a verb that refuses
// without --yes; Refusal is the sentence it refuses with.
type Verb struct {
	Path    string
	Summary string
	// Example is one invocation `--help` prints under the usage line. Each is
	// taken from docs/reference/cli.md, whose examples `make
	// smoke-cli-examples` runs, so the help never shows a command that does
	// not work; TestEveryVerbHasATestedExample holds the two together.
	Example   string
	Operation string
	Guarded   bool
	Refusal   string
	// ConsentOnly marks a guarded verb whose operation the server lets a
	// scoped agent token do: deleting rows with datastore:write, say. The verb
	// still refuses without --yes, but a scoped token is not turned away here,
	// because the server would not turn it away either. Every other guarded
	// verb needs a tenant-wide key (requireAuthority).
	ConsentOnly bool
	// Scope is what a scoped agent token needs to be let past the same check
	// for a guarded verb the server opens to it. Empty means no scope does.
	Scope string
	// Local marks a guarded verb that changes this machine and calls no server,
	// so there is no key whose authority could be asked about. It is declared,
	// not read off an empty Operation: the escape hatch builds a guarded verb
	// without one, and that verb does call a server.
	Local bool
	// Preview names the boolean flag that makes a guarded verb report what it
	// would do and change nothing (--dry-run). An invocation that sets it needs
	// no --yes: it is how a user learns what they are asked to consent to.
	Preview string
	// DocumentArray marks a verb whose --file document is a JSON array of
	// objects rather than one object, so the MCP adapter takes an array inline.
	DocumentArray bool
	// Args names the verb's positional arguments, in the order it takes them,
	// using the verb's own name for each ("workflow id", the way its usage
	// error says it). It is the command tree's declaration of its own shape:
	// the MCP adapter publishes each one as a named property of the tool, and a
	// test drives every verb with none of its declared arguments to prove the
	// declaration matches what the verb's own code demands.
	Args []Arg
	// Flags registers verb-specific flags on the FlagSet and returns whatever
	// the verb's Run needs to read them.
	Flags func(*flag.FlagSet) any
	// Choices names the closed set of values a flag of Flags takes, by flag
	// name. The flag package has no place for it, and the MCP adapter
	// publishes it as the property's enum, so a client offers the values
	// instead of an agent guessing a spelling. It describes the verb; it does
	// not validate anything the verb does not already refuse.
	Choices map[string]Choice
	// NotBlank names the flags whose empty value would quietly drop a limit the
	// caller meant to set: a filter, a key's expiry, a precondition. An unset
	// shell variable is the usual cause, so a flag that was given but holds
	// nothing is refused, and so is an empty list from an MCP client.
	NotBlank []string
	// Usage validates the invocation's own shape — positional arguments and
	// flag combinations — without touching the network. It runs before the
	// client is built and before requireAuthority's identity read, so a
	// malformed invocation against an unreachable server still reports the
	// usage error (exit 2) rather than a connection failure. Nil means the
	// verb has no local validation beyond what Run itself does.
	Usage func(*Context, []string) error
	// Run executes the verb with the positional arguments that survived flag
	// parsing, and stores its payload on the Context.
	Run func(*Context, []string) error
	// Human renders the payload for a terminal; nil falls back to indented
	// JSON.
	Human func(io.Writer, any)
}

// Arg is one positional argument in a verb's own order.
type Arg struct {
	// Name is what the verb calls the argument in its usage errors, and the
	// name the MCP adapter derives the property name from.
	Name string
	// Optional marks an argument the verb accepts but does not require,
	// because a flag answers the same question: the escape hatch's operation
	// id, which `--list` replaces.
	Optional bool
}

// Choice is the set of values one flag takes.
type Choice struct {
	// Values are the accepted values.
	Values []string
	// OpenPrefix, when set, is a prefix that introduces a value outside
	// Values: `--target dir:<path>` takes any path after "dir:".
	OpenPrefix string
}

// choice is a closed set.
func choice(values ...string) Choice { return Choice{Values: values} }

// arg names a positional argument the verb insists on.
func arg(name string) Arg { return Arg{Name: name} }

// optionalArg names a positional argument the verb accepts but does not
// require.
func optionalArg(name string) Arg { return Arg{Name: name, Optional: true} }

// ServeVerb is the explicit spelling of the server path, `kilasflow serve`. The
// server is the binary's default meaning, not a CLI command: the word is
// recognised here so `help` lists it and an unknown-word check cannot mistake
// it for a typo, and cmd/kilasflow needs the same word to take it out of the
// arguments the server parses.
const ServeVerb = "serve"

// ServerArgs returns the arguments the server's own flag set must parse.
//
// Run recognises the explicit `serve` verb and hands the invocation back
// without touching what follows it — those flags belong to the server — but
// the word itself is still the first element of argv, and run() refuses a
// leftover positional argument, which is what `kilasflow serve` used to hit.
// Removing it here is what makes `kilasflow serve -config x` and
// `kilasflow -config x` reach the server with the same arguments.
func ServerArgs(args []string) []string {
	if len(args) > 0 && args[0] == ServeVerb {
		return args[1:]
	}

	return args
}

// errServeRequested is how the serve verb reports that the caller, not the
// CLI, owns this invocation.
var errServeRequested = errors.New("the server path was requested")

// registry returns every verb this binary implements.
//
// Later stages of the ticket append their verb families here and nowhere else,
// so the command tree has exactly one definition.
func registry() []Verb {
	verbs := []Verb{serveVerb()}
	verbs = append(verbs, systemVerbs()...)
	verbs = append(verbs, contextVerbs()...)
	verbs = append(verbs, apiVerbs()...)
	verbs = append(verbs, authVerbs()...)
	verbs = append(verbs, workflowVerbs()...)
	verbs = append(verbs, workflowEditVerbs()...)
<<<<<<< refs/tmp/p788
	verbs = append(verbs, stagingVerbs()...)
=======
	verbs = append(verbs, workflowCanvasVerbs()...)
>>>>>>> feat/agents-edit-like-the-editor
	verbs = append(verbs, workflowDocumentVerbs()...)
	verbs = append(verbs, runVerbs()...)
	verbs = append(verbs, execVerbs()...)
	verbs = append(verbs, execArtifactVerbs()...)
	verbs = append(verbs, eventVerbs()...)
	verbs = append(verbs, toolVerbs()...)
	verbs = append(verbs, debugVerbs()...)
	verbs = append(verbs, nodeVerbs()...)
	verbs = append(verbs, nodeDetailVerbs()...)
	verbs = append(verbs, credentialVerbs()...)
	verbs = append(verbs, credentialTypeVerbs()...)
	verbs = append(verbs, datastoreVerbs()...)
	verbs = append(verbs, datastoreRowVerbs()...)
	verbs = append(verbs, datastoreFileVerbs()...)
	verbs = append(verbs, variableVerbs()...)
	verbs = append(verbs, scheduleVerbs()...)
	verbs = append(verbs, tenantVerbs()...)
	verbs = append(verbs, tenantAdminVerbs()...)
	verbs = append(verbs, apiKeyVerbs()...)
	verbs = append(verbs, endpointVerbs()...)
	verbs = append(verbs, workspaceVerbs()...)
	verbs = append(verbs, packVerbs()...)
	verbs = append(verbs, skillsVerbs()...)
	verbs = append(verbs, mcpVerbs()...)

	return verbs
}

// serveVerb is the explicit form of the default behaviour, for scripts.
//
// Its Run is never reached: Run refuses to flag-parse `serve` because the
// flags after it belong to the server (-config, -version, -role), not to the
// CLI. The entry exists so `help` lists it and so an unknown-word check cannot
// mistake it for a typo.
func serveVerb() Verb {
	return Verb{
		Path:    ServeVerb,
		Summary: "run the API, worker and scheduler (the default when no verb is given)",
		Run:     func(*Context, []string) error { return errServeRequested },
	}
}

// splitVerb matches the longest registered verb whose words lead args.
//
// Greedy longest-prefix is what makes `workflow get-version v1` resolve to
// `workflow get-version` rather than to a shorter `workflow` prefix, and it is
// deterministic by construction: the verb's words must come first, flags may
// appear anywhere after them.
func splitVerb(verbs []Verb, args []string) (Verb, []string, bool) {
	if len(args) == 0 || strings.HasPrefix(args[0], "-") {
		return Verb{}, nil, false
	}

	var (
		best    Verb
		longest int
		found   bool
	)

	for _, verb := range verbs {
		words := strings.Fields(verb.Path)
		if len(words) == 0 || len(words) > len(args) {
			continue
		}

		matches := true
		for i, word := range words {
			if args[i] != word {
				matches = false
				break
			}
		}
		if !matches || (found && len(words) <= longest) {
			continue
		}

		best, longest, found = verb, len(words), true
	}

	if !found {
		return Verb{}, nil, false
	}

	return best, args[longest:], true
}

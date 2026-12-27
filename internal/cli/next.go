package cli

import (
	"net/http"
	"strings"
)

// nextActions is the next step each error code names when the failure itself
// carries none (ExitError.Next).
//
// A message that says what went wrong and stops there leaves a caller to guess
// the fix, and an agent guesses by retrying. So every failure the CLI prints
// ends with what to do: the failure's own Next where the site knows something
// specific, and this table's sentence otherwise. `{verb}` is the verb that was
// run. A test reads the package's source for every error code it can raise and
// fails when one has no row here, so a new code cannot ship without one.
var nextActions = map[string]string{
	"usage":       "see `kilasflow {verb} --help` for its arguments, flags and an example",
	"bad_request": "fix what the message names and run it again; `kilasflow {verb} --help` shows the arguments and flags",
	"unauthenticated": "store a key with `kilasflow auth login --token-file <path>`, or pass one with --token-file or " + envTokenVar +
		"; `kilasflow auth whoami` shows who the server sees",
	scopeDeniedCode: "do not retry; `kilasflow auth whoami` lists the scopes this credential holds, " +
		"so use a key that holds the one this needs, or drop the step",
	confirmationCode:      "pass --yes to confirm",
	"not_found":           "check the id; `kilasflow context` lists what this instance holds",
	"conflict":            "read the resource again, then decide whether to retry against its current state",
	"rate_limited":        "wait, then run it again; the server is throttling this caller",
	monthlyLimitCode:      "do not retry: `kilasflow usage` says under monthlyLimit when runs start again; only the operator can raise the limit",
	"not_ready":           "wait, then run it again; `kilasflow ready` exits 0 once the instance can serve",
	"server_error":        "report it with the server's log, and do not retry blindly; `kilasflow ready` says whether the instance still serves",
	"http_error":          "check that the URL is a KilasFlow server with `kilasflow health`, then report the status",
	"answer_too_large":    "do not repeat it: what you asked for was done; read less of it, or open it in the editor",
	"network_error":       "check the server URL (--url, " + envURLVar + " or the configuration file) and that the server is up with `kilasflow ready`",
	"timeout":             "raise --timeout, or run it again",
	"stream_closed":       "run it again to keep watching",
	"execution_failed":    "read the run's node runs with `kilasflow exec get <execution id>`",
	"config_error":        "make the configuration file's directory writable, or name another file with --config <path>",
	"output_error":        "check that the destination exists and is writable, then run it again",
	"bundle_unreadable":   "this binary is damaged: install kilasflow again, and report it with `kilasflow version`",
	"install_conflict":    "pass --force to overwrite the files, or install somewhere else with --target " + skillsDirTarget + "<path>",
	"skills_drift":        "replace the installed copy with `kilasflow skills install --force`, passing the same --target and --scope",
	"invalid_pack":        "fix each problem `kilasflow pack validate <path> --json` lists under error.detail.issues, then validate again",
	"digest_required":     "read the pack's files, compare the digest with the one its author published, then approve it: `kilasflow pack install <directory> --sha256 <digest> --yes`",
	"digest_mismatch":     "do not install it: get the pack again from its author, and compare the digest with the one they published",
	"already_installed":   "pass --replace to put this pack in its place",
	"pack_busy":           "wait for the other run to finish, then run it again",
	"mcp_catalogue":       "this binary is damaged: install kilasflow again, and report it with `kilasflow version`",
	"mcp_transport":       "restart `kilasflow mcp serve` from the MCP client",
	"unexpected_response": "the server and this CLI disagree about the API: compare `kilasflow version` with `kilasflow health`, and upgrade the older one",
	"unexpected_shape":    "the server and this CLI disagree about the API: compare `kilasflow version` with `kilasflow health`, and upgrade the older one",
	"error":               "report it with the command that was run and `kilasflow version`",
}

// verbNextActions are the next steps that depend on which verb failed, keyed by
// verb path and then error code. They win over nextActions.
//
// Each exists because the server's own sentence points at the wrong thing for
// that verb: a missing revision answers "workflow not found", and an unknown
// --node answers without the ids the trace does hold.
var verbNextActions = map[string]map[string]string{
	"workflow activate": {
		scopeDeniedCode: "do not retry: this key may not switch this workflow on. Give the user the workflow's page in the editor and ask them to do it there",
	},
	"workflow deactivate": {
		scopeDeniedCode: "do not retry: this key may not switch this workflow off. Give the user the workflow's page in the editor and ask them to do it there",
	},
	"pack install": {
		"error": "nothing was installed: fix what the message names and run it again; `kilasflow pack list` shows what the packs directory holds",
	},
	"pack uninstall": {
		"error": "nothing was removed: fix what the message names and run it again; `kilasflow pack list` shows what the packs directory holds",
	},
	"pack list": {
		"error": "fix what the message names and run it again",
	},
	"tenant users disable": {
		"not_found": "check both ids; `kilasflow tenant list` lists the tenants and `kilasflow tenant users <tenant id>` the accounts of one",
	},
	"tenant users enable": {
		"not_found": "check both ids; `kilasflow tenant list` lists the tenants and `kilasflow tenant users <tenant id>` the accounts of one",
	},
	"tenant users set-password": {
		"not_found": "check both ids; `kilasflow tenant list` lists the tenants and `kilasflow tenant users <tenant id>` the accounts of one",
	},
	"schedule create": {
		"not_found": "check the workflow's id; `kilasflow workflow list` lists the workflows",
	},
	"workflow get-version": {
		"not_found": "check both ids; `kilasflow workflow versions <workflow id>` lists the revisions that workflow has",
	},
	"run": {
		"not_found": "check the id; `kilasflow workflow list` lists the workflows, and `kilasflow workflow versions <workflow id>` the revisions --revision takes",
	},
	"debug eval": {
		"not_found": "--execution takes an id that `kilasflow exec list` prints, and --node a nodeId that `kilasflow exec get <execution id>` shows",
		"bad_request": "correct what the message names; --node takes a nodeId as `kilasflow exec get <execution id>` shows it, not a node's name; " +
			"`kilasflow debug eval --help` shows the flags",
	},
	"node options": {
		"not_found": "`kilasflow node describe <type>` lists the properties that node has",
	},
	"node schema": {
		"not_found": "`kilasflow node describe <type>` lists the properties that node has",
	},
}

// nextAction is what to do about one failure of one verb: the failure's own
// next step, else the verb's for that code, else the code's.
func nextAction(failure *ExitError, verb Verb) string {
	if failure.Next != "" {
		return failure.Next
	}

	if failure.Status == http.StatusRequestEntityTooLarge {
		return "send something smaller: most of these limits have no setting that raises them"
	}

	next, found := verbNextActions[verb.Path][failure.ErrCode]
	if !found && failure.ErrCode == "not_found" {
		next, found = listNextAction(verb), true
	}
	if !found || next == "" {
		next = nextActions[failure.ErrCode]
	}
	if next == "" {
		// A code with no row is a bug the table's test catches; the fallback
		// keeps the promise for a caller in the meantime.
		next = nextActions["error"]
	}

	if _, registered := lookupVerb(registry(), verb.Path); !registered {
		// The failure came before a verb was resolved (an unknown command, a
		// noun's own help), so there is no verb whose help to point at.
		return strings.ReplaceAll(next, "`kilasflow {verb} --help`", "`kilasflow help`")
	}

	return strings.ReplaceAll(next, "{verb}", verb.Path)
}

// listNextAction points a not-found at the listing of the verb's own noun,
// when the noun has one: `workflow get` at `workflow list`. It answers "" for
// a noun without a listing.
func listNextAction(verb Verb) string {
	// The nearest noun wins: `endpoint keys delete` is answered with
	// `endpoint keys list`, not with `endpoint list`.
	words := strings.Fields(verb.Path)
	for size := len(words) - 1; size > 0; size-- {
		listing := strings.Join(words[:size], " ") + " list"
		if _, found := lookupVerb(registry(), listing); found {
			return "check the id; `kilasflow " + listing + "` lists the ones that exist"
		}
	}

	return ""
}

// lookupVerb finds a verb by its exact path.
func lookupVerb(verbs []Verb, path string) (Verb, bool) {
	for _, verb := range verbs {
		if verb.Path == path {
			return verb, true
		}
	}

	return Verb{}, false
}

// messageWithNext is the line a failure is reported with: what went wrong,
// then what to do about it.
func messageWithNext(failure *ExitError, verb Verb) string {
	next := nextAction(failure, verb)
	message := strings.TrimRight(strings.TrimSpace(failure.Message), ".;:")
	if message == "" {
		return next
	}

	return message + "; " + next
}

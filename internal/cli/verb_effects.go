package cli

import "net/http"

// What a verb does to the world, as opposed to what it is called.
//
// Two consumers need the answer and must agree on it: the MCP adapter, whose
// tool annotations (readOnlyHint, destructiveHint, idempotentHint) let a client
// auto-approve a read and flag a write, and the `--skills-used` flag, which is
// registered only on a verb that writes to the server, because a read has no
// revision, publish event or audit row for the report to land on.
//
// The answer is derived rather than declared per verb. A verb that drives an
// API operation inherits its operation's HTTP method — GET reads, PUT and DELETE
// are idempotent writes, POST is a write that may not be — and a guarded verb is
// destructive, because its guard exists for exactly that reason. The method is
// not read from a running server: annotations are published before any call is
// made, and a tool list must not depend on which server answered. The table
// below is the method each operation id a verb names is served under, and
// TestVerbOperationMethodsMatchTheServedDocument pins it to the document a real
// server publishes, so a route that changes its method fails a test rather than
// mislabelling a tool.

// verbOperationMethods is the HTTP method each verb's operation is served
// under. Every Verb.Operation in the registry has an entry; a test refuses one
// that does not.
var verbOperationMethods = map[string]string{
	"get-health":                   http.MethodGet,
	"get-ready":                    http.MethodGet,
	"get-updates":                  http.MethodGet,
	"check-updates":                http.MethodPost,
	"get-me":                       http.MethodGet,
	"list-workflows":               http.MethodGet,
	"get-workflow":                 http.MethodGet,
	"create-workflow":              http.MethodPost,
	"import-workflow":              http.MethodPost,
	"import-workflows":             http.MethodPost,
	"validate-workflow-document":   http.MethodPost,
	"duplicate-workflow":           http.MethodPost,
	"list-workflow-versions":       http.MethodGet,
	"get-workflow-version":         http.MethodGet,
	"list-workflow-publish-events": http.MethodGet,
	"get-workflow-staging":         http.MethodGet,
	"stage-workflow":               http.MethodPut,
	"unstage-workflow":             http.MethodDelete,
	"promote-workflow-staging":     http.MethodPost,
	"rollback-workflow":            http.MethodPost,
	"export-workflow":              http.MethodGet,
	"workflow-diagnostics":         http.MethodGet,
	"activate-workflow":            http.MethodPost,
	"deactivate-workflow":          http.MethodPost,
	"delete-workflow":              http.MethodDelete,
	"run-workflow":                 http.MethodPost,
	"list-executions":              http.MethodGet,
	"get-execution":                http.MethodGet,
	"cancel-execution":             http.MethodPost,
	"retry-execution":              http.MethodPost,
	"delete-execution":             http.MethodDelete,
	"stream-execution-events":      http.MethodGet,
	"eval-expression":              http.MethodPost,
	"list-node-types":              http.MethodGet,
	"load-node-property-options":   http.MethodPost,
	"list-credentials":             http.MethodGet,
	"get-credential":               http.MethodGet,
	"test-credential":              http.MethodPost,
	"create-credential":            http.MethodPost,
	"update-credential":            http.MethodPut,
	"delete-credential":            http.MethodDelete,
	"list-datastores":              http.MethodGet,
	"get-datastore":                http.MethodGet,
	"list-datastore-rows":          http.MethodGet,
	"export-datastore-rows":        http.MethodGet,
	"create-datastore":             http.MethodPost,
	"rename-datastore":             http.MethodPut,
	"delete-datastore":             http.MethodDelete,
	"clear-datastore":              http.MethodPost,
	"add-datastore-column":         http.MethodPost,
	"rename-datastore-column":      http.MethodPut,
	"delete-datastore-column":      http.MethodDelete,
	"list-schedules":               http.MethodGet,
	"preview-schedule":             http.MethodGet,
	"list-schedule-timezones":      http.MethodGet,
	"create-schedule":              http.MethodPost,
	"update-schedule":              http.MethodPut,
	"delete-schedule":              http.MethodDelete,
	"update-workflow":              http.MethodPut,
	"restore-workflow-version":     http.MethodPost,
	"publish-workflow-version":     http.MethodPost,
	"list-workflow-webhooks":       http.MethodGet,
	"list-workflow-triggers":       http.MethodGet,
	"listen-for-webhook-request":   http.MethodPost,
	"get-webhook-listen":           http.MethodGet,
	"stop-webhook-listen":          http.MethodDelete,
	"get-datastore-row":            http.MethodGet,
	"count-datastore-rows":         http.MethodGet,
	"insert-datastore-row":         http.MethodPost,
	"update-datastore-rows":        http.MethodPut,
	"upsert-datastore-row":         http.MethodPost,
	"increment-datastore-rows":     http.MethodPost,
	"delete-datastore-rows":        http.MethodDelete,
	"import-datastore-rows":        http.MethodPost,
	"get-datastore-import":         http.MethodGet,
	"list-tenants":                 http.MethodGet,
	"get-tenant":                   http.MethodGet,
	"list-tenant-users":            http.MethodGet,
	"delete-tenant":                http.MethodDelete,

	"set-workflow-metadata":           http.MethodPut,
	"get-workflow-contract":           http.MethodGet,
	"convert-workflow-fragment":       http.MethodPost,
	"run-workflow-draft":              http.MethodPost,
	"get-execution-document":          http.MethodGet,
	"get-execution-binary":            http.MethodGet,
	"reply-to-execution-chat":         http.MethodPost,
	"publish-event":                   http.MethodPost,
	"list-event-subscriptions":        http.MethodGet,
	"list-tools":                      http.MethodGet,
	"call-tool":                       http.MethodPost,
	"load-node-property-schema":       http.MethodPost,
	"get-node-icon":                   http.MethodGet,
	"get-expression-grammar":          http.MethodGet,
	"list-credential-types":           http.MethodGet,
	"test-credential-payload":         http.MethodPost,
	"set-datastore-column-unique":     http.MethodPut,
	"get-datastore-endpoint-workflow": http.MethodGet,
	"upload-datastore-file":           http.MethodPut,
	"download-datastore-file":         http.MethodGet,
	"clear-datastore-file":            http.MethodDelete,
	"list-variables":                  http.MethodGet,
	"create-variable":                 http.MethodPost,
	"update-variable":                 http.MethodPut,
	"delete-variable":                 http.MethodDelete,
	"create-tenant":                   http.MethodPost,
	"update-tenant":                   http.MethodPatch,
	"get-tenant-usage":                http.MethodGet,
	"create-tenant-api-key":           http.MethodPost,
	"create-tenant-user":              http.MethodPost,
	"disable-tenant-user":             http.MethodPost,
	"enable-tenant-user":              http.MethodPost,
	"set-tenant-user-password":        http.MethodPost,
	"list-api-keys":                   http.MethodGet,
	"create-api-key":                  http.MethodPost,
	"revoke-api-key":                  http.MethodDelete,
	"list-endpoints":                  http.MethodGet,
	"get-endpoints-openapi":           http.MethodGet,
	"get-endpoint-host":               http.MethodGet,
	"set-endpoint-host":               http.MethodPut,
	"list-endpoint-hosts":             http.MethodGet,
	"remove-endpoint-host":            http.MethodDelete,
	"delete-endpoint-host":            http.MethodDelete,
	"list-endpoint-requests":          http.MethodGet,
	"get-endpoint-stats":              http.MethodGet,
	"list-endpoint-keys":              http.MethodGet,
	"create-endpoint-key":             http.MethodPost,
	"delete-endpoint-key":             http.MethodDelete,
	"get-overview":                    http.MethodGet,
	"get-usage":                       http.MethodGet,
	"list-notification-deliveries":    http.MethodGet,
	"create-embed-session":            http.MethodPost,
}

// readingPosts are operations served as POST that change nothing: they take a
// body too large or too structured for a query string, and answer from it. The
// method alone would call them writes, which would hide these reads from a
// client's auto-approval and put `--skills-used` on verbs with nothing to
// record it on.
var readingPosts = map[string]bool{
	"validate-workflow-document": true,
	"eval-expression":            true,
	"load-node-property-options": true,
	"load-node-property-schema":  true,
	"convert-workflow-fragment":  true,
	"check-updates":              true,
}

// idempotentPosts are writes served as POST whose second call, with the same
// arguments, changes nothing the first did not: activating an active workflow,
// deactivating an inactive one, publishing the published revision, disabling a
// disabled account, promoting what is promoted, cancelling a cancelled execution and clearing an empty table
// all answer the same state.
var idempotentPosts = map[string]bool{
	"activate-workflow":        true,
	"deactivate-workflow":      true,
	"cancel-execution":         true,
	"clear-datastore":          true,
	"publish-workflow-version": true,
	"promote-workflow-staging": true,
	"disable-tenant-user":      true,
	"enable-tenant-user":       true,
	// A PATCH rather than a POST, and an idempotent one: the body is a JSON
	// merge patch, which says what each field becomes, never how it changes.
	"update-tenant": true,
}

// overwritingWrites are writes that need no --yes and still replace something
// the server does not keep a copy of: the old values of a row or a schedule are
// gone once new ones are stored. They are called destructive, so a client warns
// about them, without asking for the consent a guarded verb needs. An edit of a
// workflow is absent, because it appends a revision and the old one stays.
var overwritingWrites = map[string]bool{
	"update-datastore-rows": true,
	"upsert-datastore-row":  true,
	"import-datastore-rows": true,
	"set-workflow-metadata": true,
	"upload-datastore-file": true,
}

// localVerbEffects describes the verbs that drive no API operation. They read
// or write this machine's files, not the server's state.
var localVerbEffects = map[string]verbEffect{
	"version":       {readOnly: true},
	"help":          {readOnly: true},
	"context":       {readOnly: true},
	"pack validate": {readOnly: true},
	"pack list":     {readOnly: true},
	"skills list":   {readOnly: true},
	"skills show":   {readOnly: true},
	"skills check":  {readOnly: true},
	// They change the packs directory a server reads at startup, and an install
	// with --replace or an uninstall removes the pack that was there.
	"pack install":   {destructive: true, localMutator: true},
	"pack uninstall": {destructive: true, localMutator: true},
	// It writes the bundle to --out, which may already hold a file.
	"skills export": {destructive: true, idempotent: true},
	// --force overwrites files that differ from the bundle.
	"skills install": {destructive: true, idempotent: true, localMutator: true},
	// It writes the token into the configuration file.
	"auth login": {destructive: true, idempotent: true, localMutator: true},
	// It deletes the stored token.
	"auth logout": {destructive: true, idempotent: true, localMutator: true},
}

// verbEffect is what a verb does, as the MCP annotations describe it.
type verbEffect struct {
	// readOnly is a verb that changes nothing, on the server or on this
	// machine.
	readOnly bool
	// destructive is a write that may remove or replace something; it means
	// nothing on a read.
	destructive bool
	// idempotent is a write whose repetition with the same arguments has no
	// further effect; it means nothing on a read.
	idempotent bool
	// serverWrite is a verb whose operation changes the server's state, which
	// is where `--skills-used` is recorded.
	serverWrite bool
	// localMutator is a verb that changes this machine's files rather than the
	// server's. The CLI runs it unguarded — a person typing `auth logout` has
	// decided — but an MCP tool call is a model's decision, so the adapter asks
	// it for the same `confirm: true` a guarded verb needs.
	localMutator bool
}

// localWriteFlags are flags that make a reading verb write a file on this
// machine. A verb that has one is not read-only, because the file it writes may
// replace one that was there.
var localWriteFlags = []string{"out", "out-dir"}

// effectOf derives a verb's effect from its operation's method, its guard and
// the flags it registers.
func effectOf(verb Verb) verbEffect {
	if verb.Path == apiVerbPath {
		// The escape hatch reaches any operation, so it is described by the
		// worst one: a call may delete, and nothing about it is known until
		// the operation id is resolved.
		return verbEffect{destructive: true, serverWrite: true}
	}

	if effect, local := localVerbEffects[verb.Path]; local {
		return effect
	}

	if mcpServerModes[verb.Path] {
		// The two ways this process runs as a server are neither tools nor
		// a client's write: they make no request of their own to describe.
		return verbEffect{}
	}

	method := verbOperationMethods[verb.Operation]

	var effect verbEffect
	switch {
	case method == http.MethodGet || method == http.MethodHead || readingPosts[verb.Operation]:
		effect.readOnly = true
	default:
		effect.serverWrite = true
		effect.idempotent = method == http.MethodPut || method == http.MethodDelete || idempotentPosts[verb.Operation]
		effect.destructive = method == http.MethodDelete || verb.Guarded || overwritingWrites[verb.Operation]
	}

	if effect.readOnly && writesLocalFiles(verb) {
		effect = verbEffect{destructive: true, idempotent: true}
	}

	return effect
}

// writesLocalFiles reports whether the verb registers a flag that writes a file
// on this machine.
func writesLocalFiles(verb Verb) bool {
	if verb.Flags == nil {
		return false
	}

	names := verbFlagNames(verb)
	for _, name := range localWriteFlags {
		if names[name] {
			return true
		}
	}

	return false
}

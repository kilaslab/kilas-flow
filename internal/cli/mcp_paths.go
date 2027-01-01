package cli

// Path arguments over `mcp serve --http`.
//
// A tool is a CLI verb, and some verbs take a path: a document to send, a file
// to write a response into, a directory to import from or export to, a pack to
// validate, a harness directory to install skills into. Over stdio the caller
// is the person who started the server, and a path is theirs to name. Over HTTP
// the caller is whoever holds the bearer token, and may be on another machine:
// a path would let them read this machine's files (a "workflow document" at
// /etc/passwd, a request body from a key file) and write over them (a response
// body saved to ~/.bashrc). So over HTTP:
//
//   - by default a path argument is refused before the verb runs, with a
//     sentence that says how to pass the content inline instead, and the tool
//     list leaves the property out, so a client is not offered what it cannot
//     use. A tool that has no use without a path (pack_validate, skills_install,
//     skills_check) is not listed at all;
//   - with --http-allow-paths <dir> the operator lends one directory: every path
//     a tool call names is resolved inside it through os.Root (files.go), and the
//     tool list says so.
//
// Either way the verb itself opens paths through the localFiles the call was
// given (deniedFiles or rootedFiles), so a path this table does not know about
// is still refused rather than opened — the table is for clear messages and an
// honest listing, the filesystem layer is what enforces. A test drives every
// tool with every string argument pointing at a file and fails when the layer
// sees a path this table does not declare.
//
// `auth logout` is not a path argument but is withheld over HTTP in both modes:
// it deletes the token in this machine's CLI configuration file, which belongs
// to the operator and is never inside a directory the operator lent. `pack list`
// is withheld for the same reason: it finds the packs directory through the
// server's own configuration. `pack install` and `pack uninstall` are not tools
// at all, over stdio either (mcpWithheldVerbs says why).

import (
	"bytes"
	"fmt"
	"sort"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/mcp"
)

// mcpPaths is how a server treats path arguments.
type mcpPaths int

const (
	// The zero value is stdio: a path is the caller's own, resolved by the
	// operating system, so nothing checks for it by name.
	_ mcpPaths = iota
	// mcpPathsRefused is HTTP without --http-allow-paths: no path is opened.
	mcpPathsRefused
	// mcpPathsConfined is HTTP with --http-allow-paths: a path is opened only
	// inside the directory the operator named.
	mcpPathsConfined
)

// mcpPathUse is how a property names a path.
type mcpPathUse int

const (
	// mcpPathValue is a property whose value is a path. "-" is standard input
	// or output, not a path, and is left to the verb.
	mcpPathValue mcpPathUse = iota
	// mcpPathAtFile is a property that takes its content inline, or reads it
	// from a file when the value starts with "@".
	mcpPathAtFile
	// mcpPathCompanion is a property that does nothing without a path beside
	// it (workflow export's all, which needs out_dir).
	mcpPathCompanion
	// mcpPathResolved is a property that selects a directory on this machine
	// without spelling a path (skills install's target and scope); it matters
	// only to a tool that is withheld when paths are refused.
	mcpPathResolved
)

// mcpPathArgument is one property that names a path, with what a caller
// should do instead when it cannot.
type mcpPathArgument struct {
	use mcpPathUse
	// instead is the sentence that tells a caller refused a path what to pass
	// instead. Empty for a property of a withheld tool.
	instead string
}

// mcpPathArguments are the properties that name a path, by verb path and then
// by property name.
var mcpPathArguments = map[string]map[string]mcpPathArgument{
	apiVerbPath: {
		"body":      {mcpPathAtFile, "pass the request body inline as body (JSON)"},
		"body_file": {mcpPathValue, "pass the request body inline as body (JSON)"},
		"out":       {mcpPathValue, "leave out out, or pass \"-\", and the response body comes back in the result"},
	},
	"credential create":     {"file": {mcpPathValue, "pass the credential document inline as document"}},
	"credential update":     {"file": {mcpPathValue, "pass the credential document inline as document"}},
	"datastore create":      {"columns": {mcpPathAtFile, "pass the columns inline as a JSON array"}},
	"datastore export":      {"out": {mcpPathValue, "leave out out, or pass \"-\", and the CSV comes back in the result"}},
	"datastore rows import": {"file": {mcpPathValue, "pass the rows inline as document"}},
	"datastore rows insert": {"values": {mcpPathAtFile, "pass the values inline as a JSON object"}},
	"datastore rows update": {"values": {mcpPathAtFile, "pass the values inline as a JSON object"}},
	"datastore rows upsert": {"values": {mcpPathAtFile, "pass the values inline as a JSON object"}},
	"node options":          {"parameters": {mcpPathAtFile, "pass the parameters inline as a JSON object"}},
	"pack validate":         {"pack_directory_or_pack_json": {mcpPathValue, ""}},
	"run": {
		"input":      {mcpPathAtFile, "pass the input inline as input (a JSON object)"},
		"input_file": {mcpPathValue, "pass the input inline as input (a JSON object)"},
	},
	"skills check":              {"target": {mcpPathResolved, ""}, "scope": {mcpPathResolved, ""}},
	"skills export":             {"out": {mcpPathValue, "leave out out, or pass \"-\", and the bundle comes back in the result"}},
	"skills install":            {"target": {mcpPathResolved, ""}, "scope": {mcpPathResolved, ""}},
	"embed create-session":      {"file": {mcpPathValue, "pass the embed session document inline as document"}},
	"tenant update":             {"settings": {mcpPathAtFile, "pass the settings inline as settings (a JSON object)"}},
	"tenant users create":       {"file": {mcpPathValue, "pass the account document inline as document"}},
	"tenant users set-password": {"file": {mcpPathValue, "pass the password document inline as document"}},
	"workflow create":           {"file": {mcpPathValue, "pass the workflow document inline as document"}},
	"workflow export": {
		"out":     {mcpPathValue, "leave out out and the export comes back in the result"},
		"out_dir": {mcpPathValue, "export one workflow per call, without out, and each export comes back in its result"},
		"all":     {mcpPathCompanion, "export one workflow per call, without out, and each export comes back in its result"},
	},
	"workflow import": {
		"file": {mcpPathValue, "pass the n8n workflow inline as document"},
		"dir":  {mcpPathValue, "import one workflow per call, inline as document"},
	},
	"workflow import-all": {
		"file": {mcpPathValue, "pass the n8n workflows inline as document, a list"},
		"dir":  {mcpPathValue, "pass the n8n workflows inline as document, a list"},
	},
	"workflow update":   {"file": {mcpPathValue, "pass the workflow document inline as document"}},
	"workflow validate": {"file": {mcpPathValue, "pass the workflow document inline as document"}},
	"workflow convert":  {"file": {mcpPathValue, "pass the n8n JSON inline as document"}},
	"workflow run-draft": {
		"file":       {mcpPathValue, "pass the workflow document inline as document"},
		"input":      {mcpPathAtFile, "pass the input inline as input (a JSON object)"},
		"input_file": {mcpPathValue, "pass the input inline as input (a JSON object)"},
	},
	"workflow set-metadata": {"metadata": {mcpPathAtFile, "pass the metadata inline as a JSON object"}},
	"exec binary":           {"out": {mcpPathValue, "leave out out and the file comes back in the result"}},
	"event publish": {
		"payload":     {mcpPathAtFile, "pass the payload inline as JSON"},
		"custom_data": {mcpPathAtFile, "pass the labels inline as a JSON object"},
	},
	"tool call": {
		"input":       {mcpPathAtFile, "pass the input inline as a JSON object"},
		"context":     {mcpPathAtFile, "pass the context inline as a JSON object"},
		"custom_data": {mcpPathAtFile, "pass the labels inline as a JSON object"},
	},
	"node schema":             {"parameters": {mcpPathAtFile, "pass the parameters inline as a JSON object"}},
	"node icon":               {"out": {mcpPathValue, "leave out out and the icon comes back in the result"}},
	"credential test-payload": {"file": {mcpPathValue, "pass the credential payload inline as document"}},
	"datastore files upload":  {"from": {mcpPathValue, "pass the file's content inline as text or base64"}},
	"datastore files download": {
		"out": {mcpPathValue, "leave out out and the file comes back in the result"},
	},
}

// mcpFilesystemVerbs are the verbs with no use over HTTP unless the operator
// lent a directory: every call reads or writes this machine's files. The
// sentence finishes "<tool> is not available over this HTTP server: it …".
var mcpFilesystemVerbs = map[string]string{
	"pack validate":  "validates a pack directory or pack.json on the machine the server runs on",
	"skills install": "writes the skills bundle into a directory on the machine the server runs on",
	"skills check":   "reads an installed skills bundle on the machine the server runs on",
}

// mcpHTTPWithheldVerbs are withheld over HTTP whatever the operator lent.
var mcpHTTPWithheldVerbs = map[string]string{
	"auth logout": "it deletes the token stored in the CLI configuration file of the machine the server runs on, " +
		"which belongs to that machine's operator; run `kilasflow auth logout` there",
	"pack list": "it reads the server configuration and the packs directory of the machine the server runs on, " +
		"which belong to that machine's operator; node_list names the node types a server serves",
}

// mcpPathsOverStdio is the advice every refusal ends with: where a path does
// work.
const mcpPathsOverStdio = "Local paths work over stdio, or over HTTP when the operator starts the server with --http-allow-paths <dir>."

// mcpConfinedNote is what a path property's description says when the operator
// lent a directory.
const mcpConfinedNote = " Over this HTTP server a path must lie inside the directory the operator allowed " +
	"(--http-allow-paths): a relative path is relative to that directory, and .., an absolute path elsewhere " +
	"and a symbolic link that leads out are refused."

// mcpConfinedResolvedNote is what a property that selects a directory without
// spelling a path says when the operator lent one: the project scope is the
// lent directory, and a destination outside it is refused.
const mcpConfinedResolvedNote = " Over this HTTP server the project scope is the directory the operator allowed " +
	"(--http-allow-paths), a relative dir:<path> resolves inside it, and a destination outside it is refused."

// mcpHTTPInstructions is added to the instructions over HTTP, so a model
// reads once what the individual descriptions say.
var mcpHTTPInstructions = map[mcpPaths]string{
	mcpPathsRefused: ` This server runs over HTTP, so an argument that would name a file on the server's machine is ` +
		`not offered: pass documents, bodies and inputs inline, and read exports from the result.`,
	mcpPathsConfined: ` This server runs over HTTP: an argument that names a file is resolved inside the one ` +
		`directory the operator allowed, and refused outside it.`,
}

// overHTTP is the catalogue as an HTTP server publishes it: the same tools,
// with path arguments left out (paths refused) or described as confined (paths
// confined), and the tools that have no use without this machine's filesystem
// withheld.
func (c *mcpCatalogue) overHTTP(paths mcpPaths) *mcpCatalogue {
	published := &mcpCatalogue{
		descriptors: make([]mcp.Tool, 0, len(c.descriptors)),
		byName:      make(map[string]*mcpTool, len(c.byName)),
		withheld:    make(map[string]string, len(c.withheld)+len(mcpFilesystemVerbs)+len(mcpHTTPWithheldVerbs)),
	}
	for name, reason := range c.withheld {
		published.withheld[name] = reason
	}

	for _, descriptor := range c.descriptors {
		tool := c.byName[descriptor.Name]

		if reason, withheld := mcpHTTPWithheldVerbs[tool.verb.Path]; withheld {
			published.withheld[tool.name] = reason

			continue
		}
		if reason, local := mcpFilesystemVerbs[tool.verb.Path]; local && paths == mcpPathsRefused {
			published.withheld[tool.name] = "it is not available over this HTTP server: it " + reason + ". " + mcpPathsOverStdio

			continue
		}

		published.descriptors = append(published.descriptors, tool.descriptorOverHTTP(descriptor, paths))
		published.byName[tool.name] = tool
	}

	return published
}

// descriptorOverHTTP rewrites one tool's descriptor for an HTTP server.
func (t *mcpTool) descriptorOverHTTP(descriptor mcp.Tool, paths mcpPaths) mcp.Tool {
	declared := mcpPathArguments[t.verb.Path]
	if len(declared) == 0 {
		return descriptor
	}

	properties, _ := descriptor.InputSchema["properties"].(map[string]any)
	rewritten := make(map[string]any, len(properties))
	for name, property := range properties {
		rewritten[name] = property
	}

	removed := make([]string, 0, len(declared))
	for _, name := range sortedKeys(declared) {
		argument := declared[name]
		property, published := rewritten[name].(map[string]any)
		if !published {
			continue
		}

		switch {
		case paths == mcpPathsConfined && argument.use == mcpPathResolved:
			rewritten[name] = describe(property, mcpConfinedResolvedNote)
		case paths == mcpPathsConfined:
			rewritten[name] = describe(property, mcpConfinedNote)
		case argument.use == mcpPathAtFile:
			rewritten[name] = describe(property, " Over this HTTP server @<file> is not available: "+argument.instead+".")
		default:
			delete(rewritten, name)
			removed = append(removed, name)
		}
	}

	// The inline document is described against file; with file gone it is
	// the one way in, and a description pointing at file would point at
	// nothing.
	if _, kept := rewritten["file"]; t.document && !kept {
		for _, flag := range t.flags {
			if flag.name == "file" {
				rewritten[mcpDocumentProperty] = mcpDocumentSchema(t.verb, flag.usage, false)
			}
		}
	}

	schema := make(map[string]any, len(descriptor.InputSchema))
	for key, value := range descriptor.InputSchema {
		schema[key] = value
	}
	schema["properties"] = rewritten
	descriptor.InputSchema = schema

	if len(removed) > 0 {
		descriptor.Description += " Over this HTTP server " + englishList(removed) +
			" would name files on the server's machine and " + plural(len(removed), "is", "are") + " not offered."
	}

	return descriptor
}

// describe appends a sentence to a property's description, on a copy: the
// stdio catalogue's property is shared with this one.
func describe(property map[string]any, note string) map[string]any {
	copied := make(map[string]any, len(property))
	for key, value := range property {
		copied[key] = value
	}
	description, _ := copied["description"].(string)
	copied["description"] = sentence(description) + note

	return copied
}

// englishList joins names the way a sentence lists them.
func englishList(names []string) string {
	if len(names) < 2 {
		return strings.Join(names, "")
	}

	return strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
}

// plural picks a verb form by count.
func plural(count int, one, many string) string {
	if count == 1 {
		return one
	}

	return many
}

// sortedKeys is a map's keys in order, so a description reads the same every
// run.
func sortedKeys[V any](values map[string]V) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)

	return keys
}

// pathRefusal answers a tool call over HTTP, without --http-allow-paths, that
// names a path: before the verb runs, with what to pass instead. It answers
// nothing (ok is false) for a call that names none.
func (t *mcpTool) pathRefusal(arguments map[string]any) (mcp.Result, bool) {
	declared := mcpPathArguments[t.verb.Path]

	for _, name := range sortedKeys(declared) {
		value, present := arguments[name]
		if !present || !namesAPath(declared[name].use, value) {
			continue
		}

		message := t.verb.Path + " cannot take " + name + " over this HTTP server: it names a file on the machine " +
			"the server runs on, which is not the caller's."
		if instead := declared[name].instead; instead != "" {
			message += " Instead, " + instead + "."
		}

		var out bytes.Buffer
		writeEnvelope(&out, Envelope{
			OK:    false,
			Error: &ErrorEnvelope{Code: "usage", Message: message + " " + mcpPathsOverStdio},
			Meta:  Meta{Operation: t.verb.Path},
		})

		return mcp.Text(out.String(), true), true
	}

	return mcp.Result{}, false
}

// namesAPath reports whether a value given to a path property names a path.
// A value of the wrong type is not judged here: the argument mapping refuses
// it with its own message.
func namesAPath(use mcpPathUse, value any) bool {
	switch use {
	case mcpPathAtFile:
		text, isText := value.(string)

		return isText && strings.HasPrefix(strings.TrimSpace(text), "@")
	case mcpPathCompanion:
		return value == true
	case mcpPathResolved:
		return true
	default:
		text, isText := value.(string)
		trimmed := strings.TrimSpace(text)

		return isText && trimmed != "" && trimmed != "-"
	}
}

// mcpAllowedPathsNotice is what the operator reads on stderr when a server
// lends a directory.
func mcpAllowedPathsNotice(dir string) string {
	return fmt.Sprintf("kilasflow: mcp serve: tool calls may read and write files under %s\n", dir)
}

package cli

import (
	"cmp"
	"encoding/base64"
	"flag"
	"io"
	"mime"
	"net/http"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/binary"
)

// datastoreFileVerbs are the data table verbs for the cells that hold files,
// the uniqueness of a column, and the REST workflow a table can be served by.
//
// Making a column unique is schema work, guarded like the other column verbs.
// Emptying a file cell deletes the file, so it asks for --yes, but a scoped
// token that may write rows may do it, as the server says.
func datastoreFileVerbs() []Verb {
	return []Verb{
		{
			Path:      "datastore columns unique",
			Example:   `kilasflow datastore columns unique "$DATASTORE_ID" code --unique true --yes`,
			Operation: "set-datastore-column-unique",
			Summary:   "make a column refuse repeated values, or allow them again (`--unique true|false`, guarded)",
			Args:      []Arg{arg("datastore id"), arg("column name")},
			Guarded:   true,
			Refusal:   "changes a data table's schema",
			Flags:     registerColumnUniqueFlags,
			Choices:   map[string]Choice{"unique": choice("true", "false")},
			Run:       runDatastoreColumnUnique,
			Human:     printResponse,
		},
		{
			Path:      "datastore endpoint-workflow",
			Example:   `kilasflow datastore endpoint-workflow "$DATASTORE_ID" --resource orders --operations list,get`,
			Operation: "get-datastore-endpoint-workflow",
			Summary:   "draft a workflow that serves a data table as a REST API, saving nothing (`--resource`, `--operations`)",
			Args:      []Arg{arg("datastore id")},
			Flags:     registerEndpointWorkflowFlags,
			Run:       runDatastoreEndpointWorkflow,
			Human:     printResponse,
		},
		{
			Path:      "datastore files upload",
			Example:   `kilasflow datastore files upload "$DATASTORE_ID" 1 invoice --text "paid" --name note.txt`,
			Operation: "upload-datastore-file",
			Summary:   "store a file in one row's file column, replacing the one it held (`--from <path>|-`, `--text` or `--base64`)",
			Args:      []Arg{arg("datastore id"), arg("row id"), arg("column name")},
			Flags:     registerFileUploadFlags,
			Run:       runDatastoreFileUpload,
			Human:     printResponse,
		},
		{
			Path:      "datastore files download",
			Example:   `kilasflow datastore files download "$DATASTORE_ID" 1 invoice --out note.txt`,
			Operation: "download-datastore-file",
			Summary:   "read the file one row's file column holds (`--out <path>` saves it)",
			Args:      []Arg{arg("datastore id"), arg("row id"), arg("column name")},
			Flags:     registerFileOutFlags,
			Run:       runDatastoreFileDownload,
			Human:     humanFile,
		},
		{
			Path:        "datastore files clear",
			Example:     `kilasflow datastore files clear "$DATASTORE_ID" 1 invoice --yes`,
			Operation:   "clear-datastore-file",
			Summary:     "empty one row's file column and delete the file (guarded)",
			Args:        []Arg{arg("datastore id"), arg("row id"), arg("column name")},
			Guarded:     true,
			ConsentOnly: true,
			Refusal:     "deletes the file a row holds",
			Run:         runDatastoreFileClear,
			Human:       printResponse,
		},
	}
}

// columnUniqueFlags carry the rule to set.
type columnUniqueFlags struct{ unique string }

// registerColumnUniqueFlags attaches --unique. It takes a word rather than
// being a switch, so leaving it out is a question and not an answer.
func registerColumnUniqueFlags(fs *flag.FlagSet) any {
	flags := &columnUniqueFlags{}
	fs.StringVar(&flags.unique, "unique", "", "true refuses repeated values, false allows them again (required)")

	return flags
}

// runDatastoreColumnUnique sets whether a column refuses repeated values.
func runDatastoreColumnUnique(ctx *Context, args []string) error {
	id, column, err := requireTwoIDs(args, "datastore id", "column name")
	if err != nil {
		return err
	}
	flags, err := verbFlags[columnUniqueFlags](ctx)
	if err != nil {
		return err
	}
	unique := strings.TrimSpace(flags.unique)
	if unique != "true" && unique != "false" {
		return usageError("--unique wants true or false; got %q", unique)
	}
	body := []byte(`{"unique":` + unique + `}`)

	return ctx.send(apiRequest{method: http.MethodPut, path: apiPathOf("datastores", id, "columns", column, "unique"), body: body}, column)
}

// endpointWorkflowFlags shape the drafted API.
type endpointWorkflowFlags struct{ resource, version, authentication, operations string }

// registerEndpointWorkflowFlags attaches the draft's parameters.
func registerEndpointWorkflowFlags(fs *flag.FlagSet) any {
	flags := &endpointWorkflowFlags{}
	fs.StringVar(&flags.resource, "resource", "", "path segment the API is served under, such as orders; defaults to one derived from the table's name")
	fs.StringVar(&flags.version, "version", "", "endpoint version; defaults to v1")
	fs.StringVar(&flags.authentication, "authentication", "", "apiKey (the default) answers callers holding an endpoint key; none answers anyone")
	fs.StringVar(&flags.operations, "operations", "", "comma-separated subset of list, get, create, update and delete; defaults to all five")

	return flags
}

// runDatastoreEndpointWorkflow drafts the REST workflow for a table.
func runDatastoreEndpointWorkflow(ctx *Context, args []string) error {
	id, err := requireOneID(args, "datastore id")
	if err != nil {
		return err
	}
	flags, err := verbFlags[endpointWorkflowFlags](ctx)
	if err != nil {
		return err
	}
	query := url.Values{}
	for name, value := range map[string]string{
		"resource": flags.resource, "version": flags.version,
		"authentication": flags.authentication, "operations": flags.operations,
	} {
		if value = strings.TrimSpace(value); value != "" {
			query.Set(name, value)
		}
	}

	return ctx.send(apiRequest{method: http.MethodGet, path: apiPathOf("datastores", id, "endpoint-workflow"), query: query}, id)
}

// fileUploadFlags carry the file: from a path, or inline.
//
// The flag is --from and not --file: --file is a JSON document everywhere else,
// and the MCP adapter offers every --file inline as an object.
type fileUploadFlags struct{ from, text, base64, name string }

// registerFileUploadFlags attaches the three sources and --name.
func registerFileUploadFlags(fs *flag.FlagSet) any {
	flags := &fileUploadFlags{}
	fs.StringVar(&flags.from, "from", "", "the file to upload: a path, or - for stdin")
	fs.StringVar(&flags.text, "text", "", "the file's content as text, instead of a path")
	fs.StringVar(&flags.base64, "base64", "", "the file's content as base64, instead of a path")
	fs.StringVar(&flags.name, "name", "", "the name the file downloads as; defaults to the path's own name")

	return flags
}

// content resolves the one source the caller gave into the file's bytes.
func (f *fileUploadFlags) content(ctx *Context) ([]byte, error) {
	given := 0
	for _, name := range []string{"from", "text", "base64"} {
		if ctx.Flags.wasProvided(name) {
			given++
		}
	}
	if given != 1 {
		return nil, usageError("pass the file one way: --from <path> (or - for stdin), --text or --base64")
	}

	switch {
	case ctx.Flags.wasProvided("text"):
		return []byte(f.text), nil
	case ctx.Flags.wasProvided("base64"):
		content, err := base64.StdEncoding.DecodeString(strings.TrimSpace(f.base64))
		if err != nil {
			return nil, usageError("--base64 is not base64: %v", err)
		}

		return content, nil
	case strings.TrimSpace(f.from) == "":
		return nil, usageError("--from names no file: pass a path, or - for stdin")
	case strings.TrimSpace(f.from) == "-":
		content, err := io.ReadAll(ctx.Env.Stdin)
		if err != nil {
			return nil, usageError("could not read the file from stdin: %v", err)
		}

		return content, nil
	default:
		content, err := ctx.Env.localFS().ReadFile(f.from)
		if err != nil {
			return nil, usageError("could not read the file %s: %v", f.from, err)
		}

		return content, nil
	}
}

// fileCell is the path of one row's file column.
func fileCell(args []string) (path, row string, err error) {
	id, row, column, err := requireThreeIDs(args, "datastore id", "row id", "column name")
	if err != nil {
		return "", "", err
	}
	if _, err := strconv.ParseInt(row, 10, 64); err != nil {
		return "", "", usageError("the row id is a number, as `kilasflow datastore rows` prints it; got %q", row)
	}

	return apiPathOf("datastores", id, "rows", row, "files", column), row, nil
}

// runDatastoreFileUpload stores a file in a row.
//
// The server reads the type from the bytes; the header only settles what the
// bytes cannot, so it is guessed from the name and is octet-stream otherwise.
func runDatastoreFileUpload(ctx *Context, args []string) error {
	path, row, err := fileCell(args)
	if err != nil {
		return err
	}
	flags, err := verbFlags[fileUploadFlags](ctx)
	if err != nil {
		return err
	}
	content, err := flags.content(ctx)
	if err != nil {
		return err
	}

	name := strings.TrimSpace(flags.name)
	if from := strings.TrimSpace(flags.from); name == "" && from != "" && from != "-" {
		name = filepath.Base(from)
	}
	query := url.Values{}
	if name != "" {
		query.Set("name", name)
	}
	contentType := cmp.Or(mime.TypeByExtension(filepath.Ext(name)), binary.TypeByName(name))
	if contentType == "" {
		contentType = "application/octet-stream"
	}

	return ctx.send(apiRequest{
		method: http.MethodPut, path: path, query: query,
		header: http.Header{"Content-Type": []string{contentType}}, body: content,
	}, row)
}

// runDatastoreFileDownload reads the file a row holds.
func runDatastoreFileDownload(ctx *Context, args []string) error {
	path, _, err := fileCell(args)
	if err != nil {
		return err
	}
	flags, err := verbFlags[fileOutFlags](ctx)
	if err != nil {
		return err
	}
	resp, err := ctx.Client.Do(ctx.Ctx, http.MethodGet, apiPath(path), nil, nil, nil)
	if err != nil {
		return err
	}

	return writeFile(ctx, flags.out, resp)
}

// runDatastoreFileClear empties a file cell. The operation answers with the
// row rather than with 204, so the row is the payload.
func runDatastoreFileClear(ctx *Context, args []string) error {
	path, row, err := fileCell(args)
	if err != nil {
		return err
	}

	return ctx.send(apiRequest{method: http.MethodDelete, path: path}, row)
}

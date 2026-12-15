package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"strconv"
	"strings"

	"github.com/danielgtaylor/huma/v2"

	"github.com/kilaslab/kilas-flow/internal/binary"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// executionBinaryInput names one file an execution stored.
type executionBinaryInput struct {
	ID       string `path:"id" minLength:"1" doc:"Execution identifier"`
	BinaryID string `path:"binaryId" minLength:"1" maxLength:"128" doc:"The id of a binary reference on one of the execution's items"`
	Download bool   `query:"download" doc:"Answer as an attachment to save, whatever the file's type"`
}

// inlineMediaTypes are the file types a browser may show in place. Each one
// renders as data and runs nothing: raster images, PDF, and text shown as
// text. Everything else — HTML, SVG, XML, scripts and anything unknown — is
// sent as an opaque download, because the response comes from this API's own
// origin and a page that rendered there would run with the reader's session.
var inlineMediaTypes = map[string]string{
	"image/png":        "image/png",
	"image/jpeg":       "image/jpeg",
	"image/gif":        "image/gif",
	"image/webp":       "image/webp",
	"image/avif":       "image/avif",
	"application/pdf":  "application/pdf",
	"text/plain":       "text/plain",
	"text/csv":         "text/plain",
	"text/markdown":    "text/plain",
	"application/json": "application/json",
}

// textCharsets are the declared charsets a text file keeps when it is sent.
// Any other, or none, is sent as UTF-8: a charset is only repeated when a
// browser decodes it as text and nothing else.
var textCharsets = map[string]bool{
	"utf-8": true, "us-ascii": true, "iso-8859-1": true, "windows-1252": true,
	"utf-16": true, "utf-16le": true, "utf-16be": true,
}

// maxReuseHops bounds the walk back through the runs a partial run reused
// outputs from. Each hop is one execution read; a chain longer than this is
// answered as not held rather than followed.
const maxReuseHops = 8

// binaryContentPolicy forbids everything a document could do if a browser
// rendered the response anyway: no scripts, no requests, no plugins, and a
// sandbox that gives it an origin of its own.
const binaryContentPolicy = "default-src 'none'; img-src 'self' data:; style-src 'unsafe-inline'; sandbox"

// WithBinaries lets the handler serve the files executions stored. Without
// it the binary operation answers 503, as an instance without payload storage
// holds no file to serve.
func (handler *Executions) WithBinaries(store binary.Store) *Executions {
	handler.binaries = store
	return handler
}

func (handler *Executions) registerBinary(api huma.API) {
	huma.Register(api, huma.Operation{
		OperationID: "get-execution-binary", Method: http.MethodGet, Path: "/executions/{id}/binary/{binaryId}",
		Summary: "Read a file an execution stored",
		Description: "Streams the contents of one binary reference found on an item of the execution's node runs, " +
			"held to the same tenant and workflow ownership as reading the execution. Raster images, PDF, plain " +
			"text, CSV and JSON answer inline with their own type; every other type answers as " +
			"application/octet-stream with an attachment disposition, and download=true asks for the attachment " +
			"whatever the type. A file a partial run reused from an earlier run of the workflow is read from that " +
			"run. A reference the execution's items do not carry answers 404, and so does one whose contents the " +
			"server no longer holds (or never held for this run: pinned data, a sub-workflow's file).",
		Tags: []string{"Executions"},
		Responses: map[string]*huma.Response{
			"200": {
				Description: "The file's bytes",
				Content:     map[string]*huma.MediaType{"application/octet-stream": {}},
			},
		},
	}, handler.Binary)
}

// Binary streams one stored file of an execution.
//
// The reference must be on one of the execution's own items: the store is
// keyed by tenant and execution already, and the item is where the file's
// name and type live, so a reference that is not there has nothing to answer
// with.
func (handler *Executions) Binary(ctx context.Context, input *executionBinaryInput) (*huma.StreamResponse, error) {
	if handler.controller == nil {
		return nil, huma.Error503ServiceUnavailable("execution runtime unavailable")
	}
	if handler.binaries == nil {
		return nil, huma.Error503ServiceUnavailable("binary storage is not configured on this server")
	}
	record, err := handler.controller.Get(ctx, handler.tenants.Resolve(ctx), input.ID)
	if err != nil {
		return nil, executionLookupProblem(ctx, err)
	}
	if err := handler.ownsExecution(ctx, record); err != nil {
		return nil, err
	}
	reference, found := findBinaryReference(record, input.BinaryID)
	if !found {
		return nil, huma.Error404NotFound("the execution has no file with this id")
	}
	body, stored, err := handler.openBinary(ctx, record, reference.ID)
	if errors.Is(err, binary.ErrNotFound) {
		return nil, huma.Error404NotFound("this execution holds no contents for the file: they were removed, " +
			"or the file came from pinned data or a sub-workflow's run")
	}
	if err != nil {
		return nil, serverProblem(ctx, "binary lookup failed", err)
	}
	contentType, inline := binaryContentType(reference.MediaType)
	disposition := binaryDisposition(reference.FileName, inline && !input.Download)
	return &huma.StreamResponse{
		Body: func(stream huma.Context) {
			defer body.Close()
			stream.SetHeader("Content-Type", contentType)
			stream.SetHeader("Content-Disposition", disposition)
			stream.SetHeader("Content-Length", strconv.FormatInt(stored.Size, 10))
			stream.SetHeader("X-Content-Type-Options", "nosniff")
			stream.SetHeader("Content-Security-Policy", binaryContentPolicy)
			stream.SetHeader("Cache-Control", "private, no-store")
			_, _ = io.Copy(stream.BodyWriter(), body)
		},
	}, nil
}

// openBinary reads a file's contents for an execution.
//
// A file a node made in this run is held under this execution. A partial run
// ("Execute step") does not run the nodes it reuses: their earlier output,
// file references included, is fed again, and the bytes stay where the run
// that made them stored them. So a file not held here is looked for along the
// runs this one reused from, each read with the caller's tenant, held to the
// same workflow and ownership, and required to carry the reference itself.
func (handler *Executions) openBinary(ctx context.Context, record execution.Record, id string) (io.ReadCloser, workflow.BinaryRef, error) {
	current := record
	for hop := 0; ; hop++ {
		body, stored, err := handler.binaries.Get(binary.Scope{TenantID: current.TenantID, ExecutionID: current.ID}, id)
		if !errors.Is(err, binary.ErrNotFound) || current.ReusedExecutionID == "" || hop >= maxReuseHops {
			return body, stored, err
		}
		previous, err := handler.controller.Get(ctx, handler.tenants.Resolve(ctx), current.ReusedExecutionID)
		if errors.Is(err, repository.ErrNotFound) {
			return nil, workflow.BinaryRef{}, binary.ErrNotFound
		}
		if err != nil {
			return nil, workflow.BinaryRef{}, err
		}
		if previous.TenantID != record.TenantID || previous.WorkflowID != record.WorkflowID || handler.ownsExecution(ctx, previous) != nil {
			return nil, workflow.BinaryRef{}, binary.ErrNotFound
		}
		if _, carried := findBinaryReference(previous, id); !carried {
			return nil, workflow.BinaryRef{}, binary.ErrNotFound
		}
		current = previous
	}
}

// executionLookupProblem is the answer for an execution that could not be
// read: 404 when there is none, a logged 500 otherwise.
func executionLookupProblem(ctx context.Context, err error) error {
	if errors.Is(err, repository.ErrNotFound) {
		return huma.Error404NotFound("execution not found")
	}
	return serverProblem(ctx, "execution lookup failed", err)
}

// findBinaryReference looks for a reference on any item a node of the
// execution read or wrote. Inputs are searched as well as outputs because a
// node's input can carry a file no output in this record names: the trigger
// input a run was started with, for one.
func findBinaryReference(record execution.Record, id string) (workflow.BinaryRef, bool) {
	for _, run := range record.NodeRuns {
		var outputs [][]workflow.Item
		if len(run.Output) > 0 && json.Unmarshal(run.Output, &outputs) == nil {
			for _, port := range outputs {
				if reference, found := referenceAmong(port, id); found {
					return reference, true
				}
			}
		}
		var inputs map[string][]workflow.Item
		if len(run.Input) > 0 && json.Unmarshal(run.Input, &inputs) == nil {
			for _, port := range inputs {
				if reference, found := referenceAmong(port, id); found {
					return reference, true
				}
			}
		}
	}
	return workflow.BinaryRef{}, false
}

func referenceAmong(items []workflow.Item, id string) (workflow.BinaryRef, bool) {
	for _, item := range items {
		for _, reference := range item.Binary {
			if reference.ID == id {
				return reference, true
			}
		}
	}
	return workflow.BinaryRef{}, false
}

// binaryContentType is the type a stored file is sent as, and whether it may
// be shown in place. The type on the item came from whoever made the file, so
// only its essence is read and only an allowlisted essence is repeated.
func binaryContentType(declared string) (string, bool) {
	essence, params, err := mime.ParseMediaType(declared)
	if err != nil {
		return "application/octet-stream", false
	}
	if sent, ok := inlineMediaTypes[strings.ToLower(essence)]; ok {
		if sent == "text/plain" {
			charset := strings.ToLower(strings.TrimSpace(params["charset"]))
			if !textCharsets[charset] {
				charset = "utf-8"
			}
			return sent + "; charset=" + charset, true
		}
		return sent, true
	}
	return "application/octet-stream", false
}

// binaryDisposition names the file for a save dialog. The name came from the
// workflow, so it is reduced to its last path segment and encoded by the mime
// package, which quotes or RFC 2231-encodes whatever needs it.
func binaryDisposition(fileName string, inline bool) string {
	kind := "attachment"
	if inline {
		kind = "inline"
	}
	name := strings.TrimSpace(fileName)
	if index := strings.LastIndexAny(name, `/\`); index >= 0 {
		name = name[index+1:]
	}
	name = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, name)
	if name == "" || name == "." || name == ".." {
		return kind
	}
	formatted := mime.FormatMediaType(kind, map[string]string{"filename": name})
	if formatted == "" {
		return kind
	}
	return formatted
}

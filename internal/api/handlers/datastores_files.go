package handlers

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/danielgtaylor/huma/v2"

	"github.com/kilaslab/kilas-flow/internal/datastore"
)

// File cells (FEAT-27g2za): one file per row in a file column, uploaded,
// downloaded and cleared at /datastores/{id}/rows/{rowId}/files/{column}.
// The path sits under rows, so the scope gate reads it like every other row
// operation — GET needs datastore:read, PUT and DELETE need datastore:write —
// and ownsDatastore confines an embed session to its own table, answering
// any other as unknown. A row read returns a file cell's metadata, never its
// bytes; only the download below serves them.

type fileCellPathInput struct {
	ID     string `path:"id" minLength:"1" doc:"Datastore identifier"`
	RowID  int64  `path:"rowId" doc:"Row identifier"`
	Column string `path:"column" minLength:"1" doc:"Name of a file column"`
}

// uploadFileCellInput spells the path out rather than embedding
// fileCellPathInput: huma reads no parameters from an embedded struct here.
type uploadFileCellInput struct {
	ID     string `path:"id" minLength:"1" doc:"Datastore identifier"`
	RowID  int64  `path:"rowId" doc:"Row identifier"`
	Column string `path:"column" minLength:"1" doc:"Name of a file column"`
	Name   string `query:"name" maxLength:"1024" doc:"The file's name, as it should download. A path is reduced to its last element; control characters are dropped; at most 255 bytes are kept. Defaults to \"file\""`
	// ContentType is the client's claim. The bytes decide whenever they
	// can; see datastore.ResolveFileType.
	ContentType string `header:"Content-Type" hidden:"true"`
	RawBody     []byte `contentType:"application/octet-stream" doc:"The file's bytes"`
}

// registerDatastoreFiles wires the three file-cell operations. The upload's
// body bound is the engine's per-file bound, so huma refuses a larger body
// with a 413 before it is buffered.
func (handler *Datastores) registerDatastoreFiles(api huma.API) {
	limit := datastore.DefaultMaxFileBytes
	if handler.store != nil && handler.store.MaxFileBytes() > 0 {
		limit = handler.store.MaxFileBytes()
	}
	path := "/datastores/{id}/rows/{rowId}/files/{column}"
	tags := []string{"Datastore rows"}
	binaryBody := &huma.MediaType{Schema: &huma.Schema{Type: "string", Format: "binary"}}
	huma.Register(api, huma.Operation{
		OperationID: "upload-datastore-file", Method: http.MethodPut, Path: path,
		Summary: "Upload a file to a cell",
		Description: "Stores the request body as the file in one row's file column, replacing the file the cell held, and returns the row. " +
			"The file's type is read from its bytes; the Content-Type header only refines what the bytes cannot tell (text/csv over text/plain, a .docx over a zip). " +
			"A column with an accept list refuses any other type with 415. A file past the server's per-file bound (datastore.max_file_bytes, 10 MiB by default) is refused with 413. " +
			"The row answers the cell as metadata: id, name, size, mimeType and sha256.",
		Tags:            tags,
		MaxBodyBytes:    limit,
		BodyReadTimeout: importBodyReadTimeout,
		RequestBody: &huma.RequestBody{
			Required: true,
			// Any Content-Type is taken as the client's claim; the document
			// names the neutral one so generated clients send it by default.
			Content: map[string]*huma.MediaType{"application/octet-stream": binaryBody},
		},
		SkipValidateBody: true,
	}, handler.UploadFile)
	huma.Register(api, huma.Operation{
		OperationID: "download-datastore-file", Method: http.MethodGet, Path: path,
		Summary: "Download a cell's file",
		Description: "Streams the file one row's file column holds. It is always sent as an attachment, with X-Content-Type-Options: nosniff, and a type a browser could run (HTML, SVG, XML, JavaScript) is sent as application/octet-stream. " +
			"A cell that holds no file answers 404.",
		Tags: tags,
		Responses: map[string]*huma.Response{
			"200": {
				Description: "The file's bytes.",
				Headers: map[string]*huma.Param{
					"Content-Disposition":    {Description: "attachment, with the file's name as filename (ASCII) and filename* (UTF-8, RFC 5987)", Schema: &huma.Schema{Type: "string"}},
					"X-Content-Type-Options": {Description: "nosniff", Schema: &huma.Schema{Type: "string"}},
					"X-File-SHA256":          {Description: "The SHA-256 of the file's bytes in hex, as the cell's metadata names it", Schema: &huma.Schema{Type: "string"}},
				},
				Content: map[string]*huma.MediaType{"application/octet-stream": binaryBody},
			},
		},
	}, handler.DownloadFile)
	huma.Register(api, huma.Operation{
		OperationID: "clear-datastore-file", Method: http.MethodDelete, Path: path,
		Summary:     "Clear a cell's file",
		Description: "Empties one row's file cell and deletes its file, and returns the row. Clearing an empty cell changes nothing.",
		Tags:        tags,
	}, handler.ClearFile)
}

// UploadFile stores one file in one cell.
func (handler *Datastores) UploadFile(ctx context.Context, input *uploadFileCellInput) (*rowOutput, error) {
	if handler.store == nil {
		return nil, huma.Error503ServiceUnavailable("datastore storage unavailable")
	}
	if err := handler.ownsDatastore(ctx, input.ID); err != nil {
		return nil, err
	}
	row, err := handler.store.PutFile(ctx, handler.tenants.Resolve(ctx).ID, input.ID, input.RowID, input.Column, datastore.FileUpload{
		Name: input.Name, ContentType: input.ContentType, Body: bytes.NewReader(input.RawBody),
	})
	if err != nil {
		return nil, handler.fileProblem(ctx, err)
	}
	return &rowOutput{Body: row}, nil
}

// ClearFile empties one cell.
func (handler *Datastores) ClearFile(ctx context.Context, input *fileCellPathInput) (*rowOutput, error) {
	if handler.store == nil {
		return nil, huma.Error503ServiceUnavailable("datastore storage unavailable")
	}
	if err := handler.ownsDatastore(ctx, input.ID); err != nil {
		return nil, err
	}
	row, err := handler.store.ClearFile(ctx, handler.tenants.Resolve(ctx).ID, input.ID, input.RowID, input.Column)
	if err != nil {
		return nil, handler.fileProblem(ctx, err)
	}
	return &rowOutput{Body: row}, nil
}

// DownloadFile streams one cell's file. The file is opened before the
// response starts, so a missing one is still a 404 rather than an empty 200.
func (handler *Datastores) DownloadFile(ctx context.Context, input *fileCellPathInput) (*huma.StreamResponse, error) {
	if handler.store == nil {
		return nil, huma.Error503ServiceUnavailable("datastore storage unavailable")
	}
	if err := handler.ownsDatastore(ctx, input.ID); err != nil {
		return nil, err
	}
	body, meta, err := handler.store.OpenFile(ctx, handler.tenants.Resolve(ctx).ID, input.ID, input.RowID, input.Column)
	if err != nil {
		return nil, handler.fileProblem(ctx, err)
	}
	return &huma.StreamResponse{
		Body: func(stream huma.Context) {
			defer body.Close()
			stream.SetHeader("Content-Type", datastore.ServedFileType(meta.MimeType))
			stream.SetHeader("Content-Disposition", AttachmentDisposition(meta.Name))
			stream.SetHeader("Content-Length", strconv.FormatInt(meta.Size, 10))
			stream.SetHeader("X-Content-Type-Options", "nosniff")
			// Opened directly in a tab, the file renders in an opaque
			// origin with nothing allowed to run or load.
			stream.SetHeader("Content-Security-Policy", "sandbox; default-src 'none'")
			stream.SetHeader("Cache-Control", "private, no-store")
			if meta.SHA256 != "" {
				stream.SetHeader("X-File-SHA256", meta.SHA256)
			}
			stream.SetStatus(http.StatusOK)
			_, _ = io.Copy(stream.BodyWriter(), body)
		},
	}, nil
}

// fileProblem maps the file operations' own refusals, then defers to the
// table's general mapping.
func (handler *Datastores) fileProblem(ctx context.Context, err error) error {
	if errors.Is(err, datastore.ErrFileStorageUnavailable) {
		return huma.Error503ServiceUnavailable(strings.TrimPrefix(err.Error(), "datastore: "))
	}
	var tooLarge *datastore.FileTooLargeError
	if errors.As(err, &tooLarge) {
		return huma.Error413RequestEntityTooLarge(strings.TrimPrefix(tooLarge.Error(), "datastore: "))
	}
	var refusedType *datastore.FileTypeError
	if errors.As(err, &refusedType) {
		return huma.NewError(http.StatusUnsupportedMediaType, strings.TrimPrefix(refusedType.Error(), "datastore: "))
	}
	if errors.Is(err, datastore.ErrFileNotFound) {
		return huma.Error404NotFound(strings.TrimPrefix(err.Error(), "datastore: "))
	}
	var notFile *datastore.NotAFileColumnError
	if errors.As(err, &notFile) {
		return fieldLocatedProblem(http.StatusUnprocessableEntity, "path.column", strings.TrimPrefix(notFile.Error(), "datastore: "))
	}
	var storage *datastore.FileStorageError
	if errors.As(err, &storage) {
		return serverProblem(ctx, "the file store failed", err)
	}
	if strings.Contains(err.Error(), "unknown column") || strings.Contains(err.Error(), "is reserved") {
		return fieldLocatedProblem(http.StatusUnprocessableEntity, "path.column", strings.TrimPrefix(err.Error(), "datastore: "))
	}
	return handler.problem(ctx, err)
}

// fieldLocatedProblem is a problem placed on a location other than the body.
func fieldLocatedProblem(status int, location, message string) error {
	return &huma.ErrorModel{
		Status: status, Title: http.StatusText(status), Detail: message,
		Errors: []*huma.ErrorDetail{{Message: message, Location: location}},
	}
}

// AttachmentDisposition is the Content-Disposition of a download: always an
// attachment, with the name twice (RFC 6266): filename= in ASCII for clients
// that read nothing else, every other byte replaced, and filename*= with the
// UTF-8 name percent-encoded (RFC 5987/8187), which a current browser
// prefers. Both are built by hand from a closed alphabet rather than quoted,
// so no character of a name can close the parameter or start another.
func AttachmentDisposition(name string) string {
	var fallback, encoded strings.Builder
	for _, r := range name {
		switch {
		case r < 0x20 || r == 0x7f || r > 0x7e || r == '"' || r == '\\' || r == '%' || r == ';':
			fallback.WriteByte('_')
		default:
			fallback.WriteRune(r)
		}
	}
	for _, b := range []byte(name) {
		if rfc5987AttrChar(b) {
			encoded.WriteByte(b)
			continue
		}
		fmt.Fprintf(&encoded, "%%%02X", b)
	}
	ascii := strings.TrimSpace(fallback.String())
	if ascii == "" || strings.Trim(ascii, "_.") == "" {
		ascii = "file"
	}
	return `attachment; filename="` + ascii + `"; filename*=UTF-8''` + encoded.String()
}

// rfc5987AttrChar is RFC 5987's attr-char: what a filename* value may carry
// without percent-encoding.
func rfc5987AttrChar(b byte) bool {
	switch {
	case b >= 'a' && b <= 'z', b >= 'A' && b <= 'Z', b >= '0' && b <= '9':
		return true
	}
	return strings.IndexByte("!#$&+-.^_`|~", b) >= 0
}

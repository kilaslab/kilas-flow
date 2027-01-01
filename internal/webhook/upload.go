package webhook

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/kilaslab/kilas-flow/internal/apischema"
	"github.com/kilaslab/kilas-flow/internal/binary"
	"github.com/kilaslab/kilas-flow/internal/chatfiles"
	"github.com/kilaslab/kilas-flow/internal/datastore"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/metrics"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/shutdown"
)

// The files of a request to a trigger that takes files, which is an API
// endpoint and a webhook whose author asked for it.
//
// form_files.go has what is different for a hosted form.
//
// They go from the connection to binary storage, under the ID of the run the
// request may start, and the run's input names them. Everything that can turn a
// caller away without the body has done so by then: the address, the rate
// limits, the credential, a full queue. What needs the body, its schema and the
// author's filter, comes after the last byte, so a request refused there had
// its files stored for a moment. They are deleted before it is answered, and a
// server that dies first leaves them to the sweep in package chatfiles.

const (
	// DefaultMaxUploadBytes bounds a request with files when nothing is
	// configured: two files of the largest size binary storage takes by
	// default.
	DefaultMaxUploadBytes = 32 << 20
	// maxSignedUploadBytes bounds one to a signed endpoint. Its signature is
	// over the whole body and a caller who does not hold the secret may have
	// nothing stored, so the body is held in memory until it is checked.
	maxSignedUploadBytes = 16 << 20
	// MaxUploadFiles and maxUploadParts bound the parts of one form.
	MaxUploadFiles = 50
	maxUploadParts = 1000
	// maxFileTypeBytes is the longest media type a file is kept with. RFC 6838
	// allows two names of 127 characters.
	maxFileTypeBytes = 255
	// bodyFileProperty is the binary property of a body that is a file itself,
	// where every node looks for a file unless it is told otherwise.
	bodyFileProperty = "data"
	// unnamedFile is the field of a file that came without one.
	unnamedFile = "file"
)

// FileNaming says how a trigger names the files of a request.
type FileNaming struct {
	// Prefix, when set, names them prefix0, prefix1, … in the order they came,
	// and a body that is a file prefix. Without it a file has the name of its
	// form field, numbered from 0 when the field came more than once, and a
	// body that is a file is `data`. Both are what n8n's Webhook does, whose
	// workflows read their files by these names.
	Prefix string
	// Fields, when set, is the file fields of a hosted form, each with the name
	// its files have. One that came with others is numbered from 0, after an
	// underscore, as in n8n's forms. Only these fields take files: what comes in
	// any other is part of the body, and so is a body that is no form.
	Fields map[string]string
}

func (kind TriggerKind) takesFiles(binding repository.WebhookBinding) (FileNaming, bool) {
	if kind.Files == nil {
		return FileNaming{}, false
	}
	return kind.Files(binding)
}

// takesUpload is takesFiles for a request whose body has this type: whether it
// is stored as it arrives.
func (kind TriggerKind) takesUpload(binding repository.WebhookBinding, contentType string) (FileNaming, bool) {
	naming, takesFiles := kind.takesFiles(binding)
	if naming.Fields != nil {
		return naming, takesFiles && isForm(contentType)
	}
	return naming, takesFiles && isUpload(binding, contentType)
}

// isUpload reports whether a body of this type is stored as it arrives.
func isUpload(binding repository.WebhookBinding, contentType string) bool {
	media := strings.ToLower(mediaType(contentType))
	return media == "multipart/form-data" || isFileType(media) || bodyIsFile(binding)
}

// bodyIsFile reports whether an endpoint declares its whole body as a file, which
// it then is whatever its type says: a CSV and a JSON document are files too.
func bodyIsFile(binding repository.WebhookBinding) bool {
	if binding.Endpoint == nil {
		return false
	}
	options, _ := binding.Parameters["options"].(map[string]any)
	schema, declared, err := apischema.Cached(options["bodySchema"])
	if err != nil || !declared {
		return false
	}
	whole, _ := schema.Files()
	return whole
}

// fileTypes are the application types that are files. The rest of the family is
// how APIs write data, and is decoded as a body.
var fileTypes = map[string]bool{
	"application/octet-stream": true, "binary/octet-stream": true, "application/pdf": true,
	"application/zip": true, "application/x-zip-compressed": true, "application/gzip": true, "application/x-gzip": true,
	"application/x-tar": true, "application/x-bzip2": true, "application/zstd": true,
	"application/x-7z-compressed": true, "application/x-rar-compressed": true,
	"application/msword": true, "application/rtf": true, "application/epub+zip": true, "application/postscript": true,
	"application/wasm": true, "application/java-archive": true,
}

func isFileType(media string) bool {
	family, name, _ := strings.Cut(media, "/")
	switch family {
	case "image", "audio", "video", "font", "model":
		return true
	case "application":
		if strings.HasPrefix(name, "vnd.") {
			// Office documents, but not a versioned JSON or XML API.
			return !strings.HasSuffix(name, "+json") && !strings.HasSuffix(name, "+xml")
		}
	}
	return fileTypes[media]
}

// bodyRefusal is a body that is not taken, with the status that says why.
type bodyRefusal struct {
	status int
	detail string
	// tooLarge says that one file is too large, and not the whole.
	tooLarge bool
	// cause is for the server's log, when it is the server's fault.
	cause error
}

func (refusal *bodyRefusal) Error() string { return refusal.detail }

func (refusal *bodyRefusal) Unwrap() error { return refusal.cause }

// refuseUnread answers a request whose body was not taken.
func (handler *Handler) refuseUnread(w http.ResponseWriter, released *http.Request, binding repository.WebhookBinding, err error) {
	var refusal *bodyRefusal
	refused := errors.As(err, &refusal)
	// An upload the stop cut short is told to come back, not that it is broken.
	// One that took too long looks like a caller that left, because net/http
	// ends the context at any read that fails, but that caller is still there.
	late := refused && refusal.status == http.StatusRequestTimeout
	if !late && handler.refuseEnded(w, released, binding.TenantID) {
		return
	}
	handler.count(binding.TenantID, metrics.WebhookRefused)
	status := http.StatusRequestEntityTooLarge
	if refused {
		status = refusal.status
		if status == http.StatusServiceUnavailable {
			w.Header().Set("Retry-After", strconv.Itoa(int(shutdown.RetryAfter/time.Second)))
		}
		if refusal.cause != nil {
			handler.logger.Error("the files of a request were not stored",
				"route", binding.Route, "workflow", binding.WorkflowID, "node", binding.NodeID, "error", refusal.cause)
		}
	}
	if page := handler.triggers.Lookup(binding.NodeType).Page; page != nil && wantsPage(released) {
		// Somebody pressed the button of a form, and reads a page.
		_, title, message := unreadForm(err)
		writeMessage(w, released, status, title, message, page.Form(Delivery{Request: released, Binding: binding}).Attribution)
		return
	}
	problem(w, status, err.Error())
}

// readUpload stores the files of an upload and returns the body the workflow
// sees, which describes them. Nothing is left stored when it fails.
func (handler *Handler) readUpload(r *http.Request, binding repository.WebhookBinding, naming FileNaming, contentType string) (body any, upload *chatfiles.Upload, err error) {
	limit := handler.limits.MaxUploadBytes
	if naming.Fields != nil {
		defer func() {
			var refusal *bodyRefusal
			if err != nil && !(errors.As(err, &refusal) && refusal.status == http.StatusServiceUnavailable) {
				drainForm(r, limit)
			}
		}()
	}
	return handler.storeUpload(r, binding, naming, contentType, limit)
}

func (handler *Handler) storeUpload(r *http.Request, binding repository.WebhookBinding, naming FileNaming, contentType string, limit int64) (any, *chatfiles.Upload, error) {
	if r.ContentLength > limit {
		return nil, nil, uploadTooLarge(limit)
	}
	if arriving := arrivalOf(r); arriving != nil {
		if err := arriving.begin(r.Context()); err != nil {
			return nil, nil, err
		}
	}
	body := http.MaxBytesReader(nil, r.Body, limit)
	if strings.ToLower(mediaType(contentType)) != "multipart/form-data" || bodyIsFile(binding) {
		return handler.storeBody(r, binding, naming, body, contentType)
	}
	_, parameters, err := mime.ParseMediaType(contentType)
	if err != nil || parameters["boundary"] == "" {
		return nil, nil, &bodyRefusal{status: http.StatusBadRequest, detail: "The multipart body names no boundary."}
	}
	upload, err := chatfiles.NewUpload(handler.binaries, binding.TenantID)
	if err != nil {
		return nil, nil, err
	}
	decoded, err := handler.readForm(multipart.NewReader(body, parameters["boundary"]), upload, binding, naming)
	if err == nil {
		// The form's end is not the body's. What comes after it says nothing,
		// but only once the body has ended does net/http notice a caller that
		// hangs up while it waits.
		if _, rest := io.Copy(io.Discard, body); rest != nil {
			err = unreadable(rest)
		}
	}
	if err != nil {
		handler.discardUpload(binding, upload)
		return nil, nil, err
	}
	return decoded, upload, nil
}

// readForm reads a form part by part. Its text fields are kept in memory and
// its files are not.
func (handler *Handler) readForm(form *multipart.Reader, upload *chatfiles.Upload, binding repository.WebhookBinding, naming FileNaming) (map[string]any, error) {
	decoded := map[string]any{}
	// What the item will hold of the form counts against the limit of any
	// other body.
	left := handler.limits.MaxBodyBytes
	var fields []string
	var described []map[string]any
	for parts := 0; ; parts++ {
		part, err := form.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, unreadable(err)
		}
		if parts == maxUploadParts {
			return nil, &bodyRefusal{status: http.StatusBadRequest, detail: fmt.Sprintf("The multipart body has more than %d parts.", maxUploadParts)}
		}
		// Made valid first: the item is written as JSON, where two names that
		// are not UTF-8 would become the same one and lose a file.
		name, fileName := strings.ToValidUTF8(part.FormName(), "\uFFFD"), part.FileName()
		if left -= int64(len(name)); left < 0 {
			return nil, handler.fieldsTooLarge()
		}
		if fileName == "" {
			if name == "" {
				continue
			}
			contents, err := io.ReadAll(io.LimitReader(part, left+1))
			if err != nil {
				return nil, unreadable(err)
			}
			if left -= int64(len(contents)); left < 0 {
				return nil, handler.fieldsTooLarge()
			}
			addFormField(decoded, name, string(contents))
			continue
		}
		if _, stored := naming.Fields[name]; naming.Fields != nil && !stored {
			// Not a field that hands files over: part of the item, as in a form
			// that has none.
			if name == "" {
				continue
			}
			if left -= int64(len(fileName) + len(part.Header.Get("Content-Type"))); left < 0 {
				return nil, handler.fieldsTooLarge()
			}
			contents, err := io.ReadAll(io.LimitReader(part, left+1))
			if err != nil {
				return nil, unreadable(err)
			}
			if left -= int64(len(contents)); left < 0 {
				return nil, handler.fieldsTooLarge()
			}
			addFormField(decoded, name, inlineFile(fileName, part.Header.Get("Content-Type"), contents))
			continue
		}
		if len(described) == MaxUploadFiles {
			return nil, &bodyRefusal{status: http.StatusBadRequest, detail: fmt.Sprintf("A request may bring at most %d files.", MaxUploadFiles)}
		}
		if name == "" {
			name = unnamedFile
		}
		declared := part.Header.Get("Content-Type")
		if left -= int64(len(fileName) + len(declared)); left < 0 {
			return nil, handler.fieldsTooLarge()
		}
		description, err := handler.storeFile(upload, binding, fileName, declared, part)
		if err != nil {
			return nil, err
		}
		fields, described = append(fields, name), append(described, description)
		addFormField(decoded, name, description)
	}
	for index, property := range naming.properties(fields) {
		upload.Files()[index].Property = property
		described[index]["binaryKey"] = property
	}
	return decoded, nil
}

// storeBody stores a body that is a file itself.
func (handler *Handler) storeBody(r *http.Request, binding repository.WebhookBinding, naming FileNaming, body io.Reader, contentType string) (any, *chatfiles.Upload, error) {
	buffered := bufio.NewReader(body)
	if _, err := buffered.Peek(1); errors.Is(err, io.EOF) {
		return nil, nil, nil
	} else if err != nil {
		return nil, nil, unreadable(err)
	}
	fileName := ""
	if _, parameters, err := mime.ParseMediaType(r.Header.Get("Content-Disposition")); err == nil {
		fileName = parameters["filename"]
	}
	if fileName == "" {
		fileName = "file" + extensionOf(contentType)
	}
	upload, err := chatfiles.NewUpload(handler.binaries, binding.TenantID)
	if err != nil {
		return nil, nil, err
	}
	description, err := handler.storeFile(upload, binding, fileName, contentType, buffered)
	if err != nil {
		handler.discardUpload(binding, upload)
		return nil, nil, err
	}
	property := bodyFileProperty
	if naming.Prefix != "" {
		property = naming.Prefix
	}
	upload.Files()[0].Property = property
	description["binaryKey"] = property
	return description, upload, nil
}

// storeFile stores one file and describes it as the item will. Its name and
// type are the caller's word: the name is reduced to one that is safe to show
// and to save under, and nothing here vouches for the type.
func (handler *Handler) storeFile(upload *chatfiles.Upload, binding repository.WebhookBinding, name, declared string, contents io.Reader) (map[string]any, error) {
	if handler.binaries == nil {
		handler.logger.Warn("a request with a file was refused: this server has no binary storage (binary.root)",
			"route", binding.Route, "workflow", binding.WorkflowID)
		return nil, &bodyRefusal{status: http.StatusUnsupportedMediaType, detail: "This server cannot take files."}
	}
	name = datastore.SanitizeFileName(name)
	media, contents := binary.Identify(declaredFileType(declared), name, contents)
	received, err := upload.Add(name, media, contents)
	switch {
	case errors.Is(err, binary.ErrTooLarge):
		return nil, &bodyRefusal{status: http.StatusRequestEntityTooLarge, detail: "A file in this request is larger than this server keeps.", tooLarge: true}
	case errors.Is(err, chatfiles.ErrStorage):
		return nil, &bodyRefusal{status: http.StatusInternalServerError, detail: "The file could not be stored.", cause: err}
	case err != nil:
		return nil, unreadable(err)
	}
	return map[string]any{
		"fileName": received.Stored.FileName, "mimeType": received.Stored.MediaType, "fileSize": float64(received.Stored.Size),
	}, nil
}

// properties names the files that came in these form fields.
func (naming FileNaming) properties(fields []string) []string {
	numbered := ""
	if naming.Fields != nil {
		numbered = "_"
	}
	base := func(field string) string {
		if name := naming.Fields[field]; name != "" {
			return name
		}
		// PHP and jQuery write a field that takes several files as photos[].
		if name := strings.TrimSuffix(field, "[]"); name != "" {
			return name
		}
		return unnamedFile
	}
	times, seen := map[string]int{}, map[string]int{}
	for _, field := range fields {
		times[base(field)]++
	}
	taken := map[string]bool{}
	properties := make([]string, len(fields))
	for index, field := range fields {
		name := base(field)
		switch {
		case naming.Prefix != "":
			name = naming.Prefix + strconv.Itoa(index)
		case times[name] > 1:
			seen[name]++
			name += numbered + strconv.Itoa(seen[name]-1)
		}
		// photo twice and a field that is itself called photo0.
		for taken[name] {
			name += "_"
		}
		taken[name], properties[index] = true, name
	}
	return properties
}

// declaredFileType is the type a caller declared, or application/octet-stream
// when they declared none that can be kept. What such a file is, binary.Identify
// says: not the machine's own list, which has a different length on each and
// makes a page of a file that is only named one.
func declaredFileType(declared string) string {
	media, _, err := mime.ParseMediaType(declared)
	if err != nil || !strings.Contains(media, "/") || len(media) > maxFileTypeBytes {
		return "application/octet-stream"
	}
	return media
}

// extensionOf is the extension of a file that came without a name, or none.
func extensionOf(contentType string) string {
	media := strings.ToLower(mediaType(contentType))
	switch media {
	case "application/octet-stream":
		return ""
	case "image/jpeg":
		// The first of several, by the alphabet, is one nobody uses.
		return ".jpg"
	case "text/plain":
		return ".txt"
	}
	if extensions, err := mime.ExtensionsByType(media); err == nil && len(extensions) > 0 {
		return extensions[0]
	}
	return ""
}

func uploadTooLarge(limit int64) *bodyRefusal {
	return &bodyRefusal{status: http.StatusRequestEntityTooLarge, detail: fmt.Sprintf("The request exceeds the %d byte limit of a request with files.", limit)}
}

func (handler *Handler) fieldsTooLarge() error {
	return &bodyRefusal{status: http.StatusRequestEntityTooLarge,
		detail: fmt.Sprintf("The form's text fields exceed the %d byte limit.", handler.limits.MaxBodyBytes)}
}

// unreadable is the refusal of a body that could not be read to its end.
func unreadable(err error) *bodyRefusal {
	var tooLarge *http.MaxBytesError
	switch {
	case errors.As(err, &tooLarge):
		return uploadTooLarge(tooLarge.Limit)
	case errors.Is(err, errUploadStopped):
		return &bodyRefusal{status: http.StatusServiceUnavailable, detail: shutdown.NotAcceptedDetail}
	case errors.Is(err, os.ErrDeadlineExceeded):
		return &bodyRefusal{status: http.StatusRequestTimeout, detail: "The request took too long to arrive."}
	}
	return &bodyRefusal{status: http.StatusBadRequest, detail: "The request body could not be read."}
}

// readSignedUpload is readSignedBody for an upload, which goes on from raw past
// the limit of other bodies. A signature is over the exact bytes and nothing is
// stored for a caller whose signature is wrong, so the whole of it is in
// memory: bounded in size, and in how many a workspace holds at once, because
// whoever is sending it has not been authenticated.
func (handler *Handler) readSignedUpload(r *http.Request, upload *arrival, raw []byte) ([]byte, int, error) {
	limit := max(min(handler.limits.MaxUploadBytes, maxSignedUploadBytes), handler.limits.MaxBodyBytes)
	if r.ContentLength > limit || int64(len(raw)) > limit {
		return nil, http.StatusRequestEntityTooLarge, uploadTooLarge(limit)
	}
	if err := upload.holdInMemory(r.Context()); err != nil {
		return nil, http.StatusServiceUnavailable, err
	}
	expected := limit
	if r.ContentLength > 0 {
		expected = r.ContentLength
	}
	upload.releases = append(upload.releases, holdUpload(handler.runner, upload.tenantID, expected))
	buffer := bytes.NewBuffer(raw)
	if _, err := buffer.ReadFrom(http.MaxBytesReader(nil, r.Body, limit-int64(len(raw)))); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			return nil, http.StatusRequestEntityTooLarge, uploadTooLarge(limit)
		}
		refusal := unreadable(err)
		return nil, refusal.status, refusal
	}
	r.Body = io.NopCloser(bytes.NewReader(buffer.Bytes()))
	return buffer.Bytes(), 0, nil
}

// discardUpload deletes the files of a request that started no run. The sweep
// settles what it cannot delete.
func (handler *Handler) discardUpload(binding repository.WebhookBinding, upload *chatfiles.Upload) {
	if err := upload.Discard(); err != nil {
		handler.logger.Error("the files of a refused request were not deleted; the next sweep tries again",
			"route", binding.Route, "workflow", binding.WorkflowID, "error", err)
	}
}

// queueUpload is queueDelivery for a request with files, which are stored
// already under the ID its run will have.
func (handler *Handler) queueUpload(w http.ResponseWriter, r, released *http.Request, binding repository.WebhookBinding, payload json.RawMessage, upload *chatfiles.Upload) (execution.Record, bool) {
	if !handler.admitDelivery(w, r, released, binding) || !handler.admitMonth(w, r, binding) {
		return execution.Record{}, false
	}
	queue := func(ctx context.Context, claim repository.QueuedClaim) (record execution.Record, err error) {
		runner, ok := handler.runner.(claimedRunner)
		if !ok {
			return record, errors.New("this runner cannot queue a request with files")
		}
		err = upload.Queue(ctx, payload, func(ctx context.Context, executionID string, input json.RawMessage) error {
			return handler.queuePublished(ctx, binding, func(binding repository.WebhookBinding) error {
				record, err = runner.QueueWebhookClaimed(ctx, executionID, claim, binding, input)
				return err
			})
		})
		if binding.Endpoint != nil && errors.Is(err, repository.ErrNotFound) {
			err = fmt.Errorf("%w: %w", errRouteChanged, err)
		}
		return record, err
	}
	return handler.acceptRun(w, r, binding, acceptance{
		executionID: upload.ExecutionID(),
		resume: func(ctx context.Context, _ string, claim repository.QueuedClaim) (execution.Record, error) {
			return queue(ctx, claim)
		},
		start: func(ctx context.Context) (execution.Record, error) { return queue(ctx, repository.QueuedClaim{}) },
	})
}

// checkedBody is the body as its schema is checked, with a File for each file.
// isFile says that the endpoint takes the whole body as one, a form's too.
func (delivery Delivery) checkedBody(isFile bool) any {
	if len(delivery.Upload.Files()) == 0 {
		return delivery.Body
	}
	form, isForm := delivery.Body.(map[string]any)
	if isFile || !isForm || !isFormBody(delivery.ContentType) {
		return checkedFile(delivery.Body)
	}
	checked := make(map[string]any, len(form))
	for name, value := range form {
		if list, isList := value.([]any); isList {
			files := make([]any, len(list))
			for index, entry := range list {
				files[index] = checkedFile(entry)
			}
			value = files
		}
		checked[name] = checkedFile(value)
	}
	return checked
}

// checkedFile is a file for what storeFile made of one. A form holds no other
// object: its fields are text.
func checkedFile(value any) any {
	described, isFile := value.(map[string]any)
	if !isFile {
		return value
	}
	size, _ := described["fileSize"].(float64)
	return apischema.File{Size: int64(size), Fields: described}
}

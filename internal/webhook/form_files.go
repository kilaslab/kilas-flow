package webhook

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/kilaslab/kilas-flow/internal/chatfiles"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/shutdown"
)

// The files somebody sends with a hosted form.
//
// A field of the kind formFieldUpload hands its files to the workflow as files.
// They are read as those of any other request are (see upload.go): from the
// connection to binary storage. A form trigger's page stores them under the run
// it may start. A later page belongs to a run that exists, so its files wait
// under an ID of their own until the answers were checked, and are handed over
// together with them. A page that is refused leaves none behind.
//
// The older kind, "file", is a file inside the item, in base64. Workflows that
// were saved with it read it that way, so it stays what it was, with the limit
// every other body has.

// formFieldUpload is a file field whose files reach the workflow as files.
const formFieldUpload = "upload"

// drainedForms is how many times the upload limit is read, and thrown away, of
// a form that is refused. A browser shows the answer only once it has sent
// everything, and an error of its own when the server stops listening.
const drainedForms = 4

// notInAName is what a binary property named after a label does without, as in
// n8n, whose workflows read their files by these names.
var notInAName = regexp.MustCompile(`[^0-9A-Za-z_]`)

// FormFiles says how the files of a form are named, and reports false for a
// form with no field that hands them over.
func FormFiles(form Form) (FileNaming, bool) {
	return formFiles(form, func(field FormField) string { return field.Label })
}

func formFiles(form Form, key func(FormField) string) (FileNaming, bool) {
	naming := FileNaming{Fields: map[string]string{}}
	for _, field := range form.Fields {
		if field.Kind == formFieldUpload {
			naming.Fields[field.Label] = notInAName.ReplaceAllString(key(field), "_")
		}
	}
	return naming, len(naming.Fields) > 0
}

// settleFileFields gives every upload field of a submission its one shape: a
// field that takes several files is a list, however many came, and one that got
// none is empty. What a program writes there instead of sending a file is no
// file, so it neither fills a required field nor looks like one to the workflow.
func settleFileFields(form Form, body any, upload *chatfiles.Upload) {
	fields, ok := body.(map[string]any)
	if !ok {
		return
	}
	for _, field := range form.Fields {
		if field.Kind != formFieldUpload {
			continue
		}
		files := []any{}
		if len(upload.Files()) > 0 {
			for _, entry := range asList(fields[field.Label]) {
				if _, isFile := entry.(map[string]any); isFile {
					files = append(files, entry)
				}
			}
		}
		switch {
		case field.Multiple || len(files) > 1:
			fields[field.Label] = files
		case len(files) == 1:
			fields[field.Label] = files[0]
		default:
			fields[field.Label] = nil
		}
	}
}

// drainForm reads on in a form that is refused, so that the person who sent it
// gets to see why. It takes a place among the uploads for that, or does not
// read on.
func drainForm(r *http.Request, limit int64) {
	arriving := arrivalOf(r)
	if r.ContentLength <= drainedForms*limit && (arriving == nil || arriving.begin(r.Context()) == nil) {
		_, _ = io.Copy(io.Discard, io.LimitReader(r.Body, drainedForms*limit))
	}
}

// fileLimit is the largest file a form can take, which its page says.
func (handler *Handler) fileLimit() int64 {
	limit := handler.limits.MaxUploadBytes
	if bounded, ok := handler.binaries.(interface{ MaxBytes() int64 }); ok {
		limit = min(limit, bounded.MaxBytes())
	}
	return limit
}

// sizeText is a number of bytes for a person.
func sizeText(bytes int64) string {
	if bytes >= 1<<20 {
		return strconv.FormatInt(bytes>>20, 10) + " MB"
	}
	return strconv.FormatInt(max(bytes>>10, 1), 10) + " KB"
}

// unreadForm is what a page says of a submission that was not taken: the title
// and the text, in English.
func unreadForm(err error) (status int, title, message string) {
	status = http.StatusRequestEntityTooLarge
	var refusal *bodyRefusal
	oneFile := false
	if errors.As(err, &refusal) {
		status, oneFile = refusal.status, refusal.tooLarge
	}
	title = "Submission rejected"
	switch {
	case oneFile:
		message = "One of the files is larger than this form accepts."
	case status == http.StatusRequestEntityTooLarge:
		message = "The submission is larger than this form accepts."
	case status == http.StatusRequestTimeout:
		message = "The files took too long to arrive. Please try again."
	case status == http.StatusServiceUnavailable:
		message = "The server is busy. Please try again in a moment."
	case status == http.StatusUnsupportedMediaType:
		message = "This form cannot take files at the moment."
	case status >= http.StatusInternalServerError:
		title, message = "Submission failed", "Your answers could not be recorded. Please try again."
	default:
		message = "The submission could not be read."
	}
	return status, title, message
}

// WithUploads lets the pages of waiting runs take files. They are read by the
// boundary the triggers' files go through, within the same limits: how large,
// how slow and how many at once.
func (handler *FormWaiting) WithUploads(files *Handler) *FormWaiting {
	handler.files = files
	return handler
}

// withFileLimit has a page say how large a file may be.
func (handler *FormWaiting) withFileLimit(form Form) Form {
	if handler.files != nil {
		form.FileLimit = handler.files.fileLimit()
	}
	return form
}

// readAnswers reads what was sent from a waiting run's page. The files, if it
// brought any, are the upload's until the run has them.
//
// released is the request as the server handed it over, which tells a stop from
// a hang-up; see serveBinding.
func (handler *FormWaiting) readAnswers(w http.ResponseWriter, r, released *http.Request, wait repository.Wait, form Form, key func(FormField) string) (any, *chatfiles.Upload, error) {
	contentType := r.Header.Get("Content-Type")
	naming, takesFiles := formFiles(form, key)
	if takesFiles && isForm(contentType) {
		if handler.files == nil {
			return nil, nil, &bodyRefusal{status: http.StatusUnsupportedMediaType, detail: "This server cannot take files."}
		}
		// A page belongs to a run rather than to a route. What reads the files
		// needs a binding only to know whose they are.
		binding := repository.WebhookBinding{TenantID: wait.TenantID, WorkflowID: wait.WorkflowID, NodeID: wait.NodeID}
		arrived := handler.files.arrive(w, r, released, binding)
		defer arrived()
		body, upload, err := handler.files.readUpload(r, binding, naming, contentType)
		if err != nil {
			var refusal *bodyRefusal
			if errors.As(err, &refusal) && refusal.cause != nil {
				handler.logger.Error("the files of a form page were not stored",
					"execution", wait.ExecutionID, "node", wait.NodeID, "error", refusal.cause)
			}
			return nil, nil, err
		}
		settleFileFields(form, body, upload)
		return body, upload, nil
	}
	limit := handler.limits.MaxBodyBytes
	ExpectBody(w, r, handler.waits, wait.TenantID, limit)
	raw, more, err := ReadBody(r, handler.waits, wait.TenantID, contentType, limit)
	if refusal, refused := refusalOf(err); refused {
		return nil, nil, refusal
	}
	if err != nil || more {
		return nil, nil, &bodyRefusal{status: http.StatusRequestEntityTooLarge, detail: fmt.Sprintf("The submission exceeds the %d byte limit.", limit)}
	}
	body := decodeBody(raw, contentType)
	settleFileFields(form, body, nil)
	return body, nil, nil
}

// discardAnswers deletes the files of answers no run took.
func (handler *FormWaiting) discardAnswers(wait repository.Wait, upload *chatfiles.Upload) {
	if err := upload.Discard(); err != nil {
		handler.logger.Error("the files of a refused form page were not deleted; the next sweep tries again",
			"execution", wait.ExecutionID, "node", wait.NodeID, "error", err)
	}
}

// retryAfter tells a program that was turned away for the moment to come back.
func retryAfter(w http.ResponseWriter, status int) {
	if status == http.StatusServiceUnavailable {
		w.Header().Set("Retry-After", strconv.Itoa(int(shutdown.RetryAfter/time.Second)))
	}
}

func isForm(contentType string) bool {
	return strings.EqualFold(mediaType(contentType), "multipart/form-data")
}

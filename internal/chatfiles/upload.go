package chatfiles

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"github.com/kilaslab/kilas-flow/internal/binary"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// Received is one file of an Upload.
type Received struct {
	// Property is the binary property the file is on the trigger's item. The
	// boundary names it once it has seen every file of the request.
	Property string
	Stored   workflow.BinaryRef
	// Digest is the SHA-256 of the contents, in hex. Two requests with the same
	// file have the same digest, while the file's ID differs.
	Digest string
}

// Upload is the files of a request that is still being read. They are stored
// as they arrive, under the execution the request may start, so no more than a
// buffer of them is ever in memory. What decides on the request comes after
// them: a form's last field, the body schema, the queue. So whoever makes an
// Upload discards it when it is done, which does nothing once a run has the
// files.
//
// It is one request's and not safe for concurrent use. A nil Upload is a
// request without files.
type Upload struct {
	store binary.Store
	scope binary.Scope
	files []*Received
	held  bool
}

// NewUpload mints the execution the files will belong to. Nothing is written
// before the first file.
func NewUpload(store binary.Store, tenantID string) (*Upload, error) {
	executionID, err := workflow.NewID("exec")
	if err != nil {
		return nil, err
	}
	return &Upload{store: store, scope: binary.Scope{TenantID: tenantID, ExecutionID: executionID}}, nil
}

// Add stores one file. The error is ErrStorage when storage failed, with
// binary.ErrTooLarge in it for a file larger than the store takes, and body's
// own when reading it failed.
func (upload *Upload) Add(name, mediaType string, body io.Reader) (*Received, error) {
	if err := upload.hold(); err != nil {
		return nil, err
	}
	digest := sha256.New()
	source := &source{reader: io.TeeReader(body, digest)}
	stored, err := upload.store.Put(upload.scope, name, mediaType, source)
	if err != nil {
		if source.err != nil {
			return nil, source.err
		}
		return nil, fmt.Errorf("%w: %w", ErrStorage, err)
	}
	received := &Received{Stored: stored, Digest: hex.EncodeToString(digest.Sum(nil))}
	upload.files = append(upload.files, received)
	return received, nil
}

// source remembers that reading failed, which the store reports as a failure
// to write.
type source struct {
	reader io.Reader
	err    error
}

func (source *source) Read(p []byte) (int, error) {
	n, err := source.reader.Read(p)
	if err != nil && !errors.Is(err, io.EOF) {
		source.err = err
	}
	return n, err
}

// Files are the files stored so far, in the order they arrived.
func (upload *Upload) Files() []*Received {
	if upload == nil {
		return nil
	}
	return upload.files
}

// ExecutionID is the execution the files belong to.
func (upload *Upload) ExecutionID() string { return upload.scope.ExecutionID }

// Queue queues the execution the files belong to. payload is the request
// without them, a JSON object; queue gets it with the files named under
// RequestKey, and the execution's ID. What a failure leaves is what Queue's
// leaves.
func (upload *Upload) Queue(ctx context.Context, payload json.RawMessage, queue func(ctx context.Context, executionID string, input json.RawMessage) error) error {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(payload, &fields); err != nil || fields == nil {
		return errors.New("a request with files must be a JSON object")
	}
	entries := make([]any, 0, len(upload.files))
	for _, file := range upload.files {
		entries = append(entries, reference(file.Stored, file.Property))
	}
	input, err := join(fields, RequestKey, entries)
	if err != nil {
		return err
	}
	return upload.settle(func() error { return queue(ctx, upload.scope.ExecutionID, input) })
}

// hold marks the files as written ahead of their execution.
func (upload *Upload) hold() error {
	if upload.held {
		return nil
	}
	if err := upload.store.Hold(upload.scope); err != nil {
		return fmt.Errorf("%w: %w", ErrStorage, err)
	}
	upload.held = true
	return nil
}

// HandOver gives the files to an execution that exists already, which is what
// the page of a waiting run does with them, and returns them by property.
//
// accept is what makes that run use them. When it answers that the run did not
// take them, by an error refused reports, they are the upload's again, to be
// discarded. After any other error the run may have them, so they stay with it
// and go when it does.
func (upload *Upload) HandOver(executionID string, refused func(error) bool, accept func(files map[string]workflow.BinaryRef) error) error {
	if len(upload.Files()) == 0 {
		return accept(nil)
	}
	to := binary.Scope{TenantID: upload.scope.TenantID, ExecutionID: executionID}
	files := make(map[string]workflow.BinaryRef, len(upload.files))
	takeBack := func(err error) error {
		for _, file := range files {
			err = errors.Join(err, upload.store.Move(to, file.ID, upload.scope))
		}
		return err
	}
	for _, file := range upload.files {
		if err := upload.store.Move(upload.scope, file.Stored.ID, to); err != nil {
			return fmt.Errorf("%w: %w", ErrStorage, takeBack(err))
		}
		files[file.Property] = file.Stored
	}
	if err := accept(files); err != nil {
		if refused(err) {
			return takeBack(err)
		}
		return errors.Join(err, upload.Discard())
	}
	// Nothing is left here but the mark and an empty directory.
	_ = upload.Discard()
	return nil
}

// settle queues the execution and leaves the files to it. From here on they
// are not the upload's to discard, unless the execution was refused.
func (upload *Upload) settle(queue func() error) error {
	upload.held = false
	if err := queue(); err != nil {
		if errors.Is(err, repository.ErrClaimLost) {
			// Nothing was written, and the caller may queue it once more.
			upload.held = true
			return err
		}
		if refused(err) {
			return errors.Join(err, discard(upload.store, upload.scope))
		}
		return err
	}
	// A mark that stays costs one look by the sweep, which finds the
	// execution and takes it off; the request is queued either way.
	_ = upload.store.Release(upload.scope)
	return nil
}

// Discard deletes the files, unless an execution has them or may have them.
func (upload *Upload) Discard() error {
	if upload == nil || !upload.held {
		return nil
	}
	upload.held = false
	return discard(upload.store, upload.scope)
}

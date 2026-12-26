// Package chatfiles keeps the files a public chat message or an API request
// brings out of the execution record.
//
// The request is read by the webhook boundary, before any execution exists,
// while a stored file belongs to exactly one execution. So the boundary mints
// the execution's ID first, stores the files under it, and only then queues
// the execution, with an input that names the files instead of holding them
// (Queue for a chat message, whose files are in memory; Upload for a request,
// whose files are stored as they arrive). The contents are in binary storage
// and nowhere else: whatever deletes the execution deletes them, and no reader
// of the record can serve them.
//
// A retry is a new execution and gets copies of its own (Carry), so deleting
// either run leaves the other whole.
package chatfiles

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"time"

	"github.com/kilaslab/kilas-flow/internal/binary"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// Key is the reserved key of a chat run's input that names its files, as
// [{fileName, mimeType, fileSize, id}], id being the file's in binary storage
// under the run itself.
//
// An input written before files were stored ahead of the run holds each file's
// contents in place of the id, as base64 under data. Read still understands
// those, so a message queued across an upgrade runs and an older run can be
// retried; Strip keeps the contents from being served.
const Key = "$chatFiles"

// RequestKey is the reserved key of the input of a run that an API request
// with files started, or a call of another workflow. It names them as Key does, each
// with the binary property it is on the trigger's item. It never held contents.
const RequestKey = "$files"

// ErrGone reports a file that is named by a run's input and is no longer in
// binary storage.
var ErrGone = errors.New("the file is no longer in binary storage")

// ErrStorage reports a file that could not be written to binary storage.
var ErrStorage = errors.New("the file could not be stored")

// File is one uploaded file.
type File struct {
	Name     string
	MimeType string
	Data     []byte
}

// Entry is one file as a run's input names it. Property is only set under
// RequestKey. Data is only set by an input from before files were stored ahead
// of the run, and is nil otherwise.
type Entry struct {
	Property string
	// Item is which of the called workflow's items the file is on.
	Item     int
	Name     string
	MimeType string
	Size     int64
	ID       string
	Data     []byte
}

// Read reads one entry of the list under Key. It reports false for a value
// that names no file, whichever way it was written.
func Read(value any) (Entry, bool) {
	record, isObject := value.(map[string]any)
	if !isObject {
		return Entry{}, false
	}
	var entry Entry
	entry.Name, _ = record["fileName"].(string)
	entry.MimeType, _ = record["mimeType"].(string)
	entry.Property, _ = record["property"].(string)
	entry.Size = whole(record["fileSize"])
	entry.Item = int(whole(record["item"]))
	if entry.ID, _ = record["id"].(string); entry.ID != "" {
		return entry, true
	}
	encoded, isText := record["data"].(string)
	if !isText {
		return Entry{}, false
	}
	contents, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return Entry{}, false
	}
	entry.Data = contents
	return entry, true
}

// whole reads a count, whichever way the input was decoded. What is none is -1, and
// what is not there is 0.
func whole(value any) int64 {
	switch number := value.(type) {
	case nil:
		return 0
	case float64:
		return int64(number)
	case int64:
		return number
	case json.Number:
		if count, err := number.Int64(); err == nil {
			return count
		}
	}
	return -1
}

func reference(stored workflow.BinaryRef, property string) map[string]any {
	named := map[string]any{
		"fileName": stored.FileName, "mimeType": stored.MediaType, "fileSize": stored.Size, "id": stored.ID,
	}
	if property != "" {
		named["property"] = property
	}
	return named
}

// itemReference is reference for a file of one item among several.
func itemReference(stored workflow.BinaryRef, property string, item int) map[string]any {
	named := reference(stored, property)
	if item > 0 {
		named["item"] = item
	}
	return named
}

// OfItems names the files on the items one workflow hands to another, for the called
// one's input under RequestKey. One without a name or an ID, which a script can make,
// is none that the called workflow could read.
func OfItems(items []workflow.Item) []any {
	var entries []any
	for index, item := range items {
		for _, property := range slices.Sorted(maps.Keys(item.Binary)) {
			if file := item.Binary[property]; property != "" && file.ID != "" {
				entries = append(entries, itemReference(file, property, index))
			}
		}
	}
	return entries
}

// Queue stores files under an execution that does not exist yet and queues it.
//
// input is given the new execution's scope, stores the files there and returns
// the input that names them; queue stores the execution under that same ID. A
// failure either way leaves no file behind, with one deliberate exception:
// when queue fails in a way that may still have stored the execution (a
// connection lost during the commit), the files are kept, because a run
// without its files is worse than a file kept a while. Those, and the ones of a
// process that died in between, are Sweep's to settle.
//
// ctx bounds queue. When it ended while the files were written nothing can have
// been queued, so that failure leaves no file either: storage slow enough to
// use up the accept time must not keep every message it turned away.
func Queue(ctx context.Context, store binary.Store, tenantID string, input func(scope binary.Scope) (json.RawMessage, error), queue func(executionID string, input json.RawMessage) error) error {
	upload, err := NewUpload(store, tenantID)
	if err != nil {
		return err
	}
	if err := upload.hold(); err != nil {
		return err
	}
	payload, err := input(upload.scope)
	if err == nil {
		err = ctx.Err()
	}
	if err != nil {
		return errors.Join(err, upload.Discard())
	}
	return upload.settle(func() error { return queue(upload.scope.ExecutionID, payload) })
}

// refused reports a queue error the store answers before it writes anything:
// the workflow is gone, inactive or on another version, or it does not
// compile.
func refused(err error) bool {
	var invalid *workflow.ValidationErrors
	return errors.Is(err, repository.ErrNotFound) || errors.As(err, &invalid)
}

func discard(store binary.Store, scope binary.Scope) error {
	if err := store.DeleteExecution(scope); err != nil {
		// Still marked, so the sweep tries again.
		return err
	}
	return store.Release(scope)
}

// Store stores a message's files under scope and returns the list Key holds.
func Store(store binary.Store, scope binary.Scope, files []File) ([]any, error) {
	entries := make([]any, 0, len(files))
	for index, file := range files {
		stored, err := store.Put(scope, file.Name, file.MimeType, bytes.NewReader(file.Data))
		if err != nil {
			return nil, fmt.Errorf("%w (file %d): %w", ErrStorage, index+1, err)
		}
		entries = append(entries, reference(stored, ""))
	}
	return entries, nil
}

// Carried reports whether a run's input names files under key that a retry has
// to copy. A list this package did not write names none: such an input is the
// run's to refuse.
func Carried(input json.RawMessage, key string) bool {
	_, entries := split(input, key)
	for _, raw := range entries {
		if _, ok := Read(raw); !ok {
			return false
		}
	}
	return len(entries) > 0
}

// Carry copies the files a run's input names under key from that run to
// another and returns the input naming the copies. A file that is gone is
// ErrGone.
func Carry(store binary.Store, from, to binary.Scope, input json.RawMessage, key string) (json.RawMessage, error) {
	fields, entries := split(input, key)
	copies := make([]any, 0, len(entries))
	for index, raw := range entries {
		entry, ok := Read(raw)
		if !ok {
			return nil, fmt.Errorf("file %d of the message could not be read", index+1)
		}
		var body io.ReadCloser = io.NopCloser(bytes.NewReader(entry.Data))
		if entry.ID != "" {
			var err error
			body, _, err = store.Get(from, entry.ID)
			if errors.Is(err, binary.ErrNotFound) {
				return nil, fmt.Errorf("%w (file %d)", ErrGone, index+1)
			}
			if err != nil {
				return nil, fmt.Errorf("read file %d of the message: %w", index+1, err)
			}
		}
		stored, err := store.Put(to, entry.Name, entry.MimeType, body)
		_ = body.Close()
		if err != nil {
			return nil, fmt.Errorf("%w (file %d): %w", ErrStorage, index+1, err)
		}
		copies = append(copies, itemReference(stored, entry.Property, entry.Item))
	}
	return join(fields, key, copies)
}

// Strip is a run's input without the contents of its files, for a reader. Only
// an input from before files were stored ahead of the run holds any; every
// other input is returned as it is.
func Strip(input json.RawMessage) json.RawMessage {
	fields, entries := split(input, Key)
	stripped := false
	for _, raw := range entries {
		if entry, isObject := raw.(map[string]any); isObject {
			if _, held := entry["data"]; held {
				delete(entry, "data")
				stripped = true
			}
		}
	}
	if !stripped {
		return input
	}
	served, err := join(fields, Key, entries)
	if err != nil {
		return json.RawMessage("null")
	}
	return served
}

// split is an input's fields as they were written, and the files it names
// under key.
func split(input json.RawMessage, key string) (map[string]json.RawMessage, []any) {
	if !bytes.Contains(input, []byte(key)) {
		return nil, nil
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(input, &fields) != nil {
		return nil, nil
	}
	var entries []any
	if json.Unmarshal(fields[key], &entries) != nil {
		return nil, nil
	}
	return fields, entries
}

func join(fields map[string]json.RawMessage, key string, entries []any) (json.RawMessage, error) {
	encoded, err := json.Marshal(entries)
	if err != nil {
		return nil, err
	}
	fields[key] = encoded
	return json.Marshal(fields)
}

// HoldGrace is how long files may wait for their execution before Sweep asks
// whether it was ever stored. The boundary gives an upload half that long to
// arrive and queueing takes seconds, so an hour cannot catch a request still on
// its way in.
const HoldGrace = time.Hour

// Sweep settles the files whose execution was not seen to be stored: they are
// deleted when there is no such execution, and left to it when there is. It
// reports how many executions' files it deleted. Several processes may sweep
// one store. Files that cannot be deleted or released are passed over, so that
// one directory with the wrong permissions does not keep every later one; a
// database that cannot answer ends the sweep.
func Sweep(ctx context.Context, store binary.Store, exists func(ctx context.Context, tenantID, executionID string) (bool, error), before time.Time) (int, error) {
	held, err := store.Held(before)
	if err != nil {
		return 0, err
	}
	deleted := 0
	var stuck error
	for _, scope := range held {
		if err := ctx.Err(); err != nil {
			return deleted, errors.Join(stuck, err)
		}
		found, err := exists(ctx, scope.TenantID, scope.ExecutionID)
		if err != nil {
			return deleted, errors.Join(stuck, fmt.Errorf("look for execution %s: %w", scope.ExecutionID, err))
		}
		if found {
			err = store.Release(scope)
		} else if err = discard(store, scope); err == nil {
			deleted++
		}
		if err != nil {
			stuck = errors.Join(stuck, fmt.Errorf("execution %s: %w", scope.ExecutionID, err))
		}
	}
	return deleted, stuck
}

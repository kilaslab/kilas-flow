package nodes

import (
	"bytes"
	"context"
	"errors"
	"io"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/panics"
	"github.com/kilaslab/kilas-flow/internal/runmemory"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// stepMemory is what a step that works on files or pictures holds beside its items.
// It asks for more than it had at any time before, and keeps what it asked for, since
// the next file or picture of the step mostly needs as much.
type stepMemory struct {
	ctx         context.Context
	held, asked int64
}

func (memory *stepMemory) take(bytes int64) error {
	if more := memory.held + bytes - memory.asked; more > 0 {
		if err := runmemory.Gather(memory.ctx, more); err != nil {
			return err
		}
		memory.asked += more
	}
	memory.held += bytes
	return nil
}

func (memory *stepMemory) letGo(bytes int64) { memory.held -= bytes }

// putWritten stores a file as write makes it, so the file is never in memory whole.
func putWritten(store engine.BinaryStore, name, mediaType string, write func(io.Writer) error) (workflow.BinaryRef, error) {
	body, into := io.Pipe()
	written := make(chan error, 1)
	go func() {
		err := panics.Catch(nil, "writing a file", func() error { return write(into) })
		_ = into.CloseWithError(err) // io.EOF without one
		written <- err
	}()
	reference, err := store.Put(name, mediaType, body)
	// Ends a writer whose file nobody reads any more.
	_ = body.Close()
	failed := <-written
	if err != nil {
		return workflow.BinaryRef{}, err
	}
	// The store read all there was, so this is no broken pipe.
	return reference, failed
}

// storedFile is a stored file that can be read from any place in it.
type storedFile interface {
	io.ReaderAt
	io.ReadSeeker
	io.Closer
	Size() int64
}

// errLargerThan refuses a stored file for its size.
var errLargerThan = errors.New("the file is too large")

// openStored opens a stored file of up to so many bytes. One from the server's disk is
// read from there. Any other store's is read first, and asked for.
func openStored(ctx context.Context, store engine.BinaryStore, reference workflow.BinaryRef, most int64) (storedFile, workflow.BinaryRef, error) {
	body, meta, err := store.Get(reference.ID)
	if err != nil {
		return nil, meta, err
	}
	if file, disk := body.(interface {
		io.ReaderAt
		io.ReadSeeker
	}); disk {
		size, err := file.Seek(0, io.SeekEnd)
		if err == nil {
			_, err = file.Seek(0, io.SeekStart)
		}
		if err == nil && size > most {
			err = errLargerThan
		}
		if err != nil {
			_ = body.Close()
			return nil, meta, err
		}
		return fileOnDisk{SectionReader: io.NewSectionReader(file, 0, size), Closer: body}, meta, nil
	}
	defer body.Close()
	contents, err := io.ReadAll(runmemory.Reader(ctx, io.LimitReader(body, most+1)))
	if err == nil && int64(len(contents)) > most {
		err = errLargerThan
	}
	if err != nil {
		return nil, meta, err
	}
	return inMemory{bytes.NewReader(contents)}, meta, nil
}

type fileOnDisk struct {
	*io.SectionReader
	io.Closer
}

type inMemory struct{ *bytes.Reader }

func (inMemory) Close() error { return nil }

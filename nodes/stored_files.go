package nodes

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"strings"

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
	// unknown is set for work that only finds out as it goes on how much it takes. When
	// it starts again it has twice as much, so that it does not do so often.
	unknown bool
	// warn tells the run of something in a file that is not read. It may be nil.
	warn func(text string)
}

// take asks for the memory of something the step is about to make. Where that has to
// wait, work that is within holding starts again once there is room for all of it.
func (memory *stepMemory) take(bytes int64) error {
	if more := memory.held + bytes - memory.asked; more > 0 {
		if memory.asked == 0 {
			if err := runmemory.Gather(memory.ctx, more); err != nil {
				return err
			}
		} else if err := runmemory.TryGather(memory.ctx, more); err != nil {
			return &needsMore{memory: memory, bytes: memory.held + bytes, err: err}
		}
		memory.asked += more
	}
	memory.held += bytes
	return nil
}

func (memory *stepMemory) letGo(bytes int64) { memory.held -= bytes }

// inPieces asks for memory for work that finds out as it goes how much it takes, such as
// reading source.
type inPieces struct {
	memory  *stepMemory
	pending int64
	source  io.Reader
}

func (pieces *inPieces) Read(into []byte) (int, error) {
	count, err := pieces.source.Read(into)
	if refused := pieces.take(int64(count)); refused != nil {
		return count, refused
	}
	return count, err
}

func (pieces *inPieces) take(bytes int64) error {
	if pieces.pending += bytes; pieces.pending < 1<<20 {
		return nil
	}
	bytes, pieces.pending = pieces.pending, 0
	return pieces.memory.take(bytes)
}

// needsMore ends work that would have to wait for memory while it holds some, which
// runs that do so could do for good.
type needsMore struct {
	memory *stepMemory
	bytes  int64
	err    error
}

func (more *needsMore) Error() string { return more.err.Error() }
func (more *needsMore) Unwrap() error { return more.err }

// holding does work that takes memory in several places. When there is no room for the
// next, it lets go of all it has, waits for as much as it now knows it needs, and
// starts again. So work may change nothing before it has all of its memory.
func (memory *stepMemory) holding(work func() error) error {
	for {
		memory.held = 0
		err := work()
		var more *needsMore
		if !errors.As(err, &more) || more.memory != memory {
			return err
		}
		runmemory.Return(memory.ctx, memory.asked)
		memory.held, memory.asked = 0, 0
		ask := more.bytes
		if memory.unknown {
			ask *= 2
		}
		more.err = runmemory.Gather(memory.ctx, ask)
		if tooMuch := (*runmemory.TooMuch)(nil); ask > more.bytes && errors.As(more.err, &tooMuch) {
			ask = more.bytes
			more.err = runmemory.Gather(memory.ctx, ask)
		}
		if more.err != nil {
			return err
		}
		memory.asked = ask
	}
}

// putWritten stores a file as write makes it, so the file is never in memory whole.
func putWritten(store engine.BinaryStore, name, mediaType string, write func(io.Writer) error) (workflow.BinaryRef, error) {
	body, into := io.Pipe()
	written := make(chan error, 1)
	go func() {
		err := panics.Catch(nil, "writing a file", func() error { return write(into) })
		_ = into.CloseWithError(err) // io.EOF without one
		written <- err
	}()
	defer body.Close() // also where the store panics
	reference, err := store.Put(name, mediaType, body)
	// Ends a writer whose file nobody reads any more.
	_ = body.Close()
	if failed := <-written; failed != nil && !errors.Is(failed, io.ErrClosedPipe) {
		return workflow.BinaryRef{}, failed
	}
	if err != nil {
		return workflow.BinaryRef{}, fmt.Errorf("store %s: %w", name, err)
	}
	return reference, nil
}

// readWhole reads a stored file into memory, up to one byte more than most, in a buffer
// that fits it.
func readWhole(body io.Reader, size, most int64) ([]byte, error) {
	contents := bytes.NewBuffer(make([]byte, 0, max(0, min(size, most))+bytes.MinRead))
	_, err := contents.ReadFrom(io.LimitReader(body, most+1))
	return contents.Bytes(), err
}

// base64Of reads a stored file as base64, up to one byte more than most, and answers how
// many bytes it read. The file itself is not in memory.
func base64Of(body io.Reader, size, most int64) (text string, read int64, err error) {
	var encoded strings.Builder
	encoded.Grow(base64.StdEncoding.EncodedLen(int(max(0, min(size, most)))))
	encoder := base64.NewEncoder(base64.StdEncoding, &encoded)
	read, err = io.Copy(encoder, io.LimitReader(body, most+1))
	// The last bytes are written as it closes.
	err = errors.Join(err, encoder.Close())
	return encoded.String(), read, err
}

// attachedFiles are the files in an item's binary fields of these names.
func attachedFiles(item workflow.Item, names ...string) []workflow.BinaryRef {
	files := make([]workflow.BinaryRef, 0, len(names))
	for _, name := range names {
		if file, found := item.Binary[name]; found {
			files = append(files, file)
		}
	}
	return files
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

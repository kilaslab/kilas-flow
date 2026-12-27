package nodes

import (
	"context"
	"errors"
	"io"

	"github.com/kilaslab/kilas-flow/internal/runmemory"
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

// zipDirectory is an archive whose list of files is being read, which takes several
// times its length and has no limit. It asks for that as the list is read.
type zipDirectory struct {
	io.ReaderAt
	take func(bytes int64) error
	read bool
}

func (directory *zipDirectory) ReadAt(into []byte, from int64) (int, error) {
	if !directory.read {
		if err := directory.take(5 * int64(len(into))); err != nil {
			return 0, err
		}
	}
	return directory.ReaderAt.ReadAt(into, from)
}

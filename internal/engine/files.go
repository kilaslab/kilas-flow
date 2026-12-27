package engine

import (
	"context"

	"github.com/kilaslab/kilas-flow/internal/runmemory"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// HeldFiles is the memory of the stored files that a step has whole, for one item at a
// time.
type HeldFiles struct{ bytes int64 }

// Hold asks for the memory of files before the step reads them, and gives back what the
// item before had. times is how often the
// step has a file at once at the most, as it is and in what it sends. A file larger
// than most is not counted, since the step refuses it.
func (held *HeldFiles) Hold(ctx context.Context, store BinaryStore, times float64, most int64, files ...workflow.BinaryRef) error {
	held.Release(ctx)
	if store == nil || !runmemory.Gathering(ctx) {
		return nil
	}
	size := int64(0)
	for _, file := range files {
		// The store knows the size. One that it does not find is told by the step.
		if contents, stored, err := store.Get(file.ID); err == nil {
			_ = contents.Close()
			if stored.Size <= most {
				size += stored.Size
			}
		}
	}
	bytes := int64(times * float64(size))
	if err := runmemory.Gather(ctx, bytes); err != nil {
		return err
	}
	held.bytes = bytes
	return nil
}

// Release gives back what the last item had. A step that is a tool of an agent may run
// many times before the agent's own step ends.
func (held *HeldFiles) Release(ctx context.Context) {
	runmemory.Return(ctx, held.bytes)
	held.bytes = 0
}

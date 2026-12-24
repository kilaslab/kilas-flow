// Package paced sends an answer that may be large to a reader that may be slow.
package paced

import (
	"io"
	"net/http"
	"time"

	"github.com/kilaslab/kilas-flow/internal/runmemory"
)

const (
	// piece is sent within pieceWithin, or the reader is gone.
	piece       = 1 << 20
	pieceWithin = time.Minute
	// heldPiece is the same for an answer that is in memory, which large runs
	// may be waiting for. It is sent within HeldWithin.
	heldPiece = 256 << 10
	// undisturbed is how long such an answer is sent whoever waits. After that
	// it ends as soon as somebody needs its memory.
	undisturbed = 30 * time.Second
)

// HeldWithin is long for so little, because a slow reader's buffers make room a
// few megabytes at a time and nothing goes out in between. It is a variable for
// tests, which would wait for it.
var HeldWithin = 30 * time.Second

// Send sends size bytes of content and reports whether that was all. held is
// the memory that the answer is in, or nil for one that is not. Its status and
// headers are written already.
//
// Who reads does not decide how long memory is held: whoever takes nothing is
// dropped, and whoever is slow is when a run needs the memory.
func Send(w http.ResponseWriter, content io.Reader, size int64, held *runmemory.Account) bool {
	most, within := int64(piece), pieceWithin
	if held != nil {
		most, within = heldPiece, HeldWithin
	}
	controller := http.NewResponseController(w)
	began := time.Now()
	for sent := int64(0); sent < size; {
		if held.Wanted() && time.Since(began) >= undisturbed {
			// The connection goes with the rest, so its deadline stays.
			_ = controller.SetWriteDeadline(time.Now())
			return false
		}
		_ = controller.SetWriteDeadline(time.Now().Add(within))
		count, err := io.CopyN(w, content, min(most, size-sent))
		if sent += count; err != nil {
			return false
		}
		if held != nil {
			// What is still in the server's buffers counts for the next piece.
			_ = controller.Flush()
		}
	}
	_ = controller.Flush()
	_ = controller.SetWriteDeadline(time.Time{})
	return true
}

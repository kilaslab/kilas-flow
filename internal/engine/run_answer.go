package engine

import (
	"context"

	"github.com/kilaslab/kilas-flow/internal/runmemory"
)

// RoomToAnswer asks for what it takes to read bytes of a stored run and make an
// answer of them. Reads with the context that it returns ask for no more. The
// caller keeps what the answer is (Account.Keep), and closes the account when it
// is sent. first is for who waits for the run to end: that is asked for as a
// run's, and for longer, since the run is of no use without it. A repeat is a
// reader like others.
func (service *Service) RoomToAnswer(ctx context.Context, bytes int64, first bool) (reads context.Context, held *runmemory.Account, err error) {
	reads = context.WithValue(ctx, readsAskedFor{}, true)
	if service.memory == nil {
		return reads, nil, nil
	}
	account, wait := service.memory.Reader(), readWait
	if first {
		account, wait = service.memory.Account(), answerWait
	}
	held, err = service.takeToRead(ctx, account, bytes*decodedCopies, wait)
	return reads, held, err
}

// HoldAnswerInMemory counts an answer that is there already, whatever room there
// is. The caller closes the account when it is sent.
func (service *Service) HoldAnswerInMemory(bytes int64) *runmemory.Account {
	held := service.memory.Reader()
	held.Hold(bytes)
	return held
}

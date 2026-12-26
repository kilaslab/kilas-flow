package nodes

import (
	"context"
	"sync"
)

// sheetsWriters and excelWriters let one run at a time write a spreadsheet. A
// write reads the sheet, works out which rows it means, and then sends them by
// number: two runs that read the same sheet both chose the row after the last
// one, and the second wrote over the first. Runs of other processes are not
// held back.
var (
	sheetsWriters = newDocumentWriters()
	excelWriters  = newDocumentWriters()
)

func newDocumentWriters() *documentWriters {
	return &documentWriters{held: map[string]*documentWriter{}}
}

type documentWriters struct {
	mu   sync.Mutex
	held map[string]*documentWriter
}

type documentWriter struct {
	place chan struct{}
	// users counts the holder and those who wait, so the last one to leave
	// takes the entry with it.
	users int
}

// acquire waits for the document until ctx ends. A tenant waits for its own runs
// alone: anybody may name a document that is not theirs.
func (writers *documentWriters) acquire(ctx context.Context, tenant, document string) (release func(), err error) {
	document = tenant + "/" + document
	writers.mu.Lock()
	writer := writers.held[document]
	if writer == nil {
		writer = &documentWriter{place: make(chan struct{}, 1)}
		writers.held[document] = writer
	}
	writer.users++
	writers.mu.Unlock()
	leave := func() {
		writers.mu.Lock()
		defer writers.mu.Unlock()
		if writer.users--; writer.users == 0 {
			delete(writers.held, document)
		}
	}
	select {
	case writer.place <- struct{}{}:
		return func() { <-writer.place; leave() }, nil
	case <-ctx.Done():
		leave()
		return nil, ctx.Err()
	}
}

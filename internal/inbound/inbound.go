// Package inbound bounds what a connection has received and nobody has read yet.
//
// Requests with large bodies take turns, but the system receives them all the same: up
// to several megabytes for each connection, which it counts as the container's memory. In
// a small container a connection receives only a little that way, and its sender waits.
//
// Once somebody reads a body the system decides again: with little, a large one would be
// slow over a long way. Such a connection ends with its request, because with less again
// the system would drop what is under way already, and wait before it asks for it once
// more.
//
// What is to be sent is not bounded: the server would have to keep it instead.
package inbound

import (
	"context"
	"net"
	"net/http"
)

// readShare is how many times as much a connection may receive while it is read, where the
// system can't decide.
const readShare = 4

type key struct{}

// connection is one that is bounded. Its requests come one after the other.
type connection struct {
	buffered interface{ SetReadBuffer(bytes int) error }
	bytes    int
	// length is how large the body of its request is, or -1 when nobody said, and answer
	// has the headers of the answer.
	length int64
	answer http.Header
}

// Bound has the server's connections receive so many bytes that nobody has read. It is
// called before the server serves.
func Bound(server *http.Server, bytes int) {
	server.ConnContext = func(ctx context.Context, accepted net.Conn) context.Context {
		buffered, ok := accepted.(interface{ SetReadBuffer(bytes int) error })
		if !ok {
			return ctx
		}
		_ = buffered.SetReadBuffer(bytes) // Without it all works too.
		return context.WithValue(ctx, key{}, &connection{buffered: buffered, bytes: bytes})
	}
	handler := server.Handler
	server.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if used, _ := r.Context().Value(key{}).(*connection); used != nil {
			used.length, used.answer = r.ContentLength, w.Header()
		}
		handler.ServeHTTP(w, r)
	})
}

// Reads is called when the body of the request with ctx is read from now on, by whoever
// answers it. A body that waits for its turn has it by then. Its connection may receive
// more, and ends with the answer, unless the body fits anyway.
func Reads(ctx context.Context) {
	used, _ := ctx.Value(key{}).(*connection)
	if used == nil || used.length >= 0 && used.length <= int64(used.bytes) {
		return
	}
	if !tuned(used.buffered) {
		_ = used.buffered.SetReadBuffer(readShare * used.bytes)
	}
	used.answer.Set("Connection", "close")
}

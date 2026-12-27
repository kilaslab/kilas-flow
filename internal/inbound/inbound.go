// Package inbound bounds what a connection has received and nobody has read yet.
//
// Requests with large bodies take turns, but the system receives them all the same: up
// to several megabytes for each connection, which it counts as the container's memory. In
// a small container a connection receives only a little that way, and its sender waits.
// While it uploads files the system decides again: they can be large, and a long way would
// make them slow. Such a connection ends with its request: with less again, the system would drop
// what is under way already, and wait before it asks for it once more. That is also why
// other bodies get no more when they have their turn.
//
// What is to be sent is not bounded: the server would have to keep it instead.
package inbound

import (
	"context"
	"net"
	"net/http"
)

// uploadShare is how many times as much a connection may receive while it uploads, where
// the system can't decide.
const uploadShare = 4

type key struct{}

// connection is one that is bounded. Its requests come one after the other.
type connection struct {
	buffered interface{ SetReadBuffer(bytes int) error }
	bytes    int
	// answer has the headers of the answer to its request.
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
			used.answer = w.Header()
		}
		handler.ServeHTTP(w, r)
	})
}

// Uploads is called when the request with ctx begins to be read as an upload, by whoever
// answers it. Its connection may receive more from then on, and ends with the answer.
func Uploads(ctx context.Context) {
	if used, _ := ctx.Value(key{}).(*connection); used != nil {
		if !tuned(used.buffered) {
			_ = used.buffered.SetReadBuffer(uploadShare * used.bytes)
		}
		used.answer.Set("Connection", "close")
	}
}

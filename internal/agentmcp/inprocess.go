package agentmcp

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strconv"
	"sync"

	"github.com/kilaslab/kilas-flow/internal/auth"
	"github.com/kilaslab/kilas-flow/internal/panics"
)

// inProcess carries a command's requests to the API without a socket, as one
// caller.
//
// The caller travels on the request's context, where the authentication gate
// takes it from (auth.WithAdmitted). No token is handed on, so none can
// end up in a trace, and a client cannot forge one: a context is not something
// a request on the wire carries.
type inProcess struct {
	api       http.Handler
	principal auth.Principal
	// caller is the request that came in. The API is told its address and the
	// name it reached this server by, which some answers are built from.
	caller *http.Request
}

// RoundTrip implements http.RoundTripper.
func (transport inProcess) RoundTrip(outgoing *http.Request) (*http.Response, error) {
	// A context of its own, not a child of the request that came in: the router
	// keeps its state there, and a request that arrived with it would be
	// routed as the rest of another path.
	ctx, cancel := context.WithCancel(auth.WithAdmitted(context.Background(), transport.principal))
	stop := context.AfterFunc(outgoing.Context(), cancel)

	incoming := outgoing.Clone(ctx)
	incoming.RequestURI = outgoing.URL.RequestURI()
	incoming.RemoteAddr, incoming.Host, incoming.TLS = transport.caller.RemoteAddr, transport.caller.Host, transport.caller.TLS
	incoming.Header.Del("Authorization")
	incoming.Header.Del("Cookie")
	if proto := transport.caller.Header.Get("X-Forwarded-Proto"); proto != "" {
		incoming.Header.Set("X-Forwarded-Proto", proto)
	}
	if incoming.Body == nil {
		incoming.Body = http.NoBody
	}

	reader, writer := io.Pipe()
	answer := &pipeWriter{header: http.Header{}, body: writer, started: make(chan struct{})}
	go func() {
		defer cancel()
		defer stop()
		defer func() {
			// The router recovers its handlers' panics; this is for one of the
			// router itself, which would otherwise end the process.
			if recovered := recover(); recovered != nil {
				panics.Log(nil, "an agent's call", recovered)
				answer.finish(errors.New("the request failed"))

				return
			}
			answer.finish(nil)
		}()
		transport.api.ServeHTTP(answer, incoming)
	}()

	select {
	case <-answer.started:
	case <-outgoing.Context().Done():
		_ = reader.CloseWithError(outgoing.Context().Err())

		return nil, outgoing.Context().Err()
	}

	length := int64(-1)
	if declared, err := strconv.ParseInt(answer.sent.Get("Content-Length"), 10, 64); err == nil {
		length = declared
	}

	return &http.Response{
		Status: strconv.Itoa(answer.status) + " " + http.StatusText(answer.status), StatusCode: answer.status,
		Proto: "HTTP/1.1", ProtoMajor: 1, ProtoMinor: 1,
		Header: answer.sent, ContentLength: length, Request: outgoing,
		Body: &pipeBody{PipeReader: reader, cancel: cancel},
	}, nil
}

// pipeBody ends the handler when the reader is done with it, which is what
// closing a connection does.
type pipeBody struct {
	*io.PipeReader
	cancel context.CancelFunc
}

func (body *pipeBody) Close() error {
	body.cancel()

	return body.PipeReader.Close()
}

// pipeWriter is the http.ResponseWriter of an in-process request. It passes the
// body on as it is written, so an event stream arrives event by event.
type pipeWriter struct {
	header http.Header
	body   *io.PipeWriter

	once    sync.Once
	started chan struct{}
	// status and sent are written once, before started closes.
	status int
	sent   http.Header
}

func (w *pipeWriter) Header() http.Header { return w.header }

func (w *pipeWriter) WriteHeader(status int) {
	if status >= 100 && status < 200 {
		return
	}
	w.once.Do(func() {
		w.status, w.sent = status, w.header.Clone()
		close(w.started)
	})
}

func (w *pipeWriter) Write(content []byte) (int, error) {
	w.WriteHeader(http.StatusOK)

	return w.body.Write(content)
}

// Flush implements http.Flusher: what is written is already on its way.
func (w *pipeWriter) Flush() { w.WriteHeader(http.StatusOK) }

func (w *pipeWriter) finish(err error) {
	if err != nil {
		w.WriteHeader(http.StatusInternalServerError)
	}
	w.WriteHeader(http.StatusOK)
	_ = w.body.CloseWithError(err)
}

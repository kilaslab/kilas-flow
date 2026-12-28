package mcp

// The Streamable HTTP transport, in its stateless form: one JSON-RPC message
// per POST, answered in the response body.
//
// It exists so a client that cannot start a process — KilasFlow's own MCP
// Client Tool among them, which refuses stdio by design — can reach the same
// tools stdio serves. It reuses handle, the stdio loop's own dispatch, so the
// two transports cannot disagree about what a message means; the transport
// adds only what HTTP needs, and above all authentication, because a socket is
// reachable by every process on the machine and a pipe is not.
//
// What is deliberately not here: the optional GET event stream (this server
// never speaks first, so there is nothing to stream), sessions (every call
// carries everything it needs, and a session id would be state to expire and
// guess), and the older HTTP+SSE transport.

import (
	"bytes"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/kilaslab/kilas-flow/internal/inbound"
)

// HTTPPath is where the transport answers. One fixed path, the one the
// specification's examples and most clients default to, so the URL a user
// pastes into a client is the URL the error message names.
const HTTPPath = "/mcp"

// HTTPHandler serves the transport for this server, accepting only requests
// that carry token as a bearer credential.
//
// An empty token is refused rather than read as "no authentication": every
// tool call runs with the credential this server was started with, so an open
// listener would hand that credential to anything that can connect.
func (s *Server) HTTPHandler(token string) (http.Handler, error) {
	if strings.TrimSpace(token) == "" {
		return nil, errors.New("the HTTP transport needs a bearer token")
	}

	// Comparing digests keeps the comparison constant-time in the token's
	// length too, which comparing the raw strings with
	// subtle.ConstantTimeCompare would not: it returns early on a length
	// mismatch.
	want := sha256.Sum256([]byte(token))

	return &httpTransport{maxBody: maxMessage, serial: true, loopbackPagesOnly: true, admit: func(r *http.Request) (*Server, func(), *Refusal) {
		presented, found := BearerToken(r)
		got := sha256.Sum256([]byte(presented))
		if !found || subtle.ConstantTimeCompare(got[:], want[:]) != 1 {
			return nil, nil, &Refusal{
				Status: http.StatusUnauthorized, Challenge: `Bearer realm="kilasflow-mcp"`, Message: "a bearer token is required",
			}
		}

		return s, nil, nil
	}}, nil
}

// Refusal is why a request is not answered.
type Refusal struct {
	Status int
	// Challenge is the WWW-Authenticate header of a 401. It is where a client
	// learns how to get a token, so it may name more than the scheme.
	Challenge string
	// RetryAfter is in seconds, and zero leaves the header out.
	RetryAfter int
	Message    string
}

// Admit decides who a request is from and answers with a server that acts as
// them, or with a refusal. It runs before the body is read. done, when it is
// not nil, is called once the request has been answered.
type Admit func(r *http.Request) (server *Server, done func(), refusal *Refusal)

// NewHTTPHandler serves the transport at HTTPPath for many callers at once,
// each with the server admit gives them.
//
// Unlike HTTPHandler it does not look at Origin. That check protects a listener
// a browser can reach without a credential of its own; here every request needs
// a bearer token, which a browser never adds by itself, and no cookie is read. A
// page that holds a token is a client like any other.
//
// maxBody bounds a message in bytes. Its sender has bodyReadTimeout to send it
// and answerWriteTimeout to take the answer: admit has let it in by then, and
// what it let in may hold its place no longer than that.
func NewHTTPHandler(admit Admit, maxBody int64) http.Handler {
	return &httpTransport{admit: admit, maxBody: maxBody, bodyTimeout: bodyReadTimeout, answerTimeout: answerWriteTimeout}
}

const (
	// bodyReadTimeout is what the API gives a request body too.
	bodyReadTimeout = 5 * time.Second
	// answerWriteTimeout is enough for a whole workflow over a slow line.
	answerWriteTimeout = 20 * time.Second
)

// httpTransport is the http.Handler both constructors return.
type httpTransport struct {
	admit Admit
	// loopbackPagesOnly refuses a browser page of another origin.
	loopbackPagesOnly bool
	// maxBody bounds a message, and a zero bodyTimeout gives it any time.
	maxBody     int64
	bodyTimeout time.Duration
	// answerTimeout is how long a client may take to read an answer, and zero
	// is any time.
	answerTimeout time.Duration
	// serial answers one message at a time.
	serial bool
	// calls serialises dispatch. The stdio loop answers one message at a
	// time and the handler behind it was written for that; HTTP may deliver
	// several at once, and one tool call at a time is the stdio contract
	// this transport keeps.
	calls sync.Mutex
}

// ServeHTTP answers one request.
//
// The checks run in the order that leaks least: a request with the wrong path
// or credential learns only that, before its method or body is read.
func (t *httpTransport) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")

	if strings.TrimSuffix(r.URL.Path, "/") != HTTPPath {
		httpFailure(w, http.StatusNotFound, nil, CodeInvalidRequest, "the MCP endpoint is "+HTTPPath)

		return
	}

	server, done, refusal := t.admit(r)
	if refusal != nil {
		if refusal.Challenge != "" {
			w.Header().Set("WWW-Authenticate", refusal.Challenge)
		}
		if refusal.RetryAfter > 0 {
			w.Header().Set("Retry-After", strconv.Itoa(refusal.RetryAfter))
		}
		httpFailure(w, refusal.Status, nil, CodeInvalidRequest, refusal.Message)

		return
	}
	if done != nil {
		defer done()
	}
	if t.answerTimeout > 0 {
		w = &timedWriter{ResponseWriter: w, timeout: t.answerTimeout}
	}

	// A browser page on another site can make a request to a loopback port;
	// the specification asks a server to check Origin against that (DNS
	// rebinding). A client that is not a browser sends no Origin at all.
	if origin := r.Header.Get("Origin"); t.loopbackPagesOnly && origin != "" && !loopbackOrigin(origin) {
		httpFailure(w, http.StatusForbidden, nil, CodeInvalidRequest, "requests from a web page on another origin are refused")

		return
	}

	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		httpFailure(w, http.StatusMethodNotAllowed, nil, CodeInvalidRequest,
			"this endpoint speaks the streamable HTTP transport without an event stream: POST one JSON-RPC message per request "+
				"(the older HTTP+SSE transport is not served)")

		return
	}

	if mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || mediaType != "application/json" {
		httpFailure(w, http.StatusUnsupportedMediaType, nil, CodeInvalidRequest, "send the JSON-RPC message as application/json")

		return
	}

	body, err := t.readBody(w, r)
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			httpFailure(w, http.StatusRequestEntityTooLarge, nil, CodeParseError, "message is too long")

			return
		}
		if errors.Is(err, os.ErrDeadlineExceeded) {
			httpFailure(w, http.StatusRequestTimeout, nil, CodeParseError, "the request body took too long to arrive")

			return
		}

		httpFailure(w, http.StatusBadRequest, nil, CodeParseError, "the request body could not be read")

		return
	}

	message := bytes.TrimSpace(body)
	if len(message) == 0 {
		httpFailure(w, http.StatusBadRequest, nil, CodeParseError, "the request body is empty")

		return
	}

	answer, ok := t.answer(server, message)

	if !ok {
		// A notification, or a response to a request this server never
		// made: accepted, with nothing to say.
		w.WriteHeader(http.StatusAccepted)

		return
	}

	writeJSON(w, http.StatusOK, answer)
}

// timedWriter gives a client a limited time to take an answer. The time starts
// with the answer and not with the request, because the call itself may take
// longer. A client that stops reading loses its connection, and with it the
// place it holds.
type timedWriter struct {
	http.ResponseWriter
	timeout time.Duration
}

func (w *timedWriter) Write(answer []byte) (int, error) {
	controller := http.NewResponseController(w.ResponseWriter)
	// A writer that can't keep time is one in a test: the server's own can.
	_ = controller.SetWriteDeadline(time.Now().Add(w.timeout))
	written, err := w.ResponseWriter.Write(answer)
	if err == nil {
		err = controller.Flush()
	}
	if err == nil || errors.Is(err, http.ErrNotSupported) {
		// The next request on this connection starts without a deadline.
		_ = controller.SetWriteDeadline(time.Time{})

		return written, nil
	}

	return written, err
}

// Unwrap lets http.ResponseController reach the connection.
func (w *timedWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (t *httpTransport) answer(server *Server, message []byte) (response, bool) {
	if t.serial {
		t.calls.Lock()
		defer t.calls.Unlock()
	}

	return server.handle(message)
}

// BearerToken is the token of a request's Authorization header, if it has one.
func BearerToken(r *http.Request) (string, bool) {
	scheme, credential, found := strings.Cut(r.Header.Get("Authorization"), " ")
	credential = strings.TrimSpace(credential)

	return credential, found && credential != "" && strings.EqualFold(scheme, "Bearer")
}

// readBody reads one message, refusing one that is too long or too slow.
func (t *httpTransport) readBody(w http.ResponseWriter, r *http.Request) ([]byte, error) {
	limited := http.MaxBytesReader(w, r.Body, t.maxBody)
	controller := http.NewResponseController(w)
	inbound.Reads(r.Context())
	if t.bodyTimeout > 0 {
		// A writer that can't keep time is one in a test: the server's own can.
		_ = controller.SetReadDeadline(time.Now().Add(t.bodyTimeout))
	}

	var buffer bytes.Buffer
	if _, err := buffer.ReadFrom(limited); err != nil {
		// The deadline stays: the server reads what is left of the body before
		// it closes the connection, and would wait for it.
		return nil, err
	}
	if t.bodyTimeout > 0 {
		_ = controller.SetReadDeadline(time.Time{})
	}

	return buffer.Bytes(), nil
}

// loopbackOrigin reports whether a browser Origin is a page served from this
// machine's loopback interface.
func loopbackOrigin(origin string) bool {
	parsed, err := url.Parse(origin)
	if err != nil {
		return false
	}

	host := parsed.Hostname()
	if strings.EqualFold(host, "localhost") {
		return true
	}

	ip := net.ParseIP(host)

	return ip != nil && ip.IsLoopback()
}

// httpFailure answers with a JSON-RPC error in the body as well as the
// status, so a client that reads only one of them still learns why.
func httpFailure(w http.ResponseWriter, status int, id json.RawMessage, code int, message string) {
	writeJSON(w, status, failure(id, code, message))
}

// writeJSON writes one JSON-RPC message as the response body.
func writeJSON(w http.ResponseWriter, status int, message response) {
	// Encoded the way the stdio transport encodes, HTML left unescaped, so a
	// tool result reads the same over either.
	var encoded bytes.Buffer
	encoder := json.NewEncoder(&encoded)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(message); err != nil {
		http.Error(w, "the answer could not be encoded", http.StatusInternalServerError)

		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Content-Length", strconv.Itoa(encoded.Len()))
	w.WriteHeader(status)
	_, _ = w.Write(encoded.Bytes())
}

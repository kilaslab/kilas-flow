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
	"strings"
	"sync"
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

	return &httpTransport{server: s, want: sha256.Sum256([]byte(token))}, nil
}

// httpTransport is the http.Handler HTTPHandler returns.
type httpTransport struct {
	server *Server
	// want is the token's digest. Comparing digests keeps the comparison
	// constant-time in the token's length too, which comparing the raw
	// strings with subtle.ConstantTimeCompare would not: it returns early on
	// a length mismatch.
	want [sha256.Size]byte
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

	if r.URL.Path != HTTPPath {
		httpFailure(w, http.StatusNotFound, nil, CodeInvalidRequest, "the MCP endpoint is "+HTTPPath)

		return
	}

	if !t.authorized(r) {
		w.Header().Set("WWW-Authenticate", `Bearer realm="kilasflow-mcp"`)
		httpFailure(w, http.StatusUnauthorized, nil, CodeInvalidRequest, "a bearer token is required")

		return
	}

	// A browser page on another site can make a request to a loopback port;
	// the specification asks a server to check Origin against that (DNS
	// rebinding). A client that is not a browser sends no Origin at all.
	if origin := r.Header.Get("Origin"); origin != "" && !loopbackOrigin(origin) {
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

	body, err := readBody(w, r)
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			httpFailure(w, http.StatusRequestEntityTooLarge, nil, CodeParseError, "message is too long")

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

	t.calls.Lock()
	answer, ok := t.server.handle(message)
	t.calls.Unlock()

	if !ok {
		// A notification, or a response to a request this server never
		// made: accepted, with nothing to say.
		w.WriteHeader(http.StatusAccepted)

		return
	}

	writeJSON(w, http.StatusOK, answer)
}

// authorized reports whether r carries the bearer token.
func (t *httpTransport) authorized(r *http.Request) bool {
	scheme, credential, found := strings.Cut(r.Header.Get("Authorization"), " ")
	if !found || !strings.EqualFold(scheme, "Bearer") {
		return false
	}

	got := sha256.Sum256([]byte(strings.TrimSpace(credential)))

	return subtle.ConstantTimeCompare(got[:], t.want[:]) == 1
}

// readBody reads one message, refusing more than the stdio transport accepts
// in a line.
func readBody(w http.ResponseWriter, r *http.Request) ([]byte, error) {
	limited := http.MaxBytesReader(w, r.Body, maxMessage)

	var buffer bytes.Buffer
	if _, err := buffer.ReadFrom(limited); err != nil {
		return nil, err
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
	w.WriteHeader(status)
	_, _ = w.Write(encoded.Bytes())
}

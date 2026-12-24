package cli

import (
	"encoding/json"
	"flag"
	"io"
	"net/http"
	"net/url"
	"strings"
)

// apiRequest is one call to the API, as a verb describes it.
type apiRequest struct {
	method string
	// path is the part after /api/v1, with every identifier already escaped;
	// apiPathOf builds one.
	path   string
	query  url.Values
	header http.Header
	body   []byte
}

// apiPathOf joins path segments into the part after /api/v1, escaping each one,
// so an identifier that holds a slash stays one segment.
func apiPathOf(segments ...string) string {
	escaped := make([]string, len(segments))
	for index, segment := range segments {
		escaped[index] = url.PathEscape(segment)
	}

	return "/" + strings.Join(escaped, "/")
}

// send performs one call, stores its JSON response as the payload, and records
// the identifier a --quiet caller would print: primary, or the response's own
// id when primary is empty.
func (ctx *Context) send(request apiRequest, primary string) error {
	resp, err := ctx.Client.Do(ctx.Ctx, request.method, apiPath(request.path), request.query, request.header, request.body)
	if err != nil {
		return err
	}

	ctx.Data = jsonOrText(resp.Body)
	ctx.Primary = primary
	if ctx.Primary == "" {
		ctx.Primary = fieldValue(resp.Body, "id")
	}

	return nil
}

// jsonFlag resolves a flag that holds a JSON value: the value itself, @<file>,
// or - for stdin. It is refused here when it is not JSON, because the server
// would answer with a 422 about a body the caller never wrote.
func (ctx *Context) jsonFlag(name, value string) (json.RawMessage, error) {
	trimmed := strings.TrimSpace(value)
	switch {
	case trimmed == "":
		return nil, usageError("no %s: pass %s as JSON, @<file>, or - for stdin", name, ownWords("--"+name))
	case trimmed == "-":
		return readDocument(ctx.Env.localFS(), "-", ctx.Env.Stdin)
	case strings.HasPrefix(trimmed, "@"):
		return readDocument(ctx.Env.localFS(), strings.TrimPrefix(trimmed, "@"), ctx.Env.Stdin)
	case !json.Valid([]byte(trimmed)):
		return nil, usageError("%s is not valid JSON: %s", ownWords("--"+name), trimmed)
	default:
		return json.RawMessage(trimmed), nil
	}
}

// jsonObjectFlag is jsonFlag for a value that has to be an object.
func (ctx *Context) jsonObjectFlag(name, value string) (json.RawMessage, error) {
	raw, err := ctx.jsonFlag(name, value)
	if err != nil {
		return nil, err
	}
	var members map[string]json.RawMessage
	if json.Unmarshal(raw, &members) != nil || members == nil {
		return nil, usageError(`%s takes a JSON object, such as '{"name":"value"}'`, ownWords("--"+name))
	}

	return raw, nil
}

// registerIdempotencyFlag attaches --idempotency-key.
func registerIdempotencyFlag(fs *flag.FlagSet, key *string) {
	fs.StringVar(key, "idempotency-key", "", "make a retry safe: a repeat with the same key and the same request answers with the first outcome and writes nothing again")
}

// idempotencyHeader renders the key as the header the server reads, or no
// header at all when the caller gave none.
func idempotencyHeader(key string) http.Header {
	if strings.TrimSpace(key) == "" {
		return nil
	}

	return http.Header{"Idempotency-Key": []string{key}}
}

// verbFlags reads the flags a verb was registered with.
func verbFlags[T any](ctx *Context) (*T, error) {
	flags, ok := ctx.VerbFlags.(*T)
	if !ok {
		return nil, usageError("the %s verb was registered without its flags", ctx.Verb.Path)
	}

	return flags, nil
}

// printResponse prints a response this CLI has no shape for as its own JSON.
func printResponse(w io.Writer, data any) { humanResourceResource(w, data) }

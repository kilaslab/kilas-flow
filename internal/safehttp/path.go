package safehttp

import (
	"net/url"
	"strings"
)

// PathSegment writes a value as one segment of a URL path.
//
// Escaping is the point. The value is data — a chat id a workflow author typed,
// a session a tenant named — and the path around it is the pack's. Substituted
// raw, a slash or a question mark in it silently changes which endpoint a
// request reaches, and that request usually carries a credential. Every place
// that writes data into an outbound path goes through here, so they cannot
// disagree about what is escaped.
func PathSegment(value string) string {
	return url.PathEscape(value)
}

// IsDotSegment reports whether a value is "." or "..", which no escaping makes
// a name: a server, or a proxy in front of it, resolves the two to the path
// above, written out as %2E%2E too. A request with one in place of an ID goes to
// another endpoint than the one it was written for, so the caller refuses it.
func IsDotSegment(value string) bool {
	return value == "." || value == ".."
}

// Query reads the query of a URL, or a form written like one, and keeps all of it.
// net/url leaves out a part with a ";" or a "%" that begins no escape in it, without a
// word; here the first is text like any other, and such a part is read as it stands.
func Query(raw string) url.Values {
	values, err := url.ParseQuery(raw)
	if err == nil {
		return values
	}
	values = url.Values{}
	for part := range strings.SplitSeq(raw, "&") {
		if part == "" {
			continue
		}
		key, value, _ := strings.Cut(part, "=")
		values.Add(unescaped(key), unescaped(value))
	}
	return values
}

func unescaped(text string) string {
	if plain, err := url.QueryUnescape(text); err == nil {
		return plain
	}
	return strings.ReplaceAll(text, "+", " ")
}

package webhook

import (
	"maps"
	"net/http"
	"slices"
	"strings"
)

// RepeatedHeadersKey is where a Respond node's answer lists the headers it
// sends several times: an object of names, each with its values in order.
//
// Beside `headers` rather than inside it, because a response is stored with the
// run and may be read by a server that has not been updated yet. That one skips
// a list under `headers` and would send no cookie at all; so `headers` keeps one
// value of each name, and it sends that one.
const RepeatedHeadersKey = "repeatedHeaders"

// sentOnce are the headers an answer carries once.
//
// Most of them hold one value by definition (RFC 9110), and a client given two
// picks one of its own or refuses the answer: a browser rejects a second
// Access-Control-Allow-Origin, a proxy a second Content-Length. The security
// headers at the end are read as one policy, where a second value can switch
// the first off. Everything else may repeat. Set-Cookie has to, because it is
// the one header whose values cannot be joined with a comma.
var sentOnce = map[string]struct{}{
	"Access-Control-Allow-Credentials": {},
	"Access-Control-Allow-Origin":      {},
	"Access-Control-Max-Age":           {},
	"Age":                              {},
	"Content-Disposition":              {},
	"Content-Length":                   {},
	"Content-Location":                 {},
	"Content-Range":                    {},
	"Content-Type":                     {},
	"Date":                             {},
	"Etag":                             {},
	"Expires":                          {},
	"Last-Modified":                    {},
	"Location":                         {},
	"Retry-After":                      {},
	"Server":                           {},
	"Transfer-Encoding":                {},

	"Content-Security-Policy":   {},
	"Referrer-Policy":           {},
	"Strict-Transport-Security": {},
	"X-Content-Type-Options":    {},
	"X-Frame-Options":           {},
}

// SentOnce reports whether an answer carries this header at most once. The last
// value set is the one that is sent, as it is when a workflow names it twice.
func SentOnce(name string) bool {
	_, found := sentOnce[http.CanonicalHeaderKey(name)]
	return found
}

// appendHeader adds a value to the headers, or replaces the one there for a header
// that is sent once.
func appendHeader(header http.Header, name, value string) {
	if SentOnce(name) {
		header.Set(name, value)
		return
	}
	header.Add(name, value)
}

// replaceHeaders writes headers over those already in the target. A name in both
// keeps only the new values, however many there are.
func replaceHeaders(target, headers http.Header) {
	for name, values := range headers {
		target.Del(name)
		for _, value := range values {
			target.Add(name, value)
		}
	}
}

// responseHeaderEntries reads the response headers a trigger or a Respond node
// was configured with, in either shape they are stored in: n8n's
// `{entries: [{name, value}]}` collection, or KilasFlow's own key/value map,
// where a header sent several times holds a list.
//
// The map is read in the order of its names, so two spellings of one header
// answer the same way on every request.
func responseHeaderEntries(value any) http.Header {
	headers := http.Header{}
	wrapper, ok := value.(map[string]any)
	if !ok {
		return headers
	}
	if entries, present := wrapper["entries"].([]any); present {
		for _, entry := range entries {
			fields, ok := entry.(map[string]any)
			if !ok {
				continue
			}
			name, _ := fields["name"].(string)
			text, _ := fields["value"].(string)
			if strings.TrimSpace(name) != "" {
				appendHeader(headers, name, text)
			}
		}
		return headers
	}
	for _, name := range slices.Sorted(maps.Keys(wrapper)) {
		switch entry := wrapper[name].(type) {
		case string:
			appendHeader(headers, name, entry)
		case []any:
			for _, item := range entry {
				if text, ok := item.(string); ok {
					appendHeader(headers, name, text)
				}
			}
		}
	}
	return headers
}

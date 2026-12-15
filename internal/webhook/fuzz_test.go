package webhook_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/webhook"
)

// fuzzWebhookMaxBody is small so the fuzzer reaches the limit with the inputs
// it produces; the check is the same one the default megabyte goes through.
const fuzzWebhookMaxBody = 8 << 10

// FuzzReadDelivery sends arbitrary bodies, content types and query strings
// through the capture a live webhook request takes — readDelivery, then every
// shape — and checks what reaches the workflow:
//
//   - nothing panics;
//   - the byte limit holds exactly: a body over it is refused and one at or
//     under it is captured, with RawBody equal to the bytes sent;
//   - the decoded body, and every shape's item, is a value the execution store
//     can keep: it encodes as JSON and decodes back to the same value (a
//     string that is not UTF-8 aside, which JSON cannot carry);
//   - decoding does not amplify: the encoded body is at most a small multiple
//     of the bytes received, so a delivery under the limit cannot become an
//     item that is not.
func FuzzReadDelivery(f *testing.F) {
	for _, seed := range []struct{ contentType, query, body string }{
		{"application/json", "a=1&a=2", `{"event":"message","session":"default","n":[1,2.5,null,true]}`},
		{"application/json; charset=utf-8", "", `[{"a":"b"}]`},
		{"text/plain", "", "hello there"},
		{"application/x-www-form-urlencoded", "", "From=%2B628123&Body=basic+plan%3F&tags=a&tags=b"},
		{"application/xml", "", `<a><b>1</b><b x="y">2</b><c/></a>`},
		{"text/xml", "", `<?xml version="1.0"?><soap:Envelope xmlns:soap="s"><soap:Body><m>t</m></soap:Body></soap:Envelope>`},
		{"application/atom+xml", "", `<feed><entry>one</entry><entry>two</entry></feed>`},
		{"multipart/form-data; boundary=XyZ", "", "--XyZ\r\nContent-Disposition: form-data; name=\"note\"\r\n\r\nhi\r\n" +
			"--XyZ\r\nContent-Disposition: form-data; name=\"file\"; filename=\"a.png\"\r\nContent-Type: image/png\r\n\r\n\x89PNG\r\n\x1a\n\x00\r\n" +
			"--XyZ\r\nContent-Disposition: form-data; name=\"note\"\r\n\r\nagain\r\n--XyZ--\r\n"},
		{"image/png", "", "\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR"},
		{"", "q=%ff", "\xff\xfe"},
	} {
		f.Add(seed.contentType, seed.query, []byte(seed.body))
	}

	handler := webhook.NewHandler(nil, nil, nil, nil, webhook.Limits{MaxBodyBytes: fuzzWebhookMaxBody})
	binding := repository.WebhookBinding{Path: "fuzz", Method: http.MethodPost}

	f.Fuzz(func(t *testing.T, contentType, query string, body []byte) {
		request := httptest.NewRequest(http.MethodPost, "/webhook/fuzz", bytes.NewReader(body))
		request.URL.RawQuery = query
		if contentType != "" {
			request.Header.Set("Content-Type", contentType)
		}
		delivery, err := webhook.ReadDeliveryForTest(handler, request, binding)
		if len(body) > fuzzWebhookMaxBody {
			if err == nil {
				t.Fatalf("a %d-byte body was captured past the %d-byte limit", len(body), fuzzWebhookMaxBody)
			}
			return
		}
		if err != nil {
			t.Fatalf("a %d-byte body under the limit was refused: %v", len(body), err)
		}
		if !bytes.Equal(delivery.RawBody, body) {
			t.Fatalf("RawBody is not the bytes sent")
		}

		encoded := fuzzRoundTrip(t, "body", delivery.Body)
		// A body that is not text keeps its Content-Type as the binary's
		// mimeType, and a header is not counted against the body limit, so
		// the header bounds the output too: 6 bytes for each invalid byte,
		// which encodes as \ufffd.
		if limit := 8*len(body) + 6*len(contentType) + 256; len(encoded) > limit {
			t.Fatalf("a %d-byte %q body decoded to %d bytes of JSON", len(body), contentType, len(encoded))
		}
		for _, shape := range []webhook.Shape{webhook.ShapeEnvelope, webhook.ShapeN8NCore, webhook.ShapeBodyAsItem, webhook.ShapeFormSubmission} {
			fuzzRoundTrip(t, string(shape), shape.Apply(delivery))
		}
	})
}

// fuzzRoundTrip encodes a value as the execution store does and requires it
// to decode back unchanged, comparing against the value with each invalid
// UTF-8 byte replaced as encoding/json replaces it.
func fuzzRoundTrip(t *testing.T, what string, value any) []byte {
	t.Helper()
	encoded, err := json.Marshal(value)
	if err != nil {
		t.Fatalf("%s %#v does not encode as JSON: %v", what, value, err)
	}
	var decoded any
	if err := json.Unmarshal(encoded, &decoded); err != nil {
		t.Fatalf("%s encodes to JSON that does not decode: %v", what, err)
	}
	collided := false
	if want := fuzzJSONView(value, &collided); !collided && !reflect.DeepEqual(decoded, want) {
		t.Fatalf("%s does not survive JSON:\n got %#v\nwant %#v", what, decoded, want)
	}
	return encoded
}

// fuzzJSONView is the value encoding/json reads back: numbers as float64,
// typed maps and slices as their generic form, and each invalid UTF-8 byte as
// U+FFFD. Two keys that differ only in invalid bytes become one JSON key,
// and which value wins is map order, so collided reports that the view cannot
// be compared.
func fuzzJSONView(value any, collided *bool) any {
	switch typed := value.(type) {
	case string:
		if utf8.ValidString(typed) {
			return typed
		}
		var builder strings.Builder
		for _, r := range typed {
			builder.WriteRune(r)
		}
		return builder.String()
	case map[string]any:
		view := make(map[string]any, len(typed))
		for key, entry := range typed {
			name := fuzzJSONView(key, collided).(string)
			if _, taken := view[name]; taken {
				*collided = true
			}
			view[name] = fuzzJSONView(entry, collided)
		}
		return view
	case []any:
		view := make([]any, len(typed))
		for index, entry := range typed {
			view[index] = fuzzJSONView(entry, collided)
		}
		return view
	default:
		encoded, err := json.Marshal(value)
		if err != nil {
			return value
		}
		var decoded any
		if err := json.Unmarshal(encoded, &decoded); err != nil {
			return value
		}
		return decoded
	}
}

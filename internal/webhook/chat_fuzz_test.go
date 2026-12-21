package webhook_test

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"regexp"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/webhook"
)

// fuzzChatMaxBody sits above the 16 KiB a message's text may be, so the
// protocol's own bound is reached under the body limit and not only by it.
const fuzzChatMaxBody = 24 << 10

// fuzzChatAllowed is the allow list the fuzzed chat holds files to: a family,
// and two exact types.
const fuzzChatAllowed = "image/*, text/plain, application/pdf"

var (
	fuzzChatSession = regexp.MustCompile(`^[A-Za-z0-9._:-]{1,128}$`)
	fuzzChatKeys    = map[string]bool{"action": true, "sessionId": true, "chatInput": true, "metadata": true, webhook.ChatFilesKey: true}
)

// fuzzChatForm is a multipart message: its fields, then its files as name,
// type and contents.
func fuzzChatForm(boundary string, fields [][2]string, files ...[3]string) []byte {
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	if err := writer.SetBoundary(boundary); err != nil {
		panic(err)
	}
	for _, field := range fields {
		_ = writer.WriteField(field[0], field[1])
	}
	for _, file := range files {
		header := textproto.MIMEHeader{}
		header.Set("Content-Disposition", `form-data; name="files"; filename="`+file[0]+`"`)
		if file[1] != "" {
			header.Set("Content-Type", file[1])
		}
		part, _ := writer.CreatePart(header)
		_, _ = part.Write([]byte(file[2]))
	}
	_ = writer.Close()
	return body.Bytes()
}

// FuzzChatRequest sends arbitrary chat messages — JSON and multipart bodies
// under any content type — through the reading a live public chat's POST
// takes, the delivery capture and then the chat protocol, and checks what it
// would queue:
//
//   - nothing panics;
//   - the body limit holds: a body over it is never read as a message;
//   - a refusal is the client's to fix: 400, or 415 for an encoding the chat
//     does not take;
//   - an accepted message holds the protocol and nothing more: the item has
//     only the protocol's keys, a known action, a session id of the allowed
//     shape, message text exactly when it sends a message and within 16 KiB,
//     metadata that is an object within its bounds, and at most ten files,
//     only with a sent message, each named without a directory, of a type
//     the chat takes, with contents that decode;
//   - the item is a value the execution store can keep, and it does not
//     amplify the body past what base64 and JSON escaping account for.
func FuzzChatRequest(f *testing.F) {
	const boundary = "chatfuzz"
	form := "multipart/form-data; boundary=" + boundary
	for _, seed := range []struct {
		contentType string
		body        []byte
	}{
		{"application/json", []byte(`{"action":"sendMessage","sessionId":"s-1","chatInput":"hello"}`)},
		{"", []byte(`{"action":"loadPreviousSession","sessionId":"visitor:42.a_b-c"}`)},
		{"application/json; charset=utf-8", []byte(`{"action":"sendMessage","sessionId":"s","chatInput":"","metadata":{"page":"/pricing","n":[1,2.5,null,true]}}`)},
		{"application/vnd.api+json", []byte(`{"action":"sendMessage","sessionId":"s","chatInput":"<b>&\u2028","extra":"dropped","user":{"id":"forged"}}`)},
		{"application/json", []byte(`{"action":"sendMessage","sessionId":"s","chatInput":"` + strings.Repeat("a", webhook.MaxChatInputBytes+1) + `"}`)},
		{"application/json", []byte(`{"action":"sendMessage","sessionId":"s","chatInput":"\xff\xfe","metadata":{"\xff":"\ud800"}}`)},
		{"application/json", []byte(`{"action":"sendMessage","sessionId":"s","chatInput":"x","metadata":{"a":` + strings.Repeat("[", 999) + strings.Repeat("]", 999) + `}}`)},
		{"text/plain", []byte("hello")},
		{form, fuzzChatForm(boundary, [][2]string{{"action", "sendMessage"}, {"sessionId", "s-1"}, {"chatInput", "see attached"}},
			[3]string{"photo.png", "image/png", "\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR"},
			[3]string{"../../etc/notes.txt", "", "plain words"},
			[3]string{"C:\\Users\\a\\scan.pdf", "application/octet-stream", "%PDF-1.7\n"})},
		{form, fuzzChatForm(boundary, [][2]string{{"action", "sendMessage"}, {"sessionId", "s-1"}, {"chatInput", "x"}, {"metadata", `{"a":1}`}, {"widget", "kept out"}},
			[3]string{"photo.png", "image/png", "<!DOCTYPE html><script>alert(1)</script>"})},
		{form, fuzzChatForm(boundary, [][2]string{{"action", "loadPreviousSession"}, {"sessionId", "s-1"}, {"sessionId", "s-2"}})},
		{form, fuzzChatForm(boundary, [][2]string{{"action", "sendMessage"}, {"sessionId", "s-1"}, {"chatInput", "\xff"}})},
		{"multipart/form-data", []byte("--x\r\n\r\n--x--\r\n")},
	} {
		f.Add(seed.contentType, seed.body)
	}

	handler := webhook.NewHandler(nil, nil, nil, nil, webhook.Limits{MaxBodyBytes: fuzzChatMaxBody})
	binding := repository.WebhookBinding{Path: "fuzz", Method: http.MethodPost, Parameters: map[string]any{
		"public": true,
		"options": map[string]any{
			"allowFileUploads": true, "allowedFilesMimeTypes": fuzzChatAllowed,
			"allowedOrigins": "*", "loadPreviousSession": "memory",
		},
	}}

	f.Fuzz(func(t *testing.T, contentType string, body []byte) {
		request := httptest.NewRequest(http.MethodPost, "/webhook/fuzz/chat", bytes.NewReader(body))
		if contentType != "" {
			request.Header.Set("Content-Type", contentType)
		}
		item, refused, err := webhook.ChatMessageForTest(handler, request, binding)
		if len(body) > fuzzChatMaxBody {
			if err == nil {
				t.Fatalf("a %d-byte body was read past the %d-byte limit", len(body), fuzzChatMaxBody)
			}
			return
		}
		if err != nil {
			t.Fatalf("a %d-byte body under the limit was refused at capture: %v", len(body), err)
		}
		if refused != 0 {
			if refused != http.StatusBadRequest && refused != http.StatusUnsupportedMediaType {
				t.Fatalf("refused with %d, want 400 or 415", refused)
			}
			return
		}
		fuzzCheckChatItem(t, item)

		encoded := fuzzRoundTrip(t, "chat item", item)
		// Base64 takes four bytes for three, and JSON escapes a byte to six
		// at most (\u003c for <); the keys and quoting are bounded too.
		if limit := 8*len(body) + 512; len(encoded) > limit {
			t.Fatalf("a %d-byte %q body became %d bytes of item", len(body), contentType, len(encoded))
		}
	})
}

// fuzzCheckChatItem holds an accepted message's item to the protocol.
func fuzzCheckChatItem(t *testing.T, item map[string]any) {
	t.Helper()
	for key := range item {
		if !fuzzChatKeys[key] {
			t.Fatalf("item carries %q, which is not the protocol's", key)
		}
	}
	action, _ := item["action"].(string)
	if action != webhook.ChatActionSend && action != webhook.ChatActionLoad {
		t.Fatalf("item action = %#v", item["action"])
	}
	if session, _ := item["sessionId"].(string); !fuzzChatSession.MatchString(session) {
		t.Fatalf("item sessionId = %#v", item["sessionId"])
	}
	input, hasInput := item["chatInput"]
	if hasInput != (action == webhook.ChatActionSend) {
		t.Fatalf("a %s item has chatInput %v", action, hasInput)
	}
	if hasInput {
		text, isText := input.(string)
		if !isText || len(text) > webhook.MaxChatInputBytes || !utf8.ValidString(text) {
			t.Fatalf("item chatInput is not text within the limit: %d bytes", len(text))
		}
	}
	if metadata, present := item["metadata"]; present {
		object, isObject := metadata.(map[string]any)
		if !isObject {
			t.Fatalf("item metadata = %#v, want an object", metadata)
		}
		var compact bytes.Buffer
		encoder := json.NewEncoder(&compact)
		encoder.SetEscapeHTML(false)
		if err := encoder.Encode(object); err != nil {
			t.Fatalf("item metadata does not encode: %v", err)
		}
		// An invalid byte read as U+FFFD is three; nothing else grows.
		if compact.Len() > 3*webhook.MaxChatMetadataBytes+1 {
			t.Fatalf("item metadata is %d bytes", compact.Len())
		}
		if depth := fuzzDepth(object); depth+1 > webhook.MaxBodyDepthForTest {
			t.Fatalf("item metadata nests %d deep inside the item", depth)
		}
	}
	files, hasFiles := item[webhook.ChatFilesKey]
	if !hasFiles {
		return
	}
	list, isList := files.([]any)
	if !isList || len(list) == 0 || len(list) > webhook.MaxChatFiles || action != webhook.ChatActionSend {
		t.Fatalf("a %s item carries files %#v", action, files)
	}
	for _, entry := range list {
		file, _ := entry.(map[string]any)
		name, _ := file["fileName"].(string)
		mimeType, _ := file["mimeType"].(string)
		data, _ := file["data"].(string)
		if name == "" || strings.ContainsAny(name, `/\`) || !utf8.ValidString(name) {
			t.Fatalf("file name %q", name)
		}
		family, _, _ := strings.Cut(mimeType, "/")
		if family != "image" && mimeType != "text/plain" && mimeType != "application/pdf" {
			t.Fatalf("file %q of type %q is outside %q", name, mimeType, fuzzChatAllowed)
		}
		if _, err := base64.StdEncoding.DecodeString(data); err != nil {
			t.Fatalf("file %q contents do not decode: %v", name, err)
		}
	}
}

// fuzzDepth is how deeply objects and arrays nest in a decoded value.
func fuzzDepth(value any) int {
	deepest := 0
	switch typed := value.(type) {
	case map[string]any:
		for _, entry := range typed {
			deepest = max(deepest, fuzzDepth(entry))
		}
	case []any:
		for _, entry := range typed {
			deepest = max(deepest, fuzzDepth(entry))
		}
	default:
		return 0
	}
	return deepest + 1
}

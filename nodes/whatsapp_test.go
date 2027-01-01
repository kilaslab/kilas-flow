package nodes_test

// The WhatsApp node's media operations, its uploads from binary data, Meta's
// error answers and its rate limit, against an in-process stand-in for the
// Graph API and for Meta's media host. The message sends themselves are in
// chatops_test.go beside the other chat nodes'.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/binary"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

const metaToken = "meta-token-1"

// metaRequest is one request the stand-in received, with a form's parts.
type metaRequest struct {
	Method, Path, RawQuery, Authorization, ContentType string
	ContentLength                                      int64
	Body                                               []byte
	Fields                                             map[string]string
	FileName, FileType                                 string
	File                                               []byte
}

// metaStub answers each request with what answer writes for it.
type metaStub struct {
	*httptest.Server
	mu       sync.Mutex
	requests []metaRequest
}

func newMetaStub(t *testing.T, answer func(w http.ResponseWriter, request metaRequest)) *metaStub {
	t.Helper()
	stub := &metaStub{}
	stub.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		received := metaRequest{
			Method: r.Method, Path: r.URL.Path, RawQuery: r.URL.RawQuery, Authorization: r.Header.Get("Authorization"),
			ContentType: r.Header.Get("Content-Type"), ContentLength: r.ContentLength,
		}
		received.Body, _ = io.ReadAll(r.Body)
		if media, parameters, err := mime.ParseMediaType(received.ContentType); err == nil && media == "multipart/form-data" {
			received.Fields = map[string]string{}
			reader := multipart.NewReader(bytes.NewReader(received.Body), parameters["boundary"])
			for {
				part, err := reader.NextPart()
				if err != nil {
					break
				}
				contents, _ := io.ReadAll(part)
				if part.FileName() != "" {
					received.FileName, received.FileType, received.File = part.FileName(), part.Header.Get("Content-Type"), contents
					continue
				}
				received.Fields[part.FormName()] = string(contents)
			}
		}
		stub.mu.Lock()
		stub.requests = append(stub.requests, received)
		stub.mu.Unlock()
		answer(w, received)
	}))
	t.Cleanup(stub.Close)
	return stub
}

func (stub *metaStub) received() []metaRequest {
	stub.mu.Lock()
	defer stub.mu.Unlock()
	return append([]metaRequest(nil), stub.requests...)
}

func (stub *metaStub) policy(t *testing.T) safehttp.Policy {
	t.Helper()
	policy := safehttp.DefaultPolicy()
	if policy.AllowPrivateNetworks {
		t.Fatal("the default policy allows private networks, which would make these tests prove nothing")
	}
	policy.AllowedPrivateEndpoints = []string{strings.TrimPrefix(stub.URL, "http://")}
	return policy
}

func (stub *metaStub) executor(t *testing.T) *nodes.WhatsAppExecutor {
	t.Helper()
	return nodes.NewWhatsAppExecutorAt(stub.policy(t), stub.URL+"/v21.0")
}

func writeJSON(w http.ResponseWriter, status int, body string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = io.WriteString(w, body)
}

// metaRun is a run with the stand-in's credential and a binary store.
type metaRun struct {
	request engine.Request
	store   *binary.Scoped
}

func newMetaRun(t *testing.T, stub *metaStub) metaRun {
	t.Helper()
	store, err := binary.NewFileStore(t.TempDir(), 1<<20)
	if err != nil {
		t.Fatalf("NewFileStore() error = %v", err)
	}
	scoped := binary.For(store, "tenant-a", "exec-1")
	credential := engine.Credential{
		Name: "WhatsApp", Type: nodes.WhatsAppCredentialType, AllowedDomains: []string{httptestHost(stub.URL)},
		Fields: map[string]string{"accessToken": metaToken, "businessAccountId": "102938"},
	}
	return metaRun{request: engine.Request{Credentials: chatCredentials{"cred": credential}, Binaries: scoped}, store: scoped}
}

func (run metaRun) execute(t *testing.T, executor *nodes.WhatsAppExecutor, parameters map[string]any, item workflow.Item) (workflow.Item, error) {
	t.Helper()
	output, err := executor.Execute(context.Background(), chatIR(nodes.WhatsAppNodeType, nodes.WhatsAppCredentialType, parameters),
		workflow.NodeInput{"main": {item}}, run.request)
	if err != nil {
		return workflow.Item{}, err
	}
	if len(output) != 1 || len(output[0]) != 1 {
		t.Fatalf("output = %#v, want one item", output)
	}
	return output[0][0], nil
}

func (run metaRun) read(t *testing.T, reference workflow.BinaryRef) []byte {
	t.Helper()
	stored, _, err := run.store.Get(reference.ID)
	if err != nil {
		t.Fatalf("Get(%q) error = %v", reference.ID, err)
	}
	defer func() { _ = stored.Close() }()
	contents, err := io.ReadAll(stored)
	if err != nil {
		t.Fatalf("read the stored file: %v", err)
	}
	return contents
}

// The shape a media ID resolves to, as Meta documents it.
func mediaAnswer(link string) string {
	return `{"messaging_product":"whatsapp","url":"` + link + `","mime_type":"audio/ogg; codecs=opus",` +
		`"sha256":"7d3e4ba4b3b2fd8cbd1d2a1f6f0e8c2a1f6f0e8c2a1f6f0e8c2a1f6f0e8c2a1f","file_size":"7","id":"1037543291543636"}`
}

// Get Media URL is n8n's Download: Meta's answer for the media ID, and
// nothing fetched beyond it.
func TestWhatsAppGetsAMediaURL(t *testing.T) {
	t.Parallel()
	stub := newMetaStub(t, func(w http.ResponseWriter, _ metaRequest) {
		writeJSON(w, http.StatusOK, mediaAnswer("https://lookaside.fbsbx.com/whatsapp_business/attachments/?mid=1037543291543636&ext=1&hash=ATu"))
	})
	run := newMetaRun(t, stub)
	item, err := run.execute(t, stub.executor(t), map[string]any{
		"resource": "media", "operation": "mediaUrlGet", "mediaGetId": "={{ $json.audio.id }}",
	}, workflow.Item{JSON: map[string]any{"audio": map[string]any{"id": "1037543291543636"}}})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	requests := stub.received()
	if len(requests) != 1 {
		t.Fatalf("the stand-in received %d requests, want 1", len(requests))
	}
	if got := requests[0]; got.Method != http.MethodGet || got.Path != "/v21.0/1037543291543636" || got.Authorization != "Bearer "+metaToken {
		t.Errorf("called %s %s with %q, want GET /v21.0/1037543291543636 with the token", got.Method, got.Path, got.Authorization)
	}
	if item.JSON["url"] != "https://lookaside.fbsbx.com/whatsapp_business/attachments/?mid=1037543291543636&ext=1&hash=ATu" ||
		item.JSON["mime_type"] != "audio/ogg; codecs=opus" || item.JSON["id"] != "1037543291543636" {
		t.Errorf("item = %#v, want Meta's answer as it is", item.JSON)
	}
	if len(item.Binary) != 0 {
		t.Errorf("binary = %#v, want none: Get media URL does not download", item.Binary)
	}
}

// Download Media resolves the ID and fetches the file from the URL Meta
// returned, with the same token, into the binary field it names.
func TestWhatsAppDownloadsMediaFromTheURLMetaReturned(t *testing.T) {
	t.Parallel()
	voice := []byte("OggS\x00\x02voice")
	var stub *metaStub
	stub = newMetaStub(t, func(w http.ResponseWriter, request metaRequest) {
		if strings.HasPrefix(request.Path, "/whatsapp_business/attachments/") {
			if request.Authorization != "Bearer "+metaToken {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			w.Header().Set("Content-Type", "audio/ogg")
			_, _ = w.Write(voice)
			return
		}
		writeJSON(w, http.StatusOK, mediaAnswer(stub.URL+"/whatsapp_business/attachments/?mid=1037543291543636&ext=1&hash=ATu"))
	})
	run := newMetaRun(t, stub)
	executor := stub.executor(t).FetchMediaFrom("http", strings.TrimPrefix(stub.URL, "http://"))

	item, err := run.execute(t, executor, map[string]any{
		"resource": "media", "operation": "mediaDownload", "mediaGetId": "1037543291543636", "mediaPropertyName": "voice",
	}, workflow.Item{JSON: map[string]any{}})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	requests := stub.received()
	if len(requests) != 2 {
		t.Fatalf("the stand-in received %d requests, want the media ID and the file", len(requests))
	}
	if got := requests[1]; got.Method != http.MethodGet || got.Path != "/whatsapp_business/attachments/" ||
		got.RawQuery != "mid=1037543291543636&ext=1&hash=ATu" || got.Authorization != "Bearer "+metaToken {
		t.Errorf("downloaded %s %s?%s with %q, want the URL Meta returned, with the token", got.Method, got.Path, got.RawQuery, got.Authorization)
	}
	reference, found := item.Binary["voice"]
	if !found {
		t.Fatalf("binary = %#v, want the file under voice", item.Binary)
	}
	if contents := run.read(t, reference); !bytes.Equal(contents, voice) {
		t.Errorf("stored %q, want the file Meta served", contents)
	}
	if reference.MediaType != "audio/ogg" || reference.FileName != "whatsapp-1037543291543636.ogg" || reference.Size != int64(len(voice)) {
		t.Errorf("stored as %q, %q, %d bytes, want audio/ogg named whatsapp-1037543291543636.ogg", reference.MediaType, reference.FileName, reference.Size)
	}
	if item.JSON["id"] != "1037543291543636" || item.JSON["mime_type"] == nil {
		t.Errorf("item = %#v, want Meta's answer for the media ID beside the file", item.JSON)
	}
}

// The download goes only to Meta's media host over HTTPS. An answer naming
// any other address is refused before the token goes anywhere.
func TestWhatsAppDownloadsMediaOnlyFromMetasMediaHost(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		link    func(stub *metaStub) string
		fetchAt bool
		want    string
	}{
		"another host":     {func(*metaStub) string { return "https://attacker.test/x.ogg" }, false, `"attacker.test"`},
		"a look-alike":     {func(*metaStub) string { return "https://lookaside.fbsbx.com.attacker.test/x.ogg" }, false, "lookaside.fbsbx.com.attacker.test"},
		"plain http":       {func(*metaStub) string { return "http://lookaside.fbsbx.com/x.ogg" }, false, "only over https"},
		"credentials":      {func(*metaStub) string { return "https://user:pass@lookaside.fbsbx.com/x.ogg" }, false, "does not fetch"},
		"the stand-in":     {func(stub *metaStub) string { return stub.URL + "/x.ogg" }, false, "lookaside.fbsbx.com"},
		"no url":           {func(*metaStub) string { return "" }, false, "no download URL"},
		"another stand-in": {func(*metaStub) string { return "http://127.0.0.1:1/x.ogg" }, true, `"127.0.0.1"`},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var stub *metaStub
			stub = newMetaStub(t, func(w http.ResponseWriter, _ metaRequest) {
				writeJSON(w, http.StatusOK, `{"url":"`+test.link(stub)+`","mime_type":"audio/ogg","id":"9"}`)
			})
			executor := stub.executor(t)
			if test.fetchAt {
				executor.FetchMediaFrom("http", strings.TrimPrefix(stub.URL, "http://"))
			}
			_, err := newMetaRun(t, stub).execute(t, executor, map[string]any{
				"resource": "media", "operation": "mediaDownload", "mediaGetId": "9",
			}, workflow.Item{JSON: map[string]any{}})
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("Execute() error = %v, want a refusal naming %s", err, test.want)
			}
			if requests := stub.received(); len(requests) != 1 {
				t.Errorf("the stand-in received %d requests, want only the media ID's", len(requests))
			}
		})
	}
}

// Upload Media sends the item's file as a form with Meta's two other fields,
// under the file name the node sets.
func TestWhatsAppUploadsTheItemsFile(t *testing.T) {
	t.Parallel()
	stub := newMetaStub(t, func(w http.ResponseWriter, _ metaRequest) { writeJSON(w, http.StatusOK, `{"id":"3051234567890"}`) })
	run := newMetaRun(t, stub)
	photo := []byte("\xff\xd8\xff\xe0 a jpeg")
	reference, err := run.store.Put("IMG_0001.jpg", "image/jpeg", bytes.NewReader(photo))
	if err != nil {
		t.Fatalf("Put() error = %v", err)
	}

	item, err := run.execute(t, stub.executor(t), map[string]any{
		"resource": "media", "operation": "mediaUpload", "phoneNumberId": "106540352242922", "mediaPropertyName": "photo",
		"additionalFields": map[string]any{"mediaFileName": "receipt.jpg"},
	}, workflow.Item{JSON: map[string]any{}, Binary: map[string]workflow.BinaryRef{"photo": reference}})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if item.JSON["id"] != "3051234567890" {
		t.Errorf("item = %#v, want Meta's answer", item.JSON)
	}
	requests := stub.received()
	if len(requests) != 1 {
		t.Fatalf("the stand-in received %d requests, want 1", len(requests))
	}
	got := requests[0]
	if got.Method != http.MethodPost || got.Path != "/v21.0/106540352242922/media" || got.Authorization != "Bearer "+metaToken {
		t.Fatalf("called %s %s with %q", got.Method, got.Path, got.Authorization)
	}
	if got.Fields["messaging_product"] != "whatsapp" || got.Fields["type"] != "image/jpeg" {
		t.Errorf("form fields = %#v, want messaging_product whatsapp and the file's type", got.Fields)
	}
	if got.FileName != "receipt.jpg" || got.FileType != "image/jpeg" || !bytes.Equal(got.File, photo) {
		t.Errorf("file part = %q %q %q, want the item's file as receipt.jpg", got.FileName, got.FileType, got.File)
	}
	if got.ContentLength != int64(len(got.Body)) {
		t.Errorf("Content-Length = %d for a %d-byte body, want the length sent ahead", got.ContentLength, len(got.Body))
	}

	// A binary field the item does not have fails by name and sends nothing.
	_, err = run.execute(t, stub.executor(t), map[string]any{
		"resource": "media", "operation": "mediaUpload", "phoneNumberId": "106540352242922",
	}, workflow.Item{JSON: map[string]any{}, Binary: map[string]workflow.BinaryRef{"photo": reference}})
	if err == nil || !strings.Contains(err.Error(), `"data"`) {
		t.Errorf("Execute() without the field error = %v, want the missing field named", err)
	}
	if requests := stub.received(); len(requests) != 1 {
		t.Errorf("the stand-in received %d requests, want none more", len(requests))
	}
}

// A media message from binary data uploads the file and sends the media ID
// Meta returned, with the caption and the document's file name.
func TestWhatsAppSendsADocumentFromBinaryData(t *testing.T) {
	t.Parallel()
	stub := newMetaStub(t, func(w http.ResponseWriter, request metaRequest) {
		if strings.HasSuffix(request.Path, "/media") {
			writeJSON(w, http.StatusOK, `{"id":"media-77"}`)
			return
		}
		writeJSON(w, http.StatusOK, `{"messaging_product":"whatsapp","contacts":[{"input":"628123","wa_id":"628123"}],"messages":[{"id":"wamid.HBg"}]}`)
	})
	run := newMetaRun(t, stub)
	invoice := []byte("%PDF-1.7 invoice")
	reference, err := run.store.Put("inv.pdf", "application/pdf", bytes.NewReader(invoice))
	if err != nil {
		t.Fatalf("Put() error = %v", err)
	}
	item, err := run.execute(t, stub.executor(t), map[string]any{
		"operation": "send", "phoneNumberId": "106540352242922", "recipientPhoneNumber": "+62 8123",
		"messageType": "document", "mediaPath": "useMedian8n", "mediaPropertyName": "data",
		"additionalFields": map[string]any{"mediaCaption": "Your invoice", "mediaFilename": "invoice-0042.pdf"},
	}, workflow.Item{JSON: map[string]any{}, Binary: map[string]workflow.BinaryRef{"data": reference}})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if messages, _ := item.JSON["messages"].([]any); len(messages) != 1 {
		t.Errorf("item = %#v, want the send's answer", item.JSON)
	}
	requests := stub.received()
	if len(requests) != 2 || requests[0].Path != "/v21.0/106540352242922/media" || requests[1].Path != "/v21.0/106540352242922/messages" {
		t.Fatalf("requests = %#v, want the upload and then the message", requests)
	}
	if requests[0].FileName != "invoice-0042.pdf" || !bytes.Equal(requests[0].File, invoice) || requests[0].Fields["type"] != "application/pdf" {
		t.Errorf("upload = %q %q %#v", requests[0].FileName, requests[0].File, requests[0].Fields)
	}
	sent := string(requests[1].Body)
	for _, want := range []string{`"type":"document"`, `"document":{"caption":"Your invoice","filename":"invoice-0042.pdf","id":"media-77"}`, `"to":"628123"`} {
		if !strings.Contains(sent, want) {
			t.Errorf("message body = %s, want %s", sent, want)
		}
	}
}

func TestWhatsAppDeletesMedia(t *testing.T) {
	t.Parallel()
	stub := newMetaStub(t, func(w http.ResponseWriter, _ metaRequest) { writeJSON(w, http.StatusOK, `{"success":true}`) })
	item, err := newMetaRun(t, stub).execute(t, stub.executor(t), map[string]any{
		"resource": "media", "operation": "mediaUrlDelete", "mediaDeleteId": "3051234567890",
	}, workflow.Item{JSON: map[string]any{}})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if got := stub.received(); len(got) != 1 || got[0].Method != http.MethodDelete || got[0].Path != "/v21.0/3051234567890" {
		t.Errorf("requests = %#v, want DELETE /v21.0/3051234567890", got)
	}
	if item.JSON["success"] != true {
		t.Errorf("item = %#v", item.JSON)
	}
}

// An ID is one path segment: a dot segment is refused and a slash is
// escaped, so no ID reaches another Graph object.
func TestWhatsAppKeepsAnIDToOneSegment(t *testing.T) {
	t.Parallel()
	stub := newMetaStub(t, func(w http.ResponseWriter, _ metaRequest) { writeJSON(w, http.StatusOK, `{"success":true}`) })
	run := newMetaRun(t, stub)
	if _, err := run.execute(t, stub.executor(t), map[string]any{
		"resource": "media", "operation": "mediaUrlGet", "mediaGetId": "..",
	}, workflow.Item{JSON: map[string]any{}}); err == nil || !strings.Contains(err.Error(), "not an ID") {
		t.Errorf("Execute(..) error = %v, want it refused", err)
	}
	if _, err := run.execute(t, stub.executor(t), map[string]any{
		"resource": "media", "operation": "mediaUrlDelete", "mediaDeleteId": "1/messages",
	}, workflow.Item{JSON: map[string]any{}}); err != nil {
		t.Fatalf("Execute(1/messages) error = %v", err)
	}
	if got := stub.received(); len(got) != 1 || got[0].Path != "/v21.0/1/messages" || !strings.Contains(got[0].Method, "DELETE") {
		t.Errorf("requests = %#v, want one DELETE of the escaped segment", got)
	}
}

// Meta's refusal names its message, type, code and trace, and an error item
// carries code as the number Meta wrote, so a flow can branch on it.
func TestWhatsAppSurfacesGraphErrors(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		status int
		body   string
		want   []string
		code   any
	}{
		"recipient not allowed": {http.StatusBadRequest,
			`{"error":{"message":"(#131030) Recipient phone number not in allowed list","type":"OAuthException","code":131030,"error_data":{"messaging_product":"whatsapp","details":"Recipient phone number not in allowed list: Add recipient phone number to recipient list and try again."},"fbtrace_id":"AazXnLAzr8E"}}`,
			[]string{"answered 400 to sending a message", "(#131030) Recipient phone number not in allowed list", "code 131030", "type OAuthException", "fbtrace_id AazXnLAzr8E"}, float64(131030)},
		"expired token": {http.StatusUnauthorized,
			`{"error":{"message":"Error validating access token: Session has expired.","type":"OAuthException","code":190,"error_subcode":463,"fbtrace_id":"A1"}}`,
			[]string{"answered 401", "Session has expired", "code 190", "error_subcode 463"}, float64(190)},
		"not json": {http.StatusBadGateway, "<html><body>Bad   Gateway</body></html>", []string{"answered 502", "Bad Gateway"}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			stub := newMetaStub(t, func(w http.ResponseWriter, _ metaRequest) {
				w.WriteHeader(test.status)
				_, _ = io.WriteString(w, test.body)
			})
			_, err := newMetaRun(t, stub).execute(t, stub.executor(t), map[string]any{
				"operation": "send", "phoneNumberId": "1", "recipientPhoneNumber": "628", "textBody": "hi",
			}, workflow.Item{JSON: map[string]any{}})
			if err == nil {
				t.Fatal("Execute() error = nil, want Meta's refusal")
			}
			for _, want := range test.want {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error = %q, want %q in it", err, want)
				}
			}
			if strings.Contains(err.Error(), metaToken) {
				t.Errorf("error = %q carries the token", err)
			}
			var graphError *nodes.FacebookGraphError
			if !errors.As(err, &graphError) {
				t.Fatalf("error %T is not a Graph error with item fields", err)
			}
			fields := graphError.ItemErrorFields()
			if fields["code"] != test.code {
				t.Errorf("item error code = %#v, want %#v", fields["code"], test.code)
			}
			if fields["httpCode"] == "" {
				t.Errorf("item error fields = %#v, want the status as httpCode", fields)
			}
		})
	}
}

// Since November 2026 someone with a WhatsApp username can write without a
// number. Meta takes the ID that comes instead in a field of its own.
func TestWhatsAppWritesToAUserIDAsToANumber(t *testing.T) {
	t.Parallel()
	stub := newMetaStub(t, func(w http.ResponseWriter, _ metaRequest) {
		writeJSON(w, http.StatusOK, `{"messaging_product":"whatsapp","messages":[{"id":"wamid.1"}]}`)
	})
	send := func(recipient string) error {
		_, err := newMetaRun(t, stub).execute(t, stub.executor(t), map[string]any{
			"operation": "send", "phoneNumberId": "1", "recipientPhoneNumber": recipient, "textBody": "hi",
		}, workflow.Item{JSON: map[string]any{}})
		return err
	}
	for _, test := range [][3]string{
		{"US.13491208655302741918", "recipient", "US.13491208655302741918"}, {"ID.ENT.11815799212886844830", "recipient", "ID.ENT.11815799212886844830"},
		{"+62 812-3456", "to", "628123456"},
	} {
		if err := send(test[0]); err != nil {
			t.Fatalf("send to %s: %v", test[0], err)
		}
		requests := stub.received()
		var body map[string]any
		if err := json.Unmarshal(requests[len(requests)-1].Body, &body); err != nil {
			t.Fatal(err)
		}
		for field, want := range map[string]any{"to": nil, "recipient": nil, test[1]: test[2]} {
			if body[field] != want {
				t.Errorf("%s: %s = %v, want %v", test[0], field, body[field], want)
			}
		}
	}
	if err := send(""); err == nil || !strings.Contains(err.Error(), "from_user_id") {
		t.Errorf("error = %v, want it to say where the ID is", err)
	}
}

// A 429 is waited out for Meta's Retry-After, or a growing wait without one,
// a bounded number of times; the message is sent once it is let through.
func TestWhatsAppWaitsOutARateLimit(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	answered := 0
	stub := newMetaStub(t, func(w http.ResponseWriter, _ metaRequest) {
		mu.Lock()
		answered++
		turn := answered
		mu.Unlock()
		switch turn {
		case 1:
			w.Header().Set("Retry-After", "3")
			writeJSON(w, http.StatusTooManyRequests, `{"error":{"message":"(#80007) Rate limit hit","code":80007}}`)
		case 2:
			writeJSON(w, http.StatusTooManyRequests, `{"error":{"message":"(#80007) Rate limit hit","code":80007}}`)
		default:
			writeJSON(w, http.StatusOK, `{"messaging_product":"whatsapp","messages":[{"id":"wamid.1"}]}`)
		}
	})
	executor := stub.executor(t)
	item, err := newMetaRun(t, stub).execute(t, executor, map[string]any{
		"operation": "send", "phoneNumberId": "1", "recipientPhoneNumber": "628", "messageType": "text", "textBody": "hi",
	}, workflow.Item{JSON: map[string]any{}})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if messages, _ := item.JSON["messages"].([]any); len(messages) != 1 {
		t.Errorf("item = %#v, want the answer after the wait", item.JSON)
	}
	if waits := executor.Waits(); len(waits) != 2 || waits[0] != 3*time.Second || waits[1] != 2*time.Second {
		t.Errorf("waits = %v, want Meta's 3s and then the second fallback, 2s", waits)
	}
	if requests := stub.received(); len(requests) != 3 {
		t.Errorf("the stand-in received %d requests, want 3", len(requests))
	}
}

func TestWhatsAppGivesUpOnARateLimitThatDoesNotLift(t *testing.T) {
	t.Parallel()
	stub := newMetaStub(t, func(w http.ResponseWriter, _ metaRequest) {
		w.Header().Set("Retry-After", "600")
		writeJSON(w, http.StatusTooManyRequests, `{"error":{"message":"(#130429) Rate limit hit","type":"OAuthException","code":130429}}`)
	})
	executor := stub.executor(t)
	_, err := newMetaRun(t, stub).execute(t, executor, map[string]any{
		"resource": "media", "operation": "mediaUrlGet", "mediaGetId": "9",
	}, workflow.Item{JSON: map[string]any{}})
	if err == nil || !strings.Contains(err.Error(), "answered 429") || !strings.Contains(err.Error(), "code 130429") ||
		!strings.Contains(err.Error(), "still rate limited after 3 retries") {
		t.Fatalf("Execute() error = %v, want the 429 with Meta's code after the retries", err)
	}
	if requests := stub.received(); len(requests) != 4 {
		t.Errorf("the stand-in received %d requests, want the call and 3 retries", len(requests))
	}
	for _, wait := range executor.Waits() {
		if wait != time.Minute {
			t.Errorf("wait = %v, want Meta's 600s capped at a minute", wait)
		}
	}
}

// A web page served in place of the file is not stored as the file.
func TestWhatsAppDoesNotStoreAPageAsTheMedia(t *testing.T) {
	t.Parallel()
	var stub *metaStub
	stub = newMetaStub(t, func(w http.ResponseWriter, request metaRequest) {
		if strings.HasPrefix(request.Path, "/whatsapp_business/") {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = io.WriteString(w, "<html>Sorry, this content isn't available right now</html>")
			return
		}
		writeJSON(w, http.StatusOK, mediaAnswer(stub.URL+"/whatsapp_business/attachments/?mid=1"))
	})
	executor := stub.executor(t).FetchMediaFrom("http", strings.TrimPrefix(stub.URL, "http://"))
	_, err := newMetaRun(t, stub).execute(t, executor, map[string]any{
		"resource": "media", "operation": "mediaDownload", "mediaGetId": "1037543291543636",
	}, workflow.Item{JSON: map[string]any{}})
	if err == nil || !strings.Contains(err.Error(), "web page instead of the audio/ogg file") {
		t.Fatalf("Execute() error = %v, want the page refused", err)
	}
}

// A run that stores no files fails Download Media by name before asking Meta
// for anything.
func TestWhatsAppDownloadNeedsABinaryStore(t *testing.T) {
	t.Parallel()
	stub := newMetaStub(t, func(w http.ResponseWriter, _ metaRequest) { writeJSON(w, http.StatusOK, `{}`) })
	run := newMetaRun(t, stub)
	run.request.Binaries = nil
	_, err := run.execute(t, stub.executor(t), map[string]any{
		"resource": "media", "operation": "mediaDownload", "mediaGetId": "9",
	}, workflow.Item{JSON: map[string]any{}})
	if err == nil || !errors.Is(err, binary.ErrNotConfigured) {
		t.Fatalf("Execute() error = %v, want the missing store named", err)
	}
	if requests := stub.received(); len(requests) != 0 {
		t.Errorf("the stand-in received %d requests, want none", len(requests))
	}
}

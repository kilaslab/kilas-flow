package webhook_test

// Files sent to an API endpoint, from the first byte that arrives until the run
// they started is deleted. What must hold is that a workflow gets a file, that
// no contents are ever in the database, and that whatever turns a request away
// leaves nothing behind. Cases that depend on the database run on both.

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"mime/multipart"
	"net"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/binary"
	"github.com/kilaslab/kilas-flow/internal/chatfiles"
	"github.com/kilaslab/kilas-flow/internal/endpoints"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/inbound"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/shutdown"
	"github.com/kilaslab/kilas-flow/internal/webhook"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// formPart is one part of a multipart form: a file when it has a file name.
type formPart struct{ field, file, media, contents string }

func writeForm(target io.Writer, parts ...formPart) (contentType string) {
	writer := multipart.NewWriter(target)
	for _, part := range parts {
		header := textproto.MIMEHeader{}
		disposition := fmt.Sprintf(`form-data; name=%q`, part.field)
		if part.file != "" {
			disposition += fmt.Sprintf(`; filename=%q`, part.file)
		}
		header.Set("Content-Disposition", disposition)
		if part.media != "" {
			header.Set("Content-Type", part.media)
		}
		body, _ := writer.CreatePart(header)
		_, _ = io.WriteString(body, part.contents)
	}
	_ = writer.Close()
	return writer.FormDataContentType()
}

func formRequest(address string, parts ...formPart) *http.Request {
	var body bytes.Buffer
	contentType := writeForm(&body, parts...)
	request := httptest.NewRequest(http.MethodPost, address, &body)
	request.Header.Set("Content-Type", contentType)
	return request
}

var invoice = formPart{"invoice", "invoice.txt", "text/plain", uploadedText}

// endpointSite serves the site's API endpoints.
type endpointSite struct {
	fileSite
	router http.Handler
	base   string
}

func (site fileSite) endpoints(t *testing.T) endpointSite {
	t.Helper()
	handle, err := site.workflows.EndpointHandle(context.Background(), site.tenant)
	if err != nil {
		t.Fatal(err)
	}
	return endpointSite{fileSite: site, router: endpoints.NewRouter(site.workflows, site.boundary, webhook.ApplyCORS), base: "/endpoints/" + handle + "/v1"}
}

func eachEndpointSite(t *testing.T, check func(t *testing.T, site endpointSite)) {
	eachFileSite(t, func(t *testing.T, site fileSite) { check(t, site.endpoints(t)) })
}

// takes activates POST path. It answers what the trigger was given.
func (site endpointSite) takes(t *testing.T, path string, more map[string]any, extra ...workflow.Node) workflow.StoredWorkflow {
	t.Helper()
	parameters := map[string]any{"method": http.MethodPost, "version": "v1", "path": path}
	maps.Copy(parameters, more)
	if len(extra) == 0 {
		extra = []workflow.Node{respondNode(`{{ JSON.stringify($json.body) }}`, 200)}
	}
	return site.activate(t, endpointDocument("Takes "+path, parameters, extra...))
}

func (site endpointSite) call(request *http.Request) *httptest.ResponseRecorder {
	return site.serveWhileDraining(site.router, request)
}

// triggerItem is the item the last run started from, and its file contents.
func (site endpointSite) triggerItem(t *testing.T, executionID string) (workflow.Item, map[string]string) {
	t.Helper()
	record, err := site.runtime.Get(context.Background(), site.tenant, executionID)
	if err != nil {
		t.Fatal(err)
	}
	var ports [][]workflow.Item
	for _, run := range record.NodeRuns {
		if run.NodeID == "trigger" {
			if err := json.Unmarshal(run.Output, &ports); err != nil {
				t.Fatal(err)
			}
		}
	}
	if len(ports) != 1 || len(ports[0]) != 1 {
		t.Fatalf("run %s (%s, %s) has no trigger item", executionID, record.Status, record.Error)
	}
	contents := map[string]string{}
	for property, reference := range ports[0][0].Binary {
		body, stored, err := site.files.Get(binary.Scope{TenantID: site.tenant.ID, ExecutionID: executionID}, reference.ID)
		if err != nil {
			t.Fatalf("read %s: %v", property, err)
		}
		read, _ := io.ReadAll(body)
		_ = body.Close()
		if stored.Size != reference.Size {
			t.Errorf("%s is %d bytes and said to be %d", property, stored.Size, reference.Size)
		}
		contents[property] = string(read)
	}
	return ports[0][0], contents
}

// nothingLeft fails when a request that was turned away left a file, a mark or a
// run.
func (site endpointSite) nothingLeft(t *testing.T, what string, runs int) {
	t.Helper()
	if left := site.storedFiles(t); len(left) != 0 {
		t.Errorf("%s: binary storage holds %v", what, left)
	}
	if queued := site.queuedCount(); queued != runs {
		t.Errorf("%s: %d runs were queued, want %d", what, queued, runs)
	}
}

func TestAnEndpointIsGivenTheFilesOfAForm(t *testing.T) {
	eachEndpointSite(t, func(t *testing.T, site endpointSite) {
		site.takes(t, "/claims", nil)
		picture := "\x89PNG\r\n\x1a\n\x00\xff\xfe"
		answer := site.call(formRequest(site.base+"/claims",
			formPart{field: "title", contents: "Broken screen"},
			invoice,
			formPart{"photos[]", "front.png", "image/png", picture},
			formPart{"photos[]", "back.png", "image/png", picture + "2"},
			formPart{field: "tag", contents: "a"}, formPart{field: "tag", contents: "b"},
		))
		if answer.Code != http.StatusOK {
			t.Fatalf("answer = %d %s", answer.Code, answer.Body)
		}
		var body map[string]any
		if err := json.Unmarshal(answer.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		want := map[string]any{
			"title": "Broken screen", "tag": []any{"a", "b"},
			"invoice": map[string]any{"fileName": "invoice.txt", "mimeType": "text/plain", "fileSize": float64(len(uploadedText)), "binaryKey": "invoice"},
			"photos[]": []any{
				map[string]any{"fileName": "front.png", "mimeType": "image/png", "fileSize": float64(11), "binaryKey": "photos0"},
				map[string]any{"fileName": "back.png", "mimeType": "image/png", "fileSize": float64(12), "binaryKey": "photos1"},
			},
		}
		if got, wanted := asJSON(body), asJSON(want); got != wanted {
			t.Errorf("the workflow read the body as\n%s\nwant\n%s", got, wanted)
		}

		id := site.lastExecution(t)
		item, contents := site.triggerItem(t, id)
		if !maps.Equal(contents, map[string]string{"invoice": uploadedText, "photos0": picture, "photos1": picture + "2"}) {
			t.Errorf("the item's files = %q", contents)
		}
		if reference := item.Binary["invoice"]; reference.FileName != "invoice.txt" || reference.MediaType != "text/plain" {
			t.Errorf("the invoice is %+v", reference)
		}
		if _, seen := item.JSON[chatfiles.RequestKey]; seen {
			t.Errorf("the workflow sees how its input names the files: %v", item.JSON)
		}
		site.databaseIsClean(t, "finished")
		site.apiIsClean(t, "finished", id)
		if stored := site.storedFiles(t); len(stored) != 3 {
			t.Errorf("binary storage holds %v, want the three files and no mark", stored)
		}

		// The run's page opens a file through this operation.
		download := site.api.Get("/executions/" + id + "/binary/" + item.Binary["invoice"].ID)
		if download.Code != http.StatusOK || download.Body.String() != uploadedText {
			t.Errorf("the file read back = %d %s", download.Code, download.Body)
		}
		stranger := binary.Scope{TenantID: "another-tenant", ExecutionID: id}
		if _, _, err := site.files.Get(stranger, item.Binary["invoice"].ID); !errors.Is(err, binary.ErrNotFound) {
			t.Errorf("another tenant reads the file: %v", err)
		}

		site.deleteRun(t, id)
		site.nothingLeft(t, "after the run was deleted", 1)
	})
}

func asJSON(value any) string {
	text, _ := json.Marshal(value)
	return string(text)
}

func TestABodyThatIsAFileIsOneAndAnyOtherIsNot(t *testing.T) {
	site := newUploadSite(t, webhook.Limits{}, 1<<20)
	site.takes(t, "/any", nil)
	binaryBytes := "\x00\x01\xff\xfe"
	for name, test := range map[string]struct {
		contentType, disposition, body string
		file                           workflow.BinaryRef
		want                           any
	}{
		"a picture":              {contentType: "image/png", body: binaryBytes, file: workflow.BinaryRef{FileName: "file.png", MediaType: "image/png"}},
		"a photo":                {contentType: "image/jpeg", body: binaryBytes, file: workflow.BinaryRef{FileName: "file.jpg", MediaType: "image/jpeg"}},
		"a named PDF":            {contentType: "application/pdf", disposition: `attachment; filename="../../bill.pdf"`, body: "%PDF-1.7", file: workflow.BinaryRef{FileName: "bill.pdf", MediaType: "application/pdf"}},
		"bytes":                  {contentType: "application/octet-stream", body: `{"json":"but called bytes"}`, file: workflow.BinaryRef{FileName: "file", MediaType: "application/octet-stream"}},
		"a drawing":              {contentType: "image/svg+xml", body: "<svg/>", file: workflow.BinaryRef{FileName: "file.svg", MediaType: "image/svg+xml"}},
		"a workbook":             {contentType: "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet", body: "PK", file: workflow.BinaryRef{MediaType: "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"}},
		"no text whatever it is": {contentType: "application/x-unheard-of", body: binaryBytes, file: workflow.BinaryRef{FileName: "file", MediaType: "application/x-unheard-of"}},
		"JSON":                   {contentType: "application/json", body: `{"a":1}`, want: map[string]any{"a": float64(1)}},
		"a JSON API's type":      {contentType: "application/vnd.api+json", body: `{"a":1}`, want: map[string]any{"a": float64(1)}},
		"text":                   {contentType: "text/csv", body: "a,b\n1,2\n", want: "a,b\n1,2\n"},
		"a form":                 {contentType: "application/x-www-form-urlencoded", body: "a=1", want: map[string]any{"a": "1"}},
		"no type":                {body: `[1]`, want: []any{float64(1)}},
		"no bytes":               {contentType: "image/png", want: nil},
	} {
		t.Run(name, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodPost, site.base+"/any", strings.NewReader(test.body))
			request.Header.Set("Content-Type", test.contentType)
			request.Header.Set("Content-Disposition", test.disposition)
			if answer := site.call(request); answer.Code != http.StatusOK {
				t.Fatalf("answer = %d %s", answer.Code, answer.Body)
			}
			item, contents := site.triggerItem(t, site.lastExecution(t))
			if test.file.MediaType == "" {
				if len(item.Binary) != 0 || asJSON(item.JSON["body"]) != asJSON(test.want) {
					t.Errorf("body = %v with files %v, want %v and none", item.JSON["body"], item.Binary, test.want)
				}
				return
			}
			stored := item.Binary["data"]
			if contents["data"] != test.body || stored.MediaType != test.file.MediaType || (test.file.FileName != "" && stored.FileName != test.file.FileName) {
				t.Errorf("the file is %+v holding %q, want %+v holding %q", stored, contents["data"], test.file, test.body)
			}
			described := map[string]any{"fileName": stored.FileName, "mimeType": stored.MediaType, "fileSize": len(test.body), "binaryKey": "data"}
			if asJSON(item.JSON["body"]) != asJSON(described) {
				t.Errorf("body = %v, want %v", item.JSON["body"], described)
			}
		})
	}
}

// newUploadSite is a site on SQLite whose storage takes files up to largest.
func newUploadSite(t *testing.T, limits webhook.Limits, largest int64, options ...func(*webhook.Handler)) endpointSite {
	t.Helper()
	root := t.TempDir()
	files, err := binary.NewFileStore(root, largest)
	if err != nil {
		t.Fatal(err)
	}
	options = append([]func(*webhook.Handler){func(handler *webhook.Handler) { handler.WithBinaries(files) }}, options...)
	site := newChatSite(t, func(deps *engine.ServiceDeps) { deps.Binaries = files }, limits, options...)
	return fileSite{chatSite: site, files: files, root: root, executions: repository.NewExecutionStore(site.db.DB)}.endpoints(t)
}

// What a caller calls a file is shown to people and written to disks, and what
// it says the type is ends up in a header.
func TestAFilesNameAndTypeAreMadeSafe(t *testing.T) {
	site := newUploadSite(t, webhook.Limits{}, 1<<20)
	site.takes(t, "/names", nil)
	for name, test := range map[string]struct{ file, media, wantName, wantType string }{
		"a path":                {"../../etc/passwd", "text/plain", "passwd", "text/plain"},
		"a Windows path":        {`C:\Users\me\cv.pdf`, "application/pdf", "cv.pdf", "application/pdf"},
		"control characters":    {"%01b%0D%0Ax%7F.txt", "text/plain", "bx.txt", "text/plain"},
		"a name turned around":  {"cv\u202Efdp.exe", "application/octet-stream", "cvfdp.exe", ""},
		"only dots":             {"..", "text/plain", "file", "text/plain"},
		"a very long name":      {strings.Repeat("é", 400), "text/plain", strings.Repeat("é", 127), "text/plain"},
		"a type that is none":   {"a.bin1", "nonsense", "a.bin1", "application/octet-stream"},
		"a type with a payload": {"a.txt", "text/html; charset=\"x\r\n y\"", "a.txt", ""},
		"no type":               {"a.pdf", "", "a.pdf", "application/pdf"},
		"a type without an end": {"a.bin1", "image/" + strings.Repeat("a", 255), "a.bin1", "application/octet-stream"},
		"a type in capitals":    {"a.png", "IMAGE/PNG", "a.png", "image/png"},
		"a voice note":          {"note.oga", "application/octet-stream", "note.oga", "audio/ogg"},
		"a page by its name":    {"page.html", "", "page.html", "application/octet-stream"},
		"a drawing by its name": {"logo.svg", "application/octet-stream", "logo.svg", "application/octet-stream"},
		"a declared page":       {"page.html", "text/html; charset=utf-8", "page.html", "text/html"},
	} {
		t.Run(name, func(t *testing.T) {
			var body bytes.Buffer
			writer := multipart.NewWriter(&body)
			boundary := writer.Boundary()
			// Raw control characters never get past the header; encoded ones do.
			fileName := `filename="` + strings.ReplaceAll(test.file, `\`, `\\`) + `"`
			if strings.HasPrefix(test.file, "%") {
				fileName = "filename*=UTF-8''" + test.file
			}
			fmt.Fprintf(&body, "--%s\r\nContent-Disposition: form-data; name=\"f\"; %s\r\n", boundary, fileName)
			if test.media != "" {
				fmt.Fprintf(&body, "Content-Type: %s\r\n", strings.ReplaceAll(test.media, "\r\n", ""))
			}
			fmt.Fprintf(&body, "\r\nx\r\n--%s--\r\n", boundary)
			request := httptest.NewRequest(http.MethodPost, site.base+"/names", &body)
			request.Header.Set("Content-Type", writer.FormDataContentType())
			if answer := site.call(request); answer.Code != http.StatusOK {
				t.Fatalf("answer = %d %s", answer.Code, answer.Body)
			}
			item, _ := site.triggerItem(t, site.lastExecution(t))
			got := item.Binary["f"]
			if got.FileName != test.wantName || (test.wantType != "" && got.MediaType != test.wantType) || strings.ContainsAny(got.MediaType, "\r\n;\"") {
				t.Errorf("the file is %q of type %q, want %q of type %q", got.FileName, got.MediaType, test.wantName, test.wantType)
			}
		})
	}
}

// A Respond to Webhook node still answers the caller, here with the file it was
// sent, and an endpoint that runs its requests in this process queues the ones
// with files and only those.
func TestAnUploadIsQueuedAndAnswered(t *testing.T) {
	for _, mode := range []string{workflow.EndpointExecutionAutomatic, workflow.EndpointExecutionFast, workflow.EndpointExecutionDurable} {
		t.Run(mode, func(t *testing.T) {
			site := newUploadSite(t, webhook.Limits{}, 1<<20)
			fastHarness(t, site.harness, engine.FastOptions{}, engine.InlineOptions{Concurrency: 2})
			site.takes(t, "/echo", map[string]any{"options": map[string]any{"execution": mode}}, workflow.Node{
				ID: "respond", Name: "Respond", Type: nodes.RespondNodeType, TypeVersion: workflow.V(1),
				Parameters: map[string]any{"respondWith": "binary", "responseDataSource": "set", "inputFieldName": "invoice", "responseCode": float64(201)},
			})
			site.takes(t, "/words", map[string]any{"options": map[string]any{"execution": mode}})
			answer := site.call(formRequest(site.base+"/echo", invoice))
			if answer.Code != http.StatusCreated || answer.Body.String() != uploadedText || !strings.Contains(answer.Header().Get("Content-Disposition"), "invoice.txt") {
				t.Errorf("answer = %d %q %v", answer.Code, answer.Body, answer.Header())
			}
			if site.queuedCount() != 1 {
				t.Errorf("%d runs were queued, want the one with a file", site.queuedCount())
			}
			answer = site.call(formRequest(site.base+"/words", formPart{field: "title", contents: "no file"}))
			if answer.Code != http.StatusOK || answer.Body.String() != `{"title":"no file"}` {
				t.Errorf("answer without a file = %d %s", answer.Code, answer.Body)
			}
			want := 1
			if mode == workflow.EndpointExecutionDurable {
				want = 2
			}
			if site.queuedCount() != want {
				t.Errorf("%d runs were queued, want %d", site.queuedCount(), want)
			}
		})
	}
}

// watchedFiles counts what is written, so a test can tell "deleted again" from
// "never stored".
type watchedFiles struct {
	*binary.FileStore
	writes atomic.Int64
	fails  error
}

func (store *watchedFiles) Hold(scope binary.Scope) error {
	store.writes.Add(1)
	return store.FileStore.Hold(scope)
}

func (store *watchedFiles) Put(scope binary.Scope, name, mediaType string, body io.Reader) (workflow.BinaryRef, error) {
	store.writes.Add(1)
	if store.fails != nil {
		return workflow.BinaryRef{}, store.fails
	}
	return store.FileStore.Put(scope, name, mediaType, body)
}

// Nothing is written for a caller the endpoint turns away without looking at
// the request's body.
func TestNothingIsStoredForACallerWhoIsTurnedAway(t *testing.T) {
	watched := &watchedFiles{}
	site := newUploadSite(t, webhook.Limits{}, 1<<20, func(handler *webhook.Handler) { handler.WithBinaries(watched) })
	watched.FileStore = site.files
	site.boundary.WithEndpointKeys(repository.NewEndpointKeyStore(site.db.DB), nil)
	credential := site.hmacCredential(t, site.tenant, "s3cret")
	document := endpointDocument("Signed", map[string]any{"method": "POST", "version": "v1", "path": "/signed", "authentication": "hmacAuth"}, respondNode(`{}`, 200))
	document.Nodes[0].Credentials = map[string]string{"hmacAuth": credential}
	site.activate(t, document)
	site.takes(t, "/keyed", map[string]any{"authentication": "apiKey"})
	site.takes(t, "/listed", map[string]any{"options": map[string]any{"ipWhitelist": "203.0.113.9"}})
	site.takes(t, "/limited", map[string]any{"options": map[string]any{"rateLimit": float64(1)}})
	if answer := site.call(formRequest(site.base+"/limited", formPart{field: "a", contents: "1"})); answer.Code != http.StatusOK {
		t.Fatalf("the first request within the limit = %d %s", answer.Code, answer.Body)
	}
	runs := site.queuedCount()

	for name, test := range map[string]struct {
		path   string
		change func(*http.Request)
		status int
	}{
		"no key":            {path: "/keyed", status: http.StatusUnauthorized},
		"no signature":      {path: "/signed", status: http.StatusUnauthorized},
		"not on the list":   {path: "/listed", status: http.StatusForbidden},
		"past the limit":    {path: "/limited", status: http.StatusTooManyRequests},
		"no such endpoint":  {path: "/nowhere", status: http.StatusNotFound},
		"a wrong signature": {path: "/signed", status: http.StatusUnauthorized, change: func(r *http.Request) { sign(r, "guess") }},
		"too large by its own word": {path: "/keyless", status: http.StatusRequestEntityTooLarge, change: func(r *http.Request) {
			r.ContentLength = webhook.DefaultMaxUploadBytes + 1
		}},
	} {
		if test.path == "/keyless" {
			site.takes(t, test.path, nil)
		}
		request := formRequest(site.base+test.path, invoice)
		if test.change != nil {
			test.change(request)
		}
		if answer := site.call(request); answer.Code != test.status {
			t.Errorf("%s: answer = %d %s, want %d", name, answer.Code, answer.Body, test.status)
		}
	}
	if watched.writes.Load() != 0 {
		t.Errorf("storage was written to %d times", watched.writes.Load())
	}
	site.nothingLeft(t, "refused", runs)
}

// sign signs a request as the harness's credential wants it, over its whole
// body.
func sign(r *http.Request, secret string) {
	body, _ := io.ReadAll(r.Body)
	r.Body = io.NopCloser(bytes.NewReader(body))
	stamp := strconv.FormatInt(time.Now().Unix(), 10)
	r.Header.Set("X-Signature-Timestamp", stamp)
	r.Header.Set("X-Signature", signBody(secret, stamp, string(body)))
}

// What can only be judged once the body was read has its files deleted again.
func TestARefusedUploadLeavesNothing(t *testing.T) {
	site := newUploadSite(t, webhook.Limits{MaxBodyBytes: 2 << 10, MaxUploadBytes: 64 << 10}, 8<<10)
	schema := `{"type":"object","required":["title","photo"],"additionalProperties":false,"properties":{
		"title":{"type":"string"},"pages":{"type":"integer"},
		"photo":{"type":"string","format":"binary","maxLength":100},
		"extra":{"type":"array","items":{"type":"string","format":"binary"},"maxItems":2}}}`
	site.takes(t, "/open", nil)
	site.takes(t, "/checked", map[string]any{"options": map[string]any{"bodySchema": schema}})
	title := formPart{field: "title", contents: "t"}
	photo := formPart{"photo", "p.png", "image/png", "png"}
	many := func(count int, part formPart) []formPart { return slices.Repeat([]formPart{part}, count) }

	for name, test := range map[string]struct {
		path   string
		parts  []formPart
		status int
		says   string
	}{
		"the form lacks a field":       {"/checked", []formPart{photo}, 400, "body.title"},
		"the form lacks the file":      {"/checked", []formPart{title}, 400, "body.photo"},
		"the file is text":             {"/checked", []formPart{title, {field: "photo", contents: "png"}}, 400, "must be a file"},
		"a text field is a file":       {"/checked", []formPart{{"title", "t.txt", "text/plain", "t"}, photo}, 400, "must be a string, not a file"},
		"a file nobody asked for":      {"/checked", []formPart{title, photo, invoice}, 400, "body.invoice"},
		"the file is over its size":    {"/checked", []formPart{title, {"photo", "p.png", "image/png", strings.Repeat("x", 101)}}, 400, "at most 100 bytes"},
		"too many of a field":          {"/checked", []formPart{title, photo, {"extra", "1", "", "1"}, {"extra", "2", "", "2"}, {"extra", "3", "", "3"}}, 400, "body.extra"},
		"a file storage does not take": {"/open", []formPart{photo, {"big", "b", "", strings.Repeat("x", 8<<10+1)}}, 413, "larger than this server keeps"},
		"the files together":           {"/open", many(9, formPart{"f", "f", "", strings.Repeat("x", 8<<10)}), 413, "65536 byte limit"},
		"too much text":                {"/open", []formPart{photo, {field: "t", contents: strings.Repeat("x", 2<<10)}}, 413, "2048 byte limit"},
		"too much text in names":       {"/open", []formPart{photo, {strings.Repeat("n", 2<<10), "f", "", "x"}}, 413, "2048 byte limit"},
		"too much text in types":       {"/open", []formPart{photo, {"f", "f", "image/" + strings.Repeat("a", 2<<10), "x"}}, 413, "2048 byte limit"},
		"too much text in file names":  {"/open", []formPart{photo, {"f", strings.Repeat("n", 2<<10), "", "x"}}, 413, "2048 byte limit"},
		"too many files":               {"/open", many(webhook.MaxUploadFiles+1, photo), 400, "at most 50 files"},
	} {
		for _, declared := range []bool{true, false} {
			request := formRequest(site.base+test.path, test.parts...)
			if !declared {
				// Sent in chunks, a request does not say how long it is.
				request.ContentLength = -1
			}
			answer := site.call(request)
			if answer.Code != test.status || !strings.Contains(answer.Body.String(), test.says) {
				t.Errorf("%s: answer = %d %s, want %d saying %q", name, answer.Code, answer.Body, test.status, test.says)
			}
			site.nothingLeft(t, name, 0)
		}
	}

	whole := formRequest(site.base+"/open", photo, invoice)
	body, _ := io.ReadAll(whole.Body)
	cut := httptest.NewRequest(http.MethodPost, site.base+"/open", bytes.NewReader(body[:len(body)-40]))
	cut.Header = whole.Header
	if answer := site.call(cut); answer.Code != http.StatusBadRequest {
		t.Errorf("a body cut short = %d %s", answer.Code, answer.Body)
	}
	site.nothingLeft(t, "cut short", 0)
	fields := httptest.NewRequest(http.MethodPost, site.base+"/open", strings.NewReader(
		strings.Repeat("--B\r\nContent-Disposition: form-data; name=\"t\"\r\n\r\n\r\n", 1001)+"--B--\r\n"))
	fields.Header.Set("Content-Type", "multipart/form-data; boundary=B")
	if answer := site.call(fields); answer.Code != http.StatusBadRequest || !strings.Contains(answer.Body.String(), "more than 1000 parts") {
		t.Errorf("1001 parts = %d %s", answer.Code, answer.Body)
	}
	unbounded := formRequest(site.base+"/open", photo)
	unbounded.Header.Set("Content-Type", "multipart/form-data")
	if answer := site.call(unbounded); answer.Code != http.StatusBadRequest {
		t.Errorf("a form with no boundary = %d %s", answer.Code, answer.Body)
	}
	site.nothingLeft(t, "no boundary", 0)

	// And what does match gets through, its one extra file as a list.
	answer := site.call(formRequest(site.base+"/checked", title, photo, formPart{field: "pages", contents: "3"}, formPart{"extra", "e", "", "e"}))
	if answer.Code != http.StatusOK || !strings.Contains(answer.Body.String(), `"extra":[{`) || !strings.Contains(answer.Body.String(), `"pages":3`) {
		t.Errorf("a request that matches = %d %s", answer.Code, answer.Body)
	}
	if _, contents := site.triggerItem(t, site.lastExecution(t)); !maps.Equal(contents, map[string]string{"photo": "png", "extra": "e"}) {
		t.Errorf("its files = %v", contents)
	}
}

func TestAnUploadNeedsStorage(t *testing.T) {
	site := newUploadSite(t, webhook.Limits{}, 1<<20, func(handler *webhook.Handler) { handler.WithBinaries(nil) })
	site.takes(t, "/files", nil)
	if answer := site.call(formRequest(site.base+"/files", invoice)); answer.Code != http.StatusUnsupportedMediaType {
		t.Errorf("answer = %d %s, want 415", answer.Code, answer.Body)
	}
	site.nothingLeft(t, "no storage", 0)
	if answer := site.call(formRequest(site.base+"/files", formPart{field: "a", contents: "1"})); answer.Code != http.StatusOK {
		t.Errorf("a form without files = %d %s", answer.Code, answer.Body)
	}

	broken := &watchedFiles{fails: errors.New("no space left on device")}
	var logged bytes.Buffer
	full := newUploadSite(t, webhook.Limits{}, 1<<20, func(handler *webhook.Handler) {
		handler.WithBinaries(broken).WithLogger(slog.New(slog.NewTextHandler(&logged, nil)))
	})
	broken.FileStore = full.files
	full.takes(t, "/files", nil)
	answer := full.call(formRequest(full.base+"/files", invoice))
	if answer.Code != http.StatusInternalServerError || strings.Contains(answer.Body.String(), "space") || !strings.Contains(logged.String(), "no space left") {
		t.Errorf("a full disk = %d %s, logged %q", answer.Code, answer.Body, logged.String())
	}
	full.nothingLeft(t, "full disk", 0)
}

// A full queue refuses an upload before a byte of it is read.
func TestAFullQueueDoesNotReadAnUpload(t *testing.T) {
	watched := &watchedFiles{}
	root := t.TempDir()
	files, err := binary.NewFileStore(root, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	watched.FileStore = files
	chat := newChatSite(t, func(deps *engine.ServiceDeps) { deps.Binaries, deps.MaxQueuedPerTenant = files, 1 }, webhook.Limits{},
		func(handler *webhook.Handler) { handler.WithBinaries(watched) })
	site := fileSite{chatSite: chat, files: files, root: root}.endpoints(t)
	site.takes(t, "/files", map[string]any{"responseMode": "immediate"})
	send := func() *httptest.ResponseRecorder {
		recorder := httptest.NewRecorder()
		site.router.ServeHTTP(recorder, formRequest(site.base+"/files", invoice))
		return recorder
	}
	if answer := send(); answer.Code != http.StatusOK {
		t.Fatalf("the first = %d %s", answer.Code, answer.Body)
	}
	writes := watched.writes.Load()
	if answer := send(); answer.Code != http.StatusTooManyRequests {
		t.Errorf("the second = %d %s, want 429", answer.Code, answer.Body)
	}
	if watched.writes.Load() != writes || len(site.storedFiles(t)) != 1 {
		t.Errorf("the refused upload was stored: %v", site.storedFiles(t))
	}
}

// Two field names that are not UTF-8 read the same in the item, and a field
// called [] has no name left: neither may cost the workflow a file or its run.
func TestFieldNamesThatNameNothing(t *testing.T) {
	site := newUploadSite(t, webhook.Limits{}, 1<<20)
	site.takes(t, "/files", nil)
	if answer := site.call(formRequest(site.base+"/files", formPart{"[]", "a", "", "1"})); answer.Code != http.StatusOK {
		t.Errorf("a file in a field called [] = %d %s", answer.Code, answer.Body)
	}
	if _, contents := site.triggerItem(t, site.lastExecution(t)); !maps.Equal(contents, map[string]string{"file": "1"}) {
		t.Errorf("a file in a field called [] arrived as %q", contents)
	}

	part := "--B\r\nContent-Disposition: form-data; name=\"%s\"; filename=\"f\"\r\n\r\n%s\r\n"
	request := httptest.NewRequest(http.MethodPost, site.base+"/files", strings.NewReader(fmt.Sprintf(part+part+"--B--\r\n", "\xff", "one", "\xfe", "two")))
	request.Header.Set("Content-Type", "multipart/form-data; boundary=B")
	if answer := site.call(request); answer.Code != http.StatusOK {
		t.Errorf("fields that are not UTF-8 = %d %s", answer.Code, answer.Body)
	}
	item, contents := site.triggerItem(t, site.lastExecution(t))
	if !maps.Equal(contents, map[string]string{"\uFFFD0": "one", "\uFFFD1": "two"}) {
		t.Errorf("files in fields that are not UTF-8 arrived as %q", contents)
	}
	body, _ := item.JSON["body"].(map[string]any)
	if described, _ := body["\uFFFD"].([]any); len(described) != 2 {
		t.Errorf("body describes %v, want both files", body)
	}
}

// An endpoint whose body is declared as a file takes any body as one, as its
// OpenAPI document says.
func TestABodyDeclaredAsAFileIsOneWhateverItsType(t *testing.T) {
	site := newUploadSite(t, webhook.Limits{MaxBodyBytes: 1 << 10}, 1<<20)
	site.takes(t, "/import", map[string]any{"options": map[string]any{"bodySchema": `{"type":"string","format":"binary","maxLength":4000}`}})
	send := func(contentType, body string) *httptest.ResponseRecorder {
		request := httptest.NewRequest(http.MethodPost, site.base+"/import", strings.NewReader(body))
		request.Header.Set("Content-Type", contentType)
		return site.call(request)
	}
	for contentType, want := range map[string]struct{ body, name, media string }{
		"text/csv; charset=utf-8":           {strings.Repeat("a,b\n", 500), "file.csv", "text/csv"},
		"text/plain":                        {"words", "file.txt", "text/plain"},
		"application/json":                  {`{"not": "valid`, "file.json", "application/json"},
		"application/x-www-form-urlencoded": {"a=1", "file", "application/x-www-form-urlencoded"},
		"multipart/form-data; boundary=B":   {"--B\r\n\r\nx\r\n--B--", "file", "multipart/form-data"},
		"image/png":                         {"\x89PNG", "file.png", "image/png"},
		"":                                  {"[1]", "file", "application/octet-stream"},
	} {
		if answer := send(contentType, want.body); answer.Code != http.StatusOK {
			t.Errorf("%q = %d %s", contentType, answer.Code, answer.Body)
			continue
		}
		item, contents := site.triggerItem(t, site.lastExecution(t))
		if got := item.Binary["data"]; contents["data"] != want.body || got.FileName != want.name || got.MediaType != want.media {
			t.Errorf("%q is %+v holding %q, want %+v", contentType, got, contents["data"], want)
		}
	}
	runs, files := site.queuedCount(), len(site.storedFiles(t))
	for _, body := range []string{"", strings.Repeat("x", 4001)} {
		if answer := send("text/csv", body); answer.Code != http.StatusBadRequest {
			t.Errorf("%d bytes = %d %s, want 400", len(body), answer.Code, answer.Body)
		}
	}
	if site.queuedCount() != runs || len(site.storedFiles(t)) != files {
		t.Errorf("a refused body started a run or left a file: %v", site.storedFiles(t))
	}
}

// slowForm is a form whose last part does not come until it is let go.
func slowForm(first formPart) (body *io.PipeReader, contentType string, end func(error)) {
	reader, writer := io.Pipe()
	form := multipart.NewWriter(writer)
	go func() {
		part, _ := form.CreateFormFile(first.field, first.file)
		_, _ = io.WriteString(part, first.contents)
		// The next part's header is what ends this one.
		_, _ = form.CreateFormFile("later", "later.txt")
	}()
	return reader, form.FormDataContentType(), func(err error) { _ = writer.CloseWithError(err) }
}

// overTheWire serves the site's endpoints on a socket, behind the stop a server
// makes.
func (site endpointSite) overTheWire(t *testing.T) (address string, stop func()) {
	t.Helper()
	stopping, cancel := context.WithCancelCause(context.Background())
	server := httptest.NewServer(shutdown.Release(stopping, site.router))
	t.Cleanup(server.Close)
	return server.URL + site.base, func() { cancel(shutdown.Cause(time.Now(), 5*time.Second)) }
}

// Where connections receive only a little (see inbound), one with a file gets more and ends
// with its answer. One with other data stays as it is.
func TestTheConnectionOfAnUploadEndsWithIt(t *testing.T) {
	site := newUploadSite(t, webhook.Limits{}, 1<<20)
	site.takes(t, "/files", map[string]any{"responseMode": "immediate"})
	server := httptest.NewUnstartedServer(site.router)
	inbound.Bound(server.Config, 64<<10)
	server.Start()
	t.Cleanup(server.Close)
	for contentType, ends := range map[string]bool{"application/octet-stream": true, "application/json": false} {
		response, err := http.Post(server.URL+site.base+"/files", contentType, strings.NewReader(`{"a": 1}`))
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.Copy(io.Discard, response.Body)
		_ = response.Body.Close()
		if response.StatusCode != http.StatusOK || response.Close != ends {
			t.Errorf("%s: %s, and the connection ends = %t, want %t", contentType, response.Status, response.Close, ends)
		}
	}
}

// The files are on the disk before the request has ended, so no large one is
// held in memory, and they are gone again when the rest never comes.
func TestAnUploadIsStoredAsItArrives(t *testing.T) {
	site := newUploadSite(t, webhook.Limits{}, 1<<20)
	site.takes(t, "/files", nil)
	address, stop := site.overTheWire(t)
	send := func(ctx context.Context) (<-chan answer, func(error)) {
		body, contentType, end := slowForm(formPart{field: "first", file: "first.txt", contents: strings.Repeat(uploadedText, 200)})
		request, _ := http.NewRequestWithContext(ctx, http.MethodPost, address+"/files", body)
		request.Header.Set("Content-Type", contentType)
		answers := make(chan answer, 1)
		go func() {
			response, err := http.DefaultClient.Do(request)
			if err != nil {
				answers <- answer{err: err}
				return
			}
			defer response.Body.Close()
			text, _ := io.ReadAll(response.Body)
			answers <- answer{response: response, body: string(text)}
		}()
		eventually(t, "the first file is stored", func() bool { return len(site.storedFiles(t)) >= 2 })
		return answers, end
	}

	ctx, leave := context.WithCancel(context.Background())
	_, end := send(ctx)
	leave()
	eventually(t, "the files of a caller that left are deleted", func() bool { return len(site.storedFiles(t)) == 0 })
	end(io.ErrClosedPipe)

	answers, end := send(context.Background())
	defer end(io.ErrClosedPipe)
	stop()
	select {
	case got := <-answers:
		if got.err != nil || got.response.StatusCode != http.StatusServiceUnavailable || got.response.Header.Get("Retry-After") == "" {
			t.Errorf("an upload the stop cut short = %+v, want 503 with Retry-After", got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("a stopping server waited for the rest of an upload")
	}
	eventually(t, "the files of a stopped upload are deleted", func() bool { return len(site.storedFiles(t)) == 0 })
	site.nothingLeft(t, "neither ran", 0)
}

// signedEndpoint activates POST /signed, which answers with the size of f.
func (site endpointSite) signedEndpoint(t *testing.T) {
	t.Helper()
	document := endpointDocument("Signed", map[string]any{"method": "POST", "version": "v1", "path": "/signed", "authentication": "hmacAuth"},
		respondNode(`{{ JSON.stringify($json.body.f.fileSize) }}`, 200))
	document.Nodes[0].Credentials = map[string]string{"hmacAuth": site.hmacCredential(t, site.tenant, "s3cret")}
	site.activate(t, document)
}

// openUpload begins a form of length bytes on a connection of its own and sends
// nothing after its first file's sent bytes.
func (site endpointSite) openUpload(t *testing.T, address string, header string, sent, length int) net.Conn {
	t.Helper()
	target, err := url.Parse(address)
	if err != nil {
		t.Fatal(err)
	}
	connection, err := net.Dial("tcp", target.Host)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = connection.Close() })
	fmt.Fprintf(connection, "POST %s HTTP/1.1\r\nHost: x\r\nContent-Type: multipart/form-data; boundary=B\r\nContent-Length: %d\r\n%s\r\n"+
		"--B\r\nContent-Disposition: form-data; name=\"f\"; filename=\"f\"\r\n\r\n%s", target.Path, length, header, strings.Repeat("x", sent))
	return connection
}

// answered is what an upload that was given up on is told. The connection must
// be closed after it, because the rest of the body may still come.
func answered(t *testing.T, connection net.Conn) *http.Response {
	t.Helper()
	_ = connection.SetReadDeadline(time.Now().Add(5 * time.Second))
	reader := bufio.NewReader(connection)
	response, err := http.ReadResponse(reader, nil)
	if err != nil {
		t.Fatalf("no answer: %v", err)
	}
	_, _ = io.Copy(io.Discard, response.Body)
	if _, err := reader.ReadByte(); !errors.Is(err, io.EOF) {
		t.Errorf("the connection was left open: %v", err)
	}
	return response
}

// An upload that stops arriving is given up on, at whatever point it stops, and
// one that is only slow is not.
func TestAnUploadHasToKeepArriving(t *testing.T) {
	const grace = 300 * time.Millisecond
	site := newUploadSite(t, webhook.Limits{MaxBodyBytes: 1 << 10, MaxUploadBytes: 1 << 20}, 1<<20,
		func(handler *webhook.Handler) { handler.WithUploadTimesForTest(grace, 0) })
	site.takes(t, "/files", nil)
	site.signedEndpoint(t)
	address, stop := site.overTheWire(t)
	guess := fmt.Sprintf("X-Signature: %064d\r\nX-Signature-Timestamp: %d\r\n", 0, time.Now().Unix())
	for name, test := range map[string]struct {
		path, header string
		sent, length int
	}{
		"in a file":                           {"/files", "", 8 << 10, 20 << 10},
		"in a large file":                     {"/files", "", 8 << 10, 900 << 10},
		"in the first bytes of a signed body": {"/signed", guess, 100, 20 << 10},
		"in a signed body held in memory":     {"/signed", guess, 8 << 10, 20 << 10},
	} {
		t.Run(name, func(t *testing.T) {
			started := time.Now()
			connection := site.openUpload(t, address+test.path, test.header, test.sent, test.length)
			if response := answered(t, connection); response.StatusCode != http.StatusRequestTimeout {
				t.Errorf("an idle upload = %d, want 408", response.StatusCode)
			}
			if waited := time.Since(started); waited < grace {
				t.Errorf("it was given up on after %s, before its time", waited)
			}
		})
	}
	eventually(t, "the files of idle uploads are deleted", func() bool { return len(site.storedFiles(t)) == 0 })
	site.nothingLeft(t, "idle", 0)

	// Four times the grace, in small pieces, over the slowest rate.
	reader, writer := io.Pipe()
	form := multipart.NewWriter(writer)
	go func() {
		part, _ := form.CreateFormFile("f", "f")
		for range 12 {
			_, _ = io.WriteString(part, strings.Repeat("x", 4<<10))
			time.Sleep(grace / 3)
		}
		_ = form.Close()
		_ = writer.Close()
	}()
	answers := make(chan int, 1)
	go func() {
		response, err := http.Post(address+"/files", form.FormDataContentType(), reader)
		if err != nil {
			t.Error(err)
			answers <- 0
			return
		}
		_ = response.Body.Close()
		answers <- response.StatusCode
	}()
	eventually(t, "the slow upload is queued", func() bool { return site.queuedCount() == 1 })
	site.drain(t)
	if status := <-answers; status != http.StatusOK {
		t.Errorf("a slow upload = %d", status)
	}

	// A signed one the stop cut short is told to come again too.
	connection := site.openUpload(t, address+"/signed", guess, 8<<10, 20<<10)
	time.Sleep(grace / 3)
	stop()
	if response := answered(t, connection); response.StatusCode != http.StatusServiceUnavailable || response.Header.Get("Retry-After") == "" {
		t.Errorf("a signed upload the stop cut short = %d %v, want 503 with Retry-After", response.StatusCode, response.Header)
	}
}

// One address cannot take a workspace's places, and what it holds does not stop
// anybody else's upload, signed or not.
func TestIdleUploadsDoNotKeepOthersOut(t *testing.T) {
	site := newUploadSite(t, webhook.Limits{MaxBodyBytes: 1 << 10, MaxUploadBytes: 64 << 10}, 1<<20,
		func(handler *webhook.Handler) { handler.WithUploadTimesForTest(20*time.Second, 100*time.Millisecond) })
	site.takes(t, "/files", nil)
	site.signedEndpoint(t)
	address, _ := site.overTheWire(t)
	guess := fmt.Sprintf("X-Signature: %064d\r\nX-Signature-Timestamp: %d\r\n", 0, time.Now().Unix())
	for range webhook.MaxCallerSignedUploadsForTest {
		site.openUpload(t, address+"/signed", guess, 8<<10, 20<<10)
	}
	for range webhook.MaxCallerUploadsForTest - webhook.MaxCallerSignedUploadsForTest {
		site.openUpload(t, address+"/files", "", 8<<10, 60<<10)
	}
	eventually(t, "the idle uploads have their places", func() bool {
		return len(site.storedFiles(t)) >= 2*(webhook.MaxCallerUploadsForTest-webhook.MaxCallerSignedUploadsForTest)
	})
	time.Sleep(100 * time.Millisecond)
	send := func(path, caller string) *httptest.ResponseRecorder {
		request := formRequest(site.base+path, formPart{"f", "f.bin", "", strings.Repeat("x", 20<<10)})
		request.RemoteAddr = caller + ":4000"
		sign(request, "s3cret")
		return site.call(request)
	}
	for _, path := range []string{"/files", "/signed"} {
		if answer := send(path, "198.51.100.7"); answer.Code != http.StatusOK {
			t.Errorf("%s from another address = %d %s", path, answer.Code, answer.Body)
		}
		if answer := send(path, "127.0.0.1"); answer.Code != http.StatusServiceUnavailable || answer.Header().Get("Retry-After") == "" {
			t.Errorf("%s past the address's share = %d %v, want 503 with Retry-After", path, answer.Code, answer.Header())
		}
	}
	if answer := site.call(httptest.NewRequest(http.MethodPost, site.base+"/files", strings.NewReader(`{}`))); answer.Code != http.StatusOK {
		t.Errorf("a request without files = %d %s", answer.Code, answer.Body)
	}
}

// A caller that hangs up while it waits is noticed, also when it sent the end
// of its chunked body after the end of the form.
func TestACallerThatHangsUpAfterItsUploadIsNoticed(t *testing.T) {
	site := newUploadSite(t, webhook.Limits{ResponseTimeout: 20 * time.Second}, 1<<20)
	site.takes(t, "/files", nil)
	done := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		site.router.ServeHTTP(w, r)
		close(done)
	}))
	defer server.Close()
	connection, err := net.Dial("tcp", server.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer connection.Close()
	form := "--B\r\nContent-Disposition: form-data; name=\"f\"; filename=\"f\"\r\n\r\none\r\n--B--\r\n"
	fmt.Fprintf(connection, "POST %s/files HTTP/1.1\r\nHost: x\r\nContent-Type: multipart/form-data; boundary=B\r\nTransfer-Encoding: chunked\r\n\r\n%x\r\n%s\r\n",
		site.base, len(form), form)
	time.Sleep(50 * time.Millisecond)
	fmt.Fprint(connection, "0\r\n\r\n")
	eventually(t, "the run is queued", func() bool { return site.queuedCount() == 1 })
	time.Sleep(50 * time.Millisecond)
	_ = connection.Close()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Error("the request went on waiting for a caller that had hung up")
	}
}

// After its upload has arrived a caller waits like any other: the time the
// upload had must not end the wait, and hanging up must still be noticed.
func TestACallerWaitsForItsUploadsRun(t *testing.T) {
	site := newUploadSite(t, webhook.Limits{}, 1<<20)
	acts := site.reading(t)
	acts.do = func(_ context.Context, input workflow.NodeInput) (workflow.NodeOutput, error) {
		time.Sleep(300 * time.Millisecond)
		return workflow.NodeOutput{input["main"]}, nil
	}
	site.takes(t, "/files", nil, readingNode("slow"), respondNode(`{"ok":true}`, 200))
	address, _ := site.overTheWire(t)
	go func() {
		for t.Context().Err() == nil {
			if worked, _ := site.runtime.RunOnce(context.Background()); !worked {
				time.Sleep(5 * time.Millisecond)
			}
		}
	}()
	// Twice over one connection: what the first left on it must not end the
	// second.
	for range 2 {
		request := formRequest("/", invoice)
		response, err := http.Post(address+"/files", request.Header.Get("Content-Type"), request.Body)
		if err != nil {
			t.Fatal(err)
		}
		text, _ := io.ReadAll(response.Body)
		_ = response.Body.Close()
		if response.StatusCode != http.StatusOK || string(text) != `{"ok":true}` {
			t.Errorf("answer = %d %s", response.StatusCode, text)
		}
	}
}

// Two requests at the same moment have files of their own.
func TestUploadsAtTheSameMomentDoNotMix(t *testing.T) {
	eachEndpointSite(t, func(t *testing.T, site endpointSite) {
		site.takes(t, "/files", map[string]any{"responseMode": "immediate"})
		const callers = 8
		var all sync.WaitGroup
		for caller := range callers {
			all.Go(func() {
				recorder := httptest.NewRecorder()
				contents := fmt.Sprintf("file of caller %d", caller)
				site.router.ServeHTTP(recorder, formRequest(site.base+"/files",
					formPart{field: "caller", contents: strconv.Itoa(caller)}, formPart{"f", "f.txt", "text/plain", contents}))
				if recorder.Code != http.StatusOK {
					t.Errorf("caller %d = %d %s", caller, recorder.Code, recorder.Body)
				}
			})
		}
		all.Wait()
		site.drain(t)
		if site.queuedCount() != callers {
			t.Fatalf("%d runs, want %d", site.queuedCount(), callers)
		}
		for _, id := range site.runner.queued {
			item, contents := site.triggerItem(t, id)
			body, _ := item.JSON["body"].(map[string]any)
			if want := fmt.Sprintf("file of caller %v", body["caller"]); contents["f"] != want {
				t.Errorf("the run of caller %v has %q", body["caller"], contents["f"])
			}
		}
		if stored := site.storedFiles(t); len(stored) != callers {
			t.Errorf("binary storage holds %v", stored)
		}
	})
}

// A server that dies between storing the files and storing the run leaves them
// to the sweep, which takes them only when there is no run.
func TestTheSweepSettlesAnUploadTheServerDiedOver(t *testing.T) {
	eachEndpointSite(t, func(t *testing.T, site endpointSite) {
		ctx := context.Background()
		site.takes(t, "/files", map[string]any{"responseMode": "immediate"})
		exists := func(ctx context.Context, tenantID, executionID string) (bool, error) {
			_, _, err := site.executions.ExecutionState(ctx, repository.TenantScope{ID: tenantID}, executionID)
			if errors.Is(err, repository.ErrNotFound) {
				return false, nil
			}
			return err == nil, err
		}
		sweep := func() int {
			deleted, err := chatfiles.Sweep(ctx, site.files, exists, time.Now().Add(time.Second))
			if err != nil {
				t.Fatal(err)
			}
			return deleted
		}
		send := func() (status int) {
			recorder := httptest.NewRecorder()
			// A panic in the queue stops the request where a crash would.
			defer func() { _ = recover() }()
			site.router.ServeHTTP(recorder, formRequest(site.base+"/files", invoice))
			return recorder.Code
		}

		site.runner.panics = "the process died"
		send()
		if left := site.storedFiles(t); len(left) != 2 {
			t.Fatalf("binary storage holds %v, want the file and its mark", left)
		}
		if deleted, err := chatfiles.Sweep(ctx, site.files, exists, time.Now().Add(-chatfiles.HoldGrace)); err != nil || deleted != 0 {
			t.Errorf("a sweep within the grace period deleted %d, %v", deleted, err)
		}
		if deleted := sweep(); deleted != 1 {
			t.Errorf("the sweep deleted %d", deleted)
		}
		site.nothingLeft(t, "swept", 0)

		site.runner.failsAfter = errors.New("connection lost")
		if status := send(); status != http.StatusInternalServerError {
			t.Errorf("a lost connection = %d", status)
		}
		if deleted := sweep(); deleted != 0 || len(site.storedFiles(t)) != 1 {
			t.Errorf("the sweep deleted %d of a stored run's files and left %v", deleted, site.storedFiles(t))
		}
		site.drain(t)
		if _, contents := site.triggerItem(t, site.lastExecution(t)); contents["invoice"] != uploadedText {
			t.Errorf("that run's file = %q", contents)
		}

		// Refused for good, they go at once.
		site.runner.fails = repository.ErrNotFound
		if status := send(); status != http.StatusServiceUnavailable {
			t.Errorf("an endpoint that has changed = %d", status)
		}
		if left := site.storedFiles(t); len(left) != 1 {
			t.Errorf("the refused request left %v", left)
		}
	})
}

// Another worker takes the run of a dead one over with the same files, and a
// retry has copies.
func TestAnUploadSurvivesItsWorkerAndItsOriginal(t *testing.T) {
	eachEndpointSite(t, func(t *testing.T, site endpointSite) {
		site.takes(t, "/files", map[string]any{"responseMode": "immediate"})
		recorder := httptest.NewRecorder()
		site.router.ServeHTTP(recorder, formRequest(site.base+"/files", invoice, formPart{"again[]", "a", "", "1"}, formPart{"again[]", "b", "", "2"}))
		id := site.lastExecution(t)
		if claimed, _, found, err := site.executions.ClaimNext(context.Background(), "dead-worker", time.Now().Add(300*time.Millisecond)); err != nil || !found || claimed.ID != id {
			t.Fatalf("ClaimNext() = %s, %v, %v", claimed.ID, found, err)
		}
		time.Sleep(400 * time.Millisecond)
		site.drain(t)
		want := map[string]string{"invoice": uploadedText, "again0": "1", "again1": "2"}
		if _, contents := site.triggerItem(t, id); !maps.Equal(contents, want) {
			t.Errorf("the run taken over has %q", contents)
		}
		if stored := site.storedFiles(t); len(stored) != 3 {
			t.Errorf("binary storage holds %v, want no second copy", stored)
		}

		answer := site.api.Post("/executions/"+id+"/retry", map[string]any{})
		var created struct{ ID string }
		if answer.Code != http.StatusCreated || json.Unmarshal(answer.Body.Bytes(), &created) != nil {
			t.Fatalf("retry = %d %s", answer.Code, answer.Body)
		}
		site.deleteRun(t, id)
		site.drain(t)
		if _, contents := site.triggerItem(t, created.ID); !maps.Equal(contents, want) {
			t.Errorf("the retry has %q", contents)
		}
		site.databaseIsClean(t, "retried")
		if err := site.files.DeleteExecution(binary.Scope{TenantID: site.tenant.ID, ExecutionID: created.ID}); err != nil {
			t.Fatal(err)
		}
		if answer := site.api.Post("/executions/"+created.ID+"/retry", map[string]any{}); answer.Code != http.StatusConflict {
			t.Errorf("a retry with no file left = %d %s, want 409", answer.Code, answer.Body)
		}
	})
}

func TestAnUploadCancelledInTheQueueGoesWithItsRun(t *testing.T) {
	eachEndpointSite(t, func(t *testing.T, site endpointSite) {
		site.takes(t, "/files", map[string]any{"responseMode": "immediate"})
		site.router.ServeHTTP(httptest.NewRecorder(), formRequest(site.base+"/files", invoice))
		id := site.lastExecution(t)
		if record, err := site.runtime.Cancel(context.Background(), site.tenant, id); err != nil || record.Status != execution.StatusCancelled {
			t.Fatalf("Cancel() = %s, %v", record.Status, err)
		}
		site.databaseIsClean(t, "cancelled")
		site.deleteRun(t, id)
		site.nothingLeft(t, "cancelled and deleted", 1)
	})
}

// A signature is over the whole body, larger than any other body may be, and
// the same request sent again is not run again and leaves nothing.
func TestASignedUploadIsCheckedBeforeItIsStored(t *testing.T) {
	site := newUploadSite(t, webhook.Limits{MaxBodyBytes: 1 << 10, MaxUploadBytes: 32 << 10}, 1<<20)
	site.signedEndpoint(t)
	large := formPart{"f", "f.bin", "", strings.Repeat("x", 20<<10)}

	request := formRequest(site.base+"/signed", large)
	body, _ := io.ReadAll(request.Body)
	request.Body = io.NopCloser(bytes.NewReader(body))
	sign(request, "s3cret")
	if answer := site.call(request); answer.Code != http.StatusOK || answer.Body.String() != "20480" {
		t.Fatalf("answer = %d %s", answer.Code, answer.Body)
	}
	if len(site.storedFiles(t)) != 1 {
		t.Fatalf("binary storage holds %v", site.storedFiles(t))
	}
	again := httptest.NewRequest(http.MethodPost, site.base+"/signed", bytes.NewReader(body))
	again.Header = request.Header
	if answer := site.call(again); answer.Code != http.StatusOK || !strings.Contains(answer.Body.String(), `"duplicate":true`) {
		t.Errorf("the same request again = %d %s", answer.Code, answer.Body)
	}
	if site.queuedCount() != 1 || len(site.storedFiles(t)) != 1 {
		t.Errorf("the repeat queued a run (%d) or left a file: %v", site.queuedCount(), site.storedFiles(t))
	}
	for name, chunked := range map[string]bool{"declared": false, "in chunks": true} {
		over := formRequest(site.base+"/signed", formPart{"f", "f.bin", "", strings.Repeat("x", 33<<10)})
		sign(over, "s3cret")
		if chunked {
			over.ContentLength = -1
		}
		if answer := site.call(over); answer.Code != http.StatusRequestEntityTooLarge {
			t.Errorf("a signed upload over the limit, %s = %d %s", name, answer.Code, answer.Body)
		}
	}
	// Only an upload gets the larger limit.
	text := httptest.NewRequest(http.MethodPost, site.base+"/signed", strings.NewReader(`"`+strings.Repeat("x", 2<<10)+`"`))
	text.Header.Set("Content-Type", "application/json")
	sign(text, "s3cret")
	if answer := site.call(text); answer.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("a large signed JSON body = %d %s, want 413", answer.Code, answer.Body)
	}
}

// Webhook is released: one saved before it could take files goes on reading
// them from the body, and one that asks for them gets them as n8n's does.
func TestAWebhookTakesFilesOnlyWhenAskedTo(t *testing.T) {
	site := newUploadSite(t, webhook.Limits{}, 1<<20)
	send := func(t *testing.T, name string, options map[string]any, request func(address string) *http.Request) (workflow.Item, map[string]string) {
		t.Helper()
		parameters := map[string]any{"path": name, "httpMethod": "POST", "responseMode": "lastNode"}
		if options != nil {
			parameters["options"] = options
		}
		stored := site.activate(t, webhookDocument(name, parameters))
		if answer := site.serve(request(site.url(t, stored))); answer.Code != http.StatusOK {
			t.Fatalf("answer = %d %s", answer.Code, answer.Body)
		}
		return site.triggerItem(t, site.lastExecution(t))
	}
	form := func(address string) *http.Request {
		return formRequest(address, invoice, formPart{"two", "a", "text/plain", "1"}, formPart{"two", "b", "text/plain", "2"})
	}
	picture := func(address string) *http.Request {
		request := httptest.NewRequest(http.MethodPost, address, strings.NewReader("\xff\x00"))
		request.Header.Set("Content-Type", "image/png")
		return request
	}

	item, contents := send(t, "as-saved", nil, form)
	body, _ := item.JSON["body"].(map[string]any)
	held, _ := body["invoice"].(map[string]any)
	if held["data"] != base64.StdEncoding.EncodeToString([]byte(uploadedText)) || len(contents) != 0 {
		t.Errorf("a webhook without the option gives %v and files %v", body, contents)
	}
	item, contents = send(t, "as-saved-picture", nil, picture)
	if held, _ := item.JSON["body"].(map[string]any); held["data"] != "/wA=" || len(contents) != 0 {
		t.Errorf("a webhook without the option gives %v and files %v", item.JSON["body"], contents)
	}
	if left := site.storedFiles(t); len(left) != 0 {
		t.Errorf("a webhook without the option stored %v", left)
	}

	if _, contents = send(t, "files", map[string]any{"receiveFiles": true}, form); !maps.Equal(contents, map[string]string{"invoice": uploadedText, "two0": "1", "two1": "2"}) {
		t.Errorf("files by field = %v", contents)
	}
	prefixed := map[string]any{"receiveFiles": true, "binaryPropertyName": "doc"}
	if _, contents = send(t, "prefix", prefixed, form); !maps.Equal(contents, map[string]string{"doc0": uploadedText, "doc1": "1", "doc2": "2"}) {
		t.Errorf("files by prefix = %v", contents)
	}
	if _, contents = send(t, "prefix-picture", prefixed, picture); !maps.Equal(contents, map[string]string{"doc": "\xff\x00"}) {
		t.Errorf("a body by prefix = %v", contents)
	}
}

// What nobody but the boundary may write into a run's input is not read from
// one.
func TestOnlyTheBoundaryNamesARunsFiles(t *testing.T) {
	site := newUploadSite(t, webhook.Limits{}, 1<<20)
	stored := site.takes(t, "/files", map[string]any{"responseMode": "immediate"})
	input := json.RawMessage(`{"body":{},"$files":[{"property":"f","fileName":"f","id":"bin_of_another_run"}]}`)
	record, err := site.executions.QueueTriggered(context.Background(), site.tenant, stored.ID, stored.ActiveVersion.ID, execution.TriggerWebhook, "trigger", input)
	if err != nil {
		t.Fatal(err)
	}
	site.drain(t)
	record, err = site.runtime.Get(context.Background(), site.tenant, record.ID)
	if err != nil || record.Status != execution.StatusFailed || !strings.Contains(string(record.Error), "not in this worker's binary storage") {
		t.Errorf("a run naming a file it does not have = %s %s, %v", record.Status, record.Error, err)
	}
	site.call(httptest.NewRequest(http.MethodPost, site.base+"/files", strings.NewReader(string(input))))
	site.drain(t)
	item, _ := site.triggerItem(t, site.lastExecution(t))
	if body, _ := item.JSON["body"].(map[string]any); body["$files"] == nil || len(item.Binary) != 0 {
		t.Errorf("a caller's own field of that name = %v with files %v, want it left in the body", item.JSON["body"], item.Binary)
	}
}

// A client that lost the answer to its upload sends the files again, under the
// key it sent first.
func TestAnUploadSentAgainWithItsKeyRunsOnce(t *testing.T) {
	eachEndpointSite(t, func(t *testing.T, site endpointSite) {
		site.boundary.WithEndpointAnswers(repository.NewEndpointAnswerStore(site.db.DB), time.Hour)
		site.takes(t, "/claims", nil, respondNode(`{{ JSON.stringify({ claim: $execution.id }) }}`, 201))
		send := func(key string, parts ...formPart) *httptest.ResponseRecorder {
			// A client draws a new boundary for every try.
			request := formRequest(site.base+"/claims", parts...)
			request.Header.Set("Idempotency-Key", key)
			return site.call(request)
		}
		title := formPart{field: "title", contents: "Broken screen"}

		first := send("claim-1", title, invoice)
		if first.Code != http.StatusCreated {
			t.Fatalf("the first request = %d %s", first.Code, first.Body)
		}
		repeats(t, "the same files", first, send("claim-1", title, invoice))
		if stored := site.storedFiles(t); len(stored) != 1 || site.queuedCount() != 1 {
			t.Errorf("%d runs, and binary storage holds %v, want one of each", site.queuedCount(), stored)
		}
		if _, contents := site.triggerItem(t, site.runner.queued[0]); contents["invoice"] != uploadedText {
			t.Errorf("the run has %q", contents)
		}

		other := invoice
		other.contents += "!"
		refusedWith(t, "another file", send("claim-1", title, other), http.StatusConflict, "idempotency_key_reused")
		refusedWith(t, "another field", send("claim-1", formPart{field: "title", contents: "x"}, invoice), http.StatusConflict, "idempotency_key_reused")
		refusedWith(t, "no file", send("claim-1", title), http.StatusConflict, "idempotency_key_reused")
		if stored := site.storedFiles(t); len(stored) != 1 || site.queuedCount() != 1 {
			t.Errorf("after the refusals: %d runs, and binary storage holds %v", site.queuedCount(), stored)
		}

		// A form without a file, on an endpoint that takes them.
		plain := send("claim-2", title)
		repeats(t, "a form without a file", plain, send("claim-2", title))
	})
}

func TestEqualUploadsAtTheSameMomentRunOnce(t *testing.T) {
	eachEndpointSite(t, func(t *testing.T, site endpointSite) {
		site.boundary.WithEndpointAnswers(repository.NewEndpointAnswerStore(site.db.DB), time.Hour)
		site.takes(t, "/claims", map[string]any{"responseMode": "immediate"})
		var all sync.WaitGroup
		for range 8 {
			all.Go(func() {
				request := formRequest(site.base+"/claims", invoice)
				request.Header.Set("Idempotency-Key", "claim-1")
				recorder := httptest.NewRecorder()
				site.router.ServeHTTP(recorder, request)
				if recorder.Code != http.StatusOK && recorder.Code != http.StatusConflict {
					t.Errorf("a request = %d %s", recorder.Code, recorder.Body)
				}
			})
		}
		all.Wait()
		site.drain(t)
		if stored := site.storedFiles(t); len(stored) != 1 || site.queuedCount() != 1 {
			t.Errorf("%d runs, and binary storage holds %v, want one of each", site.queuedCount(), stored)
		}
	})
}

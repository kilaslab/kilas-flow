package chatwidget

import (
	"bytes"
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// committedDir is the directory sdk-chat/scripts/sync-assets.mjs writes.
const committedDir = "assets/v1"

func serve(t *testing.T, method, target string, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	request := httptest.NewRequest(method, target, nil)
	for name, value := range headers {
		request.Header.Set(name, value)
	}
	recorder := httptest.NewRecorder()
	Handler().ServeHTTP(recorder, request)
	return recorder
}

func committedFiles(t *testing.T) map[string][]byte {
	t.Helper()
	entries, err := os.ReadDir(committedDir)
	if err != nil {
		t.Fatalf("read %s: %v", committedDir, err)
	}
	found := make(map[string][]byte, len(entries))
	for _, entry := range entries {
		body, err := os.ReadFile(filepath.Join(committedDir, entry.Name()))
		if err != nil {
			t.Fatalf("read %s: %v", entry.Name(), err)
		}
		found[entry.Name()] = body
	}
	return found
}

// The go:embed pattern takes *.js only. Everything sync-assets writes must be
// a .js file the binary embeds, byte for byte, and nothing else may sit in the
// directory unembedded: a file there that the pattern skipped would pass `make
// chat-widget-check` and still be missing from every release.
func TestEmbeddedAssetsMatchCommittedFiles(t *testing.T) {
	committed := committedFiles(t)
	if len(committed) == 0 {
		t.Fatal("no committed widget files; run `make chat-widget-build`")
	}
	for name, body := range committed {
		served, ok := files[Prefix+"/v1/"+name]
		if !ok {
			t.Errorf("%s is committed but not embedded (only .js files are)", name)
			continue
		}
		if !bytes.Equal(served.body, body) {
			t.Errorf("%s: the embedded bytes differ from the committed file", name)
		}
	}
	if len(files) != len(committed) {
		t.Errorf("embedded %d files, committed %d", len(files), len(committed))
	}
}

// The hosted page loads hosted.js and the docs tell host pages to load
// element.js and index.js. Each must exist, and every relative import in every
// module must name a file that is served beside it, or the page gets a 404
// halfway through its module graph.
func TestEntriesAndTheirImportsAreServed(t *testing.T) {
	for _, entry := range []string{"hosted.js", "element.js", "index.js"} {
		if _, ok := files[Prefix+"/v1/"+entry]; !ok {
			t.Errorf("entry %s is not served", entry)
		}
	}
	specifier := regexp.MustCompile(`(?m)^(?:import|export)\b[^'"]*['"](\./[^'"]+)['"]`)
	for name, served := range files {
		for _, match := range specifier.FindAllSubmatch(served.body, -1) {
			target := Prefix + "/v1/" + strings.TrimPrefix(string(match[1]), "./")
			if _, ok := files[target]; !ok {
				t.Errorf("%s imports %s, which is not served", name, match[1])
			}
		}
	}
}

func TestServesEveryFileWithItsHeaders(t *testing.T) {
	for name, body := range committedFiles(t) {
		recorder := serve(t, http.MethodGet, Prefix+"/v1/"+name, nil)
		if recorder.Code != http.StatusOK {
			t.Fatalf("GET %s = %d", name, recorder.Code)
		}
		want := map[string]string{
			"Content-Type":                 "text/javascript; charset=utf-8",
			"X-Content-Type-Options":       "nosniff",
			"Access-Control-Allow-Origin":  "*",
			"Cross-Origin-Resource-Policy": "cross-origin",
			"Cache-Control":                "public, max-age=3600",
		}
		for header, value := range want {
			if got := recorder.Header().Get(header); got != value {
				t.Errorf("%s: %s = %q, want %q", name, header, got, value)
			}
		}
		if recorder.Header().Get("Content-Encoding") != "" {
			t.Errorf("%s: compressed for a client that did not ask", name)
		}
		if !bytes.Equal(recorder.Body.Bytes(), body) {
			t.Errorf("%s: the body is not the committed file", name)
		}
		if recorder.Header().Get("ETag") == "" {
			t.Errorf("%s: no ETag", name)
		}
	}
}

func TestAnswersNotFoundForAnythingElse(t *testing.T) {
	for _, target := range []string{
		Prefix,
		Prefix + "/",
		Prefix + "/v1",
		Prefix + "/v1/",
		Prefix + "/v1/missing.js",
		Prefix + "/v2/hosted.js",
		Prefix + "/v1/hosted.d.ts",
		Prefix + "/v1/hosted.js.map",
		Prefix + "/v1/hosted.js/",
		Prefix + "/v1/HOSTED.JS",
		Prefix + "/v1/./hosted.js",
		Prefix + "/v1/../v1/hosted.js",
		Prefix + "/v1/%2e%2e/v1/hosted.js",
		Prefix + "/v1/..%2fv1%2fhosted.js",
		Prefix + "/v1/../../go.mod",
		Prefix + "/assets/v1/hosted.js",
		"/hosted.js",
	} {
		recorder := serve(t, http.MethodGet, target, nil)
		if recorder.Code != http.StatusNotFound {
			t.Errorf("GET %s = %d, want 404", target, recorder.Code)
		}
		if strings.Contains(recorder.Header().Get("Content-Type"), "javascript") {
			t.Errorf("GET %s answered as JavaScript", target)
		}
		if recorder.Header().Get("X-Content-Type-Options") != "nosniff" {
			t.Errorf("GET %s: no nosniff on the 404", target)
		}
	}
}

func TestRefusesMethodsOtherThanGetAndHead(t *testing.T) {
	for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodDelete, http.MethodPatch, http.MethodOptions} {
		recorder := serve(t, method, Prefix+"/v1/hosted.js", nil)
		if recorder.Code != http.StatusMethodNotAllowed {
			t.Errorf("%s = %d, want 405", method, recorder.Code)
		}
		if allow := recorder.Header().Get("Allow"); allow != "GET, HEAD" {
			t.Errorf("%s: Allow = %q", method, allow)
		}
	}
	// A path that does not exist is a 404 whatever the method: there is
	// nothing there for a 405 to describe.
	if recorder := serve(t, http.MethodPost, Prefix+"/v1/missing.js", nil); recorder.Code != http.StatusNotFound {
		t.Errorf("POST to a missing file = %d, want 404", recorder.Code)
	}
}

func TestHeadSendsTheHeadersWithoutTheBody(t *testing.T) {
	get := serve(t, http.MethodGet, Prefix+"/v1/widget.js", nil)
	head := serve(t, http.MethodHead, Prefix+"/v1/widget.js", nil)
	if head.Code != http.StatusOK {
		t.Fatalf("HEAD = %d", head.Code)
	}
	if head.Body.Len() != 0 {
		t.Errorf("HEAD wrote %d body bytes", head.Body.Len())
	}
	if head.Header().Get("Content-Length") != get.Header().Get("Content-Length") || head.Header().Get("ETag") != get.Header().Get("ETag") {
		t.Errorf("HEAD headers %v differ from GET's %v", head.Header(), get.Header())
	}
}

func TestConditionalRequests(t *testing.T) {
	etag := serve(t, http.MethodGet, Prefix+"/v1/hosted.js", nil).Header().Get("ETag")
	for _, ifNoneMatch := range []string{etag, "W/" + etag, `"other", ` + etag, "*"} {
		recorder := serve(t, http.MethodGet, Prefix+"/v1/hosted.js", map[string]string{"If-None-Match": ifNoneMatch})
		if recorder.Code != http.StatusNotModified {
			t.Errorf("If-None-Match %s = %d, want 304", ifNoneMatch, recorder.Code)
		}
		if recorder.Body.Len() != 0 {
			t.Errorf("If-None-Match %s: a 304 with a body", ifNoneMatch)
		}
	}
	if recorder := serve(t, http.MethodGet, Prefix+"/v1/hosted.js", map[string]string{"If-None-Match": `"stale"`}); recorder.Code != http.StatusOK {
		t.Errorf("a stale tag = %d, want 200", recorder.Code)
	}
	other := serve(t, http.MethodGet, Prefix+"/v1/widget.js", nil).Header().Get("ETag")
	if other == etag {
		t.Error("two different files share an ETag")
	}
}

func TestCompressesForClientsThatAccept(t *testing.T) {
	plain := serve(t, http.MethodGet, Prefix+"/v1/widget.js", nil)
	compressed := serve(t, http.MethodGet, Prefix+"/v1/widget.js", map[string]string{"Accept-Encoding": "br, gzip;q=0.8"})
	if compressed.Header().Get("Content-Encoding") != "gzip" {
		t.Fatalf("Content-Encoding = %q, want gzip", compressed.Header().Get("Content-Encoding"))
	}
	if compressed.Body.Len() >= plain.Body.Len() {
		t.Errorf("compressed %d bytes is not smaller than %d", compressed.Body.Len(), plain.Body.Len())
	}
	reader, err := gzip.NewReader(compressed.Body)
	if err != nil {
		t.Fatal(err)
	}
	decompressed, err := io.ReadAll(reader)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(decompressed, plain.Body.Bytes()) {
		t.Error("the compressed body does not decompress to the file")
	}
	for _, recorder := range []*httptest.ResponseRecorder{plain, compressed} {
		if !slices.Contains(recorder.Header().Values("Vary"), "Accept-Encoding") {
			t.Error("a negotiated response without Vary: Accept-Encoding")
		}
	}
	if compressed.Header().Get("ETag") == plain.Header().Get("ETag") {
		t.Error("the compressed and plain bodies share an ETag")
	}
	// The plain tag must not validate the compressed body.
	recorder := serve(t, http.MethodGet, Prefix+"/v1/widget.js", map[string]string{"Accept-Encoding": "gzip", "If-None-Match": plain.Header().Get("ETag")})
	if recorder.Code != http.StatusOK {
		t.Errorf("the plain ETag validated the compressed body: %d", recorder.Code)
	}
}

func TestAcceptsGzip(t *testing.T) {
	for header, want := range map[string]bool{
		"":                    false,
		"gzip":                true,
		"GZIP":                true,
		"deflate, gzip;q=1":   true,
		"gzip;q=0":            false,
		"gzip; q=0.0":         false,
		"*":                   true,
		"*;q=0":               false,
		"*;q=0, gzip":         true,
		"gzip;q=0, *":         false,
		"br, deflate":         false,
		"identity;q=1, *;q=0": false,
	} {
		if got := acceptsGzip(header); got != want {
			t.Errorf("acceptsGzip(%q) = %v, want %v", header, got, want)
		}
	}
}

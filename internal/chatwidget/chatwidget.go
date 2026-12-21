// Package chatwidget serves the browser chat widget, @kilaslab/flow-chat,
// that a Chat Trigger's hosted page and other sites load from this instance.
//
// The widget is TypeScript in sdk-chat/. Its compiled ES modules are committed
// under assets/v1 (sdk-chat/scripts/sync-assets.mjs writes them, `make
// chat-widget-check` fails when they are stale) and embedded here, so building
// the binary needs no Node and the instance always serves the widget its own
// hosted page was written against.
package chatwidget

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"io/fs"
	"net/http"
	"path"
	"strconv"
	"strings"
)

// Prefix is where the widget's files are served, as /chat-widget/v1/<file>.
// The version is part of every path so that a host page importing
// /chat-widget/v1/element.js keeps working if a later widget with a different
// API is served beside it as v2.
const Prefix = "/chat-widget"

// assetVersion is the one version served today, and the directory it is
// embedded from.
const assetVersion = "v1"

//go:embed assets/v1/*.js
var assets embed.FS

const (
	// jsContentType is set rather than looked up: the system MIME database
	// answers application/javascript on some hosts, and a module script is
	// refused by a browser for any type it does not consider JavaScript.
	jsContentType = "text/javascript; charset=utf-8"

	// cacheControl is an hour, not a year: the file names carry no content
	// hash, so an upgrade must reach host pages within a reasonable time.
	cacheControl = "public, max-age=3600"

	// gzipMinBytes is the size below which compressing costs more than it
	// saves. The modules keep their comments (they are tsc's plain output), so
	// most of them are well above it and shrink to about a quarter.
	gzipMinBytes = 1024
)

// file is one servable module with everything derived from its bytes
// computed once: the embedded tree cannot change while the process runs.
type file struct {
	body     []byte
	etag     string
	gzipped  []byte
	gzipETag string
}

// files maps each served path (/chat-widget/v1/<name>) to its module. A
// request is answered only by an exact match in this map, so no path —
// "..", an encoded separator, a directory, a .d.ts — can reach anything else.
var files = mustLoad(assets, "assets/"+assetVersion)

func mustLoad(fsys fs.FS, dir string) map[string]*file {
	loaded, err := load(fsys, dir)
	if err != nil {
		// Only reachable if the embedded tree is malformed, a build-time
		// property of this package that its tests hold.
		panic("chatwidget: cannot read the embedded widget: " + err.Error())
	}
	return loaded
}

func load(fsys fs.FS, dir string) (map[string]*file, error) {
	entries, err := fs.ReadDir(fsys, dir)
	if err != nil {
		return nil, err
	}
	loaded := make(map[string]*file, len(entries))
	for _, entry := range entries {
		if entry.IsDir() || path.Ext(entry.Name()) != ".js" {
			continue
		}
		body, err := fs.ReadFile(fsys, path.Join(dir, entry.Name()))
		if err != nil {
			return nil, err
		}
		served := &file{body: body, etag: etagFor(body)}
		if compressed := compress(body); compressed != nil {
			served.gzipped = compressed
			// The tag names the representation, not the file: a cache that
			// validated the compressed body must not be told the plain one
			// matches.
			served.gzipETag = strings.TrimSuffix(served.etag, `"`) + `-gzip"`
		}
		loaded[Prefix+"/"+assetVersion+"/"+entry.Name()] = served
	}
	return loaded, nil
}

// Handler serves the widget's modules under Prefix and answers 404 for every
// other path, including the prefix itself: there is no listing to browse.
//
// The modules are fetched cross-origin by the sites that embed the chat, as
// module scripts, which a browser loads in CORS mode. They are public and
// carry no credential, so any origin may read them, and
// Cross-Origin-Resource-Policy says the same to a host page that isolates
// itself with COEP.
func Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		header := w.Header()
		header.Set("X-Content-Type-Options", "nosniff")

		served, ok := files[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			header.Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}

		header.Set("Content-Type", jsContentType)
		header.Set("Cache-Control", cacheControl)
		header.Set("Access-Control-Allow-Origin", "*")
		header.Set("Cross-Origin-Resource-Policy", "cross-origin")

		body, etag := served.body, served.etag
		if served.gzipped != nil {
			header.Add("Vary", "Accept-Encoding")
			if acceptsGzip(r.Header.Get("Accept-Encoding")) {
				body, etag = served.gzipped, served.gzipETag
				header.Set("Content-Encoding", "gzip")
			}
		}
		header.Set("ETag", etag)

		if matchesETag(r.Header.Get("If-None-Match"), etag) {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		header.Set("Content-Length", strconv.Itoa(len(body)))
		w.WriteHeader(http.StatusOK)
		if r.Method == http.MethodHead {
			return
		}
		// A write error means the client went away; there is no one to tell.
		_, _ = w.Write(body)
	})
}

// compress returns the gzipped body, or nil when compressing is not worth it.
func compress(body []byte) []byte {
	if len(body) < gzipMinBytes {
		return nil
	}
	var buf bytes.Buffer
	writer, err := gzip.NewWriterLevel(&buf, gzip.BestCompression)
	if err != nil {
		return nil
	}
	if _, err := writer.Write(body); err != nil {
		return nil
	}
	if err := writer.Close(); err != nil {
		return nil
	}
	if buf.Len() >= len(body) {
		return nil
	}
	return buf.Bytes()
}

// etagFor is a strong validator derived from the bytes, so it changes exactly
// when a release changes the file.
func etagFor(body []byte) string {
	sum := sha256.Sum256(body)
	return `"` + hex.EncodeToString(sum[:12]) + `"`
}

// matchesETag reports whether If-None-Match names this tag. A weak validator
// from the client matches a strong one, the comparison RFC 9110 prescribes
// for If-None-Match.
func matchesETag(header, etag string) bool {
	if header == "" {
		return false
	}
	for _, candidate := range strings.Split(header, ",") {
		candidate = strings.TrimPrefix(strings.TrimSpace(candidate), "W/")
		if candidate == "*" || candidate == etag {
			return true
		}
	}
	return false
}

// acceptsGzip reads Accept-Encoding: gzip is accepted when it is listed with
// a non-zero quality, or, when it is not listed, when * is. A client that
// sent no header gets the plain body.
func acceptsGzip(header string) bool {
	gzipQuality, starQuality := -1.0, -1.0
	for _, part := range strings.Split(header, ",") {
		coding, parameters, _ := strings.Cut(part, ";")
		coding = strings.TrimSpace(coding)
		quality := 1.0
		for _, parameter := range strings.Split(parameters, ";") {
			name, value, ok := strings.Cut(parameter, "=")
			if !ok || !strings.EqualFold(strings.TrimSpace(name), "q") {
				continue
			}
			if parsed, err := strconv.ParseFloat(strings.TrimSpace(value), 64); err == nil {
				quality = parsed
			}
		}
		switch {
		case strings.EqualFold(coding, "gzip"):
			gzipQuality = quality
		case coding == "*":
			starQuality = quality
		}
	}
	if gzipQuality >= 0 {
		return gzipQuality > 0
	}
	return starQuality > 0
}

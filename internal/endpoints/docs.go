package endpoints

import (
	"bytes"
	"encoding/json"
	"hash/fnv"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/kilaslab/kilas-flow/internal/docspage"
	"github.com/kilaslab/kilas-flow/internal/endpointdocs"
	"github.com/kilaslab/kilas-flow/internal/repository"
)

const (
	docsPath    = "docs"
	openAPIPath = "openapi.json"

	// publishedFor is how long a built document is served before it is built
	// again: an endpoint activated or changed appears within it. It is what
	// keeps an anonymous caller from making the instance list and describe a
	// workspace's endpoints on every request.
	publishedFor = 30 * time.Second
	// publishedLimit bounds how many workspaces' documents are held at once;
	// past it the cache starts over rather than growing.
	publishedLimit = 1024
)

// published holds each workspace's built document for publishedFor.
type published struct {
	mu      sync.Mutex
	now     func() time.Time
	entries map[string]publishedDocument
}

type publishedDocument struct {
	body  []byte
	etag  string
	built time.Time
}

func newPublished() *published {
	return &published{now: time.Now, entries: map[string]publishedDocument{}}
}

// document returns the tenant's document, building it with build when there
// is none younger than publishedFor. A build that fails is not kept.
func (cache *published) document(key string, build func() ([]byte, error)) (publishedDocument, error) {
	cache.mu.Lock()
	entry, ok := cache.entries[key]
	now := cache.now()
	cache.mu.Unlock()
	if ok && now.Sub(entry.built) < publishedFor {
		return entry, nil
	}
	body, err := build()
	if err != nil {
		return publishedDocument{}, err
	}
	sum := fnv.New64a()
	_, _ = sum.Write(body)
	entry = publishedDocument{body: body, etag: `"` + strconv.FormatUint(sum.Sum64(), 36) + `"`, built: now}
	cache.mu.Lock()
	if len(cache.entries) >= publishedLimit {
		cache.entries = map[string]publishedDocument{}
	}
	cache.entries[key] = entry
	cache.mu.Unlock()
	return entry, nil
}

// serveDocs answers a tenant's published reference, and reports whether it
// did. It answers only GET and HEAD on the two reserved paths, only when no
// endpoint matched, and only for a tenant that turned public docs on;
// otherwise the request falls through to the same 404 as any unknown path,
// so a tenant that keeps its docs private is indistinguishable from one with
// no endpoints there.
func (router *Router) serveDocs(w http.ResponseWriter, r *http.Request, tenantID, handle, method, path string) bool {
	if router.docs == nil || (path != docsPath && path != openAPIPath) {
		return false
	}
	if method != http.MethodGet && method != http.MethodHead {
		return false
	}
	if !router.docs.Enabled(r.Context(), tenantID) {
		return false
	}
	// The store matches handles without regard to case; the document names
	// the canonical, lower-case one rather than echoing the request's, or the
	// API host for the workspace it serves.
	base := router.address.Base(r.Context(), tenantID, handle)
	if path == docsPath {
		// The page reads the document from where it was itself served.
		document := Prefix + "/" + strings.ToLower(handle) + "/" + openAPIPath
		if _, onHost, _ := router.address.Tenant(r); onHost {
			document = "/" + openAPIPath
		}
		docspage.SandboxedHandler("API reference", document).ServeHTTP(w, r)
		return true
	}
	entry, err := router.published.document(tenantID+"\x00"+base, func() ([]byte, error) {
		bindings, err := router.store.Endpoints(r.Context(), repository.TenantScope{ID: tenantID})
		if err != nil {
			return nil, err
		}
		own := bindings[:0:0]
		for _, binding := range bindings {
			if binding.TenantID == tenantID {
				own = append(own, binding)
			}
		}
		var body bytes.Buffer
		encoder := json.NewEncoder(&body)
		encoder.SetIndent("", "  ")
		err = encoder.Encode(endpointdocs.Build(endpointdocs.Options{Title: "API", Server: base}, own))
		return body.Bytes(), err
	})
	if err != nil {
		router.fault(err, "list endpoints for the published reference")
		problem(w, http.StatusServiceUnavailable, "The API reference is not available right now.")
		return true
	}
	header := w.Header()
	header.Set("Content-Type", "application/json")
	header.Set("X-Content-Type-Options", "nosniff")
	header.Set("Cache-Control", "public, max-age="+strconv.Itoa(int(publishedFor/time.Second)))
	header.Set("ETag", entry.etag)
	header.Set("Access-Control-Allow-Origin", "*")
	if match := r.Header.Get("If-None-Match"); match != "" && etagMatches(match, entry.etag) {
		w.WriteHeader(http.StatusNotModified)
		return true
	}
	header.Set("Content-Length", strconv.Itoa(len(entry.body)))
	w.WriteHeader(http.StatusOK)
	if method != http.MethodHead {
		_, _ = w.Write(entry.body)
	}
	return true
}

func etagMatches(header, etag string) bool {
	for _, candidate := range strings.Split(header, ",") {
		candidate = strings.TrimPrefix(strings.TrimSpace(candidate), "W/")
		if candidate == "*" || candidate == etag {
			return true
		}
	}
	return false
}

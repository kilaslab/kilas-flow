package docspage_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/docspage"
)

func render(t *testing.T, h http.Handler) (*httptest.ResponseRecorder, string) {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/docs", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	return rec, rec.Body.String()
}

func TestTheInstancesOwnReferenceIsNotSandboxed(t *testing.T) {
	rec, body := render(t, docspage.Handler("API", "/openapi.json", "/openapi.yaml"))
	if got := rec.Header().Get("Content-Security-Policy"); got != docspage.CSP {
		t.Fatalf("CSP = %q, want the plain policy", got)
	}
	if strings.Contains(body, "Object.defineProperty(window") {
		t.Fatal("the instance's own reference carries the storage stand-in it does not need")
	}
	if !strings.Contains(body, `href="/openapi.yaml"`) {
		t.Fatal("the YAML document is not offered on the fallback page")
	}
}

func TestATenantsReferenceIsSandboxedAndStillHasStorage(t *testing.T) {
	rec, body := render(t, docspage.SandboxedHandler("API reference", "/endpoints/h/openapi.json"))
	csp := rec.Header().Get("Content-Security-Policy")
	if !strings.HasSuffix(csp, "; "+docspage.SandboxPolicy) {
		t.Fatalf("CSP = %q, want it sandboxed", csp)
	}
	if strings.Contains(csp, "allow-same-origin") {
		t.Fatalf("CSP = %q lets tenant text run as the instance", csp)
	}
	shim := strings.Index(body, "Object.defineProperty(window")
	bundle := strings.Index(body, `src="`+docspage.BundlePath+`"`)
	if shim < 0 {
		t.Fatal("the sandboxed page has no storage stand-in, so Scalar throws on boot")
	}
	if bundle < 0 || shim > bundle {
		t.Fatal("the storage stand-in must run before the bundle")
	}
	if !strings.Contains(body, `data-url="/endpoints/h/openapi.json"`) {
		t.Fatal("the page does not point at the tenant's document")
	}
	if strings.Contains(body, ".yaml") {
		t.Fatal("a tenant reference offers a YAML document that does not exist")
	}
}

// A document only the signed-in owner may read is put in the page itself, so
// the sandboxed page needs no credential to fetch it, and tenant text in it
// cannot close the script element it sits in.
func TestAnInlineReferenceIsSandboxedAndCarriesItsDocument(t *testing.T) {
	document := map[string]any{"openapi": "3.1.0", "info": map[string]any{"title": "</script><script>alert(1)</script>"}}
	rec, body := render(t, docspage.SandboxedInlineHandler("API reference", document))
	if csp := rec.Header().Get("Content-Security-Policy"); !strings.HasSuffix(csp, "; "+docspage.SandboxPolicy) {
		t.Fatalf("CSP = %q, want it sandboxed", csp)
	}
	if strings.Contains(body, "data-url=") {
		t.Fatal("an inline reference points at a document to fetch")
	}
	if !strings.Contains(body, `type="application/json"`) || !strings.Contains(body, `"openapi":"3.1.0"`) {
		t.Fatal("the document is not in the page")
	}
	if strings.Contains(body, "<script>alert(1)") {
		t.Fatal("tenant text closed the script element")
	}
}

// The reference opened dark for everyone, on a white page until the bundle
// arrived. It takes the app's theme where it shares its origin and the device's
// where it cannot, and it has to decide before the bundle reads the
// configuration.
func TestTheReferenceOpensInTheReadersColours(t *testing.T) {
	for name, page := range map[string]struct {
		handler http.Handler
		follows string
	}{
		"own":       {docspage.Handler("API", "/openapi.json", ""), `stored("kilasflow.theme") || "dark"`},
		"sandboxed": {docspage.SandboxedHandler("API", "/openapi.json"), `stored("colorMode") || "system"`},
	} {
		t.Run(name, func(t *testing.T) {
			_, body := render(t, page.handler)
			mount := strings.Index(body, `id="api-reference"`)
			theme := strings.Index(body, page.follows)
			bundle := strings.Index(body, `src="`+docspage.BundlePath+`"`)
			if theme < 0 {
				t.Fatalf("the page does not follow %s", page.follows)
			}
			if mount > theme || theme > bundle {
				t.Fatalf("order of mount, theme and bundle = %d, %d, %d; the theme must be set between them", mount, theme, bundle)
			}
			if !strings.Contains(body, `html[data-theme="dark"]`) {
				t.Fatal("the page has no colour of its own until the bundle is there")
			}
		})
	}
}

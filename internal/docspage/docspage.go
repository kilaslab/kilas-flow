// Package docspage renders the self-hosted API reference page: the vendored
// Scalar bundle over one OpenAPI document, confined to same-origin resources.
// The engine API's /docs and a workspace's endpoint docs both use it.
package docspage

import (
	"encoding/json"
	"fmt"
	"html/template"
	"net/http"
)

// BundlePath is where the vendored Scalar bundle is served from. It is
// copied into the SPA's static assets by web/scripts/vendor-docs.mjs and
// embedded alongside the rest of the frontend.
const BundlePath = "/vendor/scalar.js"

// page renders the API reference.
//
// Huma's built-in renderer loads Scalar from unpkg. kilasflow serves its own page
// instead so /docs works with no network: the binary is meant to be
// self-contained, and it gets embedded into other companies' products where a
// third-party CDN in the request path is both an availability risk and a
// privacy one.
var page = template.Must(template.New("docs").Parse(`<!doctype html>
<html lang="en">
  <head>
    <meta charset="utf-8" />
    <meta name="viewport" content="width=device-width, initial-scale=1" />
    <meta name="referrer" content="no-referrer" />
    <title>{{.Title}}</title>
    <link rel="icon" href="/favicon.svg" />
    <style>
      body { margin: 0; }
      /* The reader's colours from the first paint: the bundle takes a moment
         to arrive, and its own page colour comes only with it. Once it runs it
         marks the body, and its toggle moves this along. */
      html { color-scheme: light; background: #fff; color: #1b1b1b; }
      html[data-theme="dark"]:not(:has(body.light-mode)),
      html:has(body.dark-mode) { color-scheme: dark; background: #0f0f0f; color: #e7e7e7; }
      /* The viewer's quiet text, and the green and red of its methods, come under 4.5:1 on
         its own surfaces. */
      html body.dark-mode { --scalar-color-3: #8c8c8c; --scalar-color-red: #ff5c5c; }
      html body.light-mode { --scalar-color-3: #6b6b6b; --scalar-color-green: #007f4f; --scalar-color-red: #c80000; }
      /* Shown only if the bundle fails to load, which means the SPA assets
         were not built into the binary. */
      #docs-fallback { display: none; }
      body.docs-failed #docs-fallback {
        display: block;
        max-width: 34rem;
        margin: 4rem auto;
        padding: 0 1.5rem;
        font: 15px/1.6 ui-sans-serif, system-ui, sans-serif;
      }
      #docs-fallback a { color: inherit; }
      code { background: rgb(128 128 128 / .2); padding: .15em .4em; border-radius: 4px; }
    </style>
  </head>
  <body>
    <div id="docs-fallback">
      <h1>API reference unavailable</h1>
      <p>
        The documentation bundle was not found at <code>{{.BundlePath}}</code>.
        It is copied from <code>node_modules</code> into the frontend build, so
        this usually means the binary was compiled without a frontend build.
      </p>
      <p>Run <code>make build-all</code>, or read the raw specification:</p>
      <ul>
        <li><a href="{{.SpecPath}}">{{.SpecPath}}</a></li>
        {{if .SpecPathYAML}}<li><a href="{{.SpecPathYAML}}">{{.SpecPathYAML}}</a></li>{{end}}
      </ul>
    </div>

    {{if .Sandboxed}}<script>{{.StorageShim}}</script>
    {{end}}{{if .Inline}}<script
      id="api-reference"
      type="application/json"
      data-configuration='{{.Configuration}}'>{{.Inline}}</script>{{else}}<script
      id="api-reference"
      data-url="{{.SpecPath}}"
      data-configuration='{{.Configuration}}'></script>{{end}}
    <script>{{.ThemeScript}}</script>
    <script src="{{.BundlePath}}" onerror="document.body.classList.add('docs-failed')"></script>
  </body>
</html>
`))

type data struct {
	Title    string
	SpecPath string
	// Inline is the document itself, in place of SpecPath, as JSON whose <, >
	// and & are escaped, so nothing in it can end the script element.
	Inline        template.JS
	SpecPathYAML  string
	BundlePath    string
	Configuration template.JS
	Sandboxed     bool
	StorageShim   template.JS
	ThemeScript   template.JS
}

// storageShim stands in for Web Storage on a sandboxed page. Without
// allow-same-origin the page has an opaque origin, and an opaque origin has
// no storage: reading window.localStorage throws a SecurityError, and Scalar
// reads it unguarded while it boots (for the colour mode, among others), so
// the reference would render nothing. The stand-in keeps values in memory for
// the life of the page, which is all a document nobody signs in to needs.
const storageShim = `(function () {
  function memory() {
    var items = new Map();
    return {
      get length() { return items.size; },
      key: function (i) { return Array.from(items.keys())[i] ?? null; },
      getItem: function (k) { k = String(k); return items.has(k) ? items.get(k) : null; },
      setItem: function (k, v) { items.set(String(k), String(v)); },
      removeItem: function (k) { items.delete(String(k)); },
      clear: function () { items.clear(); }
    };
  }
  ["localStorage", "sessionStorage"].forEach(function (name) {
    try { if (window[name]) return; } catch (e) {}
    Object.defineProperty(window, name, { value: memory(), configurable: true });
  });
})();`

// themeScript opens the reference in the reader's colours. The instance's own
// reference shares an origin with the app, so it reads the choice the app keeps
// (kilasflow.theme, dark when nobody chose, as web/src/app.html has it), unless
// the reader has used the reference's own toggle, which Scalar keeps in
// colorMode. A sandboxed reference has no storage to read and readers who never
// saw the app, so it follows the device.
const themeScript = `(function () {
  function stored(name) { try { return localStorage.getItem(name); } catch (e) { return null; } }
  var theme = stored("colorMode") || %s;
  if (theme !== "light" && theme !== "dark") {
    theme = matchMedia("(prefers-color-scheme: dark)").matches ? "dark" : "light";
  }
  document.documentElement.setAttribute("data-theme", theme);
  var reference = document.getElementById("api-reference");
  var configuration = JSON.parse(reference.getAttribute("data-configuration"));
  configuration.darkMode = theme === "dark";
  reference.setAttribute("data-configuration", JSON.stringify(configuration));
})();`

// configuration is Scalar's inline configuration.
//
// withDefaultFonts:false stops it requesting webfonts from fonts.scalar.com.
// The CSP would block them anyway, but suppressing the attempt keeps the
// browser console clean instead of logging fourteen violations per page load.
//
// agent and mcp are disabled for the same reason and a worse one: Agent
// Scalar ("Ask AI") uploads the document to Scalar's servers and fetches a
// registry from api.scalar.com, and "Generate MCP" links out to Scalar. None
// of it can work under docsCSP, and a self-hosted reference must not offer it.
// hideOpenInAiLinks drops the links that would hand the document's address to
// ChatGPT, Claude and others when the instance has a public one.
// showDeveloperTools:never removes the toolbar Scalar shows on localhost, whose
// Share and Deploy menus publish the document to Scalar's registry.
// hideClientButton removes "Open API Client", which links out to
// client.scalar.com with the document's address. The colours are themeScript's.
const configuration = `{"withDefaultFonts":false,"hideModels":false,"agent":{"disabled":true},"mcp":{"disabled":true},"hideOpenInAiLinks":true,"showDeveloperTools":"never","hideClientButton":true}`

// CSP confines the documentation page to same-origin resources.
//
// Vendoring the bundle is necessary but not sufficient: at runtime Scalar still
// fetches webfonts from fonts.scalar.com and queries api.scalar.com for its
// registry and search features. connect-src and font-src block both, so the
// page works offline and leaks nothing about which APIs are being browsed.
// Fonts fall back to the system stack.
//
// unsafe-inline is required for styles because Scalar injects them at runtime,
// and for scripts because the page carries an inline configuration element.
const CSP = "default-src 'self'; " +
	"script-src 'self' 'unsafe-inline' 'unsafe-eval'; " +
	"style-src 'self' 'unsafe-inline'; " +
	"img-src 'self' data: blob:; " +
	"font-src 'self' data:; " +
	"connect-src 'self'; " +
	"frame-ancestors 'self'; " +
	"base-uri 'self'"

// SandboxPolicy is added to the policy of a reference whose document a
// tenant wrote: summaries, descriptions and examples are tenant text that
// Scalar renders, Markdown included. Without allow-same-origin the page gets
// an opaque origin, so whatever runs on it runs as no one: not with the
// instance's cookies and not against its API, the same wall every
// tenant-written response under /endpoints and /webhook stands behind. Scripts
// still run, the document is fetched cross-origin (it is served with
// Access-Control-Allow-Origin: *) and links open outside the sandbox.
const SandboxPolicy = "sandbox allow-scripts allow-popups allow-popups-to-escape-sandbox"

// Handler renders the reference for the document at specPath. yamlPath is
// offered beside it on the fallback page when the bundle is missing; empty
// leaves it out.
func Handler(title, specPath, yamlPath string) http.Handler {
	return handler(title, specPath, yamlPath, false)
}

// SandboxedHandler renders the reference for a document tenants wrote, under
// SandboxPolicy.
func SandboxedHandler(title, specPath string) http.Handler {
	return handler(title, specPath, "", true)
}

// SandboxedInlineHandler renders the reference for a document tenants wrote
// that only a signed-in reader may see. The page is sandboxed like
// SandboxedHandler's, so it has no credential to fetch the document with; the
// document is written into the page instead.
func SandboxedInlineHandler(title string, document any) http.Handler {
	// json.Marshal escapes <, > and & to \u003c, \u003e and \u0026.
	encoded, err := json.Marshal(document)
	if err != nil {
		return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			http.Error(w, "failed to render docs", http.StatusInternalServerError)
		})
	}
	return render(title, "", "", template.JS(encoded), true)
}

func handler(title, specPath, yamlPath string, sandboxed bool) http.Handler {
	return render(title, specPath, yamlPath, "", sandboxed)
}

func render(title, specPath, yamlPath string, inline template.JS, sandboxed bool) http.Handler {
	policy := CSP
	if sandboxed {
		policy += "; " + SandboxPolicy
	}
	theme := `(stored("kilasflow.theme") || "dark")`
	if sandboxed {
		theme = `"system"`
	}
	values := data{
		Sandboxed:     sandboxed,
		StorageShim:   template.JS(storageShim),
		Title:         title,
		SpecPath:      specPath,
		Inline:        inline,
		SpecPathYAML:  yamlPath,
		BundlePath:    BundlePath,
		Configuration: template.JS(configuration),
		ThemeScript:   template.JS(fmt.Sprintf(themeScript, theme)),
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Content-Security-Policy", policy)
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		if err := page.Execute(w, values); err != nil {
			http.Error(w, "failed to render docs", http.StatusInternalServerError)
		}
	})
}

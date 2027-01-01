package webhook

import (
	"maps"
	"net/http"
	"slices"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/auth"
)

// Webhook responses are served on the instance's own origin — the same one as
// the dashboard, the API and every embed iframe — and their bodies are written
// by tenants: a Respond to Webhook node picks any body, headers and
// Content-Type, and a trigger's responseData acknowledgement is sent as
// text/html. Without a sandbox, a returned page's script ran as the instance,
// with its cookies and a same-origin view of its API (BUG-x2sxzt).
//
// The fix is a CSP sandbox without allow-same-origin: the browser gives the
// document an opaque origin, so to the instance it is no different from a page
// on any other site. The tenant's page itself keeps working — its script runs,
// its forms submit, its links open — just not as the instance.
const (
	// responsePolicy covers everything a workflow wrote. It restricts nothing
	// but the origin: a page an n8n author returns commonly loads a script or
	// a stylesheet from a CDN and posts a form, and all of that still works.
	// Popups escape the sandbox so a "continue to payment" link opens the real
	// destination rather than a sandboxed copy that cannot keep a session;
	// that grants nothing on this origin, because a popup on it is the real
	// application, which any other site can open too.
	responsePolicy = "sandbox allow-downloads allow-forms allow-modals allow-popups allow-popups-to-escape-sandbox allow-scripts"

	// pagePolicy covers the hosted form pages KilasFlow renders itself. They
	// carry no script and load nothing — one inline stylesheet, and a form
	// that posts back to its own address — so the sandbox grants only the
	// form submission and the fetch directives allow only the inline style.
	// Tenant-written labels are escaped before they reach that markup; this is
	// the second wall behind the escaping.
	pagePolicy = "default-src 'none'; style-src 'unsafe-inline'; base-uri 'none'; sandbox allow-forms"
)

// sandboxedWriter forces the sandbox onto whatever the handler writes.
//
// It applies at the moment the status line is written, after every header a
// workflow set has been copied, so no response path can forget it and a
// workflow-set Content-Security-Policy or X-Content-Type-Options cannot weaken
// it: the handler's own value replaces the tenant's rather than joining it.
//
// Every response gets it, JSON and problem documents included, not just the
// ones that look like HTML. The workflow chooses the Content-Type, so "is this
// HTML" is the tenant's answer and not the handler's — and SVG and XML render
// script as well as HTML does. A CSP on a response the browser does not render
// as a document is ignored, so fetch and API callers see no difference. The one
// cost is that a browser will not show a PDF inline under a sandbox, which is
// why a Respond to Webhook file response is sent as an attachment by default.
type sandboxedWriter struct {
	http.ResponseWriter
	written bool
	// trusted is a policy the boundary itself wrote for this one response,
	// which harden keeps in place of the sandbox. See trustPolicy.
	trusted string
}

func (w *sandboxedWriter) WriteHeader(status int) {
	// A workflow picks its status too, and one below 200 is no answer. 101 would
	// have a proxy take the rest of the connection for another protocol and pass
	// on, unseen, whatever the caller sends the server next.
	if status < http.StatusOK {
		status = http.StatusOK
	}
	if !w.written {
		harden(w.Header(), w.trusted)
		w.written = true
	}
	w.ResponseWriter.WriteHeader(status)
}

func (w *sandboxedWriter) Write(body []byte) (int, error) {
	if !w.written {
		harden(w.Header(), w.trusted)
		w.written = true
	}
	return w.ResponseWriter.Write(body)
}

// trustPolicy lets the one response being written keep a policy the boundary
// wrote itself, in place of the sandbox, and reports whether it found the
// sandboxed writer to tell.
//
// It exists for the hosted chat page, which keeps its origin: sandboxed, the
// page would post the visitor's messages from an opaque origin, with no
// session cookie for a chat that requires a sign-in, and could not keep the
// visitor's session id in storage between visits. Its policy carries a
// fresh nonce, so it cannot be a constant harden recognises the way it
// recognises pagePolicy, and recognising "any policy shaped like it" would let
// a Respond to Webhook node, which picks its own headers, write that shape and
// shed the sandbox. The exemption is therefore the exact value, handed over
// through the writer by Go code on this side of the boundary, which nothing a
// workflow writes can reach.
func trustPolicy(w http.ResponseWriter, policy string) bool {
	for w != nil {
		if sandboxed, ok := w.(*sandboxedWriter); ok {
			sandboxed.trusted = policy
			return true
		}
		unwrapper, ok := w.(interface{ Unwrap() http.ResponseWriter })
		if !ok {
			return false
		}
		w = unwrapper.Unwrap()
	}
	return false
}

// Unwrap lets http.ResponseController reach the underlying writer.
func (w *sandboxedWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// notForWorkflows are the headers that reach past the one answer they come with.
//
// A browser keeps the first four for the whole origin, the dashboard included:
// with NEL and Report-To it goes on to report the address of every later request
// to whoever the workflow named, approval and form links with their tokens among
// them. The last two belong to the connection, which the server and a proxy in
// front of it have to read alike.
var notForWorkflows = []string{"Nel", "Report-To", "Strict-Transport-Security", "Alt-Svc", "Transfer-Encoding", "Upgrade"}

// harden sets the response's security headers, replacing any a workflow set, and
// takes out what would touch KilasFlow's own cookies or reach past the answer.
//
// The hosted-page policy is kept when it is the only policy present, because
// writePage sets it for KilasFlow's own pages. A workflow that sets that exact
// value gains nothing by it: the page policy is the stricter of the two. A
// trusted policy (see trustPolicy) is kept on the same terms: alone, and
// exactly the value the boundary handed over.
func harden(header http.Header, trusted string) {
	policies := header.Values("Content-Security-Policy")
	kept := len(policies) == 1 && (policies[0] == pagePolicy || (trusted != "" && policies[0] == trusted))
	if !kept {
		header.Set("Content-Security-Policy", responsePolicy)
	}
	// The browser renders what the Content-Type says and nothing else: a body
	// sent with a vague or empty type is not second-guessed into a document
	// or a script.
	header.Set("X-Content-Type-Options", "nosniff")
	for _, name := range notForWorkflows {
		header.Del(name)
	}
	// net/http sends a name with this prefix after the body, past all of the above.
	maps.DeleteFunc(header, func(name string, _ []string) bool { return strings.HasPrefix(name, http.TrailerPrefix) })
	keepOwnCookies(header)
}

// keepOwnCookies leaves KilasFlow's own cookies out of what a workflow may set
// on this origin. Its other cookies go out as it wrote them. Nothing KilasFlow
// answers on this surface sets one of its own, so whatever is found came from a
// workflow.
func keepOwnCookies(header http.Header) {
	if cookies, present := header["Set-Cookie"]; present {
		// A copy, because the values may belong to a stored answer.
		if cookies = slices.DeleteFunc(slices.Clone(cookies), auth.OwnsCookie); len(cookies) > 0 {
			header["Set-Cookie"] = cookies
		} else {
			header.Del("Set-Cookie")
		}
	}
	// This one clears every cookie of the origin, whoever set it.
	if values := header.Values("Clear-Site-Data"); len(values) > 0 {
		kept := slices.DeleteFunc(strings.Split(strings.Join(values, ","), ","), func(directive string) bool {
			name := strings.ToLower(strings.Trim(directive, " \t\""))
			return name == "" || name == "*" || name == "cookies"
		})
		if len(kept) > 0 {
			header.Set("Clear-Site-Data", strings.TrimSpace(strings.Join(kept, ",")))
		} else {
			header.Del("Clear-Site-Data")
		}
	}
}

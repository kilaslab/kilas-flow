package mcpoauth

import (
	"context"
	"errors"
	"html/template"
	"net/http"
	"net/url"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/auth"
	"github.com/kilaslab/kilas-flow/internal/embed"
	"github.com/kilaslab/kilas-flow/internal/repository"
)

// requestVersion prefixes the name of a waiting request in the address of the
// consent page.
const requestVersion = "kfq1"

// authorize is where an app sends the person. It checks what the app asks for,
// keeps it, and sends the browser on to the page that asks them.
//
// An address that the app did not register is never sent anything. Nor is one
// that it did, before somebody has said yes: any stranger can register an app
// with any address, and would have a link on this server that leads there. What
// is wrong is said on a page instead, with the way back to the app as a link.
func (s *Server) authorize(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		showProblem(w, http.StatusMethodNotAllowed, "This page is opened by an app, in a browser.", "")
		return
	}
	visitor := s.visitor(r)
	if !allow(w, s.authorizes, visitor) {
		showProblem(w, http.StatusTooManyRequests, "Too many tries. Wait a minute, then connect again from the app.", "")
		return
	}
	if problem := s.closed(r.Context()); problem != nil {
		showProblem(w, problem.status, sentence(problem.description), "")
		return
	}
	if len(r.URL.RawQuery) > maxQuery {
		showProblem(w, http.StatusBadRequest, "The app's request is too long.", "")
		return
	}
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		showProblem(w, http.StatusBadRequest, "The app's request can't be read.", "")
		return
	}
	asks, twice := single(query)
	if twice != nil {
		showProblem(w, http.StatusBadRequest, sentence(twice.description), "")
		return
	}

	client, err := s.client(r.Context(), asks["client_id"])
	switch {
	case errors.Is(err, errUnknownClient):
		s.options.Logger.InfoContext(r.Context(), "an app that can't be placed was refused", "client_id", printable(asks["client_id"]), "reason", err)
		showProblem(w, http.StatusBadRequest, "This server doesn't know the app that sent you here. Remove the connection in the app, then add it again.", "")
		return
	case errors.Is(err, errUnreadable):
		s.options.Logger.InfoContext(r.Context(), "an app's document could not be read", "client_id", printable(asks["client_id"]), "reason", err)
		w.Header().Set("Retry-After", "5")
		showProblem(w, http.StatusServiceUnavailable, "This server can't read the page where the app says who it is right now. Reload this page in a moment.", "")
		return
	case err != nil:
		s.unavailable(r.Context(), err)
		showProblem(w, http.StatusServiceUnavailable, "The server could not look the app up. Try again in a moment.", "")
		return
	}
	redirect := asks["redirect_uri"]
	if !registered(client, redirect) {
		showProblem(w, http.StatusBadRequest, "The app asks to be answered at an address it never named, so nothing is sent there.", "")
		return
	}
	state := asks["state"]
	if len(state) > maxState {
		showProblem(w, http.StatusBadRequest, "The app's request is too long.", "")
		return
	}
	if code, description := s.checkRequest(asks, query["resource"]); code != "" {
		showProblem(w, http.StatusBadRequest, "The app's request is not one this server answers: "+description+".",
			s.answerAddress(redirect, state, url.Values{"error": {code}, "error_description": {description}}))
		return
	}

	id, hash, err := auth.MintOAuthSecret(requestVersion)
	if err == nil {
		err = s.options.Store.SaveRequest(r.Context(), repository.OAuthRequest{
			IDHash: hash, ClientID: client.ID, ClientName: client.Name, RedirectURI: redirect, State: state,
			Challenge: asks["code_challenge"], Resource: s.resource, Scopes: requestedScopes(asks["scope"]), AskedBy: visitor,
			ExpiresAt: s.options.Now().UTC().Add(requestLife),
		})
	}
	if err != nil {
		s.unavailable(r.Context(), err)
		showProblem(w, http.StatusServiceUnavailable, "The server could not take the request. Try again in a moment.", "")
		return
	}
	w.Header().Set("Referrer-Policy", "no-referrer")
	http.Redirect(w, r, s.issuer+ConsentPath+"?request="+id, http.StatusSeeOther)
}

// checkRequest says what is wrong with a request whose app and address are in
// order, as RFC 6749 names it.
func (s *Server) checkRequest(asks map[string]string, resources []string) (code, description string) {
	switch {
	case asks["response_type"] != "code":
		return "unsupported_response_type", "response_type has to be code"
	case asks["response_mode"] != "" && asks["response_mode"] != "query":
		return "invalid_request", "response_mode has to be query"
	case asks["code_challenge"] == "":
		return "invalid_request", "code_challenge is missing (PKCE)"
	case asks["code_challenge_method"] != "S256":
		return "invalid_request", "code_challenge_method has to be S256"
	case !isChallenge(asks["code_challenge"]):
		return "invalid_request", "code_challenge is not a SHA-256 in base64url"
	}
	for _, resource := range resources {
		if !s.isResource(resource) {
			return "invalid_target", "resource has to be " + s.resource
		}
	}
	return "", ""
}

// isChallenge says whether a text can be the base64url of 32 bytes.
func isChallenge(text string) bool {
	return len(text) == 43 && strings.Trim(text, "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_") == ""
}

// requestedScopes is what of an app's list there is here. One that names none of
// it (an app asking for "openid", say) is taken to ask for what the challenge of
// /mcp tells it to. Either way it is the person who decides.
func requestedScopes(text string) []embed.Scope {
	var scopes []embed.Scope
	for _, word := range strings.Fields(text) {
		for _, scope := range Offered {
			if string(scope) == word {
				scopes = append(scopes, scope)
			}
		}
	}
	if len(scopes) == 0 {
		return Offered
	}
	return offeredOf(scopes)
}

// answerAddress is where an app is told the outcome: its own address, its own
// query kept, with the state it sent and who is answering (RFC 9207).
func (s *Server) answerAddress(redirect, state string, answer url.Values) string {
	answer.Set("iss", s.issuer)
	if state != "" {
		answer.Set("state", state)
	}
	joint := "?"
	if strings.Contains(redirect, "?") {
		joint = "&"
	}
	return redirect + joint + answer.Encode()
}

// Waiting is a request as the person sees it.
type Waiting struct {
	repository.OAuthRequest
	Host           string
	OnThisComputer bool
}

// ErrNoRequest is a request that was answered, ran out or never was.
var ErrNoRequest = errors.New("the request is no longer waiting")

// Request reads what the consent page shows.
func (s *Server) Request(ctx context.Context, id string) (Waiting, error) {
	request, err := s.options.Store.GetRequest(ctx, auth.HashKeySecret(id))
	if errors.Is(err, repository.ErrNotFound) {
		return Waiting{}, ErrNoRequest
	}
	if err != nil {
		return Waiting{}, err
	}
	return Waiting{OAuthRequest: request, Host: HostOf(request.RedirectURI), OnThisComputer: OnThisComputer(request.RedirectURI)}, nil
}

// Deny answers a request with a no, and returns where the browser goes to tell
// the app.
func (s *Server) Deny(ctx context.Context, id string) (string, error) {
	waiting, err := s.Request(ctx, id)
	if err != nil {
		return "", err
	}
	if err := s.answer(ctx, waiting, nil); err != nil {
		return "", err
	}
	return s.answerAddress(waiting.RedirectURI, waiting.State, url.Values{
		"error": {"access_denied"}, "error_description": {"the person said no"},
	}), nil
}

// Allow answers a request with a yes of the signed-in person, for the scopes
// they chose, and returns where the browser goes with the code.
//
// What is stored of the person is the state of the account their session began
// with, not the one it has now. A session of somebody whose password changed a
// moment ago may still get this far, and is refused by the store, which compares
// the two (auth.ErrUnauthenticated). A workspace with as many apps as it can have
// is repository.ErrOAuthGrantsFull.
func (s *Server) Allow(ctx context.Context, person auth.Principal, id string, scopes []embed.Scope) (string, error) {
	if person.Kind != auth.KindSession || person.UserID == "" || person.TenantID == "" || person.UserVersion == "" {
		return "", auth.ErrUnauthenticated
	}
	waiting, err := s.Request(ctx, id)
	if err != nil {
		return "", err
	}
	code, hash, err := auth.MintOAuthSecret(auth.OAuthCodeVersion)
	if err != nil {
		return "", err
	}
	if err := s.answer(ctx, waiting, &repository.OAuthGrant{
		TenantID: person.TenantID, UserID: person.UserID, UserVersion: person.UserVersion,
		ClientID: waiting.ClientID, ClientName: waiting.ClientName, RedirectURI: waiting.RedirectURI,
		Resource: waiting.Resource, Scopes: offeredOf(scopes), CodeHash: hash, Challenge: waiting.Challenge,
		CodeExpiresAt: s.options.Now().UTC().Add(codeLife),
	}); err != nil {
		return "", err
	}
	s.options.Logger.InfoContext(ctx, "an app was let in", "tenant", person.TenantID, "by", person.Label,
		"app", waiting.ClientName, "answered_at", waiting.Host, "scopes", scopeText(offeredOf(scopes)))
	return s.answerAddress(waiting.RedirectURI, waiting.State, url.Values{"code": {code}}), nil
}

func (s *Server) answer(ctx context.Context, waiting Waiting, grant *repository.OAuthGrant) error {
	err := s.options.Store.AnswerRequest(ctx, waiting.IDHash, grant)
	if errors.Is(err, repository.ErrNotFound) {
		return ErrNoRequest
	}
	return err
}

// problemPage has no script and loads nothing. Its address holds what an app
// sent, so it is told to nobody.
var problemPage = template.Must(template.New("problem").Parse(`<!DOCTYPE html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<meta name="robots" content="noindex"><title>Could not connect · KilasFlow</title>
<style>:root{color-scheme:light dark}body{margin:0;min-height:100vh;display:grid;place-items:center;font:16px/1.5 system-ui,sans-serif}
main{max-width:26rem;padding:2rem 1.25rem}h1{font-size:1.25rem;margin:0 0 .5rem}p{margin:0 0 1rem;overflow-wrap:anywhere}</style></head>
<body><main><h1>Could not connect</h1><p>{{.Text}}</p>{{if .Back}}<p><a href="{{.Back}}" rel="noreferrer">Go back to {{.Host}}</a></p>{{end}}</main></body></html>
`))

func showProblem(w http.ResponseWriter, status int, text, back string) {
	header := w.Header()
	header.Set("Content-Type", "text/html; charset=utf-8")
	header.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'")
	header.Set("X-Frame-Options", "DENY")
	header.Set("Referrer-Policy", "no-referrer")
	w.WriteHeader(status)
	_ = problemPage.Execute(w, map[string]any{"Text": text, "Back": back, "Host": HostOf(back)})
}

func sentence(text string) string {
	if text == "" {
		return text
	}
	return strings.ToUpper(text[:1]) + text[1:] + "."
}

// printable shortens what a stranger sent for the log.
func printable(text string) string {
	if len(text) > 200 {
		text = strings.ToValidUTF8(text[:200], "")
	}
	return text
}

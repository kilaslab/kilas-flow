package mcpoauth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"
	"unicode"

	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
)

const (
	// documentAge is how long an app's own document is used before it is read
	// again, and twice that is the longest.
	documentAge     = 5 * time.Minute
	documentTimeout = 5 * time.Second
	maxDocument     = 32 << 10
	documentsAtOnce = 8
)

// errUnknownClient is an app this server can't place: not registered, or known
// by a document that could not be read or says something else.
var errUnknownClient = errors.New("the app is not known here")

// description is what an app says about itself, on registering (RFC 7591) or in
// a document of its own. Everything else it says is ignored.
type description struct {
	ClientID     string   `json:"client_id"`
	Name         string   `json:"client_name"`
	RedirectURIs []string `json:"redirect_uris"`
}

// register is dynamic client registration. Whatever way to prove itself an app
// asks for, it is a public client: it gets no secret, and PKCE ties its code to
// it instead.
func (s *Server) register(w http.ResponseWriter, r *http.Request) {
	if !allow(w, r, s.registers) {
		tooMany(w)
		return
	}
	body, problem := readBody(w, r, "application/json")
	if problem != nil {
		problem.write(w)
		return
	}
	var said description
	if err := json.Unmarshal(body, &said); err != nil {
		refuse(w, http.StatusBadRequest, "invalid_client_metadata", "the body is not the JSON object of a registration")
		return
	}
	if len(said.RedirectURIs) == 0 || len(said.RedirectURIs) > maxRedirects {
		refuse(w, http.StatusBadRequest, "invalid_redirect_uri", fmt.Sprintf("name 1 to %d redirect_uris", maxRedirects))
		return
	}
	for _, address := range said.RedirectURIs {
		if err := checkRedirect(address); err != nil {
			refuse(w, http.StatusBadRequest, "invalid_redirect_uri", err.Error())
			return
		}
	}
	client, err := s.options.Store.CreateClient(r.Context(), repository.OAuthClient{
		Name: nameOf(said), RedirectURIs: said.RedirectURIs,
	})
	if err != nil {
		s.unavailable(r.Context(), err).write(w)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"client_id":                  client.ID,
		"client_id_issued_at":        client.CreatedAt.Unix(),
		"client_name":                client.Name,
		"redirect_uris":              client.RedirectURIs,
		"grant_types":                []string{"authorization_code", "refresh_token"},
		"response_types":             []string{"code"},
		"token_endpoint_auth_method": "none",
	})
}

// client is the app a client_id names. Its error is errUnknownClient, or says
// that the app could not be looked up.
func (s *Server) client(ctx context.Context, id string) (repository.OAuthClient, error) {
	if id == "" || len(id) > maxAddress {
		return repository.OAuthClient{}, errUnknownClient
	}
	if strings.HasPrefix(id, "https://") {
		if !s.readsDocuments() {
			return repository.OAuthClient{}, errUnknownClient
		}
		return s.described.Get(ctx, id, func(ctx context.Context) (repository.OAuthClient, error) {
			return s.readDocument(ctx, id)
		})
	}
	client, err := s.options.Store.GetClient(ctx, id)
	if errors.Is(err, repository.ErrNotFound) {
		return repository.OAuthClient{}, errUnknownClient
	}
	return client, err
}

// documentClient reads the documents of apps. Their addresses come from whoever
// opens /oauth/authorize, so it goes to public addresses only, whatever the
// deployment lets its workflows reach, and follows no redirect.
func documentClient(policy safehttp.Policy) *http.Client {
	policy.AllowPrivateNetworks, policy.AllowedPrivateEndpoints = false, nil
	policy.MaxRedirects, policy.MaxResponseBytes, policy.Timeout = 0, maxDocument, documentTimeout
	return safehttp.NewClient(policy)
}

// readDocument reads the document an app is known by (Client ID Metadata
// Documents). It has to name its own address, or anybody could host one that
// passes for another's.
func (s *Server) readDocument(ctx context.Context, address string) (repository.OAuthClient, error) {
	unknown := func(reason any) (repository.OAuthClient, error) {
		return repository.OAuthClient{}, fmt.Errorf("%w: %v", errUnknownClient, reason)
	}
	if err := checkDocumentAddress(address); err != nil {
		return unknown(err)
	}
	select {
	case s.reading <- struct{}{}:
		defer func() { <-s.reading }()
	default:
		return unknown("too many documents are being read")
	}
	ctx, cancel := context.WithTimeout(ctx, documentTimeout)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return unknown(err)
	}
	request.Header.Set("Accept", "application/json")
	response, err := s.documents.Do(request)
	if err != nil {
		return unknown(err)
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusOK {
		return unknown(response.Status)
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, maxDocument+1))
	if err != nil || len(body) > maxDocument {
		return unknown("its document could not be read, or is too large")
	}
	var said description
	if err := json.Unmarshal(body, &said); err != nil {
		return unknown(err)
	}
	if said.ClientID != address {
		return unknown("its document names another client_id")
	}
	client := repository.OAuthClient{ID: address}
	for _, redirect := range said.RedirectURIs {
		// One of several that can't be used here doesn't spoil the others.
		if checkRedirect(redirect) == nil && len(client.RedirectURIs) < maxRedirects {
			client.RedirectURIs = append(client.RedirectURIs, redirect)
		}
	}
	if len(client.RedirectURIs) == 0 {
		return unknown("its document names no redirect address that can be used here")
	}
	said.RedirectURIs = client.RedirectURIs
	client.Name = nameOf(said)
	return client, nil
}

func checkDocumentAddress(address string) error {
	parsed, err := plainAddress(address)
	switch {
	case err != nil:
		return err
	case parsed.Scheme != "https":
		return errors.New("a client_id that is an address starts with https")
	case strings.Trim(parsed.Path, "/") == "":
		return errors.New("a client_id that is an address names a document")
	}
	for _, segment := range strings.Split(parsed.Path, "/") {
		if segment == "." || segment == ".." {
			return errors.New("a client_id that is an address has no . or .. in it")
		}
	}
	return nil
}

// checkRedirect says why an address can't be one an app is answered at. It has
// to be https, or http on the computer the browser runs on, where an app of
// that computer listens (RFC 8252). An address with a scheme of its own is
// refused: any program there can claim one.
func checkRedirect(address string) error {
	parsed, err := plainAddress(address)
	switch {
	case err != nil:
		return err
	case parsed.Scheme == "https", parsed.Scheme == "http" && isLoopback(parsed.Hostname()):
		return nil
	default:
		return errors.New("a redirect address starts with https, or with http on localhost, 127.0.0.1 or [::1]")
	}
}

// plainAddress parses an address without anything in it that programs are known
// to read differently: a part that is a user name to one is the host to another.
func plainAddress(address string) (*url.URL, error) {
	if address == "" || len(address) > maxAddress {
		return nil, fmt.Errorf("an address has 1 to %d characters", maxAddress)
	}
	for _, char := range address {
		if char <= ' ' || char > '~' || strings.ContainsRune("\\#*\"<>^`{|}", char) {
			return nil, errors.New("an address has only plain characters, no * and no fragment")
		}
	}
	parsed, err := url.Parse(address)
	if err != nil || parsed.Hostname() == "" || parsed.Opaque != "" || parsed.User != nil {
		return nil, errors.New("an address has a host and no user name")
	}
	// url.Parse decodes a host written with %, into letters and dots that only
	// look like the ones a person knows.
	if strings.Contains(parsed.Host, "%") || strings.IndexFunc(parsed.Host, func(char rune) bool { return char > '~' }) >= 0 {
		return nil, errors.New("an address has a host in plain letters, or in its xn-- form")
	}
	return parsed, nil
}

func isLoopback(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	address, err := netip.ParseAddr(host)
	return err == nil && (address == netip.AddrFrom4([4]byte{127, 0, 0, 1}) || address == netip.IPv6Loopback())
}

// registered reports whether an app may be answered at address: one of those it
// named, letter for letter. On this computer the port may be another, because an
// app there listens on whichever is free.
func registered(client repository.OAuthClient, address string) bool {
	if checkRedirect(address) != nil {
		return false
	}
	for _, known := range client.RedirectURIs {
		if known == address || samePortless(known, address) {
			return true
		}
	}
	return false
}

func samePortless(known, address string) bool {
	left, errLeft := url.Parse(known)
	right, errRight := url.Parse(address)
	if errLeft != nil || errRight != nil || left.Scheme != "http" || right.Scheme != "http" {
		return false
	}
	return isLoopback(left.Hostname()) && left.Hostname() == right.Hostname() &&
		left.EscapedPath() == right.EscapedPath() && left.RawQuery == right.RawQuery && left.ForceQuery == right.ForceQuery
}

// nameOf is what an app calls itself, without what could hide or turn around
// the words beside it, or where it lives when it has no name.
func nameOf(said description) string {
	name := strings.Join(strings.Fields(strings.Map(func(char rune) rune {
		if unicode.IsSpace(char) {
			return ' '
		}
		if !unicode.IsPrint(char) {
			return -1
		}
		return char
	}, said.Name)), " ")
	if letters := []rune(name); len(letters) > maxName {
		name = strings.TrimSpace(string(letters[:maxName]))
	}
	if name == "" && len(said.RedirectURIs) > 0 {
		name = HostOf(said.RedirectURIs[0])
	}
	return name
}

// HostOf is the part of a redirect address a person can judge.
func HostOf(address string) string {
	parsed, err := url.Parse(address)
	if err != nil {
		return ""
	}
	return parsed.Host
}

// OnThisComputer says whether an address is one of the browser's own computer,
// where any program may be the one that listens.
func OnThisComputer(address string) bool {
	parsed, err := url.Parse(address)
	return err == nil && isLoopback(parsed.Hostname())
}

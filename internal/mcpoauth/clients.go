package mcpoauth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"time"
	"unicode"

	"golang.org/x/net/publicsuffix"

	"github.com/kilaslab/kilas-flow/internal/embed"
	"github.com/kilaslab/kilas-flow/internal/ratelimit"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
)

const (
	// documentAge is how long an app's own document is used before it is read
	// again, and twice that is the longest.
	documentAge     = 5 * time.Minute
	documentTimeout = 5 * time.Second
	maxDocument     = 32 << 10
	// maxMarks is how many accents a letter of a name may carry. Alphabets that
	// need them need no more, and a pile of them covers the lines around it.
	maxMarks = 2
	// documentsAtOnce is how many are read at a time, and documentsASite how
	// many of those from one site: a slow one must not hold up the others.
	documentsAtOnce = 8
	documentsASite  = 2
)

var (
	// errUnknownClient is an app this server can't place: not registered, or
	// known by a document that isn't there or says something else.
	errUnknownClient = errors.New("the app is not known here")
	// errUnreadable is an app whose document can't be read right now, and may be
	// in a moment.
	errUnreadable = errors.New("the app's document can't be read right now")
)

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
	if !allow(w, s.registers, network(r)) {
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
	usable, leftOut := usableRedirects(said.RedirectURIs)
	if len(usable) == 0 {
		refuse(w, http.StatusBadRequest, "invalid_redirect_uri", leftOut[0].Reason)
		return
	}
	said.RedirectURIs = usable
	client, err := s.options.Store.CreateClient(r.Context(), repository.OAuthClient{
		Name: nameOf(said), RedirectURIs: said.RedirectURIs,
	})
	if err != nil {
		s.unavailable(r.Context(), err).write(w)
		return
	}
	answer := map[string]any{
		"client_id":                  client.ID,
		"client_id_issued_at":        client.CreatedAt.Unix(),
		"client_name":                client.Name,
		"redirect_uris":              client.RedirectURIs,
		"grant_types":                []string{"authorization_code", "refresh_token"},
		"response_types":             []string{"code"},
		"token_endpoint_auth_method": "none",
	}
	if len(leftOut) > 0 {
		// redirect_uris says it too, as RFC 7591 has it. This says why.
		answer["redirect_uris_left_out"] = leftOut
	}
	writeJSON(w, http.StatusCreated, answer)
}

// leftOut is a redirect address an app named that can't be used here.
type leftOut struct {
	Address string `json:"redirect_uri"`
	Reason  string `json:"reason"`
}

// usableRedirects are those of an app's addresses it can be answered at. One of
// several that can't be used here doesn't spoil the others.
func usableRedirects(addresses []string) (usable []string, others []leftOut) {
	for _, address := range addresses {
		if err := checkRedirect(address); err != nil {
			others = append(others, leftOut{address, err.Error()})
		} else {
			usable = append(usable, address)
		}
	}
	return usable, others
}

// client is the app a client_id names. Its error is errUnknownClient or
// errUnreadable, or says that the app could not be looked up.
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
	policy.MaxResponseBytes, policy.Timeout = maxDocument+1, documentTimeout
	client := safehttp.NewClient(policy)
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return client
}

// reading counts the documents that are being read, in all and by site.
type reading struct {
	mutex sync.Mutex
	all   int
	sites map[string]int
}

func (r *reading) begin(site string) bool {
	r.mutex.Lock()
	defer r.mutex.Unlock()
	if r.all >= documentsAtOnce || r.sites[site] >= documentsASite {
		return false
	}
	r.all++
	r.sites[site]++
	return true
}

func (r *reading) end(site string) {
	r.mutex.Lock()
	defer r.mutex.Unlock()
	r.all--
	if r.sites[site]--; r.sites[site] <= 0 {
		delete(r.sites, site)
	}
}

// siteOf is what the documents of an address count by: the domain somebody
// registered, because whoever has one has any number of hosts under it. An IP
// address counts like that of a caller.
func siteOf(address *url.URL) string {
	host := strings.ToLower(address.Hostname())
	if _, err := netip.ParseAddr(host); err == nil {
		return ratelimit.CallerNetwork(host)
	}
	if site, err := publicsuffix.EffectiveTLDPlusOne(host); err == nil {
		return site
	}
	return host
}

// readDocument reads the document an app is known by (Client ID Metadata
// Documents). It has to name its own address, or anybody could host one that
// passes for another's.
func (s *Server) readDocument(ctx context.Context, address string) (repository.OAuthClient, error) {
	unknown := func(reason any) (repository.OAuthClient, error) {
		return repository.OAuthClient{}, fmt.Errorf("%w: %v", errUnknownClient, reason)
	}
	unreadable := func(reason any) (repository.OAuthClient, error) {
		return repository.OAuthClient{}, fmt.Errorf("%w: %v", errUnreadable, reason)
	}
	parsed, err := documentAddress(address)
	if err != nil {
		return unknown(err)
	}
	site := siteOf(parsed)
	if !s.reading.begin(site) {
		return unreadable("too many documents are being read")
	}
	defer s.reading.end(site)
	ctx, cancel := context.WithTimeout(ctx, documentTimeout)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return unknown(err)
	}
	request.Header.Set("Accept", "application/json")
	response, err := s.documents.Do(request)
	var noName *net.DNSError
	switch {
	case errors.Is(err, safehttp.ErrBlocked), errors.As(err, &noName) && noName.IsNotFound:
		return unknown(err)
	case err != nil:
		return unreadable(err)
	}
	defer func() { _ = response.Body.Close() }()
	switch code := response.StatusCode; {
	case code >= http.StatusInternalServerError, code == http.StatusTooManyRequests, code == http.StatusRequestTimeout:
		return unreadable(response.Status)
	case code != http.StatusOK:
		return unknown(response.Status)
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, maxDocument+1))
	switch {
	case err != nil:
		return unreadable(err)
	case len(body) > maxDocument:
		return unknown("its document is too large")
	}
	var said description
	if err := json.Unmarshal(body, &said); err != nil {
		return unknown(err)
	}
	if said.ClientID != address {
		return unknown("its document names another client_id")
	}
	usable, _ := usableRedirects(said.RedirectURIs)
	if len(usable) == 0 {
		return unknown("its document names no redirect address that can be used here")
	}
	said.RedirectURIs = usable[:min(len(usable), maxRedirects)]
	return repository.OAuthClient{ID: address, Name: nameOf(said), RedirectURIs: said.RedirectURIs}, nil
}

// documentAddress parses the address of an app's document. It has no port but
// 443, or a stranger could have this server try all the ports of a host.
func documentAddress(address string) (*url.URL, error) {
	parsed, err := plainAddress(address)
	switch {
	case err != nil:
		return nil, err
	case parsed.Scheme != "https":
		return nil, errors.New("a client_id that is an address starts with https")
	case parsed.Port() != "" && parsed.Port() != "443":
		return nil, errors.New("a client_id that is an address has no port but 443")
	case strings.Trim(parsed.Path, "/") == "":
		return nil, errors.New("a client_id that is an address names a document")
	}
	for _, segment := range strings.Split(parsed.Path, "/") {
		if segment == "." || segment == ".." {
			return nil, errors.New("a client_id that is an address has no . or .. in it")
		}
	}
	return parsed, nil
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
	// look like the ones a person knows, and takes punctuation in one that could
	// pass for its end.
	if !embed.IsPlainHost(parsed.Host) {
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

// nameOf is what an app calls itself, or where it lives when nothing readable is
// left of that.
//
// The name stands in a sentence of this server's own, so nothing gets in that
// could end the sentence, hide a part of it or reach over it: letters and digits
// of any alphabet, spaces, and the few signs that names have.
func nameOf(said description) string {
	var kept strings.Builder
	readable, marks := false, maxMarks
	for _, char := range said.Name {
		switch {
		case unicode.In(char, unicode.Other_Default_Ignorable_Code_Point, unicode.Variation_Selector):
			// Letters and marks to Unicode, and nothing to the eye.
		case unicode.IsLetter(char), unicode.IsDigit(char):
			readable, marks = true, 0
			kept.WriteRune(char)
		case unicode.In(char, unicode.Mn, unicode.Mc):
			if marks < maxMarks {
				marks++
				kept.WriteRune(char)
			}
		case strings.ContainsRune(".-_&+()'", char):
			marks = maxMarks
			kept.WriteRune(char)
		case unicode.IsSpace(char), unicode.IsPrint(char):
			marks = maxMarks
			kept.WriteByte(' ')
		}
	}
	name := strings.Join(strings.Fields(kept.String()), " ")
	if !readable {
		name = ""
	}
	if name == "" && len(said.RedirectURIs) > 0 {
		name = HostOf(said.RedirectURIs[0])
	}
	if letters := []rune(name); len(letters) > maxName {
		name = strings.TrimSpace(string(letters[:maxName]))
	}
	return name
}

// HostOf is the part of a redirect address a person can judge. In small letters,
// where an I can't pass for an l.
func HostOf(address string) string {
	parsed, err := url.Parse(address)
	if err != nil {
		return ""
	}
	return strings.ToLower(parsed.Host)
}

// OnThisComputer says whether an address is one of the browser's own computer,
// where any program may be the one that listens.
func OnThisComputer(address string) bool {
	parsed, err := url.Parse(address)
	return err == nil && isLoopback(parsed.Hostname())
}

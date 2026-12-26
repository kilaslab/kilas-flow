// Package embed issues and validates the short-lived sessions that authorize
// the iframe editor.
//
// Third-party cookies are unreliable, so the host backend mints a session and
// hands the token to the iframe over postMessage. A token carries the tenant,
// the one subject it may touch (a workflow, a datastore, or a workspace
// folder), its permissions, and the single origin allowed to use it.
//
// Not to be confused with internal/web, which embeds the SPA into the binary.
package embed

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// Scope names one permission an embed session may carry.
type Scope string

const (
	ScopeRead  Scope = "workflow:read"
	ScopeWrite Scope = "workflow:write"
	ScopeRun   Scope = "workflow:run"
	// ScopePublish grants publishing a revision of the session's one workflow:
	// pinning it as the version production traffic runs, which turns the
	// workflow on if it was off. Write does not imply it — saving a draft and
	// putting it in front of production traffic are different decisions, and a
	// host opts its customers into the second by minting this scope.
	//
	// It is an embed-session scope only: a scoped API key is refused it at
	// minting (NormalizeKeyScopes), and publishing stays with the tenant-wide
	// key, as it was before this scope existed.
	ScopePublish Scope = "workflow:publish"
	// ScopeActivate grants activating and deactivating the session's one
	// workflow: the switch that registers its triggers and takes them down.
	// Neither write nor publish implies it, and it implies neither of them.
	//
	// A scoped API key may hold it too. One bound to a workflow switches that
	// one. One that is not may switch only the workflows it made itself, so an
	// agent can finish its own work and never changes what its owner has
	// running.
	ScopeActivate Scope = "workflow:activate"
	// ScopeDatastoreRead grants reads of one datastore's definition and rows.
	ScopeDatastoreRead Scope = "datastore:read"
	// ScopeDatastoreWrite grants row writes in one datastore. It implies
	// ScopeDatastoreRead and nothing else: schema changes stay outside any
	// embed session, the way workflow import and activation already are.
	ScopeDatastoreWrite Scope = "datastore:write"
)

// ErrInvalidSession reports a token that must not be honoured.
var ErrInvalidSession = errors.New("embed session is not valid")

// MaxLifetime bounds how long a session may live. It is a hard cap: no
// configuration raises it, and a default configured above it is refused rather
// than clamped.
//
// An embed token travels through a host page and sits in a browser, so it is
// deliberately short: a leaked token is only useful for minutes.
const MaxLifetime = 30 * time.Minute

// DefaultLifetime is used when a caller asks for none and nothing is
// configured. embed.session_ttl overrides it: see WithDefaultLifetime.
const DefaultLifetime = 15 * time.Minute

// MinDefaultLifetime is the shortest default an operator may configure.
// Anything shorter is a unit mistake, not a policy: a bare number in YAML
// decodes as nanoseconds, so `session_ttl: 900` is 900ns and would mint tokens
// that are dead on arrival.
const MinDefaultLifetime = time.Second

// CheckDefaultLifetime reports why a configured default could never be
// honoured. The issuer option and the configuration validator both call it, so
// the two cannot disagree about the range.
func CheckDefaultLifetime(lifetime time.Duration) error {
	if lifetime < MinDefaultLifetime || lifetime > MaxLifetime {
		return fmt.Errorf("embed session default lifetime %s must be between %s and %s",
			lifetime, MinDefaultLifetime, MaxLifetime)
	}
	return nil
}

// Branding is the white-label surface.
//
// Every field is a validated value, never markup: a host supplies a name, a
// URL, and a colour, and the editor renders them into elements it controls.
// There is deliberately no way to pass CSS, HTML, or a script.
type Branding struct {
	Name    string `json:"name,omitempty"`
	LogoURL string `json:"logoUrl,omitempty"`
	// Accent is a CSS colour restricted to a hex or oklch literal.
	Accent string `json:"accent,omitempty"`
	// HideRun and HideSave hide controls. They are presentation only: the
	// server still enforces scopes, so hiding a control can never be the thing
	// that stops an action.
	HideRun  bool `json:"hideRun,omitempty"`
	HideSave bool `json:"hideSave,omitempty"`
	// Theme picks the editor's palette: light, dark, or system (follow the
	// viewer's prefers-color-scheme). Empty keeps the product default, dark.
	Theme string `json:"theme,omitempty" enum:"light,dark,system" doc:"light, dark, or system to follow the viewer's colour-scheme preference. Empty keeps the default, dark."`
	// FontFamily picks the interface font from a fixed list, never a font
	// name or URL a host types: a free-form family is how a remote font, and
	// a request to a third party from inside the frame, would arrive.
	FontFamily string `json:"fontFamily,omitempty" enum:"default,system,serif" doc:"default (the product font), system (the viewer's system UI font), or serif. Fonts are never loaded from elsewhere."`
	// Radius is the corner radius of surfaces in pixels; controls and chips
	// scale from it. Nil keeps the product default.
	Radius *int `json:"radius,omitempty" minimum:"0" maximum:"16" doc:"Corner radius of cards, nodes, menus and dialogs, in pixels from 0 to 16; controls and chips scale from it. Omit for the default (10)."`
}

// BrandingRadiusMax bounds Branding.Radius.
const BrandingRadiusMax = 16

var (
	accentPattern = regexp.MustCompile(`^(#[0-9a-fA-F]{3,8}|oklch\([0-9a-zA-Z%.\s/]+\)|rgb\([0-9,\s%.]+\)|[a-zA-Z]{3,20})$`)
	namePattern   = regexp.MustCompile(`^[\p{L}\p{N} .,'&()\-_]{1,60}$`)
)

// Validate rejects branding that could escape its element.
func (branding Branding) Validate() error {
	if branding.Name != "" && !namePattern.MatchString(branding.Name) {
		return fmt.Errorf("branding name may contain only letters, digits, spaces, and simple punctuation")
	}
	if branding.LogoURL != "" {
		target, err := url.Parse(branding.LogoURL)
		if err != nil {
			return fmt.Errorf("branding logo must be a URL")
		}
		// Only https: a data: or javascript: URL in an img src is the classic
		// way markup injection arrives through a "safe" string field.
		if !strings.EqualFold(target.Scheme, "https") || target.Host == "" {
			return fmt.Errorf("branding logo must be an absolute https URL")
		}
	}
	if branding.Accent != "" && !accentPattern.MatchString(branding.Accent) {
		return fmt.Errorf("branding accent must be a plain CSS colour")
	}
	switch branding.Theme {
	case "", "light", "dark", "system":
	default:
		return fmt.Errorf("branding theme must be light, dark or system")
	}
	switch branding.FontFamily {
	case "", "default", "system", "serif":
	default:
		return fmt.Errorf("branding fontFamily must be default, system or serif")
	}
	if branding.Radius != nil && (*branding.Radius < 0 || *branding.Radius > BrandingRadiusMax) {
		return fmt.Errorf("branding radius must be between 0 and %d pixels", BrandingRadiusMax)
	}
	return nil
}

// WithDefaults fills what this branding leaves empty with the deployment's,
// field by field.
//
// A value the session names wins; a value it leaves empty cannot blank a
// deployment default — so a deployment hosting more than one brand leaves
// branding.* empty and passes every value per session. The booleans are ORed:
// a deployment default may add a presentation restriction, never lift one the
// session asked for, and neither can reach a scope.
func (branding Branding) WithDefaults(defaults Branding) Branding {
	if branding.Name == "" {
		branding.Name = defaults.Name
	}
	if branding.LogoURL == "" {
		branding.LogoURL = defaults.LogoURL
	}
	if branding.Accent == "" {
		branding.Accent = defaults.Accent
	}
	branding.HideRun = branding.HideRun || defaults.HideRun
	branding.HideSave = branding.HideSave || defaults.HideSave
	if branding.Theme == "" {
		branding.Theme = defaults.Theme
	}
	if branding.FontFamily == "" {
		branding.FontFamily = defaults.FontFamily
	}
	if branding.Radius == nil {
		branding.Radius = defaults.Radius
	}
	return branding
}

// Actor names the host's user acting through a session.
//
// It is host-asserted: the host backend that mints the session says who its
// user is, and KilasFlow signs that claim into the token so a browser cannot
// change it afterwards. KilasFlow never verifies it against an identity
// provider, so it is attribution for audit trails, not authentication.
//
// The schema tags describe the limits to API clients; Validate is the
// authority, and refuses what the schema cannot express (the display name's
// characters and its surrounding spaces).
type Actor struct {
	ID          string `json:"id" minLength:"1" maxLength:"128" pattern:"^[A-Za-z0-9._:@|+/=\\-]+$" doc:"The host's own stable identifier for its user: 1 to 128 letters, digits, and . _ - : @ | + / =. Returned by the API to anyone who can read the workflow's history, so use an opaque identifier rather than an email address. Host-asserted, never verified."`
	DisplayName string `json:"displayName,omitempty" maxLength:"64" doc:"The name KilasFlow shows for this user: at most 64 letters, digits, spaces, and simple punctuation, without leading or trailing spaces."`
}

const (
	// MaxActorIDLength bounds Actor.ID.
	MaxActorIDLength = 128
	// MaxActorDisplayNameLength bounds Actor.DisplayName in runes. It is also
	// the width of the legacy label columns the name is copied into
	// (workflow_versions.created_by, workflow_publish_events.actor).
	MaxActorDisplayNameLength = 64
)

var (
	actorIDPattern   = regexp.MustCompile(`^[A-Za-z0-9._:@|+/=\-]{1,128}$`)
	actorNamePattern = regexp.MustCompile(`^[\p{L}\p{M}\p{N} .,'&()@+\-_]+$`)
)

// Validate refuses an actor that could not be recorded or rendered safely.
func (actor Actor) Validate() error {
	if !actorIDPattern.MatchString(actor.ID) {
		return fmt.Errorf("actor id must be 1 to 128 characters of letters, digits, and . _ - : @ | + / =")
	}
	name := actor.DisplayName
	if name == "" {
		return nil
	}
	if utf8.RuneCountInString(name) > MaxActorDisplayNameLength ||
		strings.TrimSpace(name) != name || !actorNamePattern.MatchString(name) {
		return fmt.Errorf("actor display name must be at most 64 letters, digits, spaces, and simple punctuation, without leading or trailing spaces")
	}
	return nil
}

// Workspace is the folder a workspace session is confined to: one host
// metadata key and the exact value a workflow must carry under it to be in the
// folder (FEAT-7t0xks).
//
// It is a metadata pair rather than a folder object of its own because the
// host already files its workflows that way, with its own key, and the list
// filter it is enforced through is the indexed one the host uses itself. The
// session never sees the rest of a workflow's metadata; the pair is the host's
// choice, signed into the token, and grants nothing outside the folder.
type Workspace struct {
	Key   string `json:"k"`
	Value string `json:"v"`
}

// Validate refuses a folder that could not name a metadata entry. The limits
// are host metadata's own, so a folder the host can file a workflow under is a
// folder a session can be minted for, and no other. The value must not be
// empty: an empty value is how an unset variable on the host's side arrives,
// and a session for "every workflow whose folder is blank" is never what was
// meant.
func (workspace Workspace) Validate() error {
	if !workflow.ValidMetadataKey(workspace.Key) {
		return fmt.Errorf("workspace key must be 1 to %d characters from A-Z, a-z, 0-9, _ . : and -", workflow.MaxMetadataKeyLength)
	}
	if workspace.Value == "" {
		return fmt.Errorf("workspace value must not be empty")
	}
	if len(workspace.Value) > workflow.MaxMetadataValueBytes || !utf8.ValidString(workspace.Value) {
		return fmt.Errorf("workspace value must be valid UTF-8 of at most %d bytes", workflow.MaxMetadataValueBytes)
	}
	return nil
}

// Contains reports whether a workflow's host metadata puts it in the folder.
func (workspace Workspace) Contains(metadata map[string]string) bool {
	value, found := metadata[workspace.Key]
	return found && value == workspace.Value
}

// Session is one issued embed authorization.
//
// A session names exactly one subject: the workflow it may open, the
// datastore whose rows it may touch, or the workspace folder whose workflows
// it may list, create and duplicate. The other subject fields stay empty, so
// a token minted before datastores or workspaces existed — carrying only a
// workflow — still verifies and still resolves to its original workflow
// scopes.
type Session struct {
	ID         string `json:"sid"`
	TenantID   string `json:"tid"`
	WorkflowID string `json:"wid"`
	// DatastoreID is the one datastore a datastore-scoped session may touch.
	// Empty on every workflow session, including every token minted before
	// this field existed.
	DatastoreID string `json:"did,omitempty"`
	// Workspace is the folder a workspace session may list, create and
	// duplicate in. Nil on every workflow and datastore session, including
	// every token minted before this field existed.
	Workspace *Workspace `json:"wsp,omitempty"`
	Scopes    []Scope    `json:"scp"`
	Origin    string     `json:"org"`
	IssuedAt  time.Time  `json:"iat"`
	ExpiresAt time.Time  `json:"exp"`
	Branding  Branding   `json:"brd,omitempty"`
	// Confinement is what this session's document may reference: the
	// credentials, data tables, and sub-workflows a save or a run is checked
	// against. It is minted here rather than derived per request, because a
	// document cannot be its own authority — a revision poisoned before this
	// check existed would otherwise keep authorising itself forever.
	//
	// A token minted before this field existed carries none, which reads as
	// the strictest possible confinement rather than as no confinement: such a
	// session may reference nothing it did not already have.
	Confinement Confinement `json:"cfn,omitempty"`
	// Actor is the host user this session acts for, when the host named one.
	// It is host-asserted and signed, never verified: it attributes writes and
	// runs in the audit trail and adds no scope. Within workflow:run it decides
	// one thing: only the actor whose session started a chat run answers the
	// question that run asks. A token minted before this field existed, or
	// without an actor, carries nil.
	Actor *Actor `json:"act,omitempty"`
	// TestRuns makes every run this session queues, retries included, a test
	// run. The host decides it when it mints, so a person in its editor cannot
	// start a run that its API would take for real traffic.
	TestRuns bool `json:"tst,omitempty"`
}

// Allows reports whether the session carries a scope.
//
// Implication stays inside one family: a write that could read across
// families would hand a datastore-only session the workflow, and a
// workflow:write session the datastore rows, with nothing erroring anywhere.
func (session Session) Allows(scope Scope) bool {
	for _, held := range session.Scopes {
		if held == scope {
			return true
		}
		// Write implies read: a session that can save must be able to load.
		// So do run, publish and activate: each acts on a workflow the session
		// has to be able to load to know what it is acting on.
		if scope == ScopeRead && impliesRead(held) {
			return true
		}
		if scope == ScopeDatastoreRead && held == ScopeDatastoreWrite {
			return true
		}
	}
	return false
}

// impliesRead names the workflow scopes that carry workflow:read with them.
// The editor's scopeAllows (web/src/lib/embed/session.svelte.ts) mirrors this
// list, so the two halves agree on which controls a session can use.
func impliesRead(held Scope) bool {
	switch held {
	case ScopeWrite, ScopeRun, ScopePublish, ScopeActivate:
		return true
	}
	return false
}

// MatchesOrigin compares the request's Origin against the session's.
//
// The comparison is exact after normalization. There is no wildcard and no
// suffix match: an embed token is minted for one host page, and "trust
// anything under this domain" is precisely the loophole a subdomain takeover
// walks through.
func (session Session) MatchesOrigin(origin string) bool {
	if session.Origin == "" {
		return false
	}
	return NormalizeOrigin(origin) == session.Origin
}

// NormalizeOrigin reduces an origin to scheme://host[:port], lowercased.
func NormalizeOrigin(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	target, err := url.Parse(raw)
	if err != nil || target.Host == "" {
		return ""
	}
	scheme := strings.ToLower(target.Scheme)
	if scheme != "https" && scheme != "http" {
		return ""
	}
	return scheme + "://" + strings.ToLower(target.Host)
}

// CanonicalOrigin is NormalizeOrigin without a default port (443 for https,
// 80 for http): a browser never puts one in an Origin header, and a configured
// address may still spell it out. Two origins are the same origin exactly
// when their canonical forms are equal.
func CanonicalOrigin(raw string) string {
	origin := NormalizeOrigin(raw)
	switch {
	case strings.HasPrefix(origin, "https://"):
		return strings.TrimSuffix(origin, ":443")
	case strings.HasPrefix(origin, "http://"):
		return strings.TrimSuffix(origin, ":80")
	}
	return origin
}

// IsPlainHost reports whether host, with or without a port, is one that every
// program reads the same way: names of letters, digits and hyphens (another
// alphabet in its xn-- form) with a dot between them, no longer than the DNS
// takes them, an IPv4 address, or an IPv6 address in brackets.
func IsPlainHost(host string) bool {
	name, port := host, ""
	if colon := strings.LastIndexByte(host, ':'); colon >= 0 && !strings.HasSuffix(host, "]") {
		name, port = host[:colon], host[colon+1:]
		if number, err := strconv.ParseUint(port, 10, 16); err != nil || number == 0 {
			return false
		}
	}
	if inner, bracketed := strings.CutPrefix(name, "["); bracketed {
		inner, bracketed = strings.CutSuffix(inner, "]")
		address, err := netip.ParseAddr(inner)
		return bracketed && err == nil && address.Is6() && address.Zone() == ""
	}
	if len(name) > 253 {
		return false
	}
	for label := range strings.SplitSeq(name, ".") {
		if label == "" || len(label) > 63 || strings.Trim(label, "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-") != "" {
			return false
		}
	}
	return true
}

// RequestScheme is the scheme a browser used to reach this instance, as far
// as one request tells: https on a TLS connection, whatever a header says,
// since the connection itself is no claim; otherwise the first entry of
// X-Forwarded-Proto (the one the proxy nearest the browser wrote; proxies
// behind it append theirs), in any case, when it is http or https; and http
// when nothing says otherwise.
func RequestScheme(forwardedProto string, tls bool) string {
	if tls {
		return "https"
	}
	first, _, _ := strings.Cut(forwardedProto, ",")
	if scheme := strings.ToLower(strings.TrimSpace(first)); scheme == "https" || scheme == "http" {
		return scheme
	}
	return "http"
}

// SelfURL is the base URL a browser reaches this instance at, without a
// trailing slash.
//
// server.public_url answers it when set, path and all. Otherwise it is built
// from the request: RequestScheme's scheme and the Host the request arrived
// with. A proxy that rewrites Host makes that guess wrong, and a Host is
// whatever the browser was told the name resolves to, which is why public_url
// wins.
func SelfURL(publicURL, forwardedProto, host string, tls bool) string {
	if public := strings.TrimRight(strings.TrimSpace(publicURL), "/"); public != "" {
		return public
	}
	host = strings.TrimSpace(host)
	if host == "" {
		host = "localhost"
	}
	return RequestScheme(forwardedProto, tls) + "://" + host
}

// SelfOrigin is SelfURL for this request, reduced to a canonical origin
// (CanonicalOrigin): the origin a page this instance serves — the editor
// iframe, a hosted chat — sends on its own requests. It is the one definition
// of "this instance's origin": server.public_url's when the deployment names
// one, and only then the request's own scheme and Host.
func SelfOrigin(r *http.Request, publicURL string) string {
	return CanonicalOrigin(SelfURL(publicURL, r.Header.Get("X-Forwarded-Proto"), r.Host, r.TLS != nil))
}

// IsSelfOrigin reports whether origin, as a browser sent it in an Origin
// header, is this instance's own (SelfOrigin), default ports aside.
//
// With server.public_url set, the request's Host plays no part: a page on a
// name an attacker controls, rebound by DNS to this instance's address, sends
// its own name as Host and as Origin alike, and must not pass for this
// instance's page.
func IsSelfOrigin(r *http.Request, publicURL, origin string) bool {
	caller := CanonicalOrigin(origin)
	return caller != "" && caller == SelfOrigin(r, publicURL)
}

// Issuer mints and verifies embed tokens.
type Issuer struct {
	key []byte
	// allowedOrigins is the deployment's allowlist. Session creation refuses
	// any origin outside it, so a compromised host integration cannot mint a
	// token for a page the operator never approved.
	allowedOrigins []string
	now            func() time.Time
	// defaultLifetime is what a session lives when its request names none. It
	// is still capped by MaxLifetime.
	defaultLifetime time.Duration
	// defaultBranding is the deployment's white-label values, merged under a
	// workflow session's own so a host that passes none still reaches its users
	// with the operator's name and logo.
	defaultBranding Branding
}

// IssuerOption customises an Issuer at construction. Options are applied once,
// in order, and the Issuer is immutable afterwards, so no locking is needed.
type IssuerOption func(*Issuer) error

// WithDefaultLifetime sets the lifetime of a session whose request names none.
//
// It is a default, not a ceiling: a request that asks for a lifetime still gets
// it, up to MaxLifetime. A value CheckDefaultLifetime refuses is an error here
// rather than a clamp, so a configuration never says one lifetime while the
// issuer enforces another.
func WithDefaultLifetime(lifetime time.Duration) IssuerOption {
	return func(issuer *Issuer) error {
		if err := CheckDefaultLifetime(lifetime); err != nil {
			return err
		}
		issuer.defaultLifetime = lifetime
		return nil
	}
}

// WithDefaultBranding sets the white-label values a workflow session carries
// when it names none of its own, and how a host's values merge with them:
// see Branding.WithDefaults.
//
// The defaults are validated here, where they are set, exactly as a host's are
// validated at mint. A deployment that configured a logo the editor could never
// render therefore fails its boot instead of refusing every session its hosts
// ask for.
func WithDefaultBranding(defaults Branding) IssuerOption {
	return func(issuer *Issuer) error {
		if err := defaults.Validate(); err != nil {
			return fmt.Errorf("embed default %w", err)
		}
		issuer.defaultBranding = defaults
		return nil
	}
}

// NewIssuer builds the token issuer. The signing key must be at least 32 bytes.
// The server only ever passes exactly 32: the boot path decodes the configured
// variable through KeyFromEnvironment, which rejects anything else.
//
// Options adjust the deployment defaults; with none, the issuer behaves as it
// always has.
func NewIssuer(key []byte, allowedOrigins []string, now func() time.Time, options ...IssuerOption) (*Issuer, error) {
	if len(key) < 32 {
		return nil, fmt.Errorf("embed signing key must be at least 32 bytes")
	}
	if now == nil {
		now = func() time.Time { return time.Now().UTC() }
	}
	normalized := make([]string, 0, len(allowedOrigins))
	for _, origin := range allowedOrigins {
		if normalized_origin := NormalizeOrigin(origin); normalized_origin != "" {
			normalized = append(normalized, normalized_origin)
		}
	}
	sort.Strings(normalized)
	issuer := &Issuer{
		key: append([]byte(nil), key...), allowedOrigins: normalized, now: now,
		defaultLifetime: DefaultLifetime,
	}
	for _, option := range options {
		if err := option(issuer); err != nil {
			return nil, err
		}
	}
	return issuer, nil
}

// AllowedOrigins returns the configured allowlist.
func (issuer *Issuer) AllowedOrigins() []string {
	return append([]string(nil), issuer.allowedOrigins...)
}

// OriginAllowed reports whether an origin may be embedded into.
func (issuer *Issuer) OriginAllowed(origin string) bool {
	normalized := NormalizeOrigin(origin)
	if normalized == "" {
		return false
	}
	// An empty allowlist means nothing is allowed. Defaulting to "everything"
	// would silently publish the editor to any site that framed it.
	for _, allowed := range issuer.allowedOrigins {
		if allowed == normalized {
			return true
		}
	}
	return false
}

// Request describes a session to mint.
//
// Exactly one of WorkflowID, DatastoreID and Workspace names the session's
// subject. A session bound to two would be ambiguous — every check downstream
// reads one field — and a session bound to none can do nothing, so both
// readings are refused rather than minted into a token that silently reaches
// nowhere.
type Request struct {
	TenantID    string
	WorkflowID  string
	DatastoreID string
	Workspace   *Workspace
	Scopes      []Scope
	Origin      string
	Lifetime    time.Duration
	Branding    Branding
	// Confinement is what the new session's document may reference. The
	// caller derives it from the revision the workflow's owner published; an
	// empty value confines the session to nothing, which is the safe reading
	// for a workflow that has never been published by a trusted caller.
	Confinement Confinement
	// Actor is the host user the session acts for; nil mints an unnamed
	// session. See Actor.
	Actor *Actor
	// TestRuns makes every run the session queues a test run. A workflow
	// session only: no other session can run anything.
	TestRuns bool
	// SessionID is supplied by the caller in tests; production leaves it empty
	// and the issuer generates one.
	SessionID string
}

// Issue mints a signed token for one workflow, one datastore or one
// workspace folder, one origin, and one scope set.
func (issuer *Issuer) Issue(request Request) (Session, string, error) {
	subjects := countSubjects(request.WorkflowID, request.DatastoreID, request.Workspace)
	if request.TenantID == "" || subjects == 0 {
		return Session{}, "", fmt.Errorf("an embed session needs a tenant and a workflow, a datastore or a workspace")
	}
	if subjects > 1 {
		return Session{}, "", fmt.Errorf("an embed session is scoped to one workflow, one datastore or one workspace, not more than one")
	}
	var workspace *Workspace
	if request.Workspace != nil {
		if err := request.Workspace.Validate(); err != nil {
			return Session{}, "", err
		}
		folder := *request.Workspace
		workspace = &folder
	}
	if !issuer.OriginAllowed(request.Origin) {
		return Session{}, "", fmt.Errorf("origin %q is not in this deployment's embed allowlist", request.Origin)
	}
	scopes, err := NormalizeScopes(request.Scopes)
	if err != nil {
		return Session{}, "", err
	}
	if workspace != nil {
		err = scopesFitWorkspace(scopes)
	} else {
		err = scopesMatchSubject(scopes, request.WorkflowID != "")
	}
	if err != nil {
		return Session{}, "", err
	}
	if request.TestRuns && request.WorkflowID == "" {
		return Session{}, "", fmt.Errorf("testRuns applies to a workflow session only: no other session can run a workflow")
	}
	if err := request.Branding.Validate(); err != nil {
		return Session{}, "", err
	}
	var actor *Actor
	if request.Actor != nil {
		if err := request.Actor.Validate(); err != nil {
			return Session{}, "", err
		}
		named := *request.Actor
		actor = &named
	}
	// The deployment defaults fill what the session leaves blank. They exist for
	// the surfaces an embed session opens: the editor for a workflow session
	// and the data table grid for a datastore session (FEAT-9ep5pw), which
	// draws the same brand bar and theme. A workspace session opens no frame,
	// so it keeps exactly what its host asked for. The host's values are
	// validated above, before the merge, so a bad one is still refused the
	// way it always was.
	branding := request.Branding
	if request.WorkflowID != "" || request.DatastoreID != "" {
		branding = branding.WithDefaults(issuer.defaultBranding)
	}

	lifetime := request.Lifetime
	if lifetime <= 0 {
		lifetime = issuer.defaultLifetime
	}
	if lifetime > MaxLifetime {
		lifetime = MaxLifetime
	}

	sessionID := request.SessionID
	if sessionID == "" {
		sessionID = randomID()
	}
	now := issuer.now().UTC()
	session := Session{
		ID: sessionID, TenantID: request.TenantID, WorkflowID: request.WorkflowID,
		DatastoreID: request.DatastoreID, Workspace: workspace,
		Scopes: scopes, Origin: NormalizeOrigin(request.Origin),
		IssuedAt: now, ExpiresAt: now.Add(lifetime), Branding: branding,
		Confinement: request.Confinement.normalized(request.WorkflowID),
		Actor:       actor,
		TestRuns:    request.TestRuns,
	}
	token, err := issuer.sign(session)
	if err != nil {
		return Session{}, "", err
	}
	return session, token, nil
}

// scopesMatchSubject refuses a scope set that could never be used: workflow
// scopes on a datastore session and datastore scopes on a workflow session
// would mint a token that passes every check yet reaches nothing, which reads
// as success to the host that requested it.
func scopesMatchSubject(scopes []Scope, workflowSubject bool) error {
	for _, scope := range scopes {
		datastore := scope == ScopeDatastoreRead || scope == ScopeDatastoreWrite
		if datastore == workflowSubject {
			subject, family := "a datastore session", "datastore"
			if workflowSubject {
				subject, family = "a workflow session", "workflow"
			}
			return fmt.Errorf("scope %q does not belong on %s: mint with a %s scope", scope, subject, family)
		}
	}
	return nil
}

// scopesFitWorkspace refuses a workspace session a scope it could never use.
//
// A workspace session lists and reads the folder's workflows (workflow:read)
// and creates and duplicates them (workflow:write); editing, running,
// publishing and activating one is a workflow session's work, minted for that
// workflow. A run, publish or activate scope on a workspace token would pass
// every mint check yet open nothing, which reads as success to the host.
func scopesFitWorkspace(scopes []Scope) error {
	for _, scope := range scopes {
		if scope != ScopeRead && scope != ScopeWrite {
			return fmt.Errorf("scope %q does not belong on a workspace session: it carries workflow:read and workflow:write only; mint a workflow session to run, publish or activate", scope)
		}
	}
	return nil
}

// countSubjects counts the subjects a request or a token names.
func countSubjects(workflowID, datastoreID string, workspace *Workspace) int {
	subjects := 0
	if workflowID != "" {
		subjects++
	}
	if datastoreID != "" {
		subjects++
	}
	if workspace != nil {
		subjects++
	}
	return subjects
}

// NormalizeScopes validates and canonicalises a scope list against the one
// vocabulary this product has. An embed session accepts every scope in it; an
// agent token accepts every scope but the embed-only one, publish, which
// NormalizeKeyScopes refuses by name.
func NormalizeScopes(scopes []Scope) ([]Scope, error) {
	if len(scopes) == 0 {
		// A session with no scopes could do nothing, so an empty request is a
		// mistake rather than a read-only default.
		return nil, fmt.Errorf("an embed session needs at least one scope")
	}
	seen := map[Scope]bool{}
	normalized := make([]Scope, 0, len(scopes))
	for _, scope := range scopes {
		switch scope {
		case ScopeRead, ScopeWrite, ScopeRun, ScopePublish, ScopeActivate, ScopeDatastoreRead, ScopeDatastoreWrite:
		default:
			return nil, fmt.Errorf("scope %q is not supported", scope)
		}
		if seen[scope] {
			continue
		}
		seen[scope] = true
		normalized = append(normalized, scope)
	}
	sort.Slice(normalized, func(left, right int) bool { return normalized[left] < normalized[right] })
	return normalized, nil
}

// NormalizeKeyScopes is NormalizeScopes for a scoped API key.
//
// Publishing a named revision stays with the tenant-wide key (§3.2 of the
// agent-surface design): the key's arm of the authority gate refuses it
// whatever the key holds. Minting a key with that scope is therefore refused by
// name, rather than stored as an authority the gate would never honour.
func NormalizeKeyScopes(scopes []Scope) ([]Scope, error) {
	normalized, err := NormalizeScopes(scopes)
	if err != nil {
		return nil, err
	}
	for _, scope := range normalized {
		if scope == ScopePublish {
			return nil, fmt.Errorf("scope %q is for embed sessions only: an API key with scopes cannot publish a revision, which stays with the tenant-wide key", scope)
		}
	}
	return normalized, nil
}

// tokenVersion prefixes every token so the format can change without an older
// token being reinterpreted under new rules.
const tokenVersion = "kfe1"

func (issuer *Issuer) sign(session Session) (string, error) {
	payload, err := json.Marshal(session)
	if err != nil {
		return "", fmt.Errorf("encode embed session: %w", err)
	}
	body := tokenVersion + "." + base64.RawURLEncoding.EncodeToString(payload)
	signature := issuer.mac(body)
	return body + "." + base64.RawURLEncoding.EncodeToString(signature), nil
}

func (issuer *Issuer) mac(body string) []byte {
	mac := hmac.New(sha256.New, issuer.key)
	mac.Write([]byte(body))
	return mac.Sum(nil)
}

// Verify checks a token's signature, version, and expiry.
//
// The signature is checked before the payload is parsed, so a forged token is
// rejected without its contents ever being interpreted.
//
// A nil issuer verifies nothing. A caller may hold *Issuer as a nil field — an
// installation with no embed signing key — and pass it through an interface,
// where it stops comparing equal to nil; refusing the token here is what keeps
// that wiring an "embed sessions are not configured", not a panic in a request
// handler.
func (issuer *Issuer) Verify(token string) (Session, error) {
	if issuer == nil {
		return Session{}, fmt.Errorf("%w: embed sessions are not configured", ErrInvalidSession)
	}
	parts := strings.Split(strings.TrimSpace(token), ".")
	if len(parts) != 3 || parts[0] != tokenVersion {
		return Session{}, fmt.Errorf("%w: malformed token", ErrInvalidSession)
	}
	signature, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return Session{}, fmt.Errorf("%w: malformed signature", ErrInvalidSession)
	}
	body := parts[0] + "." + parts[1]
	if subtle.ConstantTimeCompare(signature, issuer.mac(body)) != 1 {
		return Session{}, fmt.Errorf("%w: signature does not match", ErrInvalidSession)
	}

	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return Session{}, fmt.Errorf("%w: malformed payload", ErrInvalidSession)
	}
	var session Session
	if err := json.Unmarshal(payload, &session); err != nil {
		return Session{}, fmt.Errorf("%w: malformed payload", ErrInvalidSession)
	}
	// Exactly one subject, as Issue mints: a token minted before datastores
	// or workspaces existed carries only a workflow and still passes, while a
	// payload with none — or an ambiguous two — is refused without its
	// contents ever being honoured. A workspace with no key would match no
	// folder the filter can express, so it is incomplete too.
	if countSubjects(session.WorkflowID, session.DatastoreID, session.Workspace) != 1 ||
		session.TenantID == "" || len(session.Scopes) == 0 ||
		(session.Workspace != nil && session.Workspace.Key == "") {
		return Session{}, fmt.Errorf("%w: incomplete session", ErrInvalidSession)
	}
	if !issuer.now().UTC().Before(session.ExpiresAt) {
		return Session{}, fmt.Errorf("%w: session has expired", ErrInvalidSession)
	}
	return session, nil
}

func randomID() string {
	buffer := make([]byte, 16)
	if _, err := rand.Read(buffer); err != nil {
		// A session ID is an identifier, not a secret — the signature is what
		// authenticates — so a time-based fallback is acceptable rather than
		// failing the request.
		return fmt.Sprintf("es_%d", time.Now().UnixNano())
	}
	return "es_" + base64.RawURLEncoding.EncodeToString(buffer)
}

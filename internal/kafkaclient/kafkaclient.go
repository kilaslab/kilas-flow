// Package kafkaclient connects to a Kafka cluster a credential names and
// consumes one topic of it for a trigger, over a dial the deployment's
// outbound policy guards.
//
// The guarded dial matters more here than for any other service this server
// speaks to. A credential names a few brokers, and the cluster answers the
// first question with the addresses of all of them, which a client then
// connects to. Whoever runs the cluster chooses those addresses, so the policy
// and the credential's allowed domains are asked for every broker at the moment
// it is dialled, not only for the ones in the credential.
//
// A broker is not trusted with this server's memory either: what one answer,
// one compressed batch and one consumer may bring in are bounded in limits.go,
// and gate.go measures every answer before the library reads it.
//
// The protocol itself is github.com/twmb/franz-go: consumer groups, SASL and
// five versions of record batches are not something to write again.
package kafkaclient

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/twmb/franz-go/pkg/kerr"
	"github.com/twmb/franz-go/pkg/kgo"
	"github.com/twmb/franz-go/pkg/sasl"
	"github.com/twmb/franz-go/pkg/sasl/plain"
	"github.com/twmb/franz-go/pkg/sasl/scram"

	"github.com/kilaslab/kilas-flow/internal/safehttp"
	"github.com/kilaslab/kilas-flow/internal/triggerproblem"
)

const (
	defaultPort     = "9092"
	defaultClientID = "kilasflow"
	// dialTimeout is for all addresses of a broker together, and leastDial what
	// each of them gets even when there are many.
	dialTimeout = 10 * time.Second
	leastDial   = 2 * time.Second
	// handshakeTimeout is for TLS, after the dial.
	handshakeTimeout = 10 * time.Second
	// setupTimeout bounds the questions asked before anything is consumed, and
	// a credential test. It leaves room for one broker of a list that is down.
	setupTimeout = 30 * time.Second
	// maxBrokers bounds the list in a credential, and maxConnections what one
	// client opens: a cluster names its own brokers and could name thousands.
	maxBrokers     = 50
	maxConnections = 200
)

// The SASL mechanisms, under the values the credential stores.
const (
	MechanismPlain       = "plain"
	MechanismScramSHA256 = "scram-sha-256"
	MechanismScramSHA512 = "scram-sha-512"
)

// Settings is one cluster, its login and its limits.
type Settings struct {
	// Brokers is the credential's list, "host:port, host:port".
	Brokers string
	// ClientID is what the cluster's logs and quotas call this client. Empty
	// is "kilasflow".
	ClientID string
	// TLS connects with TLS from the first byte. InsecureCerts skips the
	// certificate check. CA is the PEM certificates to trust instead of the
	// public authorities, for a cluster with certificates of its own.
	// Cert and Key are the client's own, for a cluster that asks for one.
	TLS           bool
	InsecureCerts bool
	CA, Cert, Key string
	// Mechanism is empty for a cluster that asks for no login.
	Mechanism string
	User      string
	Password  string
	// Policy is the deployment's outbound policy. The zero value refuses every
	// loopback, private and link-local address.
	Policy safehttp.Policy
	// MaxRecord is the largest record a trigger takes, webhook.max_body_bytes of
	// the configuration. Zero is that setting's default.
	MaxRecord int64
	// Budget is the memory this client shares with the other consumers of the
	// process. Nil shares none.
	Budget Budget
	// AllowedHost is the credential's own domain scope, nil when it has none.
	AllowedHost func(host string) bool
	// LookupIP resolves a host. Nil uses the system resolver.
	LookupIP func(ctx context.Context, host string) ([]net.IP, error)
	Logger   *slog.Logger
}

// scrub takes the password out of a text the cluster had a part in. It knows the
// password it was sent, and may say it back.
func (settings Settings) scrub(text string) string {
	if settings.Password == "" {
		return text
	}
	quoted := strconv.Quote(settings.Password)
	for _, form := range []string{settings.Password, quoted[1 : len(quoted)-1]} {
		text = strings.ReplaceAll(text, form, "[redacted]")
	}
	return text
}

// says is the cluster's own words, fit for an error or a log line.
func (settings Settings) says(err error) string { return clip(settings.scrub(err.Error())) }

// clean is the error as it leaves this package. What it wraps can be asked for
// with errors.Is and errors.As, and not be unwrapped and printed.
func (settings Settings) clean(err error) error {
	if err == nil {
		return nil
	}
	text := err.Error()
	if scrubbed := settings.scrub(text); scrubbed != text {
		return &cleanError{text: scrubbed, cause: err}
	}
	return err
}

type cleanError struct {
	text  string
	cause error
}

func (err *cleanError) Error() string        { return err.text }
func (err *cleanError) Is(target error) bool { return errors.Is(err.cause, target) }
func (err *cleanError) As(target any) bool   { return errors.As(err.cause, target) }

// misconfigured marks a credential or a cluster that no other try makes better.
type misconfigured struct{ error }

func (err misconfigured) Unwrap() error { return err.error }

// IsLasting reports whether a failure comes again at every try until somebody
// changes the cluster, the credential, the workflow or the configuration.
func IsLasting(err error) bool {
	if errors.Is(err, kerr.UnknownTopicID) {
		// The topic was created again. It is there.
		return false
	}
	var record *RecordError
	var topic *TopicError
	var settings misconfigured
	var certificate *tls.CertificateVerificationError
	if errors.As(err, &record) || errors.As(err, &topic) || errors.As(err, &settings) || errors.As(err, &certificate) {
		return true
	}
	for _, lasting := range []error{
		safehttp.ErrBlocked, kerr.SaslAuthenticationFailed, kerr.UnsupportedSaslMechanism, kerr.IllegalSaslState,
		kerr.GroupAuthorizationFailed, kerr.TopicAuthorizationFailed, kerr.ClusterAuthorizationFailed,
		kerr.InvalidGroupID, kerr.InconsistentGroupProtocol,
	} {
		if errors.Is(err, lasting) {
			return true
		}
	}
	return false
}

// problem names what a failure is, for the editor. The errors made here say it
// themselves; the cluster's own are named by what Kafka calls them.
func problem(err error) triggerproblem.Code {
	if known := triggerproblem.Of(err); known != triggerproblem.Other {
		return known
	}
	for _, refused := range []error{kerr.SaslAuthenticationFailed, kerr.UnsupportedSaslMechanism, kerr.IllegalSaslState} {
		if errors.Is(err, refused) {
			return triggerproblem.LoginRefused
		}
	}
	for _, forbidden := range []error{kerr.GroupAuthorizationFailed, kerr.TopicAuthorizationFailed, kerr.ClusterAuthorizationFailed} {
		if errors.Is(err, forbidden) {
			return triggerproblem.NoAccess
		}
	}
	return triggerproblem.Other
}

// SettingsFrom reads the fields of a kafka credential. One saved without an ssl
// field connects with TLS, as the credential's form does.
func SettingsFrom(fields map[string]string) Settings {
	yes := func(key string) bool {
		switch strings.ToLower(strings.TrimSpace(fields[key])) {
		case "":
			return key == "ssl"
		case "true", "1", "yes", "on":
			return true
		}
		return false
	}
	settings := Settings{
		Brokers: fields["brokers"], ClientID: strings.TrimSpace(fields["clientId"]),
		TLS: yes("ssl"), InsecureCerts: yes("allowUnauthorizedCerts"),
		CA: fields["ca"], Cert: fields["cert"], Key: fields["key"],
	}
	if yes("authentication") {
		settings.Mechanism = strings.TrimSpace(fields["saslMechanism"])
		if settings.Mechanism == "" {
			settings.Mechanism = MechanismPlain
		}
		settings.User, settings.Password = fields["username"], fields["password"]
	}
	return settings
}

// ParseBrokers reads a credential's list of brokers into host:port pairs.
func ParseBrokers(list string) ([]string, error) {
	brokers := []string{}
	for _, entry := range strings.FieldsFunc(list, func(char rune) bool { return char == ',' || char == '\n' }) {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}
		host, port, err := net.SplitHostPort(entry)
		if err != nil {
			// No port: a name, an IPv4 address, or a bare or bracketed IPv6 one.
			host, port = strings.TrimSuffix(strings.TrimPrefix(entry, "["), "]"), defaultPort
			if strings.Contains(host, ":") && net.ParseIP(host) == nil {
				return nil, fmt.Errorf("kafka broker %q is not written as host:port", entry)
			}
		}
		if host == "" || strings.ContainsAny(host, "/ \t@") {
			return nil, fmt.Errorf("kafka broker %q is not written as host:port", entry)
		}
		number, err := strconv.Atoi(port)
		if err != nil || number < 1 || number > 65535 {
			return nil, fmt.Errorf("kafka broker %q: %q is not a port number between 1 and 65535", entry, port)
		}
		brokers = append(brokers, net.JoinHostPort(host, strconv.Itoa(number)))
	}
	if len(brokers) == 0 {
		return nil, errors.New("the kafka credential names no broker")
	}
	if len(brokers) > maxBrokers {
		return nil, fmt.Errorf("the kafka credential names %d brokers; %d are allowed, and a few are enough, since they name the rest", len(brokers), maxBrokers)
	}
	return brokers, nil
}

// Ping connects to the cluster, logs in and asks for nothing but its brokers.
func Ping(ctx context.Context, settings Settings) error {
	return settings.clean(ping(ctx, settings))
}

func ping(ctx context.Context, settings Settings) error {
	ctx, cancel := context.WithTimeout(ctx, setupTimeout)
	defer cancel()
	connected, err := open(ctx, settings, "", kgo.RequestTimeoutOverhead(5*time.Second))
	if err != nil {
		return err
	}
	defer connected.close()
	return connected.explain(connected.Ping(ctx))
}

// client is a franz-go client with what stands between it and the cluster.
type client struct {
	*kgo.Client
	guard    *guard
	gate     *gate
	expander *expander
}

// close ends a client that is in no group.
func (c *client) close() {
	c.Close()
	c.gate.purse.close()
}

// open makes a client that connects when it is first asked something. No answer
// waits for room in memory any more once ending is done. The topic is the one
// it consumes, if any.
func open(ending context.Context, settings Settings, topic string, options ...kgo.Opt) (*client, error) {
	guard, err := newGuard(settings)
	if err != nil {
		if !errors.Is(err, safehttp.ErrBlocked) {
			err = triggerproblem.As(triggerproblem.CredentialUnusable, err)
		}
		return nil, misconfigured{err}
	}
	limits := limitsFor(settings.MaxRecord)
	guard.gate = newGate(ending, limits, settings.Budget, topic, guard.refuse)
	clientID := settings.ClientID
	if clientID == "" {
		clientID = defaultClientID
	}
	base := []kgo.Opt{
		kgo.SeedBrokers(guard.seeds...),
		kgo.Dialer(guard.dial),
		kgo.ClientID(clientID),
		kgo.WithLogger(newLibraryLogger(settings.Logger, settings.scrub)),
		// A cluster may ask a client for numbers about itself. It gets none.
		kgo.DisableClientMetrics(),
		// How soon a partition added to a topic is seen; see timing.
		kgo.MetadataMaxAge(time.Minute),
	}
	base = append(base, limits.options()...)
	expander, err := newExpander(limits, guard.gate.purse.expandable, func() { guard.gate.generous.Store(true) })
	if err != nil {
		return nil, err
	}
	base = append(base, expander.options()...)
	switch settings.Mechanism {
	case "":
	case MechanismPlain:
		base = append(base, kgo.SASL(plain.Auth{User: settings.User, Pass: settings.Password}.AsMechanism()))
	case MechanismScramSHA256, MechanismScramSHA512:
		login := scram.Auth{User: settings.User, Pass: settings.Password}
		mechanism := sasl.Mechanism(login.AsSha256Mechanism())
		if settings.Mechanism == MechanismScramSHA512 {
			mechanism = login.AsSha512Mechanism()
		}
		base = append(base, kgo.SASL(mechanism))
	default:
		return nil, misconfigured{triggerproblem.As(triggerproblem.CredentialUnusable, fmt.Errorf("kafka SASL mechanism %q is not supported; plain, scram-sha-256 and scram-sha-512 are", settings.Mechanism))}
	}
	if settings.Mechanism != "" && settings.User == "" {
		return nil, misconfigured{triggerproblem.As(triggerproblem.CredentialUnusable, errors.New("the kafka credential logs in but names no user"))}
	}
	library, err := kgo.NewClient(append(base, options...)...)
	if err != nil {
		return nil, fmt.Errorf("kafka client: %w", err)
	}
	return &client{Client: library, guard: guard, gate: guard.gate, expander: expander}, nil
}

// explain turns the library's error into one a person can act on. A broker that
// could not be dialled is retried until the deadline, and the deadline says
// nothing about why.
func (c *client) explain(err error) error {
	if err == nil {
		return nil
	}
	if refused := c.guard.refused(); refused != nil {
		return refused
	}
	var leaderless *leaderlessError
	if errors.As(err, &leaderless) {
		return err
	}
	// Without the cluster's own words, which could repeat what it was sent.
	for _, refusal := range []error{kerr.SaslAuthenticationFailed, kerr.UnsupportedSaslMechanism, kerr.IllegalSaslState} {
		if errors.Is(err, refusal) {
			return fmt.Errorf("kafka login failed: the cluster refused the user, the password or the SASL mechanism: %w", refusal)
		}
	}
	if failure := c.guard.lastFailure(); failure != nil {
		return failure
	}
	var topic *TopicError
	var answer *kerr.Error
	if errors.As(err, &topic) || errors.As(err, &answer) {
		return err
	}
	err = fmt.Errorf("something listens at %s and does not answer as a Kafka broker does; check the port, and whether SSL is on as it expects: %w",
		clip(strings.Join(c.guard.seeds, ", ")), err)
	var hungUp *kgo.ErrFirstReadEOF
	if errors.As(err, &hungUp) && c.guard.settings.Mechanism == "" && strings.Contains(err.Error(), "SASL is required") {
		return triggerproblem.As(triggerproblem.LoginRefused, fmt.Errorf("the kafka cluster closed the connection at the first question, as one does that asks for a login; "+
			"turn on authentication in the credential: %w", err))
	}
	if errors.As(err, &hungUp) || strings.Contains(err.Error(), "tls alert record") {
		// What a broker that expects TLS does with a client without it. The
		// library recognises the alert, and exports no error for it.
		return triggerproblem.As(triggerproblem.TLS, err)
	}
	if known := triggerproblem.Of(err); known == triggerproblem.TLS || known == triggerproblem.Timeout {
		return err
	}
	return triggerproblem.As(triggerproblem.UnexpectedAnswer, err)
}

// guard is the dial every connection of one client goes through.
type guard struct {
	settings Settings
	seeds    []string
	tls      *tls.Config
	// gate reads the answers of every connection first.
	gate *gate

	mu   sync.Mutex
	open int
	// blocked is the first address the policy or the credential refused, or the
	// first answer this server does not take. The library would go on trying,
	// so it ends the client instead.
	blocked error
	// failing holds, for each broker, since when no dial to it succeeded.
	failing map[string]dialFailure
	last    error
	// onRefused hears of the first refusal, when it is set.
	onRefused func(error)
}

type dialFailure struct {
	since, latest time.Time
	err           error
}

func newGuard(settings Settings) (*guard, error) {
	seeds, err := ParseBrokers(settings.Brokers)
	if err != nil {
		return nil, err
	}
	g := &guard{settings: settings, seeds: seeds, failing: map[string]dialFailure{}}
	// The whole list, before anything is dialled: one broker outside the scope
	// would otherwise show only on the day the others are down.
	for _, seed := range seeds {
		host, port, _ := net.SplitHostPort(seed)
		if err := g.inScope(host, port); err != nil {
			return nil, err
		}
	}
	if settings.TLS {
		if g.tls, err = tlsConfig(settings); err != nil {
			return nil, err
		}
	}
	return g, nil
}

func tlsConfig(settings Settings) (*tls.Config, error) {
	config := &tls.Config{MinVersion: tls.VersionTLS12, InsecureSkipVerify: settings.InsecureCerts}
	if strings.TrimSpace(settings.CA) != "" {
		roots := x509.NewCertPool()
		if !roots.AppendCertsFromPEM([]byte(settings.CA)) {
			return nil, errors.New("the kafka credential's CA certificate holds no PEM certificate")
		}
		config.RootCAs = roots
	}
	if strings.TrimSpace(settings.Cert) != "" || strings.TrimSpace(settings.Key) != "" {
		pair, err := tls.X509KeyPair([]byte(settings.Cert), []byte(settings.Key))
		if err != nil {
			// The library's text is about the PEM's shape and never quotes it,
			// but a private key is not worth finding out otherwise.
			return nil, errors.New("the kafka credential's client certificate and private key are not a matching PEM pair")
		}
		config.Certificates = []tls.Certificate{pair}
	}
	return config, nil
}

// inScope is what can be said about a broker by its name: the credential's own
// scope, then the deployment's list of hosts.
func (g *guard) inScope(host, port string) error {
	if g.settings.AllowedHost != nil && !g.settings.AllowedHost(host) {
		return fmt.Errorf("%w: this credential is not allowed to reach the kafka broker %q", safehttp.ErrBlocked, host)
	}
	if len(g.settings.Policy.AllowedHosts) > 0 {
		probe := &url.URL{Scheme: "https", Host: net.JoinHostPort(host, port)}
		if err := g.settings.Policy.CheckURL(probe); err != nil {
			return fmt.Errorf("kafka broker %q is not allowed: %w", host, err)
		}
	}
	return nil
}

// dial connects to one broker, whether the credential names it or the cluster
// did. It resolves the name itself and dials an address it has checked, so there
// is no second lookup for the name to change its answer in.
func (g *guard) dial(ctx context.Context, _, address string) (net.Conn, error) {
	connection, err := g.connect(ctx, address)
	if err != nil && ended(ctx) {
		// The client is closing, or gave up waiting: nothing about the broker.
		return nil, err
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if err == nil {
		delete(g.failing, address)
		g.last = nil
		return connection, nil
	}
	if errors.Is(err, safehttp.ErrBlocked) {
		g.refuseLocked(err)
	}
	failure, known := g.failing[address]
	if !known {
		if len(g.failing) >= maxConnections {
			clear(g.failing)
		}
		failure.since = time.Now()
	}
	failure.latest, failure.err = time.Now(), err
	g.failing[address], g.last = failure, err
	return nil, err
}

// ended also counts a deadline that has passed: a dial can fail on it a moment
// before the context says so.
func ended(ctx context.Context) bool {
	deadline, limited := ctx.Deadline()
	return ctx.Err() != nil || (limited && !time.Now().Before(deadline))
}

// refuse ends the client for a reason that trying again does not change.
func (g *guard) refuse(err error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.refuseLocked(err)
}

func (g *guard) refuseLocked(err error) {
	if g.blocked != nil {
		return
	}
	g.blocked = err
	if g.onRefused != nil {
		g.onRefused(err)
	}
}

func (g *guard) connect(ctx context.Context, address string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return nil, fmt.Errorf("kafka broker %q is not written as host:port", clip(address))
	}
	name := fmt.Sprintf("kafka broker %q", clip(address))
	if !contains(g.seeds, address) {
		// The commonest mistake with Kafka, and invisible without this: the
		// address in the credential works, the ones the cluster hands out don't.
		name += ", an address the cluster advertises,"
	}
	if err := g.inScope(host, port); err != nil {
		return nil, fmt.Errorf("%s cannot be used: %w", name, err)
	}
	if !g.acquire() {
		return nil, fmt.Errorf("the kafka cluster asks for more than %d connections", maxConnections)
	}
	kept := false
	defer func() {
		if !kept {
			g.release()
		}
	}()
	dialling, cancel := context.WithTimeout(ctx, dialTimeout)
	defer cancel()
	addresses, err := g.lookup(dialling, host)
	if err != nil {
		return nil, fmt.Errorf("%s cannot be resolved: %w", name, err)
	}
	for _, ip := range addresses {
		if err := g.settings.Policy.CheckEndpointAddress(host, port, ip); err != nil {
			return nil, fmt.Errorf("%s resolved to %s: %w", name, ip, err)
		}
	}
	dialer := &net.Dialer{KeepAlive: 30 * time.Second}
	connection, err := dialFirst(dialling, addresses, port, dialer.DialContext)
	if err != nil {
		return nil, fmt.Errorf("%s cannot be reached: %w", name, err)
	}
	if g.tls != nil {
		config := g.tls.Clone()
		config.ServerName = host
		secured := tls.Client(connection, config)
		handshake, cancel := context.WithTimeout(ctx, handshakeTimeout)
		defer cancel()
		if err := secured.HandshakeContext(handshake); err != nil {
			_ = connection.Close()
			err = fmt.Errorf("the TLS handshake with %s failed: %w", name, err)
			if triggerproblem.Of(err) != triggerproblem.Timeout {
				// Also a broker that hangs up at it: one without TLS may.
				err = triggerproblem.As(triggerproblem.TLS, err)
			}
			return nil, err
		}
		connection = secured
	}
	kept = true
	return &gatedConn{Conn: &countedConn{Conn: connection, release: sync.OnceFunc(g.release)}, gate: g.gate}, nil
}

// dialFirst connects to the first address that answers. Each gets its share of
// the time that is left, so that one that drops packets leaves some for the rest.
func dialFirst(ctx context.Context, addresses []net.IP, port string, dial func(ctx context.Context, network, address string) (net.Conn, error)) (net.Conn, error) {
	firstErr := triggerproblem.As(triggerproblem.Unreachable, errors.New("the name resolved to no address"))
	for index, ip := range addresses {
		share := dialTimeout
		if deadline, set := ctx.Deadline(); set {
			share = max(time.Until(deadline)/time.Duration(len(addresses)-index), leastDial)
		}
		trying, cancel := context.WithTimeout(ctx, share)
		connection, err := dial(trying, "tcp", net.JoinHostPort(ip.String(), port))
		cancel()
		if err == nil {
			return connection, nil
		}
		if index == 0 {
			firstErr = err
		}
		if ctx.Err() != nil {
			break
		}
	}
	return nil, firstErr
}

func (g *guard) lookup(ctx context.Context, host string) ([]net.IP, error) {
	if g.settings.LookupIP != nil {
		return g.settings.LookupIP(ctx, host)
	}
	records, err := net.DefaultResolver.LookupIPAddr(ctx, host)
	if err != nil {
		return nil, err
	}
	addresses := make([]net.IP, 0, len(records))
	for _, record := range records {
		addresses = append(addresses, record.IP)
	}
	return addresses, nil
}

func (g *guard) acquire() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.open >= maxConnections {
		return false
	}
	g.open++
	return true
}

func (g *guard) release() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.open--
}

// refused is the first broker the policy or the credential forbids.
func (g *guard) refused() error {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.blocked
}

// lastFailure is why the latest dial failed, nil once one succeeded after it.
func (g *guard) lastFailure() error {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.last
}

// unreachable is a broker the client still wants and has not reached for longer
// than patience. One it stopped asking for left the cluster, and so has one that
// is not among brokers, the addresses the cluster gave last: it is down, and the
// library may go on trying it because the credential names it.
func (g *guard) unreachable(patience time.Duration, brokers map[string]bool) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	now := time.Now()
	for address, failure := range g.failing {
		if brokers[address] && now.Sub(failure.since) > patience && now.Sub(failure.latest) < patience/2 {
			return failure.err
		}
	}
	return nil
}

type countedConn struct {
	net.Conn
	release func()
}

func (connection *countedConn) Close() error {
	defer connection.release()
	return connection.Conn.Close()
}

func contains(list []string, entry string) bool {
	for _, candidate := range list {
		if strings.EqualFold(candidate, entry) {
			return true
		}
	}
	return false
}

// clip shortens a text the cluster chose before it goes into an error or a log.
func clip(text string) string {
	const limit = 300
	if len(text) <= limit {
		return text
	}
	return strings.ToValidUTF8(text[:limit], "") + "..."
}

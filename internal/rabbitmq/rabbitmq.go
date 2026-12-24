// Package rabbitmq consumes from a RabbitMQ queue over a dial the deployment's
// outbound policy guards.
//
// The protocol is spoken by github.com/rabbitmq/amqp091-go, RabbitMQ's own
// client. What this package adds is what that client leaves to its caller: the
// broker is a host a credential names, so it is dialled as internal/redisclient
// dials one, and it is not trusted with this process, so every frame it sends
// passes a guard before the client reads it (see guard). There is no reconnect:
// a connection that fails is over, and the next one is a new Dial through the
// same checks.
package rabbitmq

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"

	"github.com/kilaslab/kilas-flow/internal/safehttp"
	"github.com/kilaslab/kilas-flow/internal/triggerproblem"
)

const (
	defaultPort    = "5672"
	defaultTLSPort = "5671"

	dialTimeout = 10 * time.Second
	// openTimeout bounds the TLS handshake, the login and the subscription
	// together. RabbitMQ holds a refused login back for a second.
	openTimeout = 20 * time.Second
	// closeTimeout bounds the goodbye. The broker has read every
	// acknowledgement sent before it once it answers.
	closeTimeout = 5 * time.Second
	// heartbeat is asked of the broker, which then sends one twice as often.
	// silence is how long nothing at all may arrive, and how long a write may
	// take, before the broker is held to be gone.
	heartbeat = 10 * time.Second
	silence   = 30 * time.Second

	// name is all the broker is told about who connects, and firstName the
	// consumer a subscription begins with.
	name      = "kilasflow"
	firstName = name + "-first"

	// defaultLargest is the largest message that is read unless Settings say
	// otherwise.
	defaultLargest = 1 << 20
)

// Settings is one connection's target, login and limits.
type Settings struct {
	Host string
	// Port is 5672 when empty, and 5671 with TLS.
	Port     string
	User     string
	Password string
	// VHost is the virtual host, "/" when empty.
	VHost string
	// TLS connects with TLS from the first byte. CA holds PEM certificates to
	// trust instead of the system's, and InsecureCerts skips the check.
	TLS           bool
	CA            string
	InsecureCerts bool
	// Policy is the deployment's outbound policy.
	Policy safehttp.Policy
	// MaxMessageBytes is the largest message that is read, 1 MiB when zero.
	// A subscription ends at a larger one with a TooLargeError.
	MaxMessageBytes int64
	// Room is asked before a message is read, with its size, and may wait. What
	// it returns is called when the message was acknowledged or given back.
	Room func(ctx context.Context, bytes int64) (release func(), err error)
	// AllowedHost is the credential's own domain scope, nil when it has none.
	AllowedHost func(host string) bool
	// LookupIP resolves the host. Nil uses the system resolver; tests supply
	// their own.
	LookupIP func(ctx context.Context, host string) ([]net.IP, error)
}

// Connection is one open, authenticated connection.
type Connection struct {
	client *amqp.Connection
	guard  *guard
	vhost  string

	channel      *amqp.Channel
	subscription Subscription
	// stored counts the acknowledged messages.
	stored int
	// deliveries is closed when the subscription ends, and one of the other
	// three then says why.
	deliveries    <-chan amqp.Delivery
	broken        chan *amqp.Error
	channelBroken chan *amqp.Error
	cancelled     chan string
}

// TooLargeError is a message that is larger than Settings.MaxMessageBytes.
type TooLargeError struct {
	Size, Limit int64
}

func (err *TooLargeError) Error() string {
	return fmt.Sprintf("a message of %d bytes in the queue is larger than the %d bytes that are read", err.Size, err.Limit)
}

// lasting marks a failure that somebody has to do something about.
type lasting struct{ error }

func (failure lasting) Unwrap() error { return failure.error }

// IsLasting reports whether a failure comes again at every try until somebody
// changes the settings, the subscription or the broker.
func IsLasting(err error) bool {
	var marked lasting
	var tooLarge *TooLargeError
	var certificate *tls.CertificateVerificationError
	return errors.As(err, &marked) || errors.As(err, &tooLarge) || errors.As(err, &certificate) || errors.Is(err, safehttp.ErrBlocked)
}

// Dial checks the target, connects through the policy and logs in.
func Dial(ctx context.Context, settings Settings) (*Connection, error) {
	host, port, err := target(settings)
	if errors.Is(err, safehttp.ErrBlocked) {
		return nil, lasting{err}
	}
	if err != nil {
		return nil, lasting{triggerproblem.As(triggerproblem.CredentialUnusable, err)}
	}
	security, err := tlsConfig(host, settings)
	if err != nil {
		return nil, lasting{triggerproblem.As(triggerproblem.CredentialUnusable, err)}
	}
	plain, err := guardedDial(ctx, host, port, settings)
	if err != nil {
		return nil, err
	}
	// The client's calls know no context, so its end closes the socket.
	stop := context.AfterFunc(ctx, func() { _ = plain.Close() })
	defer stop()
	deadline := time.Now().Add(openTimeout)
	socket := plain
	if security != nil {
		secured := tls.Client(plain, security)
		_ = plain.SetDeadline(deadline)
		if err := secured.HandshakeContext(ctx); err != nil {
			_ = plain.Close()
			err = fmt.Errorf("the TLS handshake with %q failed: %w", host, err)
			if triggerproblem.Of(err) != triggerproblem.Timeout {
				// Also a server that hangs up at it: one without TLS may.
				err = triggerproblem.As(triggerproblem.TLS, err)
			}
			return nil, contextFirst(ctx, err)
		}
		socket = secured
	}
	vhost := settings.VHost
	if vhost == "" {
		vhost = "/"
	}
	guard := newGuard(socket, settings)
	_ = guard.SetDeadline(deadline)
	client, err := amqp.Open(guard, amqp.Config{
		SASL:       []amqp.Authentication{&amqp.PlainAuth{Username: settings.User, Password: settings.Password}},
		Vhost:      vhost,
		ChannelMax: maximumChannel,
		FrameSize:  maximumFrame,
		Heartbeat:  heartbeat,
		Locale:     "en_US",
		Properties: amqp.Table{"product": name, "platform": "Go", "connection_name": name},
	})
	connection := &Connection{client: client, guard: guard, vhost: vhost}
	if err != nil {
		connection.abandon()
		return nil, contextFirst(ctx, connection.explain(err))
	}
	return connection, nil
}

// Subscription is what to consume.
type Subscription struct {
	Queue string
	// Prefetch is how many messages the broker hands over before the first of
	// them is acknowledged. It hands over one at a time until as many were.
	Prefetch int
	// Create declares a durable queue if there is none of that name. One that
	// exists is used as it is, whatever its settings.
	Create bool
}

// Subscribe starts the delivery of messages, which Next then returns. It is
// called once.
func (connection *Connection) Subscribe(ctx context.Context, subscription Subscription) error {
	stop := context.AfterFunc(ctx, connection.guard.abort)
	defer stop()
	if err := connection.subscribe(subscription); err != nil {
		return contextFirst(ctx, err)
	}
	connection.guard.settled()
	return ctx.Err()
}

func (connection *Connection) subscribe(subscription Subscription) error {
	if err := connection.openChannel(); err != nil {
		return err
	}
	if subscription.Create {
		connection.guard.ask(queueDeclareOK)
		if _, err := connection.channel.QueueDeclarePassive(subscription.Queue, true, false, false, false, nil); isCode(err, amqp.NotFound) {
			// That closed the channel, and the answer asked for is still open.
			if err := connection.openChannel(); err != nil {
				return err
			}
			if _, err := connection.channel.QueueDeclare(subscription.Queue, true, false, false, false, nil); err != nil {
				return fmt.Errorf("the queue %q could not be created: %w", subscription.Queue, connection.explain(err))
			}
		} else if err != nil {
			return fmt.Errorf("the queue %q could not be looked up: %w", subscription.Queue, connection.explain(err))
		}
	}
	connection.subscription = subscription
	connection.guard.expect(1)
	connection.guard.ask(basicQosOK, basicConsumeOK)
	if err := connection.channel.Qos(1, 0, false); err != nil {
		return fmt.Errorf("the broker refused to limit its deliveries: %w", connection.explain(err))
	}
	connection.broken = connection.client.NotifyClose(make(chan *amqp.Error, 1))
	connection.channelBroken = connection.channel.NotifyClose(make(chan *amqp.Error, 1))
	connection.cancelled = connection.channel.NotifyCancel(make(chan string, 1))
	deliveries, err := connection.channel.Consume(subscription.Queue, firstName, false, false, false, false, nil)
	// The same code says that the server that has the queue is down.
	if isCode(err, amqp.NotFound) && !strings.Contains(err.Error(), " is down or inaccessible") {
		return lasting{triggerproblem.As(triggerproblem.NotFound, fmt.Errorf("the queue %q does not exist in the virtual host %q", subscription.Queue, connection.vhost))}
	}
	if err != nil {
		return fmt.Errorf("the queue %q could not be consumed: %w", subscription.Queue, connection.explain(err))
	}
	connection.deliveries = deliveries
	return nil
}

// widen goes over from one message at a time to Prefetch of them. It is called
// once so many were stored, before the last of them is acknowledged.
//
// A connection that ends returns all it was handed, and a quorum queue drops a
// message that was returned too often. So whatever ends one subscription after
// the other, a message that cannot be stored or a server that dies, returns no
// more than the message it is about; and the others only after the queue moved
// on by as many as are returned with them.
//
// RabbitMQ fixes how many a consumer may have when it starts, so this is
// another consumer. It comes before the first one goes, because a queue can be
// made to be deleted with its last consumer. The first one gets nothing more
// meanwhile: it has a message that is not acknowledged. So all that the second
// one gets is behind that message, and in order.
func (connection *Connection) widen() error {
	// The answer comes at once, with no message that could wait in front of it.
	connection.guard.ask(basicQosOK)
	_ = connection.guard.SetDeadline(time.Now().Add(openTimeout))
	defer connection.guard.settled()
	if err := connection.channel.Qos(connection.subscription.Prefetch, 0, false); err != nil {
		return fmt.Errorf("take more messages ahead: %w", connection.explain(err))
	}
	connection.guard.expect(connection.subscription.Prefetch + 1)
	deliveries, err := connection.channel.Consume(connection.subscription.Queue, name, false, false, false, true, nil)
	if err == nil {
		connection.deliveries = deliveries
		err = connection.channel.Cancel(firstName, true)
	}
	if err != nil {
		return fmt.Errorf("take more messages ahead: %w", connection.explain(err))
	}
	return nil
}

func (connection *Connection) openChannel() error {
	connection.guard.ask(channelOpenOK)
	channel, err := connection.client.Channel()
	if err != nil {
		return fmt.Errorf("open a channel: %w", connection.explain(err))
	}
	connection.channel = channel
	return nil
}

// Next waits for a message. It returns ctx's error once ctx ends, and
// otherwise fails only when the subscription is over.
func (connection *Connection) Next(ctx context.Context) (amqp.Delivery, error) {
	if err := ctx.Err(); err != nil {
		return amqp.Delivery{}, err
	}
	// What was received before the connection was lost comes again, and could
	// not be acknowledged any more.
	if connection.client.IsClosed() {
		return amqp.Delivery{}, connection.over()
	}
	look := time.NewTicker(silence)
	defer look.Stop()
	for {
		select {
		case <-ctx.Done():
			return amqp.Delivery{}, ctx.Err()
		case <-connection.guard.stopped:
			return amqp.Delivery{}, connection.guard.refusal()
		case delivery, open := <-connection.deliveries:
			if !open {
				return amqp.Delivery{}, connection.over()
			}
			delivery.ConsumerTag = name
			return delivery, nil
		case now := <-look.C:
			if connection.guard.unclaimed(now.Add(-silence)) {
				return amqp.Delivery{}, errors.New("the broker sent a message for a subscription nobody has")
			}
		}
	}
}

// Ack takes a message off the queue. Messages are acknowledged in the order
// Next returned them.
func (connection *Connection) Ack(delivery amqp.Delivery) error {
	connection.stored++
	var widened error
	if connection.stored == connection.subscription.Prefetch && connection.stored > 1 {
		widened = connection.widen()
	}
	connection.guard.release()
	if err := connection.channel.Ack(delivery.DeliveryTag, false); err != nil {
		return fmt.Errorf("acknowledge a message: %w", connection.explain(err))
	}
	return widened
}

// over says why a subscription ended by itself.
func (connection *Connection) over() error {
	var reason *amqp.Error
	select {
	case reason = <-connection.channelBroken:
	default:
	}
	if reason == nil {
		select {
		case reason = <-connection.broken:
		default:
		}
	}
	if reason == nil {
		select {
		case _, ended := <-connection.cancelled:
			if ended {
				return triggerproblem.As(triggerproblem.NotFound, errors.New("the broker ended the subscription; the queue was deleted or moved"))
			}
		default:
		}
		return connection.explain(amqp.ErrClosed)
	}
	return connection.explain(reason)
}

// Close leaves the broker in order: everything acknowledged before has been
// read by it once Close returns, unless it stopped answering. Messages that
// were not acknowledged go back to the queue.
func (connection *Connection) Close() {
	connection.guard.drain()
	left := make(chan struct{})
	go func() {
		defer close(left)
		_ = connection.client.CloseDeadline(time.Now().Add(closeTimeout))
	}()
	patience := time.NewTimer(closeTimeout + time.Second)
	defer patience.Stop()
	select {
	case <-left:
	case <-patience.C:
		// No deadline ends a client whose reader waits for something else. The
		// next heartbeat it cannot write does.
	}
	connection.guard.abort()
}

// abandon ends a connection whose handshake failed. The client keeps its reader
// until something it sends fails, so it is given something to send.
func (connection *Connection) abandon() {
	connection.guard.abort()
	if connection.client != nil {
		go func() { _ = connection.client.Close() }()
	}
}

// explain turns the client's errors into what somebody can act on. The guard
// knows better than the client why it ended a connection.
func (connection *Connection) explain(err error) error {
	if refused := connection.guard.refusal(); refused != nil {
		return refused
	}
	var answered *amqp.Error
	if !errors.As(err, &answered) {
		return err
	}
	switch {
	case errors.Is(answered, amqp.ErrCredentials):
		return lasting{triggerproblem.As(triggerproblem.LoginRefused, errors.New("the broker refused the user or the password"))}
	case answered.Code == amqp.NotAllowed || errors.Is(answered, amqp.ErrVhost):
		refused := fmt.Errorf("the broker does not let this user into the virtual host %q: %s", connection.vhost, said(answered))
		// The same code says that there are too many connections, or that the
		// virtual host is not up.
		if strings.Contains(answered.Reason, "is reached") || strings.Contains(answered.Reason, " is down") {
			return triggerproblem.As(triggerproblem.ServiceError, refused)
		}
		if strings.Contains(answered.Reason, " not found") {
			return lasting{triggerproblem.As(triggerproblem.NotFound, refused)}
		}
		return lasting{triggerproblem.As(triggerproblem.NoAccess, refused)}
	case answered.Code == amqp.AccessRefused:
		refused := fmt.Errorf("the broker denies this user access: %s", said(answered))
		if strings.Contains(answered.Reason, "in exclusive use") {
			return refused
		}
		return lasting{triggerproblem.As(triggerproblem.NoAccess, refused)}
	case errors.Is(answered, amqp.ErrClosed), answered.Code == amqp.FrameError && !answered.Server:
		return triggerproblem.As(triggerproblem.Unreachable, fmt.Errorf("the connection to the broker was lost (%s)", said(answered)))
	}
	return triggerproblem.As(triggerproblem.ServiceError, fmt.Errorf("the broker ended the connection: %s", said(answered)))
}

// said is the broker's own reason, bounded and quoted: it is the text of a
// server a workspace chose, and ends up in this server's log.
func said(answered *amqp.Error) string {
	const longest = 300
	reason := answered.Reason
	if len(reason) > longest {
		reason = reason[:longest]
	}
	return strconv.QuoteToASCII(reason)
}

func isCode(err error, code int) bool {
	var answered *amqp.Error
	return errors.As(err, &answered) && answered.Code == code
}

// contextFirst answers with the context's error once it ended, which is why
// anything else failed.
func contextFirst(ctx context.Context, err error) error {
	if ended := ctx.Err(); ended != nil {
		return ended
	}
	return err
}

// target reads and checks the credential's host and port before anything
// dials: the credential's own scope first, then the deployment's host
// allowlist, as internal/redisclient does.
func target(settings Settings) (string, string, error) {
	host := strings.TrimSpace(settings.Host)
	if host == "" {
		return "", "", errors.New("the RabbitMQ credential names no host")
	}
	if strings.ContainsAny(host, "/@") {
		return "", "", errors.New("the RabbitMQ credential's host is a host name alone, without amqp:// and without a login")
	}
	port := strings.TrimSpace(settings.Port)
	if port == "" {
		port = defaultPort
		if settings.TLS {
			port = defaultTLSPort
		}
	}
	number, err := strconv.Atoi(port)
	if err != nil || number < 1 || number > 65535 {
		return "", "", fmt.Errorf("RabbitMQ port %q is not a port number between 1 and 65535", port)
	}
	port = strconv.Itoa(number)
	if settings.AllowedHost != nil && !settings.AllowedHost(host) {
		return "", "", fmt.Errorf("%w: this credential is not allowed to reach the RabbitMQ host %q", safehttp.ErrBlocked, host)
	}
	if len(settings.Policy.AllowedHosts) > 0 {
		probe := &url.URL{Scheme: "https", Host: net.JoinHostPort(host, port)}
		if err := settings.Policy.CheckURL(probe); err != nil {
			return "", "", fmt.Errorf("RabbitMQ host %q is not allowed: %w", host, err)
		}
	}
	return host, port, nil
}

func tlsConfig(host string, settings Settings) (*tls.Config, error) {
	if !settings.TLS {
		return nil, nil
	}
	config := &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12, InsecureSkipVerify: settings.InsecureCerts}
	if authority := strings.TrimSpace(settings.CA); authority != "" {
		config.RootCAs = x509.NewCertPool()
		if !config.RootCAs.AppendCertsFromPEM([]byte(authority)) {
			return nil, errors.New("the RabbitMQ credential's CA certificate is not a PEM certificate")
		}
	}
	return config, nil
}

// guardedDial resolves the host at the moment of dialling, refuses when any
// address it resolved to is one the policy forbids, and dials a checked
// address rather than the name, so an answer that changes afterwards changes
// nothing.
func guardedDial(ctx context.Context, host, port string, settings Settings) (net.Conn, error) {
	resolveCtx, cancel := context.WithTimeout(ctx, dialTimeout)
	addresses, err := lookupIPs(resolveCtx, settings, host)
	cancel()
	if err != nil {
		return nil, fmt.Errorf("resolve the RabbitMQ host %q: %w", host, err)
	}
	if len(addresses) == 0 {
		return nil, triggerproblem.As(triggerproblem.Unreachable, fmt.Errorf("the RabbitMQ host %q resolved to no addresses", host))
	}
	for _, address := range addresses {
		if err := settings.Policy.CheckEndpointAddress(host, port, address); err != nil {
			return nil, fmt.Errorf("the RabbitMQ host %q resolved to %s: %w", host, address, err)
		}
	}
	dialer := &net.Dialer{Timeout: dialTimeout, KeepAlive: 30 * time.Second}
	var firstErr error
	for _, address := range addresses {
		connection, err := dialer.DialContext(ctx, "tcp", net.JoinHostPort(address.String(), port))
		if err == nil {
			return connection, nil
		}
		if firstErr == nil {
			firstErr = err
		}
	}
	return nil, contextFirst(ctx, fmt.Errorf("connect to the RabbitMQ host %q: %w", host, firstErr))
}

func lookupIPs(ctx context.Context, settings Settings, host string) ([]net.IP, error) {
	if settings.LookupIP != nil {
		return settings.LookupIP(ctx, host)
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

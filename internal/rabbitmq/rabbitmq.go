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

	// name is all the broker is told about who connects.
	name = "kilasflow"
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
	// Policy is the deployment's outbound policy. Its MaxResponseBytes is the
	// largest message that is read.
	Policy safehttp.Policy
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

	channel *amqp.Channel
	// deliveries is closed when the subscription ends, and one of the other
	// three then says why.
	deliveries    <-chan amqp.Delivery
	broken        chan *amqp.Error
	channelBroken chan *amqp.Error
	cancelled     chan string
}

// Dial checks the target, connects through the policy and logs in.
func Dial(ctx context.Context, settings Settings) (*Connection, error) {
	host, port, err := target(settings)
	if err != nil {
		return nil, err
	}
	security, err := tlsConfig(host, settings)
	if err != nil {
		return nil, err
	}
	socket, err := guardedDial(ctx, host, port, settings)
	if err != nil {
		return nil, err
	}
	// The client's calls know no context, so its end closes the socket.
	stop := context.AfterFunc(ctx, func() { _ = socket.Close() })
	defer stop()
	deadline := time.Now().Add(openTimeout)
	if security != nil {
		secured := tls.Client(socket, security)
		_ = socket.SetDeadline(deadline)
		if err := secured.HandshakeContext(ctx); err != nil {
			_ = socket.Close()
			return nil, contextFirst(ctx, fmt.Errorf("the TLS handshake with %q failed: %w", host, err))
		}
		socket = secured
	}
	vhost := settings.VHost
	if vhost == "" {
		vhost = "/"
	}
	guard := newGuard(socket, settings.Policy)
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
	// them is acknowledged.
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
	connection.guard.expect(subscription.Prefetch)
	connection.guard.ask(basicQosOK, basicConsumeOK)
	if err := connection.channel.Qos(subscription.Prefetch, 0, false); err != nil {
		return fmt.Errorf("the broker refused to limit its deliveries: %w", connection.explain(err))
	}
	connection.broken = connection.client.NotifyClose(make(chan *amqp.Error, 1))
	connection.channelBroken = connection.channel.NotifyClose(make(chan *amqp.Error, 1))
	connection.cancelled = connection.channel.NotifyCancel(make(chan string, 1))
	deliveries, err := connection.channel.Consume(subscription.Queue, name, false, false, false, false, nil)
	if isCode(err, amqp.NotFound) {
		return fmt.Errorf("the queue %q does not exist in the virtual host %q", subscription.Queue, connection.vhost)
	}
	if err != nil {
		return fmt.Errorf("the queue %q could not be consumed: %w", subscription.Queue, connection.explain(err))
	}
	connection.deliveries = deliveries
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
	select {
	case <-ctx.Done():
		return amqp.Delivery{}, ctx.Err()
	case <-connection.guard.tooLarge:
		return amqp.Delivery{}, connection.guard.refusal()
	case delivery, open := <-connection.deliveries:
		if !open {
			return amqp.Delivery{}, connection.over()
		}
		return delivery, nil
	}
}

// Ack takes a message off the queue. Messages are acknowledged in the order
// Next returned them.
func (connection *Connection) Ack(delivery amqp.Delivery) error {
	connection.guard.release()
	if err := connection.channel.Ack(delivery.DeliveryTag, false); err != nil {
		return fmt.Errorf("acknowledge a message: %w", connection.explain(err))
	}
	return nil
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
				return errors.New("the broker ended the subscription; the queue was deleted or moved")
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
		return errors.New("the broker refused the user or the password")
	case answered.Code == amqp.NotAllowed || errors.Is(answered, amqp.ErrVhost):
		return fmt.Errorf("the broker does not let this user into the virtual host %q: %s", connection.vhost, said(answered))
	case answered.Code == amqp.AccessRefused:
		return fmt.Errorf("the broker denies this user access: %s", said(answered))
	case errors.Is(answered, amqp.ErrClosed), answered.Code == amqp.FrameError && !answered.Server:
		return fmt.Errorf("the connection to the broker was lost (%s)", said(answered))
	}
	return fmt.Errorf("the broker ended the connection: %s", said(answered))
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
		return nil, fmt.Errorf("the RabbitMQ host %q resolved to no addresses", host)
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

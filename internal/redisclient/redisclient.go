// Package redisclient speaks the small part of the Redis protocol a workflow
// node needs, over a dial the deployment's outbound policy guards, with no
// dependency beyond the standard library.
//
// The guarded dial is the point of the package's shape, exactly as it is for
// internal/mail and internal/sqlnode: a Redis server is a TCP host a
// credential names, not a URL an HTTP client checks, and a Redis on the
// internal network is among the most valuable things a request forgery can
// reach. Every connection this package opens goes through Dial, Dial resolves
// the host itself, refuses every address the policy forbids, and connects to
// a checked address rather than to the name. There is no reconnect: a
// connection that fails is closed for good, and the next one is a new Dial
// through the same checks. A Pool may keep one that works for the next node
// run of the same tenant and login.
//
// The client is deliberately small: one command, one reply, RESP2 only. Each
// command runs under a deadline and under the caller's context, and each
// reply is read under a byte budget, so a slow server cannot hold a run open
// and a large key cannot be pulled whole into memory.
package redisclient

import (
	"bufio"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/kilaslab/kilas-flow/internal/safehttp"
)

const (
	defaultPort           = "6379"
	dialTimeout           = 10 * time.Second
	defaultCommandTimeout = 30 * time.Second
	// maxLineBytes bounds one protocol line: a status, an error, a length.
	maxLineBytes = 64 << 10
	// maxReplyDepth bounds how deeply arrays may nest. Nothing this client
	// sends is answered with more than two levels.
	maxReplyDepth = 8
)

// ErrReplyTooLarge reports a reply that would not fit the byte budget. The
// connection is closed when it happens: the rest of the reply is unread.
var ErrReplyTooLarge = errors.New("the redis reply is larger than this server reads")

// ServerError is an error the Redis server answered a command with. The
// connection is still usable after one.
type ServerError struct {
	Message string
}

func (err *ServerError) Error() string { return "redis answered: " + err.Message }

// Settings is one connection's target, login and limits.
type Settings struct {
	Host string
	Port string
	// Database is the database number as the credential stores it. Empty
	// and "0" both mean the default database.
	Database string
	User     string
	Password string
	// TLS connects with TLS from the first byte. InsecureCerts skips the
	// certificate check, for a self-signed server the operator runs.
	TLS           bool
	InsecureCerts bool
	// Policy is the deployment's outbound policy. The zero value refuses
	// every loopback, private and link-local address.
	Policy safehttp.Policy
	// AllowedHost is the credential's own domain scope, nil when it has none.
	AllowedHost func(host string) bool
	// MaxReplyBytes bounds one reply. Zero uses the policy's response bound,
	// and the default policy's when that is unset too.
	MaxReplyBytes int64
	// CommandTimeout bounds one command and its reply. Zero uses 30 seconds.
	CommandTimeout time.Duration
	// LookupIP resolves the host. Nil uses the system resolver; tests supply
	// their own, so a name resolving to a private address is refused without
	// needing DNS.
	LookupIP func(ctx context.Context, host string) ([]net.IP, error)
}

// Client is one open, authenticated connection.
type Client struct {
	connection net.Conn
	reader     *bufio.Reader
	timeout    time.Duration
	maxReply   int64
	// broken is set once the stream can no longer be trusted: a failed read
	// or write, a cancelled command, a reply over the budget.
	broken bool
	// unfit is set by an answer about the server itself, such as a primary
	// that became a replica: another connection may reach another server.
	unfit bool

	// pool is where Close puts the connection back, and key what it may be
	// reused for. Both are unset for a connection Close ends.
	pool   *Pool
	key    poolKey
	opened time.Time
}

// Dial checks the target, connects through the guard, and logs in.
func Dial(ctx context.Context, settings Settings) (*Client, error) {
	host, port, err := target(settings)
	if err != nil {
		return nil, err
	}
	connection, err := guardedDial(ctx, host, port, settings)
	if err != nil {
		return nil, err
	}
	if settings.TLS {
		secured := tls.Client(connection, &tls.Config{ServerName: host, InsecureSkipVerify: settings.InsecureCerts})
		handshakeCtx, cancel := context.WithTimeout(ctx, dialTimeout)
		err := secured.HandshakeContext(handshakeCtx)
		cancel()
		if err != nil {
			_ = connection.Close()
			return nil, fmt.Errorf("redis TLS handshake with %q failed: %w", host, err)
		}
		connection = secured
	}
	client := &Client{
		connection: connection,
		reader:     bufio.NewReaderSize(connection, maxLineBytes),
		timeout:    settings.CommandTimeout,
		maxReply:   settings.MaxReplyBytes,
	}
	if client.timeout <= 0 {
		client.timeout = defaultCommandTimeout
	}
	if client.maxReply <= 0 {
		client.maxReply = settings.Policy.MaxResponseBytes
	}
	if client.maxReply <= 0 {
		client.maxReply = safehttp.DefaultPolicy().MaxResponseBytes
	}
	if err := client.login(ctx, settings); err != nil {
		client.disconnect()
		return nil, err
	}
	return client, nil
}

// login authenticates and selects the database. The messages name the step
// and the server's own answer, never the password.
func (client *Client) login(ctx context.Context, settings Settings) error {
	if settings.Password != "" || settings.User != "" {
		arguments := []string{"AUTH"}
		if settings.User != "" {
			arguments = append(arguments, settings.User)
		}
		arguments = append(arguments, settings.Password)
		if _, err := client.Do(ctx, arguments...); err != nil {
			return fmt.Errorf("redis login failed: %w", err)
		}
	}
	database := strings.TrimSpace(settings.Database)
	if database == "" || database == "0" {
		return nil
	}
	if number, err := strconv.Atoi(database); err != nil || number < 0 {
		return fmt.Errorf("redis database %q is not a database number", database)
	}
	if _, err := client.Do(ctx, "SELECT", database); err != nil {
		return fmt.Errorf("redis database %s could not be selected: %w", database, err)
	}
	return nil
}

// aboutTheServer reports an answer that says this server, or this login, is no
// longer the one to use, and not that the command was wrong.
func aboutTheServer(message string) bool {
	for _, prefix := range []string{"READONLY", "LOADING", "MASTERDOWN", "NOAUTH", "WRONGPASS", "NOPERM", "CLUSTERDOWN"} {
		if strings.HasPrefix(message, prefix) {
			return true
		}
	}
	return false
}

// Close ends the caller's use of the connection. One that came from a Pool and
// still works goes back to it; any other is closed. The client must not be
// used afterwards, whichever it was.
func (client *Client) Close() {
	if client == nil || client.connection == nil {
		return
	}
	if pool := client.pool; pool != nil {
		defer pool.sharing.Leave(client.key)
	}
	// Bytes still waiting are an answer nobody asked for, and the next run
	// would take them for its own.
	if client.pool != nil && !client.broken && !client.unfit && client.reader.Buffered() == 0 {
		returned := *client
		client.broken, client.connection, client.pool = true, nil, nil
		if !returned.pool.give(&returned) {
			returned.disconnect()
		}
		return
	}
	client.pool = nil
	client.disconnect()
}

// disconnect closes the connection for good.
func (client *Client) disconnect() {
	if client.connection == nil {
		return
	}
	client.broken = true
	_ = client.connection.Close()
}

// Do sends one command and reads its reply.
//
// A reply is nil, a string, an int64, or a []any of those. An error the
// server answered with is a *ServerError and leaves the connection usable;
// any other error closes it.
func (client *Client) Do(ctx context.Context, arguments ...string) (any, error) {
	if client.broken {
		return nil, errors.New("the redis connection is closed")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	deadline := time.Now().Add(client.timeout)
	if contextDeadline, has := ctx.Deadline(); has && contextDeadline.Before(deadline) {
		deadline = contextDeadline
	}
	_ = client.connection.SetDeadline(deadline)
	// A cancelled context has no deadline to wait for: expiring the socket
	// is what wakes a read that is blocked on a silent server.
	stop := context.AfterFunc(ctx, func() { _ = client.connection.SetDeadline(time.Unix(1, 0)) })

	reply, err := client.exchange(arguments)
	if !stop() {
		// The context ended while the command ran. Whatever was read, the
		// socket's deadline is now in the past and the caller is leaving.
		client.disconnect()
		if err == nil {
			err = ctx.Err()
		}
	}
	if err == nil {
		return reply, nil
	}
	var answered *ServerError
	if errors.As(err, &answered) && !client.broken {
		client.unfit = client.unfit || aboutTheServer(answered.Message)
		return nil, err
	}
	client.disconnect()
	if contextErr := ctx.Err(); contextErr != nil {
		return nil, contextErr
	}
	var network net.Error
	if errors.As(err, &network) && network.Timeout() {
		return nil, fmt.Errorf("redis did not answer %s within %s", arguments[0], client.timeout)
	}
	return nil, fmt.Errorf("redis %s failed: %w", arguments[0], err)
}

func (client *Client) exchange(arguments []string) (any, error) {
	var request []byte
	request = append(request, '*')
	request = strconv.AppendInt(request, int64(len(arguments)), 10)
	request = append(request, '\r', '\n')
	for _, argument := range arguments {
		request = append(request, '$')
		request = strconv.AppendInt(request, int64(len(argument)), 10)
		request = append(request, '\r', '\n')
		request = append(request, argument...)
		request = append(request, '\r', '\n')
	}
	if _, err := client.connection.Write(request); err != nil {
		return nil, err
	}
	budget := client.maxReply
	return client.readReply(&budget, 0)
}

// readReply reads one RESP2 value, charging every byte it keeps to budget.
func (client *Client) readReply(budget *int64, depth int) (any, error) {
	if depth > maxReplyDepth {
		return nil, errors.New("the redis reply nests deeper than this server reads")
	}
	line, err := client.readLine(budget)
	if err != nil {
		return nil, err
	}
	if len(line) == 0 {
		return nil, errors.New("redis sent an empty reply line")
	}
	kind, rest := line[0], string(line[1:])
	switch kind {
	case '+':
		return rest, nil
	case '-':
		return nil, &ServerError{Message: rest}
	case ':':
		number, err := strconv.ParseInt(rest, 10, 64)
		if err != nil {
			return nil, fmt.Errorf("redis sent an integer this server cannot read: %q", rest)
		}
		return number, nil
	case '$':
		length, err := strconv.ParseInt(rest, 10, 64)
		if err != nil || length < -1 {
			return nil, fmt.Errorf("redis sent a string length this server cannot read: %q", rest)
		}
		if length == -1 {
			return nil, nil
		}
		if length+2 > *budget {
			return nil, ErrReplyTooLarge
		}
		*budget -= length + 2
		contents := make([]byte, length+2)
		if _, err := io.ReadFull(client.reader, contents); err != nil {
			return nil, err
		}
		return string(contents[:length]), nil
	case '*':
		count, err := strconv.ParseInt(rest, 10, 64)
		if err != nil || count < -1 {
			return nil, fmt.Errorf("redis sent an array length this server cannot read: %q", rest)
		}
		if count == -1 {
			return nil, nil
		}
		// Every element costs at least its own line, so a count the budget
		// cannot cover is refused before anything is allocated for it.
		if count*3 > *budget {
			return nil, ErrReplyTooLarge
		}
		values := make([]any, 0, min(count, 1024))
		// An error inside an array is still read to the end of the array, so
		// the stream stays aligned for the next command.
		var nested *ServerError
		for range count {
			value, err := client.readReply(budget, depth+1)
			if err != nil {
				if !errors.As(err, &nested) {
					return nil, err
				}
				continue
			}
			values = append(values, value)
		}
		if nested != nil {
			return nil, nested
		}
		return values, nil
	default:
		return nil, fmt.Errorf("redis sent a reply of a kind this server does not read (%q)", string(kind))
	}
}

// readLine reads one CRLF-terminated protocol line, without the terminator.
func (client *Client) readLine(budget *int64) ([]byte, error) {
	line, err := client.reader.ReadSlice('\n')
	if errors.Is(err, bufio.ErrBufferFull) {
		return nil, ErrReplyTooLarge
	}
	if err != nil {
		return nil, err
	}
	if int64(len(line)) > *budget {
		return nil, ErrReplyTooLarge
	}
	*budget -= int64(len(line))
	if len(line) < 2 || line[len(line)-2] != '\r' {
		return nil, errors.New("redis sent a line this server cannot read")
	}
	return line[:len(line)-2], nil
}

// target reads and checks the credential's host and port before anything
// dials: the credential's own scope first, then the deployment's host
// allowlist. Both are the checks internal/sqlnode applies to a database host.
func target(settings Settings) (string, string, error) {
	host := strings.TrimSpace(settings.Host)
	if host == "" {
		return "", "", errors.New("the redis credential names no host")
	}
	port := strings.TrimSpace(settings.Port)
	if port == "" {
		port = defaultPort
	}
	number, err := strconv.Atoi(port)
	if err != nil || number < 1 || number > 65535 {
		return "", "", fmt.Errorf("redis port %q is not a port number between 1 and 65535", port)
	}
	port = strconv.Itoa(number)
	if settings.AllowedHost != nil && !settings.AllowedHost(host) {
		return "", "", fmt.Errorf("%w: this credential is not allowed to reach the redis host %q", safehttp.ErrBlocked, host)
	}
	if len(settings.Policy.AllowedHosts) > 0 {
		probe := &url.URL{Scheme: "https", Host: net.JoinHostPort(host, port)}
		if err := settings.Policy.CheckURL(probe); err != nil {
			return "", "", fmt.Errorf("redis host %q is not allowed: %w", host, err)
		}
	}
	return host, port, nil
}

// guardedDial is the control: it resolves the host at the moment of dialling,
// refuses when any address it resolved to is one the policy forbids, and
// dials a checked address rather than the hostname. The check and the socket
// use the same lookup's answer, so a name that changes its answer between two
// lookups has no second lookup to change it for.
func guardedDial(ctx context.Context, host, port string, settings Settings) (net.Conn, error) {
	resolveCtx, cancel := context.WithTimeout(ctx, dialTimeout)
	addresses, err := lookupIPs(resolveCtx, settings, host)
	cancel()
	if err != nil {
		return nil, fmt.Errorf("resolve redis host %q: %w", host, err)
	}
	if len(addresses) == 0 {
		return nil, fmt.Errorf("redis host %q resolved to no addresses", host)
	}
	for _, address := range addresses {
		if err := settings.Policy.CheckEndpointAddress(host, port, address); err != nil {
			return nil, fmt.Errorf("redis host %q resolved to %s: %w", host, address, err)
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
	return nil, fmt.Errorf("connect to redis host %q: %w", host, firstErr)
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

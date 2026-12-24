// Package mail speaks the two protocols an email node needs — SMTP for
// sending, IMAP4rev1 for reading — over dials the deployment's outbound
// policy guards, with no dependency beyond the standard library.
//
// The guarded dial is the point of the package's shape: a mail server is a
// TCP host a credential names, not a URL an HTTP client checks, so the same
// resolve-then-check-then-dial discipline internal/sqlnode applies to a
// database host is applied here. Without it, an email node would be a
// credential-shaped hole into the internal network: the host field of an SMTP
// credential is workflow-editable, and the policy that refuses a workflow
// calling 10.0.0.1 over HTTP has to refuse it dialling 10.0.0.1 over SMTP
// too.
//
// The IMAP client is deliberately small: login, select, UID search, UID fetch
// of one message, flag store and logout — the operations a polling trigger
// with a UID watermark needs, and nothing that could run arbitrary commands.
package mail

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/kilaslab/kilas-flow/internal/safehttp"
	"github.com/kilaslab/kilas-flow/internal/triggerproblem"
)

// Default SMTP and IMAP ports, applied when the credential names none. They
// are the implicit-TLS ports because that is the shape almost every provider
// documents; a STARTTLS submission server names 587 itself.
const (
	defaultSMTPPort = "465"
	defaultIMAPPort = "993"
	dialTimeout     = 10 * time.Second
)

// guardedDial resolves host, refuses every address the policy forbids, and
// dials a checked address rather than the hostname, so a name that changes
// its answer between the two checks cannot slip a forbidden address through.
// It is the same discipline safehttp's dialer applies to an HTTP request and
// internal/sqlnode applies to a database host.
//
// The host allowlist comes first, as it does for every HTTP request and for a
// Redis or SQL host: a mail credential's host is tenant-editable, so without
// it outbound.allowed_hosts would bound HTTP and not SMTP. The URL built for
// the check is only a carrier for the host; its scheme is never dialled.
func guardedDial(ctx context.Context, network, host, port string, policy safehttp.Policy) (*watchedConnection, error) {
	if len(policy.AllowedHosts) > 0 {
		probe := &url.URL{Scheme: "https", Host: net.JoinHostPort(host, port)}
		if err := policy.CheckURL(probe); err != nil {
			return nil, fmt.Errorf("mail host %q is not allowed: %w", host, err)
		}
	}
	resolveCtx, cancel := context.WithTimeout(ctx, dialTimeout)
	addresses, err := net.DefaultResolver.LookupIPAddr(resolveCtx, host)
	cancel()
	if err != nil {
		return nil, fmt.Errorf("resolve mail host %q: %w", host, err)
	}
	if len(addresses) == 0 {
		return nil, fmt.Errorf("mail host %q resolved to no addresses", host)
	}
	for _, address := range addresses {
		if err := policy.CheckEndpointAddress(host, port, address.IP); err != nil {
			return nil, fmt.Errorf("mail host %q resolved to %s: %w", host, address.IP, err)
		}
	}
	dialer := &net.Dialer{Timeout: dialTimeout, KeepAlive: 30 * time.Second}
	var firstErr error
	for _, address := range addresses {
		connection, err := dialer.DialContext(ctx, network, net.JoinHostPort(address.IP.String(), port))
		if err == nil {
			return watch(ctx, connection), nil
		}
		if firstErr == nil {
			firstErr = err
		}
	}
	return nil, firstErr
}

// silenceLimit is how long a mail server may keep a caller waiting for its next
// byte. What it sends or takes meanwhile starts the time again.
var silenceLimit = 30 * time.Second

// deliveryLimit takes its place once a message is on its way. A server may scan
// it before it answers, and RFC 5321 gives it ten minutes for that: given up on
// earlier, it could still deliver a message the caller believes unsent.
const deliveryLimit = 10 * time.Minute

// watchedConnection ends a wait for a server that says nothing: at its limit, and
// as soon as the context it was dialled for ends. net/smtp and crypto/tls know no
// context, and the run that waits for them cannot be cancelled without it.
//
// It sits below TLS, so a handshake is held to the same limits.
type watchedConnection struct {
	net.Conn
	ctx     context.Context
	release func() bool
	limit   atomic.Int64 // a time.Duration
	// until is the caller's own deadline, in Unix nanoseconds, or 0.
	until atomic.Int64
}

func watch(ctx context.Context, connection net.Conn) *watchedConnection {
	watched := &watchedConnection{Conn: connection, ctx: ctx}
	watched.limit.Store(int64(silenceLimit))
	watched.release = context.AfterFunc(ctx, func() { _ = connection.Close() })
	return watched
}

func (connection *watchedConnection) deadline() time.Time {
	deadline := time.Now().Add(time.Duration(connection.limit.Load()))
	if until := connection.until.Load(); until != 0 && until < deadline.UnixNano() {
		return time.Unix(0, until)
	}
	return deadline
}

func (connection *watchedConnection) Read(into []byte) (int, error) {
	_ = connection.Conn.SetReadDeadline(connection.deadline())
	count, err := connection.Conn.Read(into)
	return count, connection.explain(err)
}

func (connection *watchedConnection) Write(from []byte) (int, error) {
	_ = connection.Conn.SetWriteDeadline(connection.deadline())
	count, err := connection.Conn.Write(from)
	return count, connection.explain(err)
}

// SetDeadline is the caller's own limit on a whole exchange.
func (connection *watchedConnection) SetDeadline(deadline time.Time) error {
	until := int64(0)
	if !deadline.IsZero() {
		until = deadline.UnixNano()
	}
	connection.until.Store(until)
	return connection.Conn.SetDeadline(deadline)
}

func (connection *watchedConnection) Close() error {
	connection.release()
	return connection.Conn.Close()
}

// explain says why a wait ended. A closed socket is only how a cancelled one looks.
func (connection *watchedConnection) explain(err error) error {
	const hint = "the server did not answer in time; check that the port and the encryption setting belong together"
	switch {
	case err == nil || errors.Is(err, io.EOF):
		return err
	case errors.Is(connection.ctx.Err(), context.DeadlineExceeded):
		return fmt.Errorf("%s: %w", hint, connection.ctx.Err())
	case connection.ctx.Err() != nil:
		return connection.ctx.Err()
	case errors.Is(err, os.ErrDeadlineExceeded):
		return fmt.Errorf("%s: %w", hint, err)
	}
	return err
}

// tlsConfig builds the client config for one mail host. InsecureCerts exists
// for a self-signed server the operator runs beside the instance, the same
// option n8n's email nodes expose, and is honoured on both the implicit and
// the STARTTLS handshake.
func tlsConfig(host string, insecureCerts bool) *tls.Config {
	return &tls.Config{ServerName: host, InsecureSkipVerify: insecureCerts}
}

// mailTarget reads and checks a credential's host and port before anything
// dials. The allowedHost check, when the credential carries a scope, is the
// same one every outbound request applies: a mail credential scoped to one
// relay cannot be pointed at another host by editing a node.
func mailTarget(host, port, fallbackPort string, allowedHost func(string) bool) (string, string, error) {
	host = strings.TrimSpace(host)
	if host == "" {
		return "", "", fmt.Errorf("the mail credential names no host")
	}
	port = strings.TrimSpace(port)
	if port == "" {
		port = fallbackPort
	}
	if number, err := strconv.Atoi(port); err != nil || number < 1 || number > 65535 {
		return "", "", fmt.Errorf("mail port %q is not a port number between 1 and 65535", port)
	}
	if allowedHost != nil && !allowedHost(host) {
		return "", "", triggerproblem.As(triggerproblem.AddressNotAllowed, fmt.Errorf("this credential is not allowed to reach the mail host %q", host))
	}
	return host, port, nil
}

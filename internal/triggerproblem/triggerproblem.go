// Package triggerproblem names what keeps a trigger from doing its work, in a
// word that is safe to show.
//
// The error itself is not: a message broker, a mail server and an API write into
// it what they like, and the network adds host names and addresses. Whoever may
// open a workflow is not always who runs the server or owns the credential, an
// embedded editor's user least of all. So only a Code leaves the server, and the
// error stays in its log.
package triggerproblem

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"net"
	"net/http"
	"os"

	"github.com/kilaslab/kilas-flow/internal/safehttp"
)

// Code is one kind of problem. The editor has a sentence for each, and shows
// Other's for one it does not know.
type Code string

const (
	// None is a trigger that works.
	None Code = ""
	// Unreachable is a host that does not answer, or a name nobody knows.
	Unreachable Code = "unreachable"
	// Timeout is a host that took the connection and then said nothing in time.
	Timeout Code = "timeout"
	// TLS is a handshake that failed: a certificate nobody vouches for, or one
	// side that speaks TLS and one that does not.
	TLS Code = "tls"
	// AddressNotAllowed is a target the server's outbound rules or the
	// credential's own allowed hosts refuse.
	AddressNotAllowed Code = "address_not_allowed"
	// LoginRefused is a user, password or token that was not accepted.
	LoginRefused Code = "login_refused"
	// NoAccess is a login that was accepted and may not read what is asked for.
	NoAccess Code = "no_access"
	// NotFound is a queue, topic, mailbox, folder or feed that does not exist.
	NotFound Code = "not_found"
	// CredentialMissing is a trigger whose credential was deleted or never set.
	CredentialMissing Code = "credential_missing"
	// CredentialUnusable is a credential that has to be connected again or
	// repaired before anything can log in with it.
	CredentialUnusable Code = "credential_unusable"
	// InUse is a login that another program uses at the same time, where the service
	// gives each message to one of them only.
	InUse Code = "in_use"
	// TooLarge is a message or an answer over this server's limit.
	TooLarge Code = "too_large"
	// RateLimited is a service that wants to be asked less often.
	RateLimited Code = "rate_limited"
	// ServiceError is a service that answers with a failure of its own.
	ServiceError Code = "service_error"
	// UnexpectedAnswer is an answer that is not what such a service sends.
	UnexpectedAnswer Code = "unexpected_answer"
	// QueueFull is a workspace with as many runs waiting as it may have.
	QueueFull Code = "queue_full"
	// MonthlyLimit is a workspace that has used its runs for the month.
	MonthlyLimit Code = "monthly_limit"
	// PartitionOffline is a part of a topic nothing can be read from now, while
	// the rest of it is.
	PartitionOffline Code = "partition_offline"
	// OverLimit is a workspace with more consuming triggers than it may have. It
	// is worked out when a trigger's state is read, and never stored.
	OverLimit Code = "over_limit"
	// Other is every problem without a name here.
	Other Code = "other"
)

// Codes are the problems a trigger can have, for the API to list.
var Codes = []Code{
	Unreachable, Timeout, TLS, AddressNotAllowed, LoginRefused, NoAccess, NotFound, CredentialMissing,
	CredentialUnusable, InUse, TooLarge, RateLimited, ServiceError, UnexpectedAnswer, QueueFull, MonthlyLimit, PartitionOffline,
	OverLimit, Other,
}

type named struct {
	error
	code Code
}

func (failure named) Unwrap() error        { return failure.error }
func (failure named) TriggerProblem() Code { return failure.code }

// As names the problem err is. It changes nothing else about err: its text and
// what it wraps stay as they are.
func As(code Code, err error) error {
	if err == nil {
		return nil
	}
	return named{error: err, code: code}
}

// Of is the problem err is: the one it was given with As or by a type with a
// TriggerProblem method, the outermost first, and otherwise what the network,
// TLS and the outbound policy say. It is Other for an error none of them knows
// and None for no error.
func Of(err error) Code {
	if err == nil {
		return None
	}
	var knows interface{ TriggerProblem() Code }
	if errors.As(err, &knows) {
		return knows.TriggerProblem()
	}
	if errors.Is(err, safehttp.ErrBlocked) {
		return AddressNotAllowed
	}
	if isTLS(err) {
		return TLS
	}
	var network net.Error
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, os.ErrDeadlineExceeded) || errors.As(err, &network) && network.Timeout() {
		return Timeout
	}
	var name *net.DNSError
	var operation *net.OpError
	if errors.As(err, &name) || errors.As(err, &operation) || errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return Unreachable
	}
	return Other
}

func isTLS(err error) bool {
	var (
		verification *tls.CertificateVerificationError
		record       tls.RecordHeaderError
		alert        *net.OpError
		authority    x509.UnknownAuthorityError
		invalid      x509.CertificateInvalidError
		host         x509.HostnameError
	)
	// What the other side says of the handshake arrives as an operation called
	// "remote error", and what this side says as one called "local error".
	if errors.As(err, &alert) && (alert.Op == "remote error" || alert.Op == "local error") {
		return true
	}
	return errors.As(err, &verification) || errors.As(err, &record) || errors.Is(err, http.ErrSchemeMismatch) ||
		errors.As(err, &authority) || errors.As(err, &invalid) || errors.As(err, &host)
}

// OfStatus is the problem an HTTP status of 400 or more tells of.
func OfStatus(status int) Code {
	switch {
	case status == http.StatusUnauthorized:
		return LoginRefused
	case status == http.StatusForbidden:
		return NoAccess
	case status == http.StatusNotFound || status == http.StatusGone:
		return NotFound
	case status == http.StatusRequestTimeout || status == http.StatusGatewayTimeout:
		return Timeout
	case status == http.StatusTooManyRequests:
		return RateLimited
	case status >= 500:
		return ServiceError
	}
	return Other
}

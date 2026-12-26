package handlers

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"reflect"
	"strings"

	"github.com/danielgtaylor/huma/v2"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/kilaslab/kilas-flow/internal/api/middleware"
	"github.com/kilaslab/kilas-flow/internal/database"
	"github.com/kilaslab/kilas-flow/internal/fielderr"
)

// serverProblem logs the cause of an internal failure and answers with the
// generic problem a caller sees.
//
// A handler that returns 500 without logging err leaves an operator with a
// status code and no cause: the access log names the path and the status but
// never the reason, so a transient database error is undiagnosable after the
// fact. Every internal failure therefore goes through here, which puts the
// reason in the log beside the request ID that ties it to the access line
// while the response body keeps carrying nothing but the handler's own detail.
//
// detail is written for the caller and never includes err: a driver message
// can name a table, a host, or a tenant's identifier.
//
// A database whose disk is full, or that another program has locked, is not a
// fault of the request: the answer is a 503 that says detail and asks for it again.
func serverProblem(ctx context.Context, detail string, err error) error {
	// A value the database refuses for what it is came with the request, so the
	// caller is told. The log keeps the cause as a warning: a value this server
	// made itself can be too long as well, and nobody would find that otherwise.
	if valueNotStorable(err) {
		slog.WarnContext(ctx, "the database refused a value",
			slog.String("detail", detail),
			slog.String("request_id", middleware.RequestIDFrom(ctx)),
			slog.String("error", err.Error()),
		)
		return huma.Error422UnprocessableEntity("a value cannot be stored: it is too long, or it contains a character such as a NUL byte or invalid UTF-8; shorten it or remove the character and retry")
	}
	slog.ErrorContext(ctx, "request failed",
		slog.String("detail", detail),
		slog.String("request_id", middleware.RequestIDFrom(ctx)),
		slog.String("error", err.Error()),
	)
	if database.Refused(err) {
		return huma.ErrorWithHeaders(
			huma.Error503ServiceUnavailable(strings.TrimSuffix(detail, ".")+". The server cannot store anything right now. Try again shortly."),
			http.Header{"Retry-After": {"5"}})
	}
	return huma.Error500InternalServerError(detail)
}

// unavailableProblem is the 503 counterpart of serverProblem: it logs the cause
// of an unavailable dependency beside the request ID and answers with the
// generic problem a caller sees.
//
// detail is written for the caller and never includes err, for the same reason
// serverProblem keeps a driver message out of a 500 body: the message can name
// a table, a host, or a tenant's identifier, and the endpoints that answer 503
// for an unreachable dependency — readiness above all — are unauthenticated.
func unavailableProblem(ctx context.Context, detail string, err error) error {
	slog.ErrorContext(ctx, "request unavailable",
		slog.String("detail", detail),
		slog.String("request_id", middleware.RequestIDFrom(ctx)),
		slog.String("error", err.Error()),
	)
	return huma.Error503ServiceUnavailable(detail)
}

// fieldProblem refuses one field of the request body.
//
// The sentence is both the detail and the one entry of errors[], whose location
// is the field's path in the notation huma's own validator uses ("body.cron"),
// so a form places a handler's refusal on its field exactly the way it places a
// schema failure. A client that reads only the detail (the CLI envelope, an MCP
// tool result) loses nothing, and no value is echoed: on a secret-bearing
// operation the value could be the secret.
func fieldProblem(status int, field, message string) error {
	return &huma.ErrorModel{
		Status: status,
		Title:  http.StatusText(status),
		Detail: message,
		Errors: []*huma.ErrorDetail{{Message: message, Location: "body." + field}},
	}
}

// invalidProblem is the 422 for a request this process refused. A refusal that
// names its field (a fielderr.Error anywhere in the chain) is located on it;
// any other keeps the plain 422 it always had, with detail as the caller's
// sentence where the handler has a better one than err's own text.
func invalidProblem(err error, detail string) error {
	// Several fields refused by one check (a fielderr.List) each get their own
	// entry, so a form puts every sentence under its own input; the detail
	// joins them for a reader of the detail alone.
	var list fielderr.List
	if errors.As(err, &list) && len(list) > 0 {
		problem := &huma.ErrorModel{
			Status: http.StatusUnprocessableEntity,
			Title:  http.StatusText(http.StatusUnprocessableEntity),
			Detail: list.Error(),
		}
		for _, failure := range list {
			problem.Errors = append(problem.Errors, &huma.ErrorDetail{Message: failure.Message, Location: "body." + failure.Field})
		}
		return problem
	}
	var failure *fielderr.Error
	if errors.As(err, &failure) {
		return fieldProblem(http.StatusUnprocessableEntity, failure.Field, failure.Message)
	}
	return huma.Error422UnprocessableEntity(detail)
}

// SensitiveBodyKey is the operation Metadata key that marks a request body as
// secret-bearing: a credential's fields, a password, a key being minted.
//
// huma answers a body it refuses by echoing values back in the problem
// document, and on these operations any value may be the secret itself — a
// password one character too long comes back whole. The API package reads the
// mark when it builds a validation problem and drops every value from it.
const SensitiveBodyKey = "sensitiveBody"

// sensitiveBody is the Metadata a secret-bearing operation registers with. It
// is a fresh map per call rather than one shared value, so nothing that later
// writes into one operation's Metadata can mark or unmark another.
func sensitiveBody() map[string]any {
	return map[string]any{SensitiveBodyKey: true}
}

// modulePath is this project's own import prefix, so a type it defines is told
// apart from one a dependency defines.
const modulePath = "github.com/kilaslab/kilas-flow"

// internalFailure reports whether err came from underneath this process — a
// database driver, a network stack, another library — rather than from the
// request or from this project's own validation.
//
// The handlers that store things answer 422 with err.Error() for a payload they
// could not accept, which is the right answer for a caller mistake and the
// wrong one for a failure underneath: a driver message can name a table, a
// column, or a host, and presenting a server fault as the caller's sends an
// integrator to their own editor for a problem they cannot fix.
//
// The two are told apart by provenance, not by text. The chain is walked, and
// an error whose type is defined outside the standard library and outside this
// module came from something this process does not control. That is the same
// rule the go command uses to tell a module path from a standard-library one:
// a standard-library package path never has a dot in its first element, so
// "strconv", "errors", and "database/sql" read as text this process raised
// while "modernc.org/sqlite", "github.com/jackc/pgx/v5/pgconn" and
// "github.com/go-sql-driver/mysql" read as the database's own answer.
//
// The named type is what carries the package path, so a pointer receiver is
// dereferenced first: reflect's PkgPath is empty for a pointer, which would
// otherwise read every `*pgconn.PgError` (the shape a driver actually returns)
// as a mistake the caller made.
//
// The rule is one-sided on purpose. Anything unrecognised reads as the caller's
// — the reading every one of these handlers already had — so a validation path
// added later cannot start answering 500 by being written.
func internalFailure(err error) bool {
	for _, current := range errorChain(err) {
		path := errorTypePath(current)
		first, _, _ := strings.Cut(path, "/")
		if !strings.Contains(first, ".") || strings.HasPrefix(path, modulePath) {
			continue
		}
		return true
	}
	return false
}

// connectionLost reports whether err is a database connection that ended in the
// middle of a statement, or a database that did not write (see serverProblem). The
// drivers report the first with the standard library's own errors, which
// internalFailure takes for the caller's, so a client whose insert met a
// restarting database was told that its row was invalid. It is asked only where
// err cannot come from reading the request.
func connectionLost(err error) bool {
	for _, lost := range []error{io.EOF, io.ErrUnexpectedEOF, driver.ErrBadConn, sql.ErrConnDone, sql.ErrTxDone, net.ErrClosed} {
		if errors.Is(err, lost) {
			return true
		}
	}
	var network *net.OpError
	return errors.As(err, &network) || database.Refused(err)
}

// valueNotStorable reports whether err is PostgreSQL refusing a value for what
// it is: longer than its column (22001), or with a character it cannot hold,
// such as a NUL (22021, 22P05). SQLite takes both.
func valueNotStorable(err error) bool {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return pgErr.Code == "22001" || pgErr.Code == "22021" || pgErr.Code == "22P05"
	}
	return false
}

// errorTypePath is the package path of the type behind an error, following
// pointers to the named type that declares it.
func errorTypePath(err error) string {
	declared := reflect.TypeOf(err)
	for declared != nil && declared.Kind() == reflect.Pointer {
		declared = declared.Elem()
	}
	if declared == nil {
		return ""
	}
	return declared.PkgPath()
}

// errorChain flattens an error and everything it wraps, including the multiple
// errors errors.Join carries.
func errorChain(err error) []error {
	var chain []error
	var walk func(error)
	walk = func(current error) {
		if current == nil {
			return
		}
		chain = append(chain, current)
		switch wrapped := current.(type) {
		case interface{ Unwrap() []error }:
			for _, inner := range wrapped.Unwrap() {
				walk(inner)
			}
		case interface{ Unwrap() error }:
			walk(wrapped.Unwrap())
		}
	}
	walk(err)
	return chain
}

package triggerproblem_test

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/safehttp"
	"github.com/kilaslab/kilas-flow/internal/triggerproblem"
)

func TestOfNamesWhatTheNetworkSays(t *testing.T) {
	t.Parallel()
	closed, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := closed.Addr().String()
	_ = closed.Close()
	_, refused := net.DialTimeout("tcp", address, time.Second)

	certified := httptest.NewTLSServer(http.NotFoundHandler())
	defer certified.Close()
	_, untrusted := (&http.Client{}).Get(certified.URL)

	plain := httptest.NewServer(http.NotFoundHandler())
	defer plain.Close()
	_, notTLS := tls.DialWithDialer(&net.Dialer{Timeout: time.Second}, "tcp", plain.Listener.Addr().String(), &tls.Config{ServerName: "localhost"})

	// One that speaks an older TLS than the client takes: the client is told so by
	// an alert, or says so itself.
	old := httptest.NewUnstartedServer(http.NotFoundHandler())
	old.TLS = &tls.Config{MinVersion: tls.VersionTLS10, MaxVersion: tls.VersionTLS11}
	old.StartTLS()
	defer old.Close()
	_, tooOld := (&http.Client{}).Get(old.URL)
	picky := httptest.NewUnstartedServer(http.NotFoundHandler())
	picky.TLS = &tls.Config{ClientAuth: tls.RequireAnyClientCert, MaxVersion: tls.VersionTLS12}
	picky.StartTLS()
	defer picky.Close()
	_, unknown := (&http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}}).Get(picky.URL)
	_, plainHTTP := (&http.Client{}).Get("https://" + plain.Listener.Addr().String())
	hangsUp := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) }))
	defer hangsUp.Close()
	_, hungUp := (&http.Client{}).Get(hangsUp.URL)

	for name, step := range map[string]struct {
		err  error
		want triggerproblem.Code
	}{
		"nothing":                     {nil, triggerproblem.None},
		"a port nobody listens on":    {refused, triggerproblem.Unreachable},
		"a name nobody knows":         {fmt.Errorf("resolve: %w", &net.DNSError{Err: "no such host", Name: "broker.example", IsNotFound: true}), triggerproblem.Unreachable},
		"a resolver that is silent":   {&net.DNSError{Err: "timeout", IsTimeout: true}, triggerproblem.Timeout},
		"a deadline":                  {fmt.Errorf("poll: %w", context.DeadlineExceeded), triggerproblem.Timeout},
		"a certificate nobody trusts": {untrusted, triggerproblem.TLS},
		"a server without TLS":        {notTLS, triggerproblem.TLS},
		"a server with an old TLS":    {tooOld, triggerproblem.TLS},
		"a server that wants to know": {unknown, triggerproblem.TLS},
		"a web server without TLS":    {plainHTTP, triggerproblem.TLS},
		"a server that hangs up":      {hungUp, triggerproblem.Unreachable},
		"a certificate for another":   {fmt.Errorf("handshake: %w", x509.HostnameError{Certificate: &x509.Certificate{}, Host: "a"}), triggerproblem.TLS},
		"a blocked address":           {fmt.Errorf("%w: loopback", safehttp.ErrBlocked), triggerproblem.AddressNotAllowed},
		"anything else":               {errors.New("PRECONDITION_FAILED at 10.0.0.7"), triggerproblem.Other},
	} {
		if got := triggerproblem.Of(step.err); got != step.want {
			t.Errorf("%s: Of(%v) = %q, want %q", name, step.err, got, step.want)
		}
	}
}

func TestAsKeepsTheErrorAndTheOutermostNameWins(t *testing.T) {
	t.Parallel()
	cause := &net.OpError{Op: "dial", Err: errors.New("refused")}
	inner := triggerproblem.As(triggerproblem.LoginRefused, fmt.Errorf("log in: %w", cause))
	outer := fmt.Errorf("poll: %w", inner)
	if outer.Error() != "poll: log in: dial: refused" || !errors.Is(outer, cause) {
		t.Errorf("a named error reads %q, want its text and cause kept", outer)
	}
	if got := triggerproblem.Of(outer); got != triggerproblem.LoginRefused {
		t.Errorf("Of() = %q, want the name it was given", got)
	}
	if got := triggerproblem.Of(triggerproblem.As(triggerproblem.NoAccess, outer)); got != triggerproblem.NoAccess {
		t.Errorf("Of() = %q, want the outer name", got)
	}
	if triggerproblem.As(triggerproblem.Other, nil) != nil {
		t.Error("As(nil) is an error")
	}
}

// The column a code is stored in holds 32 bytes, and PostgreSQL refuses more.
func TestEveryCodeFitsItsColumn(t *testing.T) {
	t.Parallel()
	for _, code := range triggerproblem.Codes {
		if len(code) == 0 || len(code) > 32 {
			t.Errorf("code %q does not fit", code)
		}
	}
}

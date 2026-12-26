package nodes_test

import (
	"bufio"
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/nobody"
	"github.com/kilaslab/kilas-flow/internal/poller"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
	"github.com/kilaslab/kilas-flow/internal/triggerproblem"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// refusingIMAP greets and answers NO to every command that starts with refuses,
// with what follows a colon there, if anything.
func refusingIMAP(t *testing.T, greeting, refuses string) *fakeNodesIMAP {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	refuses, reason, given := strings.Cut(refuses, ":")
	if !given {
		reason = "not for ops at 10.1.2.3"
	}
	go func() {
		for {
			connection, err := listener.Accept()
			if err != nil {
				return
			}
			go func() {
				defer connection.Close()
				_, _ = connection.Write([]byte(greeting))
				for scanner := bufio.NewScanner(connection); scanner.Scan(); {
					tag, command, _ := strings.Cut(scanner.Text(), " ")
					answer := " OK done\r\n"
					if strings.HasPrefix(command, refuses) {
						answer = " NO " + reason + "\r\n"
					}
					_, _ = connection.Write([]byte(tag + answer))
				}
			}()
		}
	}()
	return &fakeNodesIMAP{listener: listener}
}

// noListener has only an address.
type noListener struct {
	net.Listener
	address net.Addr
}

func (away noListener) Addr() net.Addr { return away.address }

// What a polling trigger shows of its failure is the kind of failure, whichever
// service it asks.
func TestAPollThatFailsNamesItsProblem(t *testing.T) {
	t.Parallel()

	imap := func(server *fakeNodesIMAP) func(*testing.T) error {
		return func(t *testing.T) error {
			resolver := &stubCredentials{credential: engine.Credential{ID: "cred-mail", Name: "Mail", Type: nodes.IMAPCredentialType}}
			_, _, err := nodes.NewEmailImapPoller(localPolicy()).Poll(context.Background(), imapPollClaim(t, server, resolver, ""))
			return err
		}
	}
	address, err := net.ResolveTCPAddr("tcp", nobody.Address(t))
	if err != nil {
		t.Fatal(err)
	}
	away := &fakeNodesIMAP{listener: noListener{address: address}}
	feed := func(policy safehttp.Policy, status int, body string) func(*testing.T) error {
		return func(t *testing.T) error {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(status)
				_, _ = w.Write([]byte(body))
			}))
			defer server.Close()
			_, _, err := nodes.NewRSSFeedPoller(policy).Poll(context.Background(), poller.Claim{Node: workflow.Node{
				ID: "rss", Name: "Feed", Type: nodes.RssFeedReadTriggerNodeType, Parameters: map[string]any{"feedUrl": server.URL},
			}})
			return err
		}
	}
	for name, step := range map[string]struct {
		poll func(*testing.T) error
		want triggerproblem.Code
	}{
		"a mail server that is away":           {imap(away), triggerproblem.Unreachable},
		"a mail server that refuses the login": {imap(refusingIMAP(t, "* OK ready\r\n", "LOGIN")), triggerproblem.LoginRefused},
		"a mail server that cannot check it":   {imap(refusingIMAP(t, "* OK ready\r\n", "LOGIN:[UNAVAILABLE] Temporary authentication failure")), triggerproblem.ServiceError},
		"a mail server with others in it":      {imap(refusingIMAP(t, "* OK ready\r\n", "LOGIN:[ALERT] Too many simultaneous connections. (Failure)")), triggerproblem.RateLimited},
		"a mailbox that is not there":          {imap(refusingIMAP(t, "* OK ready\r\n", "SELECT")), triggerproblem.NotFound},
		"a mail server that is closing":        {imap(refusingIMAP(t, "* BYE too many connections\r\n", "")), triggerproblem.ServiceError},

		"a feed that is not there":    {feed(localPolicy(), http.StatusNotFound, ""), triggerproblem.NotFound},
		"a feed whose server is ill":  {feed(localPolicy(), http.StatusBadGateway, ""), triggerproblem.ServiceError},
		"a page that is no feed":      {feed(localPolicy(), http.StatusOK, "<html></html>"), triggerproblem.UnexpectedAnswer},
		"a feed on a refused address": {feed(safehttp.Policy{}, http.StatusOK, rssSample), triggerproblem.AddressNotAllowed},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if err := step.poll(t); triggerproblem.Of(err) != step.want {
				t.Errorf("Of(%v) = %q, want %q", err, triggerproblem.Of(err), step.want)
			}
		})
	}
}

// Not parallel: the address of Google's API is one for the whole process.
func TestAPollGoogleRefusesNamesItsProblem(t *testing.T) {
	for name, step := range map[string]struct {
		status int
		body   string
		want   triggerproblem.Code
	}{
		"a login that ran out":  {http.StatusUnauthorized, `{}`, triggerproblem.LoginRefused},
		"a mailbox it hides":    {http.StatusForbidden, `{"error":{"status":"PERMISSION_DENIED"}}`, triggerproblem.NoAccess},
		"asked too often":       {http.StatusForbidden, `{"error":{"errors":[{"reason":"userRateLimitExceeded"}]}}`, triggerproblem.RateLimited},
		"asked too often again": {http.StatusTooManyRequests, `{}`, triggerproblem.RateLimited},
		"ill":                   {http.StatusServiceUnavailable, `{}`, triggerproblem.ServiceError},
	} {
		t.Run(name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(step.status)
				_, _ = w.Write([]byte(step.body))
			}))
			defer server.Close()
			t.Cleanup(nodes.SetGoogleAPIRootsForTest("", server.URL+"/gmail/v1"))
			_, _, err := nodes.NewGmailPoller(allowing(server)).Poll(context.Background(), gmailTriggerClaim(&fakeGmail{t: t, server: server}, nil))
			if triggerproblem.Of(err) != step.want {
				t.Errorf("Of(%v) = %q, want %q", err, triggerproblem.Of(err), step.want)
			}
		})
	}
}

package redisclient_test

// FEAT-t38djq: the Redis client and its guarded dial. A file of its own
// because the package is new; the closest existing tests are
// internal/mail/smtp_test.go and internal/sqlnode/policy_test.go, which prove
// the same guard for their own protocols and have no Redis server to extend.
//
// No test here turns allow_private_networks on. The loopback server is
// reached through one allowed_private_endpoints entry, which is the lever an
// operator is meant to use, and the refusals below are of everything that
// entry does not name.

import (
	"context"
	"errors"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/redisclient"
	"github.com/kilaslab/kilas-flow/internal/redisclient/redistest"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
)

// policyFor is the default policy plus the one endpoint a test server is on.
func policyFor(endpoints ...string) safehttp.Policy {
	policy := safehttp.DefaultPolicy()
	policy.AllowedPrivateEndpoints = endpoints
	return policy
}

func settingsFor(server *redistest.Server) redisclient.Settings {
	return redisclient.Settings{Host: server.Host(), Port: server.Port(), Policy: policyFor(server.Endpoint())}
}

func dial(t *testing.T, settings redisclient.Settings) *redisclient.Client {
	t.Helper()
	client, err := redisclient.Dial(context.Background(), settings)
	if err != nil {
		t.Fatalf("Dial() error = %v", err)
	}
	t.Cleanup(client.Close)
	return client
}

func TestDialLogsInSelectsTheDatabaseAndRunsCommands(t *testing.T) {
	t.Parallel()

	server := redistest.Start(t)
	server.RequireLogin("app", "s3cret")
	settings := settingsFor(server)
	settings.User, settings.Password, settings.Database = "app", "s3cret", "2"
	client := dial(t, settings)

	if _, err := client.Do(context.Background(), "SET", "greeting", "hello"); err != nil {
		t.Fatalf("SET error = %v", err)
	}
	reply, err := client.Do(context.Background(), "GET", "greeting")
	if err != nil || reply != "hello" {
		t.Fatalf("GET = %#v, %v, want hello", reply, err)
	}
	if missing, err := client.Do(context.Background(), "GET", "absent"); err != nil || missing != nil {
		t.Fatalf("GET of a missing key = %#v, %v, want nil", missing, err)
	}
	if count, err := client.Do(context.Background(), "INCR", "visits"); err != nil || count != int64(1) {
		t.Fatalf("INCR = %#v, %v, want 1", count, err)
	}
	commands := server.Commands()
	if got := strings.Join(commands[0], " "); got != "AUTH app s3cret" {
		t.Errorf("first command = %q, want the login", got)
	}
	if got := strings.Join(commands[1], " "); got != "SELECT 2" {
		t.Errorf("second command = %q, want the database selected", got)
	}
}

func TestAPasswordAloneLogsInWithoutAUser(t *testing.T) {
	t.Parallel()

	server := redistest.Start(t)
	server.RequireLogin("", "only-a-password")
	settings := settingsFor(server)
	settings.Password = "only-a-password"
	client := dial(t, settings)
	if reply, err := client.Do(context.Background(), "PING"); err != nil || reply != "PONG" {
		t.Fatalf("PING = %#v, %v", reply, err)
	}
}

func TestARefusedLoginNamesTheStepAndNeverThePassword(t *testing.T) {
	t.Parallel()

	server := redistest.Start(t)
	server.RequireLogin("", "the-right-one")
	settings := settingsFor(server)
	settings.Password = "a-wrong-guess"
	_, err := redisclient.Dial(context.Background(), settings)
	if err == nil {
		t.Fatal("Dial() succeeded with the wrong password")
	}
	if !strings.Contains(err.Error(), "login failed") {
		t.Errorf("error = %q, want it to name the login", err)
	}
	if strings.Contains(err.Error(), "a-wrong-guess") {
		t.Errorf("error = %q carries the password", err)
	}
}

// The guard. Every case holds a server that would answer, and every refusal
// is checked to have happened before a byte reached it.
func TestDialRefusesEveryTargetThePolicyDoesNotName(t *testing.T) {
	t.Parallel()

	server := redistest.Start(t)
	resolveTo := func(addresses ...string) func(context.Context, string) ([]net.IP, error) {
		return func(context.Context, string) ([]net.IP, error) {
			ips := make([]net.IP, 0, len(addresses))
			for _, address := range addresses {
				ips = append(ips, net.ParseIP(address))
			}
			return ips, nil
		}
	}
	otherPort := "1"
	if server.Port() == otherPort {
		otherPort = "2"
	}

	for name, settings := range map[string]redisclient.Settings{
		"loopback under the default policy": {
			Host: server.Host(), Port: server.Port(), Policy: safehttp.DefaultPolicy(),
		},
		"a different loopback address than the one allowed": {
			Host: "127.0.0.2", Port: server.Port(), Policy: policyFor(server.Endpoint()),
		},
		"the allowed address on a different port": {
			Host: server.Host(), Port: otherPort, Policy: policyFor(server.Endpoint()),
		},
		"another spelling of the allowed address": {
			Host: "localhost", Port: server.Port(), Policy: policyFor(server.Endpoint()),
			LookupIP: resolveTo("127.0.0.1"),
		},
		"a public name that resolves to loopback": {
			Host: "cache.example.test", Port: server.Port(), Policy: policyFor(server.Endpoint()),
			LookupIP: resolveTo("127.0.0.1"),
		},
		"a name with one public and one private answer": {
			Host: "cache.example.test", Port: server.Port(), Policy: policyFor(server.Endpoint()),
			LookupIP: resolveTo("93.184.216.34", "10.0.0.5"),
		},
		"the cloud metadata address": {
			Host: "169.254.169.254", Port: server.Port(), Policy: policyFor(server.Endpoint()),
		},
		"a host outside the deployment's allowed hosts": {
			Host: server.Host(), Port: server.Port(),
			Policy: safehttp.Policy{AllowedHosts: []string{"redis.example.test"}, AllowedPrivateEndpoints: []string{server.Endpoint()}},
		},
		"a host outside the credential's own scope": {
			Host: server.Host(), Port: server.Port(), Policy: policyFor(server.Endpoint()),
			AllowedHost: func(host string) bool { return host == "redis.example.test" },
		},
	} {
		_, err := redisclient.Dial(context.Background(), settings)
		if !errors.Is(err, safehttp.ErrBlocked) {
			t.Errorf("%s: Dial() error = %v, want safehttp.ErrBlocked", name, err)
		}
	}
	if received := server.Commands(); len(received) != 0 {
		t.Fatalf("the server received %v from a dial that should have been refused", received)
	}
}

// Every Dial resolves the host itself, once, and connects to an address from
// that same answer: there is no earlier check whose answer a second lookup
// could differ from, and a reconnect is a Dial like any other.
func TestEveryDialResolvesOnceAndChecksThatAnswer(t *testing.T) {
	t.Parallel()

	server := redistest.Start(t)
	lookups, answer := 0, "127.0.0.1"
	settings := redisclient.Settings{
		Host: "cache.internal", Port: server.Port(),
		Policy: policyFor(net.JoinHostPort("cache.internal", server.Port())),
		LookupIP: func(context.Context, string) ([]net.IP, error) {
			lookups++
			return []net.IP{net.ParseIP(answer)}, nil
		},
	}
	first := dial(t, settings)
	if _, err := first.Do(context.Background(), "PING"); err != nil {
		t.Fatalf("PING error = %v", err)
	}
	if lookups != 1 {
		t.Fatalf("the first Dial resolved the host %d times, want 1", lookups)
	}
	first.Close()
	if _, err := first.Do(context.Background(), "PING"); err == nil {
		t.Fatal("a closed client ran a command; it must not reconnect on its own")
	}

	// The same name, now without its allowance: the next connection is
	// checked on what the name resolves to now, and refused.
	settings.Policy = policyFor(server.Endpoint())
	if _, err := redisclient.Dial(context.Background(), settings); !errors.Is(err, safehttp.ErrBlocked) {
		t.Fatalf("second Dial() error = %v, want safehttp.ErrBlocked", err)
	}
	if lookups != 2 {
		t.Fatalf("the second Dial resolved the host %d times in total, want 2", lookups)
	}
}

func TestACommandTheServerNeverAnswersTimesOutAndClosesTheConnection(t *testing.T) {
	t.Parallel()

	server := redistest.Start(t)
	server.NeverAnswer("GET")
	settings := settingsFor(server)
	settings.CommandTimeout = 100 * time.Millisecond
	client := dial(t, settings)

	started := time.Now()
	_, err := client.Do(context.Background(), "GET", "anything")
	if err == nil || !strings.Contains(err.Error(), "did not answer GET") {
		t.Fatalf("Do() error = %v, want a timeout naming the command", err)
	}
	if elapsed := time.Since(started); elapsed > 5*time.Second {
		t.Fatalf("the timeout took %s", elapsed)
	}
	if _, err := client.Do(context.Background(), "PING"); err == nil {
		t.Fatal("the connection was reused after a timeout left a reply unread")
	}
}

func TestACancelledContextEndsACommandThatIsWaiting(t *testing.T) {
	t.Parallel()

	server := redistest.Start(t)
	server.NeverAnswer("GET")
	client := dial(t, settingsFor(server))

	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(50*time.Millisecond, cancel)
	started := time.Now()
	_, err := client.Do(ctx, "GET", "anything")
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Do() error = %v, want context.Canceled", err)
	}
	if elapsed := time.Since(started); elapsed > 5*time.Second {
		t.Fatalf("cancellation took %s; the command waited for its own timeout", elapsed)
	}
}

func TestAReplyOverTheBudgetIsRefusedNotRead(t *testing.T) {
	t.Parallel()

	server := redistest.Start(t)
	server.Put("large", strings.Repeat("x", 4096))
	// An array header alone, claiming a billion elements.
	server.AnswerRaw("LRANGE", "*1000000000\r\n")
	for _, command := range [][]string{{"GET", "large"}, {"LRANGE", "list", "0", "-1"}} {
		settings := settingsFor(server)
		settings.MaxReplyBytes = 256
		client := dial(t, settings)
		if _, err := client.Do(context.Background(), command...); !errors.Is(err, redisclient.ErrReplyTooLarge) {
			t.Errorf("%s error = %v, want ErrReplyTooLarge", command[0], err)
		}
		if _, err := client.Do(context.Background(), "PING"); err == nil {
			t.Errorf("%s: the connection was reused with an oversized reply still unread", command[0])
		}
	}
}

func TestAnErrorTheServerAnswersWithLeavesTheConnectionUsable(t *testing.T) {
	t.Parallel()

	server := redistest.Start(t)
	server.Put("queue", []string{"a"})
	client := dial(t, settingsFor(server))

	_, err := client.Do(context.Background(), "GET", "queue")
	var answered *redisclient.ServerError
	if !errors.As(err, &answered) || !strings.HasPrefix(answered.Message, "WRONGTYPE") {
		t.Fatalf("GET of a list error = %v, want the server's WRONGTYPE", err)
	}
	if reply, err := client.Do(context.Background(), "PING"); err != nil || reply != "PONG" {
		t.Fatalf("PING after a server error = %#v, %v", reply, err)
	}
}

func TestTLSChecksTheCertificateUnlessToldNotTo(t *testing.T) {
	t.Parallel()

	server := redistest.StartTLS(t)
	settings := settingsFor(server)
	settings.TLS = true
	if _, err := redisclient.Dial(context.Background(), settings); err == nil || !strings.Contains(err.Error(), "TLS handshake") {
		t.Fatalf("Dial() to an untrusted certificate error = %v, want the handshake refused", err)
	}
	settings.InsecureCerts = true
	client := dial(t, settings)
	if reply, err := client.Do(context.Background(), "PING"); err != nil || reply != "PONG" {
		t.Fatalf("PING over TLS = %#v, %v", reply, err)
	}
}

func TestDialRefusesATargetItCannotName(t *testing.T) {
	t.Parallel()

	for name, settings := range map[string]redisclient.Settings{
		"no host":          {Port: "6379"},
		"a port of words":  {Host: "redis.example.test", Port: "redis"},
		"a port too large": {Host: "redis.example.test", Port: "70000"},
	} {
		if _, err := redisclient.Dial(context.Background(), settings); err == nil {
			t.Errorf("%s: Dial() succeeded", name)
		}
	}
	server := redistest.Start(t)
	settings := settingsFor(server)
	settings.Database = "cache"
	if _, err := redisclient.Dial(context.Background(), settings); err == nil || !strings.Contains(err.Error(), "database number") {
		t.Errorf("Dial() with a database of words error = %v", err)
	}
}

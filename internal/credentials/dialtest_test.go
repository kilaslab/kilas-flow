package credentials_test

// FEAT-sz4ddp: the mail credential types exist for the email nodes, and a
// credential that cannot be tested is one nobody can configure with
// confidence. Their probe is a dial test — SMTP and IMAP have no HTTP to
// fetch — so these tests stand a real greeting server up and prove the login
// reaches it, through the same egress policy an HTTP probe honours.

import (
	"bufio"
	"context"
	"errors"
	"net"
	"strings"
	"testing"

	"github.com/twmb/franz-go/pkg/kfake"

	"github.com/kilaslab/kilas-flow/internal/credentials"
	"github.com/kilaslab/kilas-flow/internal/rabbitmq/rabbittest"
	"github.com/kilaslab/kilas-flow/internal/redisclient/redistest"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
)

// mailGreetingServer answers the first commands of one SMTP conversation and
// records whether the client authenticated. It advertises CRAM-MD5, the one
// mechanism a deliberately plaintext relay can authenticate with.
func mailGreetingServer(t *testing.T, lines map[string]string) (host, port string, saw func(string) bool) {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	seen := map[string]bool{}
	go func() {
		connection, acceptErr := listener.Accept()
		if acceptErr != nil {
			return
		}
		defer connection.Close()
		reader := bufio.NewReader(connection)
		writer := bufio.NewWriter(connection)
		_, _ = writer.WriteString("220 fake ESMTP ready\r\n")
		_ = writer.Flush()
		scanner := bufio.NewScanner(reader)
		awaitingCram := false
		for scanner.Scan() {
			line := strings.TrimSpace(scanner.Text())
			upper := strings.ToUpper(line)
			for prefix := range lines {
				if strings.HasPrefix(upper, prefix) {
					seen[prefix] = true
				}
			}
			switch {
			case awaitingCram:
				awaitingCram = false
				_, _ = writer.WriteString("235 authenticated\r\n")
			case strings.HasPrefix(upper, "EHLO"):
				_, _ = writer.WriteString("250-fake greets you\r\n250-AUTH CRAM-MD5\r\n250 8BITMIME\r\n")
			case strings.HasPrefix(upper, "AUTH CRAM-MD5"):
				awaitingCram = true
				_, _ = writer.WriteString("334 PDkwMTM4NTcyOTYuMTY2NjQ3NTQyNUBmYWtlPg==\r\n")
			case strings.HasPrefix(upper, "QUIT"):
				_, _ = writer.WriteString("221 bye\r\n")
				_ = writer.Flush()
				return
			default:
				if answer, present := lines[firstWord(upper)]; present {
					_, _ = writer.WriteString(answer + "\r\n")
				} else {
					_, _ = writer.WriteString("250 ok\r\n")
				}
			}
			_ = writer.Flush()
		}
	}()
	t.Cleanup(func() { _ = listener.Close() })
	host, port, _ = net.SplitHostPort(listener.Addr().String())
	return host, port, func(prefix string) bool { return seen[prefix] }
}

func firstWord(line string) string {
	if index := strings.IndexByte(line, ' '); index > 0 {
		return line[:index]
	}
	return line
}

func TestTheMailCredentialTypesDeclareTheirFieldsAndTheirDialTests(t *testing.T) {
	t.Parallel()

	for id, want := range map[string][]string{
		"smtp": {"user", "password", "host", "port", "secure", "disableStartTls"},
		"imap": {"user", "password", "host", "port", "secure", "allowUnauthorizedCerts"},
		// FEAT-t38djq: Redis is the third dial type, under n8n's field keys.
		"redis": {"password", "user", "host", "port", "database", "ssl", "disableTlsVerification"},
		"kafka": {"clientId", "brokers", "ssl", "ca", "cert", "key", "allowUnauthorizedCerts",
			"authentication", "username", "password", "saslMechanism"},
		// n8n's keys, with its client certificate left out and a switch for a
		// certificate nobody vouches for.
		"rabbitmq": {"hostname", "port", "username", "password", "vhost", "ssl", "ca", "disableTlsVerification"},
	} {
		definition, found := credentials.Lookup(id)
		if !found {
			t.Errorf("credential type %q is not registered", id)
			continue
		}
		keys := make([]string, 0, len(definition.Fields))
		for _, field := range definition.Fields {
			keys = append(keys, field.Key)
		}
		if strings.Join(keys, ",") != strings.Join(want, ",") {
			t.Errorf("%s fields = %v, want %v", id, keys, want)
		}
	}
	for _, id := range []string{"smtp", "imap", "redis", "rabbitmq", "kafka"} {
		credentialType, _ := credentials.Default().Get(id)
		if credentialType.Dial == nil {
			t.Errorf("%s declares no dial test; its connection test is the login", id)
			continue
		}
		if credentialType.Dial.Protocol != id {
			t.Errorf("%s dial protocol = %q, want %q", id, credentialType.Dial.Protocol, id)
		}
		if credentialType.Test != nil {
			t.Errorf("%s also declares an HTTP test; a mail server answers no HTTP", id)
		}
		if !credentialType.NeverSentOverHTTP {
			t.Errorf("%s is sent over HTTP nowhere; it must never count as unscoped", id)
		}
	}
}

func TestRunDialTestLogsIntoTheSMTPServer(t *testing.T) {
	t.Parallel()

	host, port, saw := mailGreetingServer(t, map[string]string{"AUTH": "235 authenticated"})
	policy := safehttp.DefaultPolicy()
	policy.AllowPrivateNetworks = true
	credentialType, _ := credentials.Default().Get("smtp")
	detail, err := credentials.RunDialTest(context.Background(), credentialType,
		credentials.Record{}, map[string]string{
			"host": host, "port": port, "secure": "false", "user": "ops", "password": "secret",
		}, policy)
	if err != nil {
		t.Fatalf("RunDialTest() error = %v", err)
	}
	if !strings.Contains(detail, "accepted the login") {
		t.Errorf("detail = %q, want the login verdict", detail)
	}
	if !saw("AUTH") {
		t.Error("the probe never authenticated; it proved nothing about the credential")
	}
}

func TestRunDialTestRefusesAHostThePolicyBlocks(t *testing.T) {
	t.Parallel()

	host, port, _ := mailGreetingServer(t, map[string]string{"AUTH": "235 authenticated"})
	credentialType, _ := credentials.Default().Get("imap")
	_, err := credentials.RunDialTest(context.Background(), credentialType,
		credentials.Record{}, map[string]string{"host": host, "port": port, "user": "ops", "password": "secret"},
		safehttp.DefaultPolicy())
	if err == nil || !strings.Contains(err.Error(), safehttp.ErrBlocked.Error()) {
		t.Fatalf("RunDialTest() error = %v, want the loopback dial refused", err)
	}
}

// FEAT-t38djq: the Redis credential's test is the node's own connection — the
// guarded dial, the login, the database — and then a PING, which reads and
// writes nothing. The loopback server is reached through one
// allowed_private_endpoints entry, never by opening every private network.
func TestRunDialTestLogsIntoTheRedisServerThroughTheGuard(t *testing.T) {
	t.Parallel()

	server := redistest.Start(t)
	server.RequireLogin("app", "secret")
	credentialType, _ := credentials.Default().Get("redis")
	fields := map[string]string{"host": server.Host(), "port": server.Port(), "user": "app", "password": "secret", "database": "1"}
	allowed := safehttp.DefaultPolicy()
	allowed.AllowedPrivateEndpoints = []string{server.Endpoint()}

	// Refused first, so "the server saw nothing" is a statement about the guard.
	if _, err := credentials.RunDialTest(context.Background(), credentialType, credentials.Record{}, fields, safehttp.DefaultPolicy()); err == nil || !strings.Contains(err.Error(), safehttp.ErrBlocked.Error()) {
		t.Fatalf("RunDialTest() under the default policy error = %v, want the loopback dial refused", err)
	}
	scoped := credentials.Record{AllowedDomains: []string{"redis.example.test"}}
	if _, err := credentials.RunDialTest(context.Background(), credentialType, scoped, fields, allowed); err == nil || !strings.Contains(err.Error(), safehttp.ErrBlocked.Error()) {
		t.Fatalf("RunDialTest() outside the credential's scope error = %v, want it refused", err)
	}
	if received := server.Commands(); len(received) != 0 {
		t.Fatalf("the server received %v from probes that should have been refused", received)
	}

	detail, err := credentials.RunDialTest(context.Background(), credentialType, credentials.Record{}, fields, allowed)
	if err != nil {
		t.Fatalf("RunDialTest() error = %v", err)
	}
	if !strings.Contains(detail, "redis server accepted") {
		t.Errorf("detail = %q, want the redis verdict", detail)
	}
	for _, command := range []string{"AUTH", "SELECT", "PING"} {
		if !server.Sent(command) {
			t.Errorf("the probe never sent %s", command)
		}
	}

	fields["password"] = "wrong"
	if _, err := credentials.RunDialTest(context.Background(), credentialType, credentials.Record{}, fields, allowed); err == nil || !strings.Contains(err.Error(), "login failed") {
		t.Fatalf("RunDialTest() with the wrong password error = %v, want the login refused", err)
	}
}

// The Kafka credential's test is the trigger's own connection: every broker in
// the list held to the scope and the policy, then the login.
func TestRunDialTestLogsIntoTheKafkaClusterThroughTheGuard(t *testing.T) {
	t.Parallel()

	cluster, err := kfake.NewCluster(kfake.NumBrokers(1), kfake.EnableSASL(), kfake.Superuser("SCRAM-SHA-256", "app", "secret"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(cluster.Close)
	credentialType, _ := credentials.Default().Get("kafka")
	fields := map[string]string{"brokers": cluster.ListenAddrs()[0], "ssl": "false", "authentication": "true",
		"username": "app", "password": "secret", "saslMechanism": "scram-sha-256"}
	allowed := safehttp.DefaultPolicy()
	allowed.AllowedPrivateEndpoints = cluster.ListenAddrs()

	if _, err := credentials.RunDialTest(context.Background(), credentialType, credentials.Record{}, fields, safehttp.DefaultPolicy()); !errors.Is(err, safehttp.ErrBlocked) {
		t.Errorf("RunDialTest() under the default policy error = %v, want the loopback dial refused", err)
	}
	scoped := credentials.Record{AllowedDomains: []string{"kafka.example.test"}}
	if _, err := credentials.RunDialTest(context.Background(), credentialType, scoped, fields, allowed); !errors.Is(err, safehttp.ErrBlocked) {
		t.Errorf("RunDialTest() outside the credential's scope error = %v, want it refused", err)
	}
	detail, err := credentials.RunDialTest(context.Background(), credentialType, credentials.Record{}, fields, allowed)
	if err != nil || !strings.Contains(detail, "kafka cluster accepted") {
		t.Errorf("RunDialTest() = %q, %v", detail, err)
	}
	fields["password"] = "wrong"
	if _, err := credentials.RunDialTest(context.Background(), credentialType, credentials.Record{}, fields, allowed); err == nil || !strings.Contains(err.Error(), "login failed") {
		t.Errorf("RunDialTest() with the wrong password error = %v, want the login refused", err)
	}
	// SSL is on unless the credential turns it off.
	delete(fields, "ssl")
	if _, err := credentials.RunDialTest(context.Background(), credentialType, credentials.Record{}, fields, allowed); err == nil || !strings.Contains(err.Error(), "TLS") {
		t.Errorf("RunDialTest() without the ssl field error = %v, want a TLS handshake", err)
	}
}

func TestRunDialTestLogsIntoRabbitMQThroughTheGuard(t *testing.T) {
	t.Parallel()

	broker := rabbittest.Start(t)
	proxy := broker.Proxy()
	credentialType, _ := credentials.Default().Get("rabbitmq")
	fields := map[string]string{"hostname": proxy.Host, "port": proxy.Port, "username": broker.User, "password": broker.Pass}
	allowed := safehttp.DefaultPolicy()
	allowed.AllowedPrivateEndpoints = []string{proxy.Endpoint()}
	scoped := credentials.Record{AllowedDomains: []string{"rabbit.example.test"}}
	for name, refused := range map[string]struct {
		record credentials.Record
		policy safehttp.Policy
	}{"the deployment's policy": {policy: safehttp.DefaultPolicy()}, "the credential's scope": {record: scoped, policy: allowed}} {
		if _, err := credentials.RunDialTest(context.Background(), credentialType, refused.record, fields, refused.policy); !errors.Is(err, safehttp.ErrBlocked) {
			t.Errorf("%s: error = %v, want ErrBlocked", name, err)
		}
	}
	if proxy.Accepted() != 0 {
		t.Fatal("a probe that should have been refused was dialled")
	}
	if detail, err := credentials.RunDialTest(context.Background(), credentialType, credentials.Record{}, fields, allowed); err != nil || !strings.Contains(detail, "virtual host") {
		t.Errorf("RunDialTest() = %q, %v", detail, err)
	}
	fields["vhost"] = "missing"
	if _, err := credentials.RunDialTest(context.Background(), credentialType, credentials.Record{}, fields, allowed); err == nil || !strings.Contains(err.Error(), `"missing"`) {
		t.Errorf("a virtual host that is missing: error = %v", err)
	}
	fields["vhost"], fields["password"] = "", "wrong"
	if _, err := credentials.RunDialTest(context.Background(), credentialType, credentials.Record{}, fields, allowed); err == nil || !strings.Contains(err.Error(), "refused the user or the password") {
		t.Errorf("a wrong password: error = %v", err)
	}
}

func TestRunDialTestNamesATypeWithNoDialDeclared(t *testing.T) {
	t.Parallel()

	credentialType, _ := credentials.Default().Get("openAiApi")
	if _, err := credentials.RunDialTest(context.Background(), credentialType,
		credentials.Record{}, map[string]string{}, safehttp.DefaultPolicy()); err == nil || !strings.Contains(err.Error(), "no dial test") {
		t.Fatalf("RunDialTest() error = %v, want the absence named", err)
	}
}

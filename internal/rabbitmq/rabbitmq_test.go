package rabbitmq_test

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"runtime"
	"strings"
	"testing"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"

	"github.com/kilaslab/kilas-flow/internal/rabbitmq"
	"github.com/kilaslab/kilas-flow/internal/rabbitmq/rabbittest"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
)

func settingsFor(broker *rabbittest.Broker, host, port string) rabbitmq.Settings {
	policy := safehttp.DefaultPolicy()
	policy.AllowedPrivateEndpoints = []string{net.JoinHostPort(host, port)}
	return rabbitmq.Settings{Host: host, Port: port, User: broker.User, Password: broker.Pass, Policy: policy}
}

func subscribed(t *testing.T, settings rabbitmq.Settings, subscription rabbitmq.Subscription) *rabbitmq.Connection {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	connection, err := rabbitmq.Dial(ctx, settings)
	if err != nil {
		t.Fatalf("Dial() error = %v", err)
	}
	t.Cleanup(connection.Close)
	if err := connection.Subscribe(ctx, subscription); err != nil {
		t.Fatalf("Subscribe() error = %v", err)
	}
	return connection
}

func next(t *testing.T, connection *rabbitmq.Connection) amqp.Delivery {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	delivery, err := connection.Next(ctx)
	if err != nil {
		t.Fatalf("Next() error = %v", err)
	}
	return delivery
}

func bodies(texts ...string) []amqp.Publishing {
	messages := make([]amqp.Publishing, 0, len(texts))
	for _, text := range texts {
		messages = append(messages, amqp.Publishing{Body: []byte(text)})
	}
	return messages
}

func TestMessagesStayWithTheBrokerUntilTheyAreAcknowledged(t *testing.T) {
	t.Parallel()
	broker := rabbittest.Start(t)
	proxy := broker.Proxy()
	queue := broker.Queue(nil)
	broker.Publish(queue, bodies("one", "two", "three")...)

	connection := subscribed(t, settingsFor(broker, proxy.Host, proxy.Port), rabbitmq.Subscription{Queue: queue, Prefetch: 2})
	first := next(t, connection)
	if string(first.Body) != "one" || first.Redelivered {
		t.Fatalf("first message = %q, redelivered %v", first.Body, first.Redelivered)
	}
	if err := connection.Ack(first); err != nil {
		t.Fatal(err)
	}
	next(t, connection)
	connection.Close()
	rabbittest.WaitFor(t, "the connection to end", func() bool { return proxy.Open() == 0 })
	rabbittest.WaitFor(t, "two messages to be back", func() bool { messages, _ := broker.Depth(queue); return messages == 2 })

	connection = subscribed(t, settingsFor(broker, proxy.Host, proxy.Port), rabbitmq.Subscription{Queue: queue, Prefetch: 2})
	if again := next(t, connection); string(again.Body) != "two" || !again.Redelivered {
		t.Errorf("message = %q, redelivered %v, want the second one again", again.Body, again.Redelivered)
	}
	if sent := proxy.Sent(); !strings.Contains(sent, "kilasflow") || strings.Contains(sent, "rabbitmq.test") {
		t.Error("the connection does not say that it is kilasflow's, or names the program")
	}
}

func TestWhatTheBrokerRefusesIsSaidInWords(t *testing.T) {
	t.Parallel()
	broker := rabbittest.Start(t)
	settings := settingsFor(broker, broker.Host, broker.Port)
	for name, test := range map[string]struct {
		change func(*rabbitmq.Settings)
		want   string
	}{
		"password": {func(settings *rabbitmq.Settings) { settings.Password = "hunter2-wrong" }, "refused the user or the password"},
		"user":     {func(settings *rabbitmq.Settings) { settings.User = "nobody" }, "refused the user or the password"},
		"vhost":    {func(settings *rabbitmq.Settings) { settings.VHost = "missing" }, `virtual host "missing"`},
		"host":     {func(settings *rabbitmq.Settings) { settings.Host = "" }, "names no host"},
		"address":  {func(settings *rabbitmq.Settings) { settings.Host = "amqp://user:hunter2-wrong@rabbit" }, "a host name alone"},
		"port":     {func(settings *rabbitmq.Settings) { settings.Port = "seven" }, "not a port number"},
		"ca":       {func(settings *rabbitmq.Settings) { settings.TLS, settings.CA = true, "none" }, "not a PEM certificate"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			changed := settings
			test.change(&changed)
			connection, err := rabbitmq.Dial(context.Background(), changed)
			if err == nil {
				connection.Close()
				t.Fatal("Dial() succeeded")
			}
			if !strings.Contains(err.Error(), test.want) || strings.Contains(err.Error(), "hunter2") {
				t.Errorf("error = %v, want one that says %q and no password", err, test.want)
			}
		})
	}
}

func TestAQueueIsOnlyCreatedWhenAsked(t *testing.T) {
	t.Parallel()
	broker := rabbittest.Start(t)
	settings := settingsFor(broker, broker.Host, broker.Port)
	queue := broker.Name()
	connection, err := rabbitmq.Dial(context.Background(), settings)
	if err != nil {
		t.Fatal(err)
	}
	defer connection.Close()
	err = connection.Subscribe(context.Background(), rabbitmq.Subscription{Queue: queue, Prefetch: 1})
	if err == nil || !strings.Contains(err.Error(), queue+`" does not exist in the virtual host "/"`) {
		t.Fatalf("Subscribe() error = %v, want the missing queue named", err)
	}

	subscribed(t, settings, rabbitmq.Subscription{Queue: queue, Prefetch: 1, Create: true})
	broker.Publish(queue, bodies("kept")...)
	// One that is there is used as it is, also with settings of its own.
	other := broker.Queue(amqp.Table{"x-message-ttl": int32(600_000)})
	broker.Publish(other, bodies("hello")...)
	if got := next(t, subscribed(t, settings, rabbitmq.Subscription{Queue: other, Prefetch: 1, Create: true})); string(got.Body) != "hello" {
		t.Errorf("message = %q", got.Body)
	}
}

func TestADeletedQueueEndsTheSubscription(t *testing.T) {
	t.Parallel()
	broker := rabbittest.Start(t)
	queue := broker.Queue(nil)
	connection := subscribed(t, settingsFor(broker, broker.Host, broker.Port), rabbitmq.Subscription{Queue: queue, Prefetch: 1})
	broker.Delete(queue)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if _, err := connection.Next(ctx); err == nil || !strings.Contains(err.Error(), "the queue was deleted") {
		t.Errorf("Next() error = %v, want the deleted queue", err)
	}
}

func TestALostConnectionIsNoticed(t *testing.T) {
	t.Parallel()
	broker := rabbittest.Start(t)
	proxy := broker.Proxy()
	queue := broker.Queue(nil)
	connection := subscribed(t, settingsFor(broker, proxy.Host, proxy.Port), rabbitmq.Subscription{Queue: queue, Prefetch: 1})
	ended := make(chan error, 1)
	go func() { _, err := connection.Next(context.Background()); ended <- err }()
	proxy.Cut()
	select {
	case err := <-ended:
		if err == nil || !strings.Contains(err.Error(), "was lost") {
			t.Errorf("Next() error = %v", err)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("Next() still waits on a connection that was cut")
	}
	started := time.Now()
	connection.Close()
	if took := time.Since(started); took > 2*time.Second {
		t.Errorf("Close() took %s on a connection that is gone", took)
	}
}

// The policy sees the address that is dialled, not the name, and not an answer
// from an earlier lookup.
func TestThePolicyDecidesWhereABrokerMayBe(t *testing.T) {
	t.Parallel()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	dialled := make(chan struct{}, 10)
	go func() {
		for {
			connection, err := listener.Accept()
			if err != nil {
				return
			}
			dialled <- struct{}{}
			_ = connection.Close()
		}
	}()
	host, port, _ := net.SplitHostPort(listener.Addr().String())
	refused := func(name string, settings rabbitmq.Settings) {
		t.Helper()
		connection, err := rabbitmq.Dial(context.Background(), settings)
		if err == nil {
			connection.Close()
		}
		if !errors.Is(err, safehttp.ErrBlocked) {
			t.Errorf("%s: error = %v, want ErrBlocked", name, err)
		}
	}
	refused("a loopback address", rabbitmq.Settings{Host: host, Port: port, Policy: safehttp.DefaultPolicy()})
	refused("a host outside the credential's domains", rabbitmq.Settings{
		Host: host, Port: port, Policy: safehttp.Policy{AllowPrivateNetworks: true},
		AllowedHost: func(host string) bool { return host == "rabbit.example.com" },
	})
	refused("a host outside the deployment's list", rabbitmq.Settings{
		Host: host, Port: port, Policy: safehttp.Policy{AllowPrivateNetworks: true, AllowedHosts: []string{"rabbit.example.com"}},
	})
	answers := [][]net.IP{{net.ParseIP("127.0.0.1")}, {net.ParseIP("203.0.113.7"), net.ParseIP("169.254.169.254")}}
	for _, answer := range answers {
		refused(fmt.Sprint("a name that now resolves to ", answer), rabbitmq.Settings{
			Host: "rabbit.example.com", Port: port, Policy: safehttp.DefaultPolicy(),
			LookupIP: func(context.Context, string) ([]net.IP, error) { return answer, nil },
		})
	}
	if len(dialled) != 0 {
		t.Errorf("%d connections were opened to an address the policy forbids", len(dialled))
	}
}

func TestTheEndOfTheContextEndsTheHandshake(t *testing.T) {
	t.Parallel()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	host, port, _ := net.SplitHostPort(listener.Addr().String())
	for name, secured := range map[string]bool{"plain": false, "tls": true} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
			defer cancel()
			started := time.Now()
			_, err := rabbitmq.Dial(ctx, rabbitmq.Settings{Host: host, Port: port, TLS: secured, Policy: safehttp.Policy{AllowPrivateNetworks: true}})
			if !errors.Is(err, context.DeadlineExceeded) || time.Since(started) > 5*time.Second {
				t.Errorf("Dial() error = %v after %s, want the context's at once", err, time.Since(started))
			}
		})
	}
}

// The client library panics on a frame it does not expect, on a goroutine of
// its own, which would end the server for every workspace.
func TestABrokerCannotEndTheProcess(t *testing.T) {
	t.Parallel()
	broker := rabbittest.Start(t)
	for name, frame := range map[string][]byte{
		"a heartbeat on a channel":    {8, 0, 1, 0, 0, 0, 0, 0xCE},
		"a reply nobody asked for":    {1, 0, 1, 0, 0, 0, 5, 0, 60, 0, 71, 0, 0xCE},
		"a second answer to consume":  {1, 0, 1, 0, 0, 0, 5, 0, 60, 0, 21, 0, 0xCE, 1, 0, 1, 0, 0, 0, 5, 0, 60, 0, 21, 0, 0xCE},
		"a message larger than a gig": {2, 0, 1, 0, 0, 0, 14, 0, 60, 0, 0, 0, 0, 0, 1, 0, 0, 0, 0, 0, 0, 0xCE},
	} {
		t.Run(name, func(t *testing.T) {
			proxy := broker.Proxy()
			connection := subscribed(t, settingsFor(broker, proxy.Host, proxy.Port), rabbitmq.Subscription{Queue: broker.Queue(nil), Prefetch: 1})
			proxy.Inject(frame)
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			if _, err := connection.Next(ctx); err == nil {
				t.Error("Next() returned a message")
			}
			closed := make(chan struct{})
			go func() { connection.Close(); close(closed) }()
			select {
			case <-closed:
			case <-time.After(20 * time.Second):
				t.Fatal("Close() hangs")
			}
			rabbittest.WaitFor(t, "the connection to end", func() bool { return proxy.Open() == 0 })
		})
	}
}

func TestAClosedConnectionLeavesNothingBehind(t *testing.T) {
	broker := rabbittest.Start(t)
	queue := broker.Queue(nil)
	broker.Publish(queue, bodies("one", "two", "three")...)
	settings := settingsFor(broker, broker.Host, broker.Port)
	before := runtime.NumGoroutine()
	for range 5 {
		connection := subscribed(t, settings, rabbitmq.Subscription{Queue: queue, Prefetch: 3})
		next(t, connection)
		connection.Close()
		wrong := settings
		wrong.VHost = "missing"
		if _, err := rabbitmq.Dial(context.Background(), wrong); err == nil {
			t.Fatal("Dial() opened a virtual host that is missing")
		}
	}
	rabbittest.WaitFor(t, "the goroutines to end", func() bool { return runtime.NumGoroutine() <= before })
	rabbittest.WaitFor(t, "the consumers to be gone", func() bool { _, consumers := broker.Depth(queue); return consumers == 0 })
}

// certificate makes one for 127.0.0.1 that nobody vouches for.
func certificate(t *testing.T) (tls.Certificate, string) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "broker"},
		IPAddresses: []net.IP{net.ParseIP("127.0.0.1")},
		NotBefore:   time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		IsCA: true, BasicConstraintsValid: true,
		KeyUsage:    x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key},
		string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
}

func TestTLSIsCheckedUnlessTheCredentialSaysOtherwise(t *testing.T) {
	t.Parallel()
	broker := rabbittest.Start(t)
	pair, authority := certificate(t)
	listener, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{Certificates: []tls.Certificate{pair}})
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	go func() {
		for {
			client, err := listener.Accept()
			if err != nil {
				return
			}
			go func() {
				defer client.Close()
				server, err := net.Dial("tcp", broker.Endpoint())
				if err != nil {
					return
				}
				defer server.Close()
				go func() { _, _ = io.Copy(server, client) }()
				_, _ = io.Copy(client, server)
			}()
		}
	}()
	host, port, _ := net.SplitHostPort(listener.Addr().String())
	settings := settingsFor(broker, host, port)
	settings.TLS = true
	if _, err := rabbitmq.Dial(context.Background(), settings); err == nil || !strings.Contains(err.Error(), "certificate") {
		t.Errorf("error = %v, want the certificate refused", err)
	}
	trusted, unchecked := settings, settings
	trusted.CA, unchecked.InsecureCerts = authority, true
	queue := broker.Queue(nil)
	for name, settings := range map[string]rabbitmq.Settings{"its own authority": trusted, "no check": unchecked} {
		broker.Publish(queue, bodies(name)...)
		connection := subscribed(t, settings, rabbitmq.Subscription{Queue: queue, Prefetch: 1})
		message := next(t, connection)
		if err := connection.Ack(message); err != nil || string(message.Body) != name {
			t.Errorf("%s: message = %q, error %v", name, message.Body, err)
		}
		connection.Close()
	}
}

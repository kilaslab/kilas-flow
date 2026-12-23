// Package rabbittest gives tests a real RabbitMQ to talk to, and a connection
// to it that they can cut.
package rabbittest

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"io"
	"net"
	"net/url"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"
)

// Variable holds the address of a server tests may create queues on, such as
// amqp://guest:guest@127.0.0.1:5672/.
const Variable = "KILASFLOW_TEST_RABBITMQ_URL"

// Broker is that server.
type Broker struct {
	t          testing.TB
	raw        string
	Host, Port string
	User, Pass string
	mu         sync.Mutex
	admin      *amqp.Connection
}

// Start skips the test without a server.
func Start(t testing.TB) *Broker {
	t.Helper()
	raw := os.Getenv(Variable)
	if raw == "" {
		t.Skipf("set %s to run this against a RabbitMQ server", Variable)
	}
	address, err := url.Parse(raw)
	if err != nil {
		t.Fatalf("%s is not an address", Variable)
	}
	password, _ := address.User.Password()
	broker := &Broker{t: t, raw: raw, Host: address.Hostname(), Port: address.Port(), User: address.User.Username(), Pass: password}
	t.Cleanup(func() {
		if broker.admin != nil {
			_ = broker.admin.Close()
		}
	})
	return broker
}

// Endpoint is the server's host and port.
func (broker *Broker) Endpoint() string { return net.JoinHostPort(broker.Host, broker.Port) }

// channel opens one on the test's own connection, which it opens again after a
// restart of the server. The caller closes it.
func (broker *Broker) channel() *amqp.Channel {
	broker.t.Helper()
	broker.mu.Lock()
	defer broker.mu.Unlock()
	deadline := time.Now().Add(time.Minute)
	for {
		if broker.admin == nil || broker.admin.IsClosed() {
			broker.admin, _ = amqp.Dial(broker.raw)
		}
		if broker.admin != nil && !broker.admin.IsClosed() {
			if channel, err := broker.admin.Channel(); err == nil {
				return channel
			}
		}
		if time.Now().After(deadline) {
			broker.t.Fatal("the RabbitMQ server does not answer")
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// Name is a queue name of the test's own, deleted when the test ends.
func (broker *Broker) Name() string {
	random := make([]byte, 6)
	_, _ = rand.Read(random)
	queue := "kilasflow-test-" + hex.EncodeToString(random)
	broker.t.Cleanup(func() { broker.Delete(queue) })
	return queue
}

// Queue creates a durable queue with a name of the test's own.
func (broker *Broker) Queue(arguments amqp.Table) string {
	broker.t.Helper()
	return broker.declare(false, arguments)
}

// FleetingQueue creates one that the server deletes with its last consumer.
func (broker *Broker) FleetingQueue() string {
	broker.t.Helper()
	return broker.declare(true, nil)
}

func (broker *Broker) declare(autoDelete bool, arguments amqp.Table) string {
	broker.t.Helper()
	queue := broker.Name()
	channel := broker.channel()
	defer channel.Close()
	if _, err := channel.QueueDeclare(queue, true, autoDelete, false, false, arguments); err != nil {
		broker.t.Fatalf("declare %s: %v", queue, err)
	}
	return queue
}

// Delete removes a queue, if it is there.
func (broker *Broker) Delete(queue string) {
	channel := broker.channel()
	defer channel.Close()
	_, _ = channel.QueueDelete(queue, false, false, false)
}

// Publish puts messages into a queue and returns once the server has them.
func (broker *Broker) Publish(queue string, messages ...amqp.Publishing) {
	broker.t.Helper()
	channel := broker.channel()
	defer channel.Close()
	if err := channel.Confirm(false); err != nil {
		broker.t.Fatal(err)
	}
	confirmations := make([]*amqp.DeferredConfirmation, 0, len(messages))
	for _, message := range messages {
		message.DeliveryMode = amqp.Persistent
		confirmation, err := channel.PublishWithDeferredConfirmWithContext(context.Background(), "", queue, true, false, message)
		if err != nil {
			broker.t.Fatal(err)
		}
		confirmations = append(confirmations, confirmation)
	}
	for _, confirmation := range confirmations {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		if stored, err := confirmation.WaitContext(ctx); err != nil || !stored {
			broker.t.Fatalf("the server did not take a message: %v", err)
		}
		cancel()
	}
}

// Depth is how many messages of a queue nobody holds, and how many consume it.
func (broker *Broker) Depth(queue string) (messages, consumers int) {
	channel := broker.channel()
	defer channel.Close()
	state, err := channel.QueueDeclarePassive(queue, true, false, false, false, nil)
	if err != nil {
		return -1, -1
	}
	return state.Messages, state.Consumers
}

// WaitEmpty waits until a queue holds nothing and nobody holds anything of it.
func (broker *Broker) WaitEmpty(queue string) {
	broker.t.Helper()
	WaitFor(broker.t, "the queue to be empty", func() bool {
		messages, _ := broker.Depth(queue)
		return messages == 0
	})
}

// WaitFor waits for something that takes a moment, and a long one on a slow
// machine.
func WaitFor(t testing.TB, what string, reached func() bool) {
	t.Helper()
	deadline := time.Now().Add(time.Minute)
	for !reached() {
		if time.Now().After(deadline) {
			t.Fatalf("waited a minute for %s", what)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// Proxy stands between a client and the server.
type Proxy struct {
	Host, Port string
	target     string
	listener   net.Listener
	accepted   atomic.Int64
	deaf       atomic.Bool

	mu   sync.Mutex
	open map[net.Conn]net.Conn
	sent strings.Builder
}

// Proxy starts one on the loopback address.
func (broker *Broker) Proxy() *Proxy {
	broker.t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		broker.t.Fatal(err)
	}
	proxy := &Proxy{target: broker.Endpoint(), listener: listener, open: map[net.Conn]net.Conn{}}
	proxy.Host, proxy.Port, _ = net.SplitHostPort(listener.Addr().String())
	broker.t.Cleanup(func() { _ = listener.Close(); proxy.Cut() })
	go func() {
		for {
			client, err := listener.Accept()
			if err != nil {
				return
			}
			server, err := net.Dial("tcp", proxy.target)
			if err != nil {
				_ = client.Close()
				continue
			}
			proxy.accepted.Add(1)
			proxy.mu.Lock()
			proxy.open[client] = server
			proxy.mu.Unlock()
			go proxy.pass(client, client, server, true)
			go proxy.pass(client, server, client, false)
		}
	}()
	return proxy
}

func (proxy *Proxy) pass(key, from, to net.Conn, fromClient bool) {
	defer proxy.close(key)
	buffer := make([]byte, 32<<10)
	for {
		count, err := from.Read(buffer)
		if fromClient {
			proxy.mu.Lock()
			proxy.sent.Write(buffer[:count])
			proxy.mu.Unlock()
			if proxy.deaf.Load() {
				_, _ = io.Copy(io.Discard, from)
				return
			}
		}
		if _, writeErr := to.Write(buffer[:count]); err != nil || writeErr != nil {
			return
		}
	}
}

func (proxy *Proxy) close(key net.Conn) {
	proxy.mu.Lock()
	server := proxy.open[key]
	delete(proxy.open, key)
	proxy.mu.Unlock()
	if server != nil {
		_ = key.Close()
		_ = server.Close()
	}
}

// Endpoint is the proxy's host and port.
func (proxy *Proxy) Endpoint() string { return net.JoinHostPort(proxy.Host, proxy.Port) }

// Cut ends every connection, as a network does.
func (proxy *Proxy) Cut() {
	proxy.mu.Lock()
	keys := make([]net.Conn, 0, len(proxy.open))
	for key := range proxy.open {
		keys = append(keys, key)
	}
	proxy.mu.Unlock()
	for _, key := range keys {
		proxy.close(key)
	}
}

// Deafen keeps what clients send from now on from the server, or no longer.
func (proxy *Proxy) Deafen(deaf bool) { proxy.deaf.Store(deaf) }

// Inject sends bytes to every client as if the server had.
func (proxy *Proxy) Inject(payload []byte) {
	proxy.mu.Lock()
	defer proxy.mu.Unlock()
	for client := range proxy.open {
		_, _ = client.Write(payload)
	}
}

// Accepted counts the connections made so far, and Open those that stand.
func (proxy *Proxy) Accepted() int { return int(proxy.accepted.Load()) }

// Open counts the connections that stand.
func (proxy *Proxy) Open() int {
	proxy.mu.Lock()
	defer proxy.mu.Unlock()
	return len(proxy.open)
}

// Sent is everything clients have sent.
func (proxy *Proxy) Sent() string {
	proxy.mu.Lock()
	defer proxy.mu.Unlock()
	return proxy.sent.String()
}

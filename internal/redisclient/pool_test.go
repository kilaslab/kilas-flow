package redisclient_test

import (
	"context"
	"io"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/redisclient"
	"github.com/kilaslab/kilas-flow/internal/redisclient/redistest"
)

// logins counts the connections a server has seen, each of which logs in once.
func logins(server *redistest.Server) int {
	count := 0
	for _, command := range server.Commands() {
		if command[0] == "AUTH" {
			count++
		}
	}
	return count
}

func pooled(t *testing.T, perCredential int, idleTime time.Duration) (*redisclient.Pool, *redistest.Server, redisclient.Settings) {
	t.Helper()
	server := redistest.Start(t)
	server.RequireLogin("app", "s3cret")
	settings := settingsFor(server)
	settings.User, settings.Password = "app", "s3cret"
	pool := redisclient.NewPool(perCredential, idleTime)
	t.Cleanup(pool.Close)
	return pool, server, settings
}

func use(t *testing.T, pool *redisclient.Pool, tenant string, settings redisclient.Settings) *redisclient.Client {
	t.Helper()
	client, err := pool.Dial(context.Background(), tenant, settings)
	if err != nil {
		t.Fatalf("Dial() error = %v", err)
	}
	if _, err := client.Do(context.Background(), "GET", "k"); err != nil {
		t.Fatalf("GET error = %v", err)
	}
	return client
}

func TestAPooledConnectionServesTheNextRunOfTheSameLogin(t *testing.T) {
	t.Parallel()

	pool, server, settings := pooled(t, 2, time.Minute)
	first := use(t, pool, "acme", settings)
	first.Close()
	if _, err := first.Do(context.Background(), "GET", "k"); err == nil {
		t.Error("a closed run could still send a command")
	}
	first.Close()
	if pool.Idle() != 1 {
		t.Fatalf("idle connections = %d, want 1", pool.Idle())
	}
	use(t, pool, "acme", settings).Close()
	if got := logins(server); got != 1 {
		t.Errorf("the server saw %d logins for two runs, want 1", got)
	}

	// Another tenant, or anything else about the login, is another connection.
	use(t, pool, "globex", settings).Close()
	elsewhere := settings
	elsewhere.Database = "3"
	use(t, pool, "acme", elsewhere).Close()
	if got := logins(server); got != 3 {
		t.Errorf("the server saw %d logins, want one more for the tenant and one for the database", got)
	}
	wrong := settings
	wrong.Password = "guess"
	if client, err := pool.Dial(context.Background(), "acme", wrong); err == nil {
		client.Close()
		t.Error("a wrong password was handed the waiting connection")
	}
}

func TestAConnectionThatFailedIsNotReused(t *testing.T) {
	t.Parallel()

	pool, server, settings := pooled(t, 2, time.Minute)
	client := use(t, pool, "acme", settings)
	server.NeverAnswer("INCR")
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, err := client.Do(ctx, "INCR", "k"); err == nil {
		t.Fatal("a command nobody answered succeeded")
	}
	client.Close()
	if pool.Idle() != 0 {
		t.Error("a connection with an answer still to come was kept, so the next run would read it")
	}
}

// A primary that became a replica answers, and keeps the connection. The next
// run has to look the name up again and not get the same server.
func TestAConnectionToAServerThatSteppedDownIsNotReused(t *testing.T) {
	t.Parallel()

	pool, server, settings := pooled(t, 2, time.Minute)
	server.AnswerRaw("INCR", "-READONLY You can't write against a read only replica.\r\n")
	client := use(t, pool, "acme", settings)
	if _, err := client.Do(context.Background(), "INCR", "k"); err == nil {
		t.Fatal("a replica took a write")
	}
	client.Close()
	if pool.Idle() != 0 {
		t.Error("the connection to the replica was kept")
	}
	// An answer nobody asked for must not reach the next run.
	server.AnswerRaw("INCR", ":1\r\n$6\r\nsecret\r\n")
	client = use(t, pool, "acme", settings)
	if _, err := client.Do(context.Background(), "INCR", "k"); err != nil {
		t.Fatal(err)
	}
	client.Close()
	if pool.Idle() != 0 {
		t.Error("a connection with an unread answer was kept")
	}
}

// A server or a firewall ends idle connections. The next run must not pay for
// that with a failure.
func TestAConnectionEndedWhileItWaitedIsReplaced(t *testing.T) {
	t.Parallel()

	server := redistest.Start(t)
	proxy, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer proxy.Close()
	var mu sync.Mutex
	var open []net.Conn
	accepted := 0
	go func() {
		for {
			near, err := proxy.Accept()
			if err != nil {
				return
			}
			far, err := net.Dial("tcp", server.Endpoint())
			if err != nil {
				return
			}
			mu.Lock()
			open, accepted = append(open, near, far), accepted+1
			mu.Unlock()
			go func() { _, _ = io.Copy(far, near) }()
			go func() { _, _ = io.Copy(near, far) }()
		}
	}()
	host, port, _ := net.SplitHostPort(proxy.Addr().String())
	settings := redisclient.Settings{Host: host, Port: port, Policy: policyFor(proxy.Addr().String())}
	pool := redisclient.NewPool(2, time.Minute)
	defer pool.Close()

	use(t, pool, "acme", settings).Close()
	mu.Lock()
	for _, connection := range open {
		_ = connection.Close()
	}
	mu.Unlock()
	time.Sleep(20 * time.Millisecond)
	use(t, pool, "acme", settings).Close()
	mu.Lock()
	defer mu.Unlock()
	if accepted != 2 {
		t.Errorf("connections = %d, want the ended one and its replacement", accepted)
	}
}

func TestTheRedisPoolKeepsNoMoreThanItIsAllowedAndForNoLonger(t *testing.T) {
	t.Parallel()

	pool, _, settings := pooled(t, 2, 50*time.Millisecond)
	clients := []*redisclient.Client{}
	for range 4 {
		clients = append(clients, use(t, pool, "acme", settings))
	}
	for _, client := range clients {
		client.Close()
	}
	if pool.Idle() != 2 {
		t.Errorf("idle connections = %d, want 2", pool.Idle())
	}
	deadline := time.Now().Add(5 * time.Second)
	for pool.Idle() > 0 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if pool.Idle() != 0 {
		t.Error("idle connections outlived their time")
	}

	inUse := use(t, pool, "acme", settings)
	pool.Close()
	inUse.Close()
	if pool.Idle() != 0 {
		t.Error("a closed pool took a connection back")
	}

	var none *redisclient.Pool
	client, err := none.Dial(context.Background(), "acme", settings)
	if err != nil {
		t.Fatalf("a nil pool could not dial: %v", err)
	}
	client.Close()
}

// Runs at once take turns with the connections that are kept.
func TestRunsAtOnceShareTheRedisConnectionsThatAreKept(t *testing.T) {
	t.Parallel()

	pool, server, settings := pooled(t, 3, time.Minute)
	var group sync.WaitGroup
	for range 24 {
		group.Go(func() {
			for range 10 {
				client, err := pool.Dial(context.Background(), "acme", settings)
				if err != nil {
					t.Errorf("Dial() error = %v", err)
					return
				}
				if _, err := client.Do(context.Background(), "GET", "k"); err != nil {
					t.Errorf("GET error = %v", err)
				}
				client.Close()
				client.Close()
			}
		})
	}
	group.Wait()
	// A slow machine may lose a run its patience, so this is not exactly 3.
	if got := logins(server); got > 12 {
		t.Errorf("240 runs logged in %d times, want about 3", got)
	}

	// A login that is refused gives its turn back.
	wrong := settings
	wrong.Password = "wrong"
	began := time.Now()
	for range 10 {
		if _, err := pool.Dial(context.Background(), "acme", wrong); err == nil {
			t.Fatal("a wrong password was accepted")
		}
	}
	if took := time.Since(began); took > time.Second {
		t.Errorf("10 refused logins took %s: they waited for turns nobody gave back", took)
	}
}

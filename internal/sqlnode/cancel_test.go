package sqlnode_test

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/sqlnode"
)

// slowServer passes connections on to PostgreSQL, and holds back the message
// that runs a query with mark in it, and says when it let it go. The first
// message with the mark only asks about the query.
func slowServer(t *testing.T, server, mark string, held time.Duration) (string, <-chan struct{}) {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	passed := make(chan struct{})
	go func() {
		for {
			near, err := listener.Accept()
			if err != nil {
				return
			}
			far, err := net.Dial("tcp", server)
			if err != nil {
				_ = near.Close()
				continue
			}
			go func() {
				_, _ = io.Copy(near, far)
				_ = near.Close()
			}()
			go func() {
				defer far.Close()
				seen, chunk := 0, make([]byte, 64<<10)
				for {
					size, err := near.Read(chunk)
					if bytes.Contains(chunk[:size], []byte(mark)) {
						if seen++; seen == 2 {
							time.Sleep(held)
							close(passed)
						}
					}
					if _, failed := far.Write(chunk[:size]); failed != nil || err != nil {
						return
					}
				}
			}()
		}
	}()
	return listener.Addr().String(), passed
}

// PostgreSQL ignores a request to cancel that comes before the query does, and
// then works on a query that nobody waits for.
func TestAQueryThatComesAfterItsCancelEndsToo(t *testing.T) {
	watching := newLivePostgres(t, 1, time.Minute)
	target, err := url.Parse(os.Getenv("KILASFLOW_TEST_POSTGRES_DSN"))
	if err != nil {
		t.Fatal(err)
	}
	for name, run := range map[string]func(*sqlnode.Connection, string, sqlnode.Limits) error{
		"a read": func(connection *sqlnode.Connection, mark string, limits sqlnode.Limits) error {
			_, err := connection.Query(context.Background(), "SELECT count(*) FROM generate_series(1, 100000000) a, generate_series(1, 1000) "+mark, nil, limits)
			return err
		},
		"any other query": func(connection *sqlnode.Connection, mark string, limits sqlnode.Limits) error {
			_, err := connection.Query(context.Background(), "SELECT pg_sleep(60), $1::int AS "+mark, []any{1}, limits)
			return err
		},
		"a statement": func(connection *sqlnode.Connection, mark string, limits sqlnode.Limits) error {
			_, err := connection.Execute(context.Background(), "SELECT pg_sleep(60), $1::int AS "+mark, []any{1}, limits)
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			mark := fmt.Sprintf("late_%d", time.Now().UnixNano())
			address, passed := slowServer(t, target.Host, mark, 1300*time.Millisecond)
			host, port, err := net.SplitHostPort(address)
			if err != nil {
				t.Fatal(err)
			}
			slow := newLivePostgres(t, 1, time.Minute)
			slow.fields["host"], slow.fields["port"] = host, port
			slow.guard.Policy.AllowedPrivateEndpoints = []string{host + ":" + port}
			connection := slow.open(t)
			err = run(connection, mark, sqlnode.Limits{Timeout: time.Second})
			if err == nil || !strings.Contains(err.Error(), "deadline") {
				t.Fatalf("error = %v, want a timeout", err)
			}
			connection.Close()

			watcher := watching.open(t)
			defer watcher.Close()
			running := func() bool {
				return one(t, watcher, "SELECT count(*) FROM pg_stat_activity WHERE state = 'active' AND pid <> pg_backend_pid() AND strpos(query, $1) > 0", mark) != int64(0)
			}
			select {
			case <-passed:
			case <-time.After(10 * time.Second):
				t.Fatal("the query never came")
			}
			time.Sleep(100 * time.Millisecond)
			for deadline := time.Now().Add(10 * time.Second); running(); time.Sleep(20 * time.Millisecond) {
				if time.Now().After(deadline) {
					t.Fatal("the query still runs")
				}
			}
		})
	}
}

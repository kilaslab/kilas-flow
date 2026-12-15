package mail

import (
	"context"
	"errors"
	"net"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/safehttp"
)

// countingListener accepts and immediately closes connections, counting them.
// It stands in for a mail host on the public internet: the policies below let
// the private-address guard through to it, so the host allowlist is the only
// gate under test.
func countingListener(t *testing.T) (string, string, *atomic.Int32) {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	var accepted atomic.Int32
	go func() {
		for {
			connection, err := listener.Accept()
			if err != nil {
				return
			}
			accepted.Add(1)
			_ = connection.Close()
		}
	}()
	host, port, _ := net.SplitHostPort(listener.Addr().String())
	return host, port, &accepted
}

func reachable(host, port string, allowed ...string) safehttp.Policy {
	policy := safehttp.DefaultPolicy()
	policy.AllowedPrivateEndpoints = []string{net.JoinHostPort(host, port)}
	policy.AllowedHosts = allowed
	return policy
}

// mailDials runs each entry point that opens a mail connection.
var mailDials = map[string]func(ctx context.Context, host, port string, policy safehttp.Policy) error{
	"smtp ping": func(ctx context.Context, host, port string, policy safehttp.Policy) error {
		return PingSMTP(ctx, SMTPSettings{Host: host, Port: port, Policy: policy})
	},
	"smtp send": func(ctx context.Context, host, port string, policy safehttp.Policy) error {
		return Send(ctx, SMTPSettings{
			Host: host, Port: port, Policy: policy,
			From: "a@example.test", Recipients: []string{"b@example.test"}, Message: []byte("Subject: x\r\n\r\nx"),
		})
	},
	"imap": func(ctx context.Context, host, port string, policy safehttp.Policy) error {
		client, err := DialIMAP(ctx, IMAPSettings{Host: host, Port: port, Policy: policy})
		if client != nil {
			client.Close()
		}
		return err
	},
}

// waitForAccepts gives the accept loop time to count a connection that was
// made, so a "never dialled" assertion cannot pass because it looked too soon.
func waitForAccepts(accepted *atomic.Int32, want int32) {
	deadline := time.Now().Add(time.Second)
	for accepted.Load() < want && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
}

// A mail credential's host is tenant-editable. With outbound.allowed_hosts
// set, the SMTP and IMAP dials were bounded by the private-address guard
// alone, unlike HTTP, Redis and SQL hosts.
func TestAMailHostOutsideTheAllowlistIsNeverDialled(t *testing.T) {
	for name, dial := range mailDials {
		host, port, accepted := countingListener(t)
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		err := dial(ctx, host, port, reachable(host, port, "smtp.allowed.test", "*.allowed.test"))
		cancel()
		if !errors.Is(err, safehttp.ErrBlocked) {
			t.Errorf("%s: error = %v, want ErrBlocked", name, err)
		}
		waitForAccepts(accepted, 1)
		if got := accepted.Load(); got != 0 {
			t.Errorf("%s: dialled the host %d time(s)", name, got)
		}
	}
}

// The check sits in front of the dial, not instead of it: a listed host is
// dialled. The listener closes at once, so the protocol fails after that,
// which is beside the point here.
func TestAMailHostTheAllowlistNamesIsStillDialled(t *testing.T) {
	for name, dial := range mailDials {
		for label, allowed := range map[string][]string{
			"listed":       {"smtp.allowed.test", "127.0.0.1"},
			"no allowlist": nil,
		} {
			host, port, accepted := countingListener(t)
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			err := dial(ctx, host, port, reachable(host, port, allowed...))
			cancel()
			if errors.Is(err, safehttp.ErrBlocked) {
				t.Errorf("%s, %s: refused by the policy: %v", name, label, err)
			}
			waitForAccepts(accepted, 1)
			if accepted.Load() == 0 {
				t.Errorf("%s, %s: the host was never dialled (err %v)", name, label, err)
			}
		}
	}
}

// The private-address guard still runs after the allowlist: naming a private
// host in allowed_hosts does not open it.
func TestAnAllowlistedPrivateMailHostIsStillRefusedAtDial(t *testing.T) {
	host, port, accepted := countingListener(t)
	policy := safehttp.DefaultPolicy()
	policy.AllowedHosts = []string{"127.0.0.1"}
	err := PingSMTP(context.Background(), SMTPSettings{Host: host, Port: port, Policy: policy})
	if !errors.Is(err, safehttp.ErrBlocked) {
		t.Errorf("error = %v, want the address guard's refusal", err)
	}
	waitForAccepts(accepted, 1)
	if accepted.Load() != 0 {
		t.Errorf("a private host named in allowed_hosts was dialled %d time(s)", accepted.Load())
	}
}

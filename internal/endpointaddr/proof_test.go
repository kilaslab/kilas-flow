package endpointaddr_test

import (
	"context"
	"errors"
	"net"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/kilaslab/kilas-flow/internal/endpointaddr"
	"github.com/kilaslab/kilas-flow/internal/repository"
)

type records map[string][]string

func (held records) LookupTXT(_ context.Context, name string) ([]string, error) {
	if name == "_kilasflow.broken.test." {
		return nil, &net.DNSError{Err: "server misbehaving", Name: name}
	}
	if found, ok := held[name]; ok {
		return found, nil
	}
	return nil, &net.DNSError{Err: "no such host", Name: name, IsNotFound: true}
}

func TestAProofIsTheWorkspacesOwnRecord(t *testing.T) {
	dns := records{"_kilasflow.api.acme.com.": {"v=spf1 -all", " kilasflow=k7m2 "}}
	for _, try := range []struct {
		host, handle string
		want         bool
	}{
		{"api.acme.com", "K7M2", true},
		{"api.acme.com", "k7m3", false},
		{"acme.com", "k7m2", false},
	} {
		if got, err := endpointaddr.ProofOf(try.host, try.handle).Found(t.Context(), dns); err != nil || got != try.want {
			t.Errorf("%s for %s = %v, %v; want %v", try.host, try.handle, got, err, try.want)
		}
	}
	if _, err := endpointaddr.ProofOf("broken.test", "k7m2").Found(t.Context(), dns); err == nil {
		t.Error("a DNS that gives no answer is an error, not a record that is missing")
	}
}

// slowDNS answers when it is told to, and counts who is asking.
type slowDNS struct {
	asking, most atomic.Int32
	answer       chan struct{}
}

func (dns *slowDNS) LookupTXT(ctx context.Context, name string) ([]string, error) {
	now := dns.asking.Add(1)
	defer dns.asking.Add(-1)
	for most := dns.most.Load(); now > most && !dns.most.CompareAndSwap(most, now); most = dns.most.Load() {
	}
	select {
	case <-dns.answer:
		return []string{name}, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// One workspace that asks for a hundred names at once holds four places, and
// another gets its answer meanwhile.
func TestOneWorkspaceDoesNotTakeEveryLookUp(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		dns := &slowDNS{answer: make(chan struct{})}
		limited := endpointaddr.Limit(dns)
		failed := atomic.Int32{}
		for range 100 {
			go func() {
				ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
				defer cancel()
				if _, err := limited.For("busy").LookupTXT(ctx, "a.test."); err != nil {
					failed.Add(1)
				}
			}()
		}
		synctest.Wait()
		if most := dns.most.Load(); most != 4 {
			t.Errorf("one workspace looks up %d names at once, want 4", most)
		}
		go func() { _, _ = limited.For("other").LookupTXT(t.Context(), "b.test.") }()
		synctest.Wait()
		if most := dns.most.Load(); most != 5 {
			t.Errorf("%d look-ups run, so the other workspace waits", most)
		}
		time.Sleep(6 * time.Second)
		if got := failed.Load(); got != 100 {
			t.Errorf("%d look-ups gave up with the time they had, want all 100", got)
		}
		for workspace := range 20 {
			for range 4 {
				go func() { _, _ = limited.For(string(rune('a'+workspace))).LookupTXT(t.Context(), "c.test.") }()
			}
		}
		synctest.Wait()
		if most := dns.most.Load(); most != 32 {
			t.Errorf("all workspaces look up %d names at once, want 32", most)
		}
		close(dns.answer)
		synctest.Wait()
		if left := dns.asking.Load(); left != 0 {
			t.Errorf("%d look-ups never ended", left)
		}
	})
}

// heldHosts is a store a test changes while it is read.
type heldHosts struct {
	held []repository.EndpointHost
	err  error
}

func (store *heldHosts) EndpointHosts(context.Context) ([]repository.EndpointHost, error) {
	return store.held, store.err
}

// A host is served once it is proven, or needs no proof, and goes on being
// served while the database is away.
func TestOnlyAProvenHostIsServed(t *testing.T) {
	now := time.Now()
	store := &heldHosts{held: []repository.EndpointHost{
		{Host: "proven.test", TenantID: "acme", ProvenAt: &now},
		{Host: "before.test", TenantID: "globex"},
		{Host: "own.test", TenantID: "home"},
		{Host: "dev.localhost", TenantID: "initech"},
	}}
	address := endpointaddr.New("", "home").WithHosts(endpointaddr.NewHosts(store, "home", nil), "https://flows.example.com")
	check := func(when string) {
		t.Helper()
		for host, want := range map[string]string{"proven.test": "acme", "before.test": "", "own.test": "home", "dev.localhost": "initech"} {
			request := httptest.NewRequest("GET", "/", nil)
			request.Host = host
			if got, served, err := address.Tenant(request); err != nil || got != want || served != (want != "") {
				t.Errorf("%s: %s is served for %q (%v, %v), want %q", when, host, got, served, err, want)
			}
		}
	}
	check("at first")
	store.err = errors.New("the database is away")
	time.Sleep(2100 * time.Millisecond)
	check("with the database away")
}

// silentHosts answers once, and then not until the caller gives up.
type silentHosts struct {
	held  []repository.EndpointHost
	asked atomic.Int32
}

func (store *silentHosts) EndpointHosts(ctx context.Context) ([]repository.EndpointHost, error) {
	if store.asked.Add(1) == 1 && store.held != nil {
		return store.held, nil
	}
	<-ctx.Done()
	return nil, ctx.Err()
}

// A database that takes the question and never answers holds up neither a probe,
// which asks by an address, nor for long a name that was known before.
func TestASilentDatabaseHoldsUpNoProbe(t *testing.T) {
	now := time.Now()
	ask := func(address endpointaddr.Address, host string, within time.Duration) string {
		t.Helper()
		request := httptest.NewRequest("GET", "/api/v1/health", nil)
		request.Host = host
		began := time.Now()
		tenant, _, err := address.Tenant(request)
		if took := time.Since(began); err != nil || took > within {
			t.Errorf("%s took %v (%v), want less than %v", host, took, err, within)
		}
		return tenant
	}
	never := endpointaddr.New("", "home").WithHosts(endpointaddr.NewHosts(&silentHosts{}, "home", nil), "")
	for _, host := range []string{"10.0.0.7:8080", "[fd00::7]:8080", "[fd00::7]", "localhost:8080", "kilasflow"} {
		ask(never, host, 100*time.Millisecond)
	}
	once := endpointaddr.New("", "home").WithHosts(endpointaddr.NewHosts(&silentHosts{
		held: []repository.EndpointHost{{Host: "proven.test", TenantID: "acme", ProvenAt: &now}},
	}, "home", nil), "")
	ask(once, "proven.test", 100*time.Millisecond)
	time.Sleep(2100 * time.Millisecond)
	if got := ask(once, "proven.test", 2*time.Second); got != "acme" {
		t.Errorf("proven.test is served for %q while the database is silent, want acme", got)
	}
}

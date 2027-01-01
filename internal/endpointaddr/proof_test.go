package endpointaddr_test

import (
	"context"
	"errors"
	"net"
	"net/http/httptest"
	"testing"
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

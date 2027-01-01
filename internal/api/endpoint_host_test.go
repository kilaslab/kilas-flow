package api_test

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/api"
	"github.com/kilaslab/kilas-flow/internal/endpointaddr"
	"github.com/kilaslab/kilas-flow/internal/endpoints"
	"github.com/kilaslab/kilas-flow/internal/freshcache"
	"github.com/kilaslab/kilas-flow/internal/repository"
)

// hostDNS is the DNS a test writes.
type hostDNS struct {
	mutex   sync.Mutex
	records map[string]string
	down    bool
}

func (dns *hostDNS) LookupTXT(_ context.Context, name string) ([]string, error) {
	dns.mutex.Lock()
	defer dns.mutex.Unlock()
	if dns.down {
		return nil, &net.DNSError{Err: "server misbehaving", Name: name}
	}
	if value, found := dns.records[name]; found {
		return []string{value}, nil
	}
	return nil, &net.DNSError{Err: "no such host", Name: name, IsNotFound: true}
}

func (dns *hostDNS) set(name, value string) {
	dns.mutex.Lock()
	defer dns.mutex.Unlock()
	if value == "" {
		delete(dns.records, name)
		return
	}
	dns.records[name] = value
}

type hostAnswer struct {
	Host, BaseURL string
	Proof         *struct {
		Type, Name, Value string
		Found             bool
	}
}

// hostServer is a server with three workspaces, of which home is its own.
func hostServer(t *testing.T, off bool, change ...func(*api.Deps)) (call func(key, method, path, body string, want int) *httptest.ResponseRecorder, keys map[string]string, dns *hostDNS) {
	t.Helper()
	dns = &hostDNS{records: map[string]string{}}
	server, keys := newAuthenticatedAPIWith(t, func(deps *api.Deps) {
		store := deps.Workflows.(*repository.GORMWorkflowStore)
		var changes freshcache.Changes
		changes.Changed()
		deps.HomeTenant, deps.HostExempt, deps.HostDNS = "home", "home", dns
		deps.Config.Endpoints.WorkspaceHosts = !off
		var hosts *endpointaddr.Hosts
		if !off {
			hosts = endpointaddr.NewHosts(store, "home", &changes)
		}
		deps.EndpointAddress = endpointaddr.New("", "home").WithHosts(hosts, "")
		deps.Endpoints = endpoints.NewRouter(store, nil, nil).WithAddress(deps.EndpointAddress)
		for _, apply := range change {
			apply(deps)
		}
	}, "home", "acme", "globex", repository.OperatorTenantID)
	keys["agent"] = mintScopedKey(t, server, keys["acme"], "agent", map[string]any{"scopes": []string{"workflow:write"}})

	return func(key, method, path, body string, want int) *httptest.ResponseRecorder {
		t.Helper()
		request := httptest.NewRequest(method, "/api/v1"+path, strings.NewReader(body))
		// The caller chooses this name, so it protects nothing.
		request.Host = "other.test"
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("Authorization", "Bearer "+keys[key])
		got := httptest.NewRecorder()
		server.handler.ServeHTTP(got, request)
		if got.Code != want {
			t.Fatalf("%s: %s %s %s = %d %s, want %d", key, method, path, body, got.Code, got.Body, want)
		}
		return got
	}, keys, dns
}

func answerOf(t *testing.T, got *httptest.ResponseRecorder) hostAnswer {
	t.Helper()
	var answer hostAnswer
	if err := json.Unmarshal(got.Body.Bytes(), &answer); err != nil {
		t.Fatal(err)
	}
	return answer
}

// A workspace has a host once the DNS says that it is its own. Until then
// nobody is moved, and the answer is the record to make.
func TestAWorkspaceProvesItsHost(t *testing.T) {
	call, _, dns := hostServer(t, false)
	const shop = `{"host":"flows.shop.test"}`

	refused := call("acme", http.MethodPut, "/endpoints/host", shop, http.StatusUnprocessableEntity)
	var problem struct {
		Detail string
		Errors []struct {
			Location, Message string
			Value             struct{ Type, Name, Value string }
		}
	}
	if err := json.Unmarshal(refused.Body.Bytes(), &problem); err != nil || len(problem.Errors) != 1 {
		t.Fatalf("the refusal is %s (%v)", refused.Body, err)
	}
	record := problem.Errors[0].Value
	if record.Type != "TXT" || record.Name != "_kilasflow.flows.shop.test" || !strings.HasPrefix(record.Value, "kilasflow=") ||
		!strings.Contains(problem.Detail, record.Name) || !strings.Contains(problem.Detail, record.Value) {
		t.Errorf("the refusal doesn't name the record: %s", refused.Body)
	}
	for _, key := range []string{"acme", "agent"} {
		if got := answerOf(t, call(key, http.MethodGet, "/endpoints/host?host=flows.shop.test", "", http.StatusOK)); got.Host != "" || got.Proof == nil ||
			got.Proof.Name != record.Name || got.Proof.Value != record.Value || got.Proof.Found {
			t.Errorf("%s reads %+v, want the same record, not found", key, got)
		}
	}
	// Another workspace's record proves nothing for this one.
	other := answerOf(t, call("globex", http.MethodGet, "/endpoints/host?host=flows.shop.test", "", http.StatusOK)).Proof.Value
	if other == record.Value {
		t.Fatal("two workspaces have one record")
	}
	dns.set("_kilasflow.flows.shop.test.", other)
	call("acme", http.MethodPut, "/endpoints/host", shop, http.StatusUnprocessableEntity)

	dns.set("_kilasflow.flows.shop.test.", record.Value)
	if got := answerOf(t, call("acme", http.MethodPut, "/endpoints/host", shop, http.StatusOK)); got.Host != "flows.shop.test" || got.Proof == nil || !got.Proof.Found {
		t.Errorf("set = %+v", got)
	}
	call("agent", http.MethodPut, "/endpoints/host", shop, http.StatusForbidden)
	call("agent", http.MethodDelete, "/endpoints/host", "", http.StatusForbidden)

	// Another workspace can't take it while the record stands, and a DNS that
	// gives no answer moves nothing.
	call("globex", http.MethodPut, "/endpoints/host", shop, http.StatusUnprocessableEntity)
	call("home", http.MethodPut, "/endpoints/host", shop, http.StatusConflict)
	dns.down = true
	call("globex", http.MethodPut, "/endpoints/host", shop, http.StatusServiceUnavailable)
	// What record to make, and what host it has, is known without the DNS.
	if got := answerOf(t, call("acme", http.MethodGet, "/endpoints/host", "", http.StatusOK)); got.Host != "flows.shop.test" || got.Proof == nil || got.Proof.Value != record.Value || got.Proof.Found {
		t.Errorf("with a DNS that gives no answer the host is %+v", got)
	}
	dns.down = false

	// The domain has a new owner.
	dns.set("_kilasflow.flows.shop.test.", other)
	call("globex", http.MethodPut, "/endpoints/host", shop, http.StatusOK)
	if got := answerOf(t, call("acme", http.MethodGet, "/endpoints/host", "", http.StatusOK)); got.Host != "" {
		t.Errorf("the workspace that had it still does: %+v", got)
	}
}

// A server that was not told its own address can't tell its own workspace's
// accounts that a name is the server's, so they prove one too.
func TestTheServersWorkspaceProvesItsHostToo(t *testing.T) {
	call, _, dns := hostServer(t, false, func(deps *api.Deps) { deps.HostExempt = "" })
	refused := call("home", http.MethodPut, "/endpoints/host", `{"host":"api.shop.test"}`, http.StatusUnprocessableEntity).Body.String()
	if !strings.Contains(refused, "_kilasflow.api.shop.test") || !strings.Contains(refused, "server.public_url") {
		t.Errorf("the refusal names no way out: %s", refused)
	}
	if other := call("acme", http.MethodPut, "/endpoints/host", `{"host":"api.shop.test"}`, http.StatusUnprocessableEntity).Body.String(); strings.Contains(other, "public_url") {
		t.Errorf("another workspace is told of a setting it can't change: %s", other)
	}
	proof := answerOf(t, call("home", http.MethodGet, "/endpoints/host?host=api.shop.test", "", http.StatusOK)).Proof
	dns.set(proof.Name+".", proof.Value)
	call("home", http.MethodPut, "/endpoints/host", `{"host":"api.shop.test"}`, http.StatusOK)
}

func TestAHostNobodyProvedGoesToItsOwner(t *testing.T) {
	call, _, dns := hostServer(t, false)
	// The server's own workspace proves nothing.
	if got := answerOf(t, call("home", http.MethodPut, "/endpoints/host", `{"host":"api.shop.test"}`, http.StatusOK)); got.Proof != nil {
		t.Errorf("the server's own workspace is asked for a record: %+v", got)
	}
	value := answerOf(t, call("acme", http.MethodGet, "/endpoints/host?host=api.shop.test", "", http.StatusOK)).Proof.Value
	dns.set("_kilasflow.api.shop.test.", value)
	call("acme", http.MethodPut, "/endpoints/host", `{"host":"api.shop.test"}`, http.StatusOK)

	for _, key := range []string{"acme", "home", "agent"} {
		call(key, http.MethodGet, "/endpoint-hosts", "", http.StatusForbidden)
		call(key, http.MethodDelete, "/endpoint-hosts/api.shop.test", "", http.StatusForbidden)
	}
	if listed := call(repository.OperatorTenantID, http.MethodGet, "/endpoint-hosts", "", http.StatusOK).Body.String(); !strings.Contains(listed, `"host":"api.shop.test","tenantId":"acme","provenAt":"`) ||
		strings.Count(listed, `"host"`) != 1 {
		t.Errorf("the operator's list is %s", listed)
	}
	call(repository.OperatorTenantID, http.MethodDelete, "/endpoint-hosts/API.shop.test", "", http.StatusNoContent)
	call(repository.OperatorTenantID, http.MethodDelete, "/endpoint-hosts/api.shop.test", "", http.StatusNotFound)
}

func TestTheOperatorCanTurnWorkspaceHostsOff(t *testing.T) {
	call, _, dns := hostServer(t, true)
	value := answerOf(t, call("acme", http.MethodGet, "/endpoints/host?host=api.shop.test", "", http.StatusOK)).Proof.Value
	dns.set("_kilasflow.api.shop.test.", value)
	for _, key := range []string{"acme", "home"} {
		call(key, http.MethodPut, "/endpoints/host", `{"host":"api.shop.test"}`, http.StatusForbidden)
	}
	call("acme", http.MethodDelete, "/endpoints/host", "", http.StatusNoContent)
}

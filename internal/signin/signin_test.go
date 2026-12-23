package signin_test

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/config"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/signin"
)

// stateStore answers with what it holds and counts how often it is asked.
type stateStore struct {
	mu    sync.Mutex
	state repository.SignInState
	err   error
	wait  chan struct{}
	reads atomic.Int32
}

func (store *stateStore) ReadInstallation(context.Context) (repository.Installation, error) {
	store.reads.Add(1)
	if store.wait != nil {
		<-store.wait
	}
	store.mu.Lock()
	defer store.mu.Unlock()
	return repository.Installation{SignIn: store.state}, store.err
}

func (store *stateStore) set(state repository.SignInState, err error) {
	store.mu.Lock()
	defer store.mu.Unlock()
	store.state, store.err = state, err
}

func TestTheSettingWinsOverTheState(t *testing.T) {
	for _, state := range []repository.SignInState{repository.SignInSetup, repository.SignInOpen, repository.SignInRequired} {
		store := &stateStore{state: state}
		if !signin.New(config.AuthOn, store).On(t.Context()) {
			t.Errorf("auth.enabled=true with state %q asks for no sign-in", state)
		}
		if signin.New(config.AuthOff, store).On(t.Context()) {
			t.Errorf("auth.enabled=false with state %q asks for a sign-in", state)
		}
		if got, want := signin.New(config.AuthAuto, store).On(t.Context()), state != repository.SignInOpen; got != want {
			t.Errorf("auto with state %q: On() = %v, want %v", state, got, want)
		}
	}
}

// Whoever forgets to hand over a gate gets a closed door, not an open one.
func TestAMissingGateIsClosed(t *testing.T) {
	var missing *signin.Gate
	if !missing.On(t.Context()) {
		t.Error("a nil gate asks for no sign-in")
	}
	if !signin.Fixed(config.AuthAuto).On(t.Context()) || !signin.Fixed("").On(t.Context()) {
		t.Error("a gate without a store, left on auto, asks for no sign-in")
	}
	if _, claimable, err := missing.Claimable(t.Context()); claimable || err != nil {
		t.Errorf("a nil gate is claimable: %v, %v", claimable, err)
	}
}

func TestAnUnreadableStateClosesAndSaysSo(t *testing.T) {
	store := &stateStore{err: repository.ErrUnavailable}
	gate := signin.New(config.AuthAuto, store)
	on, err := gate.Check(t.Context())
	if !on || !errors.Is(err, repository.ErrUnavailable) {
		t.Errorf("Check() = %v, %v, want true and ErrUnavailable", on, err)
	}
	if !gate.On(t.Context()) {
		t.Error("On() = false when the state cannot be read")
	}
	if _, claimable, err := gate.Claimable(t.Context()); claimable || err == nil {
		t.Errorf("Claimable() = %v, %v when the state cannot be read, want false and an error", claimable, err)
	}
	if reads := store.reads.Load(); reads != 1 {
		t.Errorf("a database that does not answer was asked %d times within a second, want 1", reads)
	}
}

// Another replica, or the command line, creates the owner: this process finds
// out within its second. The one that did it itself calls Forget and does not
// wait.
func TestAnOpenServerClosesWhileItRuns(t *testing.T) {
	store := &stateStore{state: repository.SignInOpen}
	gate := signin.New(config.AuthAuto, store)
	if gate.On(t.Context()) {
		t.Fatal("an open server asks for a sign-in")
	}
	store.set(repository.SignInRequired, nil)
	deadline := time.Now().Add(3 * time.Second)
	for !gate.On(t.Context()) {
		if time.Now().After(deadline) {
			t.Fatal("the gate is still open 3 seconds after the owner was created")
		}
		time.Sleep(20 * time.Millisecond)
	}
	reads := store.reads.Load()
	for range 100 {
		gate.On(t.Context())
	}
	if again := store.reads.Load(); again != reads {
		t.Errorf("a server with an owner went on asking the database: %d more reads", again-reads)
	}

	store.set(repository.SignInOpen, nil)
	other := signin.New(config.AuthAuto, store)
	other.On(t.Context())
	store.set(repository.SignInRequired, nil)
	other.Forget()
	if !other.On(t.Context()) {
		t.Error("after Forget() the old answer was used")
	}
}

func TestACrowdWaitsForOneRead(t *testing.T) {
	store := &stateStore{state: repository.SignInOpen, wait: make(chan struct{})}
	gate := signin.New(config.AuthAuto, store)
	var crowd sync.WaitGroup
	for range 50 {
		crowd.Go(func() { gate.On(context.Background()) })
	}
	time.Sleep(50 * time.Millisecond)
	close(store.wait)
	crowd.Wait()
	if reads := store.reads.Load(); reads != 1 {
		t.Errorf("50 requests at once read the state %d times, want 1", reads)
	}
}

func TestCodes(t *testing.T) {
	first, err := signin.NewCode()
	if err != nil {
		t.Fatal(err)
	}
	second, _ := signin.NewCode()
	if first == second || len(first) != 19 {
		t.Fatalf("NewCode() = %q, then %q", first, second)
	}
	for _, typed := range []string{first, " " + first + " ", first[:4] + first[5:9] + first[10:14] + first[15:]} {
		if !signin.MatchCode(typed, first) {
			t.Errorf("MatchCode(%q, %q) = false", typed, first)
		}
	}
	for _, typed := range []string{"", second, first[:18], first + "A"} {
		if signin.MatchCode(typed, first) {
			t.Errorf("MatchCode(%q, %q) = true", typed, first)
		}
	}
	if signin.MatchCode("", "") || signin.MatchCode("-", " ") {
		t.Error("a server that stored no code accepts an empty one")
	}
}

func TestFromThisComputer(t *testing.T) {
	const compose = "127.0.0.1:8080"
	signin.SetRoutes(t, "Iface\tDestination\tGateway\tFlags\tRefCnt\tUse\tMetric\tMask\n"+
		"eth0\t000012AC\t00000000\t0001\t0\t0\t0\t0000FFFF\n"+
		"tun0\t00000000\t070012AC\t0003\t0\t0\t0\t00000080\n"+
		"eth0\t00000000\t010012AC\t0003\t0\t0\t0\t00000000\n")
	request := func(remote, local, host string, headers map[string]string) *http.Request {
		r := httptest.NewRequest(http.MethodPost, "/api/v1/setup/owner", nil)
		r.RemoteAddr, r.Host = remote, host
		if local != "" {
			address, err := net.ResolveTCPAddr("tcp", local)
			if err != nil {
				t.Fatal(err)
			}
			r = r.WithContext(context.WithValue(r.Context(), http.LocalAddrContextKey, net.Addr(address)))
		}
		r.Header.Set("Connection", "keep-alive")
		for name, value := range headers {
			r.Header.Set(name, value)
		}
		return r
	}
	for _, c := range []struct {
		name   string
		r      *http.Request
		server config.Server
		want   bool
	}{
		{"the binary, opened on the same machine", request("127.0.0.1:5000", "127.0.0.1:8080", "localhost:8080", nil), config.Server{}, true},
		{"over IPv6", request("[::1]:5000", "[::1]:8080", "[::1]:8080", nil), config.Server{}, true},
		{"a browser names its own page", request("127.0.0.1:5000", "127.0.0.1:8080", "localhost:8080", map[string]string{"Origin": "http://localhost:8080", "Sec-Fetch-Site": "same-origin"}), config.Server{}, true},
		{"compose publishes on loopback", request("172.18.0.1:5000", "172.18.0.2:8080", "localhost:8080", nil), config.Server{PublishedOn: compose}, true},
		{"compose on another port", request("172.18.0.1:5000", "172.18.0.2:8080", "127.0.0.1:9000", nil), config.Server{PublishedOn: "127.0.0.1:9000"}, true},
		{"a loopback public URL", request("127.0.0.1:5000", "127.0.0.1:8080", "localhost:8080", nil), config.Server{PublicURL: "http://localhost:8080"}, true},

		{"another computer", request("192.168.1.9:5000", "192.168.1.2:8080", "192.168.1.2:8080", nil), config.Server{}, false},
		{"another computer that calls itself localhost", request("192.168.1.9:5000", "192.168.1.2:8080", "localhost:8080", nil), config.Server{}, false},
		{"a container that does not say how it is published", request("172.18.0.1:5000", "172.18.0.2:8080", "localhost:8080", nil), config.Server{}, false},
		{"compose publishes on the network", request("172.18.0.1:5000", "172.18.0.2:8080", "localhost:8080", nil), config.Server{PublishedOn: "0.0.0.0:8080"}, false},
		{"compose says loopback and a public address calls", request("203.0.113.9:5000", "172.18.0.2:8080", "localhost:8080", nil), config.Server{PublishedOn: compose}, false},
		{"compose says loopback and another computer is routed in", request("192.168.1.9:5000", "172.18.0.2:8080", "localhost:8080", nil), config.Server{PublishedOn: compose}, false},
		{"compose says loopback and another container calls", request("172.18.0.7:5000", "172.18.0.2:8080", "localhost:8080", nil), config.Server{PublishedOn: compose}, false},
		{"a proxy on this computer that keeps the host", request("127.0.0.1:5000", "127.0.0.1:8080", "flows.example.com", nil), config.Server{}, false},
		{"a name that points at 127.0.0.1", request("127.0.0.1:5000", "127.0.0.1:8080", "rebind.example.com:8080", nil), config.Server{}, false},
		{"localhost as a prefix", request("127.0.0.1:5000", "127.0.0.1:8080", "localhost.example.com", nil), config.Server{}, false},
		{"another site in the same browser", request("127.0.0.1:5000", "127.0.0.1:8080", "localhost:8080", map[string]string{"Origin": "https://evil.example"}), config.Server{}, false},
		{"another port on this computer", request("127.0.0.1:5000", "127.0.0.1:8080", "localhost:8080", map[string]string{"Origin": "http://localhost:3000"}), config.Server{}, false},
		{"an opaque origin", request("127.0.0.1:5000", "127.0.0.1:8080", "localhost:8080", map[string]string{"Origin": "null"}), config.Server{}, false},
		{"a cross-site request without an origin", request("127.0.0.1:5000", "127.0.0.1:8080", "localhost:8080", map[string]string{"Sec-Fetch-Site": "cross-site"}), config.Server{}, false},
		{"a server with a public address", request("127.0.0.1:5000", "127.0.0.1:8080", "localhost:8080", nil), config.Server{PublicURL: "https://flows.example.com"}, false},
		{"no local address", request("127.0.0.1:5000", "", "localhost:8080", nil), config.Server{}, false},
		{"no host", request("127.0.0.1:5000", "127.0.0.1:8080", "", nil), config.Server{}, false},
	} {
		if got := signin.FromThisComputer(c.r, c.server); got != c.want {
			t.Errorf("%s: FromThisComputer() = %v, want %v", c.name, got, c.want)
		}
	}
	for _, header := range []string{"X-Forwarded-For", "X-Real-IP", "Forwarded", "Via", "CF-Connecting-IP", "X-Forwarded-Host", "X-Forwarded-Port", "X-Envoy-External-Address", "X-Original-Forwarded-For"} {
		r := request("127.0.0.1:5000", "127.0.0.1:8080", "localhost:8080", map[string]string{header: "x"})
		if signin.FromThisComputer(r, config.Server{}) {
			t.Errorf("a request with %s counts as this computer's", header)
		}
	}
	// What real proxies on the same computer send when their settings add no
	// forwarding header and a stranger asks for localhost, keep-alive and all.
	for proxy, passedOn := range map[string]struct {
		minor      int
		connection []string
	}{
		"nginx before 1.29.7":                  {0, []string{"close"}},
		"nginx since, or with HTTP/1.1":        {1, nil},
		"nginx with the usual WebSocket lines": {1, []string{"upgrade"}},
		"HAProxy":                              {1, nil},
		"Caddy with its headers taken out":     {1, nil},
		"Apache with ProxyAddHeaders Off":      {1, []string{"Keep-Alive"}},
		"one that adds its own to a browser's": {1, []string{"keep-alive", "close"}},
	} {
		r := request("127.0.0.1:5000", "127.0.0.1:8080", "localhost:8080", nil)
		r.ProtoMinor = passedOn.minor
		if r.Header["Connection"] = passedOn.connection; passedOn.connection == nil {
			r.Header.Del("Connection")
		}
		if signin.FromThisComputer(r, config.Server{}) {
			t.Errorf("a request through %s counts as this computer's", proxy)
		}
	}
	old := request("127.0.0.1:5000", "127.0.0.1:8080", "localhost:8080", nil)
	old.Proto, old.ProtoMinor = "HTTP/1.0", 0
	if signin.FromThisComputer(old, config.Server{}) {
		t.Error("an HTTP/1.0 request counts as this computer's")
	}
}

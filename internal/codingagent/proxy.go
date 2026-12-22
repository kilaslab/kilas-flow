package codingagent

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/kilaslab/kilas-flow/internal/safehttp"
)

// guardedTransport is the deployment's egress policy as a transport: the scheme
// and host are checked on each request, and the address again as it is dialled.
type guardedTransport struct {
	http.RoundTripper
	dial func(ctx context.Context, network, address string) (net.Conn, error)
}

func newGuardedTransport(policy safehttp.Policy) (guardedTransport, error) {
	transport := safehttp.NewClient(policy).Transport
	based, ok := transport.(interface{ Base() *http.Transport })
	if !ok {
		return guardedTransport{}, errors.New("the outbound policy has no dialer")
	}
	return guardedTransport{RoundTripper: transport, dial: based.Base().DialContext}, nil
}

// The ports of a run's proxies in a network of its own.
const (
	modelPort  = 4001
	egressPort = 4002
	toolsPort  = 4003
)

// loopback is an HTTP server on a loopback port, for one run.
type loopback struct {
	Port   int
	server *http.Server
}

// listenLoopback serves on a port of this machine's when port is 0. A run with
// a network of its own names its port, and hands over the listener with serve
// once that network exists.
func listenLoopback(handler http.Handler, port int) (*loopback, error) {
	made := &loopback{Port: port, server: &http.Server{
		Handler: handler, ReadHeaderTimeout: 10 * time.Second,
		// A client that hangs up in the middle is the agent's business.
		ErrorLog: log.New(io.Discard, "", 0),
	}}
	if port != 0 {
		return made, nil
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	made.Port = listener.Addr().(*net.TCPAddr).Port
	made.serve(listener)
	return made, nil
}

func (server *loopback) serve(listener net.Listener) {
	go func() { _ = server.server.Serve(listener) }()
}

func (server *loopback) Close() {
	if server != nil {
		_ = server.server.Close()
	}
}

func randomHex(bytes int) string {
	raw := make([]byte, bytes)
	_, _ = rand.Read(raw) // Never fails; see crypto/rand.
	return hex.EncodeToString(raw)
}

// modelPaths are the provider calls an agent makes, by what follows /v1. The
// key opens a whole account, so the rest of the provider's API stays closed: an
// agent with a shell could otherwise read its files or its other keys' usage.
var modelPaths = map[ProviderKind]map[string]string{
	ProviderAnthropic:        {"/messages": "POST", "/messages/count_tokens": "POST"},
	ProviderOpenAI:           {"/chat/completions": "POST", "/responses": "POST"},
	ProviderOpenRouter:       {"/chat/completions": "POST", "/responses": "POST"},
	ProviderOpenAICompatible: {"/chat/completions": "POST"},
}

// maxModelRequestBytes bounds one model call's body.
const maxModelRequestBytes = 64 << 20

// modelProxy signs a run's model calls. The agent holds a token that is worth
// nothing once the run is over, and nothing at any other address.
type modelProxy struct {
	*loopback
	Token string
	// failed is the last status of 400 or above the provider answered, zero
	// once a call succeeds again.
	failed atomic.Int32
}

func startModelProxy(provider Provider, transport guardedTransport, maxCalls, port int) (*modelProxy, error) {
	base, err := url.Parse(strings.TrimRight(provider.BaseURL, "/"))
	if err != nil {
		return nil, failf(CodeRefused, "the provider's base URL is not a valid address")
	}
	if provider.Kind == ProviderAnthropic {
		// This credential's address is kept without the version.
		base.Path += "/v1"
	}
	proxy := &modelProxy{Token: "kf-run-" + randomHex(24)}
	forward := &httputil.ReverseProxy{
		Transport:     transport,
		FlushInterval: -1,
		ErrorLog:      log.New(io.Discard, "", 0),
		Rewrite: func(request *httputil.ProxyRequest) {
			out := request.Out
			out.URL.Scheme, out.URL.Host, out.Host = base.Scheme, base.Host, base.Host
			out.URL.Path = base.Path + strings.TrimPrefix(request.In.URL.Path, "/v1")
			out.URL.RawPath = ""
			for _, name := range []string{"Authorization", "X-Api-Key", "Cookie", "Forwarded", "X-Forwarded-For", "X-Forwarded-Host", "X-Forwarded-Proto"} {
				out.Header.Del(name)
			}
			if provider.Kind == ProviderAnthropic {
				out.Header.Set("X-Api-Key", string(provider.APIKey))
			} else {
				out.Header.Set("Authorization", "Bearer "+string(provider.APIKey))
			}
		},
		ModifyResponse: func(response *http.Response) error {
			response.Header.Del("Set-Cookie")
			if response.StatusCode >= 400 {
				proxy.failed.Store(int32(response.StatusCode))
			} else {
				proxy.failed.Store(0)
			}
			return nil
		},
		ErrorHandler: func(writer http.ResponseWriter, _ *http.Request, err error) {
			proxy.failed.Store(http.StatusBadGateway)
			http.Error(writer, clip(safehttp.RedactError(err).Error(), 400), http.StatusBadGateway)
		},
	}
	var calls atomic.Int64
	proxy.loopback, err = listenLoopback(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if !proxy.authorized(request) {
			http.Error(writer, "this address serves one run", http.StatusUnauthorized)
			return
		}
		path, versioned := strings.CutPrefix(request.URL.Path, "/v1")
		if method := modelPaths[provider.Kind][path]; !versioned || method == "" || method != request.Method {
			http.Error(writer, "this run may only call the model", http.StatusNotFound)
			return
		}
		if calls.Add(1) > int64(maxCalls) {
			http.Error(writer, "this run has made all the model calls it may", http.StatusForbidden)
			return
		}
		request.Body = http.MaxBytesReader(writer, request.Body, maxModelRequestBytes)
		forward.ServeHTTP(writer, request)
	}), port)
	if err != nil {
		return nil, err
	}
	return proxy, nil
}

func (proxy *modelProxy) authorized(request *http.Request) bool {
	given := request.Header.Get("X-Api-Key")
	if bearer, ok := strings.CutPrefix(request.Header.Get("Authorization"), "Bearer "); ok {
		given = bearer
	}
	return subtle.ConstantTimeCompare([]byte(given), []byte(proxy.Token)) == 1
}

// egressProxy is a web proxy that applies the deployment's outbound policy, so a
// command an agent runs reaches what a workflow's own HTTP node could, and no
// address inside the deployment's network.
type egressProxy struct {
	*loopback
	token string
	// tunnels are hijacked connections, which closing the server leaves open.
	mu      sync.Mutex
	tunnels map[net.Conn]struct{}
	closed  bool
}

// startEgressProxy serves every host the policy allows, or of those the ones in
// only. A name there that starts with a dot is every host beneath it.
func startEgressProxy(policy safehttp.Policy, transport guardedTransport, only []string, port int) (*egressProxy, error) {
	proxy := &egressProxy{token: randomHex(24), tunnels: map[net.Conn]struct{}{}}
	forward := &httputil.ReverseProxy{
		Transport: transport, ErrorLog: log.New(io.Discard, "", 0),
		Rewrite: func(request *httputil.ProxyRequest) {
			request.Out.Header.Del("Proxy-Authorization")
		},
		ErrorHandler: func(writer http.ResponseWriter, _ *http.Request, err error) {
			http.Error(writer, clip(safehttp.RedactError(err).Error(), 400), http.StatusBadGateway)
		},
	}
	var err error
	proxy.loopback, err = listenLoopback(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		want := "Basic " + base64.StdEncoding.EncodeToString([]byte("run:"+proxy.token))
		if subtle.ConstantTimeCompare([]byte(request.Header.Get("Proxy-Authorization")), []byte(want)) != 1 {
			writer.Header().Set("Proxy-Authenticate", `Basic realm="run"`)
			http.Error(writer, "this proxy serves one run", http.StatusProxyAuthRequired)
			return
		}
		if request.Method == http.MethodConnect {
			proxy.tunnel(writer, request, policy, transport, only)
			return
		}
		if request.URL.Scheme != "http" || request.URL.Host == "" || len(only) > 0 {
			http.Error(writer, "this address is not served", http.StatusForbidden)
			return
		}
		forward.ServeHTTP(writer, request)
	}), port)
	if err != nil {
		return nil, err
	}
	return proxy, nil
}

// URL is the proxy's address with the run's own password in it.
func (proxy *egressProxy) URL() string {
	return "http://run:" + proxy.token + "@" + net.JoinHostPort("127.0.0.1", itoa(proxy.Port))
}

func reaches(host string, only []string) bool {
	host = strings.ToLower(host)
	return len(only) == 0 || slices.ContainsFunc(only, func(name string) bool {
		name = strings.ToLower(name)
		return host == name || (strings.HasPrefix(name, ".") && strings.HasSuffix(host, name))
	})
}

func (proxy *egressProxy) tunnel(writer http.ResponseWriter, request *http.Request, policy safehttp.Policy, transport guardedTransport, only []string) {
	host, port, err := net.SplitHostPort(request.Host)
	if err != nil || port != "443" || !reaches(host, only) {
		http.Error(writer, "only https addresses on port 443 are served", http.StatusForbidden)
		return
	}
	if err := policy.CheckURL(&url.URL{Scheme: "https", Host: net.JoinHostPort(host, port)}); err != nil {
		http.Error(writer, clip(err.Error(), 400), http.StatusForbidden)
		return
	}
	upstream, err := transport.dial(request.Context(), "tcp", net.JoinHostPort(host, port))
	if err != nil {
		http.Error(writer, clip(safehttp.RedactError(err).Error(), 400), http.StatusBadGateway)
		return
	}
	defer upstream.Close()
	hijacker, ok := writer.(http.Hijacker)
	if !ok {
		http.Error(writer, "no tunnel can be opened", http.StatusInternalServerError)
		return
	}
	client, buffered, err := hijacker.Hijack()
	if err != nil {
		return
	}
	defer client.Close()
	if !proxy.track(client, upstream) {
		return
	}
	defer proxy.untrack(client, upstream)
	if _, err := client.Write([]byte("HTTP/1.1 200 Connection established\r\n\r\n")); err != nil {
		return
	}
	done := make(chan struct{}, 2)
	go func() { _, _ = io.Copy(upstream, buffered); done <- struct{}{} }()
	go func() { _, _ = io.Copy(client, upstream); done <- struct{}{} }()
	<-done
}

func (proxy *egressProxy) track(connections ...net.Conn) bool {
	proxy.mu.Lock()
	defer proxy.mu.Unlock()
	if proxy.closed {
		return false
	}
	for _, connection := range connections {
		proxy.tunnels[connection] = struct{}{}
	}
	return true
}

func (proxy *egressProxy) untrack(connections ...net.Conn) {
	proxy.mu.Lock()
	defer proxy.mu.Unlock()
	for _, connection := range connections {
		delete(proxy.tunnels, connection)
	}
}

// Close ends the proxy and every tunnel through it.
func (proxy *egressProxy) Close() {
	if proxy == nil {
		return
	}
	proxy.loopback.Close()
	proxy.mu.Lock()
	defer proxy.mu.Unlock()
	proxy.closed = true
	for connection := range proxy.tunnels {
		_ = connection.Close()
	}
}

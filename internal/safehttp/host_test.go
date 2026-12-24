package safehttp_test

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/safehttp"
)

// sentTo is one request as the network and the service saw it.
type sentTo struct{ dialled, host, serverName string }

// clientTo returns a client whose every connection ends at server, whatever
// host it asked for, with what that connection and its request named.
func clientTo(t *testing.T, server *httptest.Server) (*http.Client, *sentTo) {
	t.Helper()
	seen := &sentTo{}
	client := safehttp.NewClient(safehttp.DefaultPolicy())
	base := client.Transport.(interface{ Base() *http.Transport }).Base()
	base.DisableKeepAlives = true
	base.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		seen.dialled = address
		return new(net.Dialer).DialContext(ctx, network, server.Listener.Addr().String())
	}
	if server.TLS != nil {
		base.TLSClientConfig = server.Client().Transport.(*http.Transport).TLSClientConfig.Clone()
	}
	return client, seen
}

func hostEcho(seen **sentTo) http.HandlerFunc {
	return func(writer http.ResponseWriter, request *http.Request) {
		(*seen).host = request.Host
		if request.TLS != nil {
			(*seen).serverName = request.TLS.ServerName
		}
		if target := request.URL.Query().Get("to"); target != "" {
			http.Redirect(writer, request, target, http.StatusFound)
		}
	}
}

// TestTheHostHeaderNamesTheHostThePolicyMatched: a spelling the policy reads
// as an allowed name must not reach the service as another name, or one that
// decides by its Host header can be talked past.
func TestTheHostHeaderNamesTheHostThePolicyMatched(t *testing.T) {
	t.Parallel()
	for spelling, want := range map[string]sentTo{
		"app.internal:3000":         {dialled: "app.internal:3000", host: "app.internal:3000"},
		"App.INTERNAL:3000":         {dialled: "app.internal:3000", host: "app.internal:3000"},
		"app.internal.:3000":        {dialled: "app.internal.:3000", host: "app.internal:3000"},
		"ａｐｐ.internal:3000":         {dialled: "app.internal:3000", host: "app.internal:3000"},
		"app。internal:3000":         {dialled: "app.internal:3000", host: "app.internal:3000"},
		"a\u00adpp.internal:3000":   {dialled: "app.internal:3000", host: "app.internal:3000"},
		"%EF%BD%81pp.internal:3000": {dialled: "app.internal:3000", host: "app.internal:3000"},
		"app.internal:03000":        {dialled: "app.internal:3000", host: "app.internal:3000"},
		"app.internal":              {dialled: "app.internal:80", host: "app.internal"},
		"app.internal:":             {dialled: "app.internal:80", host: "app.internal"},
		"app.internal:80":           {dialled: "app.internal:80", host: "app.internal:80"},
		"BÜCHER.example":            {dialled: "xn--bcher-kva.example:80", host: "xn--bcher-kva.example"},
		"my_service:3000":           {dialled: "my_service:3000", host: "my_service:3000"},
		"127.0.0.1:3000":            {dialled: "127.0.0.1:3000", host: "127.0.0.1:3000"},
		"１２７.0.0.1:3000":            {dialled: "127.0.0.1:3000", host: "127.0.0.1:3000"},
		"127.0.0.1.:3000":           {dialled: "127.0.0.1:3000", host: "127.0.0.1:3000"},
		"[::ffff:127.0.0.1]:3000":   {dialled: "127.0.0.1:3000", host: "127.0.0.1:3000"},
		"[0:0:0:0:0:0:0:1]:3000":    {dialled: "[::1]:3000", host: "[::1]:3000"},
		"[2001:DB8::1]":             {dialled: "[2001:db8::1]:80", host: "[2001:db8::1]"},
		"[fe80::1%25eth0]:3000":     {dialled: "[fe80::1%eth0]:3000", host: "[fe80::1]:3000"},
	} {
		t.Run(spelling, func(t *testing.T) {
			t.Parallel()
			var seen *sentTo
			server := httptest.NewServer(hostEcho(&seen))
			t.Cleanup(server.Close)
			client, recorded := clientTo(t, server)
			seen = recorded

			address := "http://" + spelling + "/path?q=1"
			request, err := http.NewRequest(http.MethodGet, address, nil)
			if err != nil {
				t.Fatal(err)
			}
			asked := request.URL.String()
			response, err := client.Do(request)
			if err != nil {
				t.Fatalf("GET %q error = %v", address, err)
			}
			_ = response.Body.Close()
			if *seen != want {
				t.Errorf("GET %q was sent as %+v, want %+v", address, *seen, want)
			}
			if got := response.Request.URL.String(); got != asked {
				t.Errorf("the response is for %q, want the address asked for, %q", got, asked)
			}
		})
	}
}

// TestARedirectNamesTheHostThePolicyMatched: a service may answer with any
// spelling in its Location header.
func TestARedirectNamesTheHostThePolicyMatched(t *testing.T) {
	t.Parallel()
	var seen *sentTo
	server := httptest.NewServer(hostEcho(&seen))
	t.Cleanup(server.Close)
	client, recorded := clientTo(t, server)
	seen = recorded

	response, err := client.Get("http://other.example/?to=" + url.QueryEscape("http://ＡＰＰ.internal.:3000/next"))
	if err != nil {
		t.Fatal(err)
	}
	_ = response.Body.Close()
	if want := (sentTo{dialled: "app.internal.:3000", host: "app.internal:3000"}); *seen != want {
		t.Errorf("the redirect was sent as %+v, want %+v", *seen, want)
	}
}

// TestTheTLSNameIsTheHostThePolicyMatched, over HTTP/2 as well, where the host
// travels as :authority. The test certificate is for example.com.
func TestTheTLSNameIsTheHostThePolicyMatched(t *testing.T) {
	t.Parallel()
	for name, http2 := range map[string]bool{"HTTP/1.1": false, "HTTP/2.0": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var seen *sentTo
			server := httptest.NewUnstartedServer(hostEcho(&seen))
			server.EnableHTTP2 = http2
			server.StartTLS()
			t.Cleanup(server.Close)
			for _, spelling := range []string{"example.com", "EXAMPLE.com", "example.com.", "ｅxample.com"} {
				client, recorded := clientTo(t, server)
				seen = recorded
				response, err := client.Get("https://" + spelling + "/")
				if err != nil {
					t.Fatalf("Get(%q) error = %v", spelling, err)
				}
				_ = response.Body.Close()
				if response.Proto != name {
					t.Fatalf("Get(%q) used %s, want %s", spelling, response.Proto, name)
				}
				if seen.host != "example.com" || seen.serverName != "example.com" {
					t.Errorf("Get(%q) named host %q and TLS name %q, want example.com for both", spelling, seen.host, seen.serverName)
				}
			}
		})
	}
}

// TestACallersOwnHostIsNotSent: the policy checks the URL, so a Host beside it
// would be a name nothing has checked.
func TestACallersOwnHostIsNotSent(t *testing.T) {
	t.Parallel()
	var seen *sentTo
	server := httptest.NewServer(hostEcho(&seen))
	t.Cleanup(server.Close)
	client, recorded := clientTo(t, server)
	seen = recorded

	request, err := http.NewRequest(http.MethodPost, "http://App.internal:3000/", strings.NewReader("the body"))
	if err != nil {
		t.Fatal(err)
	}
	request.Host = "admin.internal"
	request.Header.Set("Host", "admin.internal")
	response, err := client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	_ = response.Body.Close()
	if seen.host != "app.internal:3000" {
		t.Errorf("the service saw host %q, want app.internal:3000", seen.host)
	}
	if request.Host != "admin.internal" || request.URL.Host != "App.internal:3000" {
		t.Errorf("the caller's request was changed to host %q, URL %q", request.Host, request.URL)
	}
}

// TestAGrantedEndpointSeesTheNameItWasGrantedBy is the whole path with the
// real dialer: the grant names localhost, and the workflow writes it its own
// way.
func TestAGrantedEndpointSeesTheNameItWasGrantedBy(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		_, _ = io.WriteString(writer, request.Host)
	}))
	t.Cleanup(server.Close)
	_, port, err := net.SplitHostPort(server.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	policy := safehttp.DefaultPolicy()
	policy.AllowedPrivateEndpoints = []string{"localhost:" + port}
	client := safehttp.NewClient(policy)
	for _, spelling := range []string{"localhost", "LocalHost", "ｌocalhost"} {
		response, err := client.Get("http://" + spelling + ":" + port + "/")
		if err != nil {
			t.Fatalf("Get(%q) error = %v", spelling, err)
		}
		body, err := io.ReadAll(response.Body)
		_ = response.Body.Close()
		if err != nil {
			t.Fatal(err)
		}
		if got, want := string(body), "localhost:"+port; got != want {
			t.Errorf("Get(%q): the service saw host %q, want %q", spelling, got, want)
		}
	}
}

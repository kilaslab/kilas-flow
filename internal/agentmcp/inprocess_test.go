package agentmcp

import (
	"bufio"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/auth"
)

func inProcessClient(api http.HandlerFunc) *http.Client {
	caller := httptest.NewRequest(http.MethodPost, "https://flows.example/mcp", nil)
	caller.RemoteAddr = "203.0.113.9:4000"
	caller.Header.Set("X-Forwarded-Proto", "https")
	caller.Header.Set("Authorization", "Bearer the-agents-key")

	return &http.Client{Transport: inProcess{api: api, caller: caller, principal: func(context.Context) (auth.Principal, error) {
		return auth.Principal{TenantID: "acme", KeyID: "key_1"}, nil
	}}}
}

func TestACallReachesTheAPIAsItsCallerWithNoToken(t *testing.T) {
	client := inProcessClient(func(w http.ResponseWriter, r *http.Request) {
		principal, _ := auth.AdmittedFrom(r.Context())
		if principal.TenantID != "acme" || principal.KeyID != "key_1" {
			t.Errorf("principal = %+v", principal)
		}
		if r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" {
			t.Errorf("a credential was handed on: %v", r.Header)
		}
		if r.RemoteAddr != "203.0.113.9:4000" || r.Host != "flows.example" || r.Header.Get("X-Forwarded-Proto") != "https" {
			t.Errorf("the caller is not the agent: %s %s", r.RemoteAddr, r.Host)
		}
		body, _ := io.ReadAll(r.Body)
		w.WriteHeader(http.StatusCreated)
		_, _ = io.WriteString(w, r.Method+" "+r.URL.RequestURI()+" "+string(body))
	})
	request, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, "http://kilasflow.invalid/api/v1/x?y=1", strings.NewReader("body"))
	request.Header.Set("Authorization", "Bearer something")
	response, err := client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = response.Body.Close() }()
	if got, _ := io.ReadAll(response.Body); response.StatusCode != http.StatusCreated || string(got) != "POST /api/v1/x?y=1 body" {
		t.Errorf("= %d %q", response.StatusCode, got)
	}
}

func TestAnEventStreamArrivesEventByEventAndEndsWithItsReader(t *testing.T) {
	ended := make(chan struct{})
	client := inProcessClient(func(w http.ResponseWriter, r *http.Request) {
		defer close(ended)
		_, _ = io.WriteString(w, "data: first\n")
		if err := http.NewResponseController(w).Flush(); err != nil {
			t.Errorf("Flush() = %v", err)
		}
		<-r.Context().Done()
	})
	response, err := client.Get("http://kilasflow.invalid/events")
	if err != nil {
		t.Fatal(err)
	}
	if line, err := bufio.NewReader(response.Body).ReadString('\n'); err != nil || line != "data: first\n" {
		t.Fatalf("= %q, %v before the stream has ended", line, err)
	}
	_ = response.Body.Close()
	<-ended
}

func TestAPanicIsAFailedCallAndNotTheServersEnd(t *testing.T) {
	response, err := inProcessClient(func(http.ResponseWriter, *http.Request) { panic("broken") }).Get("http://kilasflow.invalid/")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusInternalServerError {
		t.Errorf("= %d, want 500", response.StatusCode)
	}
}

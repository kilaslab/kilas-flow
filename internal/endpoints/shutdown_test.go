package endpoints_test

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/endpoints"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/shutdown"
)

// honouringStore is the fake store answering as a database does: a lookup on an
// ended context fails with the context's error. beforeLookup runs first, so a
// test can stop the server in the middle of matching.
type honouringStore struct {
	*fakeStore
	beforeLookup func()
	lookups      int
}

func (store *honouringStore) TenantForEndpointHandle(ctx context.Context, handle string) (string, error) {
	store.lookups++
	if store.beforeLookup != nil {
		store.beforeLookup()
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	return store.fakeStore.TenantForEndpointHandle(ctx, handle)
}

func (store *honouringStore) Endpoints(ctx context.Context, tenant repository.TenantScope) ([]repository.WebhookBinding, error) {
	store.lookups++
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return store.fakeStore.Endpoints(ctx, tenant)
}

// handedOver is the pipeline: it records the request it was handed, so a test
// can see whether the stop still shows on it.
type handedOver struct {
	calls    int
	stopping bool
}

func (pipeline *handedOver) ServeEndpoint(w http.ResponseWriter, r *http.Request, _ repository.WebhookBinding, _ map[string]any) {
	pipeline.calls++
	pipeline.stopping = shutdown.Stopping(r.Context())
	w.WriteHeader(http.StatusAccepted)
}

// writeWatcher records whether the router wrote anything at all.
type writeWatcher struct {
	*httptest.ResponseRecorder
	wrote bool
}

func (w *writeWatcher) WriteHeader(status int) {
	w.wrote = true
	w.ResponseRecorder.WriteHeader(status)
}

func (w *writeWatcher) Write(body []byte) (int, error) {
	w.wrote = true
	return w.ResponseRecorder.Write(body)
}

// serveReleased serves one request through shutdown.Release, as api.Server
// does, with the stop and the client in the test's hands.
func serveReleased(router http.Handler, stopping, client context.Context, target string) *writeWatcher {
	request := httptest.NewRequest(http.MethodPost, target, nil).WithContext(client)
	response := &writeWatcher{ResponseRecorder: httptest.NewRecorder()}
	shutdown.Release(stopping, router).ServeHTTP(response, request)
	return response
}

// A request that reaches a stopping server used to be matched on its ended
// context: the lookup failed, the router logged a routing fault and answered
// 404, for an endpoint that exists.
func TestRouterRefusesARequestArrivingAfterTheSignalForRetry(t *testing.T) {
	for name, target := range map[string]string{
		"an endpoint that exists": "/endpoints/acme000001/v1/users",
		"a path nothing serves":   "/endpoints/acme000001/v1/nothing",
	} {
		t.Run(name, func(t *testing.T) {
			store := &honouringStore{fakeStore: usersStore()}
			pipeline := &handedOver{}
			logged := &bytes.Buffer{}
			router := endpoints.NewRouter(store, pipeline, nil).
				WithLogger(slog.New(slog.NewTextHandler(logged, &slog.HandlerOptions{Level: slog.LevelWarn})))

			stopping, stop := context.WithCancelCause(context.Background())
			stop(shutdown.Cause(time.Now(), time.Minute))
			response := serveReleased(router, stopping, context.Background(), target)

			if response.Code != http.StatusServiceUnavailable {
				t.Fatalf("status = %d %s, want 503", response.Code, response.Body)
			}
			if got := response.Header().Get("Retry-After"); got != "5" {
				t.Errorf("Retry-After = %q, want 5: nothing ran, so a retry is safe", got)
			}
			if got := response.Header().Get("Content-Type"); got != "application/problem+json" {
				t.Errorf("Content-Type = %q, want a problem body", got)
			}
			var body struct {
				Detail string `json:"detail"`
			}
			if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil || body.Detail != shutdown.NotAcceptedDetail {
				t.Errorf("body = %s (%v), want the not-accepted detail", response.Body, err)
			}
			if store.lookups != 0 || pipeline.calls != 0 {
				t.Errorf("lookups = %d, pipeline calls = %d, want neither once the server is stopping", store.lookups, pipeline.calls)
			}
			if logged.Len() != 0 {
				t.Errorf("the stop was logged as a fault:\n%s", logged)
			}
		})
	}
}

// The signal lands while the router is matching. Matching only reads, so it
// finishes; the pipeline gets the request as it came, with the stop still on
// its context, and decides there whether a stopping server accepts it.
func TestRouterFinishesMatchingWhenTheSignalLandsMidwayAndHandsTheStopOn(t *testing.T) {
	stopping, stop := context.WithCancelCause(context.Background())
	defer stop(nil)
	store := &honouringStore{fakeStore: usersStore()}
	pipeline := &handedOver{}
	logged := &bytes.Buffer{}
	router := endpoints.NewRouter(store, pipeline, nil).
		WithLogger(slog.New(slog.NewTextHandler(logged, &slog.HandlerOptions{Level: slog.LevelWarn})))

	// The stop reaches the request on another goroutine; the router must not
	// depend on whether it has by the time it reads.
	request := httptest.NewRequest(http.MethodPost, "/endpoints/acme000001/v1/users", nil)
	response := &writeWatcher{ResponseRecorder: httptest.NewRecorder()}
	shutdown.Release(stopping, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		released := r.Context()
		store.beforeLookup = func() {
			stop(shutdown.Cause(time.Now(), time.Minute))
			select {
			case <-released.Done():
			case <-time.After(10 * time.Second):
				t.Error("the stop never reached the request")
			}
		}
		router.ServeHTTP(w, r)
	})).ServeHTTP(response, request)

	if response.Code != http.StatusAccepted || pipeline.calls != 1 {
		t.Fatalf("status = %d %s, pipeline calls = %d, want the matched endpoint handed on", response.Code, response.Body, pipeline.calls)
	}
	if !pipeline.stopping {
		t.Error("the pipeline was handed a request without the stop on it, so it would accept a delivery a stopping server must refuse")
	}
	if logged.Len() != 0 {
		t.Errorf("the stop was logged as a routing fault:\n%s", logged)
	}
}

func TestRouterWritesNothingToAClientThatHasLeft(t *testing.T) {
	stopping, stop := context.WithCancelCause(context.Background())
	defer stop(nil)
	client, leave := context.WithCancel(context.Background())
	leave()
	store := &honouringStore{fakeStore: usersStore()}
	pipeline := &handedOver{}

	response := serveReleased(endpoints.NewRouter(store, pipeline, nil), stopping, client, "/endpoints/acme000001/v1/users")
	if response.wrote {
		t.Errorf("the router wrote %d %s to a client that had left", response.Code, response.Body)
	}
	if pipeline.calls != 0 {
		t.Error("the router ran the pipeline for a client that had left")
	}
}

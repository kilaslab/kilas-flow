package webhook_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/webhook"
)

// A sender told 404 takes the address for gone, and many stop sending. A
// database that is away says nothing about the address, so the delivery is
// answered as one to send again.
func TestADeliveryIsToldToTryAgainWhileTheDatabaseIsAway(t *testing.T) {
	h := newHarness(t)
	active := h.activate(t, webhookDocument("Orders", map[string]any{
		"path": "orders", "httpMethod": http.MethodPost, "responseMode": "immediate",
	}))
	address := h.url(t, active)
	connection, err := h.db.DB.DB()
	if err != nil {
		t.Fatalf("DB() error = %v", err)
	}
	if err := connection.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}

	for name, request := range map[string]*http.Request{
		"a delivery":               httptest.NewRequest(http.MethodPost, address, strings.NewReader(`{}`)),
		"a page":                   httptest.NewRequest(http.MethodGet, address, nil),
		"a probe":                  httptest.NewRequest(http.MethodHead, address, nil),
		"a preflight":              httptest.NewRequest(http.MethodOptions, address, nil),
		"an address nobody serves": httptest.NewRequest(http.MethodPost, "/webhook/0123456789abcdef", nil),
	} {
		recorder := httptest.NewRecorder()
		h.handler.ServeHTTP(recorder, request)
		// The last one too: were it 404, the answers would tell a caller
		// which addresses exist.
		if recorder.Code != http.StatusServiceUnavailable {
			t.Errorf("%s with the database away = %d, want 503 (%s)", name, recorder.Code, recorder.Body)
		}
		if recorder.Header().Get("Retry-After") == "" {
			t.Errorf("%s was not told when to try again", name)
		}
		if strings.Contains(recorder.Body.String(), "sql") {
			t.Errorf("%s was told what failed inside: %s", name, recorder.Body)
		}
	}
}

// A form's page and its submission are two methods of one address, so its
// page is looked up on its own and has to say the same.
func TestAFormIsNotCalledMissingWhileTheDatabaseIsAway(t *testing.T) {
	waits := newCustomFormWaits(t, webhook.Form{Title: "Order"})
	pages := webhook.NewFormWaiting(unreadableWaits{waits}, webhook.Limits{})
	for method, form := range map[string]url.Values{http.MethodGet: nil, http.MethodPost: {"Name": {"Ada"}}} {
		answer := customFormRequest(t, pages, method, form, nil)
		if answer.Code != http.StatusServiceUnavailable || answer.Header().Get("Retry-After") == "" {
			t.Errorf("%s of a waiting page that could not be read = %d, Retry-After %q", method, answer.Code, answer.Header().Get("Retry-After"))
		}
		if strings.Contains(answer.Body.String(), "connection refused") {
			t.Errorf("%s was told what failed inside: %s", method, answer.Body)
		}
	}
	if len(waits.resumed) != 0 {
		t.Error("a submission nobody could place resumed a run")
	}
}

type unreadableWaits struct{ *customFormWaits }

func (unreadableWaits) WaitInfo(context.Context, string, string) (repository.Wait, error) {
	return repository.Wait{}, errors.New("lookup suspended wait: connection refused")
}

// Whether a chat's caller is signed in is a lookup too. A 401 would show the
// sign-in page to somebody who is signed in.
func TestAChatDoesNotAskForASignInItCouldNotCheck(t *testing.T) {
	site := newChatSite(t, nil, webhook.Limits{}, func(handler *webhook.Handler) {
		handler.WithChatIdentity(webhook.ChatIdentityFunc(func(*http.Request, string, string) (webhook.ChatCaller, bool, error) {
			return webhook.ChatCaller{}, false, repository.ErrUnavailable
		}))
	})
	stored := site.activate(t, chatDocument("Members", publicChat(nil, map[string]any{"authentication": webhook.ChatAuthUser}), replyNode("reply", "hi")))
	address := site.url(t, stored)
	for name, request := range map[string]*http.Request{
		"a message": chatPost(address, helloMessage),
		"the page":  httptest.NewRequest(http.MethodGet, address, nil),
	} {
		answer := site.serve(request)
		if answer.Code != http.StatusServiceUnavailable || answer.Header().Get("Retry-After") == "" {
			t.Errorf("%s = %d, Retry-After %q, want 503 and a time to try again", name, answer.Code, answer.Header().Get("Retry-After"))
		}
	}
}

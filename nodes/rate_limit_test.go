package nodes_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// limitOnce makes a stand-in refuse its second request as one too many, the way
// a service does in the middle of a batch.
func limitOnce(server *httptest.Server) {
	serve := server.Config.Handler
	var asked atomic.Int64
	server.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if asked.Add(1) == 2 {
			w.Header().Set("Retry-After", "0")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		serve.ServeHTTP(w, r)
	})
}

// TestARateLimitInTheMiddleOfABatchIsWaitedOut: failing there would lose the
// rest of the items, and running the workflow again would send the first ones
// a second time.
func TestARateLimitInTheMiddleOfABatchIsWaitedOut(t *testing.T) {
	items := sheetItems(map[string]any{"n": "1"}, map[string]any{"n": "2"}, map[string]any{"n": "3"})
	input := map[string]any{"mode": "expression", "value": "{{ $json.n }}"}

	t.Run("Discord", func(t *testing.T) {
		stub := newChatStub(t, func(chatCall) (int, string) { return http.StatusOK, `{"id":"900"}` })
		limitOnce(stub.Server)
		output, err := nodes.NewDiscordExecutorAt(stub.policy(t), stub.URL, "http").Execute(context.Background(),
			chatIR(nodes.DiscordNodeType, nodes.DiscordBotCredentialType, map[string]any{
				"authentication": "botToken", "resource": "message", "operation": "send", "channelId": "1168516240332034067", "content": input,
			}), workflow.NodeInput{"main": items},
			engine.Request{Credentials: chatCredentials{"cred": scopedTo(stub, nodes.DiscordBotCredentialType, map[string]string{"botToken": "bot-token"})}})
		if err != nil || len(output[0]) != 3 {
			t.Fatalf("output = %v, error %v, want three messages sent", output, err)
		}
		for index, call := range stub.received() {
			if call.Body["content"] != items[index].JSON["n"] {
				t.Errorf("message %d is %v, want each sent once and in order", index, call.Body["content"])
			}
		}
	})
	t.Run("Outlook", func(t *testing.T) {
		fake := newFakeGraph(t, func(outlookCall, string) (int, any) { return http.StatusOK, map[string]any{"id": "m"} })
		limitOnce(fake.server)
		output, err := fake.run(t, map[string]any{"resource": "message", "operation": "delete", "messageId": input},
			workflow.NodeInput{"main": items}, engine.Request{})
		if err != nil || len(output[0]) != 3 || len(fake.received()) != 3 {
			t.Fatalf("output = %v, error %v, want three messages deleted", output, err)
		}
	})
	t.Run("Google Sheets", func(t *testing.T) {
		setup := newSheetsSetup(t)
		setup.peopleTab()
		limitOnce(setup.fake.server)
		if rows := setup.run(t, sheetsParams("read", nil), nil); len(rows) != 4 {
			t.Fatalf("read %d rows, want 4", len(rows))
		}
	})
}

// Google refuses a call for its rate with a 403 as well as with a 429, and its
// guides say to meet both the same way. A 403 for another reason is final.
func TestAGoogleRateLimitAnsweredWith403IsWaitedOut(t *testing.T) {
	refuse := func(reason, message string) map[string]any {
		return map[string]any{"error": map[string]any{"code": 403, "message": message,
			"errors": []any{map[string]any{"domain": "usageLimits", "reason": reason, "message": message}}}}
	}
	for reason, waited := range map[string]bool{"userRateLimitExceeded": true, "rateLimitExceeded": true, "sharingRateLimitExceeded": false, "quotaExceeded": false, "forbidden": false} {
		t.Run(reason, func(t *testing.T) {
			fake := newFakeCalendar(t)
			asked := 0
			fake.on("DELETE /calendar/v3/calendars/primary/events/a", func(fakeGoogleCall) (int, any) {
				if asked++; asked == 1 {
					return http.StatusForbidden, refuse(reason, "Refused.")
				}
				return http.StatusNoContent, nil
			})
			items, err := runCalendar(t, fake, "", map[string]any{"operation": "delete", "calendar": "primary", "eventId": "a"})
			if waited && (err != nil || len(items) != 1 || asked != 2) {
				t.Fatalf("items = %v, error %v after %d calls, want the event deleted at the second", items, err, asked)
			}
			if !waited && (err == nil || asked != 1) {
				t.Fatalf("error %v after %d calls, want the refusal at once", err, asked)
			}
		})
	}
}

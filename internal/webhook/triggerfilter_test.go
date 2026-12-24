package webhook_test

import (
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/metrics"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/triggerfilter"
	"github.com/kilaslab/kilas-flow/internal/webhook"
)

// channelOnly is a trigger filter admitting deliveries whose body names one
// channel, written the way the editor saves an IF condition.
func channelOnly(channel string) map[string]any {
	return map[string]any{
		"combinator": "and",
		"options":    map[string]any{"caseSensitive": true, "typeValidation": "loose"},
		"conditions": []any{
			map[string]any{
				"leftValue":  map[string]any{"mode": "expression", "value": "{{ $json.body.channel }}"},
				"rightValue": channel,
				"operator":   map[string]any{"type": "string", "operation": "equals"},
			},
		},
	}
}

// A delivery the author's trigger filter rejects is acknowledged 200
// "filtered", creates no execution, and is counted as filtered; one it admits
// queues a run as before.
func TestTriggerFilterDropsNonMatchingDeliveriesBeforeQueueing(t *testing.T) {
	recorder := &outcomeRecorder{}
	base := newHarness(t)
	base.handler = webhook.NewHandler(base.workflows, base.runner, base.credentials, nil, webhook.DefaultLimits()).
		WithTriggers(webhook.NewRegistry()).
		WithMetrics(recorder)

	stored := base.activate(t, webhookDocument("Filtered by channel", map[string]any{
		"path": "inbound", "httpMethod": http.MethodPost, "responseMode": "immediate",
		triggerfilter.ParameterKey: channelOnly("whatsapp"),
	}))
	deliver := func(body string) *httptest.ResponseRecorder {
		t.Helper()
		response := httptest.NewRecorder()
		request := httptest.NewRequest(http.MethodPost, base.url(t, stored), strings.NewReader(body))
		request.Header.Set("Content-Type", "application/json")
		base.handler.ServeHTTP(response, request)
		return response
	}

	rejected := deliver(`{"channel":"email","text":"hi"}`)
	if rejected.Code != http.StatusOK {
		t.Fatalf("the filtered delivery answered %d (body: %s), want 200", rejected.Code, rejected.Body)
	}
	var answer map[string]any
	if err := json.Unmarshal(rejected.Body.Bytes(), &answer); err != nil {
		t.Fatalf("decode the filtered answer: %v (body: %s)", err, rejected.Body)
	}
	if answer["filtered"] != true {
		t.Fatalf("the filtered answer = %v, want filtered: true", answer)
	}
	if reason, _ := answer["reason"].(string); !strings.Contains(reason, "trigger filter") {
		t.Fatalf("the filtered reason = %q, want it to name the trigger filter", reason)
	}
	if queued := base.queuedCount(); queued != 0 {
		t.Fatalf("a filtered delivery queued %d executions, want none", queued)
	}

	if admitted := deliver(`{"channel":"whatsapp","text":"hi"}`); admitted.Code != http.StatusOK {
		t.Fatalf("the matching delivery answered %d (body: %s), want 200", admitted.Code, admitted.Body)
	}
	if queued := base.queuedCount(); queued != 1 {
		t.Fatalf("the matching delivery queued %d executions, want exactly one", queued)
	}

	want := []string{
		base.tenant.ID + " " + metrics.WebhookFiltered,
		base.tenant.ID + " " + metrics.WebhookAccepted,
	}
	outcomes := recorder.outcomes()
	if len(outcomes) != len(want) {
		t.Fatalf("the reported outcomes = %v, want %v", outcomes, want)
	}
	for index, entry := range want {
		if outcomes[index] != entry {
			t.Errorf("outcomes[%d] = %q, want %q", index, outcomes[index], entry)
		}
	}
}

// `$today` in a trigger's filter is the day the run itself would see: the
// workflow's zone, then the instance's. At 03:00 in Jakarta UTC still has the
// day before, and the delivery was filtered out.
func TestTriggerFilterReadsTheClockInTheWorkflowsZone(t *testing.T) {
	store := &unreadableVersions{}
	h := newHarnessWith(t, func(deps *engine.ServiceDeps) {
		deps.DefaultTimezone = "Asia/Tokyo"
		store.GORMExecutionStore = deps.Executions.(*repository.GORMExecutionStore)
		deps.Executions = store
	})
	h.handler.(*webhook.Handler).WithFilterClockForTest(func() time.Time {
		return time.Date(2026, 12, 23, 20, 0, 0, 0, time.UTC)
	})
	deliver := func(t *testing.T, settings map[string]any, hour int) *httptest.ResponseRecorder {
		t.Helper()
		document := webhookDocument("By the clock", map[string]any{
			"path": "inbound", "httpMethod": http.MethodPost, "responseMode": "immediate",
			triggerfilter.ParameterKey: map[string]any{"combinator": "and", "conditions": []any{
				map[string]any{
					"leftValue": map[string]any{"mode": "expression", "value": "{{ $today.day }}"}, "rightValue": 24,
					"operator": map[string]any{"type": "number", "operation": "equals"},
				},
				map[string]any{
					"leftValue": map[string]any{"mode": "expression", "value": "{{ $now.hour }}"}, "rightValue": hour,
					"operator": map[string]any{"type": "number", "operation": "equals"},
				},
			}},
		})
		document.Settings = settings
		response := httptest.NewRecorder()
		h.handler.ServeHTTP(response, httptest.NewRequest(http.MethodPost, h.url(t, h.activate(t, document)), strings.NewReader(`{}`)))
		return response
	}
	for name, test := range map[string]struct {
		settings map[string]any
		hour     int
	}{
		"its own zone":        {map[string]any{"timezone": "Asia/Jakarta"}, 3},
		"the instance's zone": {map[string]any{}, 5},
		"n8n's DEFAULT":       {map[string]any{"timezone": "DEFAULT"}, 5},
	} {
		t.Run(name, func(t *testing.T) {
			before := h.queuedCount()
			response := deliver(t, test.settings, test.hour)
			if response.Code != http.StatusOK || h.queuedCount() != before+1 {
				t.Fatalf("the delivery answered %d %s and queued %d, want one run", response.Code, response.Body, h.queuedCount()-before)
			}
		})
	}

	// Without the zone nothing is known about the event, so the sender is told
	// to come back, and not that its event was unwanted.
	store.away.Store(true)
	before := h.queuedCount()
	response := deliver(t, map[string]any{"timezone": "Asia/Jakarta"}, 3)
	if response.Code != http.StatusServiceUnavailable || response.Header().Get("Retry-After") == "" || h.queuedCount() != before {
		t.Fatalf("while the database is away the delivery answered %d %s, want 503 and a time to retry", response.Code, response.Body)
	}
}

// The filter reads the files of the request the run would get, by the names an
// expression in the workflow has for them.
func TestTriggerFilterReadsTheFilesOfTheRequest(t *testing.T) {
	site := newUploadSite(t, webhook.Limits{}, 1<<20)
	stored := site.activate(t, webhookDocument("Only PDFs", map[string]any{
		"path": "inbound", "httpMethod": http.MethodPost, "responseMode": "immediate", "options": map[string]any{"receiveFiles": true},
		triggerfilter.ParameterKey: map[string]any{"combinator": "and", "conditions": []any{map[string]any{
			"leftValue": map[string]any{"mode": "expression", "value": "{{ $binary.cv?.mimeType }}"}, "rightValue": "application/pdf",
			"operator": map[string]any{"type": "string", "operation": "equals"},
		}}},
	}))
	for file, want := range map[string]int{"cv.pdf": 1, "cv.png": 0} {
		before := site.queuedCount()
		var body bytes.Buffer
		writer := multipart.NewWriter(&body)
		part, err := writer.CreateFormFile("cv", file)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = part.Write([]byte("contents"))
		_ = writer.Close()
		request := httptest.NewRequest(http.MethodPost, site.url(t, stored), &body)
		request.Header.Set("Content-Type", writer.FormDataContentType())
		response := site.serve(request)
		if response.Code != http.StatusOK || site.queuedCount()-before != want {
			t.Errorf("%s: answered %d %s and queued %d, want %d", file, response.Code, response.Body, site.queuedCount()-before, want)
		}
	}
}

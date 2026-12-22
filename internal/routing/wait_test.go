package routing_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/routing"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

const waitResumeURL = "https://flow.example/resume/token-1"

// waitService is a service that accepts a question and answers later: it
// records what it was asked and answers with the status it is set to.
type waitService struct {
	*httptest.Server
	status int
	asked  []map[string]any
}

func newWaitService(t *testing.T) *waitService {
	t.Helper()
	service := &waitService{status: http.StatusCreated}
	service.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		service.asked = append(service.asked, body)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(service.status)
		_, _ = w.Write([]byte(`{"session":"s-1"}`))
	}))
	t.Cleanup(service.Close)
	return service
}

// waitRouting sends `text` and waits for `chatId` minutes, the two string
// parameters the shared test pack has.
func waitRouting(baseURL, resumeURL, seconds string) *routing.Node {
	return &routing.Node{
		Type: packType, Version: workflow.V(1), Defaults: routing.Request{BaseURL: baseURL},
		Options: map[string]map[string]routing.Routing{"operation": {"send": {
			Request: &routing.Request{Method: "POST", URL: "/ask"},
			Sends:   []routing.Send{{From: "text", Type: "body", Property: "question"}},
			Wait:    &routing.Wait{ResumeURL: resumeURL, Seconds: seconds},
		}}},
	}
}

func TestAWaitingOperationSendsTheResumeURLAndSuspends(t *testing.T) {
	now := time.Date(2026, 12, 22, 9, 0, 0, 0, time.UTC)
	for name, test := range map[string]struct {
		resumeURL, seconds string
		wantBody           map[string]any
		wantExpiry         time.Time
	}{
		"at the top": {"resume_url", "{{ $parameter.chatId * 60 }}",
			map[string]any{"question": "Name?", "resume_url": waitResumeURL}, now.Add(5 * time.Minute)},
		"nested, with a fixed limit": {"callback.url", "90",
			map[string]any{"question": "Name?", "callback": map[string]any{"url": waitResumeURL}}, now.Add(90 * time.Second)},
		"no limit of its own": {"resume_url", "",
			map[string]any{"question": "Name?", "resume_url": waitResumeURL}, time.Time{}},
	} {
		t.Run(name, func(t *testing.T) {
			service := newWaitService(t)
			harness := newHarness(t, localPolicy(), waitRouting(service.URL, test.resumeURL, test.seconds))
			request := engine.Request{Now: func() time.Time { return now }}
			request.Execution.ResumeURL = waitResumeURL
			output, err := harness.executor.Execute(context.Background(),
				packNode(t, harness.registry, map[string]any{"resource": "message", "operation": "send", "chatId": "5", "text": "Name?"}, nil),
				workflow.NodeInput{"main": {{JSON: map[string]any{}}}}, request)

			var suspended *engine.SuspendError
			if !errors.As(err, &suspended) {
				t.Fatalf("Execute() = (%v, %v), want a suspension", output, err)
			}
			if suspended.Mode != engine.WaitModeCallback || !suspended.ExpiresAt.Equal(test.wantExpiry) {
				t.Errorf("suspension = %s until %s, want callback until %s", suspended.Mode, suspended.ExpiresAt, test.wantExpiry)
			}
			if len(service.asked) != 1 || !reflect.DeepEqual(service.asked[0], test.wantBody) {
				t.Errorf("asked = %v, want one %v", service.asked, test.wantBody)
			}
		})
	}
}

// Whatever makes the answer impossible is found before the service is asked.
func TestAWaitingOperationRefusesBeforeItAsks(t *testing.T) {
	one := workflow.NodeInput{"main": {{JSON: map[string]any{}}}}
	stored := engine.Request{}
	stored.Execution.ResumeURL = waitResumeURL
	with := func(change func(*engine.Request)) engine.Request {
		request := stored
		change(&request)
		return request
	}
	for name, test := range map[string]struct {
		seconds string
		input   workflow.NodeInput
		request engine.Request
		says    string
	}{
		"several items": {"60", workflow.NodeInput{"main": {{}, {}}}, stored, "was given 2 items"},
		"an agent's tool": {"60", one, with(func(r *engine.Request) { r.FromAIArguments = map[string]any{} }),
			"cannot run as an agent's tool"},
		"a called workflow": {"60", one, with(func(r *engine.Request) { r.Execution.ParentID = "exec_0" }), "cannot wait"},
		"no resume URL":     {"60", one, engine.Request{}, "only a stored execution has"},
		"a bare path": {"60", one, with(func(r *engine.Request) { r.Execution.ResumeURL = "/resume/token-1" }),
			"KILASFLOW_SERVER_PUBLIC_URL"},
		"a wait of nothing":   {"0", one, stored, "above zero"},
		"a wait that is text": {"{{ $parameter.text }}", one, stored, `not "Name?"`},
		"too long a wait":     {"604801", one, stored, "longer than this server's limit"},
	} {
		t.Run(name, func(t *testing.T) {
			service := newWaitService(t)
			harness := newHarness(t, localPolicy(), waitRouting(service.URL, "resume_url", test.seconds))
			_, err := harness.executor.Execute(context.Background(),
				packNode(t, harness.registry, map[string]any{"resource": "message", "operation": "send", "text": "Name?"}, nil),
				test.input, test.request)
			var suspended *engine.SuspendError
			if err == nil || errors.As(err, &suspended) || !strings.Contains(err.Error(), test.says) {
				t.Errorf("Execute() error = %v, want a refusal saying %q", err, test.says)
			}
			if len(service.asked) != 0 {
				t.Errorf("the service was asked %v before the refusal", service.asked)
			}
		})
	}
}

// A service that refuses the question fails the node; the run does not wait
// for an answer nobody will give.
func TestAWaitingOperationFailsWhenTheServiceRefuses(t *testing.T) {
	service := newWaitService(t)
	service.status = http.StatusConflict
	harness := newHarness(t, localPolicy(), waitRouting(service.URL, "resume_url", "60"))
	request := engine.Request{}
	request.Execution.ResumeURL = waitResumeURL
	_, err := harness.executor.Execute(context.Background(),
		packNode(t, harness.registry, map[string]any{"resource": "message", "operation": "send", "text": "Name?"}, nil),
		workflow.NodeInput{"main": {{JSON: map[string]any{}}}}, request)
	var suspended *engine.SuspendError
	if err == nil || errors.As(err, &suspended) || !strings.Contains(err.Error(), "409") {
		t.Errorf("Execute() error = %v, want the service's 409", err)
	}
}

func TestRegistrationRefusesAWaitNobodyCouldAnswer(t *testing.T) {
	for name, routed := range map[string]routing.Routing{
		"no property for the URL": {Wait: &routing.Wait{Seconds: "60"}},
		"an output of its own": {Wait: &routing.Wait{ResumeURL: "url"},
			Output: &routing.Output{MaxResults: 1}},
		"a native operation": {Wait: &routing.Wait{ResumeURL: "url"}, Native: true},
	} {
		description := &routing.Node{Type: packType, Version: workflow.V(1), Properties: map[string]routing.Routing{"text": routed}}
		if err := routing.NewRegistry().Register(description); err == nil {
			t.Errorf("%s was registered", name)
		}
	}
}

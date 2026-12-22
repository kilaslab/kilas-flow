package routing_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strconv"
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
	body   string
	header http.Header
	asked  []map[string]any
}

// resumeToken takes the resume URL out of what was asked, checks that it is one
// of this server's and is not the run's own, and returns its token.
func (service *waitService) resumeToken(t *testing.T, index int, path ...string) string {
	t.Helper()
	object := service.asked[index]
	for _, name := range path[:len(path)-1] {
		object, _ = object[name].(map[string]any)
	}
	address, _ := object[path[len(path)-1]].(string)
	token, found := strings.CutPrefix(address, "https://flow.example/resume/")
	if !found || len(token) < 20 || strings.Contains(token, "/") {
		t.Fatalf("resume URL = %q, want a new one on this server", address)
	}
	object[path[len(path)-1]] = "<url>"
	return token
}

func newWaitService(t *testing.T) *waitService {
	t.Helper()
	service := &waitService{status: http.StatusCreated, body: `{"session":"s-1"}`, header: http.Header{}}
	service.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		service.asked = append(service.asked, body)
		w.Header().Set("Content-Type", "application/json")
		for name, values := range service.header {
			w.Header()[name] = values
		}
		w.WriteHeader(service.status)
		_, _ = w.Write([]byte(service.body))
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
			Wait:    &routing.Wait{ResumeURL: resumeURL, Seconds: routing.WaitSeconds(seconds)},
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
			map[string]any{"question": "Name?", "resume_url": "<url>"}, now.Add(5 * time.Minute)},
		"nested, with a fixed limit": {"callback.url", "90",
			map[string]any{"question": "Name?", "callback": map[string]any{"url": "<url>"}}, now.Add(90 * time.Second)},
		"no limit of its own": {"resume_url", "",
			map[string]any{"question": "Name?", "resume_url": "<url>"}, time.Time{}},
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
			if len(service.asked) != 1 {
				t.Fatalf("asked %d times, want once", len(service.asked))
			}
			if token := service.resumeToken(t, 0, strings.Split(test.resumeURL, ".")...); suspended.Ticket == nil || suspended.Ticket.Token != token {
				t.Errorf("the run waits on %+v, want the token that went out", suspended.Ticket)
			}
			if !reflect.DeepEqual(service.asked[0], test.wantBody) {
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
		"a wait of nothing":   {"{{ 0 }}", one, stored, "above zero"},
		"a wait that is text": {"{{ $parameter.text }}", one, stored, `not "Name?"`},
		"too long a wait":     {"{{ 604801 }}", one, stored, "longer than this server's limit"},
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

// askOnce runs the shared waiting operation once against service.
func askOnce(t *testing.T, service *waitService) error {
	t.Helper()
	harness := newHarness(t, localPolicy(), waitRouting(service.URL, "resume_url", "60"))
	request := engine.Request{}
	request.Execution.ResumeURL = waitResumeURL
	_, err := harness.executor.Execute(context.Background(),
		packNode(t, harness.registry, map[string]any{"resource": "message", "operation": "send", "text": "Name?"}, nil),
		workflow.NodeInput{"main": {{JSON: map[string]any{}}}}, request)
	return err
}

// Only a 2xx means the question was taken. Anything else fails the node, a
// redirect included: following one would GET another page and call that asked.
func TestAWaitingOperationFailsUnlessTheServiceAccepts(t *testing.T) {
	for _, status := range []int{http.StatusConflict, http.StatusInternalServerError, http.StatusFound, http.StatusSeeOther, http.StatusNotModified} {
		service := newWaitService(t)
		service.status = status
		service.header.Set("Location", "/login")
		err := askOnce(t, service)
		var suspended *engine.SuspendError
		if err == nil || errors.As(err, &suspended) || !strings.Contains(err.Error(), strconv.Itoa(status)) {
			t.Errorf("%d: Execute() error = %v, want it named", status, err)
		}
		if len(service.asked) != 1 {
			t.Errorf("%d: the service got %d requests, want one", status, len(service.asked))
		}
	}
}

// The status says the question was taken, whatever the body looks like: failing
// here would leave a question out that nobody waits for.
func TestAWaitingOperationIgnoresTheResponseBody(t *testing.T) {
	for _, body := range []string{"OK", "", "{not json", strings.Repeat("x", 1<<20)} {
		service := newWaitService(t)
		service.body = body
		var suspended *engine.SuspendError
		if err := askOnce(t, service); !errors.As(err, &suspended) {
			t.Errorf("a body of %d bytes: Execute() error = %v, want a suspension", len(body), err)
		}
	}
}

// Two questions of one run never share a resume URL: the first may have gone
// out and failed on our side, and its answer must not be taken as the second's.
func TestEachQuestionHasItsOwnResumeURL(t *testing.T) {
	service := newWaitService(t)
	_, _ = askOnce(t, service), askOnce(t, service)
	if first, second := service.resumeToken(t, 0, "resume_url"), service.resumeToken(t, 1, "resume_url"); first == second {
		t.Errorf("both questions carried %s", first)
	}
}

func TestRegistrationRefusesAWaitNobodyCouldAnswer(t *testing.T) {
	post := &routing.Request{Method: "POST", URL: "/ask"}
	for name, routed := range map[string]routing.Routing{
		"no property for the URL": {Request: post, Wait: &routing.Wait{Seconds: "60"}},
		"an empty path segment":   {Request: post, Wait: &routing.Wait{ResumeURL: "callback."}},
		"a GET":                   {Request: &routing.Request{Method: "get"}, Wait: &routing.Wait{ResumeURL: "url"}},
		"no method":               {Wait: &routing.Wait{ResumeURL: "url"}},
		"a wait of nothing":       {Request: post, Wait: &routing.Wait{ResumeURL: "url", Seconds: "0"}},
		"a wait that is text":     {Request: post, Wait: &routing.Wait{ResumeURL: "url", Seconds: "soon"}},
		"over a week":             {Request: post, Wait: &routing.Wait{ResumeURL: "url", Seconds: "604801"}},
		"an output of its own":    {Request: post, Wait: &routing.Wait{ResumeURL: "url"}, Output: &routing.Output{MaxResults: 1}},
		"a native operation":      {Wait: &routing.Wait{ResumeURL: "url"}, Native: true},
	} {
		description := &routing.Node{Type: packType, Version: workflow.V(1), Properties: map[string]routing.Routing{"text": routed}}
		if err := routing.NewRegistry().Register(description); err == nil {
			t.Errorf("%s was registered", name)
		}
	}
	for _, seconds := range []string{`3600`, `"3600"`, `"{{ $parameter.minutes * 60 }}"`} {
		var wait routing.Wait
		if err := json.Unmarshal([]byte(`{"resumeUrl": "url", "seconds": `+seconds+`}`), &wait); err != nil {
			t.Errorf("seconds %s: %v", seconds, err)
		}
		description := &routing.Node{Type: packType, Version: workflow.V(1), Properties: map[string]routing.Routing{"text": {Request: post, Wait: &wait}}}
		if err := routing.NewRegistry().Register(description); err != nil {
			t.Errorf("seconds %s was refused: %v", seconds, err)
		}
	}
	var wait routing.Wait
	if err := json.Unmarshal([]byte(`{"resumeUrl": "url", "seconds": true}`), &wait); err == nil {
		t.Error("seconds true was accepted")
	}
}

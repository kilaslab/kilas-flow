package codingagent

import (
	"bufio"
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/kilaslab/kilas-flow/internal/panics"
)

// The runner's protocol: one POST per run, answered with one JSON object per
// line until the last, which holds the result. The connection is the run's
// lifeline, as a pipe is the supervisor's: when it breaks the run ends.
const (
	runsPath    = "/v1/runs"
	infoPath    = "/v1/info"
	tenantsPath = "/v1/tenants/"

	runIDHeader = "X-Run-Id"

	pingEvery = 10 * time.Second
	// silentAfter is how long a caller waits for a line before it takes the
	// runner for gone.
	silentAfter       = 45 * time.Second
	maxRunRequestSize = 16 << 20
	maxReplySize      = 64 << 20

	// MinTokenLength is the shortest token a runner accepts from its operator.
	MinTokenLength = 32
)

var runIDPattern = regexp.MustCompile(`^[0-9a-f]{32}$`)

// message is one line of a run's answer. Exactly one field is set, but on the
// last line, where a run that failed has both a result and an error.
type message struct {
	Ping     bool   `json:"ping,omitempty"`
	Progress string `json:"progress,omitempty"`
	// Call asks the server for one of the workflow's tools. Its answer comes
	// back in a request of its own, to callsPath below the run's.
	Call   *toolAsk `json:"call,omitempty"`
	Result *Result  `json:"result,omitempty"`
	Error  *Error   `json:"error,omitempty"`
}

// toolAsk is a tool call on its way to the server that has the tool, and
// toolAnswer what it came to.
type toolAsk struct {
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments"`
}

type toolAnswer struct {
	Output string `json:"output"`
	Error  string `json:"error,omitempty"`
}

const (
	callsPath = "/calls/"
	// maxToolAnswerSize is a whole answer as JSON, where a character may take
	// six.
	maxToolAnswerSize = 6*maxToolAnswer + 64<<10
)

// serviceRun is a run in progress.
type serviceRun struct {
	cancel context.CancelCauseFunc
	mu     sync.Mutex
	calls  map[string]chan toolAnswer
}

// ask sends a call to the server and waits for its answer.
func (run *serviceRun) ask(ctx context.Context, send func(message), name string, arguments json.RawMessage) (string, error) {
	call := toolAsk{ID: randomHex(16), Name: name, Arguments: arguments}
	answered := make(chan toolAnswer, 1)
	run.mu.Lock()
	run.calls[call.ID] = answered
	run.mu.Unlock()
	defer func() {
		run.mu.Lock()
		defer run.mu.Unlock()
		delete(run.calls, call.ID)
	}()
	send(message{Call: &call})
	select {
	case answer := <-answered:
		if answer.Error != "" {
			return "", errors.New(answer.Error)
		}
		return answer.Output, nil
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

// answered hands an answer to the call that waits for it.
func (run *serviceRun) answered(id string, answer toolAnswer) bool {
	run.mu.Lock()
	defer run.mu.Unlock()
	waiting := run.calls[id]
	delete(run.calls, id)
	if waiting == nil {
		return false
	}
	waiting <- answer
	return true
}

// Service is a runner's HTTP side.
type Service struct {
	runner Runner
	token  string

	mu   sync.Mutex
	runs map[string]*serviceRun
	busy sync.WaitGroup
	// cancelled are IDs whose cancel came before their run.
	cancelled map[string]struct{}
}

const (
	earlyCancelKept = time.Minute
	maxEarlyCancels = 10_000
)

// NewService serves a runner to whoever holds the token.
func NewService(runner Runner, token string) (*Service, error) {
	if len(token) < MinTokenLength {
		return nil, fmt.Errorf("the runner's token must be at least %d characters", MinTokenLength)
	}
	return &Service{runner: runner, token: token, runs: map[string]*serviceRun{}, cancelled: map[string]struct{}{}}, nil
}

// Wait returns when no run is left, or after limit.
func (service *Service) Wait(limit time.Duration) {
	done := make(chan struct{})
	go func() { service.busy.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(limit):
	}
}

// ServeHTTP implements http.Handler.
func (service *Service) ServeHTTP(writer http.ResponseWriter, request *http.Request) {
	if request.URL.Path == "/healthz" {
		writer.WriteHeader(http.StatusNoContent)
		return
	}
	given, _ := strings.CutPrefix(request.Header.Get("Authorization"), "Bearer ")
	if subtle.ConstantTimeCompare([]byte(given), []byte(service.token)) != 1 {
		http.Error(writer, "unauthorized", http.StatusUnauthorized)
		return
	}
	path := request.URL.Path
	switch {
	case path == infoPath && request.Method == http.MethodGet:
		info, err := service.runner.Info(request.Context())
		answer(writer, info, err)
	case path == runsPath && request.Method == http.MethodPost:
		service.run(writer, request)
	case strings.HasPrefix(path, runsPath+"/") && request.Method == http.MethodPost:
		id, call, _ := strings.Cut(strings.TrimPrefix(path, runsPath+"/"), callsPath)
		var given toolAnswer
		if err := json.NewDecoder(http.MaxBytesReader(writer, request.Body, maxToolAnswerSize)).Decode(&given); err != nil {
			http.Error(writer, "the answer could not be read", http.StatusBadRequest)
			return
		}
		service.mu.Lock()
		run := service.runs[id]
		service.mu.Unlock()
		if run == nil || !run.answered(call, given) {
			http.NotFound(writer, request)
			return
		}
		writer.WriteHeader(http.StatusNoContent)
	case strings.HasPrefix(path, runsPath+"/") && request.Method == http.MethodDelete:
		service.mu.Lock()
		id := strings.TrimPrefix(path, runsPath+"/")
		run := service.runs[id]
		if run == nil && runIDPattern.MatchString(id) && len(service.cancelled) < maxEarlyCancels {
			// It overtook the run it is for.
			service.cancelled[id] = struct{}{}
			time.AfterFunc(earlyCancelKept, func() {
				service.mu.Lock()
				defer service.mu.Unlock()
				delete(service.cancelled, id)
			})
		}
		service.mu.Unlock()
		if run != nil {
			run.cancel(context.Canceled)
		}
		writer.WriteHeader(http.StatusNoContent)
	case strings.HasPrefix(path, tenantsPath) && request.Method == http.MethodDelete:
		answer(writer, struct{}{}, service.runner.PurgeTenant(request.Context(), strings.TrimPrefix(path, tenantsPath)))
	default:
		http.NotFound(writer, request)
	}
}

func answer(writer http.ResponseWriter, value any, err error) {
	if err != nil {
		http.Error(writer, "the runner could not do that", http.StatusInternalServerError)
		return
	}
	writer.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(writer).Encode(value)
}

func (service *Service) run(writer http.ResponseWriter, request *http.Request) {
	id := request.Header.Get(runIDHeader)
	if !runIDPattern.MatchString(id) {
		http.Error(writer, "a run needs an ID", http.StatusBadRequest)
		return
	}
	var asked Request
	reading := json.NewDecoder(http.MaxBytesReader(writer, request.Body, maxRunRequestSize))
	// What this runner does not know, it would leave out of the run in silence.
	reading.DisallowUnknownFields()
	if err := reading.Decode(&asked); err != nil {
		http.Error(writer, "the run could not be read", http.StatusBadRequest)
		return
	}
	// The request's own context ends when the connection does, which says
	// nothing about what the caller wants. Only its DELETE does.
	ctx, cancel := context.WithCancelCause(context.WithoutCancel(request.Context()))
	defer cancel(nil)
	defer context.AfterFunc(request.Context(), func() { cancel(errDisconnected) })()
	service.mu.Lock()
	if service.runs[id] != nil {
		service.mu.Unlock()
		http.Error(writer, "this run is already going", http.StatusConflict)
		return
	}
	run := &serviceRun{cancel: cancel, calls: map[string]chan toolAnswer{}}
	service.runs[id] = run
	if _, early := service.cancelled[id]; early {
		cancel(context.Canceled)
	}
	service.busy.Add(1)
	service.mu.Unlock()
	defer service.busy.Done()
	defer func() {
		service.mu.Lock()
		delete(service.runs, id)
		service.mu.Unlock()
	}()

	writer.Header().Set("Content-Type", "application/x-ndjson")
	writer.Header().Set("X-Accel-Buffering", "no")
	control := http.NewResponseController(writer)
	var writing sync.Mutex
	send := func(line message) {
		encoded, err := json.Marshal(line)
		if err != nil {
			cancel(err)
			return
		}
		writing.Lock()
		defer writing.Unlock()
		_ = control.SetWriteDeadline(time.Now().Add(silentAfter))
		if _, err := writer.Write(append(encoded, '\n')); err != nil {
			cancel(errDisconnected)
			return
		}
		if err := control.Flush(); err != nil {
			cancel(errDisconnected)
		}
	}
	send(message{Ping: true})
	pings := time.NewTicker(pingEvery)
	defer pings.Stop()
	stopped := make(chan struct{})
	var pinging sync.WaitGroup
	pinging.Go(func() {
		for {
			select {
			case <-pings.C:
				send(message{Ping: true})
			case <-stopped:
				return
			}
		}
	})
	asked.CallTool = func(ctx context.Context, name string, arguments json.RawMessage) (string, error) {
		return run.ask(ctx, send, name, arguments)
	}
	result, err := service.runner.Run(ctx, asked, func(line string) { send(message{Progress: line}) })
	close(stopped)
	pinging.Wait()
	last := message{Result: &result}
	if err != nil {
		var failure *Error
		if !errors.As(err, &failure) {
			failure = failf(CodeUnavailable, "the runner failed; its log says why")
		}
		last.Error = failure
	}
	send(last)
}

// Client runs agents on a runner.
type Client struct {
	base  *url.URL
	token string
	http  *http.Client
	// silent is silentAfter; a test shortens it.
	silent time.Duration
}

// NewClient talks to the runner at address, which CheckRunnerURL accepts.
func NewClient(address, token string) (*Client, error) {
	base, err := CheckRunnerURL(address)
	if err != nil {
		return nil, err
	}
	if len(token) < MinTokenLength {
		return nil, fmt.Errorf("the runner's token must be at least %d characters", MinTokenLength)
	}
	transport := &http.Transport{
		// The runner is the operator's own, so neither the workflows' egress
		// policy nor a web proxy has a say in reaching it.
		Proxy:                 nil,
		DialContext:           (&net.Dialer{Timeout: 5 * time.Second, KeepAlive: 15 * time.Second}).DialContext,
		TLSHandshakeTimeout:   5 * time.Second,
		ResponseHeaderTimeout: 30 * time.Second,
		IdleConnTimeout:       time.Minute,
	}
	return &Client{
		base: base, token: token, silent: silentAfter,
		http: &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
	}, nil
}

// CheckRunnerURL reads a runner's address. Plain http carries the workflows' API
// keys in the open, so it is accepted only for a host that is on this machine or
// a private network by its name or number alone.
func CheckRunnerURL(address string) (*url.URL, error) {
	target, err := url.Parse(strings.TrimRight(address, "/"))
	if err != nil || target.Hostname() == "" || target.User != nil || target.RawQuery != "" || target.Fragment != "" ||
		(target.Scheme != "http" && target.Scheme != "https") {
		return nil, errors.New("the runner's address must be an http or https URL with no user, query or fragment")
	}
	if target.Scheme == "http" {
		host := target.Hostname()
		ip := net.ParseIP(host)
		private := ip != nil && (ip.IsLoopback() || ip.IsPrivate())
		// A name with no dot is one the local network gives, such as a Compose
		// service's.
		if !private && (ip != nil || strings.Contains(host, ".")) {
			return nil, errors.New("the runner's address must be https unless it is on this machine or a private network: runs carry API keys")
		}
	}
	return target, nil
}

func (client *Client) request(ctx context.Context, method, path string, body io.Reader) (*http.Request, error) {
	request, err := http.NewRequestWithContext(ctx, method, client.base.String()+path, body)
	if err != nil {
		return nil, err
	}
	request.Header.Set("Authorization", "Bearer "+client.token)
	return request, nil
}

// do sends a request and answers for every way the runner can fail to serve it.
func (client *Client) do(request *http.Request) (*http.Response, error) {
	response, err := client.http.Do(request)
	if err != nil {
		if request.Context().Err() != nil {
			return nil, request.Context().Err()
		}
		return nil, failf(CodeUnavailable, "the coding agent runner cannot be reached")
	}
	switch response.StatusCode {
	case http.StatusOK, http.StatusNoContent:
		return response, nil
	case http.StatusUnauthorized:
		err = failf(CodeUnavailable, "the coding agent runner refused this server's token (codingagent.runner_token)")
	case http.StatusBadRequest:
		err = failf(CodeUnavailable, "the coding agent runner could not read what it was asked; it must be the same version of KilasFlow as this server")
	default:
		err = failf(CodeUnavailable, "the coding agent runner answered HTTP %d", response.StatusCode)
	}
	response.Body.Close()
	return nil, err
}

// Info implements Runner.
func (client *Client) Info(ctx context.Context) (Info, error) {
	request, err := client.request(ctx, http.MethodGet, infoPath, nil)
	if err != nil {
		return Info{}, err
	}
	response, err := client.do(request)
	if err != nil {
		return Info{}, err
	}
	defer response.Body.Close()
	var info Info
	if err := json.NewDecoder(io.LimitReader(response.Body, 64<<10)).Decode(&info); err != nil {
		return Info{}, failf(CodeUnavailable, "the coding agent runner's answer could not be read")
	}
	return info, nil
}

// PurgeTenant implements Runner.
func (client *Client) PurgeTenant(ctx context.Context, tenant string) error {
	if !plainName(tenant) {
		return nil
	}
	request, err := client.request(ctx, http.MethodDelete, tenantsPath+url.PathEscape(tenant), nil)
	if err != nil {
		return err
	}
	response, err := client.do(request)
	if err != nil {
		return err
	}
	return response.Body.Close()
}

// Run implements Runner.
func (client *Client) Run(ctx context.Context, asked Request, progress Progress) (Result, error) {
	if err := asked.Check(); err != nil {
		return Result{}, err
	}
	encoded, err := json.Marshal(asked)
	if err != nil {
		return Result{}, err
	}
	id := randomHex(16)
	// Kept apart from ctx: when ctx ends, the runner is told first, so it knows
	// the run is not wanted rather than that this server died.
	connection, hangUp := context.WithCancel(context.WithoutCancel(ctx))
	defer hangUp()
	defer context.AfterFunc(ctx, func() {
		telling, done := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer done()
		if request, err := client.request(telling, http.MethodDelete, runsPath+"/"+id, nil); err == nil {
			if response, err := client.do(request); err == nil {
				response.Body.Close()
			}
		}
		// The runner ends the run and answers; past this it is not waited for.
		time.AfterFunc(2*stopWait, hangUp)
	})()

	request, err := client.request(connection, http.MethodPost, runsPath, bytes.NewReader(encoded))
	if err != nil {
		return Result{}, err
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set(runIDHeader, id)
	response, err := client.do(request)
	if err != nil {
		if ctx.Err() != nil {
			return Result{}, ended(ctx, "the coding agent runner was being asked")
		}
		return Result{}, err
	}
	defer response.Body.Close()
	// A call under way uses what belongs to the run, so none outlives this.
	calling, stopCalls := context.WithCancel(ctx)
	calls, going := newToolCalls(asked), sync.WaitGroup{}
	defer func() { stopCalls(); going.Wait() }()
	quiet := time.AfterFunc(client.silent, hangUp)
	defer quiet.Stop()
	lines := bufio.NewReaderSize(io.LimitReader(response.Body, maxReplySize), 64<<10)
	for {
		raw, err := lines.ReadBytes('\n')
		if err != nil {
			if ctx.Err() != nil {
				return Result{}, ended(ctx, "the agent was working")
			}
			return Result{}, failf(CodeInterrupted, "the coding agent runner stopped answering, so the run was given up; look at what it left in the folder before running it again")
		}
		quiet.Reset(client.silent)
		var line message
		if err := json.Unmarshal(raw, &line); err != nil {
			return Result{}, failf(CodeUnavailable, "the coding agent runner's answer could not be read")
		}
		switch {
		case line.Error != nil:
			result := Result{}
			if line.Result != nil {
				result = *line.Result
			}
			// The runner sees a cancelled run; this side knows whether it was a
			// person or a time limit that ended it.
			if ctx.Err() != nil && line.Error.Code == CodeCancelled {
				return result, ended(ctx, "the agent was working")
			}
			return result, line.Error
		case line.Result != nil:
			if err := asked.fits(*line.Result); err != nil {
				return Result{}, failf(CodeAnswer, "the coding agent runner's answer does not fit the output schema: %s", clip(err.Error(), 400))
			}
			return *line.Result, nil
		case line.Progress != "":
			progress.emit("%s", line.Progress)
		case line.Call != nil:
			// The runner asks one at a time; one that asks again while a call is
			// under way is not this program.
			if !runIDPattern.MatchString(line.Call.ID) {
				return Result{}, failf(CodeUnavailable, "the coding agent runner's answer could not be read")
			}
			going.Wait()
			going.Go(func() { client.answer(calling, id, *line.Call, calls) })
		}
	}
}

// answer runs a tool the runner asked for and sends it what came of it.
func (client *Client) answer(ctx context.Context, run string, asked toolAsk, calls *toolCalls) {
	var output string
	err := panics.Catch(nil, "a coding agent's tool", func() (err error) {
		output, err = calls.call(ctx, asked.Name, asked.Arguments)
		return err
	})
	given := toolAnswer{Output: output}
	if err != nil {
		given = toolAnswer{Error: err.Error()}
	}
	encoded, err := json.Marshal(given)
	if err != nil {
		return
	}
	for try := range 3 {
		request, err := client.request(ctx, http.MethodPost, runsPath+"/"+run+callsPath+asked.ID, bytes.NewReader(encoded))
		if err != nil {
			return
		}
		request.Header.Set("Content-Type", "application/json")
		response, err := client.http.Do(request)
		if err == nil {
			response.Body.Close()
			// Not found is a run that is over, or a call that was answered.
			if response.StatusCode == http.StatusNoContent || response.StatusCode == http.StatusNotFound {
				return
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Duration(try+1) * time.Second):
		}
	}
}

// stopWait is how long a caller that cancelled waits for the runner's answer.
const stopWait = 4 * time.Second

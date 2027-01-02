package jsworker

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/jsrun"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// serverHelpers is the server's half of the helpers a job's code calls: it
// answers from memory, and slow makes each request take that long.
type serverHelpers struct {
	mu      sync.Mutex
	slow    time.Duration
	barrier *sync.WaitGroup
	urls    []string
	stored  int
}

func (helpers *serverHelpers) HTTPRequest(ctx context.Context, request jsrun.HTTPRequest, body []byte) (jsrun.HTTPResponse, []byte, error) {
	helpers.mu.Lock()
	helpers.urls = append(helpers.urls, request.URL)
	helpers.mu.Unlock()
	if helpers.barrier != nil {
		helpers.barrier.Done()
		arrived := make(chan struct{})
		go func() { helpers.barrier.Wait(); close(arrived) }()
		select {
		case <-arrived:
		case <-time.After(5 * time.Second):
			return jsrun.HTTPResponse{}, nil, errors.New("the other request never arrived")
		}
	}
	select {
	case <-time.After(helpers.slow):
	case <-ctx.Done():
		return jsrun.HTTPResponse{}, nil, ctx.Err()
	}
	return jsrun.HTTPResponse{StatusCode: 200, StatusMessage: "OK", Headers: map[string]any{"content-type": "text/plain"}}, []byte("echo " + request.URL + " " + string(body)), nil
}

func (helpers *serverHelpers) ReadFile(_ context.Context, itemIndex int, property string) (jsrun.File, error) {
	if itemIndex != 0 || property != "data" {
		return jsrun.File{}, fmt.Errorf("item %d has no file %q", itemIndex, property)
	}
	return *jsrun.FileOf([]byte("file bytes")), nil
}

func (helpers *serverHelpers) WriteFile(_ context.Context, data []byte, fileName, mimeType string) (workflow.BinaryRef, error) {
	helpers.mu.Lock()
	defer helpers.mu.Unlock()
	helpers.stored++
	return workflow.BinaryRef{ID: fmt.Sprintf("bin_new_%d", helpers.stored), FileName: fileName, MediaType: mimeType, Size: int64(len(data))}, nil
}

func (helpers *serverHelpers) StaticData(kind string) (string, error) {
	if kind == "global" {
		return `{"runs":41}`, nil
	}
	return "{}", nil
}

// Every helper crosses the pipe: the server makes the request, reads and
// stores the files and hands out the static data, and a stored file the
// code returns is decoded as the node's own.
func TestHelpersCrossTheProcessBoundary(t *testing.T) {
	pool := newTestPool(t, Options{})
	input := []workflow.Item{{JSON: map[string]any{}, Binary: map[string]workflow.BinaryRef{"data": {ID: "bin_in", FileName: "in.txt", Size: 10}}}}
	result, err := pool.Run(context.Background(), jsrun.Task{
		Items: input,
		Roots: jsrun.Roots{Helpers: &serverHelpers{}},
		Source: strings.Join([]string{
			"const body = await this.helpers.httpRequest({ method: 'POST', url: 'https://example.com/x', body: 'hi' })",
			"const read = (await this.helpers.getBinaryDataBuffer(0, 'data')).toString()",
			"const file = await this.helpers.prepareBinaryData(Buffer.from(read), 'copy.txt', 'text/plain')",
			"$getWorkflowStaticData('global').runs += 1",
			"return [{ json: { body, read }, binary: { copy: file } }]",
		}, "\n"),
	})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	item := result.Items[0]
	if item.JSON["body"] != "echo https://example.com/x hi" || item.JSON["read"] != "file bytes" {
		t.Fatalf("json = %#v", item.JSON)
	}
	if copied := item.Binary["copy"]; copied.ID != "bin_new_1" || copied.FileName != "copy.txt" || copied.Size != 10 {
		t.Fatalf("binary = %#v, want the stored file", item.Binary)
	}
	if result.StaticData["global"] != `{"runs":42}` {
		t.Fatalf("static data = %v", result.StaticData)
	}
}

// A file the code returns inline crosses back in the result, and the server
// stores it as it stores a prepared file.
func TestAFileReturnedInlineIsStoredByTheServer(t *testing.T) {
	pool := newTestPool(t, Options{})
	helpers := &serverHelpers{}
	result, err := pool.Run(context.Background(), jsrun.Task{
		Items: []workflow.Item{{JSON: map[string]any{}}}, Roots: jsrun.Roots{Helpers: helpers},
		Source: "items[0].binary = { page: { data: Buffer.from('<p>hi</p>').toString('base64'), mimeType: 'text/html', fileName: 'page.html' } }\nreturn items",
	})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if page := result.Items[0].Binary["page"]; page.ID != "bin_new_1" || page.Size != 9 || page.MediaType != "text/html" || page.FileName != "page.html" || helpers.stored != 1 {
		t.Fatalf("binary = %#v, stored %d; want the page stored once by the server", result.Items[0].Binary, helpers.stored)
	}
}

// A worker does not wait for one request to finish before it sends the
// next: neither server call returns until both have arrived.
func TestAWorkersRequestsAreInFlightTogether(t *testing.T) {
	pool := newTestPool(t, Options{})
	var barrier sync.WaitGroup
	barrier.Add(2)
	result, err := pool.Run(context.Background(), jsrun.Task{
		Roots: jsrun.Roots{Helpers: &serverHelpers{barrier: &barrier}},
		Source: strings.Join([]string{
			"const [a, b] = await Promise.all([",
			"  this.helpers.httpRequest({ url: 'https://a.example.com' }),",
			"  this.helpers.httpRequest({ url: 'https://b.example.com' }),",
			"])",
			"return [{ json: { a, b } }]",
		}, "\n"),
	})
	if err != nil || result.Items[0].JSON["b"] != "echo https://b.example.com " {
		t.Fatalf("Run() = %#v, %v", result.Items, err)
	}
}

// The worker is killed past its deadline only for time it spent itself: a
// request the server takes its time over does not count.
func TestWaitingOnTheServerDoesNotCountAgainstTheDeadline(t *testing.T) {
	pool := newTestPool(t, Options{Limits: jsrun.Limits{Timeout: 100 * time.Millisecond}, Grace: 100 * time.Millisecond})
	result, err := pool.Run(context.Background(), jsrun.Task{
		Roots:  jsrun.Roots{Helpers: &serverHelpers{slow: 700 * time.Millisecond}},
		Source: "const body = await this.helpers.httpRequest({ url: 'https://slow.example.com' })\nreturn [{ json: { body } }]",
	})
	if err != nil || result.Items[0].JSON["body"] != "echo https://slow.example.com " {
		t.Fatalf("Run() = %#v, %v; want the slow request to finish", result.Items, err)
	}
}

// Cancelling the execution stops the server's half of a request too.
func TestCancellingTheExecutionStopsItsRequests(t *testing.T) {
	pool := newTestPool(t, Options{})
	helpers := &serverHelpers{slow: time.Hour}
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(200*time.Millisecond, cancel)
	start := time.Now()
	_, err := pool.Run(ctx, jsrun.Task{
		Roots:  jsrun.Roots{Helpers: helpers},
		Source: "await this.helpers.httpRequest({ url: 'https://never.example.com' })\nreturn []",
	})
	if !errors.Is(err, context.Canceled) || time.Since(start) > 5*time.Second {
		t.Fatalf("Run() error = %v after %v, want the cancellation", err, time.Since(start))
	}
}

// A script that hears of its cancelled request before its worker is stopped
// makes an error of it. What the job ends with is the cancellation all the same.
func TestACancelledScriptEndsWithTheCancellation(t *testing.T) {
	pool := newTestPool(t, Options{})
	ctx := &endedContext{Context: context.Background()}
	_, err := pool.Run(ctx, jsrun.Task{
		Roots:  jsrun.Roots{Helpers: &endedHelpers{ctx: ctx}},
		Source: "await this.helpers.httpRequest({ url: 'https://never.example.com' })\nreturn []",
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Run() error = %v, want the cancellation", err)
	}
}

// endedContext is cancelled, and whoever waits for that has not woken up yet.
type endedContext struct {
	context.Context
	ended atomic.Bool
}

func (ctx *endedContext) Err() error {
	if ctx.ended.Load() {
		return context.Canceled
	}
	return nil
}

// endedHelpers is the request that is the first to end.
type endedHelpers struct {
	serverHelpers
	ctx *endedContext
}

func (helpers *endedHelpers) HTTPRequest(context.Context, jsrun.HTTPRequest, []byte) (jsrun.HTTPResponse, []byte, error) {
	helpers.ctx.ended.Store(true)
	return jsrun.HTTPResponse{}, nil, context.Canceled
}

// A worker that asks more of the server than its code could have is not
// running the runtime, and is never used again.
func TestAWorkerThatOverstepsTheHelpersIsRetired(t *testing.T) {
	pool := newTestPool(t, Options{Limits: jsrun.Limits{MaxHostCalls: 2}})
	task := jsrun.Task{Source: "return items", Items: items("a"), Roots: jsrun.Roots{Helpers: &serverHelpers{}}}
	violations := map[string]string{
		"calls":        "more than its 2 helper calls",
		"bigcall":      "past the",
		"badhelper":    `a helper "readAnyFile"`,
		"staticflood":  "more than 2 questions about static data",
		"staticunused": "static data of kind \"global\", which the code was never given",
		"bigdone":      "results larger than",
		"callsinline":  "1 files inline after 2 helper calls, more than its code's 2 host calls",
	}
	if !onNode {
		violations["query"] = "a query from a worker that answers its own"
	}
	for mode, want := range violations {
		pool.mode.Store(mode)
		if _, err := pool.Run(context.Background(), task); !errors.Is(err, jsrun.ErrEngineFault) || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: Run() error = %v, want it to say %q", mode, err, want)
		}
	}
}

// The worker's end refuses a reply to a call it never made, or one for
// another job, and ends: the stream is not what the server writes.
func TestAWorkerRefusesARepliesItDidNotAskFor(t *testing.T) {
	for name, forge := range map[string]func(call message) message{
		"no such call": func(call message) message { return message{Type: typeReply, Nonce: call.Nonce, ID: call.ID + 7} },
		"another job":  func(call message) message { return message{Type: typeReply, Nonce: "someone-else", ID: call.ID} },
		"a second run": func(call message) message { return message{Type: typeRun, Nonce: "again", Job: &jsrun.Job{}} },
	} {
		t.Run(name, func(t *testing.T) {
			toWorker, fromServer := io.Pipe()
			fromWorker, toServer := io.Pipe()
			exit := make(chan int, 1)
			// The worker says why it stopped on stderr, which the pool logs;
			// here it would only clutter the test's output.
			// Nor is the test's own process confined as a worker's is.
			unconfined := func(uint64) confinement { return confinement{} }
			go func() { exit <- serve(toWorker, toServer, io.Discard, unconfined); toServer.Close() }()
			server, worker := bufio.NewWriter(fromServer), bufio.NewReader(fromWorker)
			limits := jsrun.DefaultLimits()
			if err := writeFrame(server, message{Type: typeHello, Limits: &limits}, ""); err != nil {
				t.Fatal(err)
			}
			if said, _, err := readFrame(worker, 1<<20, 0); err != nil || said.Type != typeReady {
				t.Fatalf("readFrame() = %#v, %v; want the worker ready", said, err)
			}
			job, _, err := jsrun.NewRunner(jsrun.Options{}).Prepare(jsrun.Task{Source: "return [{ json: { page: await this.helpers.httpRequest({ url: 'https://example.com' }) } }]"})
			if err != nil {
				t.Fatal(err)
			}
			if err := writeFrame(server, message{Type: typeRun, Nonce: "job-1", Job: &job}, job.Input); err != nil {
				t.Fatal(err)
			}
			call, _, err := readFrame(worker, 1<<20, 1<<20)
			if err != nil || call.Type != typeCall || call.Method != methodHelper {
				t.Fatalf("readFrame() = %#v, %v; want the helper call", call, err)
			}
			if err := writeFrame(server, forge(call), ""); err != nil {
				t.Fatal(err)
			}
			go func() { _, _ = io.Copy(io.Discard, fromWorker) }()
			select {
			case code := <-exit:
				if code != 2 {
					t.Fatalf("Serve() = %d, want the broken-stream exit", code)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("the worker went on after a forged frame")
			}
			fromServer.Close()
		})
	}
}

// A request the code started and never waited for may be answered as the job
// ends. That is not the worker breaking the protocol: every job succeeds, on
// one worker.
func TestARequestTheCodeDidNotWaitForEndsQuietly(t *testing.T) {
	pool := newTestPool(t, Options{})
	for attempt := range 20 {
		_, err := pool.Run(context.Background(), jsrun.Task{
			Roots:  jsrun.Roots{Helpers: &serverHelpers{}},
			Source: "this.helpers.httpRequest({ url: 'https://example.com' })\nawait new Promise(resolve => setTimeout(resolve, 1))\nreturn []",
		})
		if err != nil {
			t.Fatalf("attempt %d: Run() error = %v", attempt, err)
		}
	}
	if starts := pool.started(); starts != 1 {
		t.Fatalf("%d workers started, want one", starts)
	}
}

// Each item has the whole helper budget in per-item mode, so a worker whose
// items together make more calls than one budget is doing what its code may.
func TestAPerItemRunMayMakeABudgetOfCallsPerItem(t *testing.T) {
	pool := newTestPool(t, Options{Limits: jsrun.Limits{MaxHostCalls: 2}})
	result, err := pool.Run(context.Background(), jsrun.Task{
		Mode: jsrun.ModeEachItem, Items: items("a", "b", "c", "d"),
		Roots:  jsrun.Roots{Helpers: &serverHelpers{}},
		Source: "await this.helpers.httpRequest({ url: 'https://example.com' })\nawait this.helpers.httpRequest({ url: 'https://example.com' })\nreturn $input.item",
	})
	if err != nil || len(result.Items) != 4 || pool.started() != 1 {
		t.Fatalf("Run() = %d items, %v, %d workers; want every item through on one worker", len(result.Items), err, pool.started())
	}
}

// A timer goes off in its time while a request is out, and code that will not
// stop is stopped there too, on one worker throughout.
func TestATimerRunsWhileARequestIsInFlight(t *testing.T) {
	pool := newTestPool(t, Options{Limits: jsrun.Limits{Timeout: 400 * time.Millisecond}})
	helpers := &serverHelpers{slow: 250 * time.Millisecond}
	result, err := pool.Run(context.Background(), jsrun.Task{Roots: jsrun.Roots{Helpers: helpers}, Source: `
		const seen = []
		const request = this.helpers.httpRequest({ url: 'https://example.com' }).then(() => seen.push('answer'))
		for (const wait of [40, 5, 15]) setTimeout(() => seen.push(wait), wait)
		await new Promise((resolve) => setTimeout(resolve, 60))
		seen.push('after ' + seen.length)
		await request
		return [{ json: { seen: seen.join() } }]`})
	if err != nil || len(result.Items) != 1 || result.Items[0].JSON["seen"] != "5,15,40,after 3,answer" {
		t.Fatalf("Run() = %+v, %v", result.Items, err)
	}
	_, err = pool.Run(context.Background(), jsrun.Task{Roots: jsrun.Roots{Helpers: helpers}, Source: `
		this.helpers.httpRequest({ url: 'https://example.com' })
		await new Promise((resolve) => setTimeout(resolve, 5))
		while (true) {}`})
	if !errors.Is(err, jsrun.ErrTimeLimit) {
		t.Fatalf("Run() error = %v, want the time limit", err)
	}
	if starts := pool.started(); starts != 1 {
		t.Fatalf("%d workers started, want one", starts)
	}
}

// fileHelpers hands over one file.
type fileHelpers struct {
	serverHelpers
	file func() jsrun.File
}

func (helpers *fileHelpers) ReadFile(context.Context, int, string) (jsrun.File, error) {
	return helpers.file(), nil
}

// passing is a file of any size that says how much of it was asked for at once, and
// fails at some place, if any.
type passing struct {
	left, fails int64
	most        int
	closed      bool
}

func (file *passing) Read(into []byte) (int, error) {
	file.most = max(file.most, len(into))
	if file.left == file.fails {
		return 0, errors.New("input/output error")
	}
	count := min(int64(len(into)), file.left-max(file.fails, 0))
	for index := range into[:count] {
		into[index] = 'x'
	}
	file.left -= count
	return int(count), nil
}

func (file *passing) Close() error {
	file.closed = true
	return nil
}

// A file passes the server on its way to the script.
func TestAFileIsNotInTheServersMemory(t *testing.T) {
	pool := newTestPool(t, Options{})
	const size = 8 << 20
	read := func(file *passing) (jsrun.Result, error) {
		return pool.Run(t.Context(), jsrun.Task{
			Items:  []workflow.Item{{JSON: map[string]any{}, Binary: map[string]workflow.BinaryRef{"data": {ID: "bin_in", Size: size}}}},
			Roots:  jsrun.Roots{Helpers: &fileHelpers{file: func() jsrun.File { return jsrun.File{ReadCloser: file, Size: size} }}},
			Source: "const b = await this.helpers.getBinaryDataBuffer(0, 'data')\nreturn [{ json: { size: String(b.length), last: b.toString('latin1', b.length - 2) } }]",
		})
	}
	file := &passing{left: size, fails: -1}
	result, err := read(file)
	if err != nil || fmt.Sprint(result.Items[0].JSON["size"]) != fmt.Sprint(size) || result.Items[0].JSON["last"] != "xx" {
		t.Errorf("%v, %v", result.Items, err)
	}
	if file.most > 64<<10 || !file.closed {
		t.Errorf("%d bytes of it were read at once, closed: %t", file.most, file.closed)
	}
	// One that can't be read to its end fails the step, and no other.
	broken := &passing{left: size, fails: size / 2}
	_, err = read(broken)
	if err == nil || !strings.Contains(err.Error(), "a file could not be read: input/output error") || !broken.closed {
		t.Errorf("%v, closed: %t, want the file's own error", err, broken.closed)
	}
	if _, err := read(&passing{left: size, fails: -1}); err != nil {
		t.Error(err)
	}
}

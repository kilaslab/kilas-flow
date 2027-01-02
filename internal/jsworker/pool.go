package jsworker

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/kilaslab/kilas-flow/internal/jsrun"
	"github.com/kilaslab/kilas-flow/internal/pyrun"
	"github.com/kilaslab/kilas-flow/internal/runmemory"
)

// Options configure a Pool for the whole deployment.
type Options struct {
	// Limits is the deployment's ceiling. A task may tighten it, never raise
	// it. Zero fields take jsrun's defaults.
	Limits jsrun.Limits
	// MaxConcurrent bounds how many scripts run at once, and so how many
	// workers exist. Zero means runtime.GOMAXPROCS(0).
	MaxConcurrent int
	// HeapCeiling is the live heap, in bytes, at which a worker's watchdog
	// stops its script. Zero means jsrun.DefaultHeapCeiling.
	HeapCeiling uint64
	// Node, when set, runs every job on this Node.js instead of goja. Its
	// workers start only wholly confined: see node.go. FindNode finds it.
	Node *NodeRuntime
	// Python runs every job as Python. Its workers too start only wholly
	// confined: see python.go.
	Python bool
	// Command builds the command that starts one worker. The default runs
	// this same binary as a worker. The pool owns its Stdin, Stdout and
	// Stderr; a nil Env is replaced by the worker's minimal environment,
	// never inherited.
	Command func() *exec.Cmd
	// Grace is how long past twice its time limit a job may take before its
	// worker is killed. Zero means DefaultGrace.
	Grace time.Duration
	// IdleTimeout is how long an unused worker is kept. Zero means
	// DefaultIdleTimeout.
	IdleTimeout time.Duration
	// MaxRuns is how many jobs one worker runs before it is replaced. Zero
	// means DefaultMaxRuns.
	MaxRuns int
	// Logger records workers that died or could not start, and once how the
	// workers are confined. Nil discards.
	Logger *slog.Logger
	// UID and GID, when both are set, are the user and group every worker
	// runs as, on Linux: a user of its own, apart from the server's, with
	// no supplementary groups. Starting a worker as one needs CAP_SETUID and
	// CAP_SETGID, and a worker that cannot be started as it fails its run
	// rather than running as the server. Unset, a worker runs in a user
	// namespace of its own where the kernel allows one, and as the server's
	// user where it does not.
	UID, GID int
}

const (
	// DefaultGrace covers setup and decoding, which the time limit does not
	// charge, and a loaded machine: a worker is killed only when it is
	// plainly stuck in something its own clock cannot stop.
	DefaultGrace = 5 * time.Second
	// DefaultIdleTimeout is how long a worker nobody needs keeps its memory.
	DefaultIdleTimeout = 5 * time.Minute
	// DefaultMaxRuns bounds what one worker's heap can accumulate.
	DefaultMaxRuns = 1000
)

// Pool runs the scripts of Code nodes in worker processes, JavaScript or Python. It is a jsrun.Engine,
// safe for concurrent use; one per deployment is the intended shape.
type Pool struct {
	preparer    *jsrun.Runner
	limits      jsrun.Limits
	heapCeiling uint64
	node        *NodeRuntime
	python      bool
	command     func() *exec.Cmd
	grace       time.Duration
	idleTimeout time.Duration
	maxRuns     int
	logger      *slog.Logger
	running     running

	// idle are the workers waiting for a job, the longest idle first, and
	// workers how many are alive or starting, idle or not: what the cap
	// counts when a job's tenant has no idle worker of its own.
	mu      sync.Mutex
	idle    []*worker
	workers int
	closed  bool

	// profiles are the ways to start a worker, strongest first; profileAt
	// is the one the kernel has not refused, refusal why the one before it
	// was, and refusedAt when, so that it is asked for again every
	// reprobeAfter. confinementLogged is what was last logged about them,
	// and workerConfinement what the last worker to start said of itself.
	// uid and gid are the configured worker user, if any, and userErr why
	// it cannot be used, which fails every start.
	uid, gid int
	userErr  error

	confineMu    sync.Mutex
	profiles     []spawnProfile
	profileAt    int
	refusal      string
	refusedAt    time.Time
	reprobeAfter time.Duration
	// readyTimeout bounds how long a new worker may take to say it is
	// ready; readyTimeout, the constant, unless a test shortens it.
	readyTimeout      time.Duration
	confinementLogged string
	workerConfinement confinement

	// kept ends the registration of idle workers as spare memory.
	kept func()

	// took, when a test sets it, hears of every worker handed to a job and
	// the tenant the job runs for.
	took func(w *worker, tenant string)
}

var _ jsrun.Engine = (*Pool)(nil)

// New builds a pool. It starts no worker until the first job needs one.
func New(options Options) *Pool {
	pool := &Pool{
		heapCeiling: options.HeapCeiling,
		node:        options.Node,
		python:      options.Python,
		command:     options.Command,
		grace:       options.Grace,
		idleTimeout: options.IdleTimeout,
		maxRuns:     options.MaxRuns,
		logger:      options.Logger,
		uid:         options.UID,
		gid:         options.GID,
		userErr:     checkWorkerUser(options.UID, options.GID),
		// A kernel that refused a namespace is asked again this often:
		// rarely enough that a refusal costs almost nothing, often enough
		// that a passing one does not last until a restart.
		reprobeAfter: 10 * time.Minute,
		readyTimeout: readyTimeout,
	}
	if pool.userErr == nil {
		pool.profiles = spawnProfiles(options.UID, options.GID)
	} else {
		// Never used: every start fails with userErr.
		pool.profiles = spawnProfiles(0, 0)
	}
	if pool.node != nil || pool.python {
		// The strongest profile or none: node:vm keeps nothing in by itself, and
		// CPython is a large program written in C.
		pool.profiles = pool.profiles[:1]
	}
	if pool.python {
		pool.readyTimeout = pythonReady
	}
	if pool.heapCeiling == 0 {
		pool.heapCeiling = jsrun.DefaultHeapCeiling
	}
	if pool.command == nil {
		pool.command = func() *exec.Cmd { return defaultCommand(pool.heapCeiling) }
	}
	if pool.grace <= 0 {
		pool.grace = DefaultGrace
	}
	if pool.idleTimeout <= 0 {
		pool.idleTimeout = DefaultIdleTimeout
	}
	if pool.maxRuns <= 0 {
		pool.maxRuns = DefaultMaxRuns
	}
	if pool.logger == nil {
		pool.logger = slog.New(slog.DiscardHandler)
	}
	concurrent := options.MaxConcurrent
	if concurrent <= 0 {
		concurrent = runtime.GOMAXPROCS(0)
	}
	pool.running = newRunning(concurrent)
	protectServer()
	// The server's own runner only prepares jobs: it encodes the input and
	// checks the caps. It never compiles or runs code.
	pool.preparer = jsrun.NewRunner(jsrun.Options{Limits: options.Limits, MaxConcurrent: 1, HeapCeiling: pool.heapCeiling})
	pool.limits = pool.preparer.Limits()
	pool.kept = runmemory.Spare(pool.retireAll)
	return pool
}

// Start starts one worker now, rather than for the first job, and keeps it
// for that job, whichever tenant it runs for. It says why a worker could
// not start: the server calls it at boot when a worker user is configured,
// so a user it cannot start workers as stops the boot instead of failing
// every JavaScript run.
func (pool *Pool) Start() error {
	w, err := pool.take(context.Background(), "")
	if err != nil {
		return err
	}
	pool.put(w)
	return nil
}

// Limits reports the pool's ceiling, after defaults.
func (pool *Pool) Limits() jsrun.Limits { return pool.limits }

// Run executes one node's code in a worker of the task's tenant. It fails as
// jsrun.Runner.Run does, with the same errors, and with the time-limit,
// memory-limit or engine-fault error when the worker had to be killed or
// died.
func (pool *Pool) Run(ctx context.Context, task jsrun.Task) (jsrun.Result, error) {
	if err := ctx.Err(); err != nil {
		return jsrun.Result{}, err
	}
	// Asked for before the script has its place, so that it takes none of the few
	// places while it waits.
	handBack, err := borrowInput(ctx, task)
	if err != nil {
		return jsrun.Result{}, err
	}
	defer handBack()
	job, host, err := pool.preparer.Prepare(task)
	if err != nil {
		return jsrun.Result{}, err
	}
	var program *jsrun.NodeProgram
	if pool.node != nil {
		// goja's parser decides what this server runs, on either engine.
		prepared, err := job.NodeProgram()
		if err != nil {
			return jsrun.Result{}, err
		}
		prepared.Words["memory"] = jsrun.MemoryLimitError(pool.heapCeiling).Error()
		program = &prepared
	}
	ctx, place, err := pool.enter(ctx, task.Tenant)
	if err != nil {
		return jsrun.Result{}, err
	}
	defer place.done()
	result, err := pool.attempt(ctx, task.Tenant, job, program, host, handBack)
	if errors.Is(err, errBystander) {
		pool.logger.Warn("running a script again whose worker the system killed when memory ran out")
		select {
		case <-ctx.Done():
			return jsrun.Result{}, context.Cause(ctx)
		case <-time.After(bystanderPause):
		}
		if result, err = pool.attempt(ctx, task.Tenant, job, program, host, handBack); errors.Is(err, errBystander) {
			err = jsrun.KilledError()
		}
	}
	return result, pool.inWords(err)
}

// errBystander is a job whose worker the operating system killed while it held
// little memory itself, before the job had done anything that others can see.
// Memory ran out because of something else, and the job can run again.
var errBystander = errors.New("a small worker was killed when memory ran out")

const (
	// bystanderMemory is how much a worker may hold and still be small. An idle
	// one holds about half of it.
	bystanderMemory = 64 << 20
	// bystanderPause lets the system take back what it freed.
	bystanderPause = 200 * time.Millisecond
)

// attempt runs a job in one worker, for a caller that holds a slot. handBack is
// called once the script is over.
func (pool *Pool) attempt(ctx context.Context, tenant string, job jsrun.Job, program *jsrun.NodeProgram, host jsrun.Host, handBack func()) (jsrun.Result, error) {
	w, err := pool.take(ctx, tenant)
	if err != nil && ctx.Err() != nil {
		return jsrun.Result{}, context.Cause(ctx)
	}
	if err != nil {
		pool.logger.Error("a "+pool.language()+" worker could not start", "error", err)
		return jsrun.Result{}, jsrun.EngineFaultError("its worker process could not start: " + err.Error())
	}
	if pool.took != nil {
		pool.took(w, tenant)
	}
	ended := false
	defer func() {
		pool.running.held(tenant, int64(w.peak.Load()))
		// A panic leaves the worker in the middle of a job, good for no other.
		w.healthy = w.healthy && ended
		pool.put(w)
	}()
	result, err := pool.run(ctx, w, job, program, host, handBack)
	ended = true
	return result, err
}

// Close stops every idle worker, and each busy one as its job ends. Runs
// after Close fail.
func (pool *Pool) Close() {
	pool.kept()
	pool.mu.Lock()
	pool.closed = true
	pool.mu.Unlock()
	pool.retireAll()
}

// retireAll stops every idle worker: a job that comes starts one.
func (pool *Pool) retireAll() {
	pool.mu.Lock()
	idle := pool.idle
	pool.idle = nil
	pool.workers -= len(idle)
	pool.mu.Unlock()
	for _, w := range idle {
		w.idleTimer.Stop()
		w.stop()
	}
}

// take finds a worker for a job of tenant, which holds a slot. A worker runs
// only one tenant's jobs, so that code which escaped the engine and stayed
// in a worker never sees another tenant's: the most recently idle worker of
// the tenant is reused, or one that has run nothing yet, which becomes the
// tenant's. With none, a fresh worker starts, and at the cap it takes the
// place of the worker that has been idle longest, another tenant's, which
// is stopped. With none idle, the others are held by jobs that gave up their
// slot to wait for memory, and there is one worker more until they are done.
func (pool *Pool) take(ctx context.Context, tenant string) (*worker, error) {
	pool.mu.Lock()
	for index := len(pool.idle) - 1; index >= 0; index-- {
		w := pool.idle[index]
		if w.tenant != tenant && w.runs > 0 {
			continue
		}
		pool.idle = slices.Delete(pool.idle, index, index+1)
		w.idleTimer.Stop()
		if w.alive() {
			w.tenant = tenant
			pool.mu.Unlock()
			return w, nil
		}
		// It died while idle, perhaps at the kernel's hand.
		pool.workers--
		w.stop()
	}
	if pool.closed {
		pool.mu.Unlock()
		return nil, fmt.Errorf("the %s worker pool is closed", pool.language())
	}
	var evicted *worker
	if pool.workers >= pool.running.most && len(pool.idle) > 0 {
		// The fresh worker takes its place in the count.
		evicted = pool.idle[0]
		pool.idle = slices.Delete(pool.idle, 0, 1)
		evicted.idleTimer.Stop()
	} else {
		pool.workers++
	}
	pool.mu.Unlock()
	if evicted != nil {
		evicted.stop()
	}
	w, err := pool.start(ctx)
	if err != nil {
		pool.mu.Lock()
		pool.workers--
		pool.mu.Unlock()
		return nil, err
	}
	w.tenant = tenant
	return w, nil
}

func (pool *Pool) hasIdle() bool {
	pool.mu.Lock()
	defer pool.mu.Unlock()
	return len(pool.idle) > 0
}

func (pool *Pool) put(w *worker) {
	pool.mu.Lock()
	defer pool.mu.Unlock()
	// More are there than places while some wait for memory (see place).
	if !w.healthy || w.runs >= pool.maxRuns || !w.alive() || pool.closed || runmemory.Short() || pool.workers > pool.running.most {
		pool.workers--
		w.stop()
		return
	}
	pool.idle = append(pool.idle, w)
	w.idleTimer = time.AfterFunc(pool.idleTimeout, func() { pool.retire(w) })
}

// retire stops a worker that stayed idle too long, unless a job took it.
func (pool *Pool) retire(w *worker) {
	pool.mu.Lock()
	defer pool.mu.Unlock()
	if index := slices.Index(pool.idle, w); index >= 0 {
		pool.idle = slices.Delete(pool.idle, index, index+1)
		pool.workers--
		w.stop()
	}
}

// worker is one worker process and the server's ends of its pipes.
type worker struct {
	cmd     *exec.Cmd
	in      *bufio.Writer
	inFile  *os.File
	out     *bufio.Reader
	outFile *os.File
	stderr  *stderrLog
	// exited closes when the process has been reaped; state is set before.
	exited chan struct{}
	state  *os.ProcessState
	// tenant is whose jobs it runs, set when it is handed its first.
	tenant string
	// runs counts the jobs it finished; healthy turns false for good when
	// anything went wrong in one.
	runs      int
	healthy   bool
	idleTimer *time.Timer
	// memory is what it held when it was last read.
	memory runmemory.Meter
	// peak is the most it was seen to hold in its last job.
	peak atomic.Uint64
}

func (pool *Pool) start(ctx context.Context) (*worker, error) {
	if pool.userErr != nil {
		return nil, pool.userErr
	}
	_, settled := pool.profile()
	profile, index := pool.nextProfile()
	var refused error
	for {
		w, ready, err := pool.launch(ctx, profile)
		if err == nil {
			// Only a worker that said it is ready settles its profile.
			pool.settle(index, refused)
			pool.logConfinement(profile, ready.Confinement)
			return w, nil
		}
		if ctx.Err() != nil {
			return nil, err
		}
		if index < settled {
			// Asking again for a stronger profile never costs a run:
			// whatever it met, this run starts with the profile that works,
			// which stays the pool's.
			profile, index, refused = pool.profiles[settled], settled, nil
			continue
		}
		next, nextIndex, ok := pool.fallback(index, err)
		if !ok && pool.uid > 0 {
			return nil, fmt.Errorf("a worker could not start as the worker user %d, group %d, which needs CAP_SETUID and CAP_SETGID in the server and the binary executable by that user: %w", pool.uid, pool.gid, err)
		}
		if !ok && pool.python && refusedByKernel(err) {
			return nil, fmt.Errorf("the kernel refused %s (%w), and Python runs only in one: allow the server to create them", profile.asks, err)
		}
		if !ok && pool.node != nil && refusedByKernel(err) {
			return nil, fmt.Errorf("the kernel refused %s (%w), and code.javascript_engine node runs only in one: allow the server to create them, or use goja", profile.asks, err)
		}
		if !ok {
			return nil, err
		}
		profile, index, refused = next, nextIndex, err
	}
}

// launch starts one worker with profile, says hello and waits for it to say
// it is ready. A start the kernel refused comes back as the error the
// process start gave, so that fallback can tell it apart.
func (pool *Pool) launch(ctx context.Context, profile spawnProfile) (*worker, message, error) {
	w, err := pool.spawn(profile)
	if err != nil {
		return nil, message{}, err
	}
	limits := pool.limits
	hello := message{Type: typeHello, Limits: &limits, HeapCeiling: pool.heapCeiling, AddressSpace: addressSpace(pool.heapCeiling), Node: pool.node, Python: pool.python}
	if pool.python {
		hello.AddressSpace += pyrun.Reserved
	}
	if err := writeFrame(w.in, hello, ""); err != nil {
		w.stop()
		return nil, message{}, fmt.Errorf("saying hello: %v", err)
	}
	ready, err := w.awaitReady(ctx, pool.readyTimeout)
	if err != nil {
		return nil, message{}, err
	}
	return w, ready, nil
}

// spawn starts one worker process with profile's attributes.
func (pool *Pool) spawn(profile spawnProfile) (*worker, error) {
	cmd := pool.command()
	if cmd.Env == nil {
		cmd.Env = workerEnvironment(pool.heapCeiling)
	}
	if cmd.Dir == "" {
		// Nothing a worker does is relative to the server's directory.
		cmd.Dir = "/"
	}
	stdinRead, stdinWrite, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	stdoutRead, stdoutWrite, err := os.Pipe()
	if err != nil {
		stdinRead.Close()
		stdinWrite.Close()
		return nil, err
	}
	stderr := &stderrLog{limit: 4 << 10}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = stdinRead, stdoutWrite, stderr
	prepareCommand(cmd)
	profile.apply(cmd)
	err = startCommand(cmd)
	// The child holds its own ends now, or failed to start.
	stdinRead.Close()
	stdoutWrite.Close()
	if err != nil {
		stdinWrite.Close()
		stdoutRead.Close()
		return nil, err
	}
	w := &worker{
		cmd: cmd, in: bufio.NewWriterSize(stdinWrite, 64<<10), inFile: stdinWrite,
		out: bufio.NewReaderSize(stdoutRead, 64<<10), outFile: stdoutRead,
		stderr: stderr, exited: make(chan struct{}), healthy: true,
	}
	go func() {
		_ = cmd.Wait()
		w.state = cmd.ProcessState
		close(w.exited)
	}()
	return w, nil
}

// readyTimeout bounds how long a new worker may take to confine itself and
// say so. A worker is ready in milliseconds; this is for one that never is.
const readyTimeout = 10 * time.Second

// awaitReady reads the frame a worker writes once it has confined itself,
// before it reads its first job. A worker that dies or hangs first, or
// writes anything else, is stopped, and why is the error; so is one whose
// run is cancelled meanwhile.
func (w *worker) awaitReady(ctx context.Context, timeout time.Duration) (message, error) {
	var late atomic.Bool
	timer := time.AfterFunc(timeout, func() {
		late.Store(true)
		_ = w.cmd.Process.Kill()
	})
	defer timer.Stop()
	defer context.AfterFunc(ctx, func() { _ = w.cmd.Process.Kill() })()
	m, _, err := readFrame(w.out, maxConfinementReport, 0)
	if err == nil && m.Type != typeReady {
		err = protocolViolation("a %q frame before it was ready", m.Type)
	}
	if err == nil {
		return m, nil
	}
	w.stop()
	<-w.exited
	var violation *protocolError
	switch {
	case ctx.Err() != nil:
		return message{}, context.Cause(ctx)
	case late.Load():
		return message{}, fmt.Errorf("it was not ready within %v", timeout)
	case errors.As(err, &violation):
		return message{}, err
	case w.stderr.String() != "":
		return message{}, fmt.Errorf("it ended before it was ready (%s): %s", w.state, w.stderr)
	}
	return message{}, fmt.Errorf("it ended before it was ready (%s)", w.state)
}

func (w *worker) alive() bool {
	select {
	case <-w.exited:
		return false
	default:
		return true
	}
}

// stop ends the worker and releases its pipes. The process is killed rather
// than asked: it has nothing to save.
func (w *worker) stop() {
	_ = w.cmd.Process.Kill()
	w.memory.Close()
	w.inFile.Close()
	w.outFile.Close()
}

// How one job on a worker ended. Whichever of the job finishing, its
// deadline, its cancellation and its breaking claims the attempt first
// decides, so a deadline that fires as the result arrives cannot also kill
// the worker for the next job.
const (
	attemptRunning int32 = iota
	attemptFinished
	attemptPastDeadline
	attemptCancelled
	attemptBroken
	attemptOutOfMemory
	attemptCrowded
)

// maxNodeQuestions bounds the distinct nodes one job may ask about. The
// runtime asks for each once, then for a few of its items and then for all, and
// a workflow has far fewer nodes; a worker asking more is not running the runtime.
const (
	maxNodeQuestions    = 4096
	maxQuestionsPerNode = 16
)

// maxStaticQuestions bounds a job's questions about static data: the runtime
// asks once per kind, and there are two.
const maxStaticQuestions = 2

func (pool *Pool) run(ctx context.Context, w *worker, job jsrun.Job, program *jsrun.NodeProgram, host jsrun.Host, handBack func()) (jsrun.Result, error) {
	var state atomic.Int32
	claim := func(outcome int32) bool { return state.CompareAndSwap(attemptRunning, outcome) }
	kill := func(outcome int32) {
		if claim(outcome) {
			_ = w.cmd.Process.Kill()
		}
	}
	deadline := newDeadline(2*job.Limits.Timeout+pool.grace, func() { kill(attemptPastDeadline) })
	defer deadline.stop()
	defer context.AfterFunc(ctx, func() { kill(attemptCancelled) })()
	nonce := newNonce()
	// Helper calls are answered on goroutines of their own, so the server
	// writes to the worker from more than one; and once the job is over,
	// nothing more is written for it. The helpers' work stops with the job.
	pipe := jobPipe{w: w}
	defer pipe.close()
	calls, stopCalls := context.WithCancel(ctx)
	defer stopCalls()

	order := message{Type: typeRun, Nonce: nonce, Job: &job, Program: program}
	var alarm wait
	defer alarm.stop()
	if program != nil {
		// Its roots and its text are in the program already.
		sent := job
		sent.Source, sent.Roots = "", jsrun.Roots{}
		order.Job = &sent
		defer watchMemory(w, residentLimit(pool.heapCeiling), kill)()
	} else if pool.python {
		// Its interpreter stops code that asks for more than the ceiling.
		defer watchMemory(w, pool.heapCeiling+pythonAllowance, kill)()
	} else {
		// goja's own watchdog stops a script past its limit.
		defer watchMemory(w, math.MaxUint64, kill)()
	}
	helperCalls, staticQuestions := 0, 0
	// Nobody has seen anything of a job that made no helper call: what it
	// printed and its static data come with its result.
	var broken atomic.Pointer[unreadable]
	failed := func(cause error) (jsrun.Result, error) {
		result, err := pool.failed(ctx, w, job, &state, cause)
		if unread := broken.Load(); unread != nil && ctx.Err() == nil {
			return result, unread
		}
		if errors.Is(err, errKilled) {
			if err = jsrun.KilledError(); helperCalls == 0 && w.peak.Load() < bystanderMemory {
				err = errBystander
			}
		}
		return result, err
	}
	if err := pipe.write(order, job.Input); err != nil {
		return failed(err)
	}
	// What a worker may write is bounded by the job's own caps: its results
	// travel as the blob, exactly as large as the output cap measured, and
	// the header holds what it printed, the items that failed and the static
	// data; a helper call's blob is a file or a request body.
	headerLimit := 2*job.Limits.MaxOutputBytes + 16*job.Limits.MaxConsoleBytes + 16*jsrun.MaxStaticDataBytes + 1<<20
	blobLimit := max(job.Limits.MaxOutputBytes, jsrun.MaxFileBytes, jsrun.MaxQueryBytes)
	questions := map[string]int{}
	var borrowed []func()
	// The runtime gives each item the whole budget in per-item mode, so the
	// most a job may make is one budget per item there.
	maxHelperCalls := job.Limits.MaxHostCalls
	if job.Mode == jsrun.ModeEachItem {
		maxHelperCalls *= max(job.Count, 1)
	}
	for {
		m, blob, err := readFrame(w.out, headerLimit, blobLimit)
		if err == nil && m.Nonce != nonce {
			err = protocolViolation("a %s frame for another job", m.Type)
		}
		if err != nil {
			return failed(err)
		}
		switch m.Type {
		case typeCall:
			if pool.python {
				return failed(protocolViolation("a %s question, and Python code can ask the server nothing", m.Method))
			}
			switch m.Method {
			case methodHelper:
				if helperCalls++; helperCalls > maxHelperCalls {
					return failed(protocolViolation("more than its %d helper calls", maxHelperCalls))
				}
				request, err := helperRequest(m, blob)
				if err != nil {
					return failed(err)
				}
				// The worker waits on the server now, and that is not time
				// its deadline measures. The trade-off: while any helper
				// call is in flight, a worker stuck in a built-in is not
				// killed either. That window is bounded by the execution's
				// timeout, and by the policy's HTTP timeout times the calls
				// the job may make.
				deadline.hold()
				go func(id int64) {
					defer deadline.release()
					answer := pool.help(calls, host, request)
					reply := message{Type: typeReply, Nonce: nonce, ID: id, Answer: &answer}
					contents := answer.Contents
					if contents == nil {
						contents = jsrun.FileOf(answer.Data)
					}
					var unread *unreadable
					if err := pipe.writeFile(reply, contents); errors.As(err, &unread) {
						// The worker waits for the rest of it, and nothing else can follow.
						broken.Store(unread)
						_ = w.cmd.Process.Kill()
					}
				}(m.ID)
				continue
			case methodStatic:
				if staticQuestions++; staticQuestions > maxStaticQuestions {
					return failed(protocolViolation("more than %d questions about static data", maxStaticQuestions))
				}
			case methodWait:
				if program == nil || m.Index < 0 || time.Duration(m.Index) > job.Limits.Timeout/time.Millisecond+1 {
					return failed(protocolViolation("a wait of %d ms", m.Index))
				}
				alarm.set(time.Duration(m.Index)*time.Millisecond, func() {
					_ = pipe.write(message{Type: typeReply, Nonce: nonce, ID: m.ID}, "")
				})
				continue
			case methodQuery:
				if program == nil {
					return failed(protocolViolation("a query from a worker that answers its own"))
				}
				reply, text, err := pool.query(calls, job, m, blob, deadline)
				if err != nil {
					w.healthy = false
					return jsrun.Result{}, err
				}
				if err := pipe.write(reply, text); err != nil {
					return failed(err)
				}
				continue
			}
			if len(blob) > 0 {
				return failed(protocolViolation("a %s question carrying data", m.Method))
			}
			if m.Method == methodNode || m.Method == methodItems {
				if questions[m.Name]++; questions[m.Name] > maxQuestionsPerNode || len(questions) > maxNodeQuestions {
					return failed(protocolViolation("too many questions about nodes"))
				}
			}
			began := time.Now()
			if m.Method == methodItems {
				giveBack, err := borrowItems(calls, host, m.Name, m.Index, job.Limits.Timeout, deadline)
				if err != nil {
					w.healthy = false
					return jsrun.Result{}, err
				}
				defer giveBack()
				borrowed = append(borrowed, giveBack)
			}
			waited := time.Since(began)
			reply, view, err := pool.answer(host, m)
			reply.Waited = waited.Milliseconds()
			if err == nil {
				err = pipe.write(reply, view)
			}
			if err != nil {
				return failed(err)
			}
		case typeDone:
			if int64(len(blob)) > job.Limits.MaxOutputBytes {
				return failed(protocolViolation("results larger than the %d-byte output cap", job.Limits.MaxOutputBytes))
			}
			pipe.close()
			runErr := m.Error.Decode()
			if runErr != nil && ctx.Err() != nil {
				// A cancelled run's requests end too, and the script may hear of
				// that before its worker is stopped. The error it makes of it is
				// not its own.
				w.healthy = false
				return jsrun.Result{}, context.Cause(ctx)
			}
			executed, err := outputsOf(m, blob)
			if err != nil {
				return failed(err)
			}
			// The calls the server answered, never what the worker says.
			executed.HelperCalls = helperCalls
			w.runs++
			if !claim(attemptFinished) || w.out.Buffered() > 0 {
				// Killed as the result arrived, or it wrote past its result:
				// the result is whole, the worker is not to be trusted again.
				w.healthy = false
			}
			if runmemory.Short() {
				// It would be stopped after Finish, which may wait for memory.
				w.healthy = false
				w.stop()
			}
			// The worker let go of what the script had before it answered. The
			// texts are still here, and what the answer is read into is asked
			// for by Finish.
			defer runmemory.Holds(ctx, large(int64(len(job.Input))+textOf(executed.Outputs)))()
			for _, giveBack := range append(borrowed, handBack) {
				giveBack()
			}
			result, err := job.Finish(ctx, executed, runErr)
			// A heap that hit its ceiling, an engine that faulted or a result
			// that did not add up starts the next job in a fresh process.
			if errors.Is(err, jsrun.ErrMemoryLimit) || errors.Is(err, jsrun.ErrEngineFault) {
				w.healthy = false
			}
			// Python that did not stop is left running in a worker that is ending.
			if pool.python && errors.Is(err, jsrun.ErrTimeLimit) {
				w.healthy = false
			}
			return result, err
		default:
			return failed(protocolViolation("a %q frame during a job", m.Type))
		}
	}
}

// wait is the one alarm a Node.js worker may have the server hold for it. Such
// a worker only ever reads, so while a timer of its code and a helper call are
// both outstanding it asks to be written to when the timer is due.
type wait struct{ timer *time.Timer }

func (w *wait) set(after time.Duration, ring func()) {
	w.stop()
	w.timer = time.AfterFunc(after, ring)
}

func (w *wait) stop() {
	if w.timer != nil {
		w.timer.Stop()
	}
}

// memoryInterval is how often a running worker's memory is read, as often as
// goja's own watchdog reads its heap.
const memoryInterval = 10 * time.Millisecond

// watchMemory calls kill once if w comes to hold more private memory than limit,
// or the most of all workers when the container is about to run out of it, until
// the returned function is called. A worker that ends a job still
// holding most of its limit is retired, so that what one job left behind is
// not counted against the next.
//
// What it holds is also told to the server's own collector, which gives way to
// it (see runmemory.Meter).
func watchMemory(w *worker, limit uint64, kill func(int32)) (stop func()) {
	done := make(chan struct{})
	var once sync.Once
	pid := w.cmd.Process.Pid
	w.peak.Store(0)
	watch := func() {
		ticker := time.NewTicker(memoryInterval)
		defer ticker.Stop()
		for {
			held := residentMemory(pid)
			w.memory.Set(int64(held))
			w.peak.Store(max(w.peak.Load(), held))
			if held > limit {
				kill(attemptOutOfMemory)
				return
			}
			if w.memory.Crowded() {
				kill(attemptCrowded)
				return
			}
			select {
			case <-done:
				return
			case <-ticker.C:
			}
		}
	}
	// Most jobs are over before their first reading.
	first := time.AfterFunc(memoryInterval, watch)
	return func() {
		once.Do(func() { close(done) })
		if first.Stop() {
			return
		}
		held := residentMemory(pid)
		w.memory.Set(int64(held))
		if held > limit/2 {
			w.healthy = false
		}
	}
}

// outputsOf cuts a done frame's blob into the results it carries.
func outputsOf(m message, blob []byte) (jsrun.Executed, error) {
	if m.Executed == nil {
		return jsrun.Executed{}, protocolViolation("a done frame with no result")
	}
	executed := *m.Executed
	executed.Outputs = make([]string, 0, len(m.OutputSizes))
	rest := blob
	for _, size := range m.OutputSizes {
		if size < 0 || size > len(rest) {
			return jsrun.Executed{}, protocolViolation("results that do not add up to what was sent")
		}
		executed.Outputs = append(executed.Outputs, string(rest[:size]))
		rest = rest[size:]
	}
	if len(rest) > 0 {
		return jsrun.Executed{}, protocolViolation("results that do not add up to what was sent")
	}
	return executed, nil
}

// failed ends a job whose worker broke off, and says why in the words the
// runtime uses: the time limit when the deadline killed it, the cancellation
// when the execution was cancelled, the memory limit when it ran out of
// memory, and an engine fault otherwise, naming a broken protocol or the
// worker's exit.
func (pool *Pool) failed(ctx context.Context, w *worker, job jsrun.Job, state *atomic.Int32, cause error) (jsrun.Result, error) {
	w.healthy = false
	var violation *protocolError
	protocol := errors.As(cause, &violation)
	stoppedByUs := false
	if state.CompareAndSwap(attemptRunning, attemptBroken) {
		if !protocol {
			// It closed its end, which it does by exiting: let it finish, so
			// its exit status says why.
			select {
			case <-w.exited:
			case <-time.After(2 * time.Second):
			}
		}
		if w.alive() {
			stoppedByUs = true
			_ = w.cmd.Process.Kill()
		}
	}
	<-w.exited
	switch state.Load() {
	case attemptPastDeadline:
		pool.logger.Warn("a "+pool.language()+" worker was killed past its job's deadline", "timeLimit", job.Limits.Timeout)
		return jsrun.Result{}, jsrun.TimeLimitError(job.Limits.Timeout)
	case attemptCancelled:
		return jsrun.Result{}, context.Cause(ctx)
	case attemptOutOfMemory:
		pool.logger.Warn("a "+pool.language()+" worker was killed past its memory limit", "heapCeiling", pool.heapCeiling)
		return jsrun.Result{}, jsrun.MemoryLimitError(pool.heapCeiling)
	}
	if state.Load() == attemptCrowded {
		pool.logger.Warn("a " + pool.language() + " worker was killed because the container was nearly out of memory")
		return jsrun.Result{}, jsrun.CrowdedError()
	}
	status, stderr := w.state.String(), w.stderr.String()
	pool.logger.Warn("a "+pool.language()+" worker broke off a job", "status", status, "cause", cause, "stderr", stderr)
	switch {
	case protocol:
		return jsrun.Result{}, jsrun.EngineFaultError("its worker process broke the protocol: " + violation.reason)
	case stoppedByUs:
		return jsrun.Result{}, jsrun.EngineFaultError("its worker process stopped answering")
	case ranOutOfMemory(stderr):
		return jsrun.Result{}, jsrun.MemoryLimitError(pool.heapCeiling)
	case strings.Contains(status, "signal: killed"):
		// Not by the pool. On a server it is the kernel's OOM killer, which
		// takes a worker first, as oom_score_adj asks it to.
		return jsrun.Result{}, errKilled
	}
	return jsrun.Result{}, jsrun.EngineFaultError("its worker process " + status)
}

// answer asks the engine what the code asked of it. A panic in the engine is the
// server's fault; the code sees no answer, and the server goes on.
func (pool *Pool) answer(host jsrun.Host, question message) (reply message, blob string, err error) {
	reply = message{Type: typeReply, Nonce: question.Nonce, ID: question.ID}
	defer func() {
		if recovered := recover(); recovered != nil {
			pool.logger.Error("answering a JavaScript worker panicked", "method", question.Method, "panic", recovered)
			reply, blob = message{Type: typeReply, Nonce: question.Nonce, ID: question.ID, Index: -1, Reason: "this is not available here"}, ""
		}
	}()
	switch question.Method {
	case methodStatic:
		blob = "{}"
		if host.StaticData != nil {
			text, err := host.StaticData(question.Name)
			if err != nil {
				reply.Reason, text = err.Error(), ""
			}
			blob = text
		}
	case methodNode:
		if host.Node != nil {
			blob, reply.Found = host.Node(question.Name)
		}
	case methodItems:
		if host.Items != nil {
			blob, reply.Files, reply.Found = host.Items(question.Name, question.Index)
		}
	case methodPair:
		reply.Index, reply.Reason = -1, "item lineage is not available here"
		if host.Pair != nil {
			reply.Index, reply.Reason = host.Pair(question.Name, question.Index)
		}
	case methodPrevious:
		blob = "{}"
		if host.Previous != nil {
			blob = host.Previous(question.Index)
		}
	default:
		return reply, "", protocolViolation("a question %q", question.Method)
	}
	return reply, blob, nil
}

// query answers $jmespath for a Node.js worker. The code stands still meanwhile, and
// its time runs on, so an answer that takes longer than that is worth nothing.
func (pool *Pool) query(ctx context.Context, job jsrun.Job, question message, data []byte, deadline *deadline) (reply message, answer string, err error) {
	handBack, err := borrow(ctx, func() int64 { return 2*int64(len(data)) + runmemory.Unpacked(data) }, job.Limits.Timeout, deadline)
	if err != nil {
		return message{}, "", err
	}
	defer handBack()
	reply = message{Type: typeReply, Nonce: question.Nonce, ID: question.ID}
	defer func() {
		if recovered := recover(); recovered != nil {
			pool.logger.Error("answering a JavaScript worker panicked", "method", question.Method, "panic", recovered)
			reply.Reason, answer = "$jmespath is not available here", ""
		}
	}()
	ctx, cancel := context.WithTimeout(ctx, job.Limits.Timeout)
	defer cancel()
	answer, failure := jsrun.Query(string(data), question.Name, ctx.Done())
	if failure != nil {
		reply.Reason = failure.Error()
	}
	return reply, answer, nil
}

// helperRequest reads a helper call: a helper the runtime has, carrying no
// more than one call may move.
func helperRequest(m message, blob []byte) (jsrun.HostRequest, error) {
	if m.Request == nil {
		return jsrun.HostRequest{}, protocolViolation("a helper call with no request")
	}
	switch m.Request.Method {
	case jsrun.HelperHTTPRequest, jsrun.HelperReadFile, jsrun.HelperWriteFile:
	default:
		return jsrun.HostRequest{}, protocolViolation("a helper %q", m.Request.Method)
	}
	if len(blob) > jsrun.MaxFileBytes {
		return jsrun.HostRequest{}, protocolViolation("a helper call carrying %d bytes, past the %d one call may move", len(blob), jsrun.MaxFileBytes)
	}
	request := *m.Request
	request.Data = blob
	return request, nil
}

// help answers one helper call, on its own goroutine. A panic in the server's
// helpers fails the call, never the server.
func (pool *Pool) help(ctx context.Context, host jsrun.Host, request jsrun.HostRequest) (answer jsrun.HostAnswer) {
	defer func() {
		if recovered := recover(); recovered != nil {
			pool.logger.Error("a JavaScript helper panicked", "helper", request.Method, "panic", recovered)
			answer = jsrun.HostAnswer{Failure: fmt.Sprintf("the helper failed (%v); this is a fault in the server, not in the code", recovered)}
		}
	}()
	if host.Call == nil {
		return jsrun.HostAnswer{Failure: "this.helpers." + request.Method + " is not available here"}
	}
	return host.Call(ctx, request)
}

// jobPipe is the server's writing end for one job. Once the job is over it
// writes nothing more, so a helper answered late cannot reach the next job.
type jobPipe struct {
	w      *worker
	mu     sync.Mutex
	closed bool
}

func (pipe *jobPipe) write(m message, blob string) error {
	pipe.mu.Lock()
	defer pipe.mu.Unlock()
	if pipe.closed {
		return nil
	}
	return writeFrame(pipe.w.in, m, blob)
}

func (pipe *jobPipe) writeFile(m message, file *jsrun.File) error {
	defer file.Close()
	pipe.mu.Lock()
	defer pipe.mu.Unlock()
	if pipe.closed {
		return nil
	}
	return writeFileFrame(pipe.w.in, m, file)
}

func (pipe *jobPipe) close() {
	pipe.mu.Lock()
	defer pipe.mu.Unlock()
	pipe.closed = true
}

// deadline kills a worker that runs past its job's allowance. It is held
// while the server answers a helper call: the worker is waiting on the
// server then, and the wait is bounded by the execution's context and the
// helper's own timeout instead.
type deadline struct {
	mu      sync.Mutex
	left    time.Duration
	since   time.Time
	timer   *time.Timer
	held    int
	stopped bool
	fire    func()
}

func newDeadline(allowance time.Duration, fire func()) *deadline {
	return &deadline{left: allowance, since: time.Now(), timer: time.AfterFunc(allowance, fire), fire: fire}
}

func (d *deadline) hold() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.held++
	if d.held > 1 || d.timer == nil {
		return
	}
	if !d.timer.Stop() {
		// It fired; there is nothing left to hold.
		d.timer = nil
		return
	}
	d.left -= time.Since(d.since)
}

func (d *deadline) release() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.held--
	if d.held > 0 || d.timer == nil || d.stopped {
		return
	}
	d.since = time.Now()
	d.timer = time.AfterFunc(max(d.left, 0), d.fire)
}

func (d *deadline) stop() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.stopped = true
	if d.timer != nil {
		d.timer.Stop()
	}
}

// errKilled is a worker the operating system killed.
var errKilled = errors.New("the worker was killed")

// ranOutOfMemory reads a dead worker's last words: Go's or V8's own
// out-of-memory failure, or V8's refusal of an array no heap could hold.
func ranOutOfMemory(stderr string) bool {
	return strings.Contains(stderr, "out of memory") || strings.Contains(stderr, "cannot allocate memory") ||
		strings.Contains(stderr, "invalid size error")
}

// addressSpace is a worker's address-space limit: generous next to its heap
// ceiling, since the watchdog stops scripts that grow step by step, and there
// only for the single allocation no watchdog can stop. An idle worker already
// reserves well over a gigabyte of address space, hence the baseline.
func addressSpace(heapCeiling uint64) uint64 { return 4*heapCeiling + 3<<30 }

// defaultCommand runs this binary as a worker.
func defaultCommand(heapCeiling uint64) *exec.Cmd {
	cmd := exec.Command(selfExecutable())
	cmd.Env = workerEnvironment(heapCeiling)
	return cmd
}

// workerEnvironment is everything a worker is told about its surroundings:
// the marker that makes it one, how hard its runtime may work, that a crash
// prints its reason without a dump of every goroutine, and the time zone
// settings that decide what `new Date()` shows, as they do in the server.
// None of the server's configuration or secrets.
func workerEnvironment(heapCeiling uint64) []string {
	env := []string{
		markerVariable + "=1",
		// One script and its garbage collector.
		"GOMAXPROCS=2",
		fmt.Sprintf("GOMEMLIMIT=%d", heapCeiling+heapCeiling/2),
		"GOTRACEBACK=none",
	}
	for _, name := range []string{"TZ", "ZONEINFO"} {
		if value, ok := os.LookupEnv(name); ok {
			env = append(env, name+"="+value)
		}
	}
	return env
}

func newNonce() string {
	var nonce [16]byte
	_, _ = rand.Read(nonce[:])
	return hex.EncodeToString(nonce[:])
}

// stderrLog keeps the start and the end of what a worker wrote to stderr:
// Go writes why it died first, and a stack after it.
type stderrLog struct {
	mu    sync.Mutex
	limit int
	head  []byte
	tail  []byte
	cut   bool
}

var _ io.Writer = (*stderrLog)(nil)

func (log *stderrLog) Write(p []byte) (int, error) {
	log.mu.Lock()
	defer log.mu.Unlock()
	written := len(p)
	if room := log.limit - len(log.head); room > 0 {
		take := min(room, len(p))
		log.head = append(log.head, p[:take]...)
		p = p[take:]
	}
	if len(p) > 0 {
		log.tail = append(log.tail, p...)
		if extra := len(log.tail) - log.limit; extra > 0 {
			log.tail = append(log.tail[:0], log.tail[extra:]...)
			log.cut = true
		}
	}
	return written, nil
}

func (log *stderrLog) String() string {
	log.mu.Lock()
	defer log.mu.Unlock()
	separator := ""
	if log.cut {
		separator = "\n…\n"
	}
	return strings.TrimSpace(string(log.head) + separator + string(log.tail))
}

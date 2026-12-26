// Command compare measures KilasFlow and n8n on the same machine, one engine
// at a time, under the same processor and memory limits, running the same
// workflows from the same exported JSON. See README.md.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/kilaslab/kilas-flow/internal/ai/openaitest"
)

// Record is one line of the result file.
type Record struct {
	Suite    string `json:"suite"`
	Engine   string `json:"engine"`
	Database string `json:"database"`
	Round    int    `json:"round"`
	Workload string `json:"workload,omitempty"`
	Progress bool   `json:"progress"`
	Workers  int    `json:"kilasWorkers,omitempty"`
	Memory   int    `json:"memoryLimitMiB"`
	// CPUs is docker's --cpus, and N8nHeap Node.js's heap, where one was set.
	CPUs    float64 `json:"cpuLimit,omitempty"`
	N8nHeap int     `json:"n8nHeapMiB,omitempty"`
	*LoadResult
	// Rate is the requests sent each second whether or not the ones before
	// were answered, instead of Callers.
	Rate int `json:"rate,omitempty"`
	// Finished counts the slow runs that ended with the right data, also after
	// their caller got an error, and LastSeconds is when the last one did.
	Finished      int     `json:"finished,omitempty"`
	FinishedWrong int     `json:"finishedWrong,omitempty"`
	LastSeconds   float64 `json:"lastSeconds,omitempty"`
	// Sent counts the correct answers of the workload in this engine's life,
	// and Saved the runs its own database holds as succeeded. They agree
	// unless a request failed for its caller while the run went on.
	Sent           int     `json:"sent,omitempty"`
	Saved          int     `json:"saved,omitempty"`
	SavedOther     int     `json:"savedOther,omitempty"`
	CPUMsPerRun    float64 `json:"cpuMsPerRun,omitempty"`
	BackendCPUMs   float64 `json:"backendCpuMsPerRun,omitempty"`
	StolenSeconds  float64 `json:"stolenSeconds,omitempty"`
	PeakMiB        float64 `json:"peakMiB,omitempty"`
	IdleMiB        float64 `json:"idleMiB,omitempty"`
	IdleCPUPercent float64 `json:"idleCpuPercent,omitempty"`
	// IdleBackendCPU is what an engine with nothing to do costs PostgreSQL.
	IdleBackendCPU   float64 `json:"idleBackendCpuPercent,omitempty"`
	FirstReadySecond float64 `json:"firstReadySeconds,omitempty"`
	RestartSecond    float64 `json:"restartSeconds,omitempty"`
	Failure          string  `json:"failure,omitempty"`
}

type session struct {
	ctx      context.Context
	options  Options
	out      *json.Encoder
	duration time.Duration
	warm     time.Duration
	progress bool
	database string
	failed   bool // a measurement failed on the engine that runs now
}

func (s *session) write(record Record) {
	record.Memory, record.CPUs = s.options.MemoryMiB, s.options.CPUs
	if strings.HasPrefix(record.Engine, "n8n") {
		record.N8nHeap = s.options.N8nHeapMiB
	}
	s.failed = s.failed || record.Failure != ""
	if err := s.out.Encode(record); err != nil {
		log.Fatal(err)
	}
	line := fmt.Sprintf("%-8s r%d %-10s %-8s %-9s", record.Suite, record.Round, record.Engine, record.Database, record.Workload)
	switch {
	case record.LoadResult != nil && (record.Suite == slowSuite || record.Suite == agentsSuite):
		line += fmt.Sprintf(" %d right, %d not  p50 %8.1f p95 %8.1f p99 %8.1f max %8.1f ms  peak %5.0f MiB  saved %d/%d (+%d)",
			record.Completed, record.failures(), record.P50, record.P95, record.P99, record.Max, record.PeakMiB, record.Saved, record.Sent, record.SavedOther)
		if record.Suite == slowSuite && record.Rate == 0 {
			line += fmt.Sprintf(" finished %d, %d wrong, the last after %.1f s", record.Finished, record.FinishedWrong, record.LastSeconds)
		}
	case record.LoadResult != nil:
		line += fmt.Sprintf(" c=%-4d %7.1f/s p50 %8.1f p95 %8.1f p99 %8.1f ms  cpu %6.1f + db %5.1f ms/run  peak %5.0f MiB  saved %d/%d (+%d)",
			record.Callers, record.PerSecond, record.P50, record.P95, record.P99, record.CPUMsPerRun, record.BackendCPUMs, record.PeakMiB, record.Saved, record.Sent, record.SavedOther)
	default:
		line += fmt.Sprintf(" first %.2fs restart %.2fs idle %.0f MiB cpu %.2f%% + db %.2f%%", record.FirstReadySecond, record.RestartSecond, record.IdleMiB, record.IdleCPUPercent, record.IdleBackendCPU)
	}
	if record.LoadResult != nil && len(record.Errors) > 0 {
		line += fmt.Sprintf(" ERRORS %v", record.Errors)
	}
	log.Print(line + " " + record.Failure)
}

func (s *session) fail(suite, kind string, round int, workload string, err error) {
	s.write(Record{Suite: suite, Engine: kind, Database: s.database, Round: round, Workload: workload, Progress: s.progress, Failure: err.Error()})
}

// backends is PostgreSQL, and Redis while queue mode runs: work an engine
// causes outside its own containers.
func (s *session) backends(kind string) (Usage, error) {
	names := []string{"postgres"}
	if kind == "n8n-queue" {
		names = append(names, "redis")
	}
	var usage Usage
	for _, name := range names {
		id, err := docker(s.ctx, nil, "inspect", "-f", "{{.Id}}", prefix+name)
		if err != nil {
			return usage, err
		}
		usage.ids = append(usage.ids, id)
	}
	return usage, nil
}

// measure drives one workload at each caller count on a running engine.
func (s *session) measure(suite string, engine *Engine, round int, workload Workload, callers []int) {
	if err := engine.Install(s.ctx, workload, s.progress); err != nil {
		s.fail(suite, engine.Kind, round, workload.Key, err)
		return
	}
	payload, check, err := request(workload)
	if err != nil {
		s.fail(suite, engine.Kind, round, workload.Key, err)
		return
	}
	targets := []target{{engine.urls[workload.Key], shot{payload, check}}}
	warm := Drive(s.ctx, targets, min(8, slices.Max(callers)), s.warm)
	sent, failed := warm.Completed, warm.failures()
	if warm.Completed == 0 {
		s.fail(suite, engine.Kind, round, workload.Key, fmt.Errorf("no correct answer while warming up: %v", warm.Errors))
		return
	}
	if _, _, err := engine.Settle(s.ctx, workload.Key, sent, failed); err != nil {
		s.fail(suite, engine.Kind, round, workload.Key, err)
		return
	}
	// Both databases were empty a moment ago, so their planner statistics
	// describe empty tables until autovacuum's next visit, up to a minute
	// later. Refreshing them measures the database an installation lives with.
	if s.database == "postgres" {
		if _, err := query(s.ctx, engine.dbName, "ANALYZE"); err != nil {
			s.fail(suite, engine.Kind, round, workload.Key, err)
			return
		}
	}
	backends, err := s.backends(engine.Kind)
	if err != nil {
		s.fail(suite, engine.Kind, round, workload.Key, err)
		return
	}
	for _, count := range callers {
		before, err := engine.usage.CPUSeconds()
		backendBefore, backendErr := backends.CPUSeconds()
		if err = errors.Join(err, backendErr); err != nil {
			s.fail(suite, engine.Kind, round, workload.Key, err)
			return
		}
		stolenBefore := stolen()
		stopPeak := engine.usage.peakMemory()
		result := Drive(s.ctx, targets, count, s.duration)
		sent, failed = sent+result.Completed, failed+result.failures()
		saved, other, settleErr := engine.Settle(s.ctx, workload.Key, sent, failed)
		after, err := engine.usage.CPUSeconds()
		backendAfter, backendErr := backends.CPUSeconds()
		record := Record{
			Suite: suite, Engine: engine.Kind, Database: s.database, Round: round, Workload: workload.Key, Progress: s.progress,
			LoadResult: &result, Sent: sent, Saved: saved, SavedOther: other, PeakMiB: stopPeak(), StolenSeconds: stolen() - stolenBefore,
		}
		if engine.isKilas() {
			record.Workers = s.options.KilasWorkers
		}
		if result.Completed > 0 {
			record.CPUMsPerRun = (after - before) * 1000 / float64(result.Completed)
			record.BackendCPUMs = (backendAfter - backendBefore) * 1000 / float64(result.Completed)
		}
		if result.Completed == 0 {
			err = errors.Join(err, fmt.Errorf("no correct answer: %v", result.Errors))
		}
		// An interrupt cuts the window short, so what it holds is no measurement.
		if err := errors.Join(settleErr, err, backendErr, s.ctx.Err()); err != nil {
			record.Failure = err.Error()
		}
		s.write(record)
		if settleErr != nil {
			// The next caller count answers for its own runs only.
			sent, failed = saved, other
		}
	}
}

// order alternates which engine goes first, so neither always meets a machine
// the other has warmed.
func order(engines []string, round int) []string {
	result := slices.Clone(engines)
	if round%2 == 0 {
		slices.Reverse(result)
	}
	return result
}

func startStub(options *Options, modelDelay time.Duration) error {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	options.Stub = listener.Addr().String()
	options.slow = &slowService{finished: map[int]time.Time{}}
	options.model = openaitest.NewFunc(noTest{}, func(request openaitest.Request) openaitest.Reply { return answerChat(request, modelDelay) })
	mux := http.NewServeMux()
	mux.HandleFunc("GET /delay", func(w http.ResponseWriter, _ *http.Request) {
		time.Sleep(50 * time.Millisecond)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	})
	mux.HandleFunc("GET /slow", options.slow.call)
	mux.HandleFunc("GET /finish", options.slow.finish)
	mux.Handle("/v1/", options.model)
	server := &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	go func() { _ = server.Serve(listener) }()
	return nil
}

func commandOutput(name string, arguments ...string) string {
	raw, err := exec.Command(name, arguments...).Output()
	if err != nil {
		return "unknown"
	}
	return strings.TrimSpace(string(raw))
}

func imageFacts(image string) map[string]string {
	return map[string]string{
		"image":  image,
		"digest": commandOutput("docker", "image", "inspect", "-f", "{{.Id}}", image),
		"size":   commandOutput("docker", "image", "ls", "--format", "{{.Size}}", image),
	}
}

func parseCallers(text string) ([]int, error) {
	var callers []int
	for part := range strings.SplitSeq(text, ",") {
		value, err := strconv.Atoi(strings.TrimSpace(part))
		if err != nil || value < 1 {
			return nil, fmt.Errorf("%q is not a list of caller counts", text)
		}
		callers = append(callers, value)
	}
	return callers, nil
}

func main() {
	var options Options
	flag.StringVar(&options.KilasImage, "kilasflow-image", "kilasflow:local", "KilasFlow image, built from the commit under test")
	flag.StringVar(&options.KilasNodeImage, "kilasflow-node-image", "kilasflow:local-node", "KilasFlow image with Node.js in it, for kilasflow-node")
	flag.StringVar(&options.N8nImage, "n8n-image", "n8nio/n8n:stable", "n8n image; pin a digest for a published run")
	flag.StringVar(&options.PostgresImage, "postgres-image", "postgres:17-alpine", "PostgreSQL image")
	flag.StringVar(&options.RedisImage, "redis-image", "redis:8-alpine", "Redis image, for n8n's queue mode")
	flag.StringVar(&options.AppCPUs, "app-cpus", "0,1", "cores the engine may use")
	flag.StringVar(&options.BackendCPUs, "backend-cpus", "2", "cores PostgreSQL and Redis may use")
	flag.IntVar(&options.MemoryMiB, "memory", 4096, "memory limit of the engine, MiB")
	flag.IntVar(&options.KilasWorkers, "kilasflow-workers", 32, "KilasFlow's execution.max_concurrent (its default is 10; n8n has no limit); 0, and in the suites slow and agents unless it is given, leaves the default")
	flag.IntVar(&options.Pool, "pool", 40, "PostgreSQL connections each engine may hold (n8n's default is 2, KilasFlow's follows its workers); 0, and in the suites slow and agents unless it is given, leaves the default")
	flag.Float64Var(&options.CPUs, "cpus", 0, "processor limit of the engine in cores, like a pod's (docker --cpus); 0 is none beyond -app-cpus")
	flag.IntVar(&options.N8nHeapMiB, "n8n-heap", 0, "Node.js heap of n8n, MiB (--max-old-space-size); 0 leaves it to Node.js")
	var waits WaitPlan
	flag.IntVar(&waits.SlowRuns, "slow-runs", 60, "suite slow: runs started at once that call the slow service")
	flag.DurationVar(&waits.SlowDelay, "slow-delay", 15*time.Second, "suite slow: how long the service takes, up to a third more")
	flag.IntVar(&waits.SmallRate, "small-rate", 20, "suite slow: small webhooks a second beside them")
	flag.IntVar(&waits.Chats, "chats", 25, "suite agents: chats started at once")
	flag.DurationVar(&waits.ModelDelay, "model-delay", time.Second, "suite agents: how long the model takes for each of the two calls of a chat")
	workflows := flag.Int("workflows", 100, "suite many: active workflows, called in turns")
	suite := flag.String("suite", "load", "load, startup, many (many workflows in turns), slow (runs that wait for a slow service beside small webhooks) or agents (many AI agent chats at once)")
	engines := flag.String("engines", "kilasflow,n8n", "engines to run, of kilasflow, kilasflow-node, n8n and n8n-queue")
	database := flag.String("database", "postgres", "postgres or sqlite")
	only := flag.String("only", "", "comma-separated workload keys (default: all)")
	large := flag.Bool("large", false, "measure the large workloads instead of the usual ones; best with -callers 1,4")
	callersText := flag.String("callers", "1,32", "concurrent callers, one measurement each")
	rounds := flag.Int("rounds", 4, "rounds, best an even number; every round starts each engine fresh, in alternating order")
	duration := flag.Duration("duration", 10*time.Second, "length of one measurement")
	warm := flag.Duration("warm", 5*time.Second, "warm-up before each workload")
	idle := flag.Duration("idle", 30*time.Second, "wait before idle memory is read (startup suite)")
	progress := flag.Bool("progress", false, "save each step as it finishes instead of once at the end")
	output := flag.String("out", "compare.jsonl", "result file, appended to")
	flag.Parse()
	log.SetFlags(log.Ltime)

	callers, err := parseCallers(*callersText)
	if err != nil {
		log.Fatal(err)
	}
	if !slices.Contains([]string{"load", "startup", manySuite, slowSuite, agentsSuite}, *suite) {
		log.Fatalf("there is no suite %q", *suite)
	}
	if waits.SlowRuns < 1 || waits.SmallRate < 1 || waits.Chats < 1 || *workflows < 1 {
		log.Fatal("-slow-runs, -small-rate, -chats and -workflows are at least 1")
	}
	if *suite == slowSuite || *suite == agentsSuite {
		given := map[string]bool{}
		flag.Visit(func(f *flag.Flag) { given[f.Name] = true })
		if !given["kilasflow-workers"] {
			options.KilasWorkers = 0
		}
		if !given["pool"] {
			options.Pool = 0
		}
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	if err := run(ctx, options, runPlan{
		suite: *suite, engines: strings.Split(*engines, ","), database: *database, only: *only, callers: callers,
		rounds: *rounds, duration: *duration, warm: *warm, idle: *idle, progress: *progress, large: *large, output: *output, waits: waits, workflows: *workflows,
	}); err != nil {
		log.Fatal(err)
	}
}

type runPlan struct {
	suite, database, only, output string
	engines                       []string
	callers                       []int
	rounds                        int
	duration, warm, idle          time.Duration
	progress, large               bool
	waits                         WaitPlan
	workflows                     int
}

func run(ctx context.Context, options Options, plan runPlan) error {
	// The containers have fixed names and ports, so a second run would remove
	// the first one's.
	lock, err := net.Listen("tcp", "127.0.0.1:"+strconv.Itoa(lockPort))
	if err != nil {
		return fmt.Errorf("another comparison is running: %w", err)
	}
	defer lock.Close()
	if err := startStub(&options, plan.waits.ModelDelay); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(plan.output), 0o755); err != nil {
		return err
	}
	// Read before the result file, which may lie in the repository, exists.
	uncommitted := commandOutput("git", "status", "--porcelain") != ""
	file, err := os.OpenFile(plan.output, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer file.Close()
	encoder := json.NewEncoder(file)
	if err := encoder.Encode(map[string]any{
		"suite": "environment", "at": time.Now().UTC().Format(time.RFC3339), "arguments": os.Args[1:],
		"harnessCommit": commandOutput("git", "rev-parse", "HEAD"), "kernel": commandOutput("uname", "-srm"),
		"cpu":   commandOutput("sh", "-c", "grep -m1 'model name' /proc/cpuinfo | cut -d: -f2; nproc --all"),
		"load":  commandOutput("cut", "-d ", "-f1-3", "/proc/loadavg"),
		"kilas": imageFacts(options.KilasImage), "kilasNode": imageFacts(options.KilasNodeImage), "n8n": imageFacts(options.N8nImage), "postgres": imageFacts(options.PostgresImage), "redis": imageFacts(options.RedisImage),
		"appCpus": options.AppCPUs, "backendCpus": options.BackendCPUs, "memoryMiB": options.MemoryMiB, "pool": options.Pool, "kilasWorkers": options.KilasWorkers, "cpus": options.CPUs, "n8nHeapMiB": options.N8nHeapMiB,
		"uncommitted": uncommitted,
	}); err != nil {
		return err
	}
	stop, err := StartBackends(ctx, options)
	defer stop()
	if err != nil {
		return err
	}
	workloads := Workloads()
	if plan.large {
		workloads = LargeWorkloads()
	}
	if plan.only != "" {
		keys := strings.Split(plan.only, ",")
		workloads = slices.DeleteFunc(workloads, func(w Workload) bool { return !slices.Contains(keys, w.Key) })
		if len(workloads) != len(keys) {
			return fmt.Errorf("-only %q names an unknown workload", plan.only)
		}
	}
	s := &session{ctx: ctx, options: options, out: encoder, duration: plan.duration, warm: plan.warm, progress: plan.progress, database: plan.database}
	for round := 1; round <= plan.rounds; round++ {
		for _, kind := range order(plan.engines, round) {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			s.round(plan, kind, round, workloads)
		}
	}
	return nil
}

func (s *session) round(plan runPlan, kind string, round int, workloads []Workload) {
	s.failed = false
	engine, err := StartEngine(s.ctx, kind, s.database, s.options)
	defer func() { engine.Stop() }()
	if err != nil {
		s.fail(plan.suite, kind, round, "", err)
		return
	}
	if plan.suite == slowSuite || plan.suite == agentsSuite {
		s.waitMeasure(plan.suite, plan.waits, engine, round)
		return
	}
	if plan.suite == manySuite {
		if err := s.many(plan, engine, round); err != nil {
			s.fail(plan.suite, kind, round, "", err)
		}
		return
	}
	if plan.suite != "startup" {
		for _, workload := range workloads {
			// One that ran out of memory takes nothing down but itself.
			if s.failed && s.ctx.Err() == nil {
				s.failed = false
				engine.Stop()
				if engine, err = StartEngine(s.ctx, kind, s.database, s.options); err != nil {
					s.fail(plan.suite, kind, round, workload.Key, err)
					continue
				}
			}
			s.measure(plan.suite, engine, round, workload, plan.callers)
		}
		return
	}
	probe := Workloads()[0]
	if err := engine.Install(s.ctx, probe, s.progress); err != nil {
		s.fail(plan.suite, kind, round, probe.Key, err)
		return
	}
	restart, err := engine.Restart(s.ctx, probe)
	if err != nil {
		s.fail(plan.suite, kind, round, probe.Key, err)
		return
	}
	backends, err := s.backends(kind)
	if err != nil {
		s.fail(plan.suite, kind, round, probe.Key, err)
		return
	}
	time.Sleep(plan.idle)
	before, errBefore := engine.usage.CPUSeconds()
	backendBefore, errBackendBefore := backends.CPUSeconds()
	time.Sleep(10 * time.Second)
	after, errAfter := engine.usage.CPUSeconds()
	backendAfter, errBackendAfter := backends.CPUSeconds()
	memory, errMemory := engine.usage.MemoryMiB()
	record := Record{
		Suite: plan.suite, Engine: kind, Database: s.database, Round: round, Progress: s.progress,
		FirstReadySecond: engine.firstReady.Seconds(), RestartSecond: restart.Seconds(),
		IdleMiB: memory, IdleCPUPercent: (after - before) * 10,
		IdleBackendCPU: (backendAfter - backendBefore) * 10,
	}
	if err := errors.Join(errBefore, errAfter, errMemory, errBackendBefore, errBackendAfter); err != nil {
		record.Failure = err.Error()
	}
	s.write(record)
}

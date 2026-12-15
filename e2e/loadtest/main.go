// Command loadtest measures kilasflow's execution queue on PostgreSQL: how
// many executions per second it completes, how long a run waits for a worker,
// whether fair claiming protects quiet tenants from a noisy one, and where the
// queue stops keeping up.
//
// It boots the kilasflow binary it is given against a fresh database per
// scenario on a PostgreSQL server the operator provides, provisions tenants
// over the API, drives each tenant's webhook open loop, then reads the
// executions' timestamps back from the database. See README.md.
package main

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5"
)

// Scenario is one measured run: a deployment configuration and a load shape.
type Scenario struct {
	Name             string `json:"name"`
	Description      string `json:"description"`
	Workflow         string `json:"workflow"`
	MaxConcurrent    int    `json:"maxConcurrent"`
	MaxOpenConns     int    `json:"maxOpenConns"` // 0 = derived by the server
	WebhookPerMinute int    `json:"webhookPerMinute"`
	// MaxQueuedPerTenant is execution.max_queued_per_tenant; 0 leaves the
	// server's default.
	MaxQueuedPerTenant int           `json:"maxQueuedPerTenant,omitempty"`
	Groups             []TenantGroup `json:"groups"`
	// Warmup is excluded from the steady-state window. Stages of a ramp are
	// analysed one by one instead.
	Warmup      time.Duration `json:"warmup"`
	Drain       time.Duration `json:"drainLimit"`
	Seed        uint64        `json:"seed"`
	MaxInFlight int           `json:"generatorMaxInFlight"`
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "loadtest:", err)
		os.Exit(1)
	}
}

func run() error {
	binary := flag.String("bin", "bin/kilasflow", "kilasflow binary to test")
	adminDSN := flag.String("admin-dsn", os.Getenv("KILASFLOW_LOADTEST_ADMIN_DSN"),
		"postgres:// URL of a THROWAWAY server with CREATEDB; each scenario gets a fresh database named "+databasePrefix+"<scenario> (env KILASFLOW_LOADTEST_ADMIN_DSN)")
	suiteName := flag.String("suite", "smoke", "scenario suite: smoke, full, or one of: "+strings.Join(suiteNames(), ", "))
	only := flag.String("only", "", "regular expression: run only the scenarios whose name matches")
	outDir := flag.String("out", "e2e/loadtest/results", "where result JSON and the summary CSV are written")
	workDir := flag.String("work", "", "where server configs and logs go (default: a new temp dir)")
	statStatements := flag.Bool("pg-stat-statements", false, "record the top statements from pg_stat_statements (needs it in shared_preload_libraries; resets its counters, cluster-wide)")
	allowRemote := flag.Bool("allow-remote-db", false, "allow an -admin-dsn host that is not this machine (the tool creates and drops databases and resets pg_stat_statements there)")
	keep := flag.Bool("keep-databases", false, "do not drop the scenario databases afterwards")
	list := flag.Bool("list", false, "print the scenarios of the suite and exit")
	flag.Parse()

	// Each server runs in its own work directory, so a relative binary path
	// (the Makefile passes bin/kilasflow-loadtest) has to be resolved here,
	// against the directory the test was started from.
	if absolute, err := filepath.Abs(*binary); err == nil {
		*binary = absolute
	}

	scenarios, err := Suite(*suiteName)
	if err != nil {
		return err
	}
	if *only != "" {
		pattern, err := regexp.Compile(*only)
		if err != nil {
			return err
		}
		var kept []Scenario
		for _, scenario := range scenarios {
			if pattern.MatchString(scenario.Name) {
				kept = append(kept, scenario)
			}
		}
		scenarios = kept
	}
	if *list {
		for _, scenario := range scenarios {
			fmt.Printf("%-28s %s (%s)\n", scenario.Name, scenario.Description, formatDuration(TotalDuration(scenario.Groups)))
		}
		return nil
	}
	if len(scenarios) == 0 {
		return errors.New("no scenario selected")
	}
	if *adminDSN == "" {
		return errors.New("-admin-dsn (or KILASFLOW_LOADTEST_ADMIN_DSN) is required: a postgres:// URL of a throwaway server")
	}
	if err := checkAdminHost(*adminDSN, *allowRemote); err != nil {
		return err
	}
	if _, err := os.Stat(*binary); err != nil {
		return fmt.Errorf("kilasflow binary: %w (build it with `make build-server` or pass -bin)", err)
	}
	if *workDir == "" {
		*workDir, err = os.MkdirTemp("", "kilasflow-loadtest-")
		if err != nil {
			return err
		}
	}
	if err := os.MkdirAll(*outDir, 0o755); err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	environment, err := DescribeEnvironment(ctx, *adminDSN, *binary)
	if err != nil {
		return err
	}
	fmt.Printf("loadtest: %d scenario(s); work dir %s\n", len(scenarios), *workDir)
	var results []Result
	for _, scenario := range scenarios {
		fmt.Printf("== %s: %s\n", scenario.Name, scenario.Description)
		result, err := RunScenario(ctx, scenario, *binary, *adminDSN, *workDir, *statStatements, *keep)
		if err != nil {
			return fmt.Errorf("scenario %s: %w", scenario.Name, err)
		}
		result.Environment = environment
		path := filepath.Join(*outDir, scenario.Name+".json")
		encoded, err := json.MarshalIndent(result, "", "  ")
		if err != nil {
			return err
		}
		if err := os.WriteFile(path, append(encoded, '\n'), 0o644); err != nil {
			return err
		}
		printSummary(result)
		results = append(results, result)
		if ctx.Err() != nil {
			return ctx.Err()
		}
	}
	return writeSummaryCSV(filepath.Join(*outDir, "summary-"+*suiteName+".csv"), results)
}

// Environment is the machine and software every result was measured on.
type Environment struct {
	Date      string  `json:"date"`
	Commit    string  `json:"commit"`
	CPUModel  string  `json:"cpuModel"`
	Cores     int     `json:"cores"`
	MemoryGiB float64 `json:"memoryGiB"`
	Kernel    string  `json:"kernel"`
	GoVersion string  `json:"goVersion"`
	Binary    string  `json:"kilasflowVersion"`
	// BinaryCommit is the commit the tested binary was built from, read from
	// its Go build information; Commit is the harness's own checkout.
	BinaryCommit string            `json:"binaryCommit,omitempty"`
	Postgres     string            `json:"postgres"`
	PGSettings   map[string]string `json:"postgresSettings"`
	SameMachine  string            `json:"note"`
}

// DescribeEnvironment records what the numbers were measured on.
func DescribeEnvironment(ctx context.Context, adminDSN, binary string) (Environment, error) {
	environment := Environment{
		Date:        time.Now().UTC().Format(time.RFC3339),
		Cores:       runtime.NumCPU(),
		GoVersion:   runtime.Version(),
		PGSettings:  map[string]string{},
		SameMachine: "load generator, kilasflow and PostgreSQL share this one machine",
	}
	if out, err := exec.Command("git", "rev-parse", "HEAD").Output(); err == nil {
		environment.Commit = strings.TrimSpace(string(out))
		if status, err := exec.Command("git", "status", "--porcelain", "--untracked-files=no").Output(); err == nil && len(strings.TrimSpace(string(status))) > 0 {
			environment.Commit += "-dirty"
		}
	}
	if out, err := exec.Command(binary, "--version").CombinedOutput(); err == nil {
		environment.Binary = strings.TrimSpace(string(out))
	}
	// The commit above is the harness's checkout; the server under test may
	// have been built from another one, and that is the one the numbers are of.
	environment.BinaryCommit = binaryRevision(binary)
	if data, err := os.ReadFile("/proc/cpuinfo"); err == nil {
		for _, line := range strings.Split(string(data), "\n") {
			if value, ok := strings.CutPrefix(line, "model name"); ok {
				environment.CPUModel = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(value), ":"))
				break
			}
		}
	}
	if data, err := os.ReadFile("/proc/meminfo"); err == nil {
		for _, line := range strings.Split(string(data), "\n") {
			if value, ok := strings.CutPrefix(line, "MemTotal:"); ok {
				fields := strings.Fields(value)
				if kb, err := strconv.ParseFloat(fields[0], 64); err == nil {
					environment.MemoryGiB = roundTo(kb/1024/1024, 1)
				}
			}
		}
	}
	if data, err := os.ReadFile("/proc/sys/kernel/osrelease"); err == nil {
		environment.Kernel = strings.TrimSpace(string(data))
	}
	conn, err := pgx.Connect(ctx, adminDSN)
	if err != nil {
		return environment, fmt.Errorf("connect with the admin DSN: %w", err)
	}
	defer conn.Close(ctx)
	_ = conn.QueryRow(ctx, "SELECT version()").Scan(&environment.Postgres)
	for _, setting := range []string{"max_connections", "shared_buffers", "work_mem", "effective_cache_size",
		"synchronous_commit", "fsync", "wal_level", "max_wal_size", "checkpoint_timeout", "shared_preload_libraries"} {
		var value string
		if err := conn.QueryRow(ctx, "SELECT current_setting($1)", setting).Scan(&value); err == nil {
			environment.PGSettings[setting] = value
		}
	}
	return environment, nil
}

// Result is everything measured for one scenario.
type Result struct {
	Scenario    Scenario       `json:"scenario"`
	Environment Environment    `json:"environment"`
	Server      map[string]any `json:"server"`

	Tenants           int               `json:"tenants"`
	LoadSeconds       float64           `json:"loadSeconds"`
	WindowSeconds     float64           `json:"steadyWindowSeconds"`
	Offered           int               `json:"offeredDeliveries"`
	OfferedRate       float64           `json:"offeredPerSecondInWindow"`
	Accepted          int               `json:"acceptedDeliveries"`
	AcceptedRate      float64           `json:"acceptedPerSecondInWindow"`
	Throughput        float64           `json:"completedPerSecondInWindow"`
	Rejections        map[string]int    `json:"rejections"`
	DeliveriesByGroup map[string][2]int `json:"offeredAndAcceptedByGroup"`
	RejectionSample   map[string]string `json:"rejectionExamples"`
	HTTPAccept        Percentiles       `json:"httpAcceptLatency"`
	GeneratorLag      Percentiles       `json:"generatorLag"`

	ExecutionRows   int            `json:"executionRows"`
	StatusCounts    map[string]int `json:"executionStatus"`
	UnfinishedAtEnd int            `json:"unfinishedAtCutoff"`
	DrainSeconds    float64        `json:"drainSeconds"`
	Drained         bool           `json:"drained"`

	Latency        LatencySummary            `json:"latencyInWindow"`
	LatencyByGroup map[string]LatencySummary `json:"latencyInWindowByGroup"`
	StartsByTenant map[string]int            `json:"startsInWindowByTenant"`
	StartShare     map[string]float64        `json:"startShareInWindowByGroup"`
	QuietTenantP95 map[string]float64        `json:"perTenantQueueWaitP95Spread,omitempty"`

	Stages []StageResult `json:"stages,omitempty"`
	// SustainedRate is the highest stage completion rate among the stages
	// that kept up (see StageResult.KeptUp); PeakRate the highest of any.
	SustainedRate float64 `json:"sustainedCompletedPerSecond,omitempty"`
	PeakRate      float64 `json:"peakCompletedPerSecond,omitempty"`

	MaxQueued     int64   `json:"maxQueued"`
	MeanServerCPU float64 `json:"meanServerCores"`
	MeanPGCPU     float64 `json:"meanPostgresCores"`
	MeanGenCPU    float64 `json:"meanGeneratorCores"`
	MeanHostBusy  float64 `json:"meanHostBusyCores"`
	// MeanOtherCPU is host CPU used by anything other than the server,
	// PostgreSQL and the generator: background noise on the machine.
	MeanOtherCPU  float64  `json:"meanOtherProcessCores"`
	MaxPGConns    int64    `json:"maxPostgresConnections"`
	Samples       []Sample `json:"samples"`
	CompletedPerS []int    `json:"completedPerSecond"`

	ServerLog  []LogProblem    `json:"serverLogProblems"`
	Statements []StatementCost `json:"topStatements,omitempty"`
	ClaimCheck *ClaimMetric    `json:"claimHistogramCrossCheck,omitempty"`
	ServerDied bool            `json:"serverDied"`
}

// StageResult is one step of a ramp.
type StageResult struct {
	Index        int         `json:"index"`
	OfferedRate  float64     `json:"offeredPerSecond"`
	AcceptedRate float64     `json:"acceptedPerSecond"`
	Completed    float64     `json:"completedPerSecond"`
	Rejected     int         `json:"rejected"`
	QueuedAtEnd  int64       `json:"queuedAtStageEnd"`
	MeanHostBusy float64     `json:"meanHostBusyCores"`
	MeanPGConns  float64     `json:"meanPostgresConnections"`
	MeanFairPick float64     `json:"meanFairPickMs"`
	QueueWait    Percentiles `json:"enqueueToStart"`
	EndToEnd     Percentiles `json:"enqueueToFinish"`
	// KeptUp: completions within 5% of acceptances and no more than one
	// second of arrivals left queued at the stage's end.
	KeptUp bool `json:"keptUp"`
}

// RunScenario boots a server for the scenario, loads it and measures it.
func RunScenario(ctx context.Context, scenario Scenario, binary, adminDSN, workDir string, statStatements, keep bool) (Result, error) {
	result := Result{Scenario: scenario, Server: map[string]any{}}
	stub, stopStub := "", func() {}
	if scenario.Workflow == "http50" {
		var err error
		stub, stopStub, err = StartStub()
		if err != nil {
			return result, err
		}
	}
	defer stopStub()
	instance, err := StartInstance(ctx, ServerOptions{
		Binary: binary, AdminDSN: adminDSN, WorkDir: workDir, Scenario: scenario.Name,
		MaxConcurrent: scenario.MaxConcurrent, MaxOpenConns: scenario.MaxOpenConns, WebhookPerMinute: scenario.WebhookPerMinute,
		MaxQueuedPerTenant: scenario.MaxQueuedPerTenant,
		StubEndpoint:       stub, PGStatStatements: statStatements, ConfigDescription: result.Server,
	})
	if err != nil {
		return result, err
	}
	defer func() {
		instance.Stop()
		if !keep {
			_ = dropDatabase(context.Background(), adminDSN, instance.Database)
		}
	}()
	result.Server["logPath"] = instance.LogPath
	document, err := Workflow(scenario.Workflow, stub)
	if err != nil {
		return result, err
	}
	tenants, err := instance.Provision(ctx, scenario.Groups, document)
	if err != nil {
		return result, err
	}
	result.Tenants = len(tenants)
	arrivals := BuildSchedule(scenario.Groups, scenario.Seed)
	total := TotalDuration(scenario.Groups)
	fmt.Printf("   %d tenants provisioned; %d deliveries over %s\n", len(tenants), len(arrivals), formatDuration(total))

	time.Sleep(2 * time.Second) // let activation settle and the pool go idle
	if statStatements {
		ResetStatements(ctx, instance.DSN)
	}
	logOffset := LogSize(instance.LogPath)
	start := time.Now().Add(500 * time.Millisecond)
	sampler, err := StartSampler(ctx, instance.DSN, instance.PID(), start)
	if err != nil {
		return result, err
	}
	sends := RunLoad(ctx, start, arrivals, tenants, instance.BaseURL, scenario.MaxInFlight)
	loadEnd := start.Add(total)

	// Drain: wait for the queue to empty, up to the scenario's limit.
	drainStart := time.Now()
	result.Drained = waitForDrain(ctx, instance, scenario.Drain)
	result.DrainSeconds = roundTo(time.Since(drainStart).Seconds(), 1)
	samples := sampler.Stop()
	cutoff := time.Now()
	result.ServerDied = !instance.Alive()
	result.ClaimCheck = ScrapeClaimMetric(instance.MetricsURL)
	if statStatements {
		result.Statements = TopStatements(ctx, instance.DSN, 10)
	}
	rows, err := ReadExecutions(ctx, instance.DSN)
	if err != nil {
		return result, fmt.Errorf("read executions: %w", err)
	}
	result.ServerLog = ScanLog(instance.LogPath, logOffset)
	analyse(&result, scenario, tenants, sends, rows, samples, start, loadEnd, cutoff)
	return result, nil
}

func waitForDrain(ctx context.Context, instance *Instance, limit time.Duration) bool {
	conn, err := pgx.Connect(ctx, instance.DSN)
	if err != nil {
		return false
	}
	defer conn.Close(context.Background())
	deadline := time.Now().Add(limit)
	for {
		var pending int64
		err := conn.QueryRow(ctx, `SELECT count(*) FROM executions WHERE status IN ('queued','running','cancelling')`).Scan(&pending)
		if err == nil && pending == 0 {
			return true
		}
		if time.Now().After(deadline) || ctx.Err() != nil || !instance.Alive() {
			return false
		}
		time.Sleep(500 * time.Millisecond)
	}
}

// censorAfter forgets what happened to a run after the measurement was cut
// off. The executions are read while the server is still working, so a run
// can start or finish between the cut-off and the read; counting that would
// make an undrained queue look better than it was when it was measured.
func censorAfter(row ExecutionRow, cutoff time.Time) ExecutionRow {
	censored := false
	if row.Finished != nil && row.Finished.After(cutoff) {
		row.Finished = nil
		censored = true
	}
	if row.FirstStart != nil && row.FirstStart.After(cutoff) {
		row.FirstStart = nil
		censored = true
	}
	if censored {
		// Report the status the run had at the cut-off, not when it was read.
		row.Status = "running"
		if row.FirstStart == nil {
			row.Status = "queued"
		}
	}
	return row
}

func analyse(result *Result, scenario Scenario, tenants []ProvisionedTenant, sends []SendResult, rows []ExecutionRow, samples []Sample, start, loadEnd, cutoff time.Time) {
	total := loadEnd.Sub(start)
	windowStart := start.Add(scenario.Warmup)
	window := loadEnd.Sub(windowStart)
	result.LoadSeconds = roundTo(total.Seconds(), 1)
	result.WindowSeconds = roundTo(window.Seconds(), 1)
	groupOf := map[string]string{}
	for _, tenant := range tenants {
		groupOf[tenant.ID] = tenant.Group
	}

	// The generator's side.
	result.Offered = len(sends)
	var acceptLatency, lags []float64
	offeredInWindow, acceptedInWindow := 0, 0
	result.DeliveriesByGroup = map[string][2]int{}
	for _, send := range sends {
		group := tenants[send.Tenant].Group
		counts := result.DeliveriesByGroup[group]
		counts[0]++
		if send.Status/100 == 2 {
			counts[1]++
		}
		result.DeliveriesByGroup[group] = counts
		inWindow := send.At >= scenario.Warmup
		if inWindow {
			offeredInWindow++
		}
		lags = append(lags, float64(send.Lag.Microseconds())/1000)
		if send.Status/100 == 2 {
			result.Accepted++
			acceptLatency = append(acceptLatency, float64(send.Latency.Microseconds())/1000)
			if inWindow {
				acceptedInWindow++
			}
		}
	}
	result.OfferedRate = ratePerSecond(offeredInWindow, window)
	result.AcceptedRate = ratePerSecond(acceptedInWindow, window)
	result.Rejections, result.RejectionSample = describeProblems(sends)
	result.HTTPAccept = Summarise(acceptLatency)
	result.GeneratorLag = Summarise(lags)

	// The database's side.
	result.ExecutionRows = len(rows)
	result.StatusCounts = map[string]int{}
	result.LatencyByGroup = map[string]LatencySummary{}
	result.StartsByTenant = map[string]int{}
	var windowSet LatencySet
	byGroup := map[string]*LatencySet{}
	byTenantWait := map[string][]float64{}
	startsByGroup := map[string]int{}
	completedInWindow := 0
	seconds := int(cutoff.Sub(start).Seconds()) + 1
	result.CompletedPerS = make([]int, seconds)
	for i := range rows {
		rows[i] = censorAfter(rows[i], cutoff)
	}
	for _, row := range rows {
		result.StatusCounts[row.Status]++
		if row.Finished == nil {
			result.UnfinishedAtEnd++
		} else {
			if !row.Finished.Before(windowStart) && row.Finished.Before(loadEnd) {
				completedInWindow++
			}
			if second := int(row.Finished.Sub(start).Seconds()); second >= 0 && second < seconds {
				result.CompletedPerS[second]++
			}
		}
		if row.FirstStart != nil && !row.FirstStart.Before(windowStart) && row.FirstStart.Before(loadEnd) {
			result.StartsByTenant[row.Tenant]++
			startsByGroup[groupOf[row.Tenant]]++
		}
		if row.Enqueued.Before(windowStart) || !row.Enqueued.Before(loadEnd) {
			continue
		}
		windowSet.add(row)
		group := groupOf[row.Tenant]
		if byGroup[group] == nil {
			byGroup[group] = &LatencySet{}
		}
		byGroup[group].add(row)
		var tenantOnly LatencySet
		tenantOnly.add(row)
		byTenantWait[row.Tenant] = append(byTenantWait[row.Tenant], tenantOnly.QueueWait...)
	}
	result.Throughput = ratePerSecond(completedInWindow, window)
	result.Latency = windowSet.summary()
	for group, set := range byGroup {
		result.LatencyByGroup[group] = set.summary()
	}
	result.StartShare = ShareOf(startsByGroup)

	// Spread of per-tenant p95 queue wait across the tenants of the largest
	// group: is any one tenant treated worse than its peers?
	if len(scenario.Groups) > 0 {
		largest := scenario.Groups[0]
		for _, group := range scenario.Groups {
			if group.Count > largest.Count {
				largest = group
			}
		}
		var p95s []float64
		for tenant, waits := range byTenantWait {
			if groupOf[tenant] != largest.Label {
				continue
			}
			if p := Summarise(waits).P95; p != nil {
				p95s = append(p95s, *p)
			}
		}
		if len(p95s) > 1 {
			sort.Float64s(p95s)
			median, _ := NearestRank(p95s, 0.5)
			result.QuietTenantP95 = map[string]float64{
				"group": float64(largest.Count), "minMs": p95s[0], "medianMs": median, "maxMs": p95s[len(p95s)-1],
			}
		}
	}

	// Machine and queue.
	result.Samples = samples
	var server, pg, gen, host float64
	n := 0
	for _, sample := range samples {
		result.MaxQueued = max(result.MaxQueued, sample.Queued)
		result.MaxPGConns = max(result.MaxPGConns, sample.PGConns)
		if sample.T >= scenario.Warmup.Seconds() && sample.T <= total.Seconds() {
			server += sample.ServerCores
			pg += sample.PGCores
			gen += sample.GenCores
			host += sample.HostBusy
			n++
		}
	}
	if n > 0 {
		result.MeanServerCPU = roundTo(server/float64(n), 2)
		result.MeanPGCPU = roundTo(pg/float64(n), 2)
		result.MeanGenCPU = roundTo(gen/float64(n), 2)
		result.MeanHostBusy = roundTo(host/float64(n), 2)
		result.MeanOtherCPU = roundTo((host-server-pg-gen)/float64(n), 2)
	}

	// Stages, when the load has more than one.
	bounds := StageBounds(scenario.Groups)
	if len(bounds) > 1 {
		for index, bound := range bounds {
			stage := StageResult{Index: index}
			stageWindow := bound[1] - bound[0]
			offered, accepted := 0, 0
			for _, send := range sends {
				if send.Stage != index {
					continue
				}
				offered++
				if send.Status/100 == 2 {
					accepted++
				} else {
					stage.Rejected++
				}
			}
			stage.OfferedRate = ratePerSecond(offered, stageWindow)
			stage.AcceptedRate = ratePerSecond(accepted, stageWindow)
			lower, upper := start.Add(bound[0]), start.Add(bound[1])
			var set LatencySet
			completed := 0
			for _, row := range rows {
				if row.Finished != nil && !row.Finished.Before(lower) && row.Finished.Before(upper) {
					completed++
				}
				if !row.Enqueued.Before(lower) && row.Enqueued.Before(upper) {
					set.add(row)
				}
			}
			stage.Completed = ratePerSecond(completed, stageWindow)
			stage.QueueWait = Summarise(set.QueueWait)
			stage.EndToEnd = Summarise(set.EndToEnd)
			var busy, conns, pick float64
			m := 0
			for _, sample := range samples {
				if sample.T >= bound[0].Seconds() && sample.T < bound[1].Seconds() {
					busy += sample.HostBusy
					conns += float64(sample.PGConns)
					pick += sample.FairPickMs
					m++
					stage.QueuedAtEnd = sample.Queued
				}
			}
			if m > 0 {
				stage.MeanHostBusy = roundTo(busy/float64(m), 2)
				stage.MeanPGConns = roundTo(conns/float64(m), 1)
				stage.MeanFairPick = roundTo(pick/float64(m), 2)
			}
			stage.KeptUp = stage.AcceptedRate > 0 && stage.Completed >= 0.95*stage.AcceptedRate &&
				float64(stage.QueuedAtEnd) <= stage.AcceptedRate
			if stage.KeptUp {
				result.SustainedRate = max(result.SustainedRate, stage.Completed)
			}
			result.PeakRate = max(result.PeakRate, stage.Completed)
			result.Stages = append(result.Stages, stage)
		}
	}
}

func printSummary(result Result) {
	value := func(p *float64) string {
		if p == nil {
			return "n/a"
		}
		return strconv.FormatFloat(*p, 'f', 1, 64)
	}
	fmt.Printf("   cores: server %.2f postgres %.2f generator %.2f other %.2f (host busy %.2f of %d)\n",
		result.MeanServerCPU, result.MeanPGCPU, result.MeanGenCPU, result.MeanOtherCPU, result.MeanHostBusy, runtime.NumCPU())
	fmt.Printf("   offered %.1f/s accepted %.1f/s completed %.1f/s | wait p50 %s p95 %s p99 %s ms | e2e p99 %s ms | maxQueued %d | rejected %v | drained %v\n",
		result.OfferedRate, result.AcceptedRate, result.Throughput,
		value(result.Latency.QueueWait.P50), value(result.Latency.QueueWait.P95), value(result.Latency.QueueWait.P99),
		value(result.Latency.EndToEnd.P99), result.MaxQueued, result.Rejections, result.Drained)
	for group, latency := range result.LatencyByGroup {
		fmt.Printf("   group %-8s wait p50 %s p95 %s p99 %s ms (n=%d, share of starts %.3f)\n", group,
			value(latency.QueueWait.P50), value(latency.QueueWait.P95), value(latency.QueueWait.P99),
			latency.QueueWait.Count, result.StartShare[group])
	}
	if len(result.Stages) > 0 {
		fmt.Printf("   sustained %.1f/s, peak %.1f/s\n", result.SustainedRate, result.PeakRate)
	}
	for _, stage := range result.Stages {
		fmt.Printf("   stage %d offered %.0f/s accepted %.0f/s completed %.0f/s queuedAtEnd %d wait p50 %s p99 %s ms busy %.2f cores pick %.1fms\n",
			stage.Index, stage.OfferedRate, stage.AcceptedRate, stage.Completed, stage.QueuedAtEnd,
			value(stage.QueueWait.P50), value(stage.QueueWait.P99), stage.MeanHostBusy, stage.MeanFairPick)
	}
	for _, problem := range result.ServerLog {
		fmt.Printf("   server %s x%d: %s\n", problem.Level, problem.Count, problem.Message)
	}
}

func writeSummaryCSV(path string, results []Result) error {
	file, err := os.Create(path)
	if err != nil {
		return err
	}
	defer file.Close()
	writer := csv.NewWriter(file)
	value := func(p *float64) string {
		if p == nil {
			return ""
		}
		return strconv.FormatFloat(*p, 'f', 2, 64)
	}
	_ = writer.Write([]string{"scenario", "workflow", "tenants", "max_concurrent", "offered_per_s", "accepted_per_s", "completed_per_s",
		"wait_p50_ms", "wait_p95_ms", "wait_p99_ms", "e2e_p50_ms", "e2e_p95_ms", "e2e_p99_ms", "max_queued", "rejected", "drained",
		"server_cores", "postgres_cores", "generator_cores", "other_cores", "host_busy_cores", "max_pg_conns",
		"sustained_completed_per_s", "peak_completed_per_s"})
	for _, result := range results {
		rejected := 0
		for _, count := range result.Rejections {
			rejected += count
		}
		_ = writer.Write([]string{
			result.Scenario.Name, result.Scenario.Workflow, strconv.Itoa(result.Tenants), strconv.Itoa(result.Scenario.MaxConcurrent),
			fmt.Sprint(result.OfferedRate), fmt.Sprint(result.AcceptedRate), fmt.Sprint(result.Throughput),
			value(result.Latency.QueueWait.P50), value(result.Latency.QueueWait.P95), value(result.Latency.QueueWait.P99),
			value(result.Latency.EndToEnd.P50), value(result.Latency.EndToEnd.P95), value(result.Latency.EndToEnd.P99),
			strconv.FormatInt(result.MaxQueued, 10), strconv.Itoa(rejected), strconv.FormatBool(result.Drained),
			fmt.Sprint(result.MeanServerCPU), fmt.Sprint(result.MeanPGCPU), fmt.Sprint(result.MeanGenCPU), fmt.Sprint(result.MeanOtherCPU),
			fmt.Sprint(result.MeanHostBusy), strconv.FormatInt(result.MaxPGConns, 10),
			fmt.Sprint(result.SustainedRate), fmt.Sprint(result.PeakRate),
		})
	}
	writer.Flush()
	return writer.Error()
}

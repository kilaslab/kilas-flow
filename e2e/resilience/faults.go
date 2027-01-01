package main

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"maps"
	"math/rand/v2"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
)

// faultOptions is one row of the failure matrix.
type faultOptions struct {
	Binary  string
	PGBin   string
	WorkDir string
}

// scenario is one way for an installation to break.
type scenario struct {
	name string
	// what the reader of a result needs to know
	breaks   string
	postgres bool
	workers  int  // 0 is one process that does everything
	root     bool // needs root
	clock    bool // needs the binary with a movable clock
	bug      bool // needs the binary with a node that panics
	starves  bool // takes the database or the disk away, so that a write may fail
	kills    bool // ends the process that serves the API without a warning
	settings map[string]object
	prepare  func(ctx context.Context, bench *bench) error
	// waiting gives the scenario a workflow for startWaitingRuns.
	waiting bool
	// long gives the scenario a workflow for startLongRuns, and the server the
	// patience for its first step.
	long bool
	// little gives the server little memory for runs with much data, and sends
	// none but the scenario's own.
	little bool
	// big sends more of the runs that pause with much data.
	big bool
	// act breaks things while the load runs, and leaves them mended.
	act func(ctx context.Context, bench *bench) error
}

// bench is one scenario's installation and the tools to break it.
type bench struct {
	*Deployment
	scenario scenario
	binary   string
	stub     *Stub
	tenant   *Tenant
	server   *cluster
	lines    []*proxy
	disk     *smallDisk
	clocks   []*clock
	report   *Report
	// shop is the address of the customer's own database that "sale" writes to,
	// behind the same line where every process reaches its own over one. Only
	// the scenarios with PostgreSQL have it.
	shop string
	// rows are the data tables the endpoints of these names write to.
	rows map[string]string
	// bugs are the keys of the runs that were started to panic, one each of
	// the three workflows that do.
	bugs []string
	// runsOfLong tells how the one run of a workflow with a long expression
	// ends.
	runsOfLong map[string]string
	// waiting are the keys of the runs that startWaitingRuns started.
	waiting []string
	// told is what callers learned about the runs of the workflows that may be
	// refused for want of memory, by workflow.
	told map[string]told
}

// lease is how long the server's leases last, and so how long a run whose
// worker died waits.
const lease = time.Minute

// muchText is how often a text of the runs with much data is repeated.
const muchText = 700

// muchEvery is how often a run with much data starts.
func (scenario scenario) muchEvery() time.Duration {
	if scenario.big {
		return 800 * time.Millisecond
	}
	return 4 * time.Second
}

// scenarios is the matrix.
func scenarios() []scenario {
	return []scenario{
		{
			name: "kill-server", breaks: "SIGKILL of the only process, six times", kills: true,
			act: func(ctx context.Context, bench *bench) error {
				for range 6 {
					pause(ctx, 4*time.Second)
					if len(bench.Processes()) == 0 {
						return errors.New("the server had ended by itself")
					}
					bench.Kill()
					if err := bench.Start(ctx, bench.binary); err != nil {
						return err
					}
				}
				return nil
			},
		},
		{
			name: "kill-big-pauses", breaks: "SIGKILL of the only process, eight times and until one has met a run with much data at work, while such runs pause and go on", kills: true, big: true,
			act: killBigRuns(8),
		},
		{
			name: "restart-server", breaks: "the only process is stopped and started again, six times",
			act: func(ctx context.Context, bench *bench) error {
				for range 6 {
					pause(ctx, 4*time.Second)
					if len(bench.Processes()) == 0 {
						return errors.New("the server had ended by itself")
					}
					if err := bench.Stop(); err != nil {
						return err
					}
					if err := bench.Start(ctx, bench.binary); err != nil {
						return err
					}
				}
				return nil
			},
		},
		{
			name: "kill-processes", breaks: "SIGKILL of one process of four every three seconds: workers and the API", postgres: true, workers: 3, kills: true,
			act: func(ctx context.Context, bench *bench) error {
				for turn := range 10 {
					pause(ctx, 3*time.Second)
					processes := bench.Processes()
					victim := processes[rand.IntN(len(processes))]
					if turn%4 == 3 {
						victim = processes[slices.IndexFunc(processes, func(process *Process) bool { return process.Role == "api" })]
					}
					victim.Kill()
					if err := bench.replace(ctx, victim); err != nil {
						return err
					}
				}
				return nil
			},
		},
		{
			name: "kill-big-pauses-on-workers", breaks: "SIGKILL of one worker of two, ten times and until one has met a run with much data at work, while such runs pause and go on", postgres: true, workers: 2, kills: true, big: true,
			act: killBigRuns(10),
		},
		{
			name: "kill-waiting-runs", breaks: "SIGKILL of the only process, twice, each time while 75 runs or more wait for a slow service at once", kills: true, waiting: true,
			act: func(ctx context.Context, bench *bench) error {
				for range 2 {
					if err := bench.startWaitingRuns(ctx, 0); err != nil {
						return err
					}
					bench.Kill()
					if err := bench.Start(ctx, bench.binary); err != nil {
						return err
					}
				}
				return nil
			},
		},
		{
			name: "kill-waiting-runs-on-workers", breaks: "SIGKILL of one worker of two, twice, each time while 75 runs or more wait for a slow service at once", postgres: true, workers: 2, kills: true, waiting: true,
			act: func(ctx context.Context, bench *bench) error {
				for range 2 {
					if err := bench.startWaitingRuns(ctx, places); err != nil {
						return err
					}
					processes := slices.DeleteFunc(bench.Processes(), func(process *Process) bool { return process.Role == "api" })
					victim := processes[rand.IntN(len(processes))]
					victim.Kill()
					if err := bench.replace(ctx, victim); err != nil {
						return err
					}
				}
				return nil
			},
		},
		{
			name: "crash-database", breaks: "PostgreSQL crashes four times and is away for three seconds each", postgres: true, workers: 2, starves: true,
			act: crashDatabase,
		},
		{
			// Only a process that serves the API and runs workers has the fast
			// path; beside separate workers a fast endpoint is queued.
			name: "crash-database-one-process", breaks: "PostgreSQL crashes four times under a server of one process", postgres: true, starves: true,
			act: crashDatabase,
		},
		{
			name: "freeze-database", breaks: "the network to PostgreSQL freezes for ten seconds, twice", postgres: true, workers: 2, starves: true,
			prepare: behindProxy,
			act: func(ctx context.Context, bench *bench) error {
				for range 2 {
					pause(ctx, 6*time.Second)
					bench.lines[0].freeze()
					pause(ctx, 10*time.Second)
					bench.lines[0].thaw()
				}
				return nil
			},
		},
		{
			name: "cut-off-worker", breaks: "one worker of two loses the database for longer than its leases last, and comes back", postgres: true, workers: 2, starves: true,
			prepare: func(ctx context.Context, bench *bench) error {
				line, err := newProxy(bench.server.address())
				if err != nil {
					return err
				}
				bench.lines = append(bench.lines, line)
				bench.WorkerDSN = func(ordinal int) string {
					if ordinal == 0 {
						return bench.server.dsn(line.address())
					}
					return bench.DSN
				}
				return nil
			},
			act: func(ctx context.Context, bench *bench) error {
				// Cut off between two runs, a worker has nothing to lose, so try
				// again until it holds one.
				for range 20 {
					pause(ctx, 3*time.Second)
					bench.lines[0].freeze()
					held, err := bench.stuck(ctx)
					if err != nil {
						return err
					}
					if held > 0 {
						pause(ctx, lease+15*time.Second)
						bench.lines[0].thaw()
						return nil
					}
					bench.lines[0].thaw()
				}
				return errors.New("the worker never held a run when it was cut off")
			},
		},
		{
			// No process died, so nobody's run is to be taken from it, by a worker
			// that has just come up least of all.
			name: "lose-database", breaks: "PostgreSQL is away for longer than a lease lasts, while two workers are full of long runs, and a third starts when it is back", postgres: true, workers: 2, starves: true,
			long: true,
			act: func(ctx context.Context, bench *bench) error {
				if err := bench.startLongRuns(ctx); err != nil {
					return err
				}
				if err := bench.server.crash(ctx); err != nil {
					return err
				}
				pause(ctx, lease+15*time.Second)
				if err := bench.server.start(ctx); err != nil {
					return err
				}
				bench.Workers++
				_, err := bench.StartWorker(ctx, bench.binary)
				return err
			},
		},
		{
			name: "read-only-database", breaks: "PostgreSQL answers but refuses every write for longer than a lease lasts, while two workers of three are full of long runs", postgres: true, workers: 2, starves: true,
			long: true,
			act: func(ctx context.Context, bench *bench) error {
				if err := bench.startLongRuns(ctx); err != nil {
					return err
				}
				bench.Workers++
				if _, err := bench.StartWorker(ctx, bench.binary); err != nil {
					return err
				}
				if err := bench.server.readOnly(ctx, true); err != nil {
					return err
				}
				pause(ctx, lease+15*time.Second)
				return bench.server.readOnly(ctx, false)
			},
		},
		{
			name: "slow-database", breaks: "40 ms are added to every packet to and from PostgreSQL", postgres: true, workers: 2, starves: true,
			prepare: behindProxy,
			act: func(ctx context.Context, bench *bench) error {
				pause(ctx, 4*time.Second)
				bench.lines[0].slow(40 * time.Millisecond)
				pause(ctx, 25*time.Second)
				bench.lines[0].slow(0)
				return nil
			},
		},
		{
			name: "full-disk", breaks: "the disk under SQLite and the files is full for ten seconds, twice", root: true, starves: true,
			// On 64 MB the server would delete the runs whose records are checked.
			settings: map[string]object{"execution": {"make_room": "false"}},
			prepare: func(ctx context.Context, bench *bench) error {
				disk, err := newSmallDisk(ctx, bench.DataDir(), 64)
				bench.disk = disk
				return err
			},
			act: func(ctx context.Context, bench *bench) error {
				for range 2 {
					pause(ctx, 5*time.Second)
					if err := bench.disk.fill(); err != nil {
						return err
					}
					pause(ctx, 10*time.Second)
					if err := bench.disk.free(); err != nil {
						return err
					}
				}
				return nil
			},
		},
		{
			name: "clock-forward", breaks: "the clock jumps an hour ahead, as after a suspended machine wakes", clock: true,
			act: func(ctx context.Context, bench *bench) error {
				pause(ctx, 6*time.Second)
				err := bench.clocks[0].set(time.Hour)
				pause(ctx, 15*time.Second)
				return err
			},
		},
		{
			name: "clock-back", breaks: "the clock jumps ten minutes back, and is put right 15 seconds later", clock: true,
			act: func(ctx context.Context, bench *bench) error {
				pause(ctx, 6*time.Second)
				if err := bench.clocks[0].set(-10 * time.Minute); err != nil {
					return err
				}
				pause(ctx, 15*time.Second)
				return bench.clocks[0].set(0)
			},
		},
		{
			name: "panic-in-one-process", breaks: "a node panics, in five runs a second", bug: true, act: panicForAWhile,
		},
		{
			name: "panic-on-workers", breaks: "a node panics, in five runs a second", postgres: true, workers: 2, bug: true, act: panicForAWhile,
		},
		{
			name: "long-expressions", breaks: "expressions of 800 kB, nested 200,000 levels deep, or that ask for more memory or calls than there is, are checked, stored and run", act: writeLongExpressions,
		},
		{
			name: "memory-silent-callers", breaks: "24 callers ask for 8 MB each and take none of it, on a server with little memory for that", little: true, prepare: littleRunMemory, act: askAndTakeNothing,
		},
		{
			name: "memory-scripts", breaks: "ten runs hand 15 MB each to a script at once, three times, on a server with little memory for that", little: true, prepare: littleRunMemory, act: handMuchToScripts,
		},
		{
			name: "memory-bodies", breaks: "as many callers as the server answers in half a minute send 900 kB each at once, to a workflow that makes 3 MB of each, on a server with little memory for that", little: true, prepare: littleRunMemory, act: sendMuch,
		},
		{
			name: "memory-many-runs", breaks: "30 runs of 12,000 items each start at once, on a server with the memory settings of a 512 MB container", postgres: true, little: true, prepare: smallContainer, act: startManyRuns,
		},
	}
}

// mostKills is after how many kills killBigRuns gives up. A kill meets a run with much
// data in about one of four.
const mostKills = 40

// killBigRuns kills the only process, or one worker, so many times, and goes on until a
// kill has met a run with much data at work. Such a run pauses most of the time.
func killBigRuns(times int) func(ctx context.Context, bench *bench) error {
	return func(ctx context.Context, bench *bench) error {
		met := 0
		for kills := 0; kills < times || met == 0; kills++ {
			if kills == mostKills {
				return fmt.Errorf("none of %d kills met a run with much data", kills)
			}
			pause(ctx, 3*time.Second+rand.N(time.Second))
			victims := bench.Processes()
			if bench.Split {
				victims = slices.DeleteFunc(victims, func(process *Process) bool { return process.Role == "api" })
			}
			if len(victims) == 0 {
				return errors.New("the server had ended by itself")
			}
			victim := victims[rand.IntN(len(victims))]
			victim.Kill()
			if err := bench.replace(ctx, victim); err != nil {
				return err
			}
			// After that, so that the new process finds SQLite as the dead one left it. The
			// runs stay with the dead process until its leases are over.
			cut, err := bench.cutOff(ctx, victim)
			if err != nil {
				return err
			}
			met += cut
		}
		bench.report.Facts["bigRunsMet"] = met
		return nil
	}
}

// cutOff is how many runs with much data a dead process was at work on.
func (bench *bench) cutOff(ctx context.Context, victim *Process) (int, error) {
	db, err := bench.openDatabase()
	if err != nil {
		return 0, err
	}
	defer db.Close()
	// The name of a worker has the process in it, eight random hex digits, and a number.
	runs, err := column(ctx, db, fmt.Sprintf("SELECT id FROM executions WHERE status = 'running' AND workflow_id = '%s' AND lease_owner LIKE '%%-%d-________-%%'", bench.tenant.Workflows["much"], victim.PID()))
	return len(runs), err
}

// long are expressions past what the server reads, by what makes them long, and
// one that is within it.
var long = map[string]string{
	"a sum":       strings.Repeat("1+", 400_000) + "1",
	"a path":      "$json" + strings.Repeat(".a", 400_000),
	"brackets":    strings.Repeat("[", 200_000) + strings.Repeat("]", 200_000),
	"parentheses": strings.Repeat("(", 1_100) + "1" + strings.Repeat(")", 1_100),
	// Short ones that ask for more than there is: a function that calls itself,
	// and a text that doubles forty times.
	"itself":   "[f => [f][0](f)].map(f => [f][0](f)).length",
	"doubling": "['x'," + strings.Repeat("1,", 40) + "1].reduce((a, b) => a + a).length",
	"within":   strings.Repeat("(", 900) + "1" + strings.Repeat(")", 900),
}

// writeLongExpressions has the server check, store and run each of them. It may
// refuse one at any of the three, and has to say so and go on.
func writeLongExpressions(ctx context.Context, bench *bench) error {
	alive := len(bench.Processes())
	client := bench.tenant.Client
	for round := range 5 {
		for _, name := range sortedKeys(long) {
			pause(ctx, 300*time.Millisecond)
			document := chain(fmt.Sprintf("Long expression, %s %d", name, round), node("manual", "kilasflow.manual", object{}), set("answer", object{"value": expr(long[name])}))
			checked, err := client.send(ctx, http.MethodPost, "/api/v1/workflows/validate", document)
			if err != nil {
				return fmt.Errorf("%s, to be checked: %w", name, err)
			}
			created, err := client.send(ctx, http.MethodPost, "/api/v1/workflows", document)
			if err != nil {
				return fmt.Errorf("%s, to be stored: %w", name, err)
			}
			if checked.Status >= 500 || created.Status >= 500 {
				return fmt.Errorf("%s was answered %d when checked and %d when stored", name, checked.Status, created.Status)
			}
			want := "failed"
			if name == "within" {
				want = "succeeded"
			}
			if created.Status/100 != 2 {
				if want == "succeeded" {
					return fmt.Errorf("%s was refused: %d %.300s", name, created.Status, created.text())
				}
				continue
			}
			started, err := client.send(ctx, http.MethodPost, "/api/v1/workflows/"+text(created.JSON(), "id")+"/run", object{"input": object{}})
			if err != nil {
				return fmt.Errorf("%s, to be run: %w", name, err)
			}
			if started.Status/100 != 2 {
				if want == "succeeded" || started.Status >= 500 {
					return fmt.Errorf("the run of %s was answered %d %.300s", name, started.Status, started.text())
				}
				continue
			}
			bench.runsOfLong[text(created.JSON(), "id")] = want
		}
		if now := len(bench.Processes()); now != alive {
			return fmt.Errorf("%d processes of %d are running after round %d", now, alive, round)
		}
	}
	return nil
}

// panicForAWhile starts runs of the workflows whose node panics, each once, and
// wants the server to go on.
func panicForAWhile(ctx context.Context, bench *bench) error {
	alive := len(bench.Processes())
	client := bench.tenant.Client
	for sequence := range 30 {
		pause(ctx, 500*time.Millisecond)
		key := fmt.Sprintf("bug-%04d", sequence)
		if _, err := deliver(ctx, bench.tenant, "bugHook", object{"key": key}, "X-Delivery-Id", key); err != nil {
			return err
		}
		reply, err := client.send(ctx, http.MethodPost, "/api/v1/workflows/"+bench.tenant.Workflows["bugManual"]+"/run", object{"input": object{"key": key}})
		if err != nil || reply.Status/100 != 2 {
			return errors.Join(fmt.Errorf("the manual run was answered %d %s", reply.Status, reply.text()), err)
		}
		reply, err = deliver(ctx, bench.tenant, "bugEndpoint", object{"key": key})
		if reply.Status != http.StatusInternalServerError {
			return errors.Join(fmt.Errorf("the endpoint whose node panicked answered %d %s", reply.Status, reply.text()), err)
		}
		bench.bugs = append(bench.bugs, key)
		if now := len(bench.Processes()); now != alive {
			return fmt.Errorf("%d processes of %d are running after a node panicked in %s", now, alive, key)
		}
	}
	return nil
}

// leaseProcess is the process of a lease in PostgreSQL: its owner without the worker.
const leaseProcess = "regexp_replace(lease_owner, '-((in)?[0-9]+|small|room)/.*$', '')"

// waitingRuns is how many runs startWaitingRuns starts, and slowService how long the
// service takes that they all call first. A server that began them ten at a time would
// need two and a half minutes for that.
const (
	waitingRuns = 150
	slowService = 10 * time.Second
)

// startWaitingRuns starts runs that wait for a slow service, and returns once half of
// them do so at the same time, which is far more than there are places for runs that
// work. Where least is not 0, two workers have to hold more than so many of them each.
func (bench *bench) startWaitingRuns(ctx context.Context, least int) error {
	round := fmt.Sprintf("slow-%d-", len(bench.waiting)/waitingRuns)
	var starts sync.WaitGroup
	var mu sync.Mutex
	var refused error
	for number := range waitingRuns {
		key := fmt.Sprintf("%s%03d", round, number)
		bench.waiting = append(bench.waiting, key)
		starts.Go(func() {
			err := eventually(ctx, slowService, func() error {
				_, err := deliver(ctx, bench.tenant, "slow", object{"key": key}, "X-Delivery-Id", key)
				return err
			})
			mu.Lock()
			defer mu.Unlock()
			refused = errors.Join(refused, err)
		})
	}
	err := eventually(ctx, 2*slowService, func() error {
		var ids []string
		for call := range bench.stub.Waiting("slow-first") {
			if id, key, _ := strings.Cut(call, "~"); strings.HasPrefix(key, round) {
				ids = append(ids, "'"+id+"'")
			}
		}
		if len(ids) < waitingRuns/2 {
			return fmt.Errorf("%d of %d runs wait for the service at once", len(ids), waitingRuns)
		}
		if least == 0 {
			return nil
		}
		db, err := bench.openDatabase()
		if err != nil {
			return err
		}
		defer db.Close()
		owners, err := column(ctx, db, fmt.Sprintf("SELECT "+leaseProcess+" FROM executions WHERE status = 'running' AND id IN (%s) GROUP BY 1 HAVING COUNT(*) > %d", strings.Join(ids, ", "), least))
		if err == nil && len(owners) < 2 {
			err = fmt.Errorf("only %v holds more than %d of the runs that wait", owners, least)
		}
		return err
	})
	starts.Wait()
	return errors.Join(refused, err)
}

// places is how many runs work at a time in one process, unless it is told otherwise.
// Those that only wait for a service come on top.
const places = 10

// longRuns is how many runs startLongRuns starts, and longStep how long the
// step takes that each of them is in when the database goes.
const (
	longRuns = 2 * places
	longStep = lease + 45*time.Second
)

// startLongRuns starts runs whose first step outlasts the outage, and returns
// once both workers are full of them.
func (bench *bench) startLongRuns(ctx context.Context) error {
	for number := range longRuns {
		if _, err := deliver(ctx, bench.tenant, "long", object{"key": fmt.Sprintf("long-%d", number)}); err != nil {
			return err
		}
	}
	return eventually(ctx, 20*time.Second, func() error {
		if begun := len(bench.stub.Calls("long-first")); begun < longRuns {
			return fmt.Errorf("%d of %d long runs have begun", begun, longRuns)
		}
		db, err := bench.openDatabase()
		if err != nil {
			return err
		}
		defer db.Close()
		owners, err := column(ctx, db, "SELECT DISTINCT "+leaseProcess+" FROM executions WHERE status = 'running' AND workflow_id = '"+bench.tenant.Workflows["long"]+"'")
		if err == nil && len(owners) < 2 {
			err = fmt.Errorf("only %v holds long runs", owners)
		}
		return err
	})
}

// checkLongRuns finds out whether a run was taken from a worker that was alive.
func (ledger *ledger) checkLongRuns() error {
	var wrong []string
	for _, step := range []string{"long-first", "long-last"} {
		runs := ledger.runs(step)
		for number := range longRuns {
			key := fmt.Sprintf("long-%d", number)
			calls := 0
			for _, count := range runs[key] {
				calls += count
			}
			if calls != 1 {
				wrong = append(wrong, fmt.Sprintf("%s of %s ran %d times", step, key, calls))
			}
		}
	}
	if len(wrong) > 0 {
		return errors.New(strings.Join(wrong, ", "))
	}
	return nil
}

func crashDatabase(ctx context.Context, bench *bench) error {
	for range 4 {
		pause(ctx, 5*time.Second)
		if err := bench.server.crash(ctx); err != nil {
			return err
		}
		pause(ctx, 3*time.Second)
		if err := bench.server.start(ctx); err != nil {
			return err
		}
	}
	return nil
}

func behindProxy(_ context.Context, bench *bench) error {
	line, err := newProxy(bench.server.address())
	if err != nil {
		return err
	}
	bench.lines = append(bench.lines, line)
	bench.DSN = bench.server.dsn(line.address())
	return nil
}

// stuck counts the runs that are executing now and still are after three
// seconds, which is longer than any run here takes.
func (bench *bench) stuck(ctx context.Context) (int, error) {
	db, err := bench.openDatabase()
	if err != nil {
		return 0, err
	}
	defer db.Close()
	const running = "SELECT id FROM executions WHERE status = 'running'"
	before, err := column(ctx, db, running)
	if err != nil {
		return 0, err
	}
	pause(ctx, 3*time.Second)
	after, err := column(ctx, db, running)
	count := 0
	for _, id := range after {
		if slices.Contains(before, id) {
			count++
		}
	}
	return count, err
}

func pause(ctx context.Context, length time.Duration) {
	select {
	case <-ctx.Done():
	case <-time.After(length):
	}
}

// replace starts the successor of a process that was killed.
func (bench *bench) replace(ctx context.Context, victim *Process) error {
	if victim.Role == "worker" {
		_, err := bench.StartWorker(ctx, bench.binary)
		return err
	}
	process, err := bench.spawn(bench.binary, victim.Role)
	if err != nil {
		return err
	}
	return bench.awaitReady(ctx, process)
}

// runFault runs one scenario: steady load, the breakage in the middle of it,
// a drain, and the ledger.
func runFault(ctx context.Context, options faultOptions, scenario scenario) (*Report, error) {
	report := newReport("fault-" + scenario.name)
	report.Facts["breaks"] = scenario.breaks
	stub, err := StartStub()
	if err != nil {
		return nil, err
	}
	defer stub.Close()
	bench := &bench{scenario: scenario, binary: options.Binary, stub: stub, report: report, runsOfLong: map[string]string{}, told: map[string]told{}}
	driver, dsn := "sqlite", ""
	if scenario.postgres {
		if bench.server, err = newCluster(ctx, options.PGBin, options.WorkDir); err != nil {
			return nil, err
		}
		defer bench.server.close()
		if err := bench.server.createDatabase(ctx); err != nil {
			return nil, err
		}
		driver, dsn = "postgres", bench.server.dsn(bench.server.address())
		if err := bench.server.openShop(ctx); err != nil {
			return nil, err
		}
	}
	if bench.Deployment, err = NewDeployment("fault-"+scenario.name, options.WorkDir, driver, dsn); err != nil {
		return nil, err
	}
	defer func() {
		bench.Kill()
		for _, line := range bench.lines {
			line.close()
		}
		if bench.disk != nil {
			bench.disk.close()
		}
	}()
	bench.Split, bench.Workers = scenario.workers > 0, scenario.workers
	reach(bench.Deployment, stub)
	bench.Settings["execution"] = object{"default_timeout": "15s", "wait_sweep_interval": "1s"}
	maps.Copy(bench.Settings, scenario.settings)
	if scenario.clock {
		if bench.binary, err = buildWithClock(ctx, bench.Dir); err != nil {
			return nil, err
		}
		moved, err := newClock(bench.Dir)
		if err != nil {
			return nil, err
		}
		bench.clocks = append(bench.clocks, moved)
		bench.Environment = []string{clockVariable + "=" + moved.path}
	}
	if scenario.bug {
		if bench.binary, err = buildWithBug(ctx, bench.Dir); err != nil {
			return nil, err
		}
	}
	if scenario.long {
		// With this set, a run that waits keeps its place, so that the workers are full.
		bench.Settings["execution"]["max_concurrent"] = places
		bench.Settings["outbound"]["timeout"] = "5m"
	}
	if scenario.prepare != nil {
		if err := scenario.prepare(ctx, bench); err != nil {
			return nil, err
		}
	}
	if scenario.postgres {
		if bench.shop = bench.server.address(); len(bench.lines) > 0 && bench.WorkerDSN == nil {
			bench.shop = bench.lines[0].address()
		}
		outbound := bench.Settings["outbound"]
		outbound["allowed_private_endpoints"] = append(outbound["allowed_private_endpoints"].([]string), bench.shop)
	}
	if err := bench.Start(ctx, bench.binary); err != nil {
		return nil, err
	}
	if bench.tenant, err = provisionFaultTenant(ctx, bench); err != nil {
		return nil, err
	}

	ledger := newLedger(bench)
	reviewCtx, stopReviews := context.WithCancel(ctx)
	defer stopReviews()
	go ledger.review(reviewCtx)
	loadCtx, stopLoad := context.WithCancel(ctx)
	defer stopLoad()
	ledger.start(loadCtx)
	broken := scenario.act(ctx, bench)
	report.check("the breakage went as planned, and every process came back", broken)
	mended := ledger.mend()
	// Load goes on for a while, on an installation that should be whole. It may
	// have a queue to work off first.
	err = eventually(ctx, 3*time.Minute, ledger.answersAgain)
	report.Facts["answersAgainSeconds"] = time.Since(mended).Seconds()
	report.check("the endpoints answer again when it is over", err)
	pause(ctx, time.Until(mended.Add(5*time.Second)))
	stopLoad()
	unanswered := ledger.wait()
	report.check("every request is answered in the end", unanswered)
	alive, want := len(bench.Processes()), max(1, bench.Workers+min(1, bench.Workers))
	var lost error
	if alive != want {
		lost = fmt.Errorf("%d processes of %d are running; see %s", alive, want, bench.Dir)
	}
	report.check("no process ended by itself", lost)
	ledger.judge(ctx, report)
	return report, nil
}

// endpoints are the workflows whose caller waits for the answer, and how often
// each is called.
var endpoints = map[string]time.Duration{
	"order": 500 * time.Millisecond, "later": 500 * time.Millisecond,
	"tolerant": 250 * time.Millisecond, "catching": 250 * time.Millisecond,
	"auto": 200 * time.Millisecond, "read": 200 * time.Millisecond, "fast": 100 * time.Millisecond,
	"sale": 500 * time.Millisecond, "upload": time.Second, "merge": 500 * time.Millisecond,
}

// asked are the endpoints this scenario has.
func (bench *bench) asked() map[string]time.Duration {
	asked := maps.Clone(endpoints)
	if bench.shop == "" {
		delete(asked, "sale")
	}
	return asked
}

// mend notes that the breakage is over.
func (ledger *ledger) mend() time.Time {
	ledger.mu.Lock()
	defer ledger.mu.Unlock()
	ledger.mended = time.Now()
	return ledger.mended
}

// answersAgain wants three answers of every endpoint to requests that were sent
// after the breakage. An answer to an earlier one proves less.
func (ledger *ledger) answersAgain() error {
	ledger.mu.Lock()
	defer ledger.mu.Unlock()
	var deaf error
	for _, name := range sortedKeys(ledger.bench.asked()) {
		if ledger.again[name] < 3 {
			deaf = errors.Join(deaf, fmt.Errorf("%s answered %d requests since, want 3; refused so far %v", name, ledger.again[name], ledger.refusals))
		}
	}
	return deaf
}

func provisionFaultTenant(ctx context.Context, bench *bench) (*Tenant, error) {
	operator := newAPI(bench.BaseURL(), bench.OperatorKey)
	if _, err := operator.call(ctx, http.MethodPost, "/tenants", object{"id": "acme", "name": "Acme"}); err != nil {
		return nil, err
	}
	key, err := operator.call(ctx, http.MethodPost, "/tenants/acme/api-keys", object{"label": "faults"})
	if err != nil {
		return nil, err
	}
	tenant := &Tenant{
		ID: "acme", Client: newAPI(bench.BaseURL(), text(key, "token")),
		Workflows: map[string]string{}, Webhooks: map[string]string{}, Cred: map[string]string{},
	}
	created, err := tenant.Client.call(ctx, http.MethodPost, "/datastores", object{"name": "Rows", "columns": []object{{"name": "key", "type": "string"}}})
	if err != nil {
		return nil, err
	}
	tenant.Datastore = text(created, "id")
	bench.rows = map[string]string{}
	for _, name := range []string{"fast", "auto"} {
		created, err := tenant.Client.call(ctx, http.MethodPost, "/datastores", object{"name": "Rows of " + name, "columns": []object{{"name": "key", "type": "string"}}})
		if err != nil {
			return nil, err
		}
		bench.rows[name] = text(created, "id")
	}
	deduplicated := func(path string) object {
		hook := webhookNode(path, "POST", "immediate")
		hook["parameters"].(object)["deliveryIdHeader"] = "X-Delivery-Id"
		return hook
	}
	runAndKey := func(source string) string { return "$execution.id + '~' + " + source }
	fromHook := runAndKey("$('hook').item.json.body.key")
	const oddKey = "Number($('hook').item.json.body.key.slice(-1)) % 2"
	batchKey := runAndKey("$json.key + '_' + $json.i")
	stub := bench.stub
	workflows := map[string]object{
		// A delivery that is retried with the same id until it is accepted.
		"job": chain("Job", deduplicated("job"), callStub("first", stub, "job-first", fromHook, 700), callStub("last", stub, "job-last", fromHook, 0)),
		// The same with a pause in the middle, in storage.
		// It goes one of two ways after the pause, which come together again.
		"pause": meet("Pause", []object{deduplicated("pause"), node("wait", "kilasflow.wait", object{"resume": "timeInterval", "amount": 8, "unit": "seconds"})},
			oddKey, callStub("last", stub, "pause-last", fromHook, 0)),
		// Started over the API with an Idempotency-Key.
		"manual": chain("Manual", node("manual", "kilasflow.manual", object{}), callStub("last", stub, "manual-last", runAndKey("$json.key"), 0)),
		// Endpoints whose caller waits for the answer and asks once. The first
		// two run at once, and are stored right before they call a system or
		// write a row, so what they began survives their server. The third has
		// told its caller that all is well before it does its work. Of "read",
		// which only reads, and "fast", which was told to be, a kill may lose
		// the record.
		"order": chain("Order", endpointNode("/orders", "POST", ""), callStub("first", stub, "order-first", fromHook, 200),
			callStub("last", stub, "order-last", fromHook, 0), set("answer", object{"key": expr("$('hook').first().json.body.key")})),
		"auto": chain("Row", endpointNode("/rows", "POST", ""), insertRow("row", bench.rows["auto"], object{"key": expr(runAndKey("$json.body.key"))})),
		"later": chain("Answer first", withParameter(endpointNode("/later", "POST", ""), "responseMode", "responseNode"),
			node("respond", "kilasflow.respondToWebhook", object{"respondWith": "json", "responseBody": expr("JSON.stringify({key: $json.body.key})")}),
			// Time for a kill between the answer and the work.
			javascript("think", `const until = Date.now() + 120; while (Date.now() < until); return items;`),
			callStub("last", stub, "later-last", fromHook, 0)),
		// Two that go on when a step fails. What they answer is still true: the
		// first says whether its call went out, the second catches in code.
		"tolerant": chain("Tolerant", endpointNode("/tolerant", "POST", ""), tolerant(callStub("call", stub, "tolerant", fromHook, 0)),
			set("answer", object{"key": expr(fromHook), "sent": expr("$('call').first().json.ok === true")})),
		"catching": chain("Catching", endpointNode("/catching", "POST", ""), javascript("call", fmt.Sprintf(`
			let sent = false;
			const key = $execution.id + '~' + items[0].json.body.key;
			try { await this.helpers.httpRequest({url: '%s?name=catching&key=' + key, json: true}); sent = true; } catch (error) {}
			return [{json: {key, sent}}];`, stub.URL("/call")))),
		// Three batches through a loop, and the same with a pause in each.
		"loop": rounds("Loop", deduplicated("loop"), callStub("step", stub, "loop-step", batchKey, 400), nil, callStub("last", stub, "loop-last", runAndKey("$('hook').first().json.body.key"), 0)),
		"rounds": rounds("Loop with a pause", deduplicated("rounds"), callStub("step", stub, "rounds-step", batchKey, 100), []object{node("wait", "kilasflow.wait", object{"resume": "timeInterval", "amount": 2, "unit": "seconds"})},
			callStub("last", stub, "rounds-last", runAndKey("$('hook').first().json.body.key"), 0)),
		// One whose ways part and meet again before its last steps.
		"merge": meet("Ways that meet", []object{endpointNode("/merge", "POST", "")}, oddKey,
			callStub("last", stub, "merge-last", fromHook, 0), set("answer", object{"key": expr(fromHook)})),
		"read": chain("Read", endpointNode("/read", "POST", ""), findRows("rows", bench.rows["auto"], "key", expr("$json.body.key"), 1),
			set("answer", object{"key": expr(fromHook)})),
		"fast": chain("Fast order", endpointNode("/fast-orders", "POST", "fast"), insertRow("row", bench.rows["fast"], object{"key": expr(runAndKey("$json.body.key"))})),
		// Three whose second or third node panics in the panic scenarios. Nothing
		// starts them in the others.
		"bugHook":     chain("Bug behind a webhook", deduplicated("bug"), callStub("first", stub, "bug-first", fromHook, 0), node("bug", "kilasflow.noOp", object{}), callStub("last", stub, "bug-last", fromHook, 0)),
		"bugManual":   chain("Bug in a manual run", node("manual", "kilasflow.manual", object{}), node("bug", "kilasflow.noOp", object{}), callStub("last", stub, "bug-last", runAndKey("$json.key"), 0)),
		"bugEndpoint": chain("Bug behind an endpoint", endpointNode("/bug", "POST", ""), node("bug", "kilasflow.noOp", object{}), set("answer", object{"key": expr(fromHook)})),
		"review":      reviewedAgent(stub, deduplicated("review"), fromHook),
		"clock":       chain("Every minute", node("clock", "kilasflow.schedule", object{"cron": "* * * * *"}), set("tick", object{"tick": true})),
		// A file whose text is the key. The run reads it from storage, also
		// when another process begins it again.
		"upload": upload(runAndKey("$json.text"), callStub("last", stub, "upload-last", runAndKey("$json.text"), 200)),
		// One that pauses twice with a third of a megabyte.
		"much": chain("Much data", deduplicated("much"), much(muchText), node("wait", "kilasflow.wait", object{"resume": "timeInterval", "amount": 2, "unit": "seconds"}), stillMuch("first", muchText, 40),
			node("again", "kilasflow.wait", object{"resume": "timeInterval", "amount": 1, "unit": "seconds"}), stillMuch("second", muchText, 1), callStub("last", stub, "much-last", runAndKey("$json.key"), 400)),
		"form": form(callStub("last", stub, "form-last", runAndKey("$json.text"), 200)),
		// An endpoint whose caller sends an Idempotency-Key, and sends the
		// request again with it until it is answered.
		"once": chain("Once", endpointNode("/once", "POST", ""), callStub("first", stub, "once-first", fromHook, 300),
			callStub("last", stub, "once-last", fromHook, 0), set("answer", object{"key": expr(fromHook)})),
	}
	if bench.scenario.waiting {
		workflows["slow"] = chain("Slow service", deduplicated("slow"), callStub("first", stub, "slow-first", fromHook, int(slowService.Milliseconds())), callStub("last", stub, "slow-last", fromHook, 0))
	}
	if bench.scenario.long {
		// Its first step outlasts the outage.
		first := callStub("first", stub, "long-first", fromHook, int(longStep.Milliseconds()))
		first["parameters"].(object)["requestTimeoutSeconds"] = 300
		workflows["long"] = chain("Long", webhookNode("long", "POST", "immediate"), first, callStub("last", stub, "long-last", fromHook, 0))
		workflows["long"]["settings"] = object{"executionTimeout": 600}
	}
	if bench.shop != "" {
		if workflows["sale"], err = sale(ctx, tenant, stub, bench.shopConfig(), fromHook); err != nil {
			return nil, err
		}
	}
	for name, body := range workflows {
		if err := saveWorkflow(ctx, tenant, name, body, name != "manual" && name != "bugManual"); err != nil {
			return nil, err
		}
	}
	return tenant, nil
}

// shopConfig is how a workflow reaches the shop.
func (bench *bench) shopConfig() *pgx.ConnConfig {
	config, err := pgx.ParseConfig("postgres://postgres@" + bench.shop + "/shop")
	if err != nil {
		panic(err)
	}
	return config
}

// upload is an endpoint that takes a file, reads it and answers with its text.
func upload(answer string, work object) object {
	return chain("Upload", endpointNode("/upload", "POST", ""), node("read", "kilasflow.extractFromFile", object{"operation": "text", "destinationKey": "text"}),
		work, set("answer", object{"key": expr(strings.ReplaceAll(answer, "$json", "$('read').first().json"))}))
}

func deliverFile(ctx context.Context, tenant *Tenant, content string) (answer, error) {
	reply, err := newAPI(tenant.Client.base, "").send(ctx, http.MethodPost, tenant.Webhooks["upload"], []byte(content), "Content-Type", "application/octet-stream")
	if err == nil && reply.Status/100 != 2 {
		err = fmt.Errorf("deliver a file: %d %s", reply.Status, reply.text())
	}
	return reply, err
}

// form is a hosted form that takes a file, and works with its text.
func form(work object) object {
	return chain("Form with a file", node("form", "kilasflow.formTrigger", object{
		"path": "file", "formTitle": "File", "responseMode": "immediate", "authentication": "none",
		"formFields": object{"values": []any{object{"fieldLabel": "Letter", "fieldType": "upload", "requiredField": true}}},
	}), node("read", "kilasflow.extractFromFile", object{"operation": "text", "binaryPropertyName": "Letter", "destinationKey": "text"}), work)
}

// sendForm sends the form with a file whose text is key, as the page does: the
// same copy of the page sent again is the same submission.
func sendForm(ctx context.Context, tenant *Tenant, key string) (answer, error) {
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	copyOfThePage := sha256.Sum256([]byte(key))
	_ = writer.WriteField("kilasflow-send-key", base64.RawURLEncoding.EncodeToString(copyOfThePage[:16]))
	file, _ := writer.CreateFormFile("Letter", "letter.txt")
	_, _ = file.Write([]byte(key))
	_ = writer.Close()
	reply, err := newAPI(tenant.Client.base, "").send(ctx, http.MethodPost, tenant.Webhooks["form"], body.Bytes(), "Content-Type", writer.FormDataContentType())
	if err == nil && reply.Status/100 != 2 {
		err = fmt.Errorf("send a form: %d %s", reply.Status, reply.text())
	}
	return reply, err
}

// stock is what the shop has before the first sale.
const stock = 1_000_000

// sale takes one piece out of stock and writes the order and its line, as one
// transaction in the shop's own database, with time for a kill in the middle.
// It says whether all of it was saved.
func sale(ctx context.Context, tenant *Tenant, stub *Stub, shop *pgx.ConnConfig, key string) (object, error) {
	credential, err := tenant.Client.call(ctx, http.MethodPost, "/credentials", object{"name": "Shop", "type": "postgres",
		"fields": object{
			"host": shop.Host, "port": fmt.Sprint(shop.Port), "database": shop.Database, "user": shop.User, "password": cmp.Or(shop.Password, "none"), "sslMode": "disable",
		}})
	if err != nil {
		return nil, err
	}
	query := func(id, statement string, parameters string) object {
		step := node(id, "kilasflow.postgres", object{"operation": "executeQuery", "query": statement})
		step["typeVersion"] = 2
		if parameters != "" {
			step["parameters"].(object)["queryParameters"] = expr(parameters)
		}
		return withCredential(step, "postgres", text(credential, "id"))
	}
	transaction := withCredential(node("transaction", "kilasflow.databaseTransaction", object{"database": "postgres"}), "postgres", text(credential, "id"))
	transaction["settings"] = object{"onError": "continueErrorOutput"}
	parameters := "JSON.stringify([$('hook').first().json.body.key])"
	return document("Sale", []object{
		endpointNode("/sale", "POST", ""), transaction,
		query("take", "UPDATE stock SET pieces = pieces - 1 RETURNING pieces", ""),
		callStub("pack", stub, "sale-pack", key, 150),
		query("order", "INSERT INTO orders (key) VALUES ($1) RETURNING key", parameters),
		query("line", "INSERT INTO lines (key) VALUES ($1) RETURNING key", parameters),
		set("saved", object{"key": expr(key), "saved": true}),
		set("refused", object{"key": expr(key), "saved": false, "why": expr("JSON.stringify($json)")}),
	}, []any{
		connect("hook", "main", "transaction"), connect("transaction", "loop", "take"), connect("take", "main", "pack"),
		connect("pack", "main", "order"), connect("order", "main", "line"), connect("line", "main", "transaction"),
		connect("transaction", "done", "saved"), connect("transaction", "error", "refused"),
	}), nil
}

// reviewedAgent is an agent whose one tool needs a person's yes.
func reviewedAgent(stub *Stub, hook object, key string) object {
	document := chain("Agent with a review", hook, node("agent", "kilasflow.agent", object{"prompt": "Do the work."}), callStub("last", stub, "review-last", key, 0))
	document["nodes"] = append(document["nodes"].([]object),
		node("model", "kilasflow.chatModel", object{"model": "scripted", "baseUrl": stub.URL("/tool-model"), "stream": false}),
		node("review", "kilasflow.humanReview", object{"channel": "page"}),
		node("work", "kilasflow.httpTool", object{
			"toolName": "work", "toolDescription": "does the work", "method": "GET",
			"url": expr(fmt.Sprintf("'%s?name=review-tool&ms=400&key=' + $execution.id + '~' + $json.body.key", stub.URL("/call"))),
		}))
	document["connections"] = append(document["connections"].([]any),
		wire("ai_languageModel", "model", "model", "agent"),
		wireTo("ai_tool", "review", "tool", "agent", "tools"), wireTo("ai_tool", "work", "tool", "review", "tools"))
	return document
}

// ledger sends requests that promise to count once, repeats each until it is
// accepted, as a sender with a retry policy does, and remembers what for.
type ledger struct {
	bench   *bench
	started time.Time

	mu       sync.Mutex
	accepted map[string][]string // sort of request to keys
	retries  int
	refusals map[string]int // status or error of the attempts that failed
	slowest  time.Duration
	mended   time.Time           // when the breakage was over
	again    map[string]int      // answers of an endpoint to requests sent after that
	decided  map[string]decision // by the run that asked
	unsaved  map[string]string   // why nothing was saved, by the run and key of a sale that was answered so
	unsent   []string            // endpoint requests answered 200 with word that their call did not go through
	mixedUp  []string            // endpoint requests answered with somebody else's answer
	gaveUp   []string
	pending  sync.WaitGroup
}

func newLedger(bench *bench) *ledger {
	return &ledger{bench: bench, started: time.Now(), accepted: map[string][]string{}, again: map[string]int{}, decided: map[string]decision{}, refusals: map[string]int{}, unsaved: map[string]string{}}
}

func (ledger *ledger) start(ctx context.Context) {
	tenant := ledger.bench.tenant
	hook := func(name string) func(context.Context, string) (answer, error) {
		return func(ctx context.Context, key string) (answer, error) {
			return deliver(ctx, tenant, name, object{"key": key}, "X-Delivery-Id", key)
		}
	}
	post := func(path string, body func(key string) object) func(context.Context, string) (answer, error) {
		return func(ctx context.Context, key string) (answer, error) {
			reply, err := tenant.Client.send(ctx, http.MethodPost, "/api/v1"+path, body(key), "Idempotency-Key", key)
			if err == nil && reply.Status/100 != 2 {
				err = fmt.Errorf("%d %s", reply.Status, reply.text())
			}
			return reply, err
		}
	}
	for name, every := range ledger.bench.asked() {
		if ledger.bench.Split && name != "order" && name != "sale" {
			// All of them are queued there, like the jobs beside them. The two
			// with several steps stay, to be in the middle of them at a kill.
			every *= 3
		}
		ledger.pending.Go(func() { ledger.ask(ctx, name, every) })
	}
	for name, traffic := range map[string]struct {
		every time.Duration
		send  func(context.Context, string) (answer, error)
	}{
		"job":    {250 * time.Millisecond, hook("job")},
		"pause":  {time.Second, hook("pause")},
		"much":   {ledger.bench.scenario.muchEvery(), hook("much")},
		"loop":   {2 * time.Second, hook("loop")},
		"rounds": {2 * time.Second, hook("rounds")},
		"review": {time.Second, hook("review")},
		"once":   {time.Second, ledger.sendOnce},
		"form":   {2 * time.Second, func(ctx context.Context, key string) (answer, error) { return sendForm(ctx, tenant, key) }},
		"manual": {500 * time.Millisecond, post("/workflows/"+tenant.Workflows["manual"]+"/run", func(key string) object { return object{"input": object{"key": key}} })},
		"row":    {250 * time.Millisecond, post("/datastores/"+tenant.Datastore+"/rows", func(key string) object { return object{"values": object{"key": key}} })},
	} {
		if name == "much" && (ledger.bench.scenario.root || ledger.bench.scenario.little) {
			continue // They would fill the small disk by themselves, or find no memory.
		}
		ledger.pending.Go(func() {
			ticker := time.NewTicker(traffic.every)
			defer ticker.Stop()
			for sequence := 0; ; sequence++ {
				select {
				case <-ctx.Done():
					return
				case <-ticker.C:
				}
				ledger.pending.Go(func() {
					ledger.deliver(context.WithoutCancel(ctx), name, fmt.Sprintf("%s-%04d", name, sequence), traffic.send)
				})
			}
		})
	}
}

// askTwice sends "once" the same request two times, and tells when the answers
// differ or are somebody else's.
func askTwice(ctx context.Context, tenant *Tenant, key string) (reply answer, differs, err error) {
	first, err := deliver(ctx, tenant, "once", object{"key": key}, "Idempotency-Key", key)
	if err != nil {
		return first, nil, err
	}
	second, err := deliver(ctx, tenant, "once", object{"key": key}, "Idempotency-Key", key)
	if err == nil && (second.text() != first.text() || !strings.HasSuffix(text(first.JSON(), "key"), "~"+key)) {
		differs = fmt.Errorf("%s was answered %s and then %s", key, first.text(), second.text())
	}
	return second, differs, err
}

// sendOnce sends a request with an Idempotency-Key, and once more when it was
// answered: the second answer has to be the first one, from the first run. An
// answer that is not a 2xx is the run's own and stays, so it is one that failed.
func (ledger *ledger) sendOnce(ctx context.Context, key string) (answer, error) {
	reply, differs, err := askTwice(ctx, ledger.bench.tenant, key)
	if differs != nil {
		ledger.mu.Lock()
		ledger.mixedUp = append(ledger.mixedUp, differs.Error())
		ledger.mu.Unlock()
	}
	return reply, err
}

// soldIn is the keys of a shop's orders, whose pieces, orders and lines have to
// agree.
func soldIn(ctx context.Context, dsn string) ([]string, error) {
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		return nil, err
	}
	defer conn.Close(ctx)
	var pieces, orders, lines int
	if err := conn.QueryRow(ctx, "SELECT (SELECT pieces FROM stock), (SELECT count(*) FROM orders), (SELECT count(*) FROM lines)").Scan(&pieces, &orders, &lines); err != nil {
		return nil, err
	}
	if orders != stock-pieces || lines != orders {
		return nil, fmt.Errorf("%d pieces were taken for %d orders with %d lines", stock-pieces, orders, lines)
	}
	rows, err := conn.Query(ctx, "SELECT key FROM orders")
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// checkMuch makes sure that a kill met runs with much data.
func (ledger *ledger) checkMuch(tables Tables) error {
	cut, before := 0, 0
	for _, row := range tables["executions"] {
		if row["workflow_id"] == ledger.bench.tenant.Workflows["much"] && takenOver(row) {
			cut++
			if row["reclaim_count"] == "0" {
				before++
			}
		}
	}
	fmt.Printf("  %d runs with much data were cut off, %d of them before a pause\n", cut, before)
	if cut == 0 {
		return errors.New("no kill met one")
	}
	return nil
}

// takenOver reports whether a worker ever took a run over from another. The
// count starts again when the run waits, the time stays.
func takenOver(execution map[string]string) bool {
	count, at := execution["reclaim_count"], execution["reclaimed_at"]
	return count != "" && count != "0" || at != "" && at != "NULL"
}

// checkBatches finds the runs that went on past a loop without all three of its
// batches. That the loop handed over three is what the run itself checks.
func (ledger *ledger) checkBatches(name string) error {
	steps, ended := ledger.runs(name+"-step"), ledger.runs(name+"-last")
	var wrong []string
	for key, executions := range ended {
		for execution := range executions {
			for batch := range 3 {
				if steps[fmt.Sprintf("%s_%d", key, batch)][execution] == 0 {
					wrong = append(wrong, fmt.Sprintf("%s ended without batch %d", key, batch))
				}
			}
		}
	}
	if len(ended) == 0 {
		wrong = append(wrong, "no run of "+name+" ended")
	}
	if len(wrong) > 0 {
		return errors.New(strings.Join(wrong[:min(5, len(wrong))], ", "))
	}
	return nil
}

// checkShop holds the customer's database against the answers: pieces, orders
// and lines agree whatever was killed, each order is there once, and a sale
// that was answered as saved is there. One is refused only where the database
// was away or where the run was started again after it had saved.
func (ledger *ledger) checkShop(ctx context.Context, tables Tables) error {
	sold, err := soldIn(ctx, ledger.bench.server.url("shop"))
	if err != nil {
		return err
	}
	var wrong []string
	if len(sold) == 0 {
		wrong = append(wrong, "nothing was sold")
	}
	for answered, why := range ledger.unsaved {
		execution, key, _ := strings.Cut(answered, "~")
		switch again := takenOver(tables["executions"][execution]); {
		case again: // The order may be there from the first time.
		case !ledger.bench.scenario.starves:
			wrong = append(wrong, key+" was refused for no reason: "+why)
		case slices.Contains(sold, key) && !strings.Contains(why, "not known whether"):
			wrong = append(wrong, key+" was refused and is there: "+why)
		}
	}
	for _, answered := range ledger.accepted["sale"] {
		if _, key, _ := strings.Cut(answered, "~"); ledger.unsaved[answered] == "" && !slices.Contains(sold, key) {
			wrong = append(wrong, key+" was answered as saved and is not there")
		}
	}
	// The ones a kill or an outage met between their first change and the last.
	interrupted := 0
	for _, executions := range ledger.runs("sale-pack") {
		for _, count := range executions {
			interrupted += count
		}
	}
	facts := ledger.bench.report.Facts
	facts["salesSaved"], facts["salesRefused"], facts["salesInterrupted"] = len(sold), len(ledger.unsaved), interrupted-len(sold)
	if len(wrong) > 0 {
		return fmt.Errorf("%d of %d: %s", len(wrong), len(ledger.accepted["sale"]), strings.Join(wrong[:min(5, len(wrong))], ", "))
	}
	return ledger.checkEndpoint(ctx, tables, "sale")
}

// ask calls an endpoint every so often, each request once: its caller has no
// key to repeat it with.
func (ledger *ledger) ask(ctx context.Context, name string, every time.Duration) {
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	for sequence := 0; ; sequence++ {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		ledger.pending.Go(func() {
			key := fmt.Sprintf("%s-%04d", name, sequence)
			attempt, stop := context.WithTimeout(context.WithoutCancel(ctx), 20*time.Second)
			defer stop()
			began := time.Now()
			var reply answer
			var err error
			if name == "upload" {
				reply, err = deliverFile(attempt, ledger.bench.tenant, key)
			} else {
				reply, err = deliver(attempt, ledger.bench.tenant, name, object{"key": key})
			}
			ledger.mu.Lock()
			defer ledger.mu.Unlock()
			switch {
			case err != nil && reply.Status == 0:
				ledger.refusals[name+" no answer"]++
			case err != nil:
				ledger.refusals[fmt.Sprintf("%s %d", name, reply.Status)]++
			case !strings.HasSuffix("~"+text(reply.JSON(), "key"), "~"+key):
				ledger.mixedUp = append(ledger.mixedUp, fmt.Sprintf("%s was answered %s", key, reply.text()))
			case (name == "tolerant" || name == "catching") && reply.JSON()["sent"] != true:
				ledger.unsent = append(ledger.unsent, key)
				fallthrough
			default:
				refused := name == "sale" && reply.JSON()["saved"] != true
				if refused {
					ledger.unsaved[text(reply.JSON(), "key")] = text(reply.JSON(), "why")
				}
				ledger.accepted[name] = append(ledger.accepted[name], text(reply.JSON(), "key"))
				if !refused && !ledger.mended.IsZero() && began.After(ledger.mended) {
					ledger.again[name]++
				}
			}
		})
	}
}

// decision is what the person who was asked said, and when for the first time.
type decision struct {
	yes bool
	at  time.Time
}

// review is the person who is asked. It answers each run some seconds after it
// asked, every fourth with a no, and says the same again until it is heard.
func (ledger *ledger) review(ctx context.Context) {
	tenant := ledger.bench.tenant
	since := map[string]time.Time{}
	for ; ctx.Err() == nil; pause(ctx, 500*time.Millisecond) {
		page, err := tenant.Client.call(ctx, http.MethodGet, "/executions?status=waiting&limit=100&workflowId="+tenant.Workflows["review"], nil)
		if err != nil {
			continue
		}
		for _, run := range list(page, "items") {
			id := text(run, "id")
			if since[id].IsZero() {
				since[id] = time.Now()
			}
			if time.Since(since[id]) < 3*time.Second {
				continue
			}
			asking, err := tenant.Client.call(ctx, http.MethodGet, "/executions/"+id, nil)
			address := text(asking, "resumeUrl")
			if err != nil || address == "" {
				continue
			}
			ledger.mu.Lock()
			answer, decided := ledger.decided[id]
			if !decided {
				answer = decision{yes: len(ledger.decided)%4 != 3, at: time.Now()}
				ledger.decided[id] = answer
			}
			ledger.mu.Unlock()
			_, _ = newAPI(tenant.Client.base, "").send(ctx, http.MethodPost, address, object{"approved": fmt.Sprint(answer.yes)})
		}
	}
}

// checkReviews holds the tool behind a review to the answers: it ran where the
// person said yes, and nowhere else.
func (ledger *ledger) checkReviews() error {
	worked := map[string]time.Time{}
	for key, executions := range ledger.runs("review-tool") {
		for execution := range executions {
			worked[execution] = ledger.bench.stub.Arrived("review-tool", execution+"~"+key)
		}
	}
	ledger.mu.Lock()
	defer ledger.mu.Unlock()
	var wrong []string
	for execution, at := range worked {
		if answer := ledger.decided[execution]; !answer.yes || at.Before(answer.at) {
			wrong = append(wrong, execution+" used the tool without a yes")
		}
	}
	refused := 0
	for execution, answer := range ledger.decided {
		if answer.yes && worked[execution].IsZero() {
			wrong = append(wrong, execution+" had its yes and did not use the tool")
		}
		if !answer.yes {
			refused++
		}
	}
	if len(worked) == 0 || refused == 0 {
		wrong = append(wrong, fmt.Sprintf("%d tools ran and %d were refused, want some of each", len(worked), refused))
	}
	if len(wrong) > 0 {
		return fmt.Errorf("%d of %d: %s", len(wrong), len(ledger.decided), strings.Join(wrong[:min(5, len(wrong))], ", "))
	}
	return nil
}

// checkSent looks for endpoints that answered 200 and said that their call did
// not go through. The other system is there all the time, so nothing else can stop it.
func (ledger *ledger) checkSent() error {
	if len(ledger.unsent) > 0 {
		return fmt.Errorf("%d answered 200 though their call did not go through, such as %s", len(ledger.unsent), strings.Join(ledger.unsent[:min(5, len(ledger.unsent))], ", "))
	}
	return nil
}

// deliver repeats one request with one key until it is accepted. A key whose
// first request died with its server stays taken for two minutes
// (guides/idempotency), so it gives up after three.
func (ledger *ledger) deliver(ctx context.Context, name, key string, send func(context.Context, string) (answer, error)) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	for {
		began := time.Now()
		attempt, stop := context.WithTimeout(ctx, 20*time.Second)
		reply, err := send(attempt, key)
		stop()
		ledger.mu.Lock()
		ledger.slowest = max(ledger.slowest, time.Since(began))
		if err == nil {
			ledger.accepted[name] = append(ledger.accepted[name], key)
			ledger.mu.Unlock()
			return
		}
		ledger.retries++
		reason := fmt.Sprint(reply.Status)
		if reply.Status == 0 {
			reason = "no answer"
		}
		ledger.refusals[name+" "+reason]++
		ledger.mu.Unlock()
		if ctx.Err() != nil {
			ledger.mu.Lock()
			ledger.gaveUp = append(ledger.gaveUp, fmt.Sprintf("%s: %v", key, err))
			ledger.mu.Unlock()
			return
		}
		pause(ctx, time.Second)
	}
}

func (ledger *ledger) wait() error {
	ledger.pending.Wait()
	if len(ledger.gaveUp) > 0 {
		return fmt.Errorf("%d requests were refused for three minutes, such as %s", len(ledger.gaveUp), ledger.gaveUp[0])
	}
	return nil
}

// runs groups the stub's calls of one name by key: which executions made them
// and how often each did.
func (ledger *ledger) runs(name string) map[string]map[string]int {
	grouped := map[string]map[string]int{}
	for call, count := range ledger.bench.stub.Calls(name) {
		execution, key, _ := strings.Cut(call, "~")
		if grouped[key] == nil {
			grouped[key] = map[string]int{}
		}
		grouped[key][execution] += count
	}
	return grouped
}

// judge holds what happened against what was promised.
func (ledger *ledger) judge(ctx context.Context, report *Report) {
	if waiting := ledger.bench.waiting; len(waiting) > 0 {
		ledger.accepted["slow"] = waiting
	}
	accepted := map[string]int{}
	for name, keys := range ledger.accepted {
		accepted[name] = len(keys)
	}
	report.Facts["accepted"] = accepted
	report.Facts["retries"], report.Facts["refusals"], report.Facts["slowestAnswerSeconds"] = ledger.retries, ledger.refusals, ledger.slowest.Seconds()
	fmt.Printf("  accepted %v after %d retries %v, slowest answer %.1fs\n", report.Facts["accepted"], ledger.retries, ledger.refusals, ledger.slowest.Seconds())

	final := map[string]string{"job": "job-last", "pause": "pause-last", "manual": "manual-last", "order": "order-last", "later": "later-last", "review": "review-last", "tolerant": "tolerant", "catching": "catching", "once": "once-last", "upload": "upload-last", "form": "form-last", "merge": "merge-last", "loop": "loop-last", "rounds": "rounds-last", "much": "much-last", "slow": "slow-last"}
	report.check("every accepted run reached its last step", eventually(ctx, 2*time.Minute, func() error {
		var missing []string
		for name, step := range final {
			calls := ledger.runs(step)
			for _, key := range ledger.accepted[name] {
				// Some answer with the id of their run in front.
				key = key[strings.LastIndex(key, "~")+1:]
				if len(calls[key]) == 0 {
					missing = append(missing, key)
				}
			}
			if name != "order" {
				continue
			}
			// Whether its caller got an answer or not: what an endpoint began
			// in another system, it finishes.
			for key := range ledger.runs("order-first") {
				if len(calls[key]) == 0 {
					missing = append(missing, key+" (begun)")
				}
			}
		}
		if len(missing) > 0 {
			return fmt.Errorf("%d did not, such as %s", len(missing), strings.Join(missing[:min(5, len(missing))], ", "))
		}
		return nil
	}))
	var tables Tables
	report.check("every run ended, and none failed", eventually(ctx, 90*time.Second, func() error {
		var err error
		if tables, err = ledger.bench.readTables(ctx); err != nil {
			return err
		}
		var odd []string
		for id, row := range tables["executions"] {
			// A run that found no database fails, and says so to its caller. The
			// ones that said it went well are looked at below, and an order that
			// had begun was looked at above.
			if ledger.bench.scenario.starves && row["status"] == "failed" && slices.ContainsFunc(sortedKeys(endpoints), func(name string) bool {
				return row["workflow_id"] == ledger.bench.tenant.Workflows[name]
			}) {
				continue
			}
			if slices.Contains(ledger.bench.bugWorkflows(), row["workflow_id"]) && row["status"] == "failed" {
				continue
			}
			if want, ok := ledger.bench.runsOfLong[row["workflow_id"]]; ok && row["status"] == want {
				continue // checkLong counts them.
			}
			if _, ok := ledger.bench.told[row["workflow_id"]]; ok && row["status"] == "failed" {
				continue // checkTold looks at why.
			}
			if row["status"] != "succeeded" {
				odd = append(odd, fmt.Sprintf("%s is %s (%s, reclaimed %s times) %s", id, row["status"], row["trigger"], row["reclaim_count"], row["error"]))
			}
		}
		if len(odd) > 0 {
			slices.Sort(odd)
			return fmt.Errorf("%d of %d: %s", len(odd), len(tables["executions"]), strings.Join(odd[:min(4, len(odd))], "\n"))
		}
		return nil
	}))

	var twice []string
	for _, step := range final {
		for key, executions := range ledger.runs(step) {
			if len(executions) > 1 {
				twice = append(twice, fmt.Sprintf("%s started %d runs", key, len(executions)))
			}
		}
	}
	var err error
	if len(twice) > 0 {
		err = fmt.Errorf("%d did not: %s", len(twice), strings.Join(twice[:min(5, len(twice))], ", "))
	}
	report.check("a retried delivery id or Idempotency-Key starts one run", err)

	// A step may repeat only in a run that was handed to another worker.
	repeated, unexplained := 0, []string{}
	for _, step := range []string{"job-first", "job-last", "pause-last", "manual-last", "order-first", "order-last", "later-last", "tolerant", "catching", "review-tool", "review-last", "once-first", "once-last", "upload-last", "form-last", "merge-last", "loop-step", "loop-last", "rounds-step", "rounds-last", "much-last", "slow-first", "slow-last"} {
		for key, executions := range ledger.runs(step) {
			for id, count := range executions {
				if count == 1 {
					continue
				}
				repeated++
				if !takenOver(tables["executions"][id]) {
					unexplained = append(unexplained, fmt.Sprintf("%s of %s ran %d times", step, key, count))
				}
			}
		}
	}
	err = nil
	if len(unexplained) > 0 {
		err = fmt.Errorf("%d steps repeated in runs nobody took over: %s", len(unexplained), strings.Join(unexplained[:min(5, len(unexplained))], ", "))
	}
	reclaimed := 0
	for _, row := range tables["executions"] {
		if takenOver(row) {
			reclaimed++
		}
	}
	report.Facts["runsTakenOver"], report.Facts["stepsRepeated"] = reclaimed, repeated
	report.check(fmt.Sprintf("a step repeats only in a run another worker took over (%d runs, %d steps)", reclaimed, repeated), err)

	report.check("an insert with an Idempotency-Key writes one row", ledger.checkRows(ctx))
	err = nil
	if len(ledger.mixedUp) > 0 {
		err = fmt.Errorf("%d were not: %s", len(ledger.mixedUp), strings.Join(ledger.mixedUp[:min(5, len(ledger.mixedUp))], ", "))
	}
	report.check("every endpoint request is answered with its own answer", err)
	report.check("an endpoint that writes wrote and recorded what it answered, and nothing twice by itself", ledger.checkEndpoint(ctx, tables, "auto"))
	report.check("a fast endpoint too, but for the records a kill took along", ledger.checkEndpoint(ctx, tables, "fast"))
	report.check("one that goes on when a step fails too", errors.Join(ledger.checkEndpoint(ctx, tables, "tolerant"), ledger.checkEndpoint(ctx, tables, "catching"), ledger.checkSent()))
	report.check("one that only reads recorded what it answered, but for those", ledger.checkEndpoint(ctx, tables, "read"))
	err = ledger.checkEndpoint(ctx, tables, "upload")
	for content := range ledger.runs("upload-last") {
		if number, found := strings.CutPrefix(content, "upload-"); !found || len(number) < 4 {
			err = errors.Join(err, fmt.Errorf("a run read %q from its file", content))
		}
	}
	report.check("one that is sent a file read that file and no other", err)
	report.check("a loop went through each of its batches", errors.Join(ledger.checkBatches("loop"), ledger.checkBatches("rounds")))
	report.check("one whose ways part and meet again went on after they met", ledger.checkEndpoint(ctx, tables, "merge"))
	if ledger.bench.shop != "" {
		report.check("a transaction in the customer's database is there whole or not at all, and as answered", ledger.checkShop(ctx, tables))
	}
	report.check("a tool behind a review runs after a yes, and only then", ledger.checkReviews())
	report.check("the schedule never fired twice in a minute", ledger.checkSchedule(tables))
	if ledger.bench.scenario.bug {
		report.check("a run whose node panicked failed, once, and says where", ledger.checkBugs(tables))
	}
	if len(ledger.bench.runsOfLong) > 0 {
		report.check("a run whose expression is past the limits failed for it, and the other did not", ledger.checkLong(ctx, tables))
	}
	if len(ledger.bench.told) > 0 {
		report.check("a run that found no memory says so, and its caller was told the truth", ledger.checkTold(ctx, tables))
	}
	if ledger.bench.scenario.big {
		report.check("some of the runs with much data were cut off", ledger.checkMuch(tables))
	}
	if ledger.bench.scenario.long {
		report.check("a run whose worker is alive is not taken from it", ledger.checkLongRuns())
	}
	report.check("the database is sound", ledger.checkDatabase(ctx))
	report.check("no log line reports a panic", ledger.checkPanics())
}

// written counts the rows of a data table by the key in them.
func (ledger *ledger) written(ctx context.Context, datastore, contains string) (map[string]int, error) {
	reply, err := ledger.bench.tenant.Client.send(ctx, http.MethodGet, "/api/v1/datastores/"+datastore+"/rows/export", nil)
	if err != nil {
		return nil, err
	}
	if reply.Status != http.StatusOK {
		return nil, fmt.Errorf("export: %d %s", reply.Status, reply.text())
	}
	written := map[string]int{}
	for line := range strings.Lines(string(reply.Body)) {
		for _, cell := range strings.Split(strings.TrimSpace(line), ",") {
			if strings.Contains(cell, contains) {
				written[cell]++
			}
		}
	}
	return written, nil
}

// checkEndpoint holds the endpoint of a name to its promise: an answer means
// that the write is there, and the run on record. A write happens twice only in
// a run another process took over. One that nothing takes over, because it was
// told to be fast or only reads, may lose its record in a kill.
func (ledger *ledger) checkEndpoint(ctx context.Context, tables Tables, name string) error {
	var wrong []string
	written, runs := map[string]int{}, map[string]int{}
	if table := ledger.bench.rows[name]; table != "" {
		rows, err := ledger.written(ctx, table, "~"+name+"-")
		if err != nil {
			return err
		}
		for cell, count := range rows {
			execution, key, _ := strings.Cut(cell, "~")
			written[key] += count
			runs[key]++
			if count > 1 && !takenOver(tables["executions"][execution]) {
				wrong = append(wrong, fmt.Sprintf("%s was written %d times by a run nobody took over", key, count))
			}
			if tables["executions"][execution] == nil && name == "auto" {
				wrong = append(wrong, key+" was written by a run without a record")
			}
		}
	}
	// Beside separate workers every endpoint is queued.
	mayLose := ledger.bench.scenario.kills && ledger.bench.scenario.workers == 0 && (name == "fast" || name == "read")
	for _, cell := range ledger.accepted[name] {
		execution, key, _ := strings.Cut(cell, "~")
		if ledger.bench.rows[name] != "" && written[key] == 0 {
			wrong = append(wrong, key+" was answered and is not there")
		}
		switch row := tables["executions"][execution]; {
		case row == nil && !mayLose:
			wrong = append(wrong, key+" was answered and its run has no record")
		case row != nil && row["status"] != "succeeded":
			wrong = append(wrong, key+" was answered and its run is "+row["status"])
		}
	}
	for key, count := range runs {
		if count > 1 {
			wrong = append(wrong, fmt.Sprintf("%s started %d runs", key, count))
		}
	}
	if len(ledger.accepted[name]) == 0 {
		wrong = append(wrong, "none was answered")
	}
	if len(wrong) > 0 {
		return fmt.Errorf("%d of %d: %s", len(wrong), len(ledger.accepted[name]), strings.Join(wrong[:min(5, len(wrong))], ", "))
	}
	return nil
}

func (ledger *ledger) checkRows(ctx context.Context) error {
	written, err := ledger.written(ctx, ledger.bench.tenant.Datastore, "row-")
	if err != nil {
		return err
	}
	var wrong []string
	for _, key := range ledger.accepted["row"] {
		if written[key] != 1 {
			wrong = append(wrong, fmt.Sprintf("%s was written %d times", key, written[key]))
		}
	}
	if len(wrong) > 0 {
		return fmt.Errorf("%d of %d: %s", len(wrong), len(ledger.accepted["row"]), strings.Join(wrong[:min(5, len(wrong))], ", "))
	}
	return nil
}

func (ledger *ledger) checkSchedule(tables Tables) error {
	minutes := map[string]int{}
	for _, row := range tables["executions"] {
		if row["workflow_id"] == ledger.bench.tenant.Workflows["clock"] {
			minutes[row["started_at"][:16]]++
		}
	}
	for minute, count := range minutes {
		if count > 1 {
			return fmt.Errorf("%d runs in the minute %s", count, minute)
		}
	}
	if elapsed := time.Since(ledger.started); elapsed > 2*time.Minute && len(minutes) == 0 {
		return fmt.Errorf("no run in %s", elapsed)
	}
	return nil
}

func (ledger *ledger) checkDatabase(ctx context.Context) error {
	db, err := ledger.bench.openDatabase()
	if err != nil {
		return err
	}
	defer db.Close()
	if ledger.bench.Driver != "sqlite" {
		// amcheck comes with the server: every index is in order and holds
		// every row of its table, and every table can be read.
		if _, err := db.ExecContext(ctx, "CREATE EXTENSION IF NOT EXISTS amcheck"); err != nil {
			return err
		}
		if _, err := column(ctx, db, `SELECT bt_index_check(i.indexrelid, true)::text FROM pg_index i
			JOIN pg_class c ON c.oid = i.indexrelid JOIN pg_am a ON a.oid = c.relam
			WHERE a.amname = 'btree' AND c.relnamespace = 'public'::regnamespace`); err != nil {
			return err
		}
		found, err := column(ctx, db, `SELECT c.relname || ': ' || p.msg FROM pg_class c, LATERAL verify_heapam(c.oid) p
			WHERE c.relkind = 'r' AND c.relnamespace = 'public'::regnamespace`)
		if err == nil && len(found) > 0 {
			err = errors.New(strings.Join(found, "; "))
		}
		return err
	}
	found, err := column(ctx, db, "PRAGMA integrity_check")
	if err == nil && (len(found) != 1 || found[0] != "ok") {
		err = errors.New(strings.Join(found, "; "))
	}
	return err
}

// checkLong wants one run of every workflow with a long expression, failed for
// that reason, or succeeded where the expression was within the limits.
func (ledger *ledger) checkLong(ctx context.Context, tables Tables) error {
	db, err := ledger.bench.openDatabase()
	if err != nil {
		return err
	}
	defer db.Close()
	// The snapshot keeps only the beginning of a long text.
	stopped, err := column(ctx, db, "SELECT id FROM executions WHERE CAST(error AS TEXT) LIKE '%expression is %' OR CAST(error AS TEXT) LIKE '%expression stopped %'")
	if err != nil {
		return err
	}
	var wrong []string
	ended, count := map[string]int{}, map[string]int{}
	for id, row := range tables["executions"] {
		want, ok := ledger.bench.runsOfLong[row["workflow_id"]]
		if !ok {
			continue
		}
		count[row["workflow_id"]]++
		ended[row["status"]]++
		if row["status"] != want || want == "failed" && !slices.Contains(stopped, id) {
			wrong = append(wrong, fmt.Sprintf("%s is %s, want %s: %.200s", id, row["status"], want, row["error"]))
		}
	}
	for workflow := range ledger.bench.runsOfLong {
		if count[workflow] != 1 {
			wrong = append(wrong, fmt.Sprintf("%s has %d runs", workflow, count[workflow]))
		}
	}
	if ended["failed"] == 0 || ended["succeeded"] == 0 {
		wrong = append(wrong, fmt.Sprintf("runs ended as %v, want some of each", ended))
	}
	if len(wrong) > 0 {
		return fmt.Errorf("%d wrong: %s", len(wrong), strings.Join(wrong[:min(5, len(wrong))], "\n"))
	}
	return nil
}

func (bench *bench) bugWorkflows() []string {
	return []string{bench.tenant.Workflows["bugHook"], bench.tenant.Workflows["bugManual"], bench.tenant.Workflows["bugEndpoint"]}
}

// checkBugs wants one failed run for each that was started to panic, whose
// error names the node "bug", and nothing done after the panic or twice before it.
func (ledger *ledger) checkBugs(tables Tables) error {
	var wrong []string
	count := map[string]int{}
	for id, row := range tables["executions"] {
		if !slices.Contains(ledger.bench.bugWorkflows(), row["workflow_id"]) {
			continue
		}
		count[row["workflow_id"]]++
		if row["status"] != "failed" || !strings.Contains(row["error"], "node") || !strings.Contains(row["error"], "bug") || row["reclaim_count"] != "0" {
			wrong = append(wrong, fmt.Sprintf("%s is %s, reclaimed %s times, with the error %q", id, row["status"], row["reclaim_count"], row["error"]))
		}
	}
	started := len(ledger.bench.bugs)
	for _, name := range []string{"bugHook", "bugManual", "bugEndpoint"} {
		if runs := count[ledger.bench.tenant.Workflows[name]]; runs != started || started == 0 {
			wrong = append(wrong, fmt.Sprintf("%s has %d runs, %d were started", name, runs, started))
		}
	}
	first := ledger.runs("bug-first")
	for _, key := range ledger.bench.bugs {
		if len(first[key]) != 1 {
			wrong = append(wrong, fmt.Sprintf("%s was begun by %d runs", key, len(first[key])))
		}
		for id, calls := range first[key] {
			if calls != 1 {
				wrong = append(wrong, fmt.Sprintf("%s made its first call %d times", id, calls))
			}
		}
	}
	if after := ledger.runs("bug-last"); len(after) > 0 {
		wrong = append(wrong, fmt.Sprintf("%d runs went on after the panic", len(after)))
	}
	if len(wrong) > 0 {
		return fmt.Errorf("%d wrong: %s", len(wrong), strings.Join(wrong[:min(5, len(wrong))], "\n"))
	}
	return nil
}

func (ledger *ledger) checkPanics() error {
	paths, err := filepath.Glob(filepath.Join(ledger.bench.Dir, "*.log"))
	if err != nil {
		return err
	}
	for _, path := range paths {
		content, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for line := range strings.Lines(string(content)) {
			// In the panic scenarios a node's panic may be reported. It must not
			// end the process, nor get as far as what guards a whole run or
			// request.
			if strings.HasPrefix(line, "panic") || strings.HasPrefix(line, "fatal error") || strings.Contains(line, "a run panicked") || strings.Contains(line, "panic recovered") ||
				!ledger.bench.scenario.bug && strings.Contains(line, "panic") {
				return fmt.Errorf("%s: %.300s", path, line)
			}
		}
	}
	return nil
}

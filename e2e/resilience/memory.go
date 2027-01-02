package main

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"maps"
	"net"
	"net/http"
	"os"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// The memory scenarios give the server little memory for runs with much data,
// and then more of those at once than fit. No container holds it: what its
// processes take is measured.
const (
	// runMemory is the memory for runs with much data, in megabytes.
	runMemory = 160
	// mostMemory is what the server and its scripts may take, in bytes: that,
	// what is counted in neither, and what the collector has yet to free.
	mostMemory = 650 << 20
	// largeText is the size of one answer, and itemText of each of the three
	// items that a script is handed.
	largeText = 8 << 20
	itemText  = 5 << 20
	// silentCallers is how many callers ask for a large answer and take none of
	// it. The server gives each 30 seconds, and has no room for all at once.
	silentCallers = 24
	droppedWithin = 2 * time.Minute
	// scriptRuns is how many runs hand much data to a script at once.
	scriptRuns = 10
	// bodyText is what each of many callers sends at once, for a run that makes
	// bodyWork out of it. There are as many as the server answers in about
	// bodySeconds, going by measuredRuns before, measuredAtOnce at a time. So a slow
	// machine and a fast one are kept busy for as long. They do so bodyRounds times: a
	// server that lets large runs hold up small ones did well in one round of four.
	bodyText       = 900 << 10
	bodyWork       = 3 << 20
	bodySeconds    = 30
	bodyRounds     = 3
	measuredRuns   = 24
	measuredAtOnce = 4
	mostCallers    = 400
	// fewestBodies is how many of them the server has to answer a second. With one CPU
	// it answers about 2, on GitHub's machines 2.2 and more. With less than one the
	// callers are too few to tell anything about memory, and something else is wrong.
	fewestBodies = 1.0
	// slowestSmall is how long a small run may take beside all that, without the wait
	// for a place to come free, which patienceBeside adds. Two seconds of it may pass
	// before the server lets it go before older large ones
	// (internal/engine/small_first.go). Usually all of it is less than a fifth of a second.
	slowestSmall = 5 * time.Second
	// manyRuns is how many runs start at once that each make manyItems items and hand
	// them through three more steps, on a server with what it reckons with in a container
	// of manyMemory. The kernel ends it there when it takes all of that.
	manyRuns   = 30
	manyItems  = 12_000
	manyMemory = 512 << 20
	manyWithin = 5 * time.Minute
	// leastOfMany is what the server takes at least when so many large runs were there.
	leastOfMany = 200 << 20
	// sharedMemory is the server's program, which the container counts too and
	// memoryOf leaves out.
	sharedMemory = 46 << 20
)

// noMemory is in the message of every run that finds no memory. One that a
// crash or another limit ended says something else.
const noMemory = "run_memory_mb"

func littleRunMemory(_ context.Context, bench *bench) error {
	bench.Settings["execution"]["run_memory_mb"] = runMemory
	return nil
}

// smallContainer gives the server two settings that it takes for itself in a container
// of manyMemory (cmd/kilasflow/memory.go): half of it for large runs, and 70% before the
// collector works harder. The server doesn't know of a container, though, so it doesn't
// hold back scripts as it would in one.
func smallContainer(_ context.Context, bench *bench) error {
	bench.Settings["execution"]["run_memory_mb"] = manyMemory >> 21
	bench.Settings["execution"]["default_timeout"] = "2m"
	bench.Environment = append(bench.Environment, fmt.Sprintf("GOMEMLIMIT=%d", manyMemory/10*7))
	return nil
}

// patienceBeside is how long a small run may take on a server that ends so many large
// runs a second. All places may be taken when it comes, by runs that began together
// and end together. That takes longer on a slow machine, and is no fault of the
// server's. One that has to wait until all of many large ones are through takes much
// longer. Below half a run a second it gets no longer: that may be the server's fault.
func patienceBeside(largeRunsPerSecond float64) time.Duration {
	return slowestSmall + time.Duration(places/max(largeRunsPerSecond, 0.5)*float64(time.Second))
}

// watched is what goes on beside a scenario: the most memory that the server
// and its scripts take, and the slowest small run.
type watched struct {
	// tenant is the bench's, with addresses of its own: the load reads those of
	// the other while this scenario adds some.
	tenant *Tenant
	stop   func()
	// patience is how long a small run may take, and limit what the server and its
	// scripts may take together, or 0 where that is not judged.
	patience time.Duration
	limit    int64
	done     sync.WaitGroup

	mu      sync.Mutex
	most    int64 // bytes
	server  int64 // the most that the server took without its scripts
	scripts bool  // whether a process of the server's was seen
	asked   int
	slowest time.Duration
	wrong   []string
}

func (bench *bench) watch(ctx context.Context) (*watched, error) {
	tenant := *bench.tenant
	tenant.Workflows, tenant.Webhooks = maps.Clone(tenant.Workflows), maps.Clone(tenant.Webhooks)
	small := chain("Small", webhookNode("small", "POST", "lastNode"), set("answer", object{"key": expr("$json.body.key")}))
	if err := saveWorkflow(ctx, &tenant, "small", small, true); err != nil {
		return nil, err
	}
	// Once, before anything is large: the server knows only then that these runs
	// are small, and lets them pass a large one that waits.
	if reply, err := deliver(ctx, &tenant, "small", object{"key": "small-first"}); err != nil || !strings.Contains(string(reply.Body), "small-first") {
		return nil, fmt.Errorf("the first small run answered %q: %v", reply.text(), err)
	}
	ctx, cancel := context.WithCancel(ctx)
	watched := &watched{tenant: &tenant, stop: cancel, patience: slowestSmall, limit: mostMemory}
	watched.done.Go(func() {
		for ctx.Err() == nil {
			taken, server, scripts := int64(0), int64(0), false
			for _, process := range bench.Processes() {
				own, children := memoryOf(process.PID())
				taken += own + children
				server += own
				scripts = scripts || children > 0
			}
			watched.mu.Lock()
			watched.most = max(watched.most, taken)
			watched.server = max(watched.server, server)
			watched.scripts = watched.scripts || scripts
			watched.mu.Unlock()
			pause(ctx, 50*time.Millisecond)
		}
	})
	watched.done.Go(func() {
		file, err := os.Create("/tmp/probe")
		if err != nil {
			fmt.Println(err)
			return
		}
		for ctx.Err() == nil {
			began := time.Now()
			_, _ = file.Write(make([]byte, 4096))
			_ = file.Sync()
			if d := time.Since(began); d > 300*time.Millisecond {
				fmt.Printf("    DISK at %s a sync took %.1f\n", began.Format("04:05.0"), d.Seconds())
			}
			began = time.Now()
			pause(ctx, 50*time.Millisecond)
			if d := time.Since(began); d > 300*time.Millisecond {
				fmt.Printf("    CPU at %s a pause of 0.05 took %.1f\n", began.Format("04:05.0"), d.Seconds())
			}
		}
	})
	watched.done.Go(func() {
		for sequence := 0; ctx.Err() == nil; sequence++ {
			watched.done.Go(func() {
				key, began := fmt.Sprintf("small-%05d", sequence), time.Now()
				reply, err := deliver(context.WithoutCancel(ctx), watched.tenant, "small", object{"key": key})
				watched.mu.Lock()
				defer watched.mu.Unlock()
				watched.asked++
				watched.slowest = max(watched.slowest, time.Since(began))
				if d := time.Since(began); d > time.Second {
					fmt.Printf("    SLOW %s began %s took %.1f\n", key, began.Format("04:05.0"), d.Seconds())
				}
				if err != nil || !strings.Contains(string(reply.Body), key) {
					watched.wrong = append(watched.wrong, fmt.Sprintf("%s: %s %v", key, reply.text(), err))
				}
			})
			pause(ctx, 100*time.Millisecond)
		}
	})
	return watched, nil
}

// judge ends the watch and checks what it saw.
func (watched *watched) judge(bench *bench) {
	watched.stop()
	watched.done.Wait()
	bench.report.Facts["mostMiB"], bench.report.Facts["smallRuns"], bench.report.Facts["slowestSmallSeconds"] = watched.most>>20, watched.asked, watched.slowest.Seconds()
	bench.report.Facts["smallMayTakeSeconds"] = watched.patience.Seconds()
	fmt.Printf("  at most %d MiB, %d without the scripts, %d small runs, the slowest took %.1fs of %.1fs\n", watched.most>>20, watched.server>>20, watched.asked, watched.slowest.Seconds(), watched.patience.Seconds())
	var err error
	if watched.limit > 0 {
		if watched.most == 0 || watched.most > watched.limit {
			err = fmt.Errorf("%d MiB, want some and at most %d", watched.most>>20, watched.limit>>20)
		}
		bench.report.check("the server kept to its memory", err)
	}
	err = nil
	if len(watched.wrong) > 0 {
		err = fmt.Errorf("%d of %d did not: %s", len(watched.wrong), watched.asked, strings.Join(watched.wrong[:min(3, len(watched.wrong))], "\n"))
	} else if watched.slowest > watched.patience {
		err = fmt.Errorf("the slowest took %s, want at most %s here", watched.slowest, watched.patience)
	}
	bench.report.check("small runs were answered all the while", err)
}

// memoryOf is the memory that a process and its children have to themselves,
// which leaves out the program that they share. A child that has not begun its own
// program yet still runs in its parent's memory, command line included, and has
// none to itself.
func memoryOf(pid int) (own, children int64) {
	directory := fmt.Sprintf("/proc/%d", pid)
	status, err := os.ReadFile(directory + "/status")
	if err != nil {
		return 0, 0
	}
	if _, after, found := strings.Cut(string(status), "RssAnon:"); found {
		kilobytes, _ := strconv.ParseInt(strings.Fields(after)[0], 10, 64)
		own = kilobytes << 10
	}
	command, _ := os.ReadFile(directory + "/cmdline")
	threads, _ := os.ReadDir(directory + "/task")
	for _, thread := range threads {
		list, _ := os.ReadFile(directory + "/task/" + thread.Name() + "/children")
		for child := range strings.FieldsSeq(string(list)) {
			// Before its memory, which is its own from then on.
			if its, err := os.ReadFile("/proc/" + child + "/cmdline"); err != nil || bytes.Equal(its, command) {
				continue
			}
			if number, err := strconv.Atoi(child); err == nil {
				its, below := memoryOf(number)
				children += its + below
			}
		}
	}
	return own, children
}

// askAndTakeNothing sends silentCallers requests for a large answer, reads
// nothing, and wants the server to let go of them.
func askAndTakeNothing(ctx context.Context, bench *bench) error {
	watched, err := bench.watch(ctx)
	if err != nil {
		return err
	}
	defer watched.stop()
	large := chain("Large", webhookNode("large", "POST", "lastNode"), set("answer", object{"text": expr(fmt.Sprintf("'x'.repeat(%d)", largeText))}))
	if err := saveWorkflow(ctx, watched.tenant, "large", large, true); err != nil {
		return err
	}
	host := strings.TrimPrefix(bench.BaseURL(), "http://")
	var callers []net.Conn
	defer func() {
		for _, caller := range callers {
			_ = caller.Close()
		}
	}()
	for range silentCallers {
		caller, err := net.Dial("tcp", host)
		if err != nil {
			return err
		}
		callers = append(callers, caller)
		// Or the system takes much of the answer for the caller.
		if err := caller.(*net.TCPConn).SetReadBuffer(4 << 10); err != nil {
			return err
		}
		if _, err := fmt.Fprintf(caller, "POST %s HTTP/1.1\r\nHost: %s\r\nConnection: close\r\nContent-Length: 2\r\nContent-Type: application/json\r\n\r\n{}", watched.tenant.Webhooks["large"], host); err != nil {
			return err
		}
	}
	began := time.Now()
	fmt.Printf("    ALL ASKED at %s\n", began.Format("04:05.0"))
	err = eventually(ctx, droppedWithin, func() error {
		held, err := connectedTo(callers)
		if err == nil && held > 0 {
			err = fmt.Errorf("%d of %d are still connected", held, silentCallers)
		}
		return err
	})
	bench.report.Facts["lastDroppedSeconds"] = time.Since(began).Seconds()
	bench.report.check("a caller who takes nothing is dropped", err)

	// What the system took for them says how each was answered.
	var count told
	answers := map[int]int{}
	for _, caller := range callers {
		_ = caller.SetReadDeadline(time.Now().Add(5 * time.Second))
		line, _ := bufio.NewReader(caller).ReadString('\n')
		status := 0
		_, _ = fmt.Sscanf(line, "HTTP/1.1 %d", &status)
		answers[status]++
		count.hear(status)
	}
	bench.report.Facts["silentCallersTold"] = fmt.Sprint(answers)
	err = nil
	if answers[http.StatusOK] < silentCallers/4 || answers[0] > 0 {
		err = fmt.Errorf("they were answered %v (0 is not at all), want 200 for %d or more", answers, silentCallers/4)
	}
	bench.report.check("there was an answer that they did not take", err)

	// One who does take it gets all of it.
	began = time.Now()
	reply, err := deliver(ctx, watched.tenant, "large", object{})
	// This one had all CPUs to itself and can use one of them.
	watched.patience = patienceBeside(float64(runtime.GOMAXPROCS(0)) / time.Since(began).Seconds())
	count.hear(reply.Status)
	if err == nil && len(reply.Body) < largeText {
		err = fmt.Errorf("%d bytes", len(reply.Body))
	}
	bench.report.check("the next caller gets the whole answer", err)
	bench.told[watched.tenant.Workflows["large"]] = count
	watched.judge(bench)
	return nil
}

// connectedTo counts the callers whose connection the server has not closed. The
// caller itself cannot tell: the end comes after what it does not read.
func connectedTo(callers []net.Conn) (count int, err error) {
	table, err := os.ReadFile("/proc/net/tcp")
	if err != nil {
		return 0, err
	}
	const established = "01"
	for _, caller := range callers {
		port := func(address net.Addr) string { return fmt.Sprintf(":%04X", address.(*net.TCPAddr).Port) }
		for line := range strings.Lines(string(table)) {
			// The number, the server's address, the caller's, and the state.
			fields := strings.Fields(line)
			if strings.HasSuffix(fields[1], port(caller.RemoteAddr())) && strings.HasSuffix(fields[2], port(caller.LocalAddr())) && fields[3] == established {
				count++
			}
		}
	}
	return count, nil
}

// handMuchToScripts starts scriptRuns runs at once, three times, whose Code node
// reads much data.
func handMuchToScripts(ctx context.Context, bench *bench) error {
	watched, err := bench.watch(ctx)
	if err != nil {
		return err
	}
	defer watched.stop()
	scripts := chain("Scripts", webhookNode("scripts", "POST", "lastNode"),
		javascript("items", "return [{json: {}}, {json: {}}, {json: {}}];"),
		set("texts", object{"text": expr(fmt.Sprintf("'x'.repeat(%d)", itemText))}),
		javascript("read", fmt.Sprintf(`if (items.some((item) => item.json.text.length !== %d)) throw new Error('part of the data is missing');
			return [{json: {read: items.length}}];`, itemText)))
	if err := saveWorkflow(ctx, watched.tenant, "scripts", scripts, true); err != nil {
		return err
	}
	var count told
	succeeded := 0
	var wrong []string
	slowestRound := 0.0
	for range 3 {
		began := time.Now()
		var runs sync.WaitGroup
		var mu sync.Mutex
		for range scriptRuns {
			runs.Go(func() {
				reply, err := newAPI(bench.tenant.Client.base, "").send(ctx, http.MethodPost, watched.tenant.Webhooks["scripts"], object{})
				mu.Lock()
				defer mu.Unlock()
				count.hear(reply.Status)
				switch {
				case err != nil:
					wrong = append(wrong, err.Error())
				case reply.Status/100 == 2 && strings.Contains(string(reply.Body), `"read":3`):
					succeeded++
				case !mayAnswer(reply.Status):
					wrong = append(wrong, reply.text())
				}
			})
		}
		runs.Wait()
		slowestRound = max(slowestRound, time.Since(began).Seconds())
		pause(ctx, time.Second)
	}
	// These are no more than there are places, so one that waits for them all shows only
	// in a limit that ends earlier.
	watched.patience = patienceBeside(max(scriptRuns/slowestRound, 1))
	bench.report.Facts["scriptRunsSucceeded"] = succeeded
	if succeeded < 3 {
		wrong = append(wrong, fmt.Sprintf("only %d of %d runs had their turn", succeeded, 3*scriptRuns))
	}
	err = nil
	if len(wrong) > 0 {
		err = errors.New(strings.Join(wrong[:min(3, len(wrong))], "\n"))
	}
	bench.report.check("scripts with much data are answered or refused, and what they answer is right", err)
	bench.told[watched.tenant.Workflows["scripts"]] = count
	watched.judge(bench)
	err = nil
	if !watched.scripts {
		err = errors.New("no process of a script was seen, so what they took is in no count")
	}
	bench.report.check("the memory of the scripts was counted", err)
	return nil
}

// startManyRuns starts manyRuns large runs at the same moment. They come from the queue,
// so one that finds no memory in time starts again, and all of them succeed.
func startManyRuns(ctx context.Context, bench *bench) error {
	watched, err := bench.watch(ctx)
	if err != nil {
		return err
	}
	defer watched.stop()
	// The kernel ends a script before the server, so the server alone is judged.
	watched.limit = 0
	many := chain("Many", node("manual", "kilasflow.manual", object{}),
		javascript("items", fmt.Sprintf("return Array.from({length: %d}, (_, i) => ({json: {i}}));", manyItems)),
		set("name", object{"name": expr("'customer ' + $json.i"), "note": "a line of ordinary text that travels with the row"}),
		set("double", object{"double": expr("$json.i * 2")}),
		set("city", object{"city": "Bandung"}))
	if err := saveWorkflow(ctx, watched.tenant, "many", many, false); err != nil {
		return err
	}
	path := "/workflows/" + watched.tenant.Workflows["many"] + "/run"
	var starts sync.WaitGroup
	var mu sync.Mutex
	var wrong []string
	began := time.Now()
	for range manyRuns {
		starts.Go(func() {
			if _, err := bench.tenant.Client.call(ctx, http.MethodPost, path, object{"input": object{}}); err != nil {
				mu.Lock()
				defer mu.Unlock()
				wrong = append(wrong, err.Error())
			}
		})
	}
	starts.Wait()
	if len(wrong) > 0 {
		return fmt.Errorf("%d of %d were not started: %s", len(wrong), manyRuns, wrong[0])
	}
	var ended map[string]int
	err = eventually(ctx, manyWithin, func() error {
		reply, err := bench.tenant.Client.call(ctx, http.MethodGet, "/executions?limit=100&workflowId="+watched.tenant.Workflows["many"], nil)
		if err != nil {
			return err
		}
		ended = map[string]int{}
		for _, run := range list(reply, "items") {
			ended[text(run, "status")]++
		}
		if ended["queued"]+ended["running"]+ended["waiting"] > 0 {
			return fmt.Errorf("not all have ended: %v", ended)
		}
		return nil
	})
	if err == nil && ended["succeeded"] != manyRuns {
		err = fmt.Errorf("they ended %v, want %d succeeded", ended, manyRuns)
	}
	took := time.Since(began).Seconds()
	bench.report.Facts["manySeconds"] = took
	watched.patience = patienceBeside(manyRuns / took)
	bench.report.check("every large run from the queue succeeds", err)
	watched.judge(bench)
	bench.report.Facts["mostOfServerMiB"] = watched.server >> 20
	err = nil
	if watched.server < leastOfMany || watched.server > manyMemory-sharedMemory {
		err = fmt.Errorf("%d MiB, want %d to %d", watched.server>>20, leastOfMany>>20, (manyMemory-sharedMemory)>>20)
	}
	bench.report.check("the server alone would live in its container", err)
	return nil
}

// sendMuch has many callers send a large body at the same moment, as many as keep the
// server busy for a while. Each gets the answer to its own, or is sent away before
// anything is run.
func sendMuch(ctx context.Context, bench *bench) error {
	watched, err := bench.watch(ctx)
	if err != nil {
		return err
	}
	defer watched.stop()
	bodies := chain("Bodies", webhookNode("bodies", "POST", "lastNode"),
		set("work", object{"key": expr("$json.body.key"), "size": expr("$json.body.text.length"), "text": expr(fmt.Sprintf("'x'.repeat(%d)", bodyWork))}),
		set("answer", object{"key": expr("$json.key"), "size": expr("$json.size + $json.text.length")}))
	if err := saveWorkflow(ctx, watched.tenant, "bodies", bodies, true); err != nil {
		return err
	}
	padding := strings.Repeat("x", bodyText)
	var (
		mu    sync.Mutex
		count told
		wrong []string
	)
	send := func(number, atOnce int) map[int]int {
		answers := map[int]int{}
		numbers := make(chan int)
		var callers sync.WaitGroup
		for range atOnce {
			callers.Go(func() {
				for number := range numbers {
					key := fmt.Sprintf("body-%03d", number)
					reply, err := newAPI(bench.tenant.Client.base, "").send(ctx, http.MethodPost, watched.tenant.Webhooks["bodies"], object{"key": key, "text": padding})
					answer := reply.JSON()
					mu.Lock()
					answers[reply.Status]++
					count.hear(reply.Status)
					switch {
					case err != nil:
						wrong = append(wrong, key+": "+err.Error())
					case reply.Status == http.StatusOK && (text(answer, "key") != key || answer["size"] != float64(bodyText+bodyWork)):
						wrong = append(wrong, key+" was answered "+reply.text())
					case reply.Status != http.StatusOK && !mayAnswer(reply.Status):
						wrong = append(wrong, fmt.Sprintf("%s was answered %d %s", key, reply.Status, reply.text()))
					}
					mu.Unlock()
				}
			})
		}
		for index := range number {
			numbers <- index
		}
		close(numbers)
		callers.Wait()
		return answers
	}

	began := time.Now()
	first := send(measuredRuns, measuredAtOnce)
	speed := float64(first[http.StatusOK]) / time.Since(began).Seconds()
	callers := min(max(int(speed*bodySeconds), 1), mostCallers)
	fmt.Printf("  the server answers %.1f large bodies a second, so %d callers send one at once, %d times\n", speed, callers, bodyRounds)
	answers := map[int]int{}
	for range bodyRounds {
		for status, number := range send(callers, callers) {
			answers[status] += number
		}
	}
	bench.report.Facts["bodiesASecond"], bench.report.Facts["bodyCallers"], bench.report.Facts["bodiesTold"] = speed, callers, fmt.Sprint(answers)
	fmt.Printf("  the callers with large bodies were answered %v\n", answers)
	if answers[http.StatusOK] < bodyRounds*callers/10 {
		wrong = append(wrong, fmt.Sprintf("only %d of %d had their turn", answers[http.StatusOK], bodyRounds*callers))
	}
	err = nil
	if first[http.StatusOK] != measuredRuns {
		err = fmt.Errorf("they were answered %v", first)
	}
	bench.report.check("a few who send much are all answered", err)
	err = nil
	if speed < fewestBodies {
		err = fmt.Errorf("it answers %.1f large bodies a second and has to answer %.1f, so this is too slow to judge its memory", speed, fewestBodies)
	}
	bench.report.check("the server is fast enough for this load", err)
	watched.patience = patienceBeside(speed)
	err = nil
	if len(wrong) > 0 {
		err = fmt.Errorf("%d wrong: %s", len(wrong), strings.Join(wrong[:min(3, len(wrong))], "\n"))
	}
	bench.report.check("whoever sends much gets the answer to it, or is sent away", err)
	bench.told[watched.tenant.Workflows["bodies"]] = count
	watched.judge(bench)
	return nil
}

// told is what the callers of a workflow learned about its runs: how many there
// were, going by all answers but 503, how many of them failed, and how many went
// on when the caller had waited long enough.
type told struct{ ran, failed, open int }

// mayAnswer is whether a server short of memory may answer that in place of what
// a run gives: that it failed, that there was no run, or that it still goes on.
func mayAnswer(status int) bool {
	return status == http.StatusInternalServerError || status == http.StatusServiceUnavailable || status == http.StatusGatewayTimeout
}

func (told *told) hear(status int) {
	switch status {
	case http.StatusServiceUnavailable:
		return // Nothing was run.
	case http.StatusInternalServerError:
		told.failed++
	case http.StatusGatewayTimeout:
		told.open++
	}
	told.ran++
}

// checkTold wants the runs that failed to say that it was for want of memory,
// and what the callers were told to be true. Whoever hears that a run failed, or
// that there was none, sends the work again.
func (ledger *ledger) checkTold(ctx context.Context, tables Tables) error {
	db, err := ledger.bench.openDatabase()
	if err != nil {
		return err
	}
	defer db.Close()
	// The snapshot keeps only the beginning of a long text.
	refused, err := column(ctx, db, "SELECT id FROM executions WHERE CAST(error AS TEXT) LIKE '%"+noMemory+"%'")
	if err != nil {
		return err
	}
	for workflow, heard := range ledger.bench.told {
		var stored told
		for id, row := range tables["executions"] {
			if row["workflow_id"] != workflow {
				continue
			}
			stored.ran++
			if row["status"] != "failed" {
				continue
			}
			stored.failed++
			if !slices.Contains(refused, id) {
				why, _ := column(ctx, db, "SELECT CAST(error AS TEXT) FROM executions WHERE id = '"+id+"'")
				return fmt.Errorf("%s failed with %.400s", id, strings.Join(why, ""))
			}
		}
		if heard.ran != stored.ran || stored.failed < heard.failed || stored.failed > heard.failed+heard.open {
			return fmt.Errorf("callers heard of %d runs, that %d of them failed and %d went on, and there were %d, of which %d failed", heard.ran, heard.failed, heard.open, stored.ran, stored.failed)
		}
	}
	return nil
}

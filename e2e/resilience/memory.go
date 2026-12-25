package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"maps"
	"net"
	"net/http"
	"os"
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
	// slowestSmall is how long a small run may take beside all that: usually it
	// is less than a fifth of a second.
	slowestSmall = 5 * time.Second
)

// noMemory is in the message of every run that finds no memory. One that a
// crash or another limit ended says something else.
const noMemory = "run_memory_mb"

func littleRunMemory(_ context.Context, bench *bench) error {
	bench.Settings["execution"]["run_memory_mb"] = runMemory
	return nil
}

// watched is what goes on beside a scenario: the most memory that the server
// and its scripts take, and the slowest small run.
type watched struct {
	// tenant is the bench's, with addresses of its own: the load reads those of
	// the other while this scenario adds some.
	tenant *Tenant
	stop   func()
	done   sync.WaitGroup

	mu      sync.Mutex
	most    int64 // bytes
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
	ctx, cancel := context.WithCancel(ctx)
	watched := &watched{tenant: &tenant, stop: cancel}
	watched.done.Go(func() {
		for ctx.Err() == nil {
			taken, scripts := int64(0), false
			for _, process := range bench.Processes() {
				own, children := memoryOf(process.PID())
				taken += own + children
				scripts = scripts || children > 0
			}
			watched.mu.Lock()
			watched.most = max(watched.most, taken)
			watched.scripts = watched.scripts || scripts
			watched.mu.Unlock()
			pause(ctx, 50*time.Millisecond)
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
	fmt.Printf("  at most %d MiB, %d small runs, the slowest took %.1fs\n", watched.most>>20, watched.asked, watched.slowest.Seconds())
	var err error
	if watched.most == 0 || watched.most > mostMemory {
		err = fmt.Errorf("%d MiB, want some and at most %d", watched.most>>20, mostMemory>>20)
	}
	bench.report.check("the server kept to its memory", err)
	err = nil
	if len(watched.wrong) > 0 {
		err = fmt.Errorf("%d of %d did not: %s", len(watched.wrong), watched.asked, strings.Join(watched.wrong[:min(3, len(watched.wrong))], "\n"))
	} else if watched.slowest > slowestSmall {
		err = fmt.Errorf("the slowest took %s", watched.slowest)
	}
	bench.report.check("small runs were answered all the while", err)
}

// memoryOf is the memory that a process and its children have to themselves,
// which leaves out the program that they share.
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
	threads, _ := os.ReadDir(directory + "/task")
	for _, thread := range threads {
		list, _ := os.ReadFile(directory + "/task/" + thread.Name() + "/children")
		for child := range strings.FieldsSeq(string(list)) {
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
	begun, failed, told := 0, 0, map[int]int{}
	for _, caller := range callers {
		_ = caller.SetReadDeadline(time.Now().Add(5 * time.Second))
		line, _ := bufio.NewReader(caller).ReadString('\n')
		status := 0
		_, _ = fmt.Sscanf(line, "HTTP/1.1 %d", &status)
		told[status]++
		switch status {
		case http.StatusOK:
			begun++
		case http.StatusInternalServerError:
			failed++
		}
	}
	bench.report.Facts["silentCallersTold"] = fmt.Sprint(told)
	err = nil
	if begun < silentCallers/4 || told[0] > 0 {
		err = fmt.Errorf("they were answered %v (0 is not at all), want 200 for %d or more", told, silentCallers/4)
	}
	bench.report.check("there was an answer that they did not take", err)

	// One who does take it gets all of it.
	reply, err := deliver(ctx, watched.tenant, "large", object{})
	if err == nil && len(reply.Body) < largeText {
		err = fmt.Errorf("%d bytes", len(reply.Body))
	}
	bench.report.check("the next caller gets the whole answer", err)
	bench.toldFailed[watched.tenant.Workflows["large"]] = failed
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
	succeeded, failed := 0, 0
	var wrong []string
	for range 3 {
		var runs sync.WaitGroup
		var mu sync.Mutex
		for range scriptRuns {
			runs.Go(func() {
				reply, err := newAPI(bench.tenant.Client.base, "").send(ctx, http.MethodPost, watched.tenant.Webhooks["scripts"], object{})
				mu.Lock()
				defer mu.Unlock()
				switch {
				case err != nil:
					wrong = append(wrong, err.Error())
				case reply.Status/100 == 2 && strings.Contains(string(reply.Body), `"read":3`):
					succeeded++
				case reply.Status == http.StatusInternalServerError:
					failed++
				case reply.Status != http.StatusServiceUnavailable:
					wrong = append(wrong, reply.text())
				}
			})
		}
		runs.Wait()
		pause(ctx, time.Second)
	}
	bench.report.Facts["scriptRunsSucceeded"] = succeeded
	if succeeded < 3 {
		wrong = append(wrong, fmt.Sprintf("only %d of %d runs had their turn", succeeded, 3*scriptRuns))
	}
	err = nil
	if len(wrong) > 0 {
		err = errors.New(strings.Join(wrong[:min(3, len(wrong))], "\n"))
	}
	bench.report.check("scripts with much data take turns, and what they answer is right", err)
	bench.toldFailed[watched.tenant.Workflows["scripts"]] = failed
	watched.judge(bench)
	err = nil
	if !watched.scripts {
		err = errors.New("no process of a script was seen, so what they took is in no count")
	}
	bench.report.check("the memory of the scripts was counted", err)
	return nil
}

// checkToldFailed wants the runs that failed to say that it was for want of
// memory, and a caller to be told so by a 500 only if its run did fail: whoever
// is told that sends the work again.
func (ledger *ledger) checkToldFailed(ctx context.Context, tables Tables) error {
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
	for workflow, told := range ledger.bench.toldFailed {
		failed := 0
		for id, row := range tables["executions"] {
			if row["workflow_id"] != workflow || row["status"] != "failed" {
				continue
			}
			failed++
			if !slices.Contains(refused, id) {
				why, _ := column(ctx, db, "SELECT CAST(error AS TEXT) FROM executions WHERE id = '"+id+"'")
				return fmt.Errorf("%s failed with %.400s", id, strings.Join(why, ""))
			}
		}
		if told != failed {
			return fmt.Errorf("%d callers were told that their run failed, and %d runs did", told, failed)
		}
	}
	return nil
}

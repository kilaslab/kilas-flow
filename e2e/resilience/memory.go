package main

import (
	"context"
	"errors"
	"fmt"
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
	mostMemory = 760 << 20
	// largeText is the size of one answer, and itemText of each of the three
	// items that a script is handed.
	largeText = 8 << 20
	itemText  = 5 << 20
	// silentCallers is how many callers ask for a large answer and take none of
	// it, and droppedAfter how long after it was made such an answer may be held.
	silentCallers = 24
	droppedAfter  = 50 * time.Second
	// scriptRuns is how many runs hand much data to a script at once.
	scriptRuns = 10
	// slowestSmall is how long a small run may take beside all that.
	slowestSmall = 5 * time.Second
)

func littleRunMemory(_ context.Context, bench *bench) error {
	bench.Settings["execution"]["run_memory_mb"] = runMemory
	return nil
}

// watched is what goes on beside a scenario: the most memory that the server
// and its scripts take, and the slowest small run.
type watched struct {
	stop func()
	done sync.WaitGroup

	mu      sync.Mutex
	most    int64 // bytes
	asked   int
	slowest time.Duration
	wrong   []string
}

func (bench *bench) watch(ctx context.Context) (*watched, error) {
	small := chain("Small", webhookNode("small", "POST", "lastNode"), set("answer", object{"key": expr("$json.body.key")}))
	if err := saveWorkflow(ctx, bench.tenant, "small", small, true); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(ctx)
	watched := &watched{stop: cancel}
	watched.done.Go(func() {
		for ctx.Err() == nil {
			taken := int64(0)
			for _, process := range bench.Processes() {
				taken += residentOf(process.PID())
			}
			watched.mu.Lock()
			watched.most = max(watched.most, taken)
			watched.mu.Unlock()
			pause(ctx, 50*time.Millisecond)
		}
	})
	watched.done.Go(func() {
		for sequence := 0; ctx.Err() == nil; sequence++ {
			watched.done.Go(func() {
				key, began := fmt.Sprintf("small-%05d", sequence), time.Now()
				reply, err := deliver(context.WithoutCancel(ctx), bench.tenant, "small", object{"key": key})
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

// judge ends the watch and checks what it saw. The server may take most bytes.
func (watched *watched) judge(bench *bench, most int64) {
	watched.stop()
	watched.done.Wait()
	bench.report.Facts["mostMiB"], bench.report.Facts["smallRuns"], bench.report.Facts["slowestSmallSeconds"] = watched.most>>20, watched.asked, watched.slowest.Seconds()
	fmt.Printf("  at most %d MiB, %d small runs, the slowest took %.1fs\n", watched.most>>20, watched.asked, watched.slowest.Seconds())
	var err error
	if watched.most > most {
		err = fmt.Errorf("%d MiB, want at most %d", watched.most>>20, most>>20)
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

// residentOf is the memory a process and its children take.
func residentOf(pid int) (bytes int64) {
	directory := fmt.Sprintf("/proc/%d", pid)
	status, err := os.ReadFile(directory + "/status")
	if err != nil {
		return 0
	}
	if _, after, found := strings.Cut(string(status), "VmRSS:"); found {
		kilobytes, _ := strconv.ParseInt(strings.Fields(after)[0], 10, 64)
		bytes = kilobytes << 10
	}
	threads, _ := os.ReadDir(directory + "/task")
	for _, thread := range threads {
		children, _ := os.ReadFile(directory + "/task/" + thread.Name() + "/children")
		for child := range strings.FieldsSeq(string(children)) {
			if number, err := strconv.Atoi(child); err == nil {
				bytes += residentOf(number)
			}
		}
	}
	return bytes
}

// askAndTakeNothing sends silentCallers requests for a large answer, reads
// nothing for a while, and wants the server to have let go of them by then.
func askAndTakeNothing(ctx context.Context, bench *bench) error {
	watched, err := bench.watch(ctx)
	if err != nil {
		return err
	}
	large := chain("Large", webhookNode("large", "POST", "lastNode"), set("answer", object{"text": expr(fmt.Sprintf("'x'.repeat(%d)", largeText))}))
	if err := saveWorkflow(ctx, bench.tenant, "large", large, true); err != nil {
		return err
	}
	bench.mayFail[bench.tenant.Workflows["large"]] = "memory"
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
		if _, err := fmt.Fprintf(caller, "POST %s HTTP/1.1\r\nHost: %s\r\nConnection: close\r\nContent-Length: 2\r\nContent-Type: application/json\r\n\r\n{}", bench.tenant.Webhooks["large"], host); err != nil {
			return err
		}
	}
	pause(ctx, droppedAfter)
	held, err := connectedTo(callers)
	if err != nil {
		return err
	}
	bench.report.Facts["stillHeld"] = held
	if held > silentCallers/3 {
		err = fmt.Errorf("%d of %d were still connected after %s", held, silentCallers, droppedAfter)
	}
	bench.report.check("a caller who takes nothing is dropped", err)

	// One who does take it gets all of it.
	reply, err := deliver(ctx, bench.tenant, "large", object{})
	if err == nil && len(reply.Body) < largeText {
		err = fmt.Errorf("%d bytes", len(reply.Body))
	}
	bench.report.check("the next caller gets the whole answer", err)
	watched.judge(bench, mostMemory)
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
	scripts := chain("Scripts", webhookNode("scripts", "POST", "lastNode"),
		javascript("items", "return [{json: {}}, {json: {}}, {json: {}}];"),
		set("texts", object{"text": expr(fmt.Sprintf("'x'.repeat(%d)", itemText))}),
		javascript("read", fmt.Sprintf(`if (items.some((item) => item.json.text.length !== %d)) throw new Error('part of the data is missing');
			return [{json: {read: items.length}}];`, itemText)))
	if err := saveWorkflow(ctx, bench.tenant, "scripts", scripts, true); err != nil {
		return err
	}
	bench.mayFail[bench.tenant.Workflows["scripts"]] = "memory"
	succeeded := 0
	var wrong []string
	for range 3 {
		var runs sync.WaitGroup
		var mu sync.Mutex
		for range scriptRuns {
			runs.Go(func() {
				reply, err := newAPI(bench.tenant.Client.base, "").send(ctx, http.MethodPost, bench.tenant.Webhooks["scripts"], object{})
				mu.Lock()
				defer mu.Unlock()
				switch {
				case err != nil:
					wrong = append(wrong, err.Error())
				case reply.Status/100 == 2 && strings.Contains(string(reply.Body), `"read":3`):
					succeeded++
				case reply.Status/100 == 2:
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
	watched.judge(bench, mostMemory)
	return nil
}

// checkMayFail wants the runs of these workflows that failed to say that it was
// for want of what their name says.
func (ledger *ledger) checkMayFail(ctx context.Context, tables Tables) error {
	db, err := ledger.bench.openDatabase()
	if err != nil {
		return err
	}
	defer db.Close()
	for workflow, reason := range ledger.bench.mayFail {
		// The snapshot keeps only the beginning of a long text.
		say, err := column(ctx, db, "SELECT id FROM executions WHERE CAST(error AS TEXT) LIKE '%"+reason+"%'")
		if err != nil {
			return err
		}
		for id, row := range tables["executions"] {
			if row["workflow_id"] == workflow && row["status"] == "failed" && !slices.Contains(say, id) {
				why, _ := column(ctx, db, "SELECT CAST(error AS TEXT) FROM executions WHERE id = '"+id+"'")
				return fmt.Errorf("%s failed with %.400s", id, strings.Join(why, ""))
			}
		}
	}
	return nil
}

// Command pybench measures Python Code nodes against the JavaScript engines,
// through the same worker pool. A prototype's tool: see internal/pyrun.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/kilaslab/kilas-flow/internal/jsrun"
	"github.com/kilaslab/kilas-flow/internal/jsworker"
	"github.com/kilaslab/kilas-flow/internal/pyrun"
)

var (
	python3   = flag.String("python3", "python3.14", "the native python3")
	engines   = flag.String("engines", "goja,node,go-fresh,go-snapshot,native", "what to measure")
	only      = flag.String("only", "", "scenarios, by name")
	suite     = flag.String("suite", "check", "check, latency, throughput, memory, start, leak")
	rounds    = flag.Int("rounds", 5, "rounds, alternating engines")
	budget    = flag.Duration("budget", 400*time.Millisecond, "time per scenario, engine and round")
	ceiling   = flag.Uint64("ceiling", 512, "heap ceiling in MiB")
	parallel  = flag.Int("parallel", 4, "workers in the throughput suite")
	nodeFound *jsworker.NodeRuntime
)

func pool(engine string, workers int) *jsworker.Pool {
	options := jsworker.Options{MaxConcurrent: workers, HeapCeiling: *ceiling << 20, MaxRuns: 1 << 30}
	switch engine {
	case "goja":
	case "node":
		options.Node = nodeFound
	default:
		options.Python, options.Python3 = engine, *python3
	}
	return jsworker.New(options)
}

func isPython(engine string) bool { return engine != "goja" && engine != "node" }

func (s scenario) task(engine string) jsrun.Task {
	task := jsrun.Task{Source: s.javascript, Mode: s.mode, Items: s.items}
	if isPython(engine) {
		task.Source = s.python
	}
	return task
}

func (s scenario) run(p *jsworker.Pool, engine string) (jsrun.Result, error) {
	result, err := p.Run(context.Background(), s.task(engine))
	if s.fails {
		if err == nil {
			return result, fmt.Errorf("%s on %s did not fail", s.name, engine)
		}
		if !strings.Contains(err.Error(), "stok habis [line 2]") {
			return result, err
		}
		return result, nil
	}
	return result, err
}

func must(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func emit(row map[string]any) {
	text, err := json.Marshal(row)
	must(err)
	fmt.Println(string(text))
}

// children are the processes below this one.
func children() []int {
	parents := map[int]int{}
	stats, _ := filepath.Glob("/proc/[0-9]*/stat")
	for _, path := range stats {
		text, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		fields := strings.Fields(string(text[strings.LastIndexByte(string(text), ')')+2:]))
		pid, _ := strconv.Atoi(strings.Split(path, "/")[2])
		parents[pid], _ = strconv.Atoi(fields[1])
	}
	var below []int
	for pid := range parents {
		for at := parents[pid]; at > 1; at = parents[at] {
			if at == os.Getpid() {
				below = append(below, pid)
				break
			}
		}
	}
	return below
}

// pss is the proportional memory of processes, in KiB, and private what only they hold.
func pss(pids []int) (total, private int) {
	for _, pid := range pids {
		text, err := os.ReadFile(fmt.Sprintf("/proc/%d/smaps_rollup", pid))
		if err != nil {
			continue
		}
		for _, line := range strings.Split(string(text), "\n") {
			fields := strings.Fields(line)
			if len(fields) < 2 {
				continue
			}
			value, _ := strconv.Atoi(fields[1])
			switch fields[0] {
			case "Pss:":
				total += value
			case "Private_Clean:", "Private_Dirty:":
				private += value
			}
		}
	}
	return total, private
}

// cpu is the processor time of this process and the workers below it. A
// native worker's finished children are counted by the kernel.
func cpu() time.Duration {
	var own syscall.Rusage
	_ = syscall.Getrusage(syscall.RUSAGE_SELF, &own)
	total := time.Duration(own.Utime.Nano() + own.Stime.Nano())
	for _, pid := range children() {
		text, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
		if err != nil {
			continue
		}
		fields := strings.Fields(string(text[strings.LastIndexByte(string(text), ')')+2:]))
		for _, at := range []int{11, 12, 13, 14} {
			ticks, _ := strconv.Atoi(fields[at])
			total += time.Duration(ticks) * 10 * time.Millisecond
		}
	}
	return total
}

func main() {
	if jsworker.IsWorker() {
		os.Exit(jsworker.Serve(os.Stdin, os.Stdout))
	}
	flag.Parse()
	names := strings.Split(*engines, ",")
	if slices.Contains(names, "node") {
		var err error
		nodeFound, err = jsworker.FindNode(context.Background(), "")
		must(err)
	}
	var chosen []scenario
	for _, s := range scenarios() {
		if *only == "" || slices.Contains(strings.Split(*only, ","), s.name) {
			chosen = append(chosen, s)
		}
	}
	_ = pyrun.Fresh
	switch *suite {
	case "check":
		check(names, chosen)
	case "latency":
		latency(names, chosen)
	case "throughput":
		throughput(names, chosen)
	case "memory":
		memory(names, chosen)
	case "start":
		start(names)
	case "neighbour":
		neighbour(names)
	case "probe":
		probe(names)
	case "leak":
		leak(names, chosen)
	}
}

func check(names []string, chosen []scenario) {
	pools := map[string]*jsworker.Pool{}
	for _, name := range names {
		pools[name] = pool(name, 1)
		defer pools[name].Close()
	}
	wrong := 0
	for _, s := range chosen {
		var want any
		for at, name := range names {
			result, err := s.run(pools[name], name)
			if err != nil {
				fmt.Println(s.name, name, "FAILED", err)
				wrong++
				continue
			}
			var got []map[string]any
			for _, item := range result.Items {
				got = append(got, item.JSON)
			}
			text, _ := json.Marshal(got)
			var plain any
			_ = json.Unmarshal(text, &plain)
			if at == 0 {
				want = plain
				fmt.Println(s.name, len(text), "bytes", string(text[:min(len(text), 160)]))
			} else if !reflect.DeepEqual(plain, want) {
				wrong++
				fmt.Println(s.name, name, "DIFFERS", string(text[:min(len(text), 300)]))
			}
		}
	}
	fmt.Println("wrong:", wrong)
}

func latency(names []string, chosen []scenario) {
	pools := map[string]*jsworker.Pool{}
	for _, name := range names {
		pools[name] = pool(name, 1)
		defer pools[name].Close()
	}
	for _, s := range chosen {
		for round := range *rounds {
			for at := range names {
				name := names[(at+round)%len(names)]
				for range 2 {
					_, err := s.run(pools[name], name)
					must(err)
				}
				runtime.GC()
				var took []float64
				before, began := cpu(), time.Now()
				for time.Since(began) < *budget || len(took) < 3 {
					at := time.Now()
					_, err := s.run(pools[name], name)
					must(err)
					took = append(took, float64(time.Since(at).Microseconds())/1000)
				}
				used := cpu() - before
				emit(map[string]any{"suite": "latency", "scenario": s.name, "engine": name, "round": round, "ms": took, "cpu_ms_per_run": float64(used.Microseconds()) / 1000 / float64(len(took))})
			}
		}
	}
}

func throughput(names []string, chosen []scenario) {
	for round := range *rounds {
		for at := range names {
			name := names[(at+round)%len(names)]
			for _, workers := range []int{1, *parallel} {
				p := pool(name, workers)
				for _, s := range chosen {
					var done atomic.Int64
					drive := func(length time.Duration) time.Duration {
						var group sync.WaitGroup
						began := time.Now()
						for range workers {
							group.Go(func() {
								for time.Since(began) < length {
									_, err := s.run(p, name)
									must(err)
									done.Add(1)
								}
							})
						}
						group.Wait()
						return time.Since(began)
					}
					drive(300 * time.Millisecond)
					done.Store(0)
					before := cpu()
					took := drive(*budget)
					used := cpu() - before
					total, private := pss(children())
					emit(map[string]any{"suite": "throughput", "scenario": s.name, "engine": name, "round": round, "workers": workers,
						"runs_per_second": float64(done.Load()) / took.Seconds(), "cpu_ms_per_run": float64(used.Microseconds()) / 1000 / float64(done.Load()),
						"workers_pss_kb": total, "workers_private_kb": private})
				}
				p.Close()
				time.Sleep(50 * time.Millisecond)
			}
		}
	}
}

// memory samples the workers' memory while one scenario runs again and again.
func memory(names []string, chosen []scenario) {
	for _, s := range chosen {
		for _, name := range names {
			p := pool(name, 1)
			_, err := s.run(p, name)
			must(err)
			first, _ := pss(children())
			var peak atomic.Int64
			stop := make(chan struct{})
			var group sync.WaitGroup
			group.Go(func() {
				for {
					total, _ := pss(children())
					peak.Store(max(peak.Load(), int64(total)))
					select {
					case <-stop:
						return
					case <-time.After(2 * time.Millisecond):
					}
				}
			})
			for range 30 {
				_, err := s.run(p, name)
				must(err)
			}
			close(stop)
			group.Wait()
			idle, private := pss(children())
			emit(map[string]any{"suite": "memory", "scenario": s.name, "engine": name, "after_first_kb": first, "peak_kb": peak.Load(), "idle_kb": idle, "idle_private_kb": private})
			p.Close()
			time.Sleep(30 * time.Millisecond)
		}
	}
}

// start times the first job of a new worker, which includes starting it, and the second.
func start(names []string) {
	s := scenarios()[0]
	for round := range *rounds {
		for _, name := range names {
			p := pool(name, 1)
			at := time.Now()
			_, err := s.run(p, name)
			must(err)
			first := time.Since(at)
			at = time.Now()
			_, err = s.run(p, name)
			must(err)
			second := time.Since(at)
			emit(map[string]any{"suite": "start", "engine": name, "round": round, "first_ms": float64(first.Microseconds()) / 1000, "second_ms": float64(second.Microseconds()) / 1000})
			p.Close()
		}
	}
}

// leak follows one worker over many runs of everything.
func leak(names []string, chosen []scenario) {
	for _, name := range names {
		p := pool(name, 1)
		runs := 0
		for lap := range *rounds {
			for _, s := range chosen {
				_, err := s.run(p, name)
				must(err)
				runs++
			}
			if lap%5 == 0 || lap == *rounds-1 {
				total, private := pss(children())
				files, _ := filepath.Glob(fmt.Sprintf("/proc/%d/fd/*", children()[0]))
				emit(map[string]any{"suite": "leak", "engine": name, "runs": runs, "pss_kb": total, "private_kb": private, "fds": len(files), "processes": len(children())})
			}
		}
		p.Close()
		time.Sleep(50 * time.Millisecond)
	}
}

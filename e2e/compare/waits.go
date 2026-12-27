package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/kilaslab/kilas-flow/internal/ai/openaitest"
)

// The suites slow and agents measure runs that mostly wait for somebody else,
// many of them at once, with the settings both products are shipped with. A
// product that gives a waiting run one of a few places stands still there, and
// no measurement of runs per second shows it.
const (
	slowSuite   = "slow"
	agentsSuite = "agents"
)

// WaitPlan is the size of both suites.
type WaitPlan struct {
	SlowRuns   int
	SlowDelay  time.Duration // the shortest call; the longest takes a third more
	SmallRate  int           // small webhooks a second beside the slow runs
	Chats      int
	ModelDelay time.Duration
}

func (plan WaitPlan) longest() time.Duration { return plan.SlowDelay + plan.SlowDelay/3 }

// slowAnswer is what the slow service answers for an ID, so that a run given
// another run's answer is noticed.
func slowAnswer(id int) int { return id*7 + 3 }

// slowService answers after the time the caller asks for, and is told by each
// run at its end what it had in hand. That counts the runs which finished after
// their own caller was sent away, on SQLite too.
type slowService struct {
	mu       sync.Mutex
	finished map[int]time.Time
	wrong    int
}

func (s *slowService) call(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.URL.Query().Get("id"))
	ms, msErr := strconv.Atoi(r.URL.Query().Get("ms"))
	if errors.Join(err, msErr) != nil {
		http.Error(w, "id and ms are numbers", http.StatusBadRequest)
		return
	}
	select {
	case <-time.After(time.Duration(ms) * time.Millisecond):
	case <-r.Context().Done():
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = fmt.Fprintf(w, `{"id":%d,"answer":%d}`, id, slowAnswer(id))
}

func (s *slowService) finish(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.URL.Query().Get("id"))
	answer, answerErr := strconv.Atoi(r.URL.Query().Get("answer"))
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, twice := s.finished[id]; twice || errors.Join(err, answerErr) != nil || answer != slowAnswer(id) {
		s.wrong++
	} else {
		s.finished[id] = time.Now()
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write([]byte(`{"ok":true}`))
}

func (s *slowService) reset() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.finished, s.wrong = map[int]time.Time{}, 0
}

// progress is how many runs finished right, when the last of them did, and how
// many ended with something else.
func (s *slowService) progress() (finished int, last time.Time, wrong int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, at := range s.finished {
		if at.After(last) {
			last = at
		}
	}
	return len(s.finished), last, s.wrong
}

// The model asks for the calculator once and then repeats what it said, so the
// right answer needs both calls and the tool's result between them.
var (
	chatNumber = regexp.MustCompile(`chat (\d+)`)
	number     = regexp.MustCompile(`\d+`)
)

// noTest stands in for the test the model server reports to; agents reads what
// it refused instead.
type noTest struct{}

func (noTest) Helper()               {}
func (noTest) Cleanup(func())        {}
func (noTest) Errorf(string, ...any) {}

func chatAnswer(chat int, result string) string { return fmt.Sprintf("chat %d: %s", chat, result) }

func answerChat(request openaitest.Request, delay time.Duration) openaitest.Reply {
	chat := ""
	for _, message := range request.Messages {
		if match := chatNumber.FindStringSubmatch(message.Text()); message.Role == "user" && match != nil {
			chat = match[1]
		}
	}
	id, err := strconv.Atoi(chat)
	if err != nil || len(request.Tools) != 1 {
		return openaitest.Fail(http.StatusBadRequest, "the stub wants one tool and a prompt that names the chat")
	}
	if results := request.Results(); len(results) > 0 {
		reply := openaitest.Text(chatAnswer(id, number.FindString(results[0])))
		reply.Delay = delay
		return reply
	}
	// The two products name the calculator's one argument differently.
	argument := ""
	properties, _ := request.Tools[0].Function.Parameters["properties"].(map[string]any)
	for name := range properties {
		argument = name
	}
	arguments, _ := json.Marshal(map[string]string{argument: fmt.Sprintf("%d * 7 + 3", id)})
	reply := openaitest.Calls(openaitest.Call{Name: request.Tools[0].Function.Name, Arguments: string(arguments)})
	reply.Delay = delay
	return reply
}

func slowWorkload() Workload {
	call := func(id, name string, x int, url string) map[string]any {
		return exportNode(id, name, "n8n-nodes-base.httpRequest", 4.2, x, parameters{"method": "GET", "url": url, "options": parameters{}})
	}
	return Workload{
		Key: "slow", Title: "HTTP call that takes 15 to 20 s",
		Why: "runs that hold on to whatever a waiting run costs",
		Document: func(stub string) map[string]any {
			return document("slow", []any{
				webhook("slow"),
				call("call", "Call", 200, "="+stub+"/slow?id={{ $json.body.id }}&ms={{ $json.body.ms }}"),
				set("set", "Set", 400, true, assignment{"done", "string", "yes"}), respond("firstIncomingItem"),
				call("finish", "Finish", 2200, "="+stub+"/finish?id={{ $json.id }}&answer={{ $json.answer }}"),
			}, chain("Webhook", "Call", "Set", "Respond", "Finish"))
		},
		Payload: map[string]any{"id": 0, "ms": 0}, Expect: map[string]any{"id": 0, "answer": slowAnswer(0), "done": "yes"},
	}
}

func agentWorkload() Workload {
	model := exportNode("model", "Model", "@n8n/n8n-nodes-langchain.lmChatOpenAi", 1.2, 200, parameters{
		"model": parameters{"__rl": true, "mode": "id", "value": "stub-model"}, "options": parameters{},
	})
	return Workload{
		Key: "agent", Title: "AI agent, two model calls and a tool",
		Why: "a chat run, which is all waiting for the model",
		Document: func(string) map[string]any {
			connections := chain("Webhook", "Agent", "Set", "Respond")
			for name, kind := range map[string]string{"Model": "ai_languageModel", "Calculator": "ai_tool"} {
				connections[name] = map[string]any{kind: []any{[]any{map[string]any{"node": "Agent", "type": kind, "index": 0}}}}
			}
			return document("agent", []any{
				webhook("agent"),
				exportNode("agent", "Agent", "@n8n/n8n-nodes-langchain.agent", 2.2, 200, parameters{
					"promptType": "define", "text": "={{ $json.body.prompt }}", "options": parameters{},
				}),
				model, exportNode("calculator", "Calculator", "@n8n/n8n-nodes-langchain.toolCalculator", 1, 400, parameters{}),
				set("set", "Set", 600, false, assignment{"output", "string", "={{ $json.output }}"}), respond("firstIncomingItem"),
			}, connections)
		},
		Credential: &Credential{Node: "Model", Type: "openAiApi", Fields: func(stub string) map[string]string {
			return map[string]string{"apiKey": "not-a-real-key", "url": stub + "/v1"}
		}},
		Payload: map[string]any{"prompt": "chat 0"}, Expect: map[string]any{"output": chatAnswer(0, strconv.Itoa(slowAnswer(0)))},
	}
}

// shot is one request and the answer only it may get.
type shot struct {
	payload []byte
	check   *checker
}

func newShot(payload, expect any) (shot, error) {
	body, check, err := request(Workload{Payload: payload, Expect: expect})
	return shot{body, check}, err
}

func slowShots(runs int, shortest, longest time.Duration) ([]shot, error) {
	shots := make([]shot, runs)
	for id := range shots {
		delay := shortest + (longest-shortest)*time.Duration(id)/time.Duration(max(runs-1, 1))
		var err error
		if shots[id], err = newShot(map[string]any{"id": id, "ms": delay.Milliseconds()},
			map[string]any{"id": id, "answer": slowAnswer(id), "done": "yes"}); err != nil {
			return nil, err
		}
	}
	return shots, nil
}

func chatShots(chats int) ([]shot, error) {
	shots := make([]shot, chats)
	for id := range shots {
		var err error
		if shots[id], err = newShot(map[string]any{"prompt": fmt.Sprintf("chat %d", id)},
			map[string]any{"output": chatAnswer(id, strconv.Itoa(slowAnswer(id)))}); err != nil {
			return nil, err
		}
	}
	return shots, nil
}

// tally collects answers that arrive from many requests at once.
type tally struct {
	mu       sync.Mutex
	samples  []float64
	failures map[string]int
}

func (t *tally) add(began time.Time, err error) {
	elapsed := float64(time.Since(began).Microseconds()) / 1000
	t.mu.Lock()
	defer t.mu.Unlock()
	if err == nil {
		t.samples = append(t.samples, elapsed)
		return
	}
	if t.failures == nil {
		t.failures = map[string]int{}
	}
	message := err.Error()
	t.failures[message[:min(len(message), 160)]]++
}

// Burst sends every shot at once and waits, up to patience, for all answers.
func Burst(ctx context.Context, url string, shots []shot, patience time.Duration) LoadResult {
	client := newClient(len(shots))
	client.Timeout = patience
	defer client.CloseIdleConnections()
	var answers tally
	var wg sync.WaitGroup
	started := time.Now()
	for _, one := range shots {
		wg.Go(func() {
			began := time.Now()
			answers.add(began, deliver(ctx, client, url, one.payload, one.check))
		})
	}
	wg.Wait()
	return summary(len(shots), time.Since(started), answers.samples, answers.failures)
}

// Steady sends rate requests a second until stop closes, whether or not the
// ones before were answered, and waits for the answers still open. Callers of
// a webhook do not slow down because the server does.
func Steady(ctx context.Context, url string, one shot, rate int, stop <-chan struct{}) LoadResult {
	client := newClient(rate)
	defer client.CloseIdleConnections()
	var answers tally
	var wg sync.WaitGroup
	started := time.Now()
	ticker := time.NewTicker(time.Second / time.Duration(rate))
	defer ticker.Stop()
	for sending := true; sending; {
		select {
		case <-stop:
			sending = false
		case <-ctx.Done():
			sending = false
		case <-ticker.C:
			wg.Go(func() {
				began := time.Now()
				answers.add(began, deliver(ctx, client, url, one.payload, one.check))
			})
		}
	}
	elapsed := time.Since(started)
	wg.Wait()
	return summary(0, elapsed, answers.samples, answers.failures)
}

// waitMeasure runs one of the two suites on a running engine.
func (s *session) waitMeasure(suite string, plan WaitPlan, engine *Engine, round int) {
	var err error
	if suite == slowSuite {
		err = s.slow(plan, engine, round)
	} else {
		err = s.agents(plan, engine, round)
	}
	if err != nil {
		s.fail(suite, engine.Kind, round, "", err)
	}
}

func (s *session) analyze(engine *Engine) error {
	if s.database != "postgres" {
		return nil
	}
	_, err := query(s.ctx, engine.dbName, "ANALYZE")
	return err
}

// warmed is an answer count to settle against: what the warm-up left behind.
type warmed struct{ sent, failed int }

func (s *session) warmUp(engine *Engine, workload Workload, shots []shot) (warmed, error) {
	if err := engine.Install(s.ctx, workload, s.progress); err != nil {
		return warmed{}, err
	}
	var count warmed
	var errs map[string]int
	for deadline := time.Now().Add(s.warm); time.Now().Before(deadline) && s.ctx.Err() == nil; {
		result := Burst(s.ctx, engine.urls[workload.Key], shots, time.Minute)
		count.sent, count.failed = count.sent+result.Completed, count.failed+result.failures()
		// A webhook may not be registered yet the moment after its activation.
		errs = result.Errors
		time.Sleep(100 * time.Millisecond)
	}
	if count.sent == 0 {
		return count, fmt.Errorf("%s: no correct answer while warming up: %v", workload.Key, errs)
	}
	_, _, err := engine.Settle(s.ctx, workload.Key, count.sent, count.failed)
	return count, err
}

// settle fills in what the engine stored, unless it is no longer there to ask.
func (s *session) settle(engine *Engine, record *Record, before warmed) {
	record.Sent = before.sent + record.Completed
	err := engine.dead()
	if err == nil {
		record.Saved, record.SavedOther, err = engine.Settle(s.ctx, record.Workload, record.Sent, before.failed+record.failures())
	}
	if err := errors.Join(err, s.ctx.Err()); err != nil {
		record.Failure = err.Error()
	}
}

func (s *session) slow(plan WaitPlan, engine *Engine, round int) error {
	small, slow := Workloads()[0], slowWorkload()
	one, err := newShot(small.Payload, small.Expect)
	if err != nil {
		return err
	}
	quick, err := slowShots(4, 0, 0)
	if err != nil {
		return err
	}
	smallBefore, err := s.warmUp(engine, small, slices.Repeat([]shot{one}, 4))
	if err != nil {
		return err
	}
	slowBefore, err := s.warmUp(engine, slow, quick)
	if err != nil {
		return err
	}
	if err := s.analyze(engine); err != nil {
		return err
	}
	shots, err := slowShots(plan.SlowRuns, plan.SlowDelay, plan.longest())
	if err != nil {
		return err
	}
	service := s.options.slow
	service.reset()
	stolenBefore, stopPeak := stolen(), engine.usage.peakMemory()

	stop, steady := make(chan struct{}), make(chan LoadResult, 1)
	go func() { steady <- Steady(s.ctx, engine.urls[small.Key], one, plan.SmallRate, stop) }()
	time.Sleep(3 * time.Second)
	began := time.Now()
	callers, hangUp := context.WithCancel(s.ctx)
	defer hangUp()
	burst := make(chan LoadResult, 1)
	go func() { burst <- Burst(callers, engine.urls[slow.Key], shots, time.Hour) }()

	// Over when every run has finished, or none has for longer than a call and
	// its retry could take.
	finished, last, wrong := 0, began, 0
	for finished < plan.SlowRuns && s.ctx.Err() == nil && engine.dead() == nil {
		time.Sleep(250 * time.Millisecond)
		if count, at, bad := service.progress(); count > finished || bad > wrong {
			finished, last, wrong = count, at, bad
		} else if time.Since(last) > 2*plan.longest()+30*time.Second {
			break
		}
	}
	// A caller whose run was lost would wait for good.
	giveUp := time.AfterFunc(10*time.Second, hangUp)
	answers := <-burst
	giveUp.Stop()
	close(stop)
	smallAnswers := <-steady
	peak, lost := stopPeak(), stolen()-stolenBefore

	base := Record{Suite: slowSuite, Engine: engine.Kind, Database: s.database, Round: round, Progress: s.progress, PeakMiB: peak, StolenSeconds: lost}
	record := base
	record.Workload, record.LoadResult, record.Finished, record.FinishedWrong = slow.Key, &answers, finished, wrong
	if finished > 0 {
		record.LastSeconds = last.Sub(began).Seconds()
	}
	s.settle(engine, &record, slowBefore)
	s.write(record)
	record = base
	record.Workload, record.LoadResult, record.Rate = small.Key, &smallAnswers, plan.SmallRate
	s.settle(engine, &record, smallBefore)
	s.write(record)
	return nil
}

func (s *session) agents(plan WaitPlan, engine *Engine, round int) error {
	workload := agentWorkload()
	shots, err := chatShots(plan.Chats)
	if err != nil {
		return err
	}
	before, err := s.warmUp(engine, workload, shots[:min(4, len(shots))])
	if err != nil {
		return err
	}
	if err := s.analyze(engine); err != nil {
		return err
	}
	stolenBefore, stopPeak := stolen(), engine.usage.peakMemory()
	answers := Burst(s.ctx, engine.urls[workload.Key], shots, 5*time.Minute)
	record := Record{
		Suite: agentsSuite, Engine: engine.Kind, Database: s.database, Round: round, Progress: s.progress,
		Workload: workload.Key, LoadResult: &answers, PeakMiB: stopPeak(), StolenSeconds: stolen() - stolenBefore,
	}
	s.settle(engine, &record, before)
	if refused := s.options.model.Refused(); len(refused) > 0 {
		record.Failure += fmt.Sprintf(" the model refused %d requests, the first because of: %s", len(refused), refused[0])
	}
	s.write(record)
	return nil
}

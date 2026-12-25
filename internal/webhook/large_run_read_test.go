package webhook_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/humatest"

	"github.com/kilaslab/kilas-flow/internal/api/handlers"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/repository"
)

// wholeReader is the service without its way to read a run by the piece, so
// the API makes the answer in memory, as it does for a small run.
type wholeReader struct{ *engine.Service }

func (wholeReader) DataTotal() {}

// readInstead does something else when the piece the test names is read.
type readInstead struct {
	*engine.Service
	text repository.RunData
	do   func() error
}

func (reader readInstead) LoadData(ctx context.Context, tenant repository.TenantScope, executionID, nodeRunID string, text repository.RunData, size int64) ([]byte, func(), error) {
	if text == reader.text {
		if err := reader.do(); err != nil {
			return nil, nil, err
		}
	}
	return reader.Service.LoadData(ctx, tenant, executionID, nodeRunID, text, size)
}

// quietLog is for requests whose answers are megabytes, which humatest prints.
type quietLog struct{}

func (quietLog) Helper()             {}
func (quietLog) Log(...any)          {}
func (quietLog) Logf(string, ...any) {}

func (site fileSite) executionsAPI(t *testing.T, controller handlers.ExecutionController) humatest.TestAPI {
	t.Helper()
	_, api := humatest.New(quietLog{}, huma.DefaultConfig("test", "0"))
	handlers.NewExecutions(controller, site.executions, site.broker, fixedTenant{site.tenant}, site.registry).WithBinaries(site.files).Register(api)
	return api
}

// filler is JSON of about so many bytes, with what an encoder may change: the
// characters it escapes, large numbers, spaces, and a secret to take out.
func filler(size int) string {
	words := []string{`"<b>&amp;</b>"`, `"baris\u2028baru"`, "\"\u2028\u2029\"", `"naïve \ud83d\ude00 😀"`, `12345678901234567890`, `1.50`, `-0`, `1e400`, `"\u003c\/"`, `{"password":"hunter2","a":null}`, `{"b":1,"a":2}`, `[ ]`, `"nodeRuns\":[]"`}
	var text strings.Builder
	text.WriteString("{ \"rows\" : [ 0")
	for text.Len() < size {
		text.WriteString(" ,\n " + words[rand.IntN(len(words))])
	}
	text.WriteString(" ] }")
	return text.String()
}

// storeRun writes a finished run as it stands in the database. Each step is
// the length of its input, output, response, console and AI log.
func (site fileSite) storeRun(t *testing.T, status execution.Status, input, output int, steps [][5]int) string {
	t.Helper()
	stored, _ := site.activateChat(t, nil)
	record, err := site.executions.Create(context.Background(), site.tenant, execution.Record{
		WorkflowID: stored.ID, WorkflowVersionID: stored.LatestVersion.ID, Status: execution.StatusRunning, Trigger: execution.TriggerManual,
		Input: json.RawMessage(`{}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	set := func(table, where string, values map[string]any) {
		t.Helper()
		if err := site.db.Table(table).Where(where).Updates(values).Error; err != nil {
			t.Fatal(err)
		}
	}
	mine := "id = '" + record.ID + "'"
	set("executions", mine, map[string]any{"lease_owner": "test"})
	runs := make([]execution.NodeRun, 0, len(steps))
	for index := range steps {
		runs = append(runs, execution.NodeRun{
			ExecutionID: record.ID, LeaseOwner: "test", NodeID: fmt.Sprintf("step-%d", index), Attempt: 1, Sequence: index + 1,
			Status: execution.StatusSucceeded, Input: json.RawMessage(`{}`), Output: json.RawMessage(`{}`),
			StartedAt: time.Now(), FinishedAt: new(time.Now()),
		})
	}
	created, err := site.executions.CreateNodeRuns(context.Background(), site.tenant, runs)
	if err != nil {
		t.Fatal(err)
	}
	for index, step := range steps {
		values := map[string]any{"error": []byte(`{"message":"Bearer abcdefghijklmnop"}`)}
		for column, name := range []string{"input", "output", "response", "console"} {
			if step[column] > 0 {
				values[name] = []byte(filler(step[column]))
			}
		}
		if step[4] > 0 {
			values["ai_log"] = []byte(`{"calls":[{"messages":"` + strings.Repeat("m", step[4]) + `"}],"dropped":2}`)
		}
		set("execution_node_runs", "id = '"+created[index].ID+"'", values)
	}
	values := map[string]any{"status": string(status), "finished_at": time.Now(), "lease_owner": nil}
	if input > 0 {
		values["input"] = []byte(filler(input))
	}
	if output > 0 {
		values["output"] = []byte(filler(output))
	}
	set("executions", mine, values)
	return record.ID
}

func manySteps(count int, step [5]int) [][5]int {
	return slices.Repeat([][5]int{step}, count)
}

// The answer for a run with much data is written by the piece, and is the same
// to the byte.
func TestTheAnswerForALargeRunIsTheSame(t *testing.T) {
	const mb = 1 << 20
	eachFileSite(t, func(t *testing.T, site fileSite) {
		whole := site.executionsAPI(t, wholeReader{site.runtime})
		for name, run := range map[string]struct {
			input, output int
			steps         [][5]int
		}{
			"small":                {10, 10, manySteps(2, [5]int{20, 20, 20, 20, 20})},
			"just large":           {mb / 2, mb / 2, manySteps(3, [5]int{100, 0, 0, 0, 0})},
			"no steps":             {3 * mb, 0, nil},
			"large texts":          {2 * mb, 3 * mb, [][5]int{{mb, 2 * mb, 0, 0, 0}, {2 * mb, 10, mb, 50, 0}, {10, 10, 0, 0, 0}, {10, mb, 10, 10, 10}}},
			"many steps":           {0, 0, manySteps(1200, [5]int{1000, 1500, 0, 0, 0})},
			"steps of all lengths": {10, 10, [][5]int{{mb * 6 / 10, 1, 1, 1, 1}, {mb * 4 / 10, mb * 4 / 10, mb * 4 / 10, 0, 0}, {1, 1, 0, mb * 7 / 10, 0}, {0, 0, 0, 0, mb * 7 / 10}, {mb * 6 / 10, 1, 0, 0, 0}, {mb * 6 / 10, 1, 0, 0, 0}}},
		} {
			t.Run(name, func(t *testing.T) {
				id := site.storeRun(t, execution.StatusSucceeded, run.input, run.output, run.steps)
				want, got := whole.Get("/executions/"+id), site.executionsAPI(t, site.runtime).Get("/executions/"+id)
				if want.Code != http.StatusOK || got.Code != http.StatusOK {
					t.Fatalf("answers = %d, %d (%.300s)", want.Code, got.Code, got.Body)
				}
				sameAnswer(t, want, got)
				if strings.Contains(got.Body.String(), "hunter2") {
					t.Error("the answer has a secret")
				}
				limited := site.executionsAPI(t, site.runtime).Get("/executions/" + id + "?maxDataBytes=1000000000")
				sameAnswer(t, want, limited)
				outline, large := whole.Get("/executions/"+id+"?data=false"), site.executionsAPI(t, site.runtime).Get("/executions/"+id+"?data=false&maxDataBytes=1")
				if outline.Code != http.StatusOK || outline.Body.Len() >= want.Body.Len() {
					t.Errorf("the run without its data = %d with %d bytes", outline.Code, outline.Body.Len())
				}
				sameAnswer(t, outline, large)
				sizes, err := site.executions.DataSizes(context.Background(), site.tenant, id)
				if total, totalErr := site.executions.DataTotal(context.Background(), site.tenant, id); err != nil || totalErr != nil || total != sizes.Total() || total == 0 {
					t.Errorf("DataTotal() = %d, %v, want %d, %v", total, totalErr, sizes.Total(), err)
				}
			})
		}
	})
}

func sameAnswer(t *testing.T, want, got *httptest.ResponseRecorder) {
	t.Helper()
	one, other := want.Body.Bytes(), got.Body.Bytes()
	if !bytes.Equal(one, other) {
		at := 0
		for at < min(len(one), len(other)) && one[at] == other[at] {
			at++
		}
		from := max(0, at-80)
		t.Fatalf("the answers (%d and %d bytes) differ from byte %d:\n%.200s\n%.200s", len(one), len(other), at, one[from:], other[from:])
	}
	for _, header := range []string{"Content-Type", "Link"} {
		if !slices.Equal(want.Header().Values(header), got.Header().Values(header)) {
			t.Errorf("%s = %q, want %q", header, got.Header().Values(header), want.Header().Values(header))
		}
	}
}

// maxDataBytes leaves the largest texts out, says how large they are, and
// keeps everything else.
func TestALargeRunIsAnsweredWithoutItsLargestData(t *testing.T) {
	eachFileSite(t, func(t *testing.T, site fileSite) {
		id := site.storeRun(t, execution.StatusSucceeded, 300_000, 100, [][5]int{{100, 900_000, 0, 0, 0}, {900_000, 200, 50, 60, 0}, {200, 70_000, 0, 80_000, 0}})
		read := func(query string) (resource handlers.ExecutionResource, length int) {
			t.Helper()
			answer := site.executionsAPI(t, site.runtime).Get("/executions/" + id + query)
			if answer.Code != http.StatusOK {
				t.Fatalf("%s = %d %.300s", query, answer.Code, answer.Body)
			}
			if err := json.Unmarshal(answer.Body.Bytes(), &resource); err != nil {
				t.Fatal(err)
			}
			return resource, answer.Body.Len()
		}
		all, _ := read("")
		if all.Omitted != nil || all.NodeRuns[0].Omitted != nil {
			t.Error("the whole run says that something is missing")
		}
		some, length := read("?maxDataBytes=160000")
		if length > 170_000 {
			t.Errorf("the answer has %d bytes, 160000 were asked for", length)
		}
		if some.Omitted == nil || some.Omitted.Input < 300_000 || some.Omitted.Output != 0 || some.Input != nil || string(some.Output) != string(all.Output) {
			t.Errorf("the execution = %v, %.50q, %q, want %q", some.Omitted, some.Input, some.Output, all.Output)
		}
		first, second, third := some.NodeRuns[0], some.NodeRuns[1], some.NodeRuns[2]
		if first.Omitted == nil || first.Omitted.Output < 900_000 || first.Omitted.Input != 0 || first.Output != nil || string(first.Input) != string(all.NodeRuns[0].Input) {
			t.Errorf("the first step = %+v, %.50s, %.50s", first.Omitted, first.Input, first.Output)
		}
		if second.Omitted == nil || second.Omitted.Input < 900_000 || string(second.Console) != string(all.NodeRuns[1].Console) || string(second.Response) != string(all.NodeRuns[1].Response) {
			t.Errorf("the second step = %+v, %.50s", second.Omitted, second.Console)
		}
		if third.Omitted != nil || string(third.Output) != string(all.NodeRuns[2].Output) || string(third.Console) != string(all.NodeRuns[2].Console) {
			t.Errorf("the third step = %+v, want it whole", third.Omitted)
		}
		less, _ := read("?maxDataBytes=0")
		if step := less.NodeRuns[2]; step.Omitted == nil || step.Omitted.Console < 80_000 || step.Console != nil || step.Error == nil {
			t.Errorf("a step of a run without data = %+v, %.50s, %s", step.Omitted, step.Console, step.Error)
		}
		for _, wrong := range []string{"-1", "many", "99999999999999999999"} {
			if answer := site.executionsAPI(t, site.runtime).Get("/executions/" + id + "?maxDataBytes=" + wrong); answer.Code != http.StatusUnprocessableEntity {
				t.Errorf("maxDataBytes=%s = %d, want 422", wrong, answer.Code)
			}
		}
	})
}

// An error on the way is the answer. Nothing of the run is sent before.
func TestALargeRunThatCannotBeReadIsNoAnswer(t *testing.T) {
	eachFileSite(t, func(t *testing.T, site fileSite) {
		id := site.storeRun(t, execution.StatusSucceeded, 0, 0, [][5]int{{10, 6 << 20, 0, 0, 0}, {10, 10, 1 << 20, 0, 0}})
		for name, test := range map[string]struct {
			err  error
			want int
		}{
			"too large": {engine.ErrRunTooLarge, http.StatusInsufficientStorage},
			"no room":   {engine.ErrRunReadBusy, http.StatusServiceUnavailable},
			"broken":    {errors.New("disk I/O error"), http.StatusInternalServerError},
			"deleted":   {repository.ErrNotFound, http.StatusNotFound},
		} {
			failing := site.executionsAPI(t, readInstead{Service: site.runtime, text: repository.RunResponse, do: func() error { return test.err }})
			answer := failing.Get("/executions/" + id)
			var problem struct {
				Status int    `json:"status"`
				Detail string `json:"detail"`
			}
			if err := json.Unmarshal(answer.Body.Bytes(), &problem); err != nil || answer.Code != test.want || problem.Status != test.want || answer.Body.Len() > 2000 {
				t.Errorf("%s: %d %.300s, want %d and only a problem", name, answer.Code, answer.Body, test.want)
			}
			if strings.Contains(problem.Detail, "disk I/O") {
				t.Errorf("%s: the answer says %q", name, problem.Detail)
			}
		}
	})
}

// A run that goes back to the queue loses its steps while it is read. It is still
// there, so it is read again. One that is gone, or goes back time and again, is not.
func TestALargeRunThatStartsOverIsReadAgain(t *testing.T) {
	for name, test := range map[string]struct {
		times   int
		deleted bool
		want    int
	}{
		"once": {1, false, http.StatusOK}, "twice": {2, false, http.StatusOK},
		"time and again": {100, false, http.StatusNotFound}, "deleted": {1, true, http.StatusNotFound},
	} {
		t.Run(name, func(t *testing.T) {
			eachFileSite(t, func(t *testing.T, site fileSite) {
				id := site.storeRun(t, execution.StatusRunning, 100, 0, [][5]int{{10, 10, 0, 0, 0}, {10, 3 << 20, 0, 0, 0}})
				step := func(sequence int) {
					created, err := site.executions.CreateNodeRuns(t.Context(), site.tenant, []execution.NodeRun{{
						ExecutionID: id, LeaseOwner: "test", NodeID: "again", Attempt: 1, Sequence: sequence, Status: execution.StatusSucceeded,
						Input: json.RawMessage(`{}`), Output: json.RawMessage(filler(1 << 20)), StartedAt: time.Now(), FinishedAt: new(time.Now()),
					}})
					if err != nil || len(created) != 1 {
						t.Fatal(err)
					}
				}
				begin := func() {
					if err := site.db.Table("executions").Where("id = ?", id).Updates(map[string]any{"status": string(execution.StatusRunning), "lease_owner": "test"}).Error; err != nil {
						t.Fatal(err)
					}
				}
				begin()
				reads := 0
				answer := site.executionsAPI(t, readInstead{Service: site.runtime, text: repository.RunOutput, do: func() error {
					if reads++; reads > test.times {
						return nil
					}
					if test.deleted {
						return errors.Join(
							site.db.Exec("DELETE FROM execution_node_runs WHERE execution_id = ?", id).Error,
							site.db.Exec("DELETE FROM executions WHERE id = ?", id).Error)
					}
					back, err := site.executions.PutBack(t.Context(), site.tenant, execution.Record{ID: id, LeaseOwner: "test"})
					if err != nil || !back {
						t.Errorf("PutBack() = %v, %v", back, err)
					}
					begin()
					step(1)
					return nil
				}}).Get("/executions/" + id)
				if answer.Code != test.want {
					t.Fatalf("the answer = %d %.300s, want %d", answer.Code, answer.Body, test.want)
				}
				if test.want == http.StatusOK {
					sameAnswer(t, site.executionsAPI(t, wholeReader{site.runtime}).Get("/executions/"+id), answer)
				} else if reads > 3 || answer.Body.Len() > 2000 {
					t.Errorf("%d reads, and an answer of %d bytes", reads, answer.Body.Len())
				}
			})
		})
	}
}

// A tenant may have some large answers on their way at once, not any number.
func TestLargeAnswersAreCounted(t *testing.T) {
	eachFileSite(t, func(t *testing.T, site fileSite) {
		id := site.storeRun(t, execution.StatusSucceeded, 0, 2<<20, nil)
		reached, release := make(chan struct{}, 20), make(chan struct{})
		api := site.executionsAPI(t, readInstead{Service: site.runtime, text: repository.RunOutput, do: func() error {
			reached <- struct{}{}
			<-release
			return nil
		}})
		answers := make(chan int, 8)
		for range 8 {
			go func() { answers <- api.Get("/executions/" + id).Code }()
		}
		for range 8 {
			<-reached
		}
		if code := api.Get("/executions/" + id).Code; code != http.StatusTooManyRequests {
			t.Errorf("the ninth = %d, want 429", code)
		}
		close(release)
		for range 8 {
			if code := <-answers; code != http.StatusOK {
				t.Errorf("one of eight = %d", code)
			}
		}
		if code := api.Get("/executions/" + id).Code; code != http.StatusOK {
			t.Errorf("one more after them = %d", code)
		}
	})
}

// A server without a disk for temporary files has the answer in memory: one that
// may write nowhere, and one whose folder for them is memory itself. The answer
// is asked for together with what reading it takes, so it never waits for
// itself, and nobody else has that memory meanwhile.
func TestALargeAnswerInMemoryIsAskedForAtOnce(t *testing.T) {
	const size = 12 << 20 // four times that fits the test server once
	folders := map[string]struct {
		path string
		held bool
	}{"a disk": {t.TempDir(), false}, "nowhere to write": {t.TempDir() + "/gone", true}}
	if memory, err := os.MkdirTemp("/dev/shm", "kilasflow-test-"); err == nil {
		t.Cleanup(func() { _ = os.RemoveAll(memory) })
		folders["a folder in memory"] = struct {
			path string
			held bool
		}{memory, true}
	}
	eachFileSite(t, func(t *testing.T, site fileSite) {
		id := site.storeRun(t, execution.StatusSucceeded, 100, size, manySteps(5, [5]int{100, 1 << 20, 0, 0, 0}))
		want := site.executionsAPI(t, wholeReader{site.runtime}).Get("/executions/" + id)
		for name, folder := range folders {
			t.Run(name, func(t *testing.T) {
				t.Setenv("TMPDIR", folder.path)
				if os.TempDir() != folder.path {
					t.Skip("this system has another place for temporary files")
				}
				other := func(bytes int64) error {
					ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
					defer cancel()
					done, err := site.runtime.ReadMemory(ctx, bytes)
					if err == nil {
						done()
					}
					return err
				}
				asked := false
				reader := readInstead{Service: site.runtime, text: repository.RunOutput, do: func() error {
					if err := other(20 << 20); !asked && (err != nil) != folder.held {
						t.Errorf("beside the answer, others get %v", err)
					}
					asked = true
					return nil
				}}
				began := time.Now()
				got := site.executionsAPI(t, reader).Get("/executions/" + id)
				if took := time.Since(began); took > 20*time.Second || !asked {
					t.Errorf("the answer took %s", took)
				}
				sameAnswer(t, want, got)
				if err := other(testReadMemory * 7 / 8); err != nil {
					t.Errorf("after the answer, others get %v", err)
				}
			})
		}
	})
}

// linkedReader reads the wait of a run, which may be large itself.
type linkedReader struct {
	*engine.Service
	wait int64
}

func (reader linkedReader) WaitingLinks(ctx context.Context, _ repository.TenantScope, _ string) (engine.ResumeLinks, bool) {
	done, err := reader.ReadMemory(ctx, reader.wait)
	if err != nil {
		return engine.ResumeLinks{}, false
	}
	done()
	return engine.ResumeLinks{ResumeURL: "https://example.test/resume"}, true
}

// The answer for a paused run has its links, also where it is in memory: they
// are read before it takes its room, or it would wait for itself.
func TestALargePausedRunHasItsLinksWithoutADisk(t *testing.T) {
	eachFileSite(t, func(t *testing.T, site fileSite) {
		t.Setenv("TMPDIR", t.TempDir()+"/gone")
		if _, err := os.CreateTemp("", ""); err == nil {
			t.Skip("this system has another place for temporary files")
		}
		id := site.storeRun(t, execution.StatusWaiting, 100, 12<<20, nil)
		began := time.Now()
		answer := site.executionsAPI(t, linkedReader{site.runtime, 40 << 20}).Get("/executions/" + id)
		if answer.Code != http.StatusOK || !strings.Contains(answer.Body.String(), "https://example.test/resume") || time.Since(began) > 15*time.Second {
			t.Errorf("the answer = %d with %d bytes after %s: %.400s", answer.Code, answer.Body.Len(), time.Since(began), answer.Body)
		}
	})
}

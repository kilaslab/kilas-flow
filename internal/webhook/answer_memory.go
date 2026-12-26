package webhook

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/datastore"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/paced"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/runmemory"
)

// How long an answer is in memory is up to its caller, who may be slow or gone.
// So a large one counts with the large runs until it is sent, the run it is from
// is let go before, and whoever takes nothing is dropped (see paced.Send). Small
// ones, nearly all, are written as they are, and only have to be taken in time.

const (
	// largeAnswer is from how much data on a run's answer is counted.
	largeAnswer = 1 << 20
	// smallAnswer fits what the system keeps for a connection, about.
	smallAnswer = 64 << 10
	// answerCopies is how often a large answer exists while it is made of a run
	// that is in memory: decoded, as it is written, and held back whole.
	answerCopies = 3
)

// runMemory is the engine's half: the memory that large runs share, and the way
// to read a run a text at a time.
type runMemory interface {
	GetHead(ctx context.Context, tenant repository.TenantScope, executionID string) (execution.Record, error)
	DataTotal(ctx context.Context, tenant repository.TenantScope, executionID string) (int64, error)
	DataSizes(ctx context.Context, tenant repository.TenantScope, executionID string) (repository.DataSizes, error)
	LoadData(ctx context.Context, tenant repository.TenantScope, executionID, nodeRunID string, text repository.RunData, size int64) (data []byte, done func(), err error)
	RoomToAnswer(ctx context.Context, bytes int64, first bool) (reads context.Context, held *runmemory.Account, err error)
	HoldAnswerInMemory(bytes int64) *runmemory.Account
}

var _ runMemory = (*engine.Service)(nil)

// answerFrom is where in its run an answer is.
type answerFrom struct {
	// responses are what Respond nodes answered, and last is what the last node
	// put out. With both, last counts only without a response.
	responses, last bool
	// first is set for who waited for the run, and not for a repeat.
	first bool
}

// finishedRun reads a stored run for the answer that it has. Of one with much
// data only that is read, and counted: held is to be closed when the answer is
// sent. It is nil for all others.
func (handler *Handler) finishedRun(ctx context.Context, tenant repository.TenantScope, executionID string, from answerFrom) (execution.Record, *runmemory.Account, error) {
	runs, ok := handler.runner.(runMemory)
	if !ok {
		record, err := handler.runner.Get(ctx, tenant, executionID)
		return record, nil, err
	}
	total, err := runs.DataTotal(ctx, tenant, executionID)
	if err != nil && !errors.Is(err, repository.ErrNotFound) {
		return execution.Record{}, nil, err
	}
	if err != nil || total <= largeAnswer {
		record, err := handler.runner.Get(ctx, tenant, executionID)
		return record, nil, err
	}
	record, err := runs.GetHead(ctx, tenant, executionID)
	if err != nil {
		return execution.Record{}, nil, err
	}
	sizes, err := runs.DataSizes(ctx, tenant, executionID)
	if err != nil {
		return execution.Record{}, nil, err
	}
	reading := &answerReading{ctx: ctx, runs: runs, tenant: tenant, record: &record, sizes: sizes, first: from.first}
	if err := reading.answer(from); err != nil {
		reading.held.Close()
		return execution.Record{}, nil, err
	}
	return record, reading.held, nil
}

// runHead reads a run without its data.
func (handler *Handler) runHead(ctx context.Context, tenant repository.TenantScope, executionID string) (execution.Record, error) {
	if runs, ok := handler.runner.(runMemory); ok {
		return runs.GetHead(ctx, tenant, executionID)
	}
	return handler.runner.Get(ctx, tenant, executionID)
}

// answerReading reads the answer of a run into its record.
type answerReading struct {
	ctx    context.Context
	runs   runMemory
	tenant repository.TenantScope
	record *execution.Record
	sizes  repository.DataSizes
	first  bool
	held   *runmemory.Account
}

func (reading *answerReading) answer(from answerFrom) error {
	sizes := make(map[string]repository.NodeRunSizes, len(reading.sizes.NodeRuns))
	responses := int64(0)
	for _, run := range reading.sizes.NodeRuns {
		sizes[run.ID] = run
		responses += run.Response
	}
	runs := reading.record.NodeRuns
	if from.responses && responses > 0 {
		reads, err := reading.room(responses)
		if err != nil {
			return err
		}
		for index := range runs {
			if runs[index].Response, err = reading.load(reads, runs[index].ID, repository.RunResponse, sizes[runs[index].ID].Response); err != nil {
				return err
			}
		}
		return nil
	}
	if !from.last || reading.record.Status != execution.StatusSucceeded {
		return nil
	}
	newest := make([]int, 0, len(runs))
	for index := range runs {
		newest = append(newest, index)
	}
	slices.SortStableFunc(newest, func(one, other int) int { return runs[other].Sequence - runs[one].Sequence })
	for _, index := range newest {
		run := &runs[index]
		size := sizes[run.ID].Output
		if run.Status != execution.StatusSucceeded || size == 0 {
			continue
		}
		reads, err := reading.room(size)
		if err != nil {
			return err
		}
		if run.Output, err = reading.load(reads, run.ID, repository.RunOutput, size); err != nil {
			return err
		}
		if datastore.IsTraceSummary(run.Output) && len(reading.record.Output) == 0 {
			// Its rows are in the output of the run.
			if reads, err = reading.room(reading.sizes.Output); err != nil {
				return err
			}
			if reading.record.Output, err = reading.load(reads, "", repository.RunOutput, reading.sizes.Output); err != nil {
				return err
			}
		}
		if answers(*reading.record, *run) {
			return nil
		}
		if size > smallAnswer {
			// Settings, however long: only that is still asked of it.
			run.Output = []byte(`[[{"json":{"$ai":{}}}]]`)
		}
	}
	return nil
}

// answers reports whether a run can answer with what a node put out, so that no
// earlier node's is needed: items, and not the settings of a sub-node.
func answers(record execution.Record, run execution.NodeRun) bool {
	if len(run.Output) > smallAnswer && !bytes.Contains(run.Output, []byte(`"$ai"`)) {
		return true
	}
	items, _ := nodeRunItems(record, run)
	return len(items) > 0 && !configuresANode(items)
}

// room asks for the memory of a text and lets go of the one before, which is no
// answer: whoever asks holds nothing.
func (reading *answerReading) room(bytes int64) (reads context.Context, err error) {
	reading.held.Close()
	reads, reading.held, err = reading.runs.RoomToAnswer(reading.ctx, bytes, reading.first)
	return reads, err
}

func (reading *answerReading) load(reads context.Context, nodeRunID string, text repository.RunData, size int64) ([]byte, error) {
	if size == 0 {
		return nil, nil
	}
	data, done, err := reading.runs.LoadData(reads, reading.tenant, reading.record.ID, nodeRunID, text, size)
	if err != nil {
		return nil, err
	}
	done()
	return data, nil
}

// holdAnswer counts an answer of so many bytes that is made of what is in memory
// already. It is nil for a small one.
func (handler *Handler) holdAnswer(size int) *runmemory.Account {
	runs, ok := handler.runner.(runMemory)
	if !ok || size <= largeAnswer {
		return nil
	}
	return runs.HoldAnswerInMemory(answerCopies * int64(size))
}

// largestText is the largest text of a run that can be its answer.
func largestText(record execution.Record) int {
	largest := len(record.Output)
	for _, run := range record.NodeRuns {
		largest = max(largest, len(run.Output), len(run.Response))
	}
	return largest
}

// answerHeld has write answer the caller. What is held is the memory of the run
// that it is made of. Such an answer is made whole first, so that only itself is
// held while it is sent.
func answerHeld(w http.ResponseWriter, held *runmemory.Account, write func(http.ResponseWriter)) {
	if held == nil {
		write(w)
		return
	}
	if kept, ok := w.(*keptAnswer); ok {
		// It is sent, and let go, by whoever holds it back.
		kept.held = held
		write(kept)
		held.Keep(int64(kept.body.Cap()))
		return
	}
	defer held.Close()
	kept := newKeptAnswer(w)
	kept.held = held
	write(kept)
	held.Keep(int64(kept.body.Cap()))
	kept.send()
}

// timely is a writer whose caller has to take what is written in time. A small
// answer is off to the system at once.
type timely struct{ http.ResponseWriter }

func (w timely) Write(body []byte) (int, error) {
	if w.atOnce(len(body)) {
		return w.ResponseWriter.Write(body)
	}
	return w.send(bytes.NewReader(body), len(body))
}

func (w timely) WriteString(body string) (int, error) {
	if kept, ok := w.ResponseWriter.(*keptAnswer); ok && kept.held != nil && len(body) > maxKeptAnswer && kept.body.Len() == 0 {
		// It is whole already, and too large to store: no copy is made of it.
		kept.passing = true
		kept.held.Keep(int64(len(body)))
		if !kept.sendHeld(strings.NewReader(body), int64(len(body))) {
			return 0, errNotTaken
		}
		return len(body), nil
	}
	if w.atOnce(len(body)) {
		return io.WriteString(w.ResponseWriter, body)
	}
	return w.send(strings.NewReader(body), len(body))
}

func (w timely) atOnce(size int) bool {
	_, held := w.ResponseWriter.(*keptAnswer)
	return held || size <= smallAnswer
}

func (w timely) send(body io.Reader, size int) (int, error) {
	if !paced.Send(w.ResponseWriter, body, int64(size), nil) {
		return 0, errNotTaken
	}
	return size, nil
}

var errNotTaken = errors.New("the caller did not take the answer in time")

// answerUnread is what the caller of a run is told that ended, and whose answer
// cannot be read. An error has a caller send its request again, so one whose run
// succeeded hears that it did, with a status that is not to be tried again by
// itself: 507 Insufficient Storage where there is no memory for the answer.
func answerUnread(status execution.Status, executionID string, err error) (code int, detail string) {
	code = http.StatusInternalServerError
	if errors.Is(err, engine.ErrRunTooLarge) || errors.Is(err, engine.ErrRunReadBusy) {
		code = http.StatusInsufficientStorage
	}
	if status == execution.StatusSucceeded {
		return code, succeededUnread(executionID)
	}
	return code, "The workflow finished, but how could not be read. Check its execution before sending the request again."
}

func succeededUnread(executionID string) string {
	return "The workflow succeeded, but this server could not read its answer back. Do not send the request again: the answer is in execution " + executionID + "."
}

// unreadMessage is answerUnread for the callers that get no status.
func unreadMessage(record execution.Record) string {
	if record.Status == execution.StatusSucceeded {
		return succeededUnread(record.ID)
	}
	return "Error in workflow"
}

package handlers

import (
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"

	"github.com/danielgtaylor/huma/v2"

	"github.com/kilaslab/kilas-flow/internal/chatfiles"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/paced"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/runmemory"
)

// A run's data can be a good part of what the server has, and answering with it
// took that five times over: as the database hands it over, as it is kept, as
// what is redacted is taken out, as the answer is written, and as the buffer
// for that grows. So the answer for a run with much data is written piece by
// piece, one text of the run in memory at a time.
//
// It is written to the side first and sent when it is whole. An error on the
// way is then an error, and not half an answer, and a slow reader keeps a file
// open and nothing else: no memory, no database connection. Where the server has
// no disk for it, the answer is in memory, and asked for like all other data.

const (
	// largeAnswer is up to how much data an answer is made in memory whole, and
	// how much is read from the database together.
	largeAnswer = 1 << 20
	// answerInMemory is up to how much data a large answer needs no file for.
	answerInMemory = 4 << 20
	// largeAnswersPerTenant is how many of them one tenant may have on their
	// way at once. Each holds a file as large as the answer.
	largeAnswersPerTenant = 8
	// readTries is how often a run is read whose data goes away in between. One
	// that goes back to the queue loses its steps and is still there.
	readTries = 3
)

// runDataReader reads a run a piece at a time (engine.Service).
type runDataReader interface {
	headReader
	DataTotal(ctx context.Context, tenant repository.TenantScope, executionID string) (int64, error)
	DataSizes(ctx context.Context, tenant repository.TenantScope, executionID string) (repository.DataSizes, error)
	LoadNodeRuns(ctx context.Context, tenant repository.TenantScope, executionID string, nodeRunIDs []string, omit ...repository.RunData) ([]execution.NodeRun, error)
	LoadData(ctx context.Context, tenant repository.TenantScope, executionID, nodeRunID string, text repository.RunData, size int64) (data []byte, done func(), err error)
	HoldAnswer(ctx context.Context, answer, largest int64) (reads context.Context, held *runmemory.Account, err error)
}

// answerLarge answers for a run with much data, and for one that has more than
// maxDataBytes, and leaves every other to Get. The answer is the one that Get
// would give.
func (handler *Executions) answerLarge(ctx huma.Context, next func(huma.Context)) {
	reader, ok := handler.controller.(runDataReader)
	most, limited, valid := maxDataBytes(ctx.Query("maxDataBytes"))
	if data := ctx.Query("data"); data != "" {
		wanted, err := strconv.ParseBool(data)
		valid = valid && err == nil && wanted
	}
	if !ok || !valid {
		// Get answers without the data, or says what is wrong.
		next(ctx)
		return
	}
	tenant, executionID := handler.tenants.Resolve(ctx.Context()), ctx.Param("id")
	total, err := reader.DataTotal(ctx.Context(), tenant, executionID)
	if err != nil && !errors.Is(err, repository.ErrNotFound) {
		handler.problem(ctx, executionLookupProblem(ctx.Context(), err))
		return
	}
	if err != nil || total <= largeAnswer && (!limited || total <= most) {
		next(ctx)
		return
	}
	free, ok := handler.claimLargeAnswer(tenant.ID)
	if !ok {
		handler.problem(ctx, huma.Error429TooManyRequests("too many runs with much data are being read at once: try again when one is done"))
		return
	}
	defer free()
	var answer *runAnswer
	for tries := range readTries {
		answer = &runAnswer{
			handler: handler, reader: reader, tenant: tenant, executionID: executionID,
			most: most, limited: limited, format: "application/json", ctx: ctx, reads: ctx.Context(),
		}
		if err = answer.write(); err == nil {
			break
		}
		answer.spool.discard()
		if !isNotFound(err) || tries == readTries-1 {
			handler.problem(ctx, err)
			return
		}
	}
	defer answer.spool.discard()
	answer.send()
}

func maxDataBytes(text string) (most int64, limited, valid bool) {
	if text == "" {
		return 0, false, true
	}
	most, err := strconv.ParseInt(text, 10, 64)
	return most, true, err == nil && most >= 0
}

// claimLargeAnswer admits one more of a tenant's large answers up to the cap.
func (handler *Executions) claimLargeAnswer(tenantID string) (free func(), ok bool) {
	current, _ := handler.largeAnswers.LoadOrStore(tenantID, new(atomic.Int32))
	count := current.(*atomic.Int32)
	if count.Add(1) > largeAnswersPerTenant {
		count.Add(-1)
		return nil, false
	}
	return func() { count.Add(-1) }, true
}

// problem writes an error the way the framework writes a handler's.
func (handler *Executions) problem(ctx huma.Context, err error) {
	var status huma.StatusError
	if !errors.As(err, &status) {
		status = huma.NewError(http.StatusInternalServerError, "unexpected error occurred", err)
	}
	_ = huma.WriteErr(handler.api, ctx, status.GetStatus(), status.Error())
}

func isNotFound(err error) bool {
	var status huma.StatusError
	return errors.As(err, &status) && status.GetStatus() == http.StatusNotFound
}

// runAnswer writes the answer for one run.
type runAnswer struct {
	handler     *Executions
	reader      runDataReader
	tenant      repository.TenantScope
	executionID string
	// most is maxDataBytes, where limited.
	most    int64
	limited bool
	sizes   repository.DataSizes
	omitted OmittedExecutionData
	// omittedRuns is by the node run's ID.
	omittedRuns map[string]*OmittedNodeRunData
	format      string
	ctx         huma.Context
	// reads is what the run's data is read with.
	reads context.Context
	// headers are added when the answer is sent.
	headers laterHeaders
	spool   spool
}

// request is huma.Context by a name that is not one of its methods.
type request = huma.Context

// laterHeaders is a request whose answer gets no header yet: it may be read again,
// or become an error.
type laterHeaders struct {
	request
	added [][2]string
}

func (later *laterHeaders) AppendHeader(name, value string) {
	later.added = append(later.added, [2]string{name, value})
}

// leaveOut takes texts out of what is answered, the largest first, until the
// rest is at most so many bytes.
func (answer *runAnswer) leaveOut(most int64) {
	type text struct{ size, omitted *int64 }
	var texts []text
	add := func(size, omitted *int64) {
		if *size > 0 {
			texts = append(texts, text{size, omitted})
		}
	}
	add(&answer.sizes.Input, &answer.omitted.Input)
	add(&answer.sizes.Output, &answer.omitted.Output)
	answer.omittedRuns = make(map[string]*OmittedNodeRunData, len(answer.sizes.NodeRuns))
	for index := range answer.sizes.NodeRuns {
		run, omitted := &answer.sizes.NodeRuns[index], &OmittedNodeRunData{}
		answer.omittedRuns[run.ID] = omitted
		add(&run.Input, &omitted.Input)
		add(&run.Output, &omitted.Output)
		add(&run.Response, &omitted.Response)
		add(&run.Console, &omitted.Console)
		add(&run.AILog, &omitted.AILog)
	}
	slices.SortStableFunc(texts, func(one, other text) int { return cmp.Compare(*other.size, *one.size) })
	total := answer.sizes.Total()
	for _, text := range texts {
		if total <= most {
			return
		}
		total -= *text.size
		*text.omitted, *text.size = *text.size, 0
	}
}

func (answer *runAnswer) write() error {
	ctx := answer.ctx.Context()
	record, err := answer.reader.GetHead(ctx, answer.tenant, answer.executionID)
	if err != nil {
		return executionLookupProblem(ctx, err)
	}
	if err := answer.handler.ownsExecution(ctx, record); err != nil {
		return err
	}
	// Measured after the head was read, so an answer that says the run is over
	// has all of its trace.
	if answer.sizes, err = answer.reader.DataSizes(ctx, answer.tenant, answer.executionID); err != nil {
		return executionLookupProblem(ctx, err)
	}
	if answer.limited {
		answer.leaveOut(answer.most)
	}
	record.NodeRuns = nil
	resource := executionResource(withoutForeignCaller(ctx, record))
	// These may ask for memory themselves, so they come before the answer has
	// its own.
	answer.handler.addWaitingLinks(ctx, record, &resource)
	if err := answer.makeRoom(ctx); err != nil {
		return executionLookupProblem(ctx, err)
	}
	if answer.omitted != (OmittedExecutionData{}) {
		resource.Omitted = &answer.omitted
	}
	later := &texts{nonce: rand.Text()}
	resource.Input = later.add(answer.text("", repository.RunInput, answer.sizes.Input))
	resource.Output = later.add(answer.text("", repository.RunOutput, answer.sizes.Output))
	answer.headers.request = answer.ctx
	transformed, err := answer.handler.api.Transform(&answer.headers, "200", resource)
	if err != nil {
		return serverProblem(ctx, "execution lookup failed", err)
	}
	later.runs = func() error { return answer.nodeRuns() }
	if err := answer.encode(transformed, later); err != nil {
		return executionLookupProblem(ctx, err)
	}
	return nil
}

// text is one text of the run, to be read when its place in the answer comes.
func (answer *runAnswer) text(nodeRunID string, name repository.RunData, size int64) func() error {
	if size == 0 {
		return nil
	}
	return func() error {
		data, done, err := answer.reader.LoadData(answer.reads, answer.tenant, answer.executionID, nodeRunID, name, size)
		if err != nil {
			return err
		}
		defer done()
		switch {
		case name == repository.RunResponse:
			data = execution.RedactResponse(data)
		case name == repository.RunInput && nodeRunID == "":
			data = execution.Redact(chatfiles.Strip(data))
		default:
			data = execution.Redact(data)
		}
		// The way it is written inside a whole answer.
		if err := answer.handler.api.Marshal(withoutNewline{&answer.spool}, answer.format, json.RawMessage(data)); err != nil {
			return fmt.Errorf("encode the %s of a run: %w", name, err)
		}
		return nil
	}
}

// withoutNewline takes out the line end that follows an encoded value. No other
// can come: inside a text it is escaped.
type withoutNewline struct{ io.Writer }

func (to withoutNewline) Write(text []byte) (int, error) {
	if _, err := to.Writer.Write(bytes.TrimSuffix(text, []byte{'\n'})); err != nil {
		return 0, err
	}
	return len(text), nil
}

// nodeRuns writes the trace. Node runs that follow each other are read together,
// as many as make one piece, without the texts that are read one by one or left
// out. Those have to be the same for all of them.
func (answer *runAnswer) nodeRuns() error {
	first := true
	for runs := answer.sizes.NodeRuns; len(runs) > 0; {
		apart := answer.apart(runs[0])
		count, size := 1, inPiece(runs[0], apart)
		for ; count < min(len(runs), nodeRunsPerPiece) && answer.apart(runs[count]) == apart; count++ {
			if size += inPiece(runs[count], apart); size > largeAnswer {
				break
			}
		}
		if err := answer.piece(runs[:count], apart, &first); err != nil {
			return err
		}
		runs = runs[count:]
	}
	return nil
}

// nodeRunsPerPiece keeps the query that names them short.
const nodeRunsPerPiece = 500

// apart is which texts are not read with their node run.
type apart struct{ input, output, response, console, aiLog bool }

func (answer *runAnswer) apart(run repository.NodeRunSizes) apart {
	omitted := answer.omittedRuns[run.ID]
	if omitted == nil {
		omitted = &OmittedNodeRunData{}
	}
	const large = largeAnswer / 2
	return apart{
		input: run.Input > large || omitted.Input > 0, output: run.Output > large || omitted.Output > 0,
		response: run.Response > large || omitted.Response > 0, console: omitted.Console > 0, aiLog: omitted.AILog > 0,
	}
}

func (apart apart) names() []repository.RunData {
	var names []repository.RunData
	for _, text := range []struct {
		is   bool
		name repository.RunData
	}{
		{apart.input, repository.RunInput}, {apart.output, repository.RunOutput}, {apart.response, repository.RunResponse},
		{apart.console, repository.RunConsole}, {apart.aiLog, repository.RunAILog},
	} {
		if text.is {
			names = append(names, text.name)
		}
	}
	return names
}

// inPiece is how much of a node run is read together with others.
func inPiece(run repository.NodeRunSizes, apart apart) int64 {
	size := run.Error + run.Console + run.AILog
	if !apart.input {
		size += run.Input
	}
	if !apart.output {
		size += run.Output
	}
	if !apart.response {
		size += run.Response
	}
	return size
}

func (answer *runAnswer) piece(sizes []repository.NodeRunSizes, apart apart, first *bool) error {
	ids := make([]string, 0, len(sizes))
	for _, run := range sizes {
		ids = append(ids, run.ID)
	}
	runs, err := answer.reader.LoadNodeRuns(answer.reads, answer.tenant, answer.executionID, ids, apart.names()...)
	if err != nil {
		return err
	}
	for index, run := range runs {
		size := sizes[index]
		if run.ID != size.ID {
			return fmt.Errorf("%w: execution node run", repository.ErrNotFound)
		}
		resource := nodeRunResource(run)
		if omitted := answer.omittedRuns[run.ID]; omitted != nil && *omitted != (OmittedNodeRunData{}) {
			resource.Omitted = omitted
		}
		later := &texts{nonce: rand.Text()}
		if apart.input {
			resource.Input = later.add(answer.text(run.ID, repository.RunInput, size.Input))
		}
		if apart.output {
			resource.Output = later.add(answer.text(run.ID, repository.RunOutput, size.Output))
		}
		if apart.response {
			resource.Response = later.add(answer.text(run.ID, repository.RunResponse, size.Response))
		}
		if !*first {
			if _, err := answer.spool.Write([]byte{','}); err != nil {
				return err
			}
		}
		*first = false
		if err := answer.encode(resource, later); err != nil {
			return err
		}
	}
	return nil
}

// makeRoom has the answer written to a file, or in memory if it is small.
func (answer *runAnswer) makeRoom(ctx context.Context) (err error) {
	const aboutNodeRun = 512 // its fields besides the data
	size := answer.sizes.Total() + aboutNodeRun*int64(len(answer.sizes.NodeRuns))
	if size <= answerInMemory {
		return nil
	}
	if !filesAreMemory(os.TempDir()) {
		if file, err := os.CreateTemp("", "kilasflow-run-*.json"); err == nil {
			answer.spool.file = file
			// Nobody else needs its name, and a server that is killed leaves
			// nothing behind. Windows removes it when it is closed (see discard).
			_ = os.Remove(file.Name())
			return nil
		}
	}
	// Asked for at once with what reading it takes: an answer that had its
	// room and waited for more could wait for itself.
	answer.reads, answer.spool.held, err = answer.reader.HoldAnswer(ctx, size, answer.sizes.Largest())
	return err
}

// texts are the places in an answer where a text of the run comes later.
type texts struct {
	nonce string
	write []func() error
	// runs writes the elements of nodeRuns, where the answer has them.
	runs func() error
}

func (later *texts) add(write func() error) []byte {
	if write == nil {
		return nil
	}
	later.write = append(later.write, write)
	return []byte(`"` + later.nonce + `"`)
}

// emptyNodeRuns cannot stand anywhere else in an answer: inside a text its
// quotes would be escaped.
const emptyNodeRuns = `"nodeRuns":[]`

// encode writes a value as the framework does, with the texts in their places.
func (answer *runAnswer) encode(value any, later *texts) error {
	var encoded bytes.Buffer
	if err := answer.handler.api.Marshal(&encoded, answer.format, value); err != nil {
		return err
	}
	rest := encoded.Bytes()
	if later.runs == nil {
		// An element of a list has no line of its own.
		rest = bytes.TrimSuffix(rest, []byte{'\n'})
	}
	before := func(mark string) error {
		text, after, found := bytes.Cut(rest, []byte(mark))
		if !found {
			return errors.New("the answer lost a place for data")
		}
		rest = after
		_, err := answer.spool.Write(text)
		return err
	}
	for _, write := range later.write {
		if err := before(`"` + later.nonce + `"`); err != nil {
			return err
		}
		if err := write(); err != nil {
			return err
		}
	}
	if later.runs != nil {
		if err := before(emptyNodeRuns); err != nil {
			return err
		}
		if _, err := io.WriteString(&answer.spool, strings.TrimSuffix(emptyNodeRuns, "]")); err != nil {
			return err
		}
		if err := later.runs(); err != nil {
			return err
		}
		if _, err := io.WriteString(&answer.spool, "]"); err != nil {
			return err
		}
	}
	_, err := answer.spool.Write(rest)
	return err
}

// send sends the whole answer.
func (answer *runAnswer) send() {
	content, size, err := answer.spool.content()
	if err != nil {
		answer.handler.problem(answer.ctx, serverProblem(answer.ctx.Context(), "execution lookup failed", err))
		return
	}
	for _, header := range answer.headers.added {
		answer.ctx.AppendHeader(header[0], header[1])
	}
	answer.ctx.SetHeader("Content-Type", answer.format)
	answer.ctx.SetHeader("Content-Length", strconv.FormatInt(size, 10))
	answer.ctx.SetStatus(http.StatusOK)
	w, ok := answer.ctx.BodyWriter().(http.ResponseWriter)
	if !ok {
		_, _ = io.Copy(answer.ctx.BodyWriter(), content)
		return
	}
	// The length was promised, so a reader that is dropped sees that this is
	// not all.
	paced.Send(w, content, size, answer.spool.held)
}

// spool holds what is written to it, in its file if it has one. Without one it
// is in pieces, so none of it is copied while it grows.
type spool struct {
	pieces [][]byte
	file   *os.File
	size   int64
	// held is the memory that was asked for it.
	held *runmemory.Account
	// unwritten is how much of the file was not handed to the disk yet.
	unwritten int64
}

const (
	// spoolPiece is how much is written to the file together.
	spoolPiece = 256 << 10
	// writtenTogether is how much of it waits for the disk. In a container that
	// has much unwritten, all who write have to wait, SQLite included.
	writtenTogether = 8 << 20
)

func (spool *spool) Write(text []byte) (int, error) {
	for rest := text; len(rest) > 0; {
		last := len(spool.pieces) - 1
		if last < 0 || len(spool.pieces[last]) == spoolPiece {
			if err := spool.nextPiece(); err != nil {
				return 0, err
			}
			last = len(spool.pieces) - 1
		}
		piece := spool.pieces[last]
		count := min(len(rest), spoolPiece-len(piece))
		spool.pieces[last] = append(piece, rest[:count]...)
		rest = rest[count:]
	}
	spool.size += int64(len(text))
	return len(text), nil
}

// nextPiece makes room for more. With a file there is only one piece, which is
// written to it when it is full.
func (spool *spool) nextPiece() error {
	if spool.file == nil || len(spool.pieces) == 0 {
		spool.pieces = append(spool.pieces, make([]byte, 0, spoolPiece))
		return nil
	}
	return spool.flush()
}

func (spool *spool) flush() error {
	for index, piece := range spool.pieces {
		if _, err := spool.file.Write(piece); err != nil {
			return err
		}
		spool.pieces[index] = piece[:0]
		if spool.unwritten += int64(len(piece)); spool.unwritten >= writtenTogether {
			writeOut(spool.file)
			spool.unwritten = 0
		}
	}
	return nil
}

func (spool *spool) content() (io.Reader, int64, error) {
	if spool.file == nil {
		readers := make([]io.Reader, 0, len(spool.pieces))
		for _, piece := range spool.pieces {
			readers = append(readers, bytes.NewReader(piece))
		}
		spool.held.Keep(int64(len(spool.pieces)) * spoolPiece)
		return io.MultiReader(readers...), spool.size, nil
	}
	if err := spool.flush(); err != nil {
		return nil, 0, err
	}
	_, err := spool.file.Seek(0, io.SeekStart)
	return spool.file, spool.size, err
}

func (spool *spool) discard() {
	if spool.file != nil {
		_ = spool.file.Close()
		_ = os.Remove(spool.file.Name())
	}
	spool.pieces = nil
	spool.held.Close()
}

package webhook

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/inbound"
	"github.com/kilaslab/kilas-flow/internal/runmemory"
)

// A body is read whole, decoded, and written again as the input of its run. Large
// ones take turns with their memory (see runmemory.Body): before they arrive, and
// again, with what is made of them, before they are decoded. Whoever gets no turn
// is told to come back, and nothing was run for them. Small ones, nearly all, go
// by.

const (
	// largeBody is a body that waits for its turn to arrive.
	largeBody = 64 << 10
	// shortBody is one that is not looked at: whatever is in it, less than
	// smallWeight is made of it.
	shortBody = 4 << 10
	// smallWeight is what may be made of a body that waits for no turn.
	smallWeight = 256 << 10
	// bodyCopies is how often a text is there: as it came, in the values made of
	// it, in the input of the run, and while that is written.
	bodyCopies = 4
	// refusedBody is how long the rest of a refused body is waited for.
	refusedBody = 5 * time.Second

	// What one field of a form or one part of a multipart form takes, and one
	// element of an XML text and one of its attributes, while they are read. Go
	// reads no form with more than mostFields.
	formFieldBytes    = 256
	mostFields        = 10_000
	xmlElementBytes   = 300
	xmlAttributeBytes = 350
)

var (
	errBodyBusy = &bodyRefusal{status: http.StatusServiceUnavailable, detail: "This server has too many large requests to read right now. Nothing was run. Try again shortly."}
	errBodySlow = &bodyRefusal{status: http.StatusRequestTimeout, detail: "The request body arrived too slowly."}
	errBodyRich = &bodyRefusal{status: http.StatusRequestEntityTooLarge, detail: "The request body holds too many values for this server to read."}
)

// bodyMemory is the engine's half.
type bodyMemory interface {
	RequestBody(tenantID string, drop func()) *runmemory.Body
}

var _ bodyMemory = (*engine.Service)(nil)

type bodyKey struct{}

// RequestBody is the body of a request with its memory. A nil one is small.
type RequestBody struct {
	io.ReadCloser
	memory *runmemory.Body
	// ctx is the request's.
	ctx        context.Context
	connection *http.ResponseController
	// length is how many bytes its sender says there are, if they do, and expects
	// how many may come.
	length, expects, received int64
	// asks is whether the sender waits to be told to send it.
	asks bool
	// turn is set once the body may arrive, at began.
	turn  bool
	began time.Time

	// values is what the body takes once it is decoded.
	values int64

	// mu keeps the end of a slow body from being undone by a read that moves the
	// deadline.
	mu    sync.Mutex
	ended bool
}

// ExpectBody prepares for a body that may be large, of which limit bytes are
// read. runs is what starts the runs. The caller calls Done on what BodyOf
// finds then.
func ExpectBody(w http.ResponseWriter, r *http.Request, runs any, tenantID string, limit int64) {
	source, counts := runs.(bodyMemory)
	if !counts || r.Body == nil || r.Body == http.NoBody || r.ContentLength >= 0 && r.ContentLength <= largeBody {
		return
	}
	body := &RequestBody{ReadCloser: r.Body, ctx: r.Context(), connection: http.NewResponseController(w), length: r.ContentLength, expects: limit,
		asks: strings.EqualFold(r.Header.Get("Expect"), "100-continue")}
	if r.ContentLength > 0 {
		body.expects = min(r.ContentLength, limit)
	}
	if body.memory = source.RequestBody(tenantID, body.drop); body.memory == nil {
		return
	}
	r.Body = body
	remember(r, body)
}

func remember(r *http.Request, body *RequestBody) {
	*r = *r.WithContext(context.WithValue(r.Context(), bodyKey{}, body))
}

// BodyOf is the request's body, if it is large.
func BodyOf(r *http.Request) *RequestBody {
	body, _ := r.Context().Value(bodyKey{}).(*RequestBody)
	return body
}

// Done lets go of the body, unless a run has it. It may be called again.
func (body *RequestBody) Done() {
	if body != nil {
		body.memory.Close()
	}
}

// Read reads the body once it has its turn. One whose length nobody said waits
// when it turns out to be large.
func (body *RequestBody) Read(into []byte) (int, error) {
	if body.length > 0 || body.received > largeBody {
		if err := body.arrive(); err != nil {
			return 0, err
		}
	}
	if !body.turn {
		count, err := body.ReadCloser.Read(into)
		body.received += int64(count)
		return count, err
	}
	body.setDeadline(body.due(time.Now()))
	count, err := body.ReadCloser.Read(into)
	body.received += int64(count)
	switch {
	case errors.Is(err, io.EOF):
		// It is all here. A deadline left on the connection would later pass for
		// the caller hanging up.
		body.setDeadline(time.Time{})
		body.end()
	case errors.Is(err, os.ErrDeadlineExceeded):
		err = errBodySlow
	}
	return count, err
}

// arrive waits for the body's turn, unless it had it.
func (body *RequestBody) arrive() error {
	if body.turn {
		return nil
	}
	if err := body.memory.Arrive(body.ctx, body.expects); err != nil {
		body.discard()
		return refusedBodyFor(err)
	}
	inbound.Reads(body.ctx)
	body.turn, body.began = true, time.Now()
	return nil
}

// discard reads what a refused body still sends, up to what would have been read
// of it: its sender would not see an answer before that. One who asked first
// whether to send it has not begun, and is told no by the answer.
func (body *RequestBody) discard() {
	if body.asks && body.received == 0 {
		return
	}
	body.setDeadline(time.Now().Add(refusedBody))
	_, _ = io.Copy(io.Discard, io.LimitReader(body.ReadCloser, body.expects))
}

func refusedBodyFor(err error) error {
	var tooMuch *runmemory.TooMuch
	if errors.As(err, &tooMuch) {
		return errBodyRich
	}
	return errBodyBusy
}

// due is when the next bytes have to be there: as for an upload, soon after the
// last ones and in time for an average rate.
func (body *RequestBody) due(now time.Time) time.Time {
	earned := time.Duration(float64(body.received) / minUploadRate * float64(time.Second))
	due, average := now.Add(uploadGrace), body.began.Add(uploadGrace+earned)
	if average.Before(due) {
		return average
	}
	return due
}

func (body *RequestBody) setDeadline(at time.Time) {
	body.mu.Lock()
	defer body.mu.Unlock()
	if !body.ended {
		_ = body.connection.SetReadDeadline(at)
	}
}

func (body *RequestBody) end() {
	body.mu.Lock()
	defer body.mu.Unlock()
	body.ended = true
}

// drop ends a slow body, whose memory another one waits for.
func (body *RequestBody) drop() {
	body.setDeadline(time.Now())
	body.end()
}

// readWhole reads a body of up to limit bytes, and says whether there is more.
func readWhole(r *http.Request, limit int64) (raw []byte, more bool, err error) {
	if read, before := r.Body.(*wholeBody); before {
		r.Body = http.NoBody
		return read.raw, int64(len(read.raw)) > limit, nil
	}
	if BodyOf(r) != nil && r.ContentLength > limit {
		// It is refused whatever is in it, and needs no turn for that.
		BodyOf(r).discard()
		return nil, true, nil
	}
	source := io.LimitReader(r.Body, limit+1)
	if BodyOf(r) != nil && r.ContentLength > 0 && r.ContentLength <= limit {
		// Read into one text, and not into one twice as large each time.
		var whole bytes.Buffer
		if err := BodyOf(r).arrive(); err != nil {
			return nil, false, err
		}
		whole.Grow(int(r.ContentLength) + bytes.MinRead)
		_, err = whole.ReadFrom(source)
		raw = whole.Bytes()
	} else {
		raw, err = io.ReadAll(source)
	}
	return raw, int64(len(raw)) > limit, err
}

// refusalOf is why a body was refused, if that is what the error says.
func refusalOf(err error) (refusal *bodyRefusal, refused bool) {
	refused = errors.As(err, &refusal)
	return refusal, refused
}

// WeighBody takes the memory for what is made of a body that has arrived. The
// error is what its sender is told.
func WeighBody(r *http.Request, runs any, tenantID string, raw []byte, contentType string) error {
	if len(raw) <= shortBody {
		return nil
	}
	made := decodedBytes(raw, contentType)
	weight := bodyCopies*int64(len(raw)) + made
	if r.Header.Get(idempotencyKeyHeader) != "" {
		// It is decoded once more, to tell whether a repeat is one.
		weight += made
	}
	return weigh(r, runs, tenantID, weight, int64(len(raw))+made)
}

// weigh takes the memory for what is made of a body whose values take so much of
// it.
func weigh(r *http.Request, runs any, tenantID string, weight, values int64) error {
	body := BodyOf(r)
	if weight <= smallWeight && (body == nil || !body.turn) {
		// One that did not say how long it is may be small as well.
		return nil
	}
	if body == nil {
		source, counts := runs.(bodyMemory)
		if !counts {
			return nil
		}
		body = &RequestBody{memory: source.RequestBody(tenantID, nil)}
		remember(r, body)
	}
	if err := body.memory.Read(r.Context(), weight); err != nil {
		return refusedBodyFor(err)
	}
	body.values = values
	return nil
}

// decodedBytes is about what a body takes once it is decoded, beside its texts.
func decodedBytes(raw []byte, contentType string) int64 {
	media, made := strings.ToLower(mediaType(contentType)), int64(0)
	switch {
	case media == "multipart/form-data":
		made = int64(bytes.Count(raw, []byte("\n--"))) * formFieldBytes
	case media == "application/x-www-form-urlencoded":
		made = int64(min(bytes.Count(raw, []byte("&")), mostFields)) * formFieldBytes
	case media == "application/xml" || media == "text/xml" || strings.HasSuffix(media, "+xml"):
		elements := bytes.Count(raw, []byte("<")) - bytes.Count(raw, []byte("</"))
		made = int64(elements)*xmlElementBytes + int64(bytes.Count(raw, []byte("=")))*xmlAttributeBytes
	}
	// Whatever it says that it is, a text that is JSON is read as that.
	if text := bytes.TrimLeft(raw, " \t\r\n"); len(text) > 0 && (text[0] == '{' || text[0] == '[') {
		made = max(made, runmemory.Unpacked(raw))
	}
	return made
}

// keep lets go of all but what the body says, as values and as the input of a run.
func (body *RequestBody) keep(input []byte) *runmemory.Body {
	if body == nil {
		return nil
	}
	body.memory.Keep(body.values + int64(len(input)))
	return body.memory
}

// wholeBody is a body that was read before, to check its signature.
type wholeBody struct {
	*bytes.Reader
	raw []byte
}

func (*wholeBody) Close() error { return nil }

// ReadBody reads and weighs a body of up to limit bytes that ExpectBody prepared,
// and says whether there is more.
func ReadBody(r *http.Request, runs any, tenantID, contentType string, limit int64) (raw []byte, more bool, err error) {
	if raw, more, err = readWhole(r, limit); err != nil || more {
		return nil, more, err
	}
	if err := WeighBody(r, runs, tenantID, raw, contentType); err != nil {
		return nil, false, err
	}
	return raw, false, nil
}

// RefusedBody is what the sender of a body is told that had no turn, and false
// for any other error.
func RefusedBody(err error) (status int, detail string, refused bool) {
	refusal, refused := refusalOf(err)
	if !refused {
		return 0, "", false
	}
	return refusal.status, refusal.detail, true
}

// holdUpload counts an upload that is held in memory, of which there are only a
// few at once, until done is called.
func holdUpload(runs any, tenantID string, bytes int64) (done func()) {
	source, counts := runs.(bodyMemory)
	if !counts {
		return func() {}
	}
	memory := source.RequestBody(tenantID, nil)
	memory.Hold(bytes)
	return memory.Close
}

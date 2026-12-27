package webhook

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"sync"
	"time"

	"github.com/kilaslab/kilas-flow/internal/chatfiles"
	"github.com/kilaslab/kilas-flow/internal/inbound"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/shutdown"
)

// An upload takes its time to arrive, and until it has nobody has decided
// whether the request is any good. So the time and the number of uploads that
// are arriving are bounded here, before the body, the schema or a signature.

const (
	// uploadArrival is how long an upload may take to arrive. It has to stay
	// well under chatfiles.HoldGrace: past that the sweep would take the files
	// of a request that is still being read for those of a dead one.
	uploadArrival = chatfiles.HoldGrace / 2
	// uploadGrace is how long an upload may send nothing, and minUploadRate the
	// bytes a second it has to make on average once that time has passed: a
	// caller on a bad line makes it, one that only holds the place does not.
	uploadGrace   = 30 * time.Second
	minUploadRate = 16 << 10
	// maxUploads is how many uploads arrive at this process at once,
	// maxTenantUploads how many of those may be one workspace's and
	// maxCallerUploads how many of a workspace's may come from one address.
	maxUploads       = 128
	maxTenantUploads = 32
	maxCallerUploads = maxTenantUploads / 4
	// maxSignedUploads is how many uploads to its signed endpoints a workspace
	// holds in memory at once (see readSignedUpload), and
	// maxCallerSignedUploads how many of those may come from one address.
	maxSignedUploads       = 4
	maxCallerSignedUploads = maxSignedUploads / 2
	// uploadWait is how long an upload waits for one of these places.
	uploadWait = 5 * time.Second
)

// errUploadStopped is what reading an upload ends with once the server has
// begun to stop.
var errUploadStopped = errors.New("the server stopped before the request had arrived")

type arrivalKey struct{}

// arrival is the body of a request whose files will be stored, while it is read.
type arrival struct {
	io.ReadCloser
	connection *http.ResponseController
	places     *uploadPlaces
	grace      time.Duration
	tenantID   string
	// caller is the address the rate limits count by.
	caller   string
	began    time.Time
	received int64
	releases []func()

	// mu keeps a stop from being undone by a read that moves the deadline.
	mu      sync.Mutex
	stopped bool
	ended   bool
}

// arrivalOf is the request's upload, or nil when it is not one.
func arrivalOf(r *http.Request) *arrival {
	upload, _ := r.Context().Value(arrivalKey{}).(*arrival)
	return upload
}

// expectUpload prepares for a request whose files will be stored as they
// arrive, and reports false for any other. Such a body may be large and slow,
// so it gets a time to arrive in, and a server that begins to stop does not
// wait for the rest of it: nothing was accepted, and the caller sends it again.
//
// arrived ends that and gives the upload's places back. It is called once the
// body was read, or will not be.
func (handler *Handler) expectUpload(w http.ResponseWriter, r, released *http.Request, binding repository.WebhookBinding) (uploading bool, arrived func()) {
	if _, uploading := handler.triggers.Lookup(binding.NodeType).takesUpload(binding, r.Header.Get("Content-Type")); !uploading {
		return false, func() {}
	}
	return true, handler.arrive(w, r, released, binding)
}

// arrive is expectUpload for a request that is known to be an upload.
func (handler *Handler) arrive(w http.ResponseWriter, r, released *http.Request, binding repository.WebhookBinding) (arrived func()) {
	upload := &arrival{
		ReadCloser: r.Body, connection: http.NewResponseController(w), places: &handler.uploads,
		grace: handler.uploadGrace, tenantID: binding.TenantID, caller: networkCaller(r),
	}
	if upload.grace <= 0 {
		upload.grace = uploadGrace
	}
	r.Body = upload
	*r = *r.WithContext(context.WithValue(r.Context(), arrivalKey{}, upload))
	// Before it is read too: a caller that is refused has the rest of a small
	// body read by net/http, which would wait for it without end.
	upload.started()
	stop := context.AfterFunc(released.Context(), func() {
		// A read that failed ends the context too, and is no stop.
		if shutdown.Stopping(released.Context()) {
			upload.stop()
		}
	})
	return sync.OnceFunc(func() {
		stop()
		upload.end()
		// A signed one was held in memory, and its place says it no longer is.
		r.Body = http.NoBody
		for _, release := range upload.releases {
			release()
		}
	})
}

// begin takes the upload's place among those that are arriving. It is called
// before the body is read, by whoever reads it first, and not earlier: a caller
// who is turned away without the body takes no place.
func (upload *arrival) begin(ctx context.Context) error {
	if len(upload.releases) > 0 {
		return nil
	}
	return upload.take(ctx, "Too many uploads are arriving right now. Try again shortly.",
		uploadPlace{limit: maxUploads},
		uploadPlace{tenantID: upload.tenantID, limit: maxTenantUploads},
		uploadPlace{tenantID: upload.tenantID, caller: upload.caller, limit: maxCallerUploads})
}

// holdInMemory takes a place among the uploads the workspace's signed endpoints
// hold in memory.
func (upload *arrival) holdInMemory(ctx context.Context) error {
	return upload.take(ctx, "Too many signed uploads are arriving right now. Try again shortly.",
		uploadPlace{signed: true, tenantID: upload.tenantID, limit: maxSignedUploads},
		uploadPlace{signed: true, tenantID: upload.tenantID, caller: upload.caller, limit: maxCallerSignedUploads})
}

func (upload *arrival) take(ctx context.Context, refusal string, places ...uploadPlace) error {
	asked := time.Now()
	release, admitted := upload.places.acquire(ctx, places...)
	if !admitted {
		return &bodyRefusal{status: http.StatusServiceUnavailable, detail: refusal}
	}
	upload.releases = append(upload.releases, release)
	inbound.Uploads(ctx)
	// The wait was the server's and not the caller's.
	upload.began = upload.began.Add(time.Since(asked))
	return nil
}

func (upload *arrival) started() {
	upload.began = time.Now()
	upload.setDeadline(upload.due(upload.began))
}

// due is when the next bytes have to be there, asked at now: soon after the
// last ones, in time for the average rate, and never so late that the sweep
// could come first.
func (upload *arrival) due(now time.Time) time.Time {
	earned := time.Duration(float64(upload.received) / minUploadRate * float64(time.Second))
	due := now.Add(upload.grace)
	for _, limit := range []time.Duration{upload.grace + earned, uploadArrival} {
		if by := upload.began.Add(limit); by.Before(due) {
			due = by
		}
	}
	return due
}

func (upload *arrival) Read(p []byte) (int, error) {
	upload.setDeadline(upload.due(time.Now()))
	n, err := upload.ReadCloser.Read(p)
	upload.received += int64(n)
	switch {
	case errors.Is(err, io.EOF):
		// It is all here. A deadline left on the connection would later pass for
		// the caller hanging up.
		upload.setDeadline(time.Time{})
		upload.end()
	case errors.Is(err, os.ErrDeadlineExceeded) && upload.wasStopped():
		err = errUploadStopped
	}
	return n, err
}

// setDeadline is when reading from the connection fails. A connection without
// deadlines, as in a test, is read for as long as it takes.
func (upload *arrival) setDeadline(at time.Time) {
	upload.mu.Lock()
	defer upload.mu.Unlock()
	if !upload.stopped && !upload.ended {
		_ = upload.connection.SetReadDeadline(at)
	}
}

// stop fails the read that is waiting for the caller and any after it.
func (upload *arrival) stop() {
	upload.mu.Lock()
	defer upload.mu.Unlock()
	if !upload.ended {
		upload.stopped = true
		_ = upload.connection.SetReadDeadline(time.Now())
	}
}

func (upload *arrival) wasStopped() bool {
	upload.mu.Lock()
	defer upload.mu.Unlock()
	return upload.stopped
}

// end leaves the connection's deadline as it is from here on. That of a body
// which was not read to its end stays: net/http reads a little further before
// it answers, and closes the connection when that fails.
func (upload *arrival) end() {
	upload.mu.Lock()
	upload.ended = true
	upload.mu.Unlock()
}

// uploadPlace is one of the limit places for the uploads counted together: the
// process's when it names no workspace, a workspace's, or one caller's of a
// workspace.
type uploadPlace struct {
	tenantID, caller string
	signed           bool
	limit            int
}

// uploadPlaces counts the uploads in progress. A count is kept only while it is
// not zero, because callers are strangers and there is no end of them.
type uploadPlaces struct {
	// wait is how long an upload waits for a place (zero: uploadWait).
	wait  time.Duration
	mu    sync.Mutex
	taken map[uploadPlace]int
	// freed is closed when a place is given back, for whoever waits for one.
	freed chan struct{}
}

// acquire takes all of the places or none, waiting a moment for them, and
// returns their release. It reports false when they did not come free in time,
// or the caller left while it waited.
func (places *uploadPlaces) acquire(ctx context.Context, wanted ...uploadPlace) (release func(), admitted bool) {
	wait := places.wait
	if wait <= 0 {
		wait = uploadWait
	}
	timer := time.NewTimer(wait)
	defer timer.Stop()
	for {
		freed := places.take(wanted)
		if freed == nil {
			return func() { places.give(wanted) }, true
		}
		select {
		case <-freed:
		case <-timer.C:
			return nil, false
		case <-ctx.Done():
			return nil, false
		}
	}
}

// take takes the places, or returns what is closed once it is worth asking
// again.
func (places *uploadPlaces) take(wanted []uploadPlace) (freed <-chan struct{}) {
	places.mu.Lock()
	defer places.mu.Unlock()
	for _, place := range wanted {
		if places.taken[place] >= place.limit {
			if places.freed == nil {
				places.freed = make(chan struct{})
			}
			return places.freed
		}
	}
	if places.taken == nil {
		places.taken = map[uploadPlace]int{}
	}
	for _, place := range wanted {
		places.taken[place]++
	}
	return nil
}

func (places *uploadPlaces) give(held []uploadPlace) {
	places.mu.Lock()
	defer places.mu.Unlock()
	for _, place := range held {
		if places.taken[place]--; places.taken[place] == 0 {
			delete(places.taken, place)
		}
	}
	if places.freed != nil {
		close(places.freed)
		places.freed = nil
	}
}

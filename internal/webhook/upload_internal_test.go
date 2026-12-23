package webhook

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
)

// The names are the contract with a workflow: a field sent once keeps its own,
// and no two files ever share one.
func TestFilesAreNamedByTheirFields(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		prefix       string
		fields, want []string
	}{
		{fields: []string{"cv"}, want: []string{"cv"}},
		{fields: []string{"photo", "cv", "photo"}, want: []string{"photo0", "cv", "photo1"}},
		{fields: []string{"photos[]"}, want: []string{"photos"}},
		{fields: []string{"photos[]", "photos[]"}, want: []string{"photos0", "photos1"}},
		{fields: []string{"photo0", "photo", "photo"}, want: []string{"photo0", "photo0_", "photo1"}},
		{fields: []string{"[]"}, want: []string{"file"}},
		{fields: []string{"[]", "file"}, want: []string{"file0", "file1"}},
		{prefix: "doc", fields: []string{"a", "b", "a"}, want: []string{"doc0", "doc1", "doc2"}},
	} {
		if got := (FileNaming{Prefix: test.prefix}).properties(test.fields); !slices.Equal(got, test.want) {
			t.Errorf("prefix %q, fields %v are named %v, want %v", test.prefix, test.fields, got, test.want)
		}
	}
}

// A signed upload is in memory before anybody knows who sent it. A workspace
// holds a few at once and not all of them for one address, another workspace is
// not held up by them, and a place is free again as soon as the body was dealt
// with.
func TestSignedUploadsInMemoryAreBounded(t *testing.T) {
	t.Parallel()
	handler := &Handler{limits: Limits{MaxBodyBytes: 4, MaxUploadBytes: 64}, uploads: uploadPlaces{wait: 20 * time.Millisecond}}
	send := func(tenantID, caller string) (*arrival, int) {
		request := httptest.NewRequest(http.MethodPost, "/", strings.NewReader("a body over four bytes"))
		upload := &arrival{
			ReadCloser: request.Body, connection: http.NewResponseController(httptest.NewRecorder()),
			places: &handler.uploads, grace: uploadGrace, tenantID: tenantID, caller: caller,
		}
		upload.started()
		request.Body = upload
		raw, status, err := handler.readSignedBody(request.WithContext(context.WithValue(request.Context(), arrivalKey{}, upload)))
		if err == nil && !bytes.Equal(raw, []byte("a body over four bytes")) {
			t.Errorf("read %q", raw)
		}
		return upload, status
	}
	var held []*arrival
	for index := range maxSignedUploads {
		upload, status := send("a", fmt.Sprintf("caller %d", index/maxCallerSignedUploads))
		if status != 0 {
			t.Fatalf("upload %d within the bound = %d", index, status)
		}
		held = append(held, upload)
		if index == maxCallerSignedUploads-1 {
			if _, status := send("a", "caller 0"); status != http.StatusServiceUnavailable {
				t.Errorf("an upload past its caller's bound = %d, want 503", status)
			}
		}
	}
	if _, status := send("a", "caller 9"); status != http.StatusServiceUnavailable {
		t.Errorf("an upload past the bound = %d, want 503", status)
	}
	if _, status := send("b", "caller 0"); status != 0 {
		t.Errorf("another workspace's upload = %d", status)
	}
	for _, release := range held[0].releases {
		release()
	}
	if _, status := send("a", "caller 9"); status != 0 {
		t.Errorf("an upload after one was done with = %d", status)
	}
}

// An upload is let in while the process, its workspace and its caller have
// room, waits a moment when one has not, and is forgotten when it is done.
func TestUploadsInProgressAreBounded(t *testing.T) {
	t.Parallel()
	places := &uploadPlaces{wait: 20 * time.Millisecond}
	begin := func(tenantID, caller string) (*arrival, error) {
		upload := &arrival{places: places, tenantID: tenantID, caller: caller}
		return upload, upload.begin(t.Context())
	}
	refused := func(what, tenantID, caller string) {
		t.Helper()
		_, err := begin(tenantID, caller)
		var refusal *bodyRefusal
		if !errors.As(err, &refusal) || refusal.status != http.StatusServiceUnavailable {
			t.Errorf("%s: %v, want a refusal with 503", what, err)
		}
	}
	var held []*arrival
	for tenant := range maxUploads / maxTenantUploads {
		for index := range maxTenantUploads {
			upload, err := begin(fmt.Sprint(tenant), fmt.Sprint(index/maxCallerUploads))
			if err != nil {
				t.Fatalf("upload %d of workspace %d: %v", index, tenant, err)
			}
			held = append(held, upload)
			if tenant == 0 && index == maxCallerUploads-1 {
				refused("a caller past its share", "0", "0")
			}
		}
		if tenant == 0 {
			refused("a workspace past its share", "0", "another")
		}
	}
	refused("a full process", "another", "0")

	places.wait = 10 * time.Second
	waited := make(chan error, 1)
	go func() {
		upload, err := begin("another", "0")
		if err == nil {
			err = upload.begin(t.Context())
			upload.releases[0]()
		}
		waited <- err
	}()
	time.Sleep(20 * time.Millisecond)
	for _, upload := range held {
		upload.releases[0]()
	}
	if err := <-waited; err != nil {
		t.Errorf("an upload that waited for a place: %v", err)
	}
	if len(places.taken) != 0 {
		t.Errorf("places are still counted: %v", places.taken)
	}
}

// What has arrived earns an upload more time, silence does not, and none has
// longer than the sweep leaves it.
func TestWhenTheRestOfAnUploadIsDue(t *testing.T) {
	t.Parallel()
	began := time.Now()
	for name, test := range map[string]struct {
		received  int64
		at, wants time.Duration
	}{
		"nothing came":               {0, 0, uploadGrace},
		"nothing came for a while":   {0, 20 * time.Second, uploadGrace},
		"all at once and then quiet": {8 << 20, time.Second, time.Second + uploadGrace},
		"at the slowest rate":        {60 * minUploadRate, 60 * time.Second, 60*time.Second + uploadGrace},
		"slower than that":           {30 * minUploadRate, 50 * time.Second, 30*time.Second + uploadGrace},
		"for too long":               {1 << 40, uploadArrival - time.Second, uploadArrival},
	} {
		upload := &arrival{grace: uploadGrace, began: began, received: test.received}
		if got := upload.due(began.Add(test.at)).Sub(began); got != test.wants {
			t.Errorf("%s: due after %s, want %s", name, got, test.wants)
		}
	}
}

// An upload that took too long is not called broken, and neither is one that is
// too large.
func TestWhyABodyWasNotReadIsSaid(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		cause  error
		status int
	}{
		"too slow":  {fmt.Errorf("multipart: NextPart: %w", os.ErrDeadlineExceeded), http.StatusRequestTimeout},
		"stopped":   {fmt.Errorf("multipart: NextPart: %w", errUploadStopped), http.StatusServiceUnavailable},
		"too large": {fmt.Errorf("multipart: NextPart: %w", &http.MaxBytesError{Limit: 5}), http.StatusRequestEntityTooLarge},
		"cut short": {io.ErrUnexpectedEOF, http.StatusBadRequest},
	} {
		var refusal *bodyRefusal
		if err := unreadable(test.cause); !errors.As(err, &refusal) || refusal.status != test.status {
			t.Errorf("%s: %v, want status %d", name, err, test.status)
		}
	}
}

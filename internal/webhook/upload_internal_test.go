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
		{prefix: "doc", fields: []string{"a", "b", "a"}, want: []string{"doc0", "doc1", "doc2"}},
	} {
		if got := (FileNaming{Prefix: test.prefix}).properties(test.fields); !slices.Equal(got, test.want) {
			t.Errorf("prefix %q, fields %v are named %v, want %v", test.prefix, test.fields, got, test.want)
		}
	}
}

// A signed upload is in memory before anybody knows who sent it. A workspace
// holds a few at once, another workspace is not held up by them, and a place
// is free again as soon as the body was dealt with.
func TestSignedUploadsInMemoryAreBounded(t *testing.T) {
	t.Parallel()
	handler := &Handler{limits: Limits{MaxBodyBytes: 4, MaxUploadBytes: 64}}
	send := func(tenantID string, patience time.Duration) (*http.Request, int) {
		request := httptest.NewRequest(http.MethodPost, "/", strings.NewReader("a body over four bytes"))
		ctx, cancel := context.WithTimeout(context.WithValue(request.Context(), uploadKey{}, tenantID), patience)
		t.Cleanup(cancel)
		request = request.WithContext(ctx)
		raw, status, err := handler.readSignedBody(request)
		if err == nil && !bytes.Equal(raw, []byte("a body over four bytes")) {
			t.Errorf("read %q", raw)
		}
		return request, status
	}
	var held []*http.Request
	for range maxSignedUploads {
		request, status := send("a", time.Second)
		if status != 0 {
			t.Fatalf("an upload within the bound = %d", status)
		}
		held = append(held, request)
	}
	if _, status := send("a", 20*time.Millisecond); status != http.StatusServiceUnavailable {
		t.Errorf("an upload past the bound = %d, want 503", status)
	}
	if _, status := send("b", time.Second); status != 0 {
		t.Errorf("another workspace's upload = %d", status)
	}
	if err := held[0].Body.Close(); err != nil {
		t.Fatal(err)
	}
	if _, status := send("a", time.Second); status != 0 {
		t.Errorf("an upload after one was done with = %d", status)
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
		"too large": {fmt.Errorf("multipart: NextPart: %w", &http.MaxBytesError{Limit: 5}), http.StatusRequestEntityTooLarge},
		"cut short": {io.ErrUnexpectedEOF, http.StatusBadRequest},
	} {
		var refusal *bodyRefusal
		if err := unreadable(test.cause); !errors.As(err, &refusal) || refusal.status != test.status {
			t.Errorf("%s: %v, want status %d", name, err, test.status)
		}
	}
}

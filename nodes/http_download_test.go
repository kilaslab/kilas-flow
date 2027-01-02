package nodes_test

import (
	"bytes"
	"context"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/binary"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// downloads is a store of files in a folder, whose files can be counted.
func downloads(t *testing.T) (engine.BinaryStore, func() int) {
	t.Helper()
	root := t.TempDir()
	store, err := binary.NewFileStore(root, 1<<30)
	if err != nil {
		t.Fatal(err)
	}
	return binary.For(store, "tenant-1", "exec-1"), func() int {
		files := 0
		if err := filepath.WalkDir(root, func(_ string, entry fs.DirEntry, err error) error {
			if err == nil && !entry.IsDir() {
				files++
			}
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return files
	}
}

// A file goes to the store as it arrives and is never in memory whole.
func TestHTTPRequestDoesNotHoldAFileInMemory(t *testing.T) {
	const megabytes = 32
	part := bytes.Repeat([]byte("0123456789abcdef"), 1<<16)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Length", strconv.Itoa(megabytes<<20))
		for range megabytes {
			if _, err := w.Write(part); err != nil {
				return
			}
		}
	}))
	defer server.Close()

	policy := localPolicy()
	policy.MaxResponseBytes = megabytes << 20
	store, files := downloads(t)
	var before runtime.MemStats
	runtime.ReadMemStats(&before)
	output, err := nodes.NewHTTPExecutor(policy).Execute(context.Background(),
		httpNode(map[string]any{"method": "GET", "url": server.URL + "/film.bin", "responseFormat": "file"}),
		workflow.NodeInput{}, engine.Request{Binaries: store})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	var after runtime.MemStats
	runtime.ReadMemStats(&after)
	if taken := (after.TotalAlloc - before.TotalAlloc) >> 20; taken > megabytes/4 {
		t.Errorf("%d MB were taken for a file of %d MB", taken, megabytes)
	}
	reference := output[0][0].Binary["data"]
	if reference.Size != megabytes<<20 || files() != 1 {
		t.Fatalf("stored %+v, %d files", reference, files())
	}
	stored, _, err := store.Get(reference.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer stored.Close()
	if contents, err := io.ReadAll(stored); err != nil || !bytes.Equal(contents, bytes.Repeat(part, megabytes)) {
		t.Errorf("the stored file is not what was sent (%v)", err)
	}
}

// A download that does not end well is an error and leaves no part of itself.
func TestHTTPRequestLeavesNoPartOfAFileBehind(t *testing.T) {
	t.Parallel()

	part := strings.Repeat("x", 1<<20)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/zip")
		if r.URL.Path != "/large" {
			w.Header().Set("Content-Length", strconv.Itoa(3<<20))
		}
		_, _ = io.WriteString(w, part)
		w.(http.Flusher).Flush()
		switch r.URL.Path {
		case "/large":
			for r.Context().Err() == nil { // Ends when the step hangs up.
				if _, err := io.WriteString(w, part); err != nil {
					return
				}
			}
		case "/cancelled":
			<-r.Context().Done()
		case "/broken":
			panic(http.ErrAbortHandler)
		}
	}))
	defer server.Close()

	policy := localPolicy()
	policy.MaxResponseBytes = 4 << 20
	for path, want := range map[string]string{
		"/large":     "the response is larger than the 4194304 bytes this server reads",
		"/broken":    "read response: unexpected EOF",
		"/cancelled": "read response: context canceled",
	} {
		ctx, cancel := context.WithCancel(context.Background())
		store, files := downloads(t)
		if path == "/cancelled" {
			go func() {
				for ctx.Err() == nil && files() == 0 {
					time.Sleep(time.Millisecond)
				}
				cancel()
			}()
		}
		output, err := nodes.NewHTTPExecutor(policy).Execute(ctx,
			httpNode(map[string]any{"method": "GET", "url": server.URL + path}),
			workflow.NodeInput{}, engine.Request{Binaries: store})
		cancel()
		if err == nil || !strings.Contains(err.Error(), want) || strings.Contains(err.Error(), "store response") {
			t.Errorf("%s: %v, %v; want an error with %q that does not blame the store", path, output, err, want)
		}
		if left := files(); left != 0 {
			t.Errorf("%s: %d files were left behind", path, left)
		}
	}
}

// The steps after a download need to know whose file it is, and the item came
// out empty.
func TestHTTPRequestKeepsTheItemBesideItsFile(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write([]byte("png"))
	}))
	defer server.Close()
	store, _ := downloads(t)
	given := map[string]any{"name": "Ada"}
	output, err := nodes.NewHTTPExecutor(localPolicy()).Execute(context.Background(),
		httpNode(map[string]any{"method": "GET", "url": server.URL + "/a.png", "responseFormat": "file"}),
		workflow.NodeInput{"main": {{JSON: given}}}, engine.Request{Binaries: store})
	if err != nil {
		t.Fatal(err)
	}
	if item := output[0][0]; item.JSON["name"] != "Ada" || item.Binary["data"].ID == "" {
		t.Errorf("item = %+v, want the name and the file", item)
	}
	if len(given) != 1 {
		t.Errorf("the item before the step changed: %v", given)
	}
}

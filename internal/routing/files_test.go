package routing_test

import (
	"bytes"
	"crypto/sha256"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/binary"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/routing"
	"github.com/kilaslab/kilas-flow/internal/runmemory"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// An upload has the whole file in its request, so the step asks for the memory of it
// first, and gives it back for the next item.
func TestAnUploadAsksForTheMemoryOfItsFile(t *testing.T) {
	const size = 3 << 20
	contents := bytes.Repeat([]byte("0123456789abcdef"), size/16)
	uploads := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		file, _, err := r.FormFile("text")
		if err != nil {
			t.Error(err)
			return
		}
		sum := sha256.New()
		if _, err := io.Copy(sum, file); err != nil || [32]byte(sum.Sum(nil)) != sha256.Sum256(contents) {
			t.Errorf("the file arrived changed, %v", err)
		}
		uploads++
		_, _ = io.WriteString(w, `{"ok":true}`)
	}))
	defer server.Close()

	files, err := binary.NewFileStore(t.TempDir(), 2*size)
	if err != nil {
		t.Fatal(err)
	}
	store := binary.For(files, "tenant-1", "exec-1")
	reference, err := store.Put("photo.png", "image/png", bytes.NewReader(contents))
	if err != nil {
		t.Fatal(err)
	}
	reference.Size = 1 << 50 // The store knows the size.
	item := workflow.Item{JSON: map[string]any{}, Binary: map[string]workflow.BinaryRef{"data": reference}}
	description := packRouting(server.URL)
	description.Properties["text"] = routing.Routing{Send: &routing.Send{Type: "binary", Property: "text"}}
	test := newHarness(t, localPolicy(), description)
	ir := packNode(t, test.registry, map[string]any{"resource": "message", "operation": "send", "chatId": "1", "text": "data"}, map[string]string{"httpHeaderAuth": "cred-1"})
	run := func(room int64) (int64, error) {
		account := runmemory.New(room, false).Account()
		defer account.Close()
		ctx, _ := runmemory.Begin(t.Context(), account)
		_, err := test.executor.Execute(ctx, ir, workflow.NodeInput{"main": {item, item}}, engine.Request{Binaries: store, Credentials: headerCredential()})
		return account.Data(), err
	}
	if _, err := run(size - 1); !runmemory.Refused(err) || uploads != 0 {
		t.Errorf("%v after %d uploads, want a refusal before the first", err, uploads)
	}
	if left, err := run(size + 1<<20); err != nil || uploads != 2 || left != 0 {
		t.Errorf("%v after %d uploads, and %d bytes are not given back", err, uploads, left)
	}
}

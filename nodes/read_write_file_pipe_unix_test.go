//go:build unix

package nodes_test

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// A command of the tenant's can put a named pipe in the folder. Opening one waits for
// somebody at its other end, past the run's time limit and its cancel, with a place of
// the queue that every tenant shares.
func TestReadWriteFileDoesNotWaitForANamedPipe(t *testing.T) {
	t.Parallel()
	fixture := newFilesFixture(t, 1<<20)
	folder := filepath.Join(fixture.root, "tenant-a")
	if err := os.MkdirAll(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	pipe := filepath.Join(folder, "pipe")
	if err := syscall.Mkfifo(pipe, 0o600); err != nil {
		t.Skip("no named pipes here:", err)
	}
	item := workflow.Item{JSON: map[string]any{}, Binary: map[string]workflow.BinaryRef{
		"data": putFile(t, fixture.binaries("tenant-a"), "a.txt", "text/plain", []byte("hello")),
	}}
	for name, options := range map[string]map[string]any{"write": {}, "append": {"append": true}} {
		ended := make(chan error, 1)
		go func() {
			_, err := fixture.run(t, "tenant-a", map[string]any{"operation": "write", "fileName": "/pipe", "options": options}, item)
			ended <- err
		}()
		select {
		case err := <-ended:
			wantErrorContaining(t, err, "pipe")
		case <-time.After(5 * time.Second):
			t.Errorf("%s to a pipe still waits", name)
			// Lets it go.
			if reader, err := os.OpenFile(pipe, os.O_RDONLY|syscall.O_NONBLOCK, 0); err == nil {
				<-ended
				_ = reader.Close()
			}
		}
	}
	_, err := fixture.run(t, "tenant-a", readParameters("/pipe"))
	wantErrorContaining(t, err, "pipe")
}

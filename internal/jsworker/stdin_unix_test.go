//go:build unix

package jsworker

import (
	"io"
	"os"
	"syscall"
	"testing"
	"time"
)

// A file that can take a deadline is one the poller waits on.
func TestAWorkerWaitsForItsServerInThePoller(t *testing.T) {
	read, write, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer write.Close()
	// As a worker is handed it: a descriptor in blocking mode, new to this
	// process.
	fd, err := syscall.Dup(int(read.Fd()))
	if err != nil {
		t.Fatal(err)
	}
	read.Close()
	handed := os.NewFile(uintptr(fd), "stdin")
	if err := handed.SetReadDeadline(time.Now()); err == nil {
		t.Fatal("the descriptor a worker is handed can already be polled")
	}
	in, ok := polled(handed).(*os.File)
	if !ok {
		t.Fatal("polled() is not a file")
	}
	defer in.Close()
	// Neither file holds the other's descriptor.
	if err := handed.Close(); err != nil {
		t.Fatal(err)
	}
	if err := in.SetReadDeadline(time.Now().Add(10 * time.Second)); err != nil {
		t.Fatalf("the worker's stdin cannot be polled: %v", err)
	}
	if _, err := write.WriteString("frame"); err != nil {
		t.Fatal(err)
	}
	text := make([]byte, 5)
	if _, err := io.ReadFull(in, text); err != nil || string(text) != "frame" {
		t.Errorf("read %q, %v", text, err)
	}
	// The end of the stream, which is how a server ends its worker.
	write.Close()
	if n, err := in.Read(text); n != 0 || err != io.EOF {
		t.Errorf("read %d bytes, %v, want the end of the stream", n, err)
	}
}

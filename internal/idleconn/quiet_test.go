//go:build unix

package idleconn_test

import (
	"net"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/idleconn"
)

func TestQuietNoticesAConnectionTheOtherSideEnded(t *testing.T) {
	t.Parallel()

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	for name, end := range map[string]func(net.Conn){
		"closed":  func(server net.Conn) { _ = server.Close() },
		"a word":  func(server net.Conn) { _, _ = server.Write([]byte("E")) },
		"a reset": func(server net.Conn) { _ = server.(*net.TCPConn).SetLinger(0); _ = server.Close() },
	} {
		client, err := net.Dial("tcp", listener.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		server, err := listener.Accept()
		if err != nil {
			t.Fatal(err)
		}
		if !idleconn.Quiet(client) {
			t.Errorf("%s: an open connection was called closed", name)
		}
		end(server)
		deadline := time.Now().Add(2 * time.Second)
		for idleconn.Quiet(client) && time.Now().Before(deadline) {
			time.Sleep(time.Millisecond)
		}
		if idleconn.Quiet(client) {
			t.Errorf("%s: still called open", name)
		}
		_ = client.Close()
		_ = server.Close()
	}
}

// A driver may leave a reader blocked on a connection it has finished with.
// Looking at the socket must not wait for it.
func TestQuietDoesNotWaitForAReader(t *testing.T) {
	t.Parallel()

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	client, err := net.Dial("tcp", listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	go func() { _, _ = client.Read(make([]byte, 1)) }()
	time.Sleep(20 * time.Millisecond)
	answered := make(chan bool, 1)
	go func() { answered <- idleconn.Quiet(client) }()
	select {
	case quiet := <-answered:
		if !quiet {
			t.Error("an open connection was called closed")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Quiet waited for the reader")
	}
}

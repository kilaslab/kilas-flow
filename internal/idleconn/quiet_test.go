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

// Package nobody gives tests an address where nobody answers.
package nobody

import (
	"net"
	"testing"
)

// Address is a loopback address that refuses every connection until the test is
// over. A port that was only listened on and closed may be handed out again, and
// then another test's server answers there. This one stays taken: it is the near
// end of a connection, which nobody can listen on or reach.
func Address(t testing.TB) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Listen() error = %v", err)
	}
	defer listener.Close()
	taken, err := net.Dial("tcp", listener.Addr().String())
	if err != nil {
		t.Fatalf("Dial() error = %v", err)
	}
	t.Cleanup(func() { _ = taken.Close() })
	other, err := listener.Accept()
	if err != nil {
		t.Fatalf("Accept() error = %v", err)
	}
	t.Cleanup(func() { _ = other.Close() })
	return taken.LocalAddr().String()
}

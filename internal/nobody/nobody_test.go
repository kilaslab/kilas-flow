package nobody_test

import (
	"net"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/nobody"
)

func TestNobodyAnswersThere(t *testing.T) {
	address := nobody.Address(t)
	for range 2 {
		if connection, err := net.Dial("tcp", address); err == nil {
			_ = connection.Close()
			t.Fatal("somebody answers")
		}
	}
	// And nobody else gets the port while the test runs.
	if listener, err := net.Listen("tcp", address); err == nil {
		_ = listener.Close()
		t.Error("the port is free for others")
	}
}

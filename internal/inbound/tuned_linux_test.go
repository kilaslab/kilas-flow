package inbound_test

import (
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"syscall"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/inbound"
)

// The system takes over the size, and decides again itself once a large body is read.
func TestTheSystemSizesTheBufferOfWhatIsRead(t *testing.T) {
	const bufferLock, receive = 72, 2
	option := func(connection net.Conn, name int) (value int) {
		raw, err := connection.(*net.TCPConn).SyscallConn()
		if err != nil {
			t.Error(err)
			return 0
		}
		_ = raw.Control(func(fd uintptr) { value, err = syscall.GetsockoptInt(int(fd), syscall.SOL_SOCKET, name) })
		if err != nil {
			value = -1
		}
		return value
	}
	var accepted net.Conn
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		defer func() { _, _ = io.Copy(io.Discard, r.Body) }()
		// Linux doubles the size, for what it needs beside the data.
		if size := option(accepted, syscall.SO_RCVBUF); size != 2*small {
			t.Errorf("the buffer has %d bytes, want %d", size, 2*small)
		}
		locked := option(accepted, bufferLock)
		if locked == -1 {
			t.Log("this system can't size it again")
			return
		}
		inbound.Reads(r.Context())
		if now := option(accepted, bufferLock); locked&receive == 0 || now&receive != 0 {
			t.Errorf("the size was kept: %d before it was read and %d then", locked, now)
		}
	}))
	server.Listener = kept{server.Listener, &accepted}
	inbound.Bound(server.Config, small)
	server.Start()
	defer server.Close()
	response, err := http.Post(server.URL, "text/plain", strings.NewReader(strings.Repeat("x", 1<<20)))
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, response.Body)
	_ = response.Body.Close()
}

// kept is a listener that hands out the connection it accepted last.
type kept struct {
	net.Listener
	last *net.Conn
}

func (listener kept) Accept() (net.Conn, error) {
	connection, err := listener.Listener.Accept()
	if err == nil {
		*listener.last = connection
	}
	return connection, err
}

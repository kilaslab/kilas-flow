//go:build linux

package codingagent

import (
	"errors"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// rawConnect reaches an address over a kind of socket, as a program that ignores
// every proxy would.
func rawConnect(kind, address string) error {
	open := map[string][3]int{
		"tcp": {unix.AF_INET, unix.SOCK_STREAM, 0}, "mptcp": {unix.AF_INET, unix.SOCK_STREAM, unix.IPPROTO_MPTCP},
		"udp": {unix.AF_INET, unix.SOCK_DGRAM, 0}, "fastopen": {unix.AF_INET, unix.SOCK_STREAM, 0},
		"unix": {unix.AF_UNIX, unix.SOCK_STREAM, 0}, "vsock": {unix.AF_VSOCK, unix.SOCK_STREAM, 0}, "packet": {unix.AF_PACKET, unix.SOCK_RAW, 0},
	}[kind]
	fd, err := unix.Socket(open[0], open[1], open[2])
	if err != nil {
		return err
	}
	defer unix.Close(fd)
	var target unix.Sockaddr = &unix.SockaddrUnix{Name: address}
	if open[0] == unix.AF_INET {
		resolved, err := net.ResolveTCPAddr("tcp4", address)
		if err != nil {
			return err
		}
		target = &unix.SockaddrInet4{Port: resolved.Port, Addr: [4]byte(resolved.IP.To4())}
	}
	if open[0] == unix.AF_VSOCK || open[0] == unix.AF_PACKET {
		return nil
	}
	_ = unix.SetsockoptTimeval(fd, unix.SOL_SOCKET, unix.SO_SNDTIMEO, &unix.Timeval{Sec: 2})
	if kind == "fastopen" {
		return unix.Sendto(fd, []byte("x"), unix.MSG_FASTOPEN, target)
	}
	return unix.Connect(fd, target)
}

// Landlock sees a plain TCP connection. The rest is closed by the filter and,
// where there is one, by the run's own network.
func TestNoKindOfSocketLeavesTheRun(t *testing.T) {
	t.Parallel()
	server, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	path := filepath.Join(t.TempDir(), "service.sock")
	service, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	defer service.Close()
	reached := make(chan string, 10)
	for _, listener := range []net.Listener{server, service} {
		go func() {
			for {
				connection, err := listener.Accept()
				if err != nil {
					return
				}
				connection.Close()
				reached <- listener.Addr().String()
			}
		}()
	}
	address := server.Addr().String()
	if err := rawConnect("tcp", address); err != nil {
		t.Fatalf("the test's own connection failed: %v", err)
	}
	<-reached
	orders := []string{"raw-connect unix " + path}
	for _, kind := range []string{"tcp", "mptcp", "udp", "fastopen", "vsock", "packet"} {
		orders = append(orders, "raw-connect "+kind+" "+address)
	}
	local, request := fakeRun(t, nil, orders...)
	text := mustRun(t, local, request).Text
	for _, order := range orders {
		wantLines(t, text, order+": refused")
	}
	select {
	case name := <-reached:
		t.Errorf("%s was reached", name)
	case <-time.After(50 * time.Millisecond):
	}
}

// A port that landlock allows is allowed on every address, so only the run's own
// network keeps another machine's out. The proxy's port is served here by
// somebody else, and must not be met.
func TestARunsOwnNetworkHoldsNothingOfThisMachines(t *testing.T) {
	if !isolates() {
		t.Skip("this machine gives a process no network of its own")
	}
	server, err := net.Listen("tcp4", net.JoinHostPort("127.0.0.1", itoa(modelPort)))
	if err != nil {
		t.Skipf("the port is taken: %v", err)
	}
	defer server.Close()
	accepted := make(chan struct{}, 1)
	go func() {
		if connection, err := server.Accept(); err == nil {
			connection.Close()
			accepted <- struct{}{}
		}
	}()
	local, request := fakeRun(t, nil, "raw-connect tcp "+server.Addr().String())
	// It connects: to the run's own proxy.
	wantLines(t, mustRun(t, local, request).Text, "raw-connect tcp "+server.Addr().String()+": ok")
	select {
	case <-accepted:
		t.Error("the agent reached a server of this machine's")
	case <-time.After(50 * time.Millisecond):
	}
}

func TestTheFilterKnowsEveryRefusal(t *testing.T) {
	for _, run := range []reach{{}, {unixSockets: true, signals: true, ipc: true}} {
		if size := len(callFilter(run)); size == 0 || size > unix.BPF_MAXINSNS {
			t.Errorf("the filter has %d instructions", size)
		}
	}
	if err := rawConnect("unix", "/nowhere/at/all"); !errors.Is(err, unix.ENOENT) {
		t.Errorf("this process was filtered: %v", err)
	}
}

// peek looks into another process: its memory, its descriptors, and by tracing
// it. It succeeds if any way does.
func peek(pid int) error {
	word := make([]byte, 8)
	local := []unix.Iovec{{Base: &word[0]}}
	local[0].SetLen(len(word))
	// Address 0 is never mapped: EFAULT means the door was open.
	_, memory := unix.ProcessVMReadv(pid, local, []unix.RemoteIovec{{Base: 0, Len: len(word)}}, 0)
	if errors.Is(memory, unix.EFAULT) {
		return nil
	}
	if process, err := unix.PidfdOpen(pid, 0); err == nil {
		defer unix.Close(process)
		if fd, err := unix.PidfdGetfd(process, 0, 0); err == nil {
			unix.Close(fd)
			return nil
		}
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if unix.PtraceSeize(pid) == nil {
		_ = unix.PtraceDetach(pid)
		return nil
	}
	return memory
}

func TestAnAgentCannotLookIntoTheServer(t *testing.T) {
	t.Parallel()
	if err := peek(os.Getpid()); err != nil {
		t.Fatalf("this process cannot look into itself, so the test proves nothing: %v", err)
	}
	order := "peek " + itoa(os.Getpid())
	local, request := fakeRun(t, nil, order)
	wantLines(t, mustRun(t, local, request).Text, order+": refused")
}

func TestAnAgentKeepsNoCapabilityForLater(t *testing.T) {
	t.Parallel()
	local, request := fakeRun(t, nil, "run grep CapInh /proc/$PPID/status")
	local.options.ReadPaths = []string{"/proc"}
	wantLines(t, mustRun(t, local, request).Text, "CapInh:\t0000000000000000")
}

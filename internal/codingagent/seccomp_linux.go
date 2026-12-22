package codingagent

import (
	"errors"
	"fmt"
	"runtime"
	"unsafe"

	"golang.org/x/sys/unix"
)

// The sockets landlock does not see are closed by a system call filter: it
// governs plain TCP connections, and a program that may open any socket reaches
// the same places over MPTCP, UDP or a socket family of the machine's own.

// filterArch is this build's architecture as the filter reads it. One that is
// missing here cannot confine an agent.
var filterArch = map[string]uint32{
	"amd64": unix.AUDIT_ARCH_X86_64, "arm64": unix.AUDIT_ARCH_AARCH64, "riscv64": unix.AUDIT_ARCH_RISCV64,
}[runtime.GOARCH]

const (
	filterAllow = uint32(unix.SECCOMP_RET_ALLOW)
	filterDeny  = uint32(unix.SECCOMP_RET_ERRNO) | uint32(unix.EACCES)
	filterNone  = uint32(unix.SECCOMP_RET_ERRNO) | uint32(unix.ENOSYS)
	socketType  = 0xf // SOCK_CLOEXEC and SOCK_NONBLOCK are above it.
)

func filterLoad(offset uint32) unix.SockFilter {
	return unix.SockFilter{Code: unix.BPF_LD | unix.BPF_W | unix.BPF_ABS, K: offset}
}

// filterArgument loads the low half of a call's argument; every one looked at
// is a C int.
func filterArgument(index uint32) unix.SockFilter { return filterLoad(16 + 8*index) }

func filterReturn(value uint32) unix.SockFilter {
	return unix.SockFilter{Code: unix.BPF_RET | unix.BPF_K, K: value}
}

// filterIf skips yes instructions when the test holds and no when it does not.
func filterIf(test uint16, value uint32, yes, no int) unix.SockFilter {
	return unix.SockFilter{Code: unix.BPF_JMP | test | unix.BPF_K, Jt: uint8(yes), Jf: uint8(no), K: value}
}

// oneOf answers with allow when the loaded value is listed, and refuses it
// otherwise.
func oneOf(values ...uint32) []unix.SockFilter {
	var program []unix.SockFilter
	for index, value := range values {
		program = append(program, filterIf(unix.BPF_JEQ, value, len(values)-index, 0))
	}
	return append(program, filterReturn(filterDeny), filterReturn(filterAllow))
}

// socketFilter lets a program open TCP sockets, ask about the machine's network
// interfaces, and nothing else. unixSockets says that landlock decides which
// Unix sockets may be connected to; where it cannot, none may be opened, since a
// Docker socket is one connect away from the whole host.
func socketFilter(unixSockets bool) []unix.SockFilter {
	onUnix := filterDeny
	if unixSockets {
		onUnix = filterAllow
	}
	masked := unix.SockFilter{Code: unix.BPF_ALU | unix.BPF_AND | unix.BPF_K, K: socketType}

	netlink := append([]unix.SockFilter{filterArgument(2)}, oneOf(unix.NETLINK_ROUTE)...)
	internet := append([]unix.SockFilter{filterArgument(1), masked, filterIf(unix.BPF_JEQ, unix.SOCK_STREAM, 1, 0), filterReturn(filterDeny), filterArgument(2)},
		oneOf(0, unix.IPPROTO_TCP)...)
	socket := []unix.SockFilter{
		filterArgument(0),
		filterIf(unix.BPF_JEQ, unix.AF_UNIX, 0, 1), filterReturn(onUnix),
		filterIf(unix.BPF_JEQ, unix.AF_NETLINK, 0, len(netlink)),
	}
	socket = append(socket, netlink...)
	socket = append(socket,
		filterIf(unix.BPF_JEQ, unix.AF_INET, 2, 0), filterIf(unix.BPF_JEQ, unix.AF_INET6, 1, 0), filterReturn(filterDeny))
	socket = append(socket, internet...)

	// A pair is how programs talk to their children. One of datagrams could be
	// pointed at another socket later.
	pair := append([]unix.SockFilter{filterArgument(1), masked}, oneOf(unix.SOCK_STREAM, unix.SOCK_SEQPACKET)...)
	if unixSockets {
		pair = []unix.SockFilter{filterReturn(filterAllow)}
	}
	// Sending with this flag opens a TCP connection without a connect.
	notFastOpen := func(flags uint32) []unix.SockFilter {
		return []unix.SockFilter{filterArgument(flags), filterIf(unix.BPF_JSET, unix.MSG_FASTOPEN, 0, 1), filterReturn(filterDeny), filterReturn(filterAllow)}
	}
	absent := []unix.SockFilter{filterReturn(filterNone)}

	program := []unix.SockFilter{
		filterLoad(4), filterIf(unix.BPF_JEQ, filterArch, 1, 0), filterReturn(filterDeny),
		filterLoad(0),
	}
	if runtime.GOARCH == "amd64" {
		// The x32 calls share the architecture and not the numbers.
		program = append(program, filterIf(unix.BPF_JGE, 0x40000000, 0, 1), filterReturn(filterDeny))
	}
	for _, call := range []struct {
		number uint32
		answer []unix.SockFilter
	}{
		{unix.SYS_SOCKET, socket},
		{unix.SYS_SOCKETPAIR, pair},
		{unix.SYS_SENDTO, notFastOpen(3)},
		{unix.SYS_SENDMSG, notFastOpen(2)},
		{unix.SYS_SENDMMSG, notFastOpen(3)},
		// Its rings open sockets out of a filter's sight.
		{unix.SYS_IO_URING_SETUP, absent},
		{unix.SYS_IO_URING_ENTER, absent},
		{unix.SYS_IO_URING_REGISTER, absent},
	} {
		program = append(program, filterIf(unix.BPF_JEQ, call.number, 0, len(call.answer)))
		program = append(program, call.answer...)
	}
	// Looking into other processes and the keys this user keeps in the kernel.
	// The domain refuses the first already; no agent's work needs either.
	for _, number := range []uint32{
		unix.SYS_PTRACE, unix.SYS_PROCESS_VM_READV, unix.SYS_PROCESS_VM_WRITEV, unix.SYS_PIDFD_GETFD, unix.SYS_SETNS,
		unix.SYS_ADD_KEY, unix.SYS_REQUEST_KEY, unix.SYS_KEYCTL, unix.SYS_BPF, unix.SYS_PERF_EVENT_OPEN,
	} {
		program = append(program, filterIf(unix.BPF_JEQ, number, 0, 1), filterReturn(filterDeny))
	}
	return append(program, filterReturn(filterAllow))
}

// filterThread puts the filter on the calling thread, which has given up gaining
// privileges.
func filterThread(unixSockets bool) error {
	if filterArch == 0 {
		return errors.New("this processor architecture has no system call filter here")
	}
	filter := socketFilter(unixSockets)
	program := unix.SockFprog{Len: uint16(len(filter)), Filter: &filter[0]}
	if _, _, errno := unix.Syscall(unix.SYS_PRCTL, unix.PR_SET_SECCOMP, unix.SECCOMP_MODE_FILTER, uintptr(unsafe.Pointer(&program))); errno != 0 {
		return fmt.Errorf("the system call filter was refused (%w)", errno)
	}
	return nil
}

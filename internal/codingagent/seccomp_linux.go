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
	filterNever = uint32(unix.SECCOMP_RET_ERRNO) | uint32(unix.EPERM)
	filterPlain = uint32(unix.SECCOMP_RET_ERRNO) | uint32(unix.EOPNOTSUPP)
	// filterAsk hands the call to the run's supervisor; see warden.
	filterAsk  = uint32(unix.SECCOMP_RET_USER_NOTIF)
	socketType = 0xf // SOCK_CLOEXEC and SOCK_NONBLOCK are above it.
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

// reach is what the rest of a run's confinement already decides, so that the
// filter need not.
type reach struct {
	// unixSockets says that landlock decides which Unix sockets may be connected
	// to; where it cannot, none may be opened, since a Docker socket is one
	// connect away from the whole host.
	unixSockets bool
	// signals says that landlock keeps signals inside the run.
	signals bool
	// ipc says that the run has System V and POSIX queues of its own.
	ipc bool
	// memoryFiles says that files that are memory alone may be made.
	memoryFiles bool
}

// callFilter lets a program open TCP sockets, ask about the machine's network
// interfaces, and open no other socket. Of the calls that act on a file or a
// process without opening it, which landlock does not see, it refuses those no
// agent's work needs and hands the others to the run's supervisor.
func callFilter(run reach) []unix.SockFilter {
	unixSockets := run.unixSockets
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
	// Calls newer than this list, of which some change a file by its path. A
	// program that asks for one falls back to what the kernel had before it.
	program = append(program, filterIf(unix.BPF_JGT, newestCall, 0, 1), filterReturn(filterNone))

	// The process a call acts on: 0 is the one that calls.
	self := []unix.SockFilter{filterArgument(0), filterIf(unix.BPF_JEQ, 0, 1, 0), filterReturn(filterNever), filterReturn(filterAllow)}
	// Another process's limits may be read, and not set: with no new ones given.
	limits := []unix.SockFilter{
		filterArgument(0), filterIf(unix.BPF_JEQ, 0, 4, 0),
		filterArgument(2), filterIf(unix.BPF_JEQ, 0, 0, 3),
		filterLoad(16 + 8*2 + 4), filterIf(unix.BPF_JEQ, 0, 0, 1),
		filterReturn(filterAllow), filterReturn(filterNever),
	}
	// By process or group, and only the caller's own; every process of the user
	// is a third way to say it.
	priority := func(everybody uint32) []unix.SockFilter {
		return []unix.SockFilter{
			filterArgument(0), filterIf(unix.BPF_JEQ, everybody, 2, 0),
			filterArgument(1), filterIf(unix.BPF_JEQ, 0, 1, 0), filterReturn(filterNever), filterReturn(filterAllow),
		}
	}
	// A file's owner may ask much of it through a descriptor that only reads, and
	// a filesystem more: btrfs makes and copies whole subvolumes so. Of the kinds
	// of request that are for files, only those that ask or copy pass.
	control := []unix.SockFilter{filterArgument(1), {Code: unix.BPF_ALU | unix.BPF_AND | unix.BPF_K, K: 0xff00}}
	for index := range fileControls {
		control = append(control, filterIf(unix.BPF_JEQ, fileControls[index]<<8, len(fileControls)-index, 0))
	}
	control = append(control, filterReturn(filterAllow), filterArgument(1))
	control = append(control, oneOf(harmlessControls...)...)
	if !run.signals {
		// A signal can also be ordered, for when a descriptor has something.
		order := []unix.SockFilter{
			filterArgument(1), filterIf(unix.BPF_JEQ, ownerOfFile, 1, 0), filterIf(unix.BPF_JEQ, unix.SIOCSPGRP, 0, 1), filterReturn(filterNever),
		}
		control = append(order, control...)
		command := []unix.SockFilter{
			filterArgument(1), filterIf(unix.BPF_JEQ, unix.F_SETOWN, 3, 0), filterIf(unix.BPF_JEQ, unix.F_SETOWN_EX, 2, 0),
			filterIf(unix.BPF_JEQ, unix.F_SETSIG, 1, 0), filterReturn(filterAllow), filterReturn(filterNever),
		}
		program = append(program, filterIf(unix.BPF_JEQ, unix.SYS_FCNTL, 0, len(command)))
		program = append(program, command...)
	}
	// A namespace of its own is where a program moves mounts and names about: a
	// path would then mean one thing to it and another to its supervisor.
	sameSpaces := []unix.SockFilter{filterArgument(0), filterIf(unix.BPF_JSET, namespaces, 0, 1), filterReturn(filterNever), filterReturn(filterAllow)}
	sameSpacesNorTime := []unix.SockFilter{
		filterArgument(0), filterIf(unix.BPF_JSET, namespaces|unix.CLONE_NEWTIME, 0, 1), filterReturn(filterNever), filterReturn(filterAllow),
	}

	for _, call := range []struct {
		number uint32
		answer []unix.SockFilter
	}{
		{unix.SYS_CLONE, sameSpaces},
		{unix.SYS_UNSHARE, sameSpacesNorTime},
		// It takes its flags out of a filter's sight. C libraries go on with
		// clone.
		{unix.SYS_CLONE3, absent},
		{unix.SYS_PRLIMIT64, limits},
		{unix.SYS_SETPRIORITY, priority(unix.PRIO_USER)},
		{unix.SYS_IOPRIO_SET, priority(ioPriorityUser)},
		{unix.SYS_SCHED_SETAFFINITY, self},
		{unix.SYS_SCHED_SETATTR, self},
		{unix.SYS_SCHED_SETPARAM, self},
		{unix.SYS_SCHED_SETSCHEDULER, self},
		{unix.SYS_IOCTL, control},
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
		unix.SYS_MOVE_PAGES, unix.SYS_MIGRATE_PAGES, unix.SYS_PROCESS_MADVISE, unix.SYS_PROCESS_MRELEASE, unix.SYS_FANOTIFY_INIT,
		unix.SYS_MOUNT, unix.SYS_UMOUNT2, unix.SYS_PIVOT_ROOT, unix.SYS_CHROOT, unix.SYS_OPEN_TREE, unix.SYS_OPEN_TREE_ATTR,
		unix.SYS_MOVE_MOUNT, unix.SYS_MOUNT_SETATTR, unix.SYS_FSOPEN, unix.SYS_FSCONFIG, unix.SYS_FSMOUNT, unix.SYS_FSPICK,
	} {
		program = append(program, filterIf(unix.BPF_JEQ, number, 0, 1), filterReturn(filterDeny))
	}
	answer := func(value uint32, numbers ...uint32) {
		for _, number := range numbers {
			program = append(program, filterIf(unix.BPF_JEQ, number, 0, 1), filterReturn(value))
		}
	}
	answer(filterAsk, askedCalls...)
	if !run.signals {
		answer(filterAsk, signalCalls...)
	}
	answer(filterNone, oldTimeCalls...)
	// Programs copy these where a filesystem has them and go on where not.
	answer(filterPlain,
		unix.SYS_SETXATTR, unix.SYS_LSETXATTR, unix.SYS_FSETXATTR, unix.SYS_SETXATTRAT,
		unix.SYS_REMOVEXATTR, unix.SYS_LREMOVEXATTR, unix.SYS_FREMOVEXATTR, unix.SYS_REMOVEXATTRAT)
	if !run.ipc {
		// They belong to the user, outlive the run, and count against the
		// machine's total.
		answer(filterNone,
			unix.SYS_SHMGET, unix.SYS_SHMAT, unix.SYS_SHMCTL,
			unix.SYS_SEMGET, unix.SYS_SEMOP, unix.SYS_SEMTIMEDOP, unix.SYS_SEMCTL,
			unix.SYS_MSGGET, unix.SYS_MSGSND, unix.SYS_MSGRCV, unix.SYS_MSGCTL,
			unix.SYS_MQ_OPEN, unix.SYS_MQ_UNLINK)
	}
	if !run.memoryFiles {
		// memfd_secret, which has one number everywhere and no name on some.
		answer(filterNone, unix.SYS_MEMFD_CREATE, 447)
	}
	return append(program, filterReturn(filterAllow))
}

const (
	// newestCall is the last system call this file was written with in view,
	// open_tree_attr of Linux 6.15.
	newestCall = unix.SYS_OPEN_TREE_ATTR
	// IOPRIO_WHO_USER and FIOSETOWN, which x/sys does not name.
	ioPriorityUser = 3
	ownerOfFile    = 0x8901

	namespaces = unix.CLONE_NEWUSER | unix.CLONE_NEWNS | unix.CLONE_NEWPID | unix.CLONE_NEWNET | unix.CLONE_NEWIPC | unix.CLONE_NEWUTS | unix.CLONE_NEWCGROUP
)

// fileControls are the kinds of ioctl that act on files: of every filesystem
// ('X', 'f', 'v'), of btrfs, which lent its own to the others (0x94), and of
// bcachefs, f2fs, vfat and ocfs2.
var fileControls = []uint32{'X', 'f', 'v', 0x94, 0xbc, 0xf5, 'r', 'o'}

// harmlessControls are those of them that programs use and that change nothing
// but a file open for writing.
var harmlessControls = []uint32{
	unix.FICLONE, unix.FICLONERANGE, unix.FIDEDUPERANGE, unix.FS_IOC_GETFLAGS,
	0xc020660b, // FS_IOC_FIEMAP
	0x801c581f, // FS_IOC_FSGETXATTR
	0x80087601, // FS_IOC_GETVERSION
	0x81009431, // FS_IOC_GETFSLABEL
}

// signalCalls can end a process of the same user outside the run, on a kernel
// whose landlock does not see signals.
var signalCalls = []uint32{
	unix.SYS_KILL, unix.SYS_TKILL, unix.SYS_TGKILL, unix.SYS_PIDFD_SEND_SIGNAL, unix.SYS_RT_SIGQUEUEINFO, unix.SYS_RT_TGSIGQUEUEINFO,
}

// filterThread puts the filter on the calling thread, which has given up gaining
// privileges, and returns the descriptor that the calls it hands over arrive on.
func filterThread(run reach) (listener int, err error) {
	if filterArch == 0 {
		return -1, errors.New("this processor architecture has no system call filter here")
	}
	filter := callFilter(run)
	program := unix.SockFprog{Len: uint16(len(filter)), Filter: &filter[0]}
	fd, _, errno := unix.Syscall(unix.SYS_SECCOMP, unix.SECCOMP_SET_MODE_FILTER,
		unix.SECCOMP_FILTER_FLAG_NEW_LISTENER|unix.SECCOMP_FILTER_FLAG_WAIT_KILLABLE_RECV, uintptr(unsafe.Pointer(&program)))
	if errno != 0 {
		return -1, fmt.Errorf("the system call filter was refused (%w)", errno)
	}
	return int(fd), nil
}

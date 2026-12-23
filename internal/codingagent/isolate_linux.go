package codingagent

import (
	"errors"
	"fmt"
	"net"
	"os"
	"sync"
	"syscall"

	"golang.org/x/sys/unix"
)

// A confined run has a network of its own wherever the kernel gives one: a
// loopback interface with the run's proxies on it, and nothing behind. The
// supervisor is started in it, opens the ports there and hands them back, and
// this process, outside, answers on them.
//
// Landlock alone knows a port and not whose it is: without the namespace, an
// agent's commands can still connect to another machine that listens on the very
// port number of the run's own proxy.

// isolates reports whether this machine gives a process a network of its own. It
// asks by making one.
var isolates = sync.OnceValue(func() bool {
	child, err := start(command{Isolate: true, Listen: []int{modelPort}})
	if err != nil {
		return false
	}
	ended, err := child.Wait()
	return err == nil && ended.Failure == "" && ended.Code == 0
})

// isolateProcess asks for the namespace. A user namespace gives the right to one
// to a user who has none. The supervisor maps that user to itself in it: this
// process keeps its memory closed, and with it the file a mapping is written to.
func isolateProcess(attributes *syscall.SysProcAttr) {
	// The queues and shared memory a run makes then end with it.
	attributes.Cloneflags |= syscall.CLONE_NEWNET | syscall.CLONE_NEWIPC
	if os.Geteuid() == 0 {
		return
	}
	attributes.Cloneflags |= syscall.CLONE_NEWUSER
	// Kept over the start of the supervisor, for the mapping and to bring the
	// interface up. They count in the namespace alone, and the launcher gives
	// them back.
	attributes.AmbientCaps = []uintptr{unix.CAP_NET_ADMIN, unix.CAP_SETUID, unix.CAP_SETGID, unix.CAP_SYS_ADMIN}
}

// keepIdentity maps a user to itself in the namespace this process was started
// in, so that programs see who they are. Without it they are nobody, and some,
// make among them, start no program then.
func keepIdentity(user, group int) error {
	if user == 0 {
		return nil
	}
	return errors.Join(
		os.WriteFile("/proc/self/setgroups", []byte("deny"), 0),
		os.WriteFile("/proc/self/gid_map", fmt.Appendf(nil, "%d %d 1", group, group), 0),
		os.WriteFile("/proc/self/uid_map", fmt.Appendf(nil, "%d %d 1", user, user), 0),
	)
}

// endWithParent has the kernel end a child when the thread that started it ends.
func endWithParent(attributes *syscall.SysProcAttr) { attributes.Pdeathsig = syscall.SIGKILL }

// socketPair is where the supervisor hands the listeners back.
func socketPair() (mine, theirs *os.File, err error) {
	pair, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_SEQPACKET|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		return nil, nil, err
	}
	return os.NewFile(uintptr(pair[0]), "listeners"), os.NewFile(uintptr(pair[1]), "listeners"), nil
}

// openPorts brings the namespace's loopback up, listens on the ports and sends
// the listeners through the socket.
func openPorts(ports []int, socket int) error {
	if err := raiseLoopback(); err != nil {
		return fmt.Errorf("the run's own network could not be started: %w", err)
	}
	var fds []int
	for _, port := range ports {
		listener, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: port})
		if err != nil {
			return err
		}
		defer listener.Close()
		file, err := listener.File()
		if err != nil {
			return err
		}
		defer file.Close()
		fds = append(fds, int(file.Fd()))
	}
	var rights []byte
	if len(fds) > 0 {
		rights = unix.UnixRights(fds...)
	}
	return unix.Sendmsg(socket, []byte{1}, rights, nil, 0)
}

func raiseLoopback() error {
	socket, err := unix.Socket(unix.AF_INET, unix.SOCK_DGRAM|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		return err
	}
	defer unix.Close(socket)
	request, err := unix.NewIfreq("lo")
	if err != nil {
		return err
	}
	if err := unix.IoctlIfreq(socket, unix.SIOCGIFFLAGS, request); err != nil {
		return err
	}
	request.SetUint16(request.Uint16() | unix.IFF_UP)
	return unix.IoctlIfreq(socket, unix.SIOCSIFFLAGS, request)
}

// receivePorts waits for the listeners openPorts sends. A supervisor that could
// not open them ends, and says why where its caller waits for it.
func receivePorts(socket *os.File, count int) ([]net.Listener, error) {
	// The supervisor has only to listen, so one that takes longer is no
	// supervisor.
	_ = unix.SetsockoptTimeval(int(socket.Fd()), unix.SOL_SOCKET, unix.SO_RCVTIMEO, &unix.Timeval{Sec: 15})
	rights := make([]byte, unix.CmsgSpace(4*max(count, 1)))
	var size int
	for {
		read, control, _, _, err := unix.Recvmsg(int(socket.Fd()), make([]byte, 1), rights, unix.MSG_CMSG_CLOEXEC)
		if err == unix.EINTR {
			continue
		}
		if err != nil || read == 0 {
			return nil, errors.New("the run's own network did not start")
		}
		size = control
		break
	}
	var listeners []net.Listener
	messages, _ := unix.ParseSocketControlMessage(rights[:size])
	for _, message := range messages {
		fds, _ := unix.ParseUnixRights(&message)
		for _, fd := range fds {
			file := os.NewFile(uintptr(fd), "listener")
			listener, err := net.FileListener(file)
			file.Close()
			if err == nil {
				listeners = append(listeners, listener)
			}
		}
	}
	if len(listeners) != count {
		for _, listener := range listeners {
			listener.Close()
		}
		return nil, errors.New("the run's own network is not whole")
	}
	return listeners, nil
}

// dropAmbient gives back what isolateProcess kept, so the agent does not start
// with it.
func dropAmbient() {
	_ = unix.Prctl(unix.PR_CAP_AMBIENT, unix.PR_CAP_AMBIENT_CLEAR_ALL, 0, 0, 0)
	header := unix.CapUserHeader{Version: unix.LINUX_CAPABILITY_VERSION_3}
	var held [2]unix.CapUserData
	if unix.Capget(&header, &held[0]) == nil {
		held[0].Inheritable, held[1].Inheritable = 0, 0
		_ = unix.Capset(&header, &held[0])
	}
}

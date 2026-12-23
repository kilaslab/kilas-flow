//go:build linux

package codingagent

import (
	"errors"
	"fmt"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"
)

// minimumLandlock is the oldest landlock ABI a run is confined with, Linux 6.2.
// Before it, a domain cannot refuse truncating a file, so an agent could empty
// a file outside its folder that the server's user may write, KilasFlow's own
// database included.
const minimumLandlock = 3

func landlockABI() int {
	abi, _, errno := unix.Syscall(unix.SYS_LANDLOCK_CREATE_RULESET, 0, 0, unix.LANDLOCK_CREATE_RULESET_VERSION)
	if errno != 0 {
		return 0
	}
	return int(abi)
}

// confinementStatus says what confinement this kernel gives a run, or why it
// gives none.
func confinementStatus() (covers string, err error) {
	abi := landlockABI()
	switch {
	case abi == 0:
		return "", errors.New("this kernel has no landlock, or it is switched off")
	case abi < minimumLandlock:
		return "", fmt.Errorf("this kernel's landlock is version %d, and confining an agent needs version %d (Linux 6.2)", abi, minimumLandlock)
	}
	if filterArch == 0 {
		return "", errors.New("no system call filter is written for this processor architecture")
	}
	if !hasWarden() {
		return "", errors.New("this machine does not let one process answer another's system calls (seccomp user notification)")
	}
	layers := []string{"files"}
	switch {
	case isolates():
		layers = append(layers, "network")
	case abi >= 4:
		layers = append(layers, "network by port")
	default:
		layers = append(layers, "network other than TCP")
	}
	layers = append(layers, "signals")
	return strings.Join(layers, ", "), nil
}

const (
	readAccess  = uint64(unix.LANDLOCK_ACCESS_FS_READ_FILE | unix.LANDLOCK_ACCESS_FS_READ_DIR | unix.LANDLOCK_ACCESS_FS_EXECUTE)
	writeAccess = uint64(unix.LANDLOCK_ACCESS_FS_WRITE_FILE | unix.LANDLOCK_ACCESS_FS_REMOVE_DIR | unix.LANDLOCK_ACCESS_FS_REMOVE_FILE |
		unix.LANDLOCK_ACCESS_FS_MAKE_DIR | unix.LANDLOCK_ACCESS_FS_MAKE_REG | unix.LANDLOCK_ACCESS_FS_MAKE_SOCK |
		unix.LANDLOCK_ACCESS_FS_MAKE_FIFO | unix.LANDLOCK_ACCESS_FS_MAKE_SYM | unix.LANDLOCK_ACCESS_FS_REFER |
		unix.LANDLOCK_ACCESS_FS_TRUNCATE)
	// Handled, and granted nowhere.
	neverAccess = uint64(unix.LANDLOCK_ACCESS_FS_MAKE_CHAR | unix.LANDLOCK_ACCESS_FS_MAKE_BLOCK)
	// What a rule on a file, rather than a directory, may hold.
	fileOnly = uint64(unix.LANDLOCK_ACCESS_FS_READ_FILE | unix.LANDLOCK_ACCESS_FS_EXECUTE | unix.LANDLOCK_ACCESS_FS_WRITE_FILE |
		unix.LANDLOCK_ACCESS_FS_TRUNCATE | unix.LANDLOCK_ACCESS_FS_IOCTL_DEV)
)

// handled reports whether the kernel accepts a ruleset over these rights. It is
// how a right newer than the ABI numbers this file knows is asked about.
func handled(attr unix.LandlockRulesetAttr) bool {
	fd, _, errno := unix.Syscall(unix.SYS_LANDLOCK_CREATE_RULESET, uintptr(unsafe.Pointer(&attr)), unsafe.Sizeof(attr), 0)
	if errno != 0 {
		return false
	}
	unix.Close(int(fd))
	return true
}

// optionalFileAccess closes Unix sockets outside the run's directories, where
// the kernel can: a Docker socket is one connect away from the whole host.
func optionalFileAccess(abi int) uint64 {
	if abi >= 7 && handled(unix.LandlockRulesetAttr{Handled_access_fs: unix.LANDLOCK_ACCESS_FS_RESOLVE_UNIX}) {
		return unix.LANDLOCK_ACCESS_FS_RESOLVE_UNIX
	}
	return 0
}

// netAccess is what landlock can close of the network. The system call filter
// closes the rest, UDP included: the proxies resolve names, so an agent needs
// none.
func netAccess(abi int) uint64 {
	if abi < 4 {
		return 0
	}
	return unix.LANDLOCK_ACCESS_NET_CONNECT_TCP
}

// confineThread puts the calling thread in the domain. The caller has locked
// itself to the thread and replaces the process from it: a domain belongs to a
// thread, and the one that calls exec is the one that is kept. The socket is where
// the supervisor waits for the calls it answers.
func confineThread(allowed domain, isolated bool, socket int) error {
	abi := landlockABI()
	if abi < minimumLandlock {
		return errors.New("this kernel cannot confine it")
	}
	unixSockets := optionalFileAccess(abi)
	attr := unix.LandlockRulesetAttr{
		Handled_access_fs:  readAccess | writeAccess | neverAccess | unixSockets,
		Handled_access_net: netAccess(abi),
	}
	if abi >= 5 {
		attr.Handled_access_fs |= unix.LANDLOCK_ACCESS_FS_IOCTL_DEV
	}
	signals := abi >= signalLandlock && !allowed.AskSignals
	if abi >= signalLandlock {
		attr.Scoped = unix.LANDLOCK_SCOPE_ABSTRACT_UNIX_SOCKET
	}
	if signals {
		attr.Scoped |= unix.LANDLOCK_SCOPE_SIGNAL
	}
	fd, _, errno := unix.Syscall(unix.SYS_LANDLOCK_CREATE_RULESET, uintptr(unsafe.Pointer(&attr)), unsafe.Sizeof(attr), 0)
	if errno != 0 {
		return fmt.Errorf("the ruleset was refused (%w)", errno)
	}
	ruleset := int(fd)
	defer unix.Close(ruleset)

	// The agent's own entry: this process becomes it, and keeps its number.
	own := fmt.Sprintf("/proc/%d", unix.Getpid())
	for _, path := range append(append([]string{own}, systemReadPaths...), allowed.Read...) {
		if err := allowPath(ruleset, path, readAccess, false); err != nil {
			return err
		}
	}
	for _, path := range allowed.Write {
		access := (readAccess | writeAccess | unix.LANDLOCK_ACCESS_FS_RESOLVE_UNIX) & attr.Handled_access_fs
		if err := allowPath(ruleset, path, access, true); err != nil {
			return err
		}
	}
	for _, path := range devicePaths {
		access := (unix.LANDLOCK_ACCESS_FS_READ_FILE | unix.LANDLOCK_ACCESS_FS_READ_DIR | unix.LANDLOCK_ACCESS_FS_WRITE_FILE |
			unix.LANDLOCK_ACCESS_FS_IOCTL_DEV) & attr.Handled_access_fs
		if err := allowPath(ruleset, path, access, false); err != nil {
			return err
		}
	}
	if attr.Handled_access_net != 0 {
		for _, port := range allowed.Ports {
			rule := landlockNetPort{access: unix.LANDLOCK_ACCESS_NET_CONNECT_TCP, port: uint64(port)}
			if _, _, errno := unix.Syscall6(unix.SYS_LANDLOCK_ADD_RULE, uintptr(ruleset), landlockRuleNetPort, uintptr(unsafe.Pointer(&rule)), 0, 0, 0); errno != 0 {
				return fmt.Errorf("port %d could not be allowed (%w)", port, errno)
			}
		}
	}
	dropAmbient()
	dropCapabilities()
	if err := unix.Prctl(unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0); err != nil {
		return fmt.Errorf("no_new_privs could not be set (%w)", err)
	}
	if _, _, errno := unix.Syscall(unix.SYS_LANDLOCK_RESTRICT_SELF, uintptr(ruleset), 0, 0); errno != 0 {
		return fmt.Errorf("the domain was refused (%w)", errno)
	}
	listener, err := filterThread(reach{
		unixSockets: unixSockets != 0, signals: signals, ipc: isolated && !allowed.CountedMemory, memoryFiles: !allowed.CountedMemory,
	})
	if err != nil {
		return err
	}
	defer unix.Close(listener)
	if err := unix.Sendmsg(socket, []byte{1}, unix.UnixRights(listener), nil, 0); err != nil {
		return fmt.Errorf("its supervisor could not be told (%w)", err)
	}
	return nil
}

// signalLandlock is the landlock ABI that keeps signals in the domain, of Linux
// 6.12. Before it the supervisor does.
const signalLandlock = 6

// dropCapabilities leaves an agent run by root only what lets root work on a
// folder that is somebody else's; the domain bounds which. The rest, tracing
// and mounting among it, is gone once the program is started, since a program
// root starts gets no more than the bounding set. Anybody else has nothing to
// drop and may not ask.
func dropCapabilities() {
	for capability := uintptr(0); capability <= unix.CAP_LAST_CAP; capability++ {
		switch capability {
		case unix.CAP_CHOWN, unix.CAP_DAC_OVERRIDE, unix.CAP_FOWNER:
		default:
			_ = unix.Prctl(unix.PR_CAPBSET_DROP, capability, 0, 0, 0)
		}
	}
}

// landlockRuleNetPort is LANDLOCK_RULE_NET_PORT and landlockNetPort its struct
// landlock_net_port_attr, neither of which x/sys names.
const landlockRuleNetPort = 2

type landlockNetPort struct{ access, port uint64 }

// allowPath grants access beneath path. One that does not exist grants nothing,
// which is an error only where the run cannot do without it.
func allowPath(ruleset int, path string, access uint64, required bool) error {
	fd, err := unix.Open(path, unix.O_PATH|unix.O_CLOEXEC, 0)
	if err != nil {
		if required {
			return fmt.Errorf("%s could not be opened (%w)", path, err)
		}
		return nil
	}
	defer unix.Close(fd)
	var stat unix.Stat_t
	if err := unix.Fstat(fd, &stat); err != nil {
		return fmt.Errorf("%s could not be read (%w)", path, err)
	}
	if stat.Mode&unix.S_IFMT != unix.S_IFDIR {
		access &= fileOnly
	}
	rule := unix.LandlockPathBeneathAttr{Allowed_access: access, Parent_fd: int32(fd)}
	if _, _, errno := unix.Syscall6(unix.SYS_LANDLOCK_ADD_RULE, uintptr(ruleset), unix.LANDLOCK_RULE_PATH_BENEATH, uintptr(unsafe.Pointer(&rule)), 0, 0, 0); errno != 0 {
		return fmt.Errorf("%s could not be allowed (%w)", path, errno)
	}
	return nil
}

// limitProcess sets what every process of the run inherits: no core dump, which
// would write what the agent holds to disk, and no single file past maxFileSize.
func limitProcess() {
	_ = syscall.Setrlimit(syscall.RLIMIT_CORE, &syscall.Rlimit{})
	_ = syscall.Setrlimit(syscall.RLIMIT_FSIZE, &syscall.Rlimit{Cur: maxFileSize, Max: maxFileSize})
	_ = unix.Prctl(unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0)
}

// Undumpable closes this process's environment and memory in /proc to other
// processes of its user, an agent that runs unconfined included.
func Undumpable() { _ = unix.Prctl(unix.PR_SET_DUMPABLE, 0, 0, 0, 0) }

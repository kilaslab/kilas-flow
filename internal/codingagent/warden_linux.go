//go:build linux

package codingagent

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unsafe"

	"golang.org/x/sys/unix"
)

// Landlock decides who opens a file. It does not see a file's mode, owner or
// times being changed, nor a file being watched, and a run shares the server's
// user: a hostile one could close KilasFlow's database to KilasFlow. A system
// call filter cannot decide either, since it reads a call's numbers and not the
// path they point to; and refusing the calls outright breaks git and npm.
//
// So the filter hands them to the run's supervisor, which holds the call, finds
// the file, and makes the change itself if the file is in one of the run's own
// folders. What it checks is the file it holds open, not the path, so nothing
// the run does meanwhile, to its memory or its links, changes the answer. It
// never lets the kernel make a call it has checked: what a call names, a
// descriptor above all, can be another thing by then.
//
// A supervisor that is gone answers nothing, and the kernel then refuses them.
type warden struct {
	listener int
	// write and watch are the folders a run may change files in, and may watch.
	write, watch []string
}

// wardens answer calls side by side, since npm makes them from several threads.
const wardens = 4

// notification and response are seccomp_notif and seccomp_notif_resp.
type notification struct {
	id          uint64
	pid, flags  uint32
	number      int32
	arch        uint32
	instruction uint64
	arguments   [6]uint64
}

type response struct {
	id     uint64
	value  int64
	failed int32
	flags  uint32
}

// hasWarden reports whether the kernel, and what this process is itself confined
// by, allow a filter to hand calls over in the shape this file knows.
func hasWarden() bool {
	var sizes [3]uint16
	_, _, errno := unix.Syscall(unix.SYS_SECCOMP, unix.SECCOMP_GET_NOTIF_SIZES, 0, uintptr(unsafe.Pointer(&sizes)))
	if errno != 0 || uintptr(sizes[0]) != unsafe.Sizeof(notification{}) || uintptr(sizes[1]) != unsafe.Sizeof(response{}) {
		return false
	}
	// liesIn depends on it, and a container's own filter may not know it.
	root, err := unix.Openat2(unix.AT_FDCWD, "/", &unix.OpenHow{Flags: unix.O_PATH | unix.O_CLOEXEC, Resolve: unix.RESOLVE_NO_SYMLINKS})
	if err != nil {
		return false
	}
	unix.Close(root)
	return true
}

// keepWatch waits for the launcher to send its filter's descriptor and answers
// the run's calls until no process of it is left.
func keepWatch(allowed domain, socket *os.File) {
	defer socket.Close()
	rights := make([]byte, unix.CmsgSpace(4))
	var size int
	for {
		_, control, _, _, err := unix.Recvmsg(int(socket.Fd()), make([]byte, 1), rights, unix.MSG_CMSG_CLOEXEC)
		if errors.Is(err, unix.EINTR) {
			continue
		}
		if err != nil {
			return
		}
		size = control
		break
	}
	messages, err := unix.ParseSocketControlMessage(rights[:size])
	if err != nil || len(messages) != 1 {
		return
	}
	fds, err := unix.ParseUnixRights(&messages[0])
	if err != nil || len(fds) != 1 {
		return
	}
	watch := warden{listener: fds[0], write: realPaths(allowed.Write)}
	watch.watch = append(realPaths(append(slices.Clone(systemReadPaths), allowed.Read...)), watch.write...)
	for range wardens {
		go watch.answer()
	}
}

func realPaths(paths []string) []string {
	var found []string
	for _, path := range paths {
		if real, err := filepath.EvalSymlinks(path); err == nil {
			found = append(found, real)
		}
	}
	return found
}

func (warden warden) answer() {
	for {
		var asked notification
		if err := control(warden.listener, unix.SECCOMP_IOCTL_NOTIF_RECV, unsafe.Pointer(&asked)); err != nil {
			if errors.Is(err, unix.EINTR) || errors.Is(err, unix.ENOENT) {
				// ENOENT: whoever asked has ended. When nobody is left to ask,
				// the descriptor says so to poll.
				if errors.Is(err, unix.ENOENT) && warden.over() {
					return
				}
				continue
			}
			return
		}
		answered := response{id: asked.id}
		value, err := warden.decide(asked)
		var errno unix.Errno
		switch {
		case err == nil:
			answered.value = value
		case errors.Is(err, errOwnThread):
			answered.flags = unix.SECCOMP_USER_NOTIF_FLAG_CONTINUE
		case errors.As(err, &errno) && errno != 0:
			answered.failed = -int32(errno)
		default:
			answered.failed = -int32(unix.EPERM)
		}
		_ = control(warden.listener, unix.SECCOMP_IOCTL_NOTIF_SEND, unsafe.Pointer(&answered))
	}
}

func (warden warden) over() bool {
	poll := []unix.PollFd{{Fd: int32(warden.listener)}}
	_, err := unix.Poll(poll, 0)
	return err == nil && poll[0].Revents&(unix.POLLHUP|unix.POLLERR|unix.POLLNVAL) != 0
}

func control(fd int, request uint, argument unsafe.Pointer) error {
	if _, _, errno := unix.Syscall(unix.SYS_IOCTL, uintptr(fd), uintptr(request), uintptr(argument)); errno != 0 {
		return errno
	}
	return nil
}

// waits reports whether the process that asked still waits for its answer. Until
// it does, its number may be another's: what was opened by that number is only
// trusted after this.
func (warden warden) waits(id uint64) bool {
	return control(warden.listener, unix.SECCOMP_IOCTL_NOTIF_ID_VALID, unsafe.Pointer(&id)) == nil
}

// errOwnThread lets the kernel make the one call that is safe to: a signal to a
// thread of the process that asks, which is there as long as it waits.
var errOwnThread = errors.New("a thread of its own")

func (warden warden) decide(asked notification) (int64, error) {
	if slices.Contains(signalCalls, uint32(asked.number)) {
		return 0, warden.signal(asked)
	}
	call, err := readFileCall(asked)
	if err != nil {
		return 0, err
	}
	memory, err := unix.Open(fmt.Sprintf("/proc/%d/mem", asked.pid), unix.O_RDONLY|unix.O_CLOEXEC, 0)
	if err != nil {
		return 0, unix.EPERM
	}
	defer unix.Close(memory)
	file, err := call.open(asked.pid, memory)
	if err != nil {
		return 0, err
	}
	defer unix.Close(file)
	if call.times != 0 {
		raw := make([]byte, unsafe.Sizeof([2]unix.Timespec{}))
		if read, err := unix.Pread(memory, raw, int64(call.times)); err != nil || read != len(raw) {
			return 0, unix.EFAULT
		}
		call.act = changeTimes((*[2]unix.Timespec)(unsafe.Pointer(&raw[0])))
	}
	held := descriptor(file)
	folders := warden.write
	if call.watcher != nil {
		folders = warden.watch
	}
	if !liesIn(file, folders) {
		return 0, unix.EPERM
	}
	if !warden.waits(asked.id) {
		return 0, unix.EPERM
	}
	if call.watcher == nil {
		return 0, call.act(file, held)
	}
	watcher, err := borrow(asked.pid, *call.watcher)
	if err != nil {
		return 0, err
	}
	defer unix.Close(watcher)
	if !warden.waits(asked.id) {
		return 0, unix.EPERM
	}
	number, err := unix.InotifyAddWatch(watcher, held, call.mask&^unix.IN_DONT_FOLLOW)
	return int64(number), err
}

func descriptor(fd int) string { return "/proc/self/fd/" + strconv.Itoa(fd) }

// liesIn reports whether an open file lies in one of the folders. The path the
// kernel gives for it is where to look, and not the proof: under a mount of the
// run's own making it could read like any other. So the file has to be there for
// this process too, without a link on the way.
func liesIn(file int, folders []string) bool {
	path, err := os.Readlink(descriptor(file))
	if err != nil {
		return false
	}
	if !slices.ContainsFunc(folders, func(folder string) bool {
		return path == folder || strings.HasPrefix(path, strings.TrimSuffix(folder, "/")+"/")
	}) {
		return false
	}
	var held, found unix.Stat_t
	if unix.Fstat(file, &held) != nil {
		return false
	}
	if held.Nlink == 0 {
		return true // Removed since, so nobody comes to it by a name.
	}
	there, err := unix.Openat2(unix.AT_FDCWD, path, &unix.OpenHow{Flags: unix.O_PATH | unix.O_NOFOLLOW | unix.O_CLOEXEC, Resolve: unix.RESOLVE_NO_SYMLINKS})
	if err != nil {
		return false
	}
	defer unix.Close(there)
	return unix.Fstat(there, &found) == nil && found.Dev == held.Dev && found.Ino == held.Ino
}

// fileCall is one call on a file: which file, and what to do to it.
type fileCall struct {
	// directory is the descriptor a relative path starts from, and the file
	// itself where path is 0.
	directory int32
	path      uint64
	noFollow  bool
	// empty says that an empty path means the descriptor.
	empty bool
	times uint64
	act   func(file int, held string) error
	// watcher is the caller's descriptor a watch is added to.
	watcher *int32
	mask    uint32
}

func readFileCall(asked notification) (fileCall, error) {
	arguments := asked.arguments
	flagged := func(call fileCall, flags uint64) (fileCall, error) {
		if flags&^uint64(unix.AT_SYMLINK_NOFOLLOW|unix.AT_EMPTY_PATH) != 0 {
			return fileCall{}, unix.EINVAL
		}
		call.noFollow, call.empty = flags&unix.AT_SYMLINK_NOFOLLOW != 0, flags&unix.AT_EMPTY_PATH != 0
		return call, nil
	}
	at := fileCall{directory: int32(arguments[0]), path: arguments[1]}
	if at.path == 0 && asked.number != unix.SYS_FCHMOD && asked.number != unix.SYS_FCHOWN && asked.number != unix.SYS_UTIMENSAT {
		return fileCall{}, unix.EFAULT
	}
	switch asked.number {
	case unix.SYS_FCHMOD:
		return fileCall{directory: at.directory, act: changeMode(arguments[1])}, nil
	case unix.SYS_FCHOWN:
		return fileCall{directory: at.directory, act: changeOwner(arguments[1], arguments[2])}, nil
	case unix.SYS_FCHMODAT:
		at.act = changeMode(arguments[2])
		return at, nil
	case unix.SYS_FCHMODAT2:
		at.act = changeMode(arguments[2])
		return flagged(at, arguments[3])
	case unix.SYS_FCHOWNAT:
		at.act = changeOwner(arguments[2], arguments[3])
		return flagged(at, arguments[4])
	case unix.SYS_UTIMENSAT:
		at.times, at.act = arguments[2], changeTimes(nil)
		return flagged(at, arguments[3])
	case unix.SYS_INOTIFY_ADD_WATCH:
		watcher := at.directory
		return fileCall{
			directory: unix.AT_FDCWD, path: arguments[1], watcher: &watcher,
			mask: uint32(arguments[2]), noFollow: arguments[2]&unix.IN_DONT_FOLLOW != 0,
		}, nil
	}
	if call, known := oldFileCall(asked.number, arguments); known {
		return call, nil
	}
	return fileCall{}, unix.ENOSYS
}

// open finds the call's file as its caller would. The descriptor names the file
// and can neither read nor write it.
func (call fileCall) open(pid uint32, memory int) (int, error) {
	const flags = unix.O_PATH | unix.O_CLOEXEC
	process := "/proc/" + strconv.Itoa(int(pid))
	start := process + "/cwd"
	if call.directory != unix.AT_FDCWD {
		start = process + "/fd/" + strconv.Itoa(int(call.directory))
	}
	var path string
	if call.path != 0 {
		var err error
		if path, err = readPath(memory, call.path); err != nil {
			return -1, err
		}
		if path == "" && !call.empty {
			return -1, unix.ENOENT
		}
	}
	if path == "" {
		file, err := unix.Open(start, flags, 0)
		if errors.Is(err, unix.ENOENT) {
			err = unix.EBADF
		}
		return file, err
	}
	follow := 0
	if call.noFollow {
		follow = unix.O_NOFOLLOW
	}
	if strings.HasPrefix(path, "/") {
		// The caller's own entry, and not the supervisor's.
		for _, own := range []string{"/proc/self", "/proc/thread-self"} {
			if rest, found := strings.CutPrefix(path, own); found && (rest == "" || rest[0] == '/') {
				path = process + rest
			}
		}
		if rest, found := strings.CutPrefix(path, "/dev/fd/"); found {
			path = process + "/fd/" + rest
		}
		return unix.Open(path, flags|follow, 0)
	}
	directory, err := unix.Open(start, flags|unix.O_DIRECTORY, 0)
	if err != nil {
		return -1, err
	}
	defer unix.Close(directory)
	return unix.Openat(directory, path, flags|follow, 0)
}

func readPath(memory int, address uint64) (string, error) {
	raw := make([]byte, unix.PathMax)
	// Page by page: the next one may not be there.
	for read := 0; read < len(raw); {
		size := min(len(raw)-read, os.Getpagesize()-int((address+uint64(read))%uint64(os.Getpagesize())))
		got, err := unix.Pread(memory, raw[read:read+size], int64(address)+int64(read))
		if err != nil || got <= 0 {
			return "", unix.EFAULT
		}
		if end := bytes.IndexByte(raw[read:read+got], 0); end >= 0 {
			return string(raw[:read+end]), nil
		}
		read += got
	}
	return "", unix.ENAMETOOLONG
}

// changeMode leaves out the bits that have a program run as the file's owner,
// which is the server's user, or as its group, which this process may set where
// the run could not. On a folder the second only says whose new files are.
func changeMode(mode uint64) func(int, string) error {
	return func(file int, held string) error {
		var stat unix.Stat_t
		if err := unix.Fstat(file, &stat); err != nil {
			return err
		}
		kept := uint32(mode) & 0o7777 &^ unix.S_ISUID
		if stat.Mode&unix.S_IFMT != unix.S_IFDIR {
			kept &^= unix.S_ISGID
		}
		return unix.Chmod(held, kept)
	}
}

func changeOwner(user, group uint64) func(int, string) error {
	return func(file int, _ string) error {
		return unix.Fchownat(file, "", int(int32(user)), int(int32(group)), unix.AT_EMPTY_PATH)
	}
}

func changeTimes(times *[2]unix.Timespec) func(int, string) error {
	return func(file int, _ string) error {
		var empty byte
		_, _, errno := unix.Syscall6(unix.SYS_UTIMENSAT, uintptr(file), uintptr(unsafe.Pointer(&empty)), uintptr(unsafe.Pointer(times)), unix.AT_EMPTY_PATH, 0, 0)
		if errno != 0 {
			return errno
		}
		return nil
	}
}

// borrow is a copy of another process's descriptor.
func borrow(pid uint32, fd int32) (int, error) {
	leader, err := processOf(int(pid))
	if err != nil {
		return -1, unix.EPERM
	}
	process, err := unix.PidfdOpen(leader, 0)
	if err != nil {
		return -1, unix.EPERM
	}
	defer unix.Close(process)
	return unix.PidfdGetfd(process, int(fd), 0)
}

// processOf is the process a thread belongs to.
func processOf(thread int) (int, error) {
	raw, err := os.ReadFile("/proc/" + strconv.Itoa(thread) + "/status")
	if err != nil {
		return 0, err
	}
	_, after, _ := strings.Cut(string(raw), "\nTgid:")
	line, _, _ := strings.Cut(after, "\n")
	return strconv.Atoi(strings.TrimSpace(line))
}

// signal sends a signal to a process of the run, and to no other, in place of
// the one that asked.
func (warden warden) signal(asked notification) error {
	first, second := int(int32(asked.arguments[0])), int(int32(asked.arguments[1]))
	caller, err := processOf(int(asked.pid))
	if err != nil {
		return unix.EPERM
	}
	switch asked.number {
	case unix.SYS_TGKILL, unix.SYS_RT_TGSIGQUEUEINFO:
		if first == caller && warden.waits(asked.id) {
			return errOwnThread
		}
		if first <= 0 {
			return unix.EINVAL
		}
		return send(first, int(int32(asked.arguments[2])))
	case unix.SYS_TKILL:
		if first <= 0 {
			return unix.EINVAL
		}
		leader, err := processOf(first)
		if err != nil {
			return unix.ESRCH
		}
		return send(leader, second)
	case unix.SYS_PIDFD_SEND_SIGNAL:
		if asked.arguments[3] != 0 {
			return unix.EINVAL // To a thread or a whole group.
		}
		raw, err := os.ReadFile(fmt.Sprintf("/proc/%d/fdinfo/%d", asked.pid, first))
		if err != nil {
			return unix.EBADF
		}
		_, after, found := strings.Cut("\n"+string(raw), "\nPid:")
		line, _, _ := strings.Cut(after, "\n")
		target, err := strconv.Atoi(strings.TrimSpace(line))
		if !found || err != nil {
			return unix.EBADF
		}
		if target <= 0 {
			return unix.ESRCH
		}
		return send(target, second)
	}
	switch {
	case first > 0:
		return send(first, second)
	case first == -1:
		return unix.EPERM // Everything of this user.
	}
	group := -first
	if first == 0 {
		if group, err = unix.Getpgid(caller); err != nil {
			return unix.EPERM
		}
	}
	// The caller may be among them, and end before the others are signalled.
	answer := error(unix.ESRCH)
	for _, pid := range descendants(os.Getpid()) {
		if own, err := unix.Getpgid(pid); err != nil || own != group {
			continue
		}
		if err := send(pid, second); err == nil || errors.Is(answer, unix.ESRCH) {
			answer = err
		}
	}
	return answer
}

// send signals one process of the run. It holds the process before it looks
// whose it is, so a number given to another one meanwhile changes nothing.
func send(target, signal int) error {
	process, err := unix.PidfdOpen(target, 0)
	if err != nil {
		return unix.ESRCH
	}
	defer unix.Close(process)
	if !slices.Contains(descendants(os.Getpid()), target) {
		return unix.EPERM
	}
	return unix.PidfdSendSignal(process, unix.Signal(signal), nil, 0)
}

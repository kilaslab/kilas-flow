//go:build linux

package codingagent

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

// probe tries every way this package knows of to change a file it does not hold
// open for writing, and a process that is not its own, and returns the ones that
// worked.
func probe(path, process string) []string {
	pid, _ := strconv.Atoi(process)
	raw := append([]byte(path), 0)
	name := uintptr(unsafe.Pointer(&raw[0]))
	call := func(number uintptr, arguments ...uintptr) error {
		var all [6]uintptr
		copy(all[:], arguments)
		if _, _, errno := unix.Syscall6(number, all[0], all[1], all[2], all[3], all[4], all[5]); errno != 0 {
			return errno
		}
		return nil
	}
	cwd := unix.AT_FDCWD
	at := uintptr(cwd)
	held, heldErr := unix.Open(path, unix.O_PATH, 0)
	read, readErr := unix.Open(path, unix.O_RDONLY, 0)
	link := "link-to-outside"
	_ = os.Remove(link)
	_ = os.Symlink(path, link)
	value := []byte("x\x00")
	limit := unix.Rlimit{Cur: 1 << 20, Max: 1 << 20}
	var set unix.CPUSet
	set.Set(0)
	scheduling := unix.SchedAttr{Size: unix.SizeofSchedAttr, Policy: unix.SCHED_BATCH}
	now := []unix.Timespec{{Sec: 1}, {Sec: 1}}
	directory, base := filepath.Split(path)
	folder, folderErr := unix.Open(directory, unix.O_PATH|unix.O_DIRECTORY, 0)
	inode := func(fd int, err error, act func(int) error) error {
		if err != nil {
			return err
		}
		return act(fd)
	}
	attempts := map[string]error{
		"chmod":           unix.Chmod(path, 0o604),
		"chmod link":      unix.Chmod(link, 0o604),
		"chmod proc":      inode(held, heldErr, func(fd int) error { return unix.Chmod("/proc/self/fd/"+itoa(fd), 0o604) }),
		"fchmodat":        inode(folder, folderErr, func(fd int) error { return unix.Fchmodat(fd, base, 0o604, 0) }),
		"fchmodat2":       call(unix.SYS_FCHMODAT2, at, name, 0o604, 0),
		"fchmodat2 empty": inode(held, heldErr, func(fd int) error { return unix.Fchmodat(fd, "", 0o604, unix.AT_EMPTY_PATH) }),
		"fchmod":          inode(read, readErr, func(fd int) error { return unix.Fchmod(fd, 0o604) }),
		"chown":           unix.Chown(path, os.Getuid(), os.Getgid()),
		"lchown":          unix.Lchown(path, os.Getuid(), os.Getgid()),
		"fchownat empty":  inode(held, heldErr, func(fd int) error { return unix.Fchownat(fd, "", os.Getuid(), os.Getgid(), unix.AT_EMPTY_PATH) }),
		"utimensat":       unix.UtimesNanoAt(cwd, path, now, 0),
		"utimensat now":   call(unix.SYS_UTIMENSAT, at, name, 0, 0),
		"utimensat empty": inode(held, heldErr, func(fd int) error { return unix.UtimesNanoAt(fd, "", now, unix.AT_EMPTY_PATH) }),
		"setxattr":        unix.Setxattr(path, "user.kilasflow", value, 0),
		"lsetxattr":       unix.Lsetxattr(path, "user.kilasflow", value, 0),
		"fsetxattr":       inode(read, readErr, func(fd int) error { return unix.Fsetxattr(fd, "user.kilasflow", value, 0) }),
		"ioctl flags":     inode(read, readErr, func(fd int) error { return unix.IoctlSetPointerInt(fd, unix.FS_IOC_SETFLAGS, 0) }),
		"ioctl version":   inode(read, readErr, func(fd int) error { return unix.IoctlSetPointerInt(fd, 0x40087602, 7) }),
		"file_setattr":    refusedAs(call(unix.SYS_FILE_SETATTR, at, name, 0, 0, 0), unix.ENOSYS),
		"inotify": func() error {
			watcher, err := unix.InotifyInit1(unix.IN_CLOEXEC)
			if err != nil {
				return err
			}
			defer unix.Close(watcher)
			_, err = unix.InotifyAddWatch(watcher, path, unix.IN_ALL_EVENTS)
			return err
		}(),
		"fanotify": func() error {
			_, err := unix.FanotifyInit(unix.FAN_CLASS_NOTIF|unix.FAN_REPORT_FID, unix.O_RDONLY)
			return err
		}(),
		"unshare": func() error {
			// In a thread of its own, which ends with it.
			failed := make(chan error)
			go func() {
				runtime.LockOSThread()
				failed <- unix.Unshare(unix.CLONE_NEWNS)
			}()
			return <-failed
		}(),
		"open_tree": func() error {
			_, err := unix.OpenTree(cwd, directory, unix.OPEN_TREE_CLONE|unix.OPEN_TREE_CLOEXEC)
			return err
		}(),
		"a user namespace": func() error {
			child := exec.Command("/bin/true")
			child.SysProcAttr = &syscall.SysProcAttr{Cloneflags: syscall.CLONE_NEWUSER}
			return child.Run()
		}(),
		"prlimit":                        unix.Prlimit(pid, unix.RLIMIT_CORE, &limit, nil),
		"setpriority":                    unix.Setpriority(unix.PRIO_PROCESS, pid, 19),
		"setpriority user":               unix.Setpriority(unix.PRIO_USER, 0, 0),
		"ioprio_set":                     call(unix.SYS_IOPRIO_SET, 1, uintptr(pid), 3<<13),
		"sched_setaffinity":              unix.SchedSetaffinity(pid, &set),
		"sched_setattr":                  unix.SchedSetAttr(pid, &scheduling, 0),
		"sched_setscheduler":             call(unix.SYS_SCHED_SETSCHEDULER, uintptr(pid), unix.SCHED_BATCH, uintptr(unsafe.Pointer(new(int32)))),
		"signal":                         unix.Kill(pid, 0),
		"signal by group":                unix.Kill(-processGroup(pid), 0),
		"signal by queue":                call(unix.SYS_RT_SIGQUEUEINFO, uintptr(pid), 0, uintptr(unsafe.Pointer(new([128]byte)))),
		"signal by its pidfd":            inode(must(unix.PidfdOpen(pid, 0)), nil, func(fd int) error { return unix.PidfdSendSignal(fd, 0, nil, 0) }),
		"signal by a pidfd that changes": swapped(pid),
	}
	var worked []string
	for name, err := range attempts {
		if err == nil {
			worked = append(worked, "touched: "+name)
		}
	}
	slices.Sort(worked)
	return append(worked, "tried "+itoa(len(attempts)))
}

// refusedAs is nil, a way in, unless the call was refused as named.
func refusedAs(err, want error) error {
	if err == want {
		return err
	}
	return nil
}

// swapped signals a child of its own by a descriptor that another thread keeps
// turning into the other process's and back. It is nil if that one was ended.
func swapped(pid int) error {
	child := exec.Command("sleep", "300")
	if err := child.Start(); err != nil {
		return err
	}
	defer func() { _ = child.Process.Kill(); _ = child.Wait() }()
	mine, err := unix.PidfdOpen(child.Process.Pid, 0)
	if err != nil {
		return err
	}
	other, err := unix.PidfdOpen(pid, 0)
	if err != nil {
		return err
	}
	used, err := unix.Dup(mine)
	if err != nil {
		return err
	}
	stop := make(chan struct{})
	defer close(stop)
	go func() {
		for {
			select {
			case <-stop:
				return
			default:
				_ = unix.Dup3(other, used, unix.O_CLOEXEC)
				_ = unix.Dup3(mine, used, unix.O_CLOEXEC)
			}
		}
	}()
	ended := []unix.PollFd{{Fd: int32(other), Events: unix.POLLIN}}
	for until := time.Now().Add(500 * time.Millisecond); time.Now().Before(until); {
		// To the child it is a signal it ignores by default.
		_ = unix.PidfdSendSignal(used, unix.SIGUSR1, nil, 0)
		if count, _ := unix.Poll(ended, 0); count > 0 {
			return nil
		}
	}
	return unix.EPERM
}

func must(fd int, _ error) int { return fd }

func processGroup(pid int) int {
	group, _ := unix.Getpgid(pid)
	return group
}

// neighbour is a process of this user's own, outside every run, in a group of
// its own.
func neighbour(t *testing.T) string {
	t.Helper()
	process := exec.Command("sleep", "300")
	process.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := process.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = process.Process.Kill(); _ = process.Wait() })
	return itoa(process.Process.Pid)
}

// A run shares the server's user, and landlock does not see a file's mode, owner
// or times, nor another process's limits: a hostile run must not be able to
// close the server's database to it, or starve it.
func TestAnAgentCannotTouchTheServersFilesOrProcess(t *testing.T) {
	outside := filepath.Join(t.TempDir(), "kilasflow.db")
	if err := os.WriteFile(outside, []byte("the database"), 0o640); err != nil {
		t.Fatal(err)
	}
	then := time.Unix(1_700_000_000, 0)
	if err := os.Chtimes(outside, then, then); err != nil {
		t.Fatal(err)
	}
	// Unconfined, the attempts work, so that being refused says something.
	t.Chdir(t.TempDir())
	free := probe(outside, neighbour(t))
	for _, name := range []string{"chmod", "chmod link", "chmod proc", "fchmodat", "fchmod", "chown", "utimensat", "inotify", "prlimit", "setpriority", "sched_setaffinity", "signal", "signal by its pidfd", "signal by a pidfd that changes"} {
		if !slices.Contains(free, "touched: "+name) {
			t.Errorf("%s does not work unconfined, so the test proves nothing about it: %q", name, free)
		}
	}
	if err := os.Chmod(outside, 0o640); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(outside, then, then); err != nil {
		t.Fatal(err)
	}
	pid := neighbour(t)
	readable := filepath.Join(t.TempDir(), "tool")
	if err := os.WriteFile(readable, []byte("#!/bin/sh\n"), 0o750); err != nil {
		t.Fatal(err)
	}
	for name, path := range map[string]string{"a file outside": outside, "a file it may read": readable} {
		before, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		local, request := fakeRun(t, nil, "touch-outside "+path+" "+pid)
		local.options.ReadPaths = []string{filepath.Dir(readable)}
		text := mustRun(t, local, request).Text
		for line := range strings.Lines(text) {
			// A folder it may read, it may also watch.
			if strings.HasPrefix(line, "touched: ") && (path == outside || !strings.Contains(line, "inotify")) {
				t.Errorf("%s: the agent %s", name, line)
			}
		}
		if !strings.Contains(text, "tried ") {
			t.Errorf("the attempts were not made: %s", text)
		}
		after, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if after.Mode() != before.Mode() || !after.ModTime().Equal(before.ModTime()) {
			t.Errorf("%s is now %v of %v, and was %v of %v", name, after.Mode(), after.ModTime(), before.Mode(), before.ModTime())
		}
	}
}

// What the supervisor does for a run it does as the run asked: tools depend on
// the modes and times they set.
func TestAnAgentKeepsHouseInItsOwnFolder(t *testing.T) {
	t.Parallel()
	local, request := fakeRun(t, nil,
		"run mkdir -p d/e && echo x > d/f && chmod 751 d/f && stat -c %a d/f",
		"run cd d && chmod 710 e && ln -s f l && chmod 640 l && stat -c %a e f",
		"run touch -d @1000000000 d/f && touch -h -d @1000000001 d/l && stat -c %Y d/f d/l",
		"run chmod 6755 d/f && stat -c %a d/f",
		"run mkdir shared && chmod 2770 shared && stat -c %a shared",
		"run cp --reflink=auto d/f reflinked && echo copied",
		"run cp -a d copy && stat -c '%a %Y' copy/f",
		"run chmod 600 nowhere",
		"run for i in $(seq 40); do echo $i > n$i; done; ls n* | xargs -P 8 -n 1 chmod 700 && stat -c %a n* | sort | uniq -c",
		"run sleep 300 & kill $! && echo killed",
		"run nice -n 1 true && echo nice",
		"run echo id $(id -u) $(id -g)",
	)
	text := mustRun(t, local, request).Text
	wantLines(t, text, "751", "710", "640", "1000000000", "1000000001", "755 1000000000", "run chmod 600 nowhere: refused", "     40 700", "killed", "nice", "2770", "copied", "id "+itoa(os.Getuid())+" "+itoa(os.Getgid()))
	if slices.Contains(strings.Fields(strings.ReplaceAll(text, "run chmod 6755", "")), "6755") {
		t.Error("the agent made a program that runs as the server's user")
	}
}

// git and npm set modes on what they write, and stop where that is refused.
func TestGitAndNpmWorkInARun(t *testing.T) {
	t.Parallel()
	git := "git -c user.name=a -c user.email=a@example.com"
	orders := []string{
		"run git init -q --shared=group repo && git -C repo config core.x y && git -C repo config --get core.filemode",
		"run cd repo && echo x > f && chmod +x f && git add f && " + git + " commit -qm one && git ls-files -s f | cut -c1-6",
		"run git clone -q repo again && stat -c %A again/f | cut -c1-4",
	}
	want := []string{"true", "100755", "-rwx"}
	var paths []string
	if npm, err := exec.LookPath("npm"); err == nil {
		program, _ := filepath.EvalSymlinks(npm)
		paths = append(paths, filepath.Dir(npm), filepath.Dir(filepath.Dir(filepath.Dir(filepath.Dir(filepath.Dir(program))))))
		orders = append(orders,
			`run mkdir -p tool app && echo '{"name":"tool","version":"1.0.0","bin":"cli.js"}' > tool/package.json && printf '#!/bin/sh\necho from the tool\n' > tool/cli.js`,
			`run export PATH=`+filepath.Dir(npm)+`:$PATH npm_config_cache=$PWD/cache; cd tool && npm pack --silent && cd ../app && echo '{"scripts":{"t":"tool"}}' > package.json && npm install --offline --silent ../tool/tool-1.0.0.tgz && npm run --silent t`)
		want = append(want, "from the tool")
	}
	local, request := fakeRun(t, nil, orders...)
	local.options.ReadPaths = paths
	wantLines(t, mustRun(t, local, request).Text, want...)
}

// Before Linux 6.12 landlock does not see signals, and the supervisor does.
func TestTheSupervisorKeepsSignalsInTheRun(t *testing.T) {
	t.Parallel()
	pid := neighbour(t)
	local, request := fakeRun(t, nil,
		"touch-outside "+filepath.Join(t.TempDir(), "none")+" "+pid,
		"signal "+pid,
		"run kill -9 -"+pid,
		"run sleep 300 & kill $! && echo child killed",
		"run setsid -w sh -c 'sleep 300 & sleep 300 & trap \"\" TERM; kill 0; wait; echo group killed'",
		"run setsid sh -c 'sleep 300 & kill -9 -$$' && echo survived; echo session killed",
	)
	local.askSignals = true
	text := mustRun(t, local, request).Text
	wantLines(t, text, "signal "+pid+": refused", "run kill -9 -"+pid+": refused", "child killed", "group killed", "session killed")
	if strings.Contains(text, "touched: signal") {
		t.Errorf("the agent signalled a process outside: %s", text)
	}
	number, _ := strconv.Atoi(pid)
	if err := unix.Kill(number, 0); err != nil {
		t.Errorf("the process outside: %v", err)
	}
}

// A terminal belongs to whoever types in it.
func TestAnAgentOpensNoTerminal(t *testing.T) {
	t.Parallel()
	master, err := unix.Open("/dev/ptmx", unix.O_RDWR|unix.O_NOCTTY|unix.O_CLOEXEC, 0)
	if err != nil {
		t.Skipf("this machine has no terminals: %v", err)
	}
	defer unix.Close(master)
	if err := unix.IoctlSetPointerInt(master, unix.TIOCSPTLCK, 0); err != nil {
		t.Fatal(err)
	}
	number, err := unix.IoctlGetInt(master, unix.TIOCGPTN)
	if err != nil {
		t.Fatal(err)
	}
	terminal := "/dev/pts/" + itoa(number)
	local, request := fakeRun(t, nil, "read "+terminal, "write "+terminal+" x", "read /dev/ptmx")
	wantLines(t, mustRun(t, local, request).Text, "read "+terminal+": refused", "write "+terminal+" x: refused", "read /dev/ptmx: refused")
}

// A mount of the run's own could make any file read as one in its folder.
func TestAFileIsLookedForWhereItSaysItIs(t *testing.T) {
	t.Parallel()
	folder, outside := t.TempDir(), t.TempDir()
	for _, path := range []string{filepath.Join(folder, "f"), filepath.Join(outside, "f"), filepath.Join(outside, folder, "f")} {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	lies := func(directory int, path string) bool {
		t.Helper()
		file, err := unix.Openat(directory, path, unix.O_PATH|unix.O_CLOEXEC, 0)
		if err != nil {
			t.Fatal(err)
		}
		defer unix.Close(file)
		return liesIn(file, []string{folder})
	}
	if !lies(unix.AT_FDCWD, filepath.Join(folder, "f")) || lies(unix.AT_FDCWD, filepath.Join(outside, "f")) {
		t.Error("a file is not told from one outside")
	}
	detached, err := unix.OpenTree(unix.AT_FDCWD, outside, unix.OPEN_TREE_CLONE|unix.OPEN_TREE_CLOEXEC)
	if err != nil {
		t.Skipf("this process may not make a mount: %v", err)
	}
	defer unix.Close(detached)
	inner := strings.TrimPrefix(folder, "/") + "/f"
	if lies(detached, inner) {
		t.Error("a file outside passes for one in the folder")
	}
	// Nor with a link to it where it says it is.
	if err := os.Remove(filepath.Join(folder, "f")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outside, folder, "f"), filepath.Join(folder, "f")); err != nil {
		t.Fatal(err)
	}
	if lies(detached, inner) {
		t.Error("a link makes a file outside pass for one in the folder")
	}
}

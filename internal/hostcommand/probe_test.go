//go:build linux

package hostcommand_test

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"

	"github.com/kilaslab/kilas-flow/internal/hostcommand"
)

// The kernel lets a program change a file's mode, owner, times and attributes, and
// another process's limits, wherever both are the same user's, and no landlock
// domain says otherwise. A customer's command and the server are the same user's.

const probeVariable = "HOSTCOMMAND_TEST_PROBE"

// probe is a customer's program that makes each of those calls. target is
// "<file> <process>"; what the kernel let through is printed.
func probe(target string) {
	if target == pageTables {
		fillPageTables()
		return
	}
	if text, found := strings.CutPrefix(target, manyThreads); found {
		// So many, held so long, let go for a moment and taken again so often.
		var number, times int
		var hold time.Duration
		many, rest, _ := strings.Cut(text, " ")
		long, often, _ := strings.Cut(rest, " ")
		number, _ = strconv.Atoi(many)
		hold, _ = time.ParseDuration(long)
		times, _ = strconv.Atoi(often)
		for range times {
			var threads sync.WaitGroup
			for range number {
				threads.Go(func() {
					runtime.LockOSThread() // Never unlocked, so the thread ends with it.
					pause := unix.NsecToTimespec(int64(hold))
					_ = unix.Nanosleep(&pause, nil)
				})
			}
			threads.Wait()
			time.Sleep(60 * time.Millisecond)
		}
		return
	}
	if target == manyProcesses {
		// As many as it can get, for four seconds.
		for until := time.Now().Add(4 * time.Second); time.Now().Before(until); {
			if _, err := syscall.ForkExec("/bin/sleep", []string{"sleep", "9"}, nil); err != nil {
				time.Sleep(time.Millisecond)
			}
		}
		return
	}
	file, process, _ := strings.Cut(target, " ")
	pid, _ := strconv.Atoi(process)
	path, _ := unix.BytePtrFromString(file)
	name, _ := unix.BytePtrFromString("user.kf")
	value := []byte("x")
	at, text := unix.AT_FDCWD, uintptr(unsafe.Pointer(path))
	attribute, data := uintptr(unsafe.Pointer(name)), uintptr(unsafe.Pointer(&value[0]))
	here := uintptr(at)
	var times [2]unix.Timespec
	limit := unix.Rlimit{Cur: 1, Max: 1}
	var zero [128]byte
	empty := uintptr(unsafe.Pointer(&zero[0]))
	watch, _ := unix.InotifyInit()
	opened, _ := unix.Open(file, unix.O_PATH, 0)
	nothing, _ := unix.BytePtrFromString("")
	of := uintptr(unsafe.Pointer(nothing))
	tries := []struct {
		what   string
		number uintptr
		with   [6]uintptr
	}{
		{"fchmodat", unix.SYS_FCHMODAT, [6]uintptr{here, text, 0}},
		{"fchmodat2", unix.SYS_FCHMODAT2, [6]uintptr{here, text, 0, 0}},
		{"fchmodat2 through a handle", unix.SYS_FCHMODAT2, [6]uintptr{uintptr(opened), of, 0, unix.AT_EMPTY_PATH}},
		{"fchmod of a handle", unix.SYS_FCHMOD, [6]uintptr{uintptr(opened), 0}},
		{"fchownat", unix.SYS_FCHOWNAT, [6]uintptr{here, text, uintptr(os.Getuid()), uintptr(os.Getgid()), 0}},
		{"utimensat", unix.SYS_UTIMENSAT, [6]uintptr{here, text, uintptr(unsafe.Pointer(&times[0])), 0}},
		{"utimensat of a handle", unix.SYS_UTIMENSAT, [6]uintptr{uintptr(opened), 0, uintptr(unsafe.Pointer(&times[0])), 0}},
		{"setxattr", unix.SYS_SETXATTR, [6]uintptr{text, attribute, data, 1, 0}},
		{"lsetxattr", unix.SYS_LSETXATTR, [6]uintptr{text, attribute, data, 1, 0}},
		{"removexattr", unix.SYS_REMOVEXATTR, [6]uintptr{text, attribute}},
		{"inotify", unix.SYS_INOTIFY_ADD_WATCH, [6]uintptr{uintptr(watch), text, unix.IN_ALL_EVENTS}},
		{"prlimit", unix.SYS_PRLIMIT64, [6]uintptr{uintptr(pid), unix.RLIMIT_CORE, uintptr(unsafe.Pointer(&limit)), 0}},
		{"setpriority", unix.SYS_SETPRIORITY, [6]uintptr{unix.PRIO_PROCESS, uintptr(pid), 0}},
		{"setpriority of the user", unix.SYS_SETPRIORITY, [6]uintptr{unix.PRIO_USER, 0, 0}},
		{"ioprio_set", unix.SYS_IOPRIO_SET, [6]uintptr{1, uintptr(pid), 0}},
		{"sched_setaffinity", unix.SYS_SCHED_SETAFFINITY, [6]uintptr{uintptr(pid), 8, uintptr(unsafe.Pointer(&affinity))}},
		{"sched_setscheduler", unix.SYS_SCHED_SETSCHEDULER, [6]uintptr{uintptr(pid), unix.SCHED_NORMAL, empty}},
		{"shmget", unix.SYS_SHMGET, [6]uintptr{0, 4096, unix.IPC_CREAT | 0o600}},
		{"msgget", unix.SYS_MSGGET, [6]uintptr{0, unix.IPC_CREAT | 0o600}},
		{"semget", unix.SYS_SEMGET, [6]uintptr{0, 1, unix.IPC_CREAT | 0o600}},
		{"memfd_create", unix.SYS_MEMFD_CREATE, [6]uintptr{attribute, 0}},
		{"kill", unix.SYS_KILL, [6]uintptr{uintptr(pid), 0}},
	}
	if runtime.GOARCH == "amd64" {
		tries = append(tries, []struct {
			what   string
			number uintptr
			with   [6]uintptr
		}{
			{"chmod", 90, [6]uintptr{text, 0}},
			{"chown", 92, [6]uintptr{text, uintptr(os.Getuid()), uintptr(os.Getgid())}},
			{"lchown", 94, [6]uintptr{text, uintptr(os.Getuid()), uintptr(os.Getgid())}},
			{"utime", 132, [6]uintptr{text, 0}},
			{"utimes", 235, [6]uintptr{text, 0}},
			{"futimesat", 261, [6]uintptr{here, text, 0}},
		}...)
	}
	for _, try := range tries {
		if _, _, errno := unix.Syscall6(try.number, try.with[0], try.with[1], try.with[2], try.with[3], try.with[4], try.with[5]); errno == 0 {
			fmt.Println("allowed:", try.what)
		}
	}
	runtime.KeepAlive(path)
	runtime.KeepAlive(name)
	runtime.KeepAlive(nothing)
}

var affinity uint64 = 1

const pageTables, manyThreads, manyProcesses = "page tables", "threads ", "processes"

// fillPageTables holds memory in none of the process's own pages: it reads one
// byte in each 2 MiB of a mapping of 128 GiB, which costs a table of 4 KiB each.
func fillPageTables() {
	const size, step = 128 << 30, 2 << 20
	mapped, err := unix.Mmap(-1, 0, size, unix.PROT_READ, unix.MAP_PRIVATE|unix.MAP_ANON|unix.MAP_NORESERVE)
	if err == nil {
		err = unix.Madvise(mapped, unix.MADV_NOHUGEPAGE)
	}
	if err != nil {
		fmt.Println("no such mapping here:", err)
		return
	}
	var sum byte
	for at := 0; at < size; at += step {
		sum += mapped[at]
	}
	time.Sleep(5 * time.Second)
	fmt.Println("held them all", sum)
}

// probeIn puts this test's own program into a tenant's folder.
func probeIn(t *testing.T, s server, tenant string) {
	t.Helper()
	s.must(t, tenant, "true")
	source, err := os.Open("/proc/self/exe")
	if err != nil {
		t.Fatal(err)
	}
	defer source.Close()
	program, err := os.OpenFile(s.file(tenant, "probe"), os.O_CREATE|os.O_WRONLY, 0o700)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.Copy(program, source); err != nil {
		t.Fatal(err)
	}
	if err := program.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestTheMemoryOfPageTablesIsCounted(t *testing.T) {
	confines(t)
	s := newServer(t, func(options *hostcommand.Options) { options.MaxMemory = 128 << 20 })
	probeIn(t, s, "acme")
	result, err := s.Run(t.Context(), hostcommand.Command{Tenant: "acme", Program: "./probe",
		Variables: []hostcommand.Variable{{Name: probeVariable, Value: pageTables}}})
	if strings.Contains(result.Stdout, "no such mapping") {
		t.Skip(result.Stdout)
	}
	if err == nil || !strings.Contains(err.Error(), "max_memory_mb") {
		t.Errorf("error = %v with %q, want the memory limit", err, result.Stdout)
	}
}

// A program for many processors has a thread or more for each of them. One with
// hundreds takes the places of others.
func TestACustomersThreadsAreLimited(t *testing.T) {
	confines(t)
	s := newServer(t, nil)
	probeIn(t, s, "acme")
	for threads, fits := range map[int]bool{45: true, 700: false} {
		result, err := s.Run(t.Context(), hostcommand.Command{Tenant: "acme", Program: "./probe",
			Variables: []hostcommand.Variable{{Name: probeVariable, Value: manyThreads + strconv.Itoa(threads) + " 700ms 1"}}})
		if held := err == nil && result.ExitCode == 0; held != fits {
			t.Errorf("%d threads: held %v, want %v: %v %.300s", threads, held, fits, err, result.Stderr)
		}
	}
}

func TestACustomersCommandLeavesOtherFilesAndProcessesAsTheyAre(t *testing.T) {
	confines(t)
	s := newServer(t, nil)
	probeIn(t, s, "acme")
	outside := filepath.Join(s.root, "commands", "database.db")
	if err := os.WriteFile(outside, []byte("the database"), 0o644); err != nil {
		t.Fatal(err)
	}
	result, err := s.Run(t.Context(), hostcommand.Command{Tenant: "acme", Program: "./probe",
		Variables: []hostcommand.Variable{{Name: probeVariable, Value: fmt.Sprintf("%s %d", outside, os.Getpid())}}})
	if err != nil {
		t.Fatal(err)
	}
	if result.ExitCode != 0 || strings.TrimSpace(result.Stdout) != "" {
		t.Errorf("exit code %d, and the kernel let through:\n%s%s", result.ExitCode, result.Stdout, result.Stderr)
	}
	if info, err := os.Stat(outside); err != nil || info.Mode().Perm() != 0o644 {
		t.Errorf("the file is now %v, %v", info, err)
	}
	// With its own files it may do all of that, and no more through a link: git and
	// tar work.
	s.must(t, "acme", "echo x > a && touch -d 2020-01-01 a && cp -p a b && chmod 600 b && chown $(id -u) b && mv b c && nice -n 1 true && rm a c")
	s.must(t, "acme", fmt.Sprintf("ln -s %q link; ! chmod 777 link && ! touch -d 2020-01-01 link", outside))
	if info, err := os.Stat(outside); err != nil || info.Mode().Perm() != 0o644 || info.ModTime().Year() == 2020 {
		t.Errorf("through a link, the file is now %v, %v", info, err)
	}
}

// What a command shut away in its temporary folder does not stay there.
func TestACommandLeavesNothingInItsTemporaryFolder(t *testing.T) {
	confines(t)
	s := newServer(t, nil)
	s.must(t, "acme", `mkdir -p "$TMPDIR/shut/in" && echo x > "$TMPDIR/shut/in/file" && chmod 000 "$TMPDIR/shut/in" "$TMPDIR/shut"`)
	if left, err := os.ReadDir(filepath.Join(s.root, "commands", ".tmp")); err != nil || len(left) != 0 {
		t.Errorf("left behind: %v, %v", left, err)
	}
}

// The kernel holds a command's processes to a number, between the looks taken: a
// fork bomb doubles in a millisecond.
func TestAForkBombStaysSmall(t *testing.T) {
	s := newServer(t, func(options *hostcommand.Options) { options.MaxProcesses = 8 })
	for _, tenant := range []string{"home", "acme"} {
		t.Run(tenant, func(t *testing.T) {
			if tenant == "acme" {
				confines(t)
			} else if os.Geteuid() == 0 {
				t.Skip("the kernel limits root's processes nowhere")
			}
			began := time.Now()
			_, err := s.line(t, tenant, `b() { b | b & }; b; sleep 20`)
			if took := time.Since(began); took > 10*time.Second {
				t.Errorf("it took %v and ended with %v", took, err)
			}
			s.must(t, tenant, "true")
		})
	}
}

// Fork bombs that follow and overlap each other never take the places the server
// needs for threads of its own, whatever limit its container has.
func TestForkBombsTogetherLeaveTheServerRoom(t *testing.T) {
	confines(t)
	const bomb = `b() { b | b & }; b; sleep 1`
	for name, owners := range map[string]int{"of customers": 0, "of the owner too": 4} {
		t.Run(name, func(t *testing.T) {
			s := newServer(t, func(options *hostcommand.Options) { options.MaxProcesses = 256 })
			var running sync.WaitGroup
			// Each starts as another is being ended, when the count of what runs jumps.
			until := time.Now().Add(3 * time.Second)
			for index := range 8 + owners {
				tenant := fmt.Sprintf("customer%d", index)
				if index >= 8 {
					tenant = "home"
				}
				running.Go(func() {
					for time.Now().Before(until) {
						_, _ = s.line(t, tenant, bomb)
					}
				})
			}
			if owners == 0 {
				running.Go(func() {
					result, err := s.line(t, "home", `i=0; while [ $i -lt 60 ]; do /bin/true || exit 9; sleep 0.05; i=$((i+1)); done`)
					if err != nil || result.ExitCode != 0 {
						// Without a namespace and without a limit on the container it can be
						// refused a process for the moment a bomb lives; the guide says so.
						t.Logf("the owner's command beside them: %v, %+v", err, result)
					}
				})
			}
			// The server's own threads: this process ends where one has no place.
			for time.Now().Before(until) {
				var threads sync.WaitGroup
				for range 40 {
					threads.Go(func() {
						runtime.LockOSThread() // Never unlocked, so the thread ends with it.
						_ = unix.Nanosleep(&unix.Timespec{Nsec: 5e6}, nil)
					})
				}
				threads.Wait()
			}
			running.Wait()
			s.must(t, "acme", "true")
		})
	}
}

// Customers that only hold on to all their threads leave the owner's commands be,
// for as long as they last.
func TestCustomersThatHoldTheirThreadsLeaveTheOwnerRoom(t *testing.T) {
	confines(t)
	s := newServer(t, nil)
	var holding sync.WaitGroup
	for index := range 4 {
		tenant := fmt.Sprintf("customer%d", index)
		probeIn(t, s, tenant)
		holding.Go(func() {
			result, err := s.Run(t.Context(), hostcommand.Command{Tenant: tenant, Program: "./probe",
				Variables: []hostcommand.Variable{{Name: probeVariable, Value: manyThreads + "45 5s 1"}}})
			if err != nil || result.ExitCode != 0 {
				t.Errorf("a customer's own threads: %v, %.300s", err, result.Stderr)
			}
		})
	}
	time.Sleep(2 * time.Second)
	for range 20 {
		if result := s.must(t, "home", "/bin/true | /bin/true"); result.ExitCode != 0 {
			t.Errorf("%+v", result)
		}
	}
	holding.Wait()
}

// One customer that takes more than its part while there is plenty does not keep the
// others out: it is ended when they need it.
func TestOneCustomersThreadsDoNotKeepOthersOut(t *testing.T) {
	confines(t)
	s := newServer(t, func(options *hostcommand.Options) { options.MaxProcesses = 256 })
	probeIn(t, s, "acme")
	for _, threads := range []int{150, 300, 440, 470, 500} {
		var holding sync.WaitGroup
		holding.Go(func() {
			_, _ = s.Run(t.Context(), hostcommand.Command{Tenant: "acme", Program: "./probe",
				Variables: []hostcommand.Variable{{Name: probeVariable, Value: manyThreads + strconv.Itoa(threads) + " 3s 1"}}})
		})
		time.Sleep(500 * time.Millisecond)
		for range 5 {
			if result := s.must(t, "globex", "/bin/true"); result.ExitCode != 0 {
				t.Errorf("beside %d threads: %+v", threads, result)
			}
		}
		holding.Wait()
	}
}

// Customers that let go of their threads and take them again neither keep an owner's
// command that runs already from starting what it needs, nor get one that takes all it
// can to fill the container.
func TestCustomersThatComeAndGoWhileTheOwnerRuns(t *testing.T) {
	confines(t)
	for name, greedy := range map[string]bool{"needs a few": false, "takes all it can": true} {
		t.Run(name, func(t *testing.T) {
			s := newServer(t, func(options *hostcommand.Options) { options.MaxProcesses = 4000 })
			probeIn(t, s, "home")
			var running sync.WaitGroup
			for index := range 4 {
				tenant := fmt.Sprintf("customer%d", index)
				probeIn(t, s, tenant)
				running.Go(func() {
					_, _ = s.Run(t.Context(), hostcommand.Command{Tenant: tenant, Program: "./probe",
						Variables: []hostcommand.Variable{{Name: probeVariable, Value: manyThreads + "45 500ms 9"}}})
				})
			}
			if greedy {
				_, _ = s.Run(t.Context(), hostcommand.Command{Tenant: "home", Program: "./probe",
					Variables: []hostcommand.Variable{{Name: probeVariable, Value: manyProcesses}}})
			} else if result := s.must(t, "home", `i=0; while [ $i -lt 80 ]; do /bin/true || exit 9; sleep 0.05; i=$((i+1)); done`); result.ExitCode != 0 {
				t.Errorf("%+v", result)
			}
			running.Wait()
		})
	}
}

// The walls leave a customer what the node is mostly for. The image for commands
// runs this test too; see scripts/smoke-commands.sh.
func TestACustomerRendersAVideo(t *testing.T) {
	confines(t)
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("no ffmpeg here")
	}
	s := newServer(t, func(options *hostcommand.Options) {
		options.MaxProcesses, options.MaxMemory, options.Timeout = 256, 2<<30, time.Minute
	})
	if _, err := s.Run(t.Context(), hostcommand.Command{Tenant: "acme", Program: "ffmpeg", Arguments: []string{
		"-y", "-v", "error", "-f", "lavfi", "-i", "color=navy:s=270x480:d=1", "-f", "lavfi", "-i", "sine=d=1",
		"-c:v", "libx264", "-c:a", "aac", "-movflags", "+faststart", "out.mp4",
	}}); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(s.file("acme", "out.mp4")); err != nil || info.Size() < 1000 {
		t.Errorf("the video: %v, %v", info, err)
	}
}

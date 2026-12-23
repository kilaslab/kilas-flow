package codingagent

import (
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"golang.org/x/sys/unix"
)

const countVariable = "CODINGAGENT_TEST_COUNT_PROCESSES"

func init() {
	if os.Getenv(countVariable) != "" {
		os.Exit(printCounted())
	}
}

// printCounted counts in a process of its own: under the limits it tries, one with
// more going on could not start a thread.
func printCounted() int {
	counted, err := countedProcesses()
	if err != nil {
		fmt.Println(err)
		return 1
	}
	var after unix.Rlimit
	if err := unix.Getrlimit(unix.RLIMIT_NPROC, &after); err != nil {
		fmt.Println(err)
		return 1
	}
	fmt.Println(counted, after.Cur)
	return 0
}

func TestTheKernelsCountOfAUsersProcessesIsFound(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("the kernel limits root's processes nowhere")
	}
	var limit unix.Rlimit
	if err := unix.Getrlimit(unix.RLIMIT_NPROC, &limit); err != nil {
		t.Fatal(err)
	}
	count := func() int {
		t.Helper()
		command := exec.Command(os.Args[0])
		command.Env = append(os.Environ(), countVariable+"=1")
		out, err := command.CombinedOutput()
		if err != nil {
			t.Fatalf("%v: %s", err, out)
		}
		counted, after, _ := strings.Cut(strings.TrimSpace(string(out)), " ")
		if after != strconv.FormatUint(limit.Cur, 10) {
			t.Errorf("the limit is %s afterwards, want %d as before", after, limit.Cur)
		}
		number, err := strconv.Atoi(counted)
		if err != nil {
			t.Fatal(err)
		}
		return number
	}
	const more = 200
	before := count()
	for range more {
		sleeper := exec.Command("sleep", "60")
		if err := sleeper.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = sleeper.Process.Kill(); _ = sleeper.Wait() })
	}
	time.Sleep(100 * time.Millisecond)
	// Other tests of this user come and go meanwhile.
	if after := count(); before < 1 || after < before+more/2 || after > before+2*more {
		t.Errorf("counted %d, and %d with %d more processes", before, after, more)
	}
}

func TestARunLeavesItsContainerRoomForTheServer(t *testing.T) {
	file := func(text string) *fstest.MapFile { return &fstest.MapFile{Data: []byte(text)} }
	for name, c := range map[string]struct {
		machine fstest.MapFS
		room    uint64
		bounded bool
	}{
		"no control groups": {fstest.MapFS{}, 0, false},
		"no limit":          {fstest.MapFS{"proc/self/cgroup": file("0::/\n"), "sys/fs/cgroup/pids.max": file("max\n")}, 0, false},
		"a container": {fstest.MapFS{"proc/self/cgroup": file("0::/\n"),
			"sys/fs/cgroup/pids.max": file("1024\n"), "sys/fs/cgroup/pids.current": file("24\n")}, 1000, true},
		"a service, in a slice with less": {fstest.MapFS{"proc/self/cgroup": file("0::/system.slice/kilasflow.service\n"),
			"sys/fs/cgroup/system.slice/kilasflow.service/pids.max": file("4915\n"), "sys/fs/cgroup/system.slice/kilasflow.service/pids.current": file("15\n"),
			"sys/fs/cgroup/system.slice/pids.max": file("400\n"), "sys/fs/cgroup/system.slice/pids.current": file("100\n")}, 300, true},
		"an older machine, told the path outside": {fstest.MapFS{"proc/self/cgroup": file("9:name=systemd:/docker/1\n8:pids:/docker/1\n"),
			"sys/fs/cgroup/pids/pids.max": file("100\n"), "sys/fs/cgroup/pids/pids.current": file("120\n")}, 0, true},
	} {
		if room, bounded := freeProcesses(c.machine); room != c.room || bounded != c.bounded {
			t.Errorf("%s: %d, %v, want %d, %v", name, room, bounded, c.room, c.bounded)
		}
	}
}

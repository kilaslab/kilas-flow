package codingagent

import (
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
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

package codingagent

import (
	"errors"
	"fmt"
	"math"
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

func TestTheLimitAroundTheServerIsFound(t *testing.T) {
	file := func(text string) *fstest.MapFile { return &fstest.MapFile{Data: []byte(text)} }
	for name, c := range map[string]struct {
		machine fstest.MapFS
		want    places
	}{
		"no control groups": {fstest.MapFS{}, places{}},
		"no limit":          {fstest.MapFS{"proc/self/cgroup": file("0::/\n"), "sys/fs/cgroup/pids.max": file("max\n")}, places{}},
		"a container": {fstest.MapFS{"proc/self/cgroup": file("0::/\n"),
			"sys/fs/cgroup/pids.max": file("1024\n"), "sys/fs/cgroup/pids.current": file("24\n")}, places{bounded: true, most: 1024, free: 1000, set: 1000}},
		"a service, in a slice with less": {fstest.MapFS{"proc/self/cgroup": file("0::/system.slice/kilasflow.service\n"),
			"sys/fs/cgroup/system.slice/kilasflow.service/pids.max": file("4915\n"), "sys/fs/cgroup/system.slice/kilasflow.service/pids.current": file("15\n"),
			"sys/fs/cgroup/system.slice/pids.max": file("400\n"), "sys/fs/cgroup/system.slice/pids.current": file("100\n")}, places{bounded: true, most: 400, free: 300, set: 300}},
		"an older machine, told the path outside": {fstest.MapFS{"proc/self/cgroup": file("9:name=systemd:/docker/1\n8:pids:/docker/1\n"),
			"sys/fs/cgroup/pids/pids.max": file("100\n"), "sys/fs/cgroup/pids/pids.current": file("120\n")}, places{bounded: true, most: 100, free: 0, set: 0}},
		"a path that leads out of what a container sees": {fstest.MapFS{"proc/self/cgroup": file("0::/../../kilasflow.service\n"),
			"sys/fs/cgroup/pids.max": file("1024\n"), "sys/fs/cgroup/pids.current": file("24\n")}, places{bounded: true, most: 1024, free: 1000, set: 1000}},
		"a machine without a limit": {fstest.MapFS{"proc/self/cgroup": file("0::/\n"), "sys/fs/cgroup/pids.max": file("max\n"),
			"proc/sys/kernel/threads-max": file("128532\n"), "proc/sys/kernel/pid_max": file("4194304\n"),
			"proc/loadavg": file("0.00 0.10 12.77 1/133 3725\n")}, places{bounded: true, most: 9057, free: 8924, set: math.MaxUint64}},
		"a container on a busy machine": {fstest.MapFS{"proc/self/cgroup": file("0::/\n"),
			"sys/fs/cgroup/pids.max": file("4096\n"), "sys/fs/cgroup/pids.current": file("96\n"),
			"proc/sys/kernel/threads-max": file("128532\n"), "proc/sys/kernel/pid_max": file("32768\n"),
			"proc/loadavg": file("0.00 0.10 12.77 1/7057 3725\n")}, places{bounded: true, most: 4096, free: 2000, set: 4000}},
		"two controllers mounted as one": {fstest.MapFS{"proc/self/cgroup": file("3:misc,pids:/kf\n"),
			"sys/fs/cgroup/misc,pids/kf/pids.max": file("1024\n"), "sys/fs/cgroup/misc,pids/kf/pids.current": file("24\n")}, places{bounded: true, most: 1024, free: 1000, set: 1000}},
	} {
		if got := placesAround(c.machine); got != c.want {
			t.Errorf("%s: %+v, want %+v", name, got, c.want)
		}
	}
}

// Whatever runs, the customers' programs together leave the owner a third and the
// server its reserve.
func TestTheCustomersPartsLeaveRoom(t *testing.T) {
	for _, c := range []struct {
		processes, beside int
		around            uint64
		each, most        int
	}{
		{256, 4, 0, 1024, 1024},
		{8, 4, 0, 256, 256},
		{256, 4, 1 << 20, 1024, 1024},
		{256, 4, 4915, 366, 1024},
		{256, 4, 4096, 298, 1024},
		{256, 4, 1024, 66, 532},
		{256, 4, 200, 0, 0},
		{256, 1, 200, 33, 66},
	} {
		around := places{}
		if c.around > 0 {
			around.limit(c.around, 0)
		}
		each, most, err := share(c.processes, c.beside, around)
		if each != c.each || most != c.most || (err == nil) != (c.each > 0) {
			t.Errorf("%+v: %d, %d, %v", c, each, most, err)
		}
		if c.around > 0 && uint64(each*c.beside)*3+around.reserve(c.beside) > c.around {
			t.Errorf("%+v: %d of them leave no room", c, each)
		}
	}
}

func TestTheCeilingKeepsWhatOthersNeed(t *testing.T) {
	// 1024 places: 224 for the server and 266 in a third of the rest.
	for name, c := range map[string]struct {
		most, now, counted uint64
		customer, apart    bool
		want               uint64
		refused            error
	}{
		"a customer's leaves the owner's third":    {1024, 24, 20, true, false, 530, nil},
		"an owner's may take all":                  {1024, 24, 20, false, false, 796, nil},
		"an owner's leaves customers apart theirs": {1024, 24, 20, false, true, 530, nil},
		"also when they have them":                 {1024, 290, 286, false, true, 530, nil},
		"customers took theirs":                    {1024, 530, 526, true, false, 0, errNoPlaces},
		"a neighbour of the same user":             {1024, 24, 320, true, false, 534, nil},
		"too many neighbours":                      {1024, 24, 600, true, false, 0, errNeighbours},
		"neighbours are not the owner's trouble":   {1024, 24, 600, false, false, 1376, nil},
		"too small for customers":                  {200, 30, 25, false, true, 95, nil},
	} {
		around := places{}
		around.limit(c.most, c.now)
		got, err := around.ceiling(c.counted, 100, 4, c.customer, c.apart)
		if got != c.want || !errors.Is(err, c.refused) {
			t.Errorf("%s: %d, %v; want %d, %v", name, got, err, c.want, c.refused)
		}
	}
	// 7500 places for the machine by its memory, nearly taken by others.
	busy := places{bounded: true, most: 1492, free: 100, set: math.MaxUint64}
	for left, more := range map[uint64]uint64{math.MaxUint64: fewestThreads, 1000: fewestThreads, 700: 700 - 224 - 422, 300: 0} {
		busy.set = left
		got, err := busy.ceiling(700, 1024, 4, false, true)
		if more == 0 && !errors.Is(err, errNoPlaces) || more > 0 && got != 700+more {
			t.Errorf("the owner on a busy machine, with %d in its container: %d, %v", left, got, err)
		}
	}
	if _, err := busy.ceiling(700, 1024, 4, true, true); !errors.Is(err, errNoPlaces) {
		t.Errorf("a customer on a busy machine: %v", err)
	}
}

// Nobody's program holds more than its part where the next customer's could not start.
func TestACustomerWithMoreThanItsPartNeverKeepsOthersOut(t *testing.T) {
	for _, most := range []uint64{512, 1024, 2048, 4096, 1 << 16} {
		for _, beside := range []int{1, 4, 11, 32} {
			if _, _, err := share(256, beside, places{bounded: true, most: most, free: most}); err != nil {
				continue // None starts at all, and it says so.
			}
			for free := range most {
				around := places{bounded: true, most: most, free: free}
				if _, err := around.ceiling(most-free, 256, beside, true, false); err != nil && !around.short(beside) {
					t.Fatalf("%d places, %d beside, %d free: refused and not short", most, beside, free)
				}
			}
		}
	}
}

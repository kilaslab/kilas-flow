//go:build linux

package jsworker

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"
)

// nodeSupported says whether this platform can confine a node worker.
const nodeSupported = true

// nodeStack is the main thread's stack in a node worker, and what V8 may use
// of it. goja allows 10,000 nested calls; V8's default stack holds fewer.
const (
	nodeStack      = 32 << 20
	nodeStackForV8 = 24 << 20
)

// becomeNode turns a worker that has read its hello into the operator's node.
// It takes from the process everything a goja worker loses, except what node
// needs to start, and then executes it. Execution keeps the namespaces, the
// session, no_new_privs, the landlock domain, the resource limits, the OOM
// preference and the parent-death signal. It does not keep a process
// undumpable: see layerUndumpable below.
//
// It returns only when something failed, with the exit code.
func becomeNode(stderr io.Writer, hello message) int {
	// Execution keeps the credentials of the thread that asks for it, so the
	// landlock domain and no_new_privs have to be this thread's.
	runtime.LockOSThread()
	refuse := func(what string, err error) int {
		fmt.Fprintf(stderr, "kilasflow js worker: %s: %v\n", what, err)
		return 3
	}
	sources, err := nodeSources()
	if err != nil {
		return refuse("reading the runtime", err)
	}
	if err := passSources(sources); err != nil {
		return refuse("handing node the runtime", err)
	}
	if err := limitNode(hello.HeapCeiling); err != nil {
		return refuse("limiting node", err)
	}
	covers, err := confineNode(hello.Node)
	if err != nil {
		return refuse(layerLandlock, err)
	}
	confined, err := json.Marshal(confinement{
		Active: []string{fmt.Sprintf("%s (%s)", layerLandlock, covers), "no core dump"},
	})
	if err != nil {
		return refuse("describing the confinement", err)
	}
	argv := hello.Node.arguments(hello.HeapCeiling, nodeStackForV8>>10, string(confined))
	// Go leaves pipes it was handed as it found them; node reads and writes
	// these without an event loop, so they must block.
	for fd := range 2 {
		_ = syscall.SetNonblock(fd, false)
	}
	err = syscall.Exec(hello.Node.Path, argv, nodeEnvironment())
	return refuse("starting "+hello.Node.Path, err)
}

// passSources puts the runtime's scripts on sourcesDescriptor, in memory no
// file system shows. The memory is sealed, so nothing can change it.
func passSources(sources []byte) error {
	fd, err := unix.MemfdCreate("kilasflow-js", unix.MFD_CLOEXEC|unix.MFD_ALLOW_SEALING)
	if err != nil {
		return err
	}
	file := os.NewFile(uintptr(fd), "sources")
	defer file.Close()
	if _, err := file.Write(sources); err != nil {
		return err
	}
	if _, err := unix.FcntlInt(uintptr(fd), unix.F_ADD_SEALS, unix.F_SEAL_WRITE|unix.F_SEAL_SHRINK|unix.F_SEAL_GROW|unix.F_SEAL_SEAL); err != nil {
		return err
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return err
	}
	// Any descriptor Go holds there is its own, and is closed on execution
	// anyway; only the copy made here survives it.
	return unix.Dup3(fd, sourcesDescriptor, 0)
}

// limitNode sets the limits node inherits. RLIMIT_DATA counts the private
// memory a process may write to, and not what it only reserved.
func limitNode(heapCeiling uint64) error {
	limits := []struct {
		resource int
		value    uint64
	}{
		{unix.RLIMIT_DATA, dataLimit(heapCeiling)},
		{unix.RLIMIT_CORE, 0},
	}
	for _, limit := range limits {
		if err := unix.Setrlimit(limit.resource, &unix.Rlimit{Cur: limit.value, Max: limit.value}); err != nil {
			return err
		}
	}
	var stack unix.Rlimit
	if err := unix.Getrlimit(unix.RLIMIT_STACK, &stack); err != nil {
		return err
	}
	if stack.Max < nodeStack {
		return fmt.Errorf("the hard limit on a stack is %d KiB, and node needs %d", stack.Max>>10, nodeStack>>10)
	}
	stack.Cur = nodeStack
	if err := unix.Setrlimit(unix.RLIMIT_STACK, &stack); err != nil {
		return err
	}
	_ = os.WriteFile("/proc/self/oom_score_adj", []byte("1000"), 0)
	return nil
}

// confineNode enters a landlock domain that, beyond what a goja worker's
// allows, lets node be executed and its libraries read. Every file is named:
// no directory but the time zone database is opened. A kernel that cannot
// restrict files is refused, because nothing else would keep them closed.
func confineNode(node *NodeRuntime) (covers string, err error) {
	ruleset, covered, err := newRuleset()
	if err != nil {
		return "", err
	}
	defer unix.Close(ruleset)
	const read, execute = unix.LANDLOCK_ACCESS_FS_READ_FILE, unix.LANDLOCK_ACCESS_FS_EXECUTE
	for _, path := range []string{node.Path, node.Interpreter} {
		if path == "" {
			continue
		}
		if err := grantFile(ruleset, path, read|execute, true); err != nil {
			return "", err
		}
	}
	for _, path := range node.Libraries {
		if err := grantFile(ruleset, path, read, true); err != nil {
			return "", err
		}
	}
	// Where the loader looks its libraries up, and the local time zone.
	lookups, _ := filepath.Glob("/etc/ld-musl-*.path")
	for _, path := range append(lookups, "/etc/ld.so.cache", "/etc/localtime") {
		if err := grantFile(ruleset, path, read, false); err != nil {
			return "", err
		}
	}
	for _, source := range zoneSources() {
		if err := grantReading(ruleset, source); err != nil {
			return "", err
		}
	}
	if _, _, errno := syscall.RawSyscall6(syscall.SYS_PRCTL, prSetNoNewPrivs, 1, 0, 0, 0, 0); errno != 0 {
		return "", fmt.Errorf("no_new_privs could not be set (%v)", errno)
	}
	if _, _, errno := unix.RawSyscall(unix.SYS_LANDLOCK_RESTRICT_SELF, uintptr(ruleset), 0, 0); errno != 0 {
		return "", fmt.Errorf("the domain was refused (%v)", errno)
	}
	return strings.Join(covered, ", "), nil
}

// grantFile grants access to one file.
func grantFile(ruleset int, path string, access uint64, needed bool) error {
	fd, err := unix.Open(path, unix.O_PATH|unix.O_CLOEXEC, 0)
	if err != nil {
		if needed {
			return fmt.Errorf("opening %s, which node needs (%v)", path, err)
		}
		return nil
	}
	defer unix.Close(fd)
	var stat unix.Stat_t
	if err := unix.Fstat(fd, &stat); err != nil {
		return err
	}
	if stat.Mode&unix.S_IFMT != unix.S_IFREG {
		if needed {
			return fmt.Errorf("%s, which node needs, is not a file", path)
		}
		return nil
	}
	rule := unix.LandlockPathBeneathAttr{Allowed_access: access, Parent_fd: int32(fd)}
	if _, _, errno := unix.Syscall6(unix.SYS_LANDLOCK_ADD_RULE, uintptr(ruleset), unix.LANDLOCK_RULE_PATH_BENEATH, uintptr(unsafe.Pointer(&rule)), 0, 0, 0); errno != 0 {
		return fmt.Errorf("%s could not be granted (%v)", path, errno)
	}
	return nil
}

// residentMemory is the private memory a process holds, or 0 when it cannot
// be read. A worker's own word is not asked for.
func residentMemory(pid int) uint64 {
	text, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/statm")
	if err != nil {
		return 0
	}
	fields := strings.Fields(string(text))
	if len(fields) < 3 {
		return 0
	}
	resident, _ := strconv.ParseUint(fields[1], 10, 64)
	shared, _ := strconv.ParseUint(fields[2], 10, 64)
	if shared > resident {
		return 0
	}
	return (resident - shared) * uint64(os.Getpagesize())
}

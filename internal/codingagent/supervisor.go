//go:build unix

package codingagent

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"syscall"
	"time"
)

// The two processes this package starts between itself and an agent are this
// binary again, told apart by one variable.
//
// The supervisor stays: it starts the agent, waits, and ends whatever the agent
// left behind. It holds the run together because it alone can: a process the
// agent detached, with setsid or a double fork, is nobody's child but the
// supervisor's, which asked the kernel to be given such orphans. Its stdin is
// the lifeline: the end of it, a cancel or the death of the process that held
// the other end, ends the run.
//
// The launcher does not stay: it confines itself and becomes the agent.
const (
	roleVariable   = "KILASFLOW_CODING_AGENT_ROLE"
	roleSupervisor = "supervisor"
	roleLauncher   = "launcher"
)

const (
	// stopGrace is what an agent is given to end by itself once asked to.
	stopGrace = 2 * time.Second
	// stopLimit is what its supervisor is given to end it and all it started.
	stopLimit = 10 * time.Second
	// maxFileSize is the largest single file a run may write.
	maxFileSize = 2 << 30
	maxSpec     = 8 << 20
)

// command is one program to run under a supervisor.
type command struct {
	Path string   `json:"path"`
	Args []string `json:"args"`
	Env  []string `json:"env"`
	Dir  string   `json:"dir"`
	// Stdin is what the program reads.
	Stdin string `json:"stdin"`
	// Domain confines the program. Nil runs it with this user's own reach,
	// which only an operator can ask for.
	Domain *domain `json:"domain,omitempty"`
	// Program marks one of the Execute Command node, which the kernel ends
	// before the server when memory runs out. It has at most Threads processes and
	// threads where the kernel counts it alone, and as many as Beside of a customer's
	// and of the owner's run at once. Apart says that a customer's are counted alone.
	Program bool `json:"program,omitempty"`
	Threads int  `json:"threads,omitempty"`
	Beside  int  `json:"beside,omitempty"`
	Apart   bool `json:"apart,omitempty"`
	// Held is how many threads customers' programs have now.
	Held int `json:"held,omitempty"`
	// User and Group are who starts it.
	User  int `json:"user"`
	Group int `json:"group"`
	// Isolate starts the program in a network of its own, in which its
	// supervisor listens on the ports of Listen. Serve is given each listener,
	// in their order, before the program starts.
	Isolate bool                 `json:"isolate,omitempty"`
	Listen  []int                `json:"listen,omitempty"`
	Serve   func([]net.Listener) `json:"-"`
}

// status is what a supervisor writes: the agent's process group once it has one,
// and how the agent ended.
type status struct {
	Group int   `json:"group,omitempty"`
	Ended *exit `json:"ended,omitempty"`
}

// exit is how a supervised program ended.
type exit struct {
	Code   int    `json:"code"`
	Signal string `json:"signal,omitempty"`
	// Failure is why the program never started.
	Failure string `json:"failure,omitempty"`
}

// ServeRole runs this process as a supervisor or a launcher when it was started
// as one, and reports whether it was. Main calls it before anything else.
func ServeRole() (code int, handled bool) {
	role := os.Getenv(roleVariable)
	switch role {
	case roleSupervisor:
		return supervise(), true
	case roleLauncher:
		return launch(), true
	}
	return 0, false
}

// supervised is a program running under its supervisor.
type supervised struct {
	Stdout io.ReadCloser
	Stderr io.ReadCloser

	cmd      *exec.Cmd
	lifeline io.WriteCloser
	// said is closed when the supervisor has nothing more to say: it reported,
	// or it is gone. ended is nil if it never reported, and group is the
	// agent's.
	said  chan struct{}
	ended *exit
	group int
}

// start runs a command under a supervisor. Every descriptor of the caller's is
// close-on-exec, so the supervisor holds only the ones named here.
func start(run command) (*supervised, error) {
	run.User, run.Group = os.Geteuid(), os.Getegid()
	if os.Getenv(roleVariable) != "" {
		return nil, errors.New("this process was started to hold an agent, and its main function never asked (codingagent.ServeRole)")
	}
	spec, err := json.Marshal(run)
	if err != nil {
		return nil, err
	}
	statusRead, statusWrite, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	defer statusWrite.Close()

	cmd := exec.Command(selfExecutable())
	cmd.Env = []string{roleVariable + "=" + roleSupervisor}
	cmd.Dir = "/"
	cmd.ExtraFiles = []*os.File{statusWrite}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	var ports *os.File
	if run.Isolate {
		mine, theirs, err := socketPair()
		if err != nil {
			statusRead.Close()
			return nil, err
		}
		defer mine.Close()
		defer theirs.Close()
		ports = mine
		cmd.ExtraFiles = append(cmd.ExtraFiles, theirs)
		isolateProcess(cmd.SysProcAttr)
	}
	child := &supervised{cmd: cmd, said: make(chan struct{})}
	if child.lifeline, err = cmd.StdinPipe(); err == nil {
		if child.Stdout, err = cmd.StdoutPipe(); err == nil {
			child.Stderr, err = cmd.StderrPipe()
		}
	}
	if err == nil {
		err = cmd.Start()
	}
	if err != nil {
		statusRead.Close()
		return nil, fmt.Errorf("start the agent's supervisor: %w", err)
	}
	go child.listen(statusRead)
	giveUp := func(err error) (*supervised, error) {
		child.Stop()
		if ended, _ := child.Wait(); ended.Failure != "" {
			err = errors.New(ended.Failure)
		}
		return nil, err
	}
	header := make([]byte, 4)
	binary.BigEndian.PutUint32(header, uint32(len(spec)))
	if _, err := child.lifeline.Write(append(header, spec...)); err != nil {
		return giveUp(fmt.Errorf("hand the agent's supervisor its work: %w", err))
	}
	if run.Isolate {
		// Its copy here would keep the wait below from ending with it.
		cmd.ExtraFiles[1].Close()
		listeners, err := receivePorts(ports, len(run.Listen))
		if err != nil {
			return giveUp(err)
		}
		if run.Serve != nil {
			run.Serve(listeners)
		} else {
			for _, listener := range listeners {
				listener.Close()
			}
		}
	}
	return child, nil
}

// listen reads what the supervisor says until it is gone. A supervisor that dies
// without reporting, killed by the kernel for memory say, leaves nobody holding
// the agent, so what can still be named is ended here, and the streams it may
// have kept open are given up.
func (child *supervised) listen(from *os.File) {
	defer from.Close()
	lines := json.NewDecoder(io.LimitReader(from, 64<<10))
	for {
		var said status
		if lines.Decode(&said) != nil {
			break
		}
		if said.Group > 0 {
			child.group = said.Group
		}
		if said.Ended != nil {
			child.ended = said.Ended
			break
		}
	}
	close(child.said)
	if child.ended != nil {
		return
	}
	_ = syscall.Kill(-child.cmd.Process.Pid, syscall.SIGKILL)
	if child.group > 0 {
		_ = syscall.Kill(-child.group, syscall.SIGKILL)
	}
	time.AfterFunc(stopGrace, child.letGo)
}

// letGo closes this end of the agent's streams, which ends whoever reads them.
func (child *supervised) letGo() {
	_ = child.Stdout.Close()
	_ = child.Stderr.Close()
}

// Stop ends the program and everything it started. It returns at once; Wait
// returns when nothing is left. It may be called more than once.
func (child *supervised) Stop() {
	_ = child.lifeline.Close()
	time.AfterFunc(stopLimit, func() {
		select {
		case <-child.said:
		default:
			// The supervisor was asked and has not managed; its end is the
			// kernel's word for the agent to end too.
			_ = syscall.Kill(-child.cmd.Process.Pid, syscall.SIGKILL)
		}
	})
}

// Wait waits for the program, and for every process it left, to end. The caller
// has read Stdout and Stderr to their end.
func (child *supervised) Wait() (exit, error) {
	<-child.said
	waited := child.cmd.Wait()
	_ = child.lifeline.Close()
	if child.ended == nil {
		return exit{}, fmt.Errorf("the agent's supervisor ended without a word (%v)", waited)
	}
	return *child.ended, nil
}

// output runs a command to its end and returns the start of what it printed.
func output(ctx context.Context, run command, limit int64) (string, exit, error) {
	child, err := start(run)
	if err != nil {
		return "", exit{}, err
	}
	stop := context.AfterFunc(ctx, child.Stop)
	defer stop()
	stderr := make(chan string, 1)
	go func() { stderr <- readSome(child.Stderr, limit) }()
	text := readSome(child.Stdout, limit)
	text = strings.TrimSpace(text + "\n" + <-stderr)
	ended, err := child.Wait()
	if err == nil && ctx.Err() != nil {
		err = ctx.Err()
	}
	return text, ended, err
}

// readSome reads a stream to its end and keeps the first limit bytes.
func readSome(stream io.Reader, limit int64) string {
	kept, _ := io.ReadAll(io.LimitReader(stream, limit))
	_, _ = io.Copy(io.Discard, stream)
	return string(kept)
}

// supervise is the supervisor's whole life.
func supervise() int {
	// The agent ends with this thread; see endWithParent.
	runtime.LockOSThread()
	say := json.NewEncoder(os.NewFile(3, "status"))
	syscall.CloseOnExec(3)
	report := func(ended exit) int {
		_ = say.Encode(status{Ended: &ended})
		return 0
	}
	adoptOrphans()
	limitProcess()

	header := make([]byte, 4)
	if _, err := io.ReadFull(os.Stdin, header); err != nil {
		return report(exit{Failure: "no work arrived"})
	}
	size := binary.BigEndian.Uint32(header)
	if size > maxSpec {
		return report(exit{Failure: "the work is too large"})
	}
	spec := make([]byte, size)
	if _, err := io.ReadFull(os.Stdin, spec); err != nil {
		return report(exit{Failure: "the work did not arrive whole"})
	}
	var run command
	if err := json.Unmarshal(spec, &run); err != nil {
		return report(exit{Failure: "the work could not be read"})
	}
	if run.Isolate {
		if err := keepIdentity(run.User, run.Group); err != nil {
			return report(exit{Failure: "the run's user could not be kept: " + err.Error()})
		}
		if err := openPorts(run.Listen, 4); err != nil {
			return report(exit{Failure: err.Error()})
		}
		_ = syscall.Close(4)
	}
	if run.Path == "" {
		return report(exit{})
	}
	stdin := run.Stdin
	run.Stdin = ""

	cmd := exec.Command(selfExecutable())
	cmd.Env = []string{roleVariable + "=" + roleLauncher}
	cmd.Dir = "/"
	cmd.Stdin = strings.NewReader(stdin)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	workRead, workWrite, err := os.Pipe()
	if err != nil {
		return report(exit{Failure: err.Error()})
	}
	failureRead, failureWrite, err := os.Pipe()
	if err != nil {
		return report(exit{Failure: err.Error()})
	}
	cmd.ExtraFiles = []*os.File{workRead, failureWrite}
	if run.Domain != nil {
		mine, theirs, err := socketPair()
		if err != nil {
			return report(exit{Failure: err.Error()})
		}
		defer theirs.Close()
		cmd.ExtraFiles = append(cmd.ExtraFiles, theirs)
		go keepWatch(*run.Domain, mine)
	}
	// A process group of the agent's own, so asking it to end reaches the
	// commands it is running and not this process.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	endWithParent(cmd.SysProcAttr)
	// The copy into a program that ended without reading its stdin must not
	// hold Wait back.
	cmd.WaitDelay = time.Second
	if err := cmd.Start(); err != nil {
		return report(exit{Failure: err.Error()})
	}
	_ = say.Encode(status{Group: cmd.Process.Pid})
	workRead.Close()
	failureWrite.Close()
	go func() {
		encoded, _ := json.Marshal(run)
		_, _ = workWrite.Write(encoded)
		workWrite.Close()
	}()

	ended := make(chan struct{})
	go func() {
		// The lifeline carries nothing more: any end of the read is the end of
		// the run.
		_, _ = io.Copy(io.Discard, os.Stdin)
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM)
		select {
		case <-ended:
			return
		case <-time.After(stopGrace):
		}
		// By descent and not by group, which the agent can leave; and again,
		// since it may be starting others.
		for {
			killDescendants(cmd.Process.Pid)
			select {
			case <-ended:
				return
			case <-time.After(10 * time.Millisecond):
			}
		}
	}()
	// Closed by the launcher's exec, so this ends as soon as the agent runs.
	failure, _ := io.ReadAll(io.LimitReader(failureRead, 4<<10))
	waited := cmd.Wait()
	close(ended)
	endDescendants(cmd.Process.Pid)

	result := exit{Failure: string(failure)}
	if state := cmd.ProcessState; state != nil {
		result.Code = state.ExitCode()
		if wait, ok := state.Sys().(syscall.WaitStatus); ok && wait.Signaled() {
			result.Signal = wait.Signal().String()
		}
	} else if waited != nil && result.Failure == "" {
		result.Failure = waited.Error()
	}
	return report(result)
}

// launch confines this process and becomes the program.
func launch() int {
	work, failure := os.NewFile(3, "work"), os.NewFile(4, "failure")
	syscall.CloseOnExec(4)
	const warden = 5 // The socket to the supervisor, of a confined program.
	fail := func(err error) int {
		_, _ = fmt.Fprint(failure, clip(err.Error(), 1<<10))
		return 126
	}
	encoded, err := io.ReadAll(work)
	work.Close()
	if err != nil {
		return fail(err)
	}
	var run command
	if err := json.Unmarshal(encoded, &run); err != nil {
		return fail(errors.New("the work could not be read"))
	}
	if err := os.Chdir(run.Dir); err != nil {
		return fail(errors.New("the folder could not be entered"))
	}
	syscall.Umask(0o077)
	runtime.LockOSThread()
	if run.Program {
		endFirst()
	}
	if run.Program {
		// The owner's own command goes on where the kernel does not say how many
		// there are: that limit is there for its mistakes.
		if err := limitProcesses(run.Threads, run.Beside, run.Isolate && run.User != 0, run.Domain != nil, run.Apart, run.Held); err != nil && (run.Domain != nil || errors.Is(err, errNoPlaces)) {
			return fail(err)
		}
	}
	if run.Domain != nil {
		if err := confineThread(*run.Domain, run.Isolate, warden); err != nil {
			return fail(fmt.Errorf("the agent could not be confined: %w", err))
		}
	}
	keepStandardStreams()
	return fail(fmt.Errorf("%s could not be started: %w", run.Path, syscall.Exec(run.Path, append([]string{run.Path}, run.Args...), run.Env)))
}

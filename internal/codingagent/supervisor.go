//go:build unix

package codingagent

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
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
	status   *os.File
}

// start runs a command under a supervisor. Every descriptor of the caller's is
// close-on-exec, so the supervisor holds only the ones named here.
func start(run command) (*supervised, error) {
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
	child := &supervised{cmd: cmd, status: statusRead}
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
	header := make([]byte, 4)
	binary.BigEndian.PutUint32(header, uint32(len(spec)))
	if _, err := child.lifeline.Write(append(header, spec...)); err != nil {
		child.Stop()
		_, _ = child.Wait()
		return nil, fmt.Errorf("hand the agent's supervisor its work: %w", err)
	}
	return child, nil
}

// Stop ends the program and everything it started. It returns at once; Wait
// returns when nothing is left. It may be called more than once.
func (child *supervised) Stop() { _ = child.lifeline.Close() }

// Wait waits for the program, and for every process it left, to end. The caller
// has read Stdout and Stderr to their end.
func (child *supervised) Wait() (exit, error) {
	defer child.status.Close()
	raw, _ := io.ReadAll(io.LimitReader(child.status, 64<<10))
	waited := child.cmd.Wait()
	_ = child.lifeline.Close()
	var ended exit
	if len(raw) == 0 || json.Unmarshal(raw, &ended) != nil {
		// The supervisor died before it could say anything, so nobody ended
		// what it was holding. Its process group is what is left to name.
		_ = syscall.Kill(-child.cmd.Process.Pid, syscall.SIGKILL)
		return exit{}, fmt.Errorf("the agent's supervisor ended without a word (%v)", waited)
	}
	return ended, nil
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
	status := os.NewFile(3, "status")
	syscall.CloseOnExec(3)
	report := func(ended exit) int {
		encoded, _ := json.Marshal(ended)
		_, _ = status.Write(encoded)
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
	// A process group of the agent's own, so asking it to end reaches the
	// commands it is running and not this process.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	// The copy into a program that ended without reading its stdin must not
	// hold Wait back.
	cmd.WaitDelay = time.Second
	if err := cmd.Start(); err != nil {
		return report(exit{Failure: err.Error()})
	}
	workRead.Close()
	failureWrite.Close()
	go func() {
		encoded, _ := json.Marshal(run)
		_, _ = workWrite.Write(encoded)
		workWrite.Close()
	}()
	// Closed by the launcher's exec, so this ends as soon as the agent runs.
	failure, _ := io.ReadAll(io.LimitReader(failureRead, 4<<10))

	ended := make(chan struct{})
	go func() {
		// The lifeline carries nothing more: any end of the read is the end of
		// the run.
		_, _ = io.Copy(io.Discard, os.Stdin)
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM)
		select {
		case <-ended:
		case <-time.After(stopGrace):
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		}
	}()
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
	if run.Domain != nil {
		if err := confineThread(*run.Domain); err != nil {
			return fail(fmt.Errorf("the agent could not be confined: %w", err))
		}
	}
	return fail(fmt.Errorf("%s could not be started: %w", run.Path, syscall.Exec(run.Path, append([]string{run.Path}, run.Args...), run.Env)))
}

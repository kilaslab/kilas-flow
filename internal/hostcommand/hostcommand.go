// Package hostcommand runs the Execute Command node's programs on the machine, or
// in the container, this process is in.
//
// Whose workspace a command comes from decides what it may do. In the server's own
// it is the owner's: it runs as this process's user with that user's reach, as a
// command typed on the server would. In any other the operator granted the node to
// a customer: the kernel then keeps the command to that tenant's folder and gives
// it no network, and where the kernel cannot, the command does not run.
//
// Neither is given this process's environment, which holds the encryption key, and
// both end with everything they started, at a limit, a cancel or the end of this
// process. Which tenants have the node at all is not decided here: the node
// registry hides it from the rest (internal/node/home.go).
package hostcommand

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/kilaslab/kilas-flow/internal/codingagent"
)

// Why the node does not run. The editor shows them and a run fails with them, so
// each names what to change and where.
const (
	Off = "commands are switched off on this server; its operator switches them on with commands.mode (KILASFLOW_COMMANDS_MODE)"

	NoSignIn = "commands run here once everybody has to sign in, because whoever reaches a server without that could run programs on it. " +
		"Create the server's owner account, or set KILASFLOW_AUTH_ENABLED=true; or, where nobody else can reach the server, set KILASFLOW_COMMANDS_MODE=on"

	WasOpen = "this server ran without a sign-in at some time, or was upgraded from 0.1.0, which did not record it. A workflow or an API key from then may be somebody else's. " +
		"Check them and remove what you do not know, then set KILASFLOW_COMMANDS_MODE=on and restart the server"

	SignInUnknown = "whether this server asks people to sign in could not be read, and commands run only where it does; try again"

	NoShell = "there is no shell where KilasFlow runs, which is how its published image is. " +
		"Run KilasFlow from an image that has one, with the programs your commands need; Dockerfile.commands in the repository builds it"
)

// shell runs a command line. Every Unix has it here, and a container without it
// has no shell.
const shell = "/bin/sh"

// Options is what the operator allows.
type Options struct {
	// Home is the server's own workspace.
	Home string
	// Off switches every command off.
	Off bool
	// Unowned says why this server is not surely its owner's alone, as NoSignIn
	// does, or nothing. Commands run only while it says nothing, and not when it
	// cannot tell. It is asked every time, since the answer can change while the
	// server runs. Nil asks nobody: the operator chose that.
	Unowned func(context.Context) (string, error)
	// FilesRoot holds each tenant's folder of the Read/Write Files from Disk
	// node. Empty puts the folders commands start in below Root.
	FilesRoot string
	// Root also holds the temporary folders of confined commands.
	Root string
	// Variables names those of this process that the server's own workspace's
	// commands also get.
	Variables []string

	Timeout       time.Duration
	MaxOutput     int64
	MaxMemory     int64
	MaxProcesses  int
	MaxConcurrent int
	Log           *slog.Logger
}

// Runner runs commands.
type Runner struct {
	options Options
	// own and others are the places of the server's own workspace and of all
	// other tenants together: a customer's commands never hold up the owner's.
	own, others chan struct{}
	// each holds a customer's own places, half of those they share, so one of
	// them cannot take them all.
	each sync.Map
}

// customers is the places of one tenant among the others.
func (runner *Runner) customers(tenant string) chan struct{} {
	places, _ := runner.each.LoadOrStore(tenant, make(chan struct{}, max(cap(runner.others)/2, 1)))
	return places.(chan struct{})
}

// New binds a runner to what the operator allows.
func New(options Options) *Runner {
	if options.Log == nil {
		options.Log = slog.Default()
	}
	places := max(options.MaxConcurrent, 1)
	return &Runner{options: options, own: make(chan struct{}, places), others: make(chan struct{}, places)}
}

// Command is one program to run: a line for the shell, or a program and its
// arguments, which no shell reads.
type Command struct {
	Tenant string
	Line   string

	Program   string
	Arguments []string

	// Variables are added to the command's environment.
	Variables []Variable
	Stdin     string
	// Timeout is less than the operator's, or zero.
	Timeout time.Duration
}

// Variable is one environment variable.
type Variable struct{ Name, Value string }

// Result is what a command that ran to its own end left.
type Result struct {
	ExitCode       int
	Stdout, Stderr string
	// StderrCut says the start of Stderr was left out.
	StderrCut bool
}

// Refusal says why no command runs on this server now, or nothing.
func (runner *Runner) Refusal(ctx context.Context) string {
	if runner == nil || runner.options.Off {
		return Off
	}
	if runner.options.Unowned == nil {
		return ""
	}
	reason, err := runner.options.Unowned(ctx)
	if err != nil {
		runner.options.Log.Error("no command runs: whether this server asks people to sign in could not be read", "error", err)
		return SignInUnknown
	}
	return reason
}

// Unavailable says why the node cannot be used in the server's own workspace,
// where the editor shows it, or nothing.
func (runner *Runner) Unavailable(ctx context.Context) string {
	if refusal := runner.Refusal(ctx); refusal != "" {
		return refusal
	}
	if !hasShell() {
		return NoShell
	}
	return ""
}

func hasShell() bool {
	info, err := os.Stat(shell)
	return err == nil && !info.IsDir()
}

var (
	tenantName   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)
	variableName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
)

// CheckVariableName says why a name cannot be an environment variable's, or nil.
func CheckVariableName(name string) error {
	if !variableName.MatchString(name) {
		return fmt.Errorf("%.80q cannot be a variable's name: use letters, digits and _, and start with a letter or _", name)
	}
	return nil
}

// Run runs a command to its end. An error is a command that did not start or was
// ended; one that ended by itself is a Result whatever its exit code is.
func (runner *Runner) Run(ctx context.Context, command Command) (Result, error) {
	if refusal := runner.Refusal(ctx); refusal != "" {
		return Result{}, errors.New(refusal)
	}
	home := command.Tenant != "" && command.Tenant == runner.options.Home
	folder, err := runner.folder(command.Tenant)
	if err != nil {
		return Result{}, err
	}
	program := codingagent.Program{
		Dir: folder, Stdin: command.Stdin,
		MaxOutput: runner.options.MaxOutput, MaxMemory: runner.options.MaxMemory, MaxProcesses: runner.options.MaxProcesses,
		Beside: runner.options.MaxConcurrent,
	}
	if home {
		program.Env = ownEnvironment(runner.options.Variables)
	} else {
		scratch, clean, err := runner.scratch()
		if err != nil {
			return Result{}, err
		}
		defer clean()
		program.Env = confinedEnvironment(scratch)
		program.Folders, program.ReadPaths = []string{folder, scratch}, confinedReadPaths
	}
	for _, variable := range command.Variables {
		if err := CheckVariableName(variable.Name); err != nil {
			return Result{}, err
		}
		program.Env = setVariable(program.Env, variable.Name, variable.Value)
	}
	if command.Program == "" {
		if !hasShell() {
			return Result{}, errors.New(NoShell)
		}
		// "--" ends the shell's own options, so a line that starts with a dash
		// is still a line.
		program.Path, program.Args = shell, []string{"-c", "--", command.Line}
	} else {
		if program.Path, err = find(command.Program, folder, program.Env); err != nil {
			return Result{}, err
		}
		program.Args = command.Arguments
	}

	places := []chan struct{}{runner.own}
	if !home {
		places = []chan struct{}{runner.customers(command.Tenant), runner.others}
	}
	for _, place := range places {
		select {
		case place <- struct{}{}:
			defer func() { <-place }()
		case <-ctx.Done():
			return Result{}, ctx.Err()
		}
	}
	limit := runner.options.Timeout
	if command.Timeout > 0 {
		limit = min(limit, command.Timeout)
	}
	timed, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	started := time.Now()
	ended, err := codingagent.RunProgram(timed, program)
	runner.options.Log.Info("a command ended", "tenant", command.Tenant, "confined", !home, "exit_code", ended.Code, "signal", ended.Signal,
		"limit", string(ended.Limit), "duration", time.Since(started).Round(time.Millisecond).String(), "failed", err != nil)
	switch {
	case ctx.Err() != nil:
		return Result{}, fmt.Errorf("the command was ended with its run, after %s: %w", time.Since(started).Round(time.Second), ctx.Err())
	case timed.Err() != nil:
		return Result{}, fmt.Errorf("the command was ended because it took longer than %s; %s", limit, withLast("it last printed", ended))
	case err != nil:
		return Result{}, err
	case ended.Limit == codingagent.LimitOutput:
		return Result{}, fmt.Errorf("the command was ended because it printed more than %d bytes; let it write to a file, or raise commands.max_output_bytes", runner.options.MaxOutput)
	case ended.Limit == codingagent.LimitMemory:
		return Result{}, fmt.Errorf("the command was ended because it used more than %d MB of memory (commands.max_memory_mb)", runner.options.MaxMemory>>20)
	case ended.Limit == codingagent.LimitThreads:
		return Result{}, errors.New("the command was ended because it had more threads than one command can have here; raise commands.max_processes, or the limit of the container or service KilasFlow runs in (pids_limit, TasksMax)")
	case ended.Limit == codingagent.LimitProcesses:
		return Result{}, fmt.Errorf("the command was ended because it had more than %d processes (commands.max_processes)", runner.options.MaxProcesses)
	case ended.Signal != "":
		return Result{}, fmt.Errorf("the command was ended by the system (%s); %s", ended.Signal, withLast("it last printed", ended))
	}
	return Result{ExitCode: ended.Code, Stdout: ended.Stdout, Stderr: ended.Stderr, StderrCut: ended.StderrCut}, nil
}

func withLast(label string, ended codingagent.ProgramEnd) string {
	if last := LastWords(ended.Stderr); last != "" {
		return label + ": " + last
	}
	return "it printed no error"
}

// LastWords is the end of what a program printed, where the reason for a failure
// is.
func LastWords(text string) string {
	text = strings.TrimSpace(strings.ToValidUTF8(text, "�"))
	const most = 1500
	if len(text) <= most {
		return text
	}
	return "…" + strings.ToValidUTF8(text[len(text)-most:], "")
}

// folder is the tenant's own, made when it is not there. The tenant's id is never
// more than one name in the path, and what stands under it must be a real
// directory: a link there would be another tenant's folder, or the server's data.
func (runner *Runner) folder(tenant string) (string, error) {
	if !tenantName.MatchString(tenant) {
		return "", errors.New("a command needs a workspace of its own to run in, and this run has none")
	}
	root := strings.TrimSpace(runner.options.FilesRoot)
	if root == "" {
		root = runner.options.Root
	}
	base, err := runner.base(root)
	if err != nil {
		return "", err
	}
	path := filepath.Join(base, tenant)
	if err := os.Mkdir(path, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
		runner.options.Log.Error("the folder commands start in could not be made", "path", path, "error", err)
		return "", errors.New("the workspace's folder could not be made; an operator can find why in the server log")
	}
	info, err := os.Lstat(path)
	if err != nil || !info.IsDir() {
		return "", errors.New("the workspace's folder is not a folder (it may be a link); an operator has to replace it with a real folder")
	}
	return path, nil
}

// base makes a configured folder and says where it really is.
func (runner *Runner) base(root string) (string, error) {
	absolute, err := filepath.Abs(root)
	if err == nil {
		if err = os.MkdirAll(absolute, 0o700); err == nil {
			absolute, err = filepath.EvalSymlinks(absolute)
		}
	}
	if err != nil {
		runner.options.Log.Error("the folder for commands could not be made", "path", root, "error", err)
		return "", errors.New("the server's folder for commands could not be made; an operator can find why in the server log")
	}
	return absolute, nil
}

// scratch is a temporary folder for one confined command, which may not see the
// machine's own: other tenants' files are there. No tenant's name starts with a
// dot, so none is ever given it as its own.
func (runner *Runner) scratch() (string, func(), error) {
	base, err := runner.base(filepath.Join(runner.options.Root, ".tmp"))
	if err != nil {
		return "", nil, err
	}
	path, err := os.MkdirTemp(base, "run-")
	if err != nil {
		runner.options.Log.Error("a command's temporary folder could not be made", "error", err)
		return "", nil, errors.New("the command's temporary folder could not be made; an operator can find why in the server log")
	}
	return path, func() {
		if err := codingagent.RemoveTree(path); err != nil {
			runner.options.Log.Warn("a command's temporary folder could not be removed", "path", path, "error", err)
		}
	}, nil
}

// confinedReadPaths are what programs that draw text look fonts up in, beyond what
// every confined program may read.
var confinedReadPaths = []string{"/etc/fonts", "/var/cache/fontconfig"}

const defaultPath = "/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"

// ownVariables are what a command of the server's own workspace gets of this
// process's environment: what a program expects to find, and nothing that is this
// server's.
var ownVariables = []string{"PATH", "HOME", "USER", "LOGNAME", "LANG", "LC_ALL", "TZ", "TMPDIR"}

func ownEnvironment(more []string) []string {
	var environment []string
	for _, name := range append(slices.Clone(ownVariables), more...) {
		if value, set := os.LookupEnv(name); set {
			environment = setVariable(environment, name, value)
		}
	}
	if !slices.ContainsFunc(environment, func(entry string) bool { return strings.HasPrefix(entry, "PATH=") }) {
		environment = append(environment, "PATH="+defaultPath)
	}
	return environment
}

func confinedEnvironment(scratch string) []string {
	return []string{"PATH=" + defaultPath, "HOME=" + scratch, "TMPDIR=" + scratch, "LANG=C.UTF-8"}
}

// setVariable leaves one entry for a name: which of two a program reads differs.
func setVariable(environment []string, name, value string) []string {
	environment = slices.DeleteFunc(environment, func(entry string) bool { return strings.HasPrefix(entry, name+"=") })
	return append(environment, name+"="+value)
}

// find is where a program is, as a shell would look for it: a name on PATH, or a
// path, relative to the folder.
func find(program, folder string, environment []string) (string, error) {
	missing := func(why string) error { return fmt.Errorf("the program %.200q %s", program, why) }
	if strings.ContainsRune(program, 0) {
		return "", missing("holds a NUL character")
	}
	runnable := func(path string) error {
		info, err := os.Stat(path)
		switch {
		case err != nil:
			return exec.ErrNotFound
		case info.IsDir() || info.Mode()&0o111 == 0:
			return fs.ErrPermission
		}
		return nil
	}
	if strings.ContainsRune(program, '/') {
		path := program
		if !filepath.IsAbs(path) {
			path = filepath.Join(folder, path)
		}
		switch err := runnable(path); {
		case errors.Is(err, fs.ErrPermission):
			return "", missing("is not a program")
		case err != nil:
			return "", missing("is not there")
		}
		return path, nil
	}
	for _, entry := range environment {
		value, isPath := strings.CutPrefix(entry, "PATH=")
		if !isPath {
			continue
		}
		for _, directory := range filepath.SplitList(value) {
			// A relative entry is a folder a workflow can write to.
			if filepath.IsAbs(directory) && runnable(filepath.Join(directory, program)) == nil {
				return filepath.Join(directory, program), nil
			}
		}
	}
	return "", missing("is not installed where KilasFlow runs; in a container, add it to the image")
}

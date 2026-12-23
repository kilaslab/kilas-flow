//go:build linux

package hostcommand_test

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/codingagent"
	"github.com/kilaslab/kilas-flow/internal/hostcommand"
)

const crashVariable = "HOSTCOMMAND_TEST_CRASH"

// owner is the workspace of the server itself.
const owner = "home"

// The test binary plays the supervisor and the launcher, as the server's does, and
// for one test a server that dies.
func TestMain(m *testing.M) {
	if code, handled := codingagent.ServeRole(); handled {
		os.Exit(code)
	}
	if target := os.Getenv(probeVariable); target != "" {
		probe(target)
		os.Exit(0)
	}
	if root := os.Getenv(crashVariable); root != "" {
		_, _ = hostcommand.New(options(root)).Run(context.Background(), hostcommand.Command{Tenant: "home", Line: `
			setsid sh -c 'echo $$ > detached; sleep 60' &
			echo $$ > own; sleep 60`})
		os.Exit(3)
	}
	// As the server does, so that a command cannot read this environment.
	codingagent.Undumpable()
	os.Exit(m.Run())
}

func options(root string) hostcommand.Options {
	return hostcommand.Options{
		Home: "home", FilesRoot: filepath.Join(root, "files"), Root: filepath.Join(root, "commands"),
		Timeout: 20 * time.Second, MaxOutput: 1 << 20, MaxMemory: 512 << 20, MaxProcesses: 64, MaxConcurrent: 4,
	}
}

type server struct {
	*hostcommand.Runner
	root string
}

func newServer(t *testing.T, change func(*hostcommand.Options)) server {
	t.Helper()
	root := t.TempDir()
	allowed := options(root)
	if change != nil {
		change(&allowed)
	}
	return server{hostcommand.New(allowed), root}
}

func (s server) line(t *testing.T, tenant, line string, variables ...hostcommand.Variable) (hostcommand.Result, error) {
	t.Helper()
	return s.Run(context.Background(), hostcommand.Command{Tenant: tenant, Line: line, Variables: variables})
}

func (s server) must(t *testing.T, tenant, line string, variables ...hostcommand.Variable) hostcommand.Result {
	t.Helper()
	result, err := s.line(t, tenant, line, variables...)
	if err != nil {
		t.Fatalf("%s: %v", line, err)
	}
	return result
}

func (s server) file(tenant, name string) string { return filepath.Join(s.root, "files", tenant, name) }

func confines(t *testing.T) {
	t.Helper()
	if err := codingagent.ProgramConfinement(); err != nil {
		if os.Getenv("CI") != "" && os.Getenv("KILASFLOW_TEST_NO_CONFINEMENT") == "" {
			t.Fatalf("this machine cannot confine a command, so the walls go untested: %v", err)
		}
		t.Skip(err)
	}
}

func TestACommandAnswersWhatItPrintedAndHowItEnded(t *testing.T) {
	s := newServer(t, nil)
	result := s.must(t, "home", `echo out; echo err >&2; exit 7`)
	if result.ExitCode != 7 || result.Stdout != "out\n" || result.Stderr != "err\n" || result.StderrCut {
		t.Errorf("result = %+v", result)
	}
	if result := s.must(t, "home", "-x; echo after"); result.Stdout != "after\n" {
		t.Errorf("a line that starts with a dash was read as the shell's option: %+v", result)
	}
	read, err := s.Run(context.Background(), hostcommand.Command{Tenant: "home", Line: "cat", Stdin: "kata\nmutiara"})
	if err != nil || read.Stdout != "kata\nmutiara" {
		t.Errorf("stdin came back as %+v, %v", read, err)
	}
}

func TestACommandStartsInTheFolderOfTheFilesNode(t *testing.T) {
	s := newServer(t, nil)
	if err := os.MkdirAll(filepath.Dir(s.file("home", "in.txt")), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(s.file("home", "in.txt"), []byte("from the files node"), 0o600); err != nil {
		t.Fatal(err)
	}
	s.must(t, "home", "cp in.txt out.txt")
	if got, err := os.ReadFile(s.file("home", "out.txt")); err != nil || string(got) != "from the files node" {
		t.Errorf("out.txt = %q, %v", got, err)
	}
	// Without files.root it is one below commands.root.
	bare := newServer(t, func(options *hostcommand.Options) { options.FilesRoot = "" })
	bare.must(t, "home", "touch here")
	if _, err := os.Stat(filepath.Join(bare.root, "commands", "home", "here")); err != nil {
		t.Error(err)
	}
}

// The text somebody else wrote is the usual way in: a quote closes the author's,
// and the rest is a command.
func TestTextInAVariableOrAnArgumentIsNeverRun(t *testing.T) {
	s := newServer(t, nil)
	for _, text := range []string{
		`"; touch pwned; echo "`, `'; touch pwned; '`, "$(touch pwned)", "`touch pwned`", "a && touch pwned", "x\ntouch pwned", `\"; touch pwned #`,
		"คำคม \"ไทย\" 'x'", "-n", "* ? [a]", "",
	} {
		shown := s.must(t, "home", `printf '%s' "$QUOTE"`, hostcommand.Variable{Name: "QUOTE", Value: text})
		if shown.Stdout != text {
			t.Errorf("a variable printed as %q, want %q", shown.Stdout, text)
		}
		direct, err := s.Run(context.Background(), hostcommand.Command{Tenant: "home", Program: "printf", Arguments: []string{"%s", text}})
		if err != nil || direct.Stdout != text {
			t.Errorf("an argument printed as %q, %v, want %q", direct.Stdout, err, text)
		}
	}
	if _, err := os.Stat(s.file("home", "pwned")); err == nil {
		t.Error("text from a variable or an argument was run")
	}
	for _, name := range []string{"", "A B", "1A", "A=B", "A;B"} {
		if _, err := s.line(t, "home", "true", hostcommand.Variable{Name: name}); err == nil {
			t.Errorf("a variable called %q was taken", name)
		}
	}
	if _, err := s.line(t, "home", "true", hostcommand.Variable{Name: "A", Value: "x\x00y"}); err == nil {
		t.Error("a NUL was taken")
	}
}

func TestACommandNeverSeesTheServersOwnEnvironment(t *testing.T) {
	t.Setenv("KILASFLOW_ENCRYPTION_KEY", "the-key-itself")
	t.Setenv("DATABASE_URL", "postgres://secret")
	t.Setenv("HTTPS_PROXY_FOR_TEST", "http://proxy")
	s := newServer(t, func(options *hostcommand.Options) { options.Variables = []string{"HTTPS_PROXY_FOR_TEST"} })
	shown := s.must(t, "home", `env; cat /proc/[0-9]*/environ 2>/dev/null | tr '\0' '\n'`).Stdout
	// The variables were set after this process started, so its parent's and its
	// own first environment are asked for too.
	own := s.must(t, "home", fmt.Sprintf(`cat /proc/%d/environ /proc/%d/mem 2>&1 >/dev/null; true`, os.Getpid(), os.Getpid())).Stdout
	for _, secret := range []string{"the-key-itself", "postgres://secret"} {
		if strings.Contains(shown, secret) {
			t.Errorf("a command saw %s", secret)
		}
	}
	if !strings.Contains(shown, "HTTPS_PROXY_FOR_TEST=http://proxy") || !strings.Contains(shown, "PATH=") {
		t.Errorf("a command got the environment %q", shown)
	}
	if os.Geteuid() != 0 && strings.Count(own, "Permission denied") != 2 {
		t.Errorf("this process's environment and memory were open to a command: %q", own)
	}
}

func alive(t *testing.T, path string) bool {
	t.Helper()
	text, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(text)))
	if err != nil {
		t.Fatal(err)
	}
	return syscall.Kill(pid, 0) == nil
}

func awaitFiles(t *testing.T, paths ...string) {
	t.Helper()
	for _, path := range paths {
		for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
			if text, err := os.ReadFile(path); err == nil && len(text) > 0 {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("%s was never written", path)
			}
		}
	}
}

// Every way a command can end takes everything it started with it, a process that
// detached itself included.
const leavesChildren = `
	setsid sh -c 'echo $$ > detached; trap "" TERM; sleep 60' &
	(sh -c 'echo $$ > child; sleep 60' &) ; while [ ! -s detached ] || [ ! -s child ]; do sleep 0.01; done; `

func TestNothingOutlivesItsCommand(t *testing.T) {
	for name, test := range map[string]struct {
		line string
		end  func(context.CancelFunc)
		want string
	}{
		"its own end":  {line: leavesChildren + "echo done"},
		"a time limit": {line: leavesChildren + "sleep 60", want: "longer than 1s"},
		"a cancel":     {line: leavesChildren + "echo ready > ready; sleep 60", end: func(cancel context.CancelFunc) { cancel() }, want: "ended with its run"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := newServer(t, nil)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			command := hostcommand.Command{Tenant: "home", Line: test.line}
			if test.end != nil {
				go func() {
					awaitFiles(t, s.file("home", "ready"))
					test.end(cancel)
				}()
			} else if test.want != "" {
				command.Timeout = time.Second
			}
			started := time.Now()
			_, err := s.Run(ctx, command)
			if (test.want == "") != (err == nil) || (err != nil && !strings.Contains(err.Error(), test.want)) {
				t.Errorf("error = %v, want %q", err, test.want)
			}
			if test.end != nil && !errors.Is(err, context.Canceled) {
				t.Errorf("a cancelled run's error is not one: %v", err)
			}
			for _, left := range []string{"detached", "child"} {
				if alive(t, s.file("home", left)) {
					t.Errorf("the %s process outlived its command", left)
				}
			}
			if time.Since(started) > 15*time.Second {
				t.Errorf("it took %s", time.Since(started))
			}
		})
	}
}

func TestACommandEndsWithTheServerThatStartedIt(t *testing.T) {
	root := t.TempDir()
	crashing := exec.Command(os.Args[0])
	crashing.Env = append(os.Environ(), crashVariable+"="+root)
	if err := crashing.Start(); err != nil {
		t.Fatal(err)
	}
	own, detached := filepath.Join(root, "files", "home", "own"), filepath.Join(root, "files", "home", "detached")
	awaitFiles(t, own, detached)
	if !alive(t, own) || !alive(t, detached) {
		t.Fatal("the command was not running")
	}
	if err := crashing.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = crashing.Wait()
	for deadline := time.Now().Add(10 * time.Second); alive(t, own) || alive(t, detached); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the command outlived a server that was killed")
		}
	}
}

func TestLimitsEndACommandAndSaySo(t *testing.T) {
	small := func(options *hostcommand.Options) {
		options.MaxOutput, options.MaxMemory, options.MaxProcesses = 1000, 64<<20, 20
	}
	for name, test := range map[string]struct{ line, want string }{
		"output":    {"yes", "more than 1000 bytes"},
		"memory":    {`x=$(head -c 200000000 /dev/zero | tr "\0" a); sleep 20`, "more than 64 MB of memory"},
		"together":  {`for i in 1 2 3 4; do sh -c 'x=$(head -c 25000000 /dev/zero | tr "\0" a); sleep 20' & done; wait`, "more than 64 MB of memory"},
		"processes": {`i=0; while [ $i -lt 60 ]; do sleep 20 & i=$((i+1)); done; wait`, "more than 20 processes"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := newServer(t, func(options *hostcommand.Options) {
				small(options)
				if name == "processes" {
					options.MaxMemory = 1 << 30
				}
			})
			if _, err := s.line(t, "home", test.line); err == nil || !strings.Contains(err.Error(), test.want) {
				t.Errorf("error = %v, want %q", err, test.want)
			}
		})
	}
	s := newServer(t, small)
	result := s.must(t, "home", `i=0; while [ $i -lt 1000 ]; do echo "line $i" >&2; i=$((i+1)); done`)
	if !result.StderrCut || len(result.Stderr) > 1000 || !strings.HasSuffix(result.Stderr, "line 999\n") {
		t.Errorf("a long standard error came back as %d bytes, cut %v, ending %q", len(result.Stderr), result.StderrCut, hostcommand.LastWords(result.Stderr))
	}
}

func TestACustomersCommandsNeverHoldUpTheOwners(t *testing.T) {
	confines(t)
	s := newServer(t, func(options *hostcommand.Options) { options.MaxConcurrent = 1 })
	ctx, cancel := context.WithCancel(context.Background())
	var customers sync.WaitGroup
	for range 3 {
		customers.Add(1)
		go func() {
			defer customers.Done()
			_, _ = s.Run(ctx, hostcommand.Command{Tenant: "acme", Line: "echo x > started; sleep 30"})
		}()
	}
	awaitFiles(t, s.file("acme", "started"))
	started := time.Now()
	s.must(t, "home", "true")
	if time.Since(started) > 5*time.Second {
		t.Error("the owner's command waited for a customer's")
	}
	cancel()
	customers.Wait()
}

// What a customer's command must not reach, tried as its author would.
func TestACustomersCommandReachesItsOwnFolderAndNothingElse(t *testing.T) {
	confines(t)
	t.Setenv("KILASFLOW_ENCRYPTION_KEY", "the-key-itself")
	s := newServer(t, nil)
	s.must(t, "home", "echo words-of-the-owner > secret.txt")
	s.must(t, "globex", "echo words-of-a-customer > secret.txt")
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	reached := make(chan struct{}, 100)
	go func() {
		for {
			connection, err := listener.Accept()
			if err != nil {
				return
			}
			reached <- struct{}{}
			connection.Close()
		}
	}()
	port := listener.Addr().(*net.TCPAddr).Port
	outside := filepath.Join(s.root, "commands", "database.db")
	if err := os.WriteFile(outside, []byte("the database"), 0o644); err != nil {
		t.Fatal(err)
	}

	works := s.must(t, "acme", `echo mine > own.txt && cat own.txt && echo x > "$TMPDIR/scratch" && ls /usr/bin >/dev/null && pwd`)
	if works.ExitCode != 0 || !strings.HasPrefix(works.Stdout, "mine\n") {
		t.Fatalf("a confined command cannot do its work: %+v", works)
	}
	secrets := []string{"words-of", "the database", "the-key-itself", "root:"}
	for name, line := range map[string]string{
		"the owner's files":      "cat ../" + owner + "/secret.txt",
		"another customer's":     "cat " + s.file("globex", "secret.txt"),
		"a link to them":         "ln -s ../globex link; cat link/secret.txt",
		"the list of customers":  "ls ..",
		"the server's data":      "cat " + outside,
		"writing it":             "echo x > " + outside,
		"emptying it":            "truncate -s 0 " + outside,
		"removing it":            "rm -f " + outside,
		"the shared /tmp":        "echo x > /tmp/kf-escape-test",
		"the password hashes":    "cat /etc/shadow",
		"the server's variables": fmt.Sprintf("cat /proc/%d/environ", os.Getpid()),
		"its parent's variables": "cat /proc/$PPID/environ",
		"the server itself":      fmt.Sprintf("kill -0 %d", os.Getpid()),
		"a port of the server's": fmt.Sprintf("bash -c 'exec 3<>/dev/tcp/127.0.0.1/%d'", port),
		"a raw device":           "head -c1 /dev/vda /dev/sda /dev/mem",
	} {
		result, err := s.line(t, "acme", line)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if result.ExitCode == 0 {
			t.Errorf("%s: %q worked: %+v", name, line, result)
		}
		for _, secret := range secrets {
			if strings.Contains(result.Stdout+result.Stderr, secret) {
				t.Errorf("%s: %q showed %q", name, line, secret)
			}
		}
	}
	if text, err := os.ReadFile(outside); err != nil || string(text) != "the database" {
		t.Errorf("the server's file is now %q, %v", text, err)
	}
	if _, err := os.Stat("/tmp/kf-escape-test"); err == nil {
		t.Error("a confined command wrote to the machine's /tmp")
	}
	select {
	case <-reached:
		t.Error("a confined command connected to a port of the server's")
	default:
	}
	// Its variables cannot undo the walls: they are up before the program is.
	result := s.must(t, "acme", "cat ../"+owner+"/secret.txt", hostcommand.Variable{Name: "KILASFLOW_CODING_AGENT_ROLE", Value: "supervisor"})
	if result.ExitCode == 0 {
		t.Error("a variable took the walls down")
	}
	// Nothing of a run is left where the next one's is made.
	left, _ := os.ReadDir(filepath.Join(s.root, "commands", ".tmp"))
	if len(left) != 0 {
		t.Errorf("%d temporary folders were left", len(left))
	}
}

// One customer cannot take every place the customers share.
func TestOneCustomerLeavesPlacesForAnother(t *testing.T) {
	confines(t)
	s := newServer(t, func(options *hostcommand.Options) { options.MaxConcurrent = 2 })
	ctx, cancel := context.WithCancel(context.Background())
	var customers sync.WaitGroup
	for range 4 {
		customers.Add(1)
		go func() {
			defer customers.Done()
			_, _ = s.Run(ctx, hostcommand.Command{Tenant: "acme", Line: "echo x > started; sleep 30"})
		}()
	}
	awaitFiles(t, s.file("acme", "started"))
	started := time.Now()
	s.must(t, "globex", "true")
	if time.Since(started) > 5*time.Second {
		t.Error("a customer's command waited for another customer's")
	}
	cancel()
	customers.Wait()
}

func TestAFolderThatIsALinkIsNoFolder(t *testing.T) {
	s := newServer(t, nil)
	if err := os.MkdirAll(s.file("globex", ""), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(s.file("globex", ""), strings.TrimSuffix(s.file("home", ""), "/")); err != nil {
		t.Fatal(err)
	}
	if _, err := s.line(t, "home", "true"); err == nil || !strings.Contains(err.Error(), "may be a link") {
		t.Errorf("error = %v, want the link refused", err)
	}
	for _, tenant := range []string{"", "..", ".tmp", "a/b", "../home"} {
		if _, err := s.line(t, tenant, "true"); err == nil {
			t.Errorf("tenant %q was given a folder", tenant)
		}
	}
}

func TestCommandsRunOnlyWhereTheOperatorAndSignInAllow(t *testing.T) {
	on, failing := false, false
	unowned := func(context.Context) (string, error) {
		if failing {
			return "", errors.New("no database")
		}
		if !on {
			return hostcommand.NoSignIn, nil
		}
		return "", nil
	}
	s := newServer(t, func(options *hostcommand.Options) { options.Unowned = unowned })
	refused := func(want string) {
		t.Helper()
		if _, err := s.line(t, "home", "touch ran"); err == nil || err.Error() != want {
			t.Errorf("error = %v, want %q", err, want)
		}
		if s.Unavailable(context.Background()) != want {
			t.Errorf("the editor would show %q, want %q", s.Unavailable(context.Background()), want)
		}
	}
	refused(hostcommand.NoSignIn)
	on, failing = true, true
	refused(hostcommand.SignInUnknown)
	if _, err := os.Stat(s.file("home", "ran")); err == nil {
		t.Error("a refused command ran")
	}
	failing = false
	s.must(t, "home", "true")
	if s.Unavailable(context.Background()) != "" {
		t.Error("the node is said not to be available")
	}
	for _, off := range []*hostcommand.Runner{nil, hostcommand.New(hostcommand.Options{Off: true})} {
		if _, err := off.Run(context.Background(), hostcommand.Command{Tenant: "home", Line: "true"}); err == nil || err.Error() != hostcommand.Off {
			t.Errorf("error = %v, want %q", err, hostcommand.Off)
		}
	}
}

func TestAProgramThatIsNotThereIsNamed(t *testing.T) {
	s := newServer(t, nil)
	s.must(t, "home", "echo text > notes.txt; printf '#!/bin/sh\necho own' > own.sh; chmod +x own.sh")
	for program, want := range map[string]string{
		"ffmpeg-nope": "is not installed where KilasFlow runs", "./notes.txt": "is not a program", "/nope/x": "is not there", "notes.txt": "is not installed",
	} {
		_, err := s.Run(context.Background(), hostcommand.Command{Tenant: "home", Program: program})
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: error = %v, want %q", program, err, want)
		}
	}
	if result, err := s.Run(context.Background(), hostcommand.Command{Tenant: "home", Program: "./own.sh"}); err != nil || result.Stdout != "own\n" {
		t.Errorf("a script of the folder's: %+v, %v", result, err)
	}
	if _, err := s.Run(context.Background(), hostcommand.Command{Tenant: "home", Program: "echo", Arguments: []string{strings.Repeat("x", 3<<20)}}); err == nil || !strings.Contains(err.Error(), "larger than 2 MiB") {
		t.Errorf("error = %v, want the size named", err)
	}
}

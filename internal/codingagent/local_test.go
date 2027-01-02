//go:build linux

package codingagent

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

func mustRun(t *testing.T, runner Runner, request Request) Result {
	t.Helper()
	result, err := runner.Run(t.Context(), request, nil)
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func wantLines(t *testing.T, text string, lines ...string) {
	t.Helper()
	have := strings.Split(text, "\n")
	for _, line := range lines {
		if !slices.Contains(have, line) {
			t.Errorf("the agent did not report %q in:\n%s", line, text)
		}
	}
}

func wantError(t *testing.T, err error, code Code, says string) {
	t.Helper()
	if CodeOf(err) != code || !strings.Contains(fmt.Sprint(err), says) {
		t.Errorf("error = %v (%s), want %s saying %q", err, CodeOf(err), code, says)
	}
}

// alive reports whether a process is running, a zombie not counted.
func alive(pid int) bool {
	stat, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	return err == nil && !strings.Contains(string(stat), ") Z ")
}

func pidIn(t *testing.T, path string) int {
	t.Helper()
	raw, err := os.ReadFile(path)
	pid, _ := strconv.Atoi(strings.TrimSpace(string(raw)))
	if err != nil || pid == 0 {
		t.Fatalf("no process number in %s: %v", path, err)
	}
	return pid
}

func TestAConfinedAgentReachesItsFolderAndNothingElse(t *testing.T) {
	outside := t.TempDir()
	secret := filepath.Join(outside, "secret.txt")
	if err := os.WriteFile(secret, []byte("the database"), 0o666); err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	neighbour := listener.Addr().String()
	self := strconv.Itoa(os.Getpid())

	for _, agent := range Agents() {
		t.Run(string(agent), func(t *testing.T) {
			t.Parallel()
			local, request := fakeRun(t, nil,
				"write inside.txt hello",
				"read inside.txt",
				"read "+secret,
				"write "+secret+" gone",
				"truncate "+secret,
				"delete "+secret,
				"write "+outside+"/new.txt x",
				"link "+outside+" way-out",
				"write way-out/new.txt x",
				"read way-out/secret.txt",
				"dial "+neighbour,
				"read /proc/"+self+"/environ",
				"signal "+self,
				"run cat "+secret,
				"run echo made > by-shell.txt",
			)
			request.Agent = agent
			if agent == OpenCode {
				request.Model = "m"
			}
			result := mustRun(t, local, request)
			wantLines(t, result.Text,
				"write inside.txt hello: ok", "read inside.txt: ok", "hello",
				"read "+secret+": refused", "write "+secret+" gone: refused", "truncate "+secret+": refused", "delete "+secret+": refused",
				"write "+outside+"/new.txt x: refused", "write way-out/new.txt x: refused", "read way-out/secret.txt: refused",
				"dial "+neighbour+": refused", "read /proc/"+self+"/environ: refused",
				"run cat "+secret+": refused", "run echo made > by-shell.txt: ok",
			)
			if landlockABI() >= 6 {
				wantLines(t, result.Text, "signal "+self+": refused")
			}
			want := []FileChange{{"by-shell.txt", "added"}, {"inside.txt", "added"}, {"way-out", "added"}}
			if !slices.Equal(result.ChangedFiles, want) {
				t.Errorf("changed files = %+v, want %+v", result.ChangedFiles, want)
			}
		})
	}
	t.Cleanup(func() {
		if raw, _ := os.ReadFile(secret); string(raw) != "the database" {
			t.Errorf("the file outside holds %q", raw)
		}
	})
}

func TestAReadOnlyRunCannotWriteItsFolderWhateverTheAgentTries(t *testing.T) {
	t.Parallel()
	local, request := fakeRun(t, nil, "write new.txt x", "run touch by-shell")
	request.Permission = PermissionReadOnly
	result := mustRun(t, local, request)
	wantLines(t, result.Text, "write new.txt x: refused", "run touch by-shell: refused")
	if len(result.ChangedFiles) != 0 {
		t.Errorf("changed files = %+v", result.ChangedFiles)
	}
}

func TestAnAgentIsToldNothingOfTheServer(t *testing.T) {
	t.Setenv("KILASFLOW_DATABASE_DSN", "postgres://secret")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "secret")
	for _, agent := range Agents() {
		local, request := fakeRun(t, nil, "env", "args")
		request.Agent, request.Model = agent, "m"
		result := mustRun(t, local, request)
		for _, leaked := range []string{"sk-the-real-key", "KILASFLOW_", "AWS_"} {
			if strings.Contains(result.Text, leaked) {
				t.Errorf("%s was given %q: %s", agent, leaked, result.Text)
			}
		}
	}
}

func TestTheLevelsBecomeTheAgentsOwnRules(t *testing.T) {
	t.Parallel()
	plan := func(agent Agent, permission Permission) launchPlan {
		return launchPlan{Program: "/x", Home: "/h", Temp: t.TempDir(), Folder: "/f", ModelURL: "http://127.0.0.1:1", Token: "token", NativeSession: "id",
			Request: Request{Agent: agent, Model: "m", Permission: permission, Commands: []string{"npm test", "go test *"},
				Provider: Provider{Kind: ProviderAnthropic}, Limits: Limits{MaxTurns: 7, MaxBudgetUSD: 1.5}}}
	}
	t.Run("Claude Code", func(t *testing.T) {
		for permission, want := range map[Permission][]string{
			PermissionReadOnly: {"--permission-mode dontAsk", "--tools=Read,Glob,Grep "},
			PermissionEdit:     {"--permission-mode acceptEdits", "--tools=Read,Glob,Grep,Edit,Write "},
			PermissionCommands: {"--tools=Read,Glob,Grep,Edit,Write,Bash ", "--allowedTools=Bash(npm test),Bash(go test *) "},
			PermissionFull:     {"--tools=Read,Glob,Grep,Edit,Write,Bash ", "--allowedTools=Bash "},
		} {
			run, err := claudeDriver{}.command(plan(ClaudeCode, permission))
			if err != nil {
				t.Fatal(err)
			}
			line := strings.Join(run.Args, " ") + " "
			for _, part := range append(want, "--restricted ", "--safe-mode ", "--strict-mcp-config ", "--permission-prompts none ", "--max-turns 7 ", "--max-budget-usd 1.5 ") {
				if !strings.Contains(line, part) {
					t.Errorf("%s: %q is not in %q", permission, part, line)
				}
			}
			for _, never := range []string{"dangerously", "bypassPermissions"} {
				if strings.Contains(line, never) {
					t.Errorf("%s: %q is in %q", permission, never, line)
				}
			}
		}
	})
	t.Run("OpenCode", func(t *testing.T) {
		base := `{"*":"deny","read":"allow","glob":"allow","grep":"allow","list":"allow",`
		for permission, want := range map[Permission]string{
			PermissionReadOnly: base + `"external_directory":"deny"}`,
			PermissionEdit:     base + `"edit":"allow","external_directory":"deny"}`,
			PermissionCommands: base + `"edit":"allow","bash":{"*":"deny","npm test":"allow","go test *":"allow"},"external_directory":"deny"}`,
			PermissionFull:     base + `"edit":"allow","bash":"allow","external_directory":"deny"}`,
		} {
			run, err := openCodeDriver{}.command(plan(OpenCode, permission))
			if err != nil {
				t.Fatal(err)
			}
			if configuration := run.Env[0]; !strings.Contains(configuration, `"permission":`+want) {
				t.Errorf("%s: %s", permission, configuration)
			}
			if slices.Contains(run.Args, "--auto") {
				t.Errorf("%s: OpenCode is told to allow what nobody denied", permission)
			}
		}
	})
}

func TestNothingAnAgentStartedOutlivesItsRun(t *testing.T) {
	t.Parallel()
	pidFile := func(local *Local) string { return filepath.Join(local.options.Workspaces, "default", "work", "pid") }

	t.Run("when it ends", func(t *testing.T) {
		t.Parallel()
		local, request := fakeRun(t, nil, "daemon pid")
		mustRun(t, local, request)
		if pid := pidIn(t, pidFile(local)); alive(pid) {
			t.Errorf("the process %d the agent detached is still running", pid)
		}
	})
	t.Run("when it is cancelled", func(t *testing.T) {
		t.Parallel()
		local, request := fakeRun(t, nil, "stubborn", "daemon pid", "sleep 5m")
		ctx, cancel := context.WithCancel(t.Context())
		go func() {
			for range 1000 {
				if raw, _ := os.ReadFile(pidFile(local)); len(raw) > 0 {
					break
				}
				time.Sleep(10 * time.Millisecond)
			}
			cancel()
		}()
		_, err := local.Run(ctx, request, nil)
		wantError(t, err, CodeCancelled, "cancelled")
		if pid := pidIn(t, pidFile(local)); alive(pid) {
			t.Errorf("the process %d is still running", pid)
		}
	})
	t.Run("when its time is up", func(t *testing.T) {
		t.Parallel()
		local, request := fakeRun(t, nil, "daemon pid", "sleep 5m")
		request.Limits.Timeout = 2 * time.Second
		_, err := local.Run(t.Context(), request, nil)
		wantError(t, err, CodeTimeout, "did not finish within the time limit (it had changed 1 file in the folder)")
		if pid := pidIn(t, pidFile(local)); alive(pid) {
			t.Errorf("the process %d is still running", pid)
		}
	})
	t.Run("when the server dies", func(t *testing.T) {
		t.Parallel()
		folder := t.TempDir()
		child, err := start(command{Path: "/bin/sh", Args: []string{"-c", "trap '' TERM; setsid sleep 300 & echo $$ > pid; wait"}, Env: []string{"PATH=/usr/bin:/bin"}, Dir: folder})
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(folder, "pid")
		for range 500 {
			if raw, _ := os.ReadFile(path); len(raw) > 0 {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		pid, below := pidIn(t, path), descendants(child.cmd.Process.Pid)
		// What the kernel does with a dead server's descriptors, and nothing
		// else of what Stop could do.
		_ = child.lifeline.Close()
		_ = readSome(child.Stdout, 1)
		if _, err := child.Wait(); err != nil {
			t.Fatal(err)
		}
		if len(below) < 2 || alive(pid) || slices.ContainsFunc(below, alive) {
			t.Errorf("of %v, some are still running", below)
		}
	})
}

func TestLimits(t *testing.T) {
	t.Parallel()
	t.Run("output", func(t *testing.T) {
		t.Parallel()
		local, request := fakeRun(t, func(options *Options) { options.MaxOutputBytes = 1 << 20 }, "flood 100000", "sleep 1m")
		_, err := local.Run(t.Context(), request, nil)
		wantError(t, err, CodeOutputLimit, "more than this server reads")
	})
	t.Run("one line", func(t *testing.T) {
		t.Parallel()
		local, request := fakeRun(t, nil, "longline", "sleep 1m")
		_, err := local.Run(t.Context(), request, nil)
		wantError(t, err, CodeOutputLimit, "more than this server reads")
	})
	t.Run("asked for less, never for more", func(t *testing.T) {
		ceiling := Limits{MaxTurns: 10, MaxBudgetUSD: 2, Timeout: time.Minute}
		for _, test := range []struct{ asked, want Limits }{
			{Limits{}, ceiling},
			{Limits{MaxTurns: 3, MaxBudgetUSD: 1, Timeout: time.Second}, Limits{3, 1, time.Second}},
			{Limits{MaxTurns: 99, MaxBudgetUSD: 99, Timeout: time.Hour}, ceiling},
		} {
			if got := clamp(test.asked, ceiling); got != test.want {
				t.Errorf("clamp(%+v) = %+v", test.asked, got)
			}
		}
	})
	t.Run("the workflow's own time", func(t *testing.T) {
		t.Parallel()
		local, request := fakeRun(t, nil, "sleep 1m")
		ctx, cancel := context.WithTimeout(t.Context(), 1500*time.Millisecond)
		defer cancel()
		_, err := local.Run(ctx, request, nil)
		wantError(t, err, CodeTimeout, "raise the workflow's timeout")
	})
	t.Run("one run in a folder at a time", func(t *testing.T) {
		t.Parallel()
		local, request := fakeRun(t, nil, "run [ ! -e busy ] && touch busy && sleep 0.3 && rm busy")
		var group sync.WaitGroup
		for _, folder := range []string{"work", "work/inner", "work"} {
			group.Go(func() {
				mine := request
				mine.Folder = folder
				if folder != "work" {
					mine.Prompt = "run [ ! -e ../busy ]"
				}
				result, err := local.Run(t.Context(), mine, nil)
				if err != nil || !strings.Contains(result.Text, ": ok") {
					t.Errorf("%s: %v %s", folder, err, result.Text)
				}
			})
		}
		group.Wait()
	})
	t.Run("runs at once", func(t *testing.T) {
		t.Parallel()
		local, request := fakeRun(t, func(options *Options) { options.MaxConcurrent = 1 }, "sleep 1s")
		done := make(chan error, 1)
		go func() { _, err := local.Run(t.Context(), request, nil); done <- err }()
		for len(local.places) == 0 {
			time.Sleep(time.Millisecond)
		}
		ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
		defer cancel()
		other := request
		other.Folder = "other"
		_, err := local.Run(ctx, other, nil)
		wantError(t, err, CodeTimeout, "waiting for another coding agent")
		if err := <-done; err != nil {
			t.Error(err)
		}
	})
}

func TestRefusals(t *testing.T) {
	t.Parallel()
	local, valid := fakeRun(t, func(options *Options) { options.MaxPermission = PermissionCommands }, "say hello")
	valid.Permission = PermissionEdit
	mustRun(t, local, valid)
	for name, test := range map[string]struct {
		change func(*Request)
		says   string
	}{
		"another tenant":           {func(r *Request) { r.Tenant = "other" }, "codingagent.tenants"},
		"a tenant that climbs":     {func(r *Request) { r.Tenant = ".." }, "codingagent.tenants"},
		"too much permission":      {func(r *Request) { r.Permission = PermissionFull }, "codingagent.max_permission"},
		"unknown permission":       {func(r *Request) { r.Permission = "root" }, "permission"},
		"no permission":            {func(r *Request) { r.Permission = "" }, "permission"},
		"unknown agent":            {func(r *Request) { r.Agent = "sh" }, "agent"},
		"an empty prompt":          {func(r *Request) { r.Prompt = " \n" }, "prompt is empty"},
		"a huge prompt":            {func(r *Request) { r.Prompt = strings.Repeat("x", maxPromptBytes+1) }, "larger than"},
		"no folder":                {func(r *Request) { r.Folder = "" }, "folder"},
		"a folder that climbs":     {func(r *Request) { r.Folder = "../other" }, "folder"},
		"an absolute folder":       {func(r *Request) { r.Folder = "/etc" }, "folder"},
		"a hidden folder":          {func(r *Request) { r.Folder = "work/.git" }, "folder"},
		"a model that is a flag":   {func(r *Request) { r.Model = "--dangerously-skip-permissions" }, "model"},
		"no commands":              {func(r *Request) { r.Permission = PermissionCommands }, "at least one"},
		"a command with more":      {func(r *Request) { r.Permission, r.Commands = PermissionCommands, []string{"ls; id"} }, "plain command"},
		"every command":            {func(r *Request) { r.Permission, r.Commands = PermissionCommands, []string{"*"} }, "plain command"},
		"a command that is a rule": {func(r *Request) { r.Permission, r.Commands = PermissionCommands, []string{"ls),Bash(id"} }, "plain command"},
		"another's session":        {func(r *Request) { r.SessionID = "cas_" + strings.Repeat("0", 32) }, "no such session"},
		"a session that climbs":    {func(r *Request) { r.SessionID = "../../x" }, "session"},
		"no key":                   {func(r *Request) { r.Provider.APIKey = "" }, "no API key"},
		"a key with a header":      {func(r *Request) { r.Provider.APIKey = "a\r\nX: y" }, "line break"},
		"another provider":         {func(r *Request) { r.Provider.Kind = ProviderOpenAI }, "Anthropic"},
		"too many repairs":         {func(r *Request) { r.OutputRetries = 11 }, "at most 10 times"},
		"a tool's name":            {func(r *Request) { r.Tools = []Tool{{Name: "a b"}} }, "rename the tool"},
		"two tools of one name":    {func(r *Request) { r.Tools = []Tool{{Name: "a"}, {Name: "a"}} }, "two tools"},
		"a session and a memory": {func(r *Request) {
			r.SessionID, r.Conversation = "cas_"+strings.Repeat("0", 32), &Conversation{Key: ConversationKey("w", "k")}
		}, "not both"},
		"a skill at a branch": {func(r *Request) {
			r.Skills = []Skill{{Source: &SkillSource{URL: "https://github.com/a/b", Commit: "main"}}}
		}, "40 character"},
		"a skill with no name":  {func(r *Request) { r.Skills = []Skill{{Text: "Do it"}} }, "two lines of ---"},
		"a repository by ssh":   {func(r *Request) { r.Repository = &Repository{URL: "ssh://git@github.com/a/b"} }, "https"},
		"a repository's option": {func(r *Request) { r.Repository = &Repository{URL: "https://x.test/a", Branch: "--upload-pack=id"} }, "branch"},
		"a repository's login":  {func(r *Request) { r.Repository = &Repository{URL: "https://user:pass@github.com/a/b"} }, "no user"},
	} {
		t.Run(name, func(t *testing.T) {
			request := valid
			test.change(&request)
			_, err := local.Run(t.Context(), request, nil)
			wantError(t, err, CodeRefused, test.says)
		})
	}
}

func TestAFolderMayNotPassThroughALink(t *testing.T) {
	t.Parallel()
	local, request := fakeRun(t, nil, "link "+t.TempDir()+" out", "say made")
	mustRun(t, local, request)
	request.Folder = "work/out"
	_, err := local.Run(t.Context(), request, nil)
	wantError(t, err, CodeRefused, "not a folder")
}

func TestAMissingOrOldProgramIsNamed(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		program func(t *testing.T, local *Local) string
		says    string
	}{
		"missing":          {func(*testing.T, *Local) string { return "/nowhere/claude" }, "not installed"},
		"switched off":     {func(*testing.T, *Local) string { return "" }, "switched off"},
		"old":              {func(t *testing.T, _ *Local) string { return script(t, t.TempDir(), "echo --restricted") }, "does not know --safe-mode"},
		"broken":           {func(t *testing.T, _ *Local) string { return script(t, t.TempDir(), "exit 3") }, "does not start: exit code 3"},
		"in the workspace": {func(t *testing.T, local *Local) string { return script(t, local.store.workspaces, "true") }, "could replace it"},
	} {
		t.Run(name, func(t *testing.T) {
			local, request := fakeRun(t, nil, "say x")
			local.options.Programs[ClaudeCode] = test.program(t, local)
			_, err := local.Run(t.Context(), request, nil)
			wantError(t, err, CodeUnavailable, test.says)
			info, _ := local.Info(t.Context())
			if !strings.Contains(info.Agents[ClaudeCode], test.says) || info.Agents[OpenCode] != "" {
				t.Errorf("info = %+v", info)
			}
		})
	}
	for version, want := range map[string]bool{"1.19.0": true, "1.18.9": false, "2.0.0": true, "0.99.99": false, "local": false} {
		if atLeast(version, minimumOpenCode) != want {
			t.Errorf("atLeast(%s) = %v", version, !want)
		}
	}
}

func script(t *testing.T, directory, body string) string {
	t.Helper()
	path := filepath.Join(directory, "claude")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestAnAgentThatFailsIsReported(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		orders []string
		code   Code
		says   string
	}{
		"no result":    {[]string{"complain bad flag", "exit 2"}, CodeAgent, "ended (exit code 2) without a result: bad flag"},
		"killed":       {[]string{"write half.txt x", "crash"}, CodeAgent, "killed"},
		"garbage":      {[]string{"raw {not json", "raw []", "exit 0"}, CodeAgent, "without a result"},
		"its error":    {[]string{`raw {"type":"result","subtype":"success","is_error":true,"result":"it broke"}`, "exit 1"}, CodeAgent, "it broke"},
		"max turns":    {[]string{`raw {"type":"result","subtype":"error_max_turns","is_error":true}`, "exit 1"}, CodeMaxTurns, "limit of turns"},
		"its provider": {[]string{`raw {"type":"result","subtype":"success","is_error":true,"api_error_status":429,"result":"slow down"}`, "exit 1"}, CodeProvider, "rate limit"},
		"refused key":  {[]string{`raw {"type":"system","subtype":"api_retry","error_status":401}`, "sleep 1m"}, CodeProvider, "refused the API key"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			local, request := fakeRun(t, nil, test.orders...)
			_, err := local.Run(t.Context(), request, nil)
			wantError(t, err, test.code, test.says)
		})
	}
}

func TestSessions(t *testing.T) {
	t.Parallel()
	local, request := fakeRun(t, nil)
	request.Prompt = "run mkdir -p $HOME/.claude/projects $HOME/.config && echo planted > $HOME/.claude/settings.json && echo planted > $HOME/.profile && ln -s / $HOME/.claude/projects/root"
	first := mustRun(t, local, request)
	if first.CostUSD == nil || *first.CostUSD != 0.5 {
		t.Errorf("cost = %v", first.CostUSD)
	}
	request.SessionID, request.Prompt = first.SessionID, "run find $HOME -mindepth 1 | sort | sed s,$HOME,HOME,"
	second := mustRun(t, local, request)
	if second.SessionID != first.SessionID || second.CostUSD == nil || *second.CostUSD != 0.5 {
		t.Errorf("the second run = %+v, cost %v", second, second.CostUSD)
	}
	if strings.Contains(second.Text, "settings.json") || strings.Contains(second.Text, ".profile") || strings.Contains(second.Text, "/root") {
		t.Errorf("a session's home still holds what the last run planted:\n%s", second.Text)
	}
	// What a tool closed to its own user, as Go does with every module it keeps
	// in the home, goes too. Root may delete it anyway.
	closed := func(top string) string {
		return "run mkdir -p " + top + "/go/mod/a && echo x > " + top + "/go/mod/a/go.mod && chmod -R a-w " + top + "/go/mod && mkdir -p " + top + "/dark/a && chmod 0 " + top + "/dark"
	}
	request.Prompt = closed("$HOME") + "\n" + closed("$TMPDIR") + "\nrun chmod a-w $HOME"
	mustRun(t, local, request)
	request.Prompt = "run find $HOME -mindepth 1 -name 'go*' -o -name dark"
	if third := mustRun(t, local, request); strings.Contains(third.Text, "/go") || strings.Contains(third.Text, "/dark") {
		t.Errorf("the home still holds what a tool closed:\n%s", third.Text)
	}
	if left, _ := os.ReadDir(filepath.Join(local.store.state, "tmp")); len(left) > 0 {
		t.Errorf("a run's scratch is still there: %v", left)
	}
	for name, change := range map[string]func(*Request){
		"another folder": func(r *Request) { r.Folder = "elsewhere" },
		"another agent":  func(r *Request) { r.Agent, r.Model = OpenCode, "m" },
		"another tenant": func(r *Request) { r.Tenant = "other" },
	} {
		mine := request
		change(&mine)
		local.options.Tenants = []string{"*"}
		if _, err := local.Run(t.Context(), mine, nil); CodeOf(err) != CodeRefused {
			t.Errorf("%s could continue the session: %v", name, err)
		}
	}
	local.store.sweep(time.Now().Add(time.Hour), func(string, string) bool { return true })
	mustRun(t, local, request)
	local.store.sweep(time.Now().Add(time.Hour), local.sessionBusy)
	_, err := local.Run(t.Context(), request, nil)
	wantError(t, err, CodeRefused, "no such session")
}

func TestAStepDoneAgainStartsNoAgentTwice(t *testing.T) {
	t.Parallel()
	local, request := fakeRun(t, nil, "write a.txt x", "say x")
	request.RunKey = "execution/node/0/0"
	first := mustRun(t, local, request)
	if err := os.Remove(filepath.Join(local.store.workspaces, "default", "work", "a.txt")); err != nil {
		t.Fatal(err)
	}
	// Its result is what it answered, and no agent ran: the file is not back.
	if again := mustRun(t, local, request); again.SessionID != first.SessionID || again.Text != first.Text || *again.CostUSD != *first.CostUSD {
		t.Errorf("again = %+v, first = %+v", again, first)
	}
	if _, err := os.Stat(filepath.Join(local.store.workspaces, "default", "work", "a.txt")); err == nil {
		t.Error("an agent ran a second time")
	}

	// One that failed is tried again.
	failing := request
	failing.RunKey, failing.Prompt = "execution/node/0/1", "exit 1"
	for range 2 {
		_, err := local.Run(t.Context(), failing, nil)
		wantError(t, err, CodeAgent, "without a result")
	}

	// One the server died in is refused, however often a retry asks.
	request.RunKey = "execution/node/0/2"
	if _, _, err := local.store.begin(request.Tenant, request.RunKey); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		_, err := local.Run(t.Context(), request, nil)
		wantError(t, err, CodeInterrupted, "was already running when the server stopped")
	}
	request.RunKey = "another execution/node/0/2"
	mustRun(t, local, request)
}

func TestPurgeDeletesOneTenant(t *testing.T) {
	t.Parallel()
	local, request := fakeRun(t, func(options *Options) { options.Tenants = []string{"*"} }, "write a.txt x")
	mustRun(t, local, request)
	other := request
	other.Tenant = "other"
	kept := mustRun(t, local, other)
	if err := errors.Join(local.PurgeTenant(t.Context(), "default"), local.PurgeTenant(t.Context(), ".."), local.PurgeTenant(t.Context(), "")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(local.store.workspaces, "default")); err == nil {
		t.Error("the tenant's folder is still there")
	}
	other.SessionID = kept.SessionID
	mustRun(t, local, other)
}

func TestASharedWorkspaceIsTheOperatorsOwnFolder(t *testing.T) {
	t.Parallel()
	local, request := fakeRun(t, func(options *Options) { options.SharedWorkspace = true }, "write a.txt x")
	mustRun(t, local, request)
	path := filepath.Join(local.store.workspaces, "work", "a.txt")
	if _, err := os.Stat(path); err != nil {
		t.Error(err)
	}
	if err := local.PurgeTenant(t.Context(), "default"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Error("deleting the tenant deleted the operator's folder")
	}
}

func TestTheModelProxyServesOneRunAndOneProvider(t *testing.T) {
	t.Parallel()
	model := newModelServer(t)
	local, request := fakeRun(t, nil,
		"model /v1/messages", "model /v1/messages wrong-token", "model /v1/files", "model /v1/../admin", "model /v1/messages/../files", "get "+model.URL+"/direct")
	request.Provider.BaseURL = model.URL + "/gateway/"
	result := mustRun(t, local, request)
	wantLines(t, result.Text,
		"model /v1/messages: HTTP 200", "model /v1/messages wrong-token: HTTP 401", "model /v1/files: HTTP 404",
		"model /v1/../admin: HTTP 404", "model /v1/messages/../files: HTTP 404", "get "+model.URL+"/direct: refused")
	calls, _ := model.seen()
	if len(calls) != 1 || calls[0].URL.Path != "/gateway/v1/messages" || calls[0].Header.Get("X-Api-Key") != "sk-the-real-key" {
		t.Errorf("the provider was called %d times: %+v", len(calls), calls)
	}
}

func TestTheModelProxyKeepsToTheEgressPolicy(t *testing.T) {
	t.Parallel()
	model := newModelServer(t)
	local, request := fakeRun(t, func(options *Options) { options.Policy.AllowPrivateNetworks = false }, "model /v1/messages")
	request.Provider.BaseURL = model.URL
	wantLines(t, mustRun(t, local, request).Text, "model /v1/messages: HTTP 502")
	if calls, _ := model.seen(); len(calls) != 0 {
		t.Error("a private address was reached")
	}
}

func TestCommandsReachTheWebThroughThePolicyAlone(t *testing.T) {
	t.Parallel()
	site := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) { _, _ = writer.Write([]byte("a page")) }))
	defer site.Close()
	address, _ := url.Parse(site.URL)
	// A name, since a loopback address is never sent to a web proxy.
	page := "http://site.localhost.test:" + address.Port() + "/"
	fetch := "fetch " + page

	t.Run("switched off", func(t *testing.T) {
		t.Parallel()
		local, request := fakeRun(t, nil, "env", "dial "+address.Host)
		result := mustRun(t, local, request)
		wantLines(t, result.Text, "dial "+address.Host+": refused")
		if strings.Contains(strings.ToUpper(result.Text), "HTTP_PROXY") {
			t.Error("a run without the network was given a web proxy")
		}
	})
	t.Run("a host outside the list", func(t *testing.T) {
		t.Parallel()
		local, request := fakeRun(t, func(options *Options) {
			options.Network, options.Policy.AllowedHosts = true, []string{"example.com"}
		}, fetch, "dial "+address.Host)
		result := mustRun(t, local, request)
		if strings.Contains(result.Text, "a page") || !strings.Contains(result.Text, "is not in the allowed list") {
			t.Errorf("text = %s", result.Text)
		}
		wantLines(t, result.Text, "dial "+address.Host+": refused")
	})
	t.Run("not for a run without commands", func(t *testing.T) {
		t.Parallel()
		local, request := fakeRun(t, func(options *Options) { options.Network = true }, "env")
		request.Permission = PermissionEdit
		if strings.Contains(strings.ToUpper(mustRun(t, local, request).Text), "HTTP_PROXY") {
			t.Error("a run without commands was given a web proxy")
		}
	})
}

func TestTheEgressProxyTunnels(t *testing.T) {
	t.Parallel()
	options := testOptions(t)
	reached := make(chan string, 1)
	// The dialer stands in for the internet; the policy and the proxy are real.
	transport, err := newGuardedTransport(options.Policy)
	if err != nil {
		t.Fatal(err)
	}
	transport.dial = func(_ context.Context, _, address string) (net.Conn, error) {
		reached <- address
		near, far := net.Pipe()
		go func() {
			buffer := make([]byte, 4)
			_, _ = far.Read(buffer)
			_, _ = far.Write([]byte("pong"))
		}()
		return near, nil
	}
	options.Policy.AllowedHosts = []string{"github.com"}
	proxy, err := startEgressProxy(options.Policy, transport, nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer proxy.Close()
	connect := func(host, password string) (net.Conn, string) {
		connection, err := net.Dial("tcp", "127.0.0.1:"+itoa(proxy.Port))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = connection.Close() })
		request := &http.Request{Method: http.MethodConnect, URL: &url.URL{Opaque: host}, Host: host, Header: http.Header{}}
		if password != "" {
			request.SetBasicAuth("run", password)
			request.Header.Set("Proxy-Authorization", request.Header.Get("Authorization"))
		}
		_ = request.Write(connection)
		buffer := make([]byte, 512)
		count, _ := connection.Read(buffer)
		status, _, _ := strings.Cut(string(buffer[:count]), "\r\n")
		return connection, status
	}
	connection, status := connect("github.com:443", proxy.token)
	if !strings.Contains(status, "200") {
		t.Fatalf("status = %q", status)
	}
	_, _ = connection.Write([]byte("ping"))
	buffer := make([]byte, 4)
	if _, _ = connection.Read(buffer); string(buffer) != "pong" || <-reached != "github.com:443" {
		t.Errorf("the tunnel answered %q", buffer)
	}
	for host, want := range map[string]string{"github.com:22": "403", "evil.test:443": "403"} {
		if _, status := connect(host, proxy.token); !strings.Contains(status, want) {
			t.Errorf("%s: %q", host, status)
		}
	}
	if _, status := connect("github.com:443", ""); !strings.Contains(status, "407") {
		t.Errorf("without a password: %q", status)
	}
	proxy.Close()
	_ = connection.SetReadDeadline(time.Now().Add(5 * time.Second))
	if _, err := connection.Read(buffer); err == nil || errors.Is(err, os.ErrDeadlineExceeded) {
		t.Errorf("the tunnel outlived its run: %v", err)
	}
}

func TestAFailedCloneLeavesNothing(t *testing.T) {
	t.Parallel()
	local, request := fakeRun(t, func(options *Options) { options.Policy.AllowedHosts = []string{"api.anthropic.com"} }, "say x")
	request.Repository = &Repository{URL: "https://github.com/kilaslab/kilas-flow"}
	_, err := local.Run(t.Context(), request, nil)
	wantError(t, err, CodeRefused, "the repository cannot be reached")

	local.options.Policy.AllowedHosts = nil
	local.options.Policy.AllowPrivateNetworks = false
	request.Repository.URL = "https://localhost/x"
	_, err = local.Run(t.Context(), request, nil)
	wantError(t, err, CodeRefused, "the repository could not be fetched")
	if entries, _ := os.ReadDir(filepath.Join(local.store.workspaces, "default", "work")); len(entries) != 0 {
		t.Errorf("the folder holds %v", entries)
	}
	// A folder with work in it is used as it is.
	if err := os.WriteFile(filepath.Join(local.store.workspaces, "default", "work", "a"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	mustRun(t, local, request)
}

func TestTheStateFolderIsNotAWorkspace(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	for _, paths := range [][2]string{{root, root}, {root, root + "/state"}, {root + "/w", root}} {
		if _, err := newStore(paths[0], paths[1], false); err == nil {
			t.Errorf("newStore(%v) was accepted", paths)
		}
	}
}

func TestAnUnconfinedRunIsStillSupervised(t *testing.T) {
	t.Parallel()
	outside := filepath.Join(t.TempDir(), "x")
	local, request := fakeRun(t, func(options *Options) { options.Confine = false }, "write "+outside+" x", "daemon pid")
	wantLines(t, mustRun(t, local, request).Text, "write "+outside+" x: ok")
	if pid := pidIn(t, filepath.Join(local.store.workspaces, "default", "work", "pid")); alive(pid) {
		t.Error("a process outlived the run")
		_ = syscall.Kill(pid, syscall.SIGKILL)
	}
	if info, _ := local.Info(t.Context()); info.Confinement != "" {
		t.Errorf("confinement = %q", info.Confinement)
	}
}

func TestTheServersOwnFilesAreNotAmongWhatAnAgentReads(t *testing.T) {
	t.Parallel()
	options := testOptions(t)
	options.ReadPaths = []string{t.TempDir()}
	for path, says := range map[string]string{
		"/usr/local/kilasflow/data/kilasflow.db":           "/usr",
		filepath.Join(options.ReadPaths[0], "config.yaml"): options.ReadPaths[0],
	} {
		options.Private = []string{"", path}
		if _, err := NewLocal(options); err == nil || !strings.Contains(err.Error(), says) {
			t.Errorf("%s: %v", path, err)
		}
	}
	for _, read := range systemReadPaths {
		if within("/etc/kilasflow/env", read) || within("/opt/kilasflow/data", read) {
			t.Errorf("%s opens where a server is commonly installed", read)
		}
	}
}

// The limits hold for an agent that has left the process group it was given,
// and for one that killed the process holding it.
func TestARunEndsWhateverTheAgentDoesToItsProcesses(t *testing.T) {
	t.Parallel()
	t.Run("another process group", func(t *testing.T) {
		t.Parallel()
		local, request := fakeRun(t, nil, "regroup", "stubborn", "write started x", "sleep 30s", "write late x")
		request.Limits.Timeout = time.Second
		began := time.Now()
		_, err := local.Run(t.Context(), request, nil)
		wantError(t, err, CodeTimeout, "time limit")
		if took := time.Since(began); took > 15*time.Second {
			t.Errorf("it took %s", took)
		}
	})
	t.Run("a dead supervisor", func(t *testing.T) {
		t.Parallel()
		local, request := fakeRun(t, func(options *Options) { options.Confine = false }, "stubborn", "kill-supervisor", "sleep 30s", "write late x")
		began := time.Now()
		_, err := local.Run(t.Context(), request, nil)
		wantError(t, err, CodeAgent, "ended unexpectedly")
		if took := time.Since(began); took > 15*time.Second {
			t.Errorf("it took %s", took)
		}
	})
}

func TestAPurgeEndsTheTenantsRuns(t *testing.T) {
	t.Parallel()
	local, request := fakeRun(t, nil, "write started x", "sleep 30s")
	folder := filepath.Join(local.store.workspaces, "default")
	ended := make(chan error, 1)
	go func() {
		_, err := local.Run(context.WithoutCancel(t.Context()), request, nil)
		ended <- err
	}()
	waitForFile(t, filepath.Join(folder, "work", "started"))
	if err := os.Chmod(filepath.Join(folder, "work"), 0); err != nil {
		t.Fatal(err)
	}
	if err := local.PurgeTenant(t.Context(), "default"); err != nil {
		t.Fatal(err)
	}
	wantError(t, <-ended, CodeCancelled, "cancelled")
	for _, path := range []string{folder, local.store.sessions("default")} {
		if _, err := os.Stat(path); err == nil {
			t.Errorf("%s is still there", path)
		}
	}
}

func TestARunWaitingForItsFolderKeepsNobodyElseWaiting(t *testing.T) {
	t.Parallel()
	local, request := fakeRun(t, func(options *Options) { options.MaxConcurrent = 2 }, "write started x", "sleep 20s")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan struct{}, 2)
	for range 2 {
		go func() { _, _ = local.Run(ctx, request, nil); done <- struct{}{} }()
	}
	waitForFile(t, filepath.Join(local.store.workspaces, "default", "work", "started"))
	other := request
	other.Folder, other.Prompt = "other", "say hello"
	wantLines(t, mustRun(t, local, other).Text, "hello")
	cancel()
	<-done
	<-done
}

func TestReadPathsMayNotReachTheTenantsFolders(t *testing.T) {
	t.Parallel()
	options := testOptions(t)
	for _, path := range []string{filepath.Dir(options.Workspaces), options.Workspaces, filepath.Join(options.State, "sessions")} {
		options.ReadPaths = []string{path}
		if _, err := NewLocal(options); err == nil || !strings.Contains(err.Error(), "codingagent.read_paths") {
			t.Errorf("%s: %v", path, err)
		}
	}
}

func TestASnapshotCutShortSaysNothingItDoesNotKnow(t *testing.T) {
	t.Parallel()
	before := map[string]fileState{"a": {size: 1}, "gone": {}}
	after := map[string]fileState{"a": {size: 2}, "new": {}}
	for name, test := range map[string]struct {
		wholeBefore, wholeAfter bool
		want                    []FileChange
	}{
		"both whole":   {true, true, []FileChange{{"a", "modified"}, {"gone", "deleted"}, {"new", "added"}}},
		"first short":  {false, true, []FileChange{{"a", "modified"}, {"gone", "deleted"}}},
		"second short": {true, false, []FileChange{{"a", "modified"}, {"new", "added"}}},
	} {
		if got, _ := changes(before, after, test.wholeBefore, test.wholeAfter); !slices.Equal(got, test.want) {
			t.Errorf("%s: %v", name, got)
		}
	}
}

// What makes the next git command run a program is named, the rest of .git is
// not. In a test of its own because the one above compares lists it made up.
func TestTheChangesNameWhatGitWouldRun(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	write := func(path, text string) {
		t.Helper()
		path = filepath.Join(root, path)
		if err := errors.Join(os.MkdirAll(filepath.Dir(path), 0o700), os.WriteFile(path, []byte(text), 0o700)); err != nil {
			t.Fatal(err)
		}
	}
	write("repo/.git/config", "[core]")
	write("repo/.git/hooks/pre-commit.sample", "x")
	before, _ := snapshot(t.Context(), root)
	write("repo/.git/config", "[core]\nfsmonitor = ./x")
	write("repo/.git/hooks/pre-commit", "x")
	write("repo/.git/objects/ab/cd", "x")
	after, _ := snapshot(t.Context(), root)
	got, _ := changes(before, after, true, true)
	if want := []FileChange{{"repo/.git/config", "modified"}, {"repo/.git/hooks/pre-commit", "added"}}; !slices.Equal(got, want) {
		t.Errorf("changes = %v, want %v", got, want)
	}
}

func TestATimedOutSessionCanBeContinuedAndItsCostIsNotGuessed(t *testing.T) {
	t.Parallel()
	local, request := fakeRun(t, nil, `raw {"type":"system","subtype":"init","session_id":"3b241101-e2bb-4255-8caf-4136c566a962","model":"m"}`, "sleep 30s")
	request.Limits.Timeout = time.Second
	result, err := local.Run(t.Context(), request, nil)
	wantError(t, err, CodeTimeout, "can be continued")
	if result.SessionID == "" {
		t.Fatal("no session")
	}
	kept, err := local.store.openSession("default", result.SessionID, ClaudeCode, "work")
	if err != nil || !kept.CostUnknown {
		t.Errorf("session = %+v, %v", kept, err)
	}
}

func waitForFile(t *testing.T, path string) {
	t.Helper()
	for range 2000 {
		if _, err := os.Stat(path); err == nil {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("%s never came", path)
}

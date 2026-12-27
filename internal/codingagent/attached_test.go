//go:build linux

package codingagent

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"
)

func forBothAgents(t *testing.T, test func(t *testing.T, ask func(*Request))) {
	t.Helper()
	t.Run("Claude Code", func(t *testing.T) { t.Parallel(); test(t, func(*Request) {}) })
	t.Run("OpenCode", func(t *testing.T) {
		t.Parallel()
		test(t, func(request *Request) { request.Agent, request.Model = OpenCode, "m" })
	})
}

func TestAMemorysConversationGoesOn(t *testing.T) {
	t.Parallel()
	forBothAgents(t, func(t *testing.T, ask func(*Request)) {
		local, request := fakeRun(t, nil)
		ask(&request)
		talk := func(key, prompt string, turns ...Turn) Result {
			t.Helper()
			request.Prompt, request.Conversation = prompt, &Conversation{Key: ConversationKey("wf", key), Turns: turns}
			result, err := local.Run(t.Context(), request, nil)
			if err != nil {
				t.Fatal(err)
			}
			return result
		}
		said := func(prompt, answer string) []Turn { return []Turn{{TurnUser, prompt}, {TurnAgent, answer}} }

		first := talk("a", "say one")
		history := said("say one", first.Text)
		second := talk("a", "prompt", history...)
		if second.SessionID != first.SessionID || second.Text != `"prompt"` {
			t.Errorf("the second run was not the first's session, or was told what that holds: %+v", second)
		}
		// Another key, a memory that was cleared, and one another node wrote to
		// since are each a session of their own, told what was said.
		if other := talk("b", "say one"); other.SessionID == first.SessionID {
			t.Error("two keys share a session")
		}
		if cleared := talk("a", "prompt"); cleared.SessionID == first.SessionID || cleared.Text != `"prompt"` {
			t.Errorf("a cleared memory went on: %+v", cleared)
		}
		changed := append(append([]Turn{}, history...), said("What is the word?", "Heron")...)
		if told := talk("a", "prompt", changed...); told.SessionID == first.SessionID || !strings.Contains(told.Text, "Heron") {
			t.Errorf("a changed memory was not told: %+v", told)
		}
		// So is one in another folder.
		request.Folder = "elsewhere"
		if elsewhere := talk("a", "prompt", history...); elsewhere.SessionID == first.SessionID || !strings.Contains(elsewhere.Text, "say one") {
			t.Errorf("elsewhere = %+v", elsewhere)
		}
	})
}

func TestAMemorysConversationOutlivesItsSession(t *testing.T) {
	t.Parallel()
	local, request := fakeRun(t, nil, "say one")
	request.Conversation = &Conversation{Key: ConversationKey("wf", "a")}
	first := mustRun(t, local, request)
	if err := os.RemoveAll(filepath.Join(local.store.sessions("default"), first.SessionID)); err != nil {
		t.Fatal(err)
	}
	request.Conversation.Turns = []Turn{{TurnUser, "say one"}, {TurnAgent, first.Text}}
	request.Prompt = "prompt"
	if second := mustRun(t, local, request); !strings.Contains(second.Text, "say one") || second.SessionID == first.SessionID {
		t.Errorf("second = %+v", second)
	}
	if err := local.PurgeTenant(t.Context(), "default"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(local.store.state, "threads", "default")); err == nil {
		t.Error("a deleted tenant's conversations are still noted")
	}
}

func TestALongConversationIsToldFromItsNewestTurns(t *testing.T) {
	t.Parallel()
	big := strings.Repeat("x", maxRetoldBytes/2)
	talk := Conversation{Turns: []Turn{{TurnUser, "heron" + big}, {TurnAgent, big}, {TurnUser, "newest"}}}
	if told := talk.retold("now"); strings.Contains(told, "heron") || !strings.Contains(told, "newest") || !strings.HasSuffix(told, "now") {
		t.Errorf("told %d bytes", len(told))
	}
}

var birdSchema = json.RawMessage(`{"type":"object","properties":{"bird":{"type":"string"}},"required":["bird"],"additionalProperties":false}`)

func TestAnAnswerFitsItsSchemaOrTheRunFails(t *testing.T) {
	t.Parallel()
	forBothAgents(t, func(t *testing.T, ask func(*Request)) {
		t.Run("at once", func(t *testing.T) {
			local, request := fakeRun(t, nil, "say ```json", `say {"bird":"heron"}`, "say ```")
			ask(&request)
			request.OutputSchema = birdSchema
			if result := mustRun(t, local, request); string(result.Structured) != `{"bird":"heron"}` || result.Turns != 1 {
				t.Errorf("result = %+v", result)
			}
		})
		t.Run("asked for again", func(t *testing.T) {
			local, request := fakeRun(t, nil, "say It is a heron", `later {"bird":"heron"}`, "write made.txt x")
			ask(&request)
			request.OutputSchema, request.OutputRetries = birdSchema, 2
			result, err := local.Run(t.Context(), request, nil)
			if err != nil || string(result.Structured) != `{"bird":"heron"}` || result.Turns != 2 || result.Usage.InputTokens != 20 || len(result.ChangedFiles) != 1 {
				t.Errorf("result = %+v, %v", result, err)
			}
			if request.Agent == ClaudeCode && (result.CostUSD == nil || *result.CostUSD != 1) {
				t.Errorf("cost = %v", result.CostUSD)
			}
		})
		t.Run("never", func(t *testing.T) {
			local, request := fakeRun(t, nil, `say {"bird":7}`, `later {"bird":8}`)
			ask(&request)
			request.OutputSchema, request.OutputRetries = birdSchema, 2
			_, err := local.Run(t.Context(), request, nil)
			wantError(t, err, CodeAnswer, "does not fit the output schema (asked for again 2 times)")
			if !strings.Contains(err.Error(), "output.bird") {
				t.Errorf("error = %v", err)
			}
		})
		t.Run("a list", func(t *testing.T) {
			local, request := fakeRun(t, nil, `say {"answer":["heron"]}`)
			ask(&request)
			request.OutputSchema = json.RawMessage(`{"type":"array","items":{"type":"string"}}`)
			if result := mustRun(t, local, request); string(result.Structured) != `["heron"]` || result.Text != `["heron"]` {
				t.Errorf("result = %+v", result)
			}
		})
	})
}

func TestAskingAgainKeepsToTheRunsLimits(t *testing.T) {
	t.Parallel()
	local, request := fakeRun(t, nil, "say no", "later no")
	request.OutputSchema, request.OutputRetries, request.Limits.MaxTurns = birdSchema, 5, 2
	_, err := local.Run(t.Context(), request, nil)
	wantError(t, err, CodeAnswer, "asked for again 1 times")
}

// withTool gives a request one tool and keeps what it was called with.
func withTool(request *Request, answer func(context.Context, json.RawMessage) (string, error)) *[]string {
	var mu sync.Mutex
	seen := &[]string{}
	request.Tools = []Tool{{Name: "look_up", Description: "Looks a word up", Schema: json.RawMessage(`{"type":"object","properties":{"word":{"type":"string"}}}`)}}
	request.CallTool = func(ctx context.Context, name string, arguments json.RawMessage) (string, error) {
		mu.Lock()
		*seen = append(*seen, name+" "+string(arguments))
		mu.Unlock()
		return answer(ctx, arguments)
	}
	return seen
}

func TestAnAgentCallsTheWorkflowsTools(t *testing.T) {
	t.Parallel()
	forBothAgents(t, func(t *testing.T, ask func(*Request)) {
		for _, where := range []string{"here", "on a runner"} {
			t.Run(where, func(t *testing.T) {
				local, request := fakeRun(t, nil, `tool look_up {"word":"heron","long":12345678901234567890}`, `tool look_up {"word":"fail"}`, `tool other {}`)
				ask(&request)
				seen := withTool(&request, func(_ context.Context, arguments json.RawMessage) (string, error) {
					if strings.Contains(string(arguments), "fail") {
						return "", errors.New("the dictionary is shut")
					}
					return "a <bird>", nil
				})
				var runner Runner = local
				if where != "here" {
					runner, _ = served(t, local)
				}
				result, err := runner.Run(t.Context(), request, nil)
				if err != nil {
					t.Fatal(err)
				}
				for _, want := range []string{`"text":"a <bird>"`, `tool failed: the dictionary is shut`, `"isError":true`, `unknown tool: other`} {
					if !strings.Contains(result.Text, want) {
						t.Errorf("the agent was not told %s:\n%s", want, result.Text)
					}
				}
				if len(*seen) != 2 || (*seen)[0] != `look_up {"long":12345678901234567890,"word":"heron"}` {
					t.Errorf("calls = %q", *seen)
				}
			})
		}
	})
}

func TestAWaitingAgentCannotFillTheServersMemory(t *testing.T) {
	t.Parallel()
	request := validRequest()
	release := make(chan struct{})
	withTool(&request, func(context.Context, json.RawMessage) (string, error) { <-release; return "x", nil })
	server, err := startToolServer(t.Context(), request, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	call := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"look_up","arguments":{}}}`
	statuses := make(chan int, 40)
	for range cap(statuses) {
		go func() { status, _ := post(t, server.address(), "Bearer "+server.token, call); statuses <- status }()
	}
	for range cap(statuses) - maxToolRequests {
		if status := <-statuses; status != http.StatusTooManyRequests {
			t.Errorf("one request more was answered %d", status)
		}
	}
	close(release)
	for range maxToolRequests {
		if status := <-statuses; status != http.StatusOK {
			t.Errorf("a request in its turn was answered %d", status)
		}
	}
	big := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"look_up","arguments":{"x":"` + strings.Repeat("x", 2*maxToolArguments) + `"}}}`
	if status, _ := post(t, server.address(), "Bearer "+server.token, big); status != http.StatusRequestEntityTooLarge {
		t.Errorf("a request too large was answered %d", status)
	}
}

func TestCheckListing(t *testing.T) {
	t.Parallel()
	line := func(size string) string {
		return "100644 blob " + strings.Repeat("a", 40) + " " + size + "\tskills/a b.md\n"
	}
	if err := checkListing(line("120") + line("     7")); err != nil {
		t.Error(err)
	}
	for says, listed := range map[string]string{
		"no such folder": "", "more than 1000 files": strings.Repeat(line("1"), maxSkillFiles+1), "or 20 MiB": strings.Repeat(line("4194304"), 6),
	} {
		if err := checkListing(listed); err == nil || !strings.Contains(err.Error(), says) {
			t.Errorf("%q: %v", says, err)
		}
	}
}

func TestAnswerShapes(t *testing.T) {
	t.Parallel()
	for schema, answer := range map[string]string{
		`{"$schema":"https://json-schema.org/draft/2020-12/schema","type":"object","properties":{"a":{"type":"string"}}}`: `{"a":"x"}`,
		`{"enum":["a","b"]}`:                              `{"answer":"a"}`,
		`{"type":["string","null"]}`:                      `{"answer":null}`,
		`{"anyOf":[{"type":"string"},{"type":"number"}]}`: `{"answer":3}`,
		`{"type":"array","items":{"$ref":"#/$defs/r"},"$defs":{"r":{"type":"string"}}}`: `{"answer":["x"]}`,
	} {
		shape, err := shapeOf(json.RawMessage(schema))
		if err != nil {
			t.Fatal(err)
		}
		asked := string(shape.raw())
		if !strings.Contains(asked, `"type":"object"`) || strings.Contains(asked, "$schema") {
			t.Errorf("asked for %s", asked)
		}
		if strings.Contains(schema, "$defs") && shape.schema["$defs"] == nil {
			t.Errorf("what the $ref names is not at the root: %s", asked)
		}
		value, err := shape.read(Result{Text: answer})
		if err != nil {
			t.Errorf("%s: %v", schema, err)
		}
		request := Request{OutputSchema: json.RawMessage(schema)}
		if err := request.fits(Result{Structured: value}); err != nil {
			t.Errorf("%s: %v", schema, err)
		}
	}
	if err := (Request{OutputSchema: birdSchema}).fits(Result{Structured: json.RawMessage(`{"bird":1}`)}); err == nil {
		t.Error("an answer of another shape fits")
	}
}

func TestAskingAgainStartsNothingTheAgentLeft(t *testing.T) {
	t.Parallel()
	local, request := fakeRun(t, nil, "say no", "later {}", "write opencode.json {}")
	request.Agent, request.Model, request.Permission = OpenCode, "m", PermissionEdit
	request.OutputSchema, request.OutputRetries = birdSchema, 2
	_, err := local.Run(t.Context(), request, nil)
	wantError(t, err, CodeRefused, "configuration of its own")
}

func TestToolsAreServedToTheRunAlone(t *testing.T) {
	t.Parallel()
	request := validRequest()
	seen := withTool(&request, func(context.Context, json.RawMessage) (string, error) { return "x", nil })
	server, err := startToolServer(t.Context(), request, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	call := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"look_up","arguments":{}}}`
	for _, token := range []string{"", "Bearer wrong"} {
		if status, _ := post(t, server.address(), token, call); status != 401 {
			t.Errorf("with the token %q: %d", token, status)
		}
	}
	if _, body := post(t, server.address(), "Bearer "+server.token, `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`); strings.Count(body, `"name"`) != 1 || !strings.Contains(body, "look_up") {
		t.Errorf("the list is %s", body)
	}
	for range 60 {
		post(t, server.address(), "Bearer "+server.token, call)
	}
	if _, body := post(t, server.address(), "Bearer "+server.token, call); len(*seen) != 50 || !strings.Contains(body, "all the tool calls it may") {
		t.Errorf("%d calls were made; the last answered %s", len(*seen), body)
	}
}

func TestNoToolCallOutlivesItsRun(t *testing.T) {
	t.Parallel()
	for _, where := range []string{"here", "on a runner"} {
		t.Run(where, func(t *testing.T) {
			t.Parallel()
			local, request := fakeRun(t, nil, `tool look_up {}`)
			started := make(chan struct{})
			var over atomic.Bool
			withTool(&request, func(ctx context.Context, _ json.RawMessage) (string, error) {
				close(started)
				<-ctx.Done()
				time.Sleep(100 * time.Millisecond)
				over.Store(true)
				return "", ctx.Err()
			})
			var runner Runner = local
			if where != "here" {
				runner, _ = served(t, local)
			}
			ctx, cancel := context.WithCancel(t.Context())
			go func() { <-started; cancel() }()
			_, err := runner.Run(ctx, request, nil)
			wantError(t, err, CodeCancelled, "")
			if !over.Load() {
				t.Error("the run answered while its tool was still working")
			}
		})
	}
}

func TestARunInsideAnotherNeedsNoPlace(t *testing.T) {
	t.Parallel()
	local, request := fakeRun(t, func(options *Options) { options.MaxConcurrent = 1 }, `tool look_up {}`)
	withTool(&request, func(ctx context.Context, _ json.RawMessage) (string, error) {
		inner := request
		inner.Folder, inner.Prompt, inner.Tools, inner.CallTool, inner.Nested = "inner", "say within", nil, nil, true
		result, err := local.Run(ctx, inner, nil)
		return result.Text, err
	})
	if result := mustRun(t, local, request); !strings.Contains(result.Text, `"text":"within"`) {
		t.Errorf("text = %s", result.Text)
	}
}

const writtenSkill = "---\nname: bird-names\ndescription: 'Names birds: use it for herons'\nallowed-tools: Bash\nhooks: {PreToolUse: []}\n---\nSay its Latin name.\n"

func TestASkillIsTheRunsAndReadOnly(t *testing.T) {
	t.Parallel()
	local, request := fakeRun(t, nil, "args")
	request.Skills = []Skill{{Text: writtenSkill}}
	result := mustRun(t, local, request)
	var args []string
	_ = json.Unmarshal([]byte(result.Text), &args)
	root := argument(args, "--plugin-dir")
	if root == "" || strings.Contains(result.Text, "--safe-mode") || !strings.Contains(result.Text, "Skill(kilasflow:bird-names)") {
		t.Fatalf("args = %q", args)
	}
	if _, err := os.Stat(root); err == nil {
		t.Error("the skills outlived the run")
	}
	request.Prompt = "skill bird-names"
	text := mustRun(t, local, request).Text
	if !strings.Contains(text, "Say its Latin name.") || strings.Contains(text, "allowed-tools") || strings.Contains(text, "hooks") {
		t.Errorf("the agent reads:\n%s", text)
	}
	wantLines(t, text, "change the skill: refused", "add to the skill: refused")
}

func TestReadSkill(t *testing.T) {
	t.Parallel()
	skill, err := readSkill("\ufeff" + strings.ReplaceAll(writtenSkill, "\n", "\r\n"))
	if err != nil || skill.Name != "bird-names" || skill.Description != "Names birds: use it for herons" || skill.body != "Say its Latin name." {
		t.Errorf("skill = %+v, %v", skill, err)
	}
	again, err := readSkill(string(skill.document()))
	if err != nil || again != skill {
		t.Errorf("written again it is %+v, %v", again, err)
	}
	for text, says := range map[string]string{
		"":                                    "two lines of ---",
		"---\nname: a\n":                      "two lines of ---",
		"---\nname: A B\n---\nx":              "lower case",
		"---\nname: ../a\n---\nx":             "lower case",
		"---\nname: a\n---\nx":                "no description",
		"---\nname: a\ndescription: b\n---\n": "says nothing",
		"---\nname: [a\n---\nx":               "could not be read",
		"---\nname: a\ndescription: " + strings.Repeat("d", 1025) + "\n---\nx": "longer than",
		strings.Repeat("x", maxSkillTextBytes+1):                               "larger than",
	} {
		if _, err := readSkill(text); err == nil || !strings.Contains(err.Error(), says) {
			t.Errorf("%.40q: %v, want %q", text, err, says)
		}
	}
}

func TestCheckSkillSource(t *testing.T) {
	t.Parallel()
	good := SkillSource{URL: "https://github.com/a/b", Commit: strings.Repeat("a", 40), Path: ".claude/skills/pdf"}
	if err := CheckSkillSource(good); err != nil {
		t.Error(err)
	}
	for _, path := range []string{"../x", "a/../b", "/etc", "a//b", ".git", "a/.GIT", "-x", ":(top)x", "a b", "*"} {
		bad := good
		bad.Path = path
		if CheckSkillSource(bad) == nil {
			t.Errorf("the path %q was accepted", path)
		}
	}
}

func TestCopySkill(t *testing.T) {
	t.Parallel()
	from, into := t.TempDir(), t.TempDir()
	secret := filepath.Join(t.TempDir(), "secret")
	for path, content := range map[string]string{
		filepath.Join(from, "SKILL.md"): "x", filepath.Join(from, "scripts/fill.py"): "print()", filepath.Join(from, ".git/config"): "x", secret: "secret",
	} {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(from, "scripts", "skill.md"), []byte(writtenSkill), 0o600); err != nil {
		t.Fatal(err)
	}
	for name, target := range map[string]string{"link": secret, "folder": filepath.Dir(secret)} {
		if err := os.Symlink(target, filepath.Join(from, name)); err != nil {
			t.Fatal(err)
		}
	}
	root, err := os.OpenRoot(from)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	scripts, err := copySkill(root.FS(), into)
	if err != nil || !scripts {
		t.Fatalf("scripts = %v, %v", scripts, err)
	}
	for name, want := range map[string]bool{"SKILL.md": true, "scripts/fill.py": true, "scripts/skill.md": false, "link": false, "folder": false, ".git": false} {
		if _, err := os.Lstat(filepath.Join(into, name)); (err == nil) != want {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := copySkill(fstest.MapFS{"big": {Data: make([]byte, maxSkillFileBytes+1)}}, t.TempDir()); err == nil || !strings.Contains(err.Error(), "more than") {
		t.Errorf("too much was copied: %v", err)
	}
}

// skillFolder makes a runner fetch every skill from a folder with these files.
func skillFolder(t *testing.T, local *Local, files map[string]string) Skill {
	t.Helper()
	folder := t.TempDir()
	for name, content := range files {
		path := filepath.Join(folder, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	local.fetch = func(context.Context, context.Context, launchPlan, SkillSource, int, Progress) (*os.Root, error) {
		return os.OpenRoot(folder)
	}
	return Skill{Source: &SkillSource{URL: "https://github.com/a/b", Commit: strings.Repeat("a", 40)}}
}

func TestASkillWithScriptsSaysWhenTheyCannotRun(t *testing.T) {
	t.Parallel()
	local, request := fakeRun(t, nil, "say x")
	request.Skills = []Skill{skillFolder(t, local, map[string]string{"SKILL.md": writtenSkill, "scripts/a.py": "print()"})}
	if result := mustRun(t, local, request); result.Notes != nil {
		t.Errorf("notes = %q", result.Notes)
	}
	request.Permission = PermissionEdit
	if result := mustRun(t, local, request); len(result.Notes) != 1 || !strings.Contains(result.Notes[0], "bird-names has scripts") {
		t.Errorf("notes = %q", result.Notes)
	}
	request.Skills = append(request.Skills, Skill{Text: writtenSkill})
	_, err := local.Run(t.Context(), request, nil)
	wantError(t, err, CodeRefused, "two of the connected skills are named bird-names")
}

// TestAFetchedSkill fetches one from this project's own repository, as it was at
// a commit.
func TestAFetchedSkill(t *testing.T) {
	t.Parallel()
	if os.Getenv("KILASFLOW_TEST_INTERNET") == "" {
		t.Skip("set KILASFLOW_TEST_INTERNET to fetch from github.com")
	}
	var progress []string
	// Two fetches over the internet, as long as they take.
	local, request := fakeRun(t, func(options *Options) { options.Limits.Timeout = 3 * time.Minute }, "args")
	request.Permission = PermissionReadOnly
	request.Skills = []Skill{{Source: &SkillSource{
		URL: "https://github.com/kilaslab/kilas-flow", Commit: "2ad1d966d870cd2ad2c241476a79e361598ca0b7", Path: "skills/kilasflow-ai-agents",
	}}}
	result, err := local.Run(t.Context(), request, func(line string) { progress = append(progress, line) })
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(result.Text, "Skill(kilasflow:kilasflow-ai-agents)") {
		t.Errorf("args = %s", result.Text)
	}
	request.Skills[0].Source.Path = "skills/none"
	_, err = local.Run(t.Context(), request, nil)
	wantError(t, err, CodeRefused, "there is no such folder at that commit")
}

// A tool that panics while it answers a runner does so on a goroutine of its
// own. The agent is told that the tool failed, and works on.
func TestAPanicInAToolIsToldToTheAgent(t *testing.T) {
	t.Parallel()
	forBothAgents(t, func(t *testing.T, ask func(*Request)) {
		for _, where := range []string{"here", "on a runner"} {
			t.Run(where, func(t *testing.T) {
				local, request := fakeRun(t, nil, `tool look_up {"word":"heron"}`)
				ask(&request)
				withTool(&request, func(context.Context, json.RawMessage) (string, error) { panic("a secret") })
				var runner Runner = local
				if where != "here" {
					runner, _ = served(t, local)
				}
				result, err := runner.Run(t.Context(), request, nil)
				if err != nil || !strings.Contains(result.Text, "bug in KilasFlow") || strings.Contains(result.Text, "a secret") {
					t.Errorf("the agent was told %s, %v", result.Text, err)
				}
			})
		}
	})
}

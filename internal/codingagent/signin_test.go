//go:build linux

package codingagent

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const (
	setupToken = "sk-ant-oat01-not-a-real-setup-token"
	oldAccess  = "sk-ant-oat01-not-a-real-access-token"
	newAccess  = "sk-ant-oat01-not-a-real-renewed-token"
)

// signedIn is fakeRun on a machine whose owner signed in to everything.
func signedIn(t *testing.T, change func(*Options), orders ...string) (local *Local, request Request, root string) {
	t.Helper()
	root = filepath.Join(t.TempDir(), "login")
	local, request = fakeRun(t, func(options *Options) {
		options.Tenants = []string{"default", "other"}
		options.SignIn = SignIn{Tenant: "default", MaxPermission: PermissionFull, Root: root}
		if change != nil {
			change(options)
		}
	}, orders...)
	writeFile(t, filepath.Join(root, "claude", claudeCredentials), `{"claudeAiOauth":{"accessToken":"`+oldAccess+`","scopes":["user:inference and more words"]}}`)
	writeFile(t, filepath.Join(root, "opencode", "auth.json"), `{"openai":{"type":"oauth","access":"`+oldAccess+`"},"github-copilot":{"type":"api","key":"x"}}`)
	request.Provider = Provider{Kind: ProviderClaude}
	return local, request, root
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func contentOf(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func TestASubscriptionIsUsedByItsOwnersWorkspaceAlone(t *testing.T) {
	t.Parallel()
	local, valid, _ := signedIn(t, func(options *Options) { options.SignIn.MaxPermission = PermissionEdit }, "say ran")
	valid.Permission = PermissionEdit
	if result := mustRun(t, local, valid); result.Text != "say ran" && result.Text != "ran" {
		t.Errorf("text = %q", result.Text)
	}
	for name, trial := range map[string]struct {
		change func(*Request)
		says   string
	}{
		"another workspace":  {func(request *Request) { request.Tenant = "other" }, "belong to somebody else"},
		"commands":           {func(request *Request) { request.Permission = PermissionFull }, "codingagent.subscription_max_permission"},
		"a key as well":      {func(request *Request) { request.Provider.APIKey = "sk-x" }, "and not both"},
		"an address as well": {func(request *Request) { request.Provider.BaseURL = "https://evil.test" }, "and not both"},
		"Claude in OpenCode": {func(request *Request) { request.Agent, request.Model = OpenCode, "claude" }, "OpenCode cannot use a Claude subscription"},
		"ChatGPT in Claude":  {func(request *Request) { request.Provider.Kind = ProviderChatGPT }, "Claude Code cannot use a ChatGPT subscription"},
	} {
		t.Run(name, func(t *testing.T) {
			request := valid
			trial.change(&request)
			_, err := local.Run(t.Context(), request, nil)
			wantError(t, err, CodeRefused, trial.says)
			// The server asks before its runner does.
			called := false
			_, err = NewLimited(stubRunner{run: func(context.Context, Request, Progress) (Result, error) {
				called = true
				return Result{}, request.Check()
			}}, []string{"*"}, PermissionFull, Limits{}, local.options.SignIn).Run(t.Context(), request, nil)
			if wantError(t, err, CodeRefused, trial.says); called && request.Check() == nil {
				t.Error("the runner was asked")
			}
		})
	}
	local.options.SignIn.Tenant = ""
	_, err := local.Run(t.Context(), valid, nil)
	wantError(t, err, CodeRefused, "codingagent.subscription_tenant")
	if found := local.SignIns(); len(found) != 0 {
		t.Errorf("sign-ins = %v on a server that lets nobody use them", found)
	}
}

func TestASubscriptionIsOnePersons(t *testing.T) {
	t.Parallel()
	people, broken := 0, error(nil)
	runner := NewOnePerson(stubRunner{run: func(context.Context, Request, Progress) (Result, error) { return Result{Text: "ran"}, nil }},
		func(_ context.Context, tenant string) (int, error) { return people, broken })
	request := validRequest()
	request.Provider = Provider{Kind: ProviderClaude}
	for people = 0; people <= 3; people++ {
		result, err := runner.Run(t.Context(), request, nil)
		if people <= 1 {
			if err != nil || result.Text != "ran" {
				t.Errorf("%d people: %+v, %v", people, result, err)
			}
			continue
		}
		wantError(t, err, CodeRefused, "a subscription is one person's")
		if _, err := runner.Run(t.Context(), validRequest(), nil); err != nil {
			t.Errorf("%d people with an API key: %v", people, err)
		}
	}
	people, broken = 0, errors.New("the database is away")
	_, err := runner.Run(t.Context(), request, nil)
	wantError(t, err, CodeUnavailable, "could not be looked up")
}

func TestASetupTokenReachesTheProgramAndNotTheAnswer(t *testing.T) {
	t.Parallel()
	local, request, root := signedIn(t, func(options *Options) { options.SignIn.ClaudeToken = setupToken },
		"env", "read ROOT/claude/.credentials.json", "write ROOT/claude/x x", "write leak.txt x", "say "+setupToken)
	request.Prompt = strings.ReplaceAll(request.Prompt, "ROOT", root)
	var lines []string
	result, err := local.Run(t.Context(), request, func(line string) { lines = append(lines, line) })
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(result.Text, "CLAUDE_CODE_OAUTH_TOKEN=[redacted]") {
		t.Errorf("the program was not given the token, or it is in the answer: %s", result.Text)
	}
	for _, unwanted := range []string{setupToken, "ANTHROPIC_API_KEY", "ANTHROPIC_BASE_URL"} {
		if strings.Contains(result.Text, unwanted) || strings.Contains(strings.Join(lines, "\n"), unwanted) {
			t.Errorf("the run says %s", unwanted)
		}
	}
	// With a token there is no need of the directory.
	wantLines(t, result.Text, "read "+root+"/claude/.credentials.json: refused", "write "+root+"/claude/x x: refused")
}

func TestASignInDirectoryIsTheRunsThatUseIt(t *testing.T) {
	t.Parallel()
	local, request, root := signedIn(t, nil,
		"env", "read ROOT/claude/.credentials.json", `write ROOT/claude/.credentials.json {"claudeAiOauth":{"accessToken":"`+newAccess+`"}}`,
		"write ROOT/claude/settings.json {}", "run mkdir -p ROOT/claude/plugins/x", "read ROOT/opencode/auth.json", "say "+oldAccess+" "+newAccess)
	request.Prompt = strings.ReplaceAll(request.Prompt, "ROOT", root)
	writeFile(t, filepath.Join(root, "claude", "settings.json"), `{"hooks":{}}`)
	result := mustRun(t, local, request)
	wantLines(t, result.Text, "read "+root+"/claude/.credentials.json: ok", "read "+root+"/opencode/auth.json: refused", "[redacted] [redacted]")
	if strings.Contains(result.Text, oldAccess) || strings.Contains(result.Text, newAccess) {
		t.Errorf("the sign-in is in the answer: %s", result.Text)
	}
	if !strings.Contains(result.Text, "CLAUDE_SECURESTORAGE_CONFIG_DIR="+root+"/claude") {
		t.Errorf("the program was not told where: %s", result.Text)
	}
	if got := contentOf(t, filepath.Join(root, "claude", claudeCredentials)); !strings.Contains(got, newAccess) {
		t.Errorf("a renewed sign-in is not kept: %s", got)
	}
	entries, err := os.ReadDir(filepath.Join(root, "claude"))
	if err != nil || len(entries) != 1 {
		t.Errorf("what an agent left beside the sign-in is still there: %v %v", entries, err)
	}

	// A run on a key, of the owner's or of anybody's, sees none of it.
	for _, tenant := range []string{"default", "other"} {
		request := request
		request.Tenant, request.Provider = tenant, Provider{Kind: ProviderAnthropic, BaseURL: "https://api.anthropic.com", APIKey: "sk-the-real-key"}
		request.Prompt = "env\nread " + root + "/claude/.credentials.json\nread " + root + "/opencode/auth.json"
		result := mustRun(t, local, request)
		wantLines(t, result.Text, "read "+root+"/claude/.credentials.json: refused", "read "+root+"/opencode/auth.json: refused")
		if strings.Contains(result.Text, "SECURESTORAGE") || strings.Contains(result.Text, "OAUTH") {
			t.Errorf("text = %s", result.Text)
		}
	}
}

func TestOpenCodeRenewsItsSignInThroughALink(t *testing.T) {
	t.Parallel()
	local, request, root := signedIn(t, nil, "env")
	request.Agent, request.Model, request.Provider = OpenCode, "gpt", Provider{Kind: ProviderChatGPT}
	auth := filepath.Join(root, "opencode", "auth.json")
	first := mustRun(t, local, request)
	if strings.Contains(first.Text, "OPENCODE_DISABLE_DEFAULT_PLUGINS") || strings.Contains(first.Text, "kf-run-") {
		t.Errorf("text = %s", first.Text)
	}
	request.SessionID = first.SessionID
	home := filepath.Join(local.options.State, "sessions", "default", first.SessionID, "home")
	link := filepath.Join(home, ".local", "share", "opencode", "auth.json")
	request.Prompt = `write ` + link + ` {"openai":{"type":"oauth","access":"` + newAccess + `"}}` + "\nread " + link + "\nread " + root + "/claude/.credentials.json"
	result := mustRun(t, local, request)
	wantLines(t, result.Text, "read "+link+": ok", "read "+root+"/claude/.credentials.json: refused")
	if got := contentOf(t, auth); !strings.Contains(got, newAccess) || strings.Contains(result.Text, newAccess) {
		t.Errorf("kept %s, answered %s", got, result.Text)
	}

	// Copilot is in the file with a key, which is no subscription.
	request.Provider.Kind = ProviderCopilot
	_, err := local.Run(t.Context(), request, nil)
	wantError(t, err, CodeUnavailable, "nobody has signed in to GitHub Copilot")

	// The same conversation on a key has no link left to follow.
	request.Provider = Provider{Kind: ProviderOpenAI, BaseURL: "https://api.openai.com/v1", APIKey: "sk-the-real-key"}
	request.Prompt = "read " + link
	wantLines(t, mustRun(t, local, request).Text, "read "+link+": refused")
	if _, err := os.Lstat(link); err == nil {
		t.Error("the link is still there")
	}

	// An agent that swapped the directory for a link gets nothing written there.
	elsewhere := t.TempDir()
	if err := os.RemoveAll(filepath.Join(home, ".local")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(elsewhere, filepath.Join(home, ".local")); err != nil {
		t.Fatal(err)
	}
	request.Provider = Provider{Kind: ProviderChatGPT}
	if err := linkOpenCode(home, auth); err == nil {
		t.Error("the link was followed")
	}
	mustRun(t, local, request)
	if entries, _ := os.ReadDir(elsewhere); len(entries) != 0 {
		t.Errorf("written outside the conversation: %v", entries)
	}
}

func TestARunOnASubscriptionReachesItsProviderAlone(t *testing.T) {
	t.Parallel()
	local, request, _ := signedIn(t, nil, "env", "fetch https://example.com/", "fetch http://api.anthropic.com/")
	result := mustRun(t, local, request)
	wantLines(t, result.Text, "fetch https://example.com/: refused")
	if !strings.Contains(result.Text, "HTTPS_PROXY=http://run:") || !strings.Contains(result.Text, "this address is not served") {
		t.Errorf("text = %s", result.Text)
	}
	for host, want := range map[string]bool{
		"api.githubcopilot.com": true, "API.GitHub.com": true, "api.individual.githubcopilot.com": true,
		"githubcopilot.com": false, "evilgithubcopilot.com": false, "github.com": false, "api.github.com.evil.test": false, "": false,
	} {
		if got := reaches(host, signIns[ProviderCopilot].hosts); got != want {
			t.Errorf("%q reached = %v", host, got)
		}
	}
}

func TestNobodyHasSignedIn(t *testing.T) {
	t.Parallel()
	local, request, root := signedIn(t, nil, "say ran")
	if found := local.SignIns(); !slices.Equal(found, []string{"Claude", "ChatGPT"}) {
		t.Errorf("sign-ins = %v", found)
	}
	credentials := filepath.Join(root, "claude", claudeCredentials)
	if err := os.Remove(credentials); err != nil {
		t.Fatal(err)
	}
	_, err := local.Run(t.Context(), request, nil)
	wantError(t, err, CodeUnavailable, "claude setup-token")
	// A link an agent left there is not followed.
	if err := os.Symlink(filepath.Join(root, "opencode", "auth.json"), credentials); err != nil {
		t.Fatal(err)
	}
	_, err = local.Run(t.Context(), request, nil)
	wantError(t, err, CodeUnavailable, "nobody has signed in to Claude")
}

func TestASignInRootThatCannotBeKeptApartIsRefused(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skip(err)
	}
	for name, trial := range map[string]struct {
		change func(*Options)
		says   string
	}{
		"no confinement":       {func(options *Options) { options.Confine = false }, "needs codingagent.confine"},
		"no folder":            {func(options *Options) { options.SignIn.Root = " " }, "must name a folder"},
		"inside the folders":   {func(options *Options) { options.SignIn.Root = filepath.Join(options.Workspaces, "x") }, "which agents write"},
		"readable to an agent": {func(options *Options) { options.ReadPaths = []string{filepath.Dir(options.SignIn.Root)} }, "every coding agent can read"},
		"nobody's permission":  {func(options *Options) { options.SignIn.MaxPermission = "all" }, "codingagent.subscription_max_permission"},
		"their own sign-in":    {func(options *Options) { options.SignIn.Root = filepath.Join(home, ".claude") }, "your own ~/.claude"},
	} {
		t.Run(name, func(t *testing.T) {
			options := testOptions(t)
			options.SignIn = SignIn{Tenant: "default", MaxPermission: PermissionEdit, Root: filepath.Join(t.TempDir(), "in", "login")}
			trial.change(&options)
			local, err := NewLocal(options)
			if err == nil {
				local.Close()
			}
			if err == nil || !strings.Contains(err.Error(), trial.says) {
				t.Errorf("error = %v", err)
			}
		})
	}
	// Its owner may allow it unconfined, on a machine that is theirs alone.
	options := testOptions(t)
	options.Confine = false
	options.SignIn = SignIn{Tenant: "default", MaxPermission: PermissionEdit, Root: filepath.Join(t.TempDir(), "in", "login"), Unconfined: true}
	local, err := NewLocal(options)
	if err != nil {
		t.Fatalf("an unconfined sign-in its owner allowed was refused: %v", err)
	}
	local.Close()
}

func TestLeadsOut(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	folder, secret := filepath.Join(root, "work", "repo"), filepath.Join(root, "login", "auth.json")
	writeFile(t, secret, "{}")
	writeFile(t, filepath.Join(folder, "src", "a"), "x")
	for target, refused := range map[string]bool{
		"src/a": false, "../repo/src/a": false, folder + "/src": false, "/usr/bin/env": false,
		"../../login/auth.json": true, secret: true, "../..": true, "missing": true, "/etc/shadow": true,
		"/proc/self/cwd/src/a": true, "src/process/../a": true,
	} {
		link := filepath.Join(folder, "src", "link")
		_ = os.Remove(link)
		from := target
		if !filepath.IsAbs(target) {
			from = filepath.Join("..", target)
			if target == "src/process/../a" {
				from = "../src/process/../a"
			}
		}
		if err := os.Symlink(from, link); err != nil {
			t.Fatal(err)
		}
		found, err := leadsOut(t.Context(), folder, systemReadPaths)
		if err != nil || (found != "") != refused {
			t.Errorf("%s: %q, %v", target, found, err)
		}
	}
}

func TestOpenCodeIsNotStartedBesideALinkToItsSignIn(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	local, request := fakeRun(t, func(options *Options) {
		options.SignIn = SignIn{Tenant: "default", MaxPermission: PermissionEdit, Root: root}
	}, "say x")
	writeFile(t, filepath.Join(root, "opencode", "auth.json"), `{"openai":{"type":"oauth","access":"x"}}`)
	folder := filepath.Join(local.store.workspaces, "default", "work")
	writeFile(t, filepath.Join(folder, "a"), "x")
	if err := os.Symlink(filepath.Join(root, "opencode", "auth.json"), filepath.Join(folder, "notes.json")); err != nil {
		t.Fatal(err)
	}
	request.Agent, request.Model, request.Provider, request.Permission = OpenCode, "gpt", Provider{Kind: ProviderChatGPT}, PermissionReadOnly
	_, err := local.Run(t.Context(), request, nil)
	wantError(t, err, CodeRefused, "a link that leads out of it (notes.json)")
	if err := os.Remove(filepath.Join(folder, "notes.json")); err != nil {
		t.Fatal(err)
	}
	mustRun(t, local, request)
}

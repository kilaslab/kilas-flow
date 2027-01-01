package codingagent

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// A sign-in is the machine owner's own subscription. They sign in once, with the
// agent's own program, and KilasFlow has no part in it: there is no button, no
// field and no copy in the database, and the agent's calls go to the provider
// through a tunnel that sees none of them. What this file does is decide who may
// start an agent that has one, and hand the program the place it is kept.
const (
	// ProviderClaude is a Claude subscription, in Claude Code alone: Anthropic
	// allows its plans in its own programs and nowhere else.
	ProviderClaude ProviderKind = "claudeSubscription"
	// ProviderChatGPT and ProviderCopilot are sign-ins OpenCode offers itself.
	ProviderChatGPT ProviderKind = "chatgptSubscription"
	ProviderCopilot ProviderKind = "copilotSubscription"
)

// signIn is what is known of one kind of sign-in.
type signIn struct {
	agent Agent
	label string
	// hosts are all an agent with this sign-in reaches: the model, and where the
	// sign-in is renewed. One that starts with a dot is every host beneath it.
	hosts []string
	// native is OpenCode's own name for the provider, and its key in auth.json.
	native string
}

var signIns = map[ProviderKind]signIn{
	ProviderClaude:  {agent: ClaudeCode, label: "Claude", hosts: []string{"api.anthropic.com", "platform.claude.com"}},
	ProviderChatGPT: {agent: OpenCode, label: "ChatGPT", native: "openai", hosts: []string{"chatgpt.com", "auth.openai.com"}},
	ProviderCopilot: {agent: OpenCode, label: "GitHub Copilot", native: "github-copilot", hosts: []string{"api.github.com", "api.githubcopilot.com", ".githubcopilot.com"}},
}

// SignsIn reports whether the kind is a sign-in rather than an API key.
func (kind ProviderKind) SignsIn() bool {
	_, known := signIns[kind]
	return known
}

// SignIn says who may use the machine's own sign-ins, and how far. The zero
// value is nobody.
type SignIn struct {
	// Tenant is the one workspace that may: a subscription is one person's.
	Tenant string
	// MaxPermission is the most a run with a sign-in may allow its agent. The
	// program has to hold the sign-in to use it, so a command the agent runs
	// could read it.
	MaxPermission Permission
	// Root holds the sign-ins made with the agents' own programs: claude/, a
	// Claude Code configuration directory, and opencode/, OpenCode's data
	// directory.
	Root string
	// ClaudeToken is what `claude setup-token` printed, in place of claude/.
	ClaudeToken Secret
	// Unconfined is the owner's word that this machine is theirs alone, so a
	// sign-in may be used by agents that are not confined: a Mac has no
	// landlock. codingagent.subscription_unconfined.
	Unconfined bool
}

// allow checks a run that asks for a sign-in.
func (sign SignIn) allow(request Request) error {
	if !request.Provider.Kind.SignsIn() {
		return nil
	}
	if sign.Tenant == "" {
		return failf(CodeRefused, "this server's own sign-ins are switched off; its operator names the one workspace that may use them in codingagent.subscription_tenant, or choose an API key")
	}
	if request.Tenant != sign.Tenant {
		return failf(CodeRefused, "the sign-ins on this server belong to somebody else; choose an API key of your own")
	}
	if !request.Permission.Within(sign.MaxPermission) {
		return failf(CodeRefused, "the permission %q is more than a run with a subscription may have here, which is %q: a command could read the sign-in (codingagent.subscription_max_permission)", request.Permission, sign.MaxPermission)
	}
	return nil
}

// SignIns names the subscriptions signed in to on this machine that a run may
// use now.
func (local *Local) SignIns() []string {
	found := []string{}
	if local.options.SignIn.Tenant == "" {
		return found
	}
	for _, kind := range []ProviderKind{ProviderClaude, ProviderChatGPT, ProviderCopilot} {
		if local.options.SignIn.find(kind) == nil {
			found = append(found, signIns[kind].label)
		}
	}
	return found
}

const claudeCredentials = ".credentials.json"

func (sign SignIn) claudeRoot() string { return filepath.Join(sign.Root, "claude") }

// openCodeFile is auth.json below the directory OpenCode is given as
// XDG_DATA_HOME.
func (sign SignIn) openCodeFile() string { return filepath.Join(sign.Root, "opencode", "auth.json") }

// tidy deletes everything beside the Claude sign-in. An agent with commands can
// write there, since the program renews the sign-in there, and the owner's next
// look at that directory would read settings, or run a hook, that it left.
func (sign SignIn) tidy() {
	root, err := os.OpenRoot(sign.claudeRoot())
	if err != nil {
		return
	}
	defer root.Close()
	entries, _ := fs.ReadDir(root.FS(), ".")
	for _, entry := range entries {
		if entry.Name() != claudeCredentials {
			_ = root.RemoveAll(entry.Name())
		}
	}
}

// leadsOut names the first link in a folder that may lead out of it to something
// other than the system's own files, or nothing. OpenCode follows a link without
// asking where it goes, and a run on a subscription has the sign-in within its
// reach: a cloned repository could hold a link to it. Claude Code follows none
// out of the folder.
func leadsOut(ctx context.Context, folder string, open []string) (string, error) {
	folder = resolve(folder)
	found := ""
	err := filepath.WalkDir(folder, func(path string, entry fs.DirEntry, err error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			return err
		}
		if entry.Type()&fs.ModeSymlink == 0 {
			return nil
		}
		target, err := os.Readlink(path)
		// What a link through /proc means depends on who follows it.
		if err == nil && !strings.Contains("/"+target+"/", "/proc/") {
			target, err = filepath.EvalSymlinks(path)
			if err == nil && (target == folder || within(target, folder) || slices.ContainsFunc(open, func(open string) bool {
				open = resolve(open)
				return target == open || within(target, open)
			})) {
				return nil
			}
		}
		found, _ = filepath.Rel(folder, path)
		return fs.SkipAll
	})
	return found, err
}

// find says why a sign-in is not there, or nil.
func (sign SignIn) find(kind ProviderKind) error {
	how := ""
	if native := signIns[kind].native; native != "" {
		held := map[string]struct {
			Type string `json:"type"`
		}{}
		raw, err := readSmall(sign.openCodeFile())
		if err == nil && json.Unmarshal(raw, &held) == nil && held[native].Type == "oauth" {
			return nil
		}
		how = "`opencode auth login`"
	} else {
		if sign.ClaudeToken != "" {
			return nil
		}
		if _, err := readSmall(filepath.Join(sign.claudeRoot(), claudeCredentials)); err == nil {
			return nil
		}
		how = "`claude auth login` or `claude setup-token`"
	}
	return failf(CodeUnavailable, "nobody has signed in to %s where agents run: the server's owner does it with %s, as the Coding Agent guide says", signIns[kind].label, how)
}

// prepare gives a run's plan what its program needs of the sign-in: a token, or
// a path it may write.
func (sign SignIn) prepare(plan *launchPlan) error {
	kind := plan.Provider.Kind
	if kind.SignsIn() {
		if err := sign.find(kind); err != nil {
			return err
		}
	}
	switch {
	case plan.Agent == OpenCode:
		if kind.SignsIn() {
			plan.SignInFile = sign.openCodeFile()
		}
		return linkOpenCode(plan.Home, plan.SignInFile)
	case !kind.SignsIn():
	case sign.ClaudeToken != "":
		plan.SignInToken = sign.ClaudeToken
	default:
		sign.tidy()
		plan.SignInFile = sign.claudeRoot()
	}
	return nil
}

// linkOpenCode makes a conversation's auth.json a link to the sign-in, or takes
// away the one an earlier run had when target is empty. OpenCode keeps its
// conversations in the same directory, and writes a renewed sign-in through the
// link. Nothing on the way may be a link itself: the directory was an agent's.
func linkOpenCode(home, target string) error {
	root, err := os.OpenRoot(home)
	if err != nil {
		return err
	}
	defer root.Close()
	const directory = ".local/share/opencode"
	if target == "" {
		if err := root.Remove(directory + "/auth.json"); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		return nil
	}
	if err := root.MkdirAll(directory, 0o700); err != nil {
		return err
	}
	if err := root.RemoveAll(directory + "/auth.json"); err != nil {
		return err
	}
	return root.Symlink(target, directory+"/auth.json")
}

// readSmall reads a plain file. An agent could have left a pipe, or a link to
// something else, in its place.
func readSmall(path string) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("not a file")
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	return io.ReadAll(io.LimitReader(file, 1<<20))
}

// secrets are the parts of a sign-in worth stealing, for keeping them out of
// what a run answers. They are read before and after it, since the program may
// have renewed them, and are held no longer.
func (sign SignIn) secrets(plan launchPlan) []string {
	if plan.SignInToken != "" {
		return []string{string(plan.SignInToken)}
	}
	if plan.SignInFile == "" {
		return nil
	}
	path := plan.SignInFile
	if plan.Agent == ClaudeCode {
		path = filepath.Join(path, claudeCredentials)
	}
	raw, err := readSmall(path)
	if err != nil {
		return nil
	}
	var held any
	if json.Unmarshal(raw, &held) != nil {
		return nil
	}
	var found []string
	var walk func(value any)
	walk = func(value any) {
		switch value := value.(type) {
		case string:
			// Long enough to be a token, and not a scope or a plan's name.
			if len(value) >= 20 && !strings.ContainsAny(value, " :/") {
				found = append(found, value)
			}
		case []any:
			for _, item := range value {
				walk(item)
			}
		case map[string]any:
			for _, item := range value {
				walk(item)
			}
		}
	}
	walk(held)
	return found
}

// redact takes secrets out of a result and its error.
func redact(result Result, failure error, secrets []string) (Result, error) {
	if len(secrets) == 0 {
		return result, failure
	}
	pairs := make([]string, 0, len(secrets)*2)
	for _, secret := range secrets {
		pairs = append(pairs, secret, "[redacted]")
	}
	clean := strings.NewReplacer(pairs...)
	result.Text = clean.Replace(result.Text)
	if len(result.Structured) > 0 {
		result.Structured = json.RawMessage(clean.Replace(string(result.Structured)))
	}
	for index := range result.ChangedFiles {
		result.ChangedFiles[index].Path = clean.Replace(result.ChangedFiles[index].Path)
	}
	if failure != nil {
		failure = &Error{Code: CodeOf(failure), Message: clean.Replace(failure.Error())}
	}
	return result, failure
}

// OnePerson keeps a server's sign-ins to a workspace of one person. users counts
// the people who can sign in to a workspace; one with no accounts at all counts
// none, and is whoever reaches the server.
type OnePerson struct {
	Runner
	users func(ctx context.Context, tenant string) (int, error)
}

// NewOnePerson puts the rule in front of a runner.
func NewOnePerson(runner Runner, users func(ctx context.Context, tenant string) (int, error)) *OnePerson {
	return &OnePerson{Runner: runner, users: users}
}

// Run implements Runner.
func (rule *OnePerson) Run(ctx context.Context, request Request, progress Progress) (Result, error) {
	if request.Provider.Kind.SignsIn() {
		count, err := rule.users(ctx, request.Tenant)
		if err != nil {
			return Result{}, failf(CodeUnavailable, "who uses this workspace could not be looked up, so its subscription is not used")
		}
		if count > 1 {
			return Result{}, failf(CodeRefused, "a subscription is one person's, and %d people can sign in to this workspace; choose an API key", count)
		}
	}
	return rule.Runner.Run(ctx, request, progress)
}

// makeSignInRoot makes the directory the owner signs in to, and refuses one that
// holds their everyday sign-in: a run tidies it.
func makeSignInRoot(path string) (string, error) {
	if strings.TrimSpace(path) == "" {
		return "", errors.New("codingagent.login_root must name a folder")
	}
	path = resolve(path)
	if home, err := os.UserHomeDir(); err == nil && overlaps(filepath.Join(path, "claude"), filepath.Join(home, ".claude")) {
		return "", errors.New("codingagent.login_root holds your own ~/.claude; sign in to a folder of its own")
	}
	for _, name := range []string{"claude", "opencode"} {
		if err := os.MkdirAll(filepath.Join(path, name), 0o700); err != nil {
			return "", err
		}
	}
	return path, nil
}

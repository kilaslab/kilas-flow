package codingagent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"
)

// Agent names a coding agent this package can run.
type Agent string

// The agents, as a workflow document stores them.
const (
	ClaudeCode Agent = "claudeCode"
	OpenCode   Agent = "openCode"
)

// Agents is every agent, in the order a list shows them.
func Agents() []Agent { return []Agent{ClaudeCode, OpenCode} }

// Label is the agent's own name, for a message.
func (agent Agent) Label() string {
	switch agent {
	case ClaudeCode:
		return "Claude Code"
	case OpenCode:
		return "OpenCode"
	}
	return string(agent)
}

// Permission is what a run lets the agent do. Each level holds the one before.
type Permission string

const (
	// PermissionReadOnly reads and searches the folder.
	PermissionReadOnly Permission = "readOnly"
	// PermissionEdit also creates and changes files in the folder.
	PermissionEdit Permission = "edit"
	// PermissionCommands also runs the commands the node lists.
	PermissionCommands Permission = "commands"
	// PermissionFull also runs any command.
	PermissionFull Permission = "full"
)

// Permissions is every level, from the narrowest to the widest.
func Permissions() []Permission {
	return []Permission{PermissionReadOnly, PermissionEdit, PermissionCommands, PermissionFull}
}

func (permission Permission) rank() int {
	for index, known := range Permissions() {
		if permission == known {
			return index
		}
	}
	return -1
}

// Valid reports whether the level is one of Permissions.
func (permission Permission) Valid() bool { return permission.rank() >= 0 }

// Within reports whether the level asks for no more than ceiling. A level
// nobody knows is within nothing, and nothing is within one.
func (permission Permission) Within(ceiling Permission) bool {
	return permission.Valid() && ceiling.Valid() && permission.rank() <= ceiling.rank()
}

// runsCommands reports whether the agent has a shell at this level.
func (permission Permission) runsCommands() bool {
	return permission == PermissionCommands || permission == PermissionFull
}

// ProviderKind is whose API the run's model calls speak to.
type ProviderKind string

const (
	ProviderAnthropic  ProviderKind = "anthropic"
	ProviderOpenAI     ProviderKind = "openai"
	ProviderOpenRouter ProviderKind = "openrouter"
	// ProviderOpenAICompatible is an endpoint that speaks OpenAI's chat
	// completions, such as a gateway or a local model server.
	ProviderOpenAICompatible ProviderKind = "openaiCompatible"
)

// Secret is a value that is sent to a runner and never printed.
type Secret string

// String keeps the value out of a formatted message.
func (Secret) String() string { return "[redacted]" }

// GoString keeps the value out of %#v.
func (Secret) GoString() string { return "[redacted]" }

// Provider is where a run's model calls go and the key they are signed with.
type Provider struct {
	Kind ProviderKind `json:"kind"`
	// BaseURL is the address the provider's own paths are joined to:
	// https://api.anthropic.com, or https://api.openai.com/v1.
	BaseURL string `json:"baseUrl"`
	APIKey  Secret `json:"apiKey"`
}

// Repository is cloned into the run's folder when the folder is empty.
type Repository struct {
	URL    string `json:"url"`
	Branch string `json:"branch,omitempty"`
}

// Limits bound one run. Zero asks for the operator's own ceiling; a run can ask
// for less than a ceiling and never for more.
type Limits struct {
	MaxTurns     int           `json:"maxTurns,omitempty"`
	MaxBudgetUSD float64       `json:"maxBudgetUsd,omitempty"`
	Timeout      time.Duration `json:"timeout,omitempty"`
}

// Request is one run.
type Request struct {
	Tenant string `json:"tenant"`
	// RunKey names this attempt at the work: the execution, the node and the
	// item. A key whose run never ended, because the process holding it died,
	// is refused once, so a recovered execution does not set a second agent on
	// a folder the first left half changed. Empty keeps no such record.
	RunKey       string      `json:"runKey,omitempty"`
	Agent        Agent       `json:"agent"`
	Model        string      `json:"model,omitempty"`
	Prompt       string      `json:"prompt"`
	Instructions string      `json:"instructions,omitempty"`
	Folder       string      `json:"folder"`
	Repository   *Repository `json:"repository,omitempty"`
	Permission   Permission  `json:"permission"`
	Commands     []string    `json:"commands,omitempty"`
	// SessionID continues the conversation an earlier Result named.
	SessionID string `json:"sessionId,omitempty"`
	// Conversation goes on with what a memory node holds, in place of a
	// session.
	Conversation *Conversation   `json:"conversation,omitempty"`
	OutputSchema json.RawMessage `json:"outputSchema,omitempty"`
	// OutputRetries is how many times an answer that does not fit OutputSchema
	// is asked for again.
	OutputRetries int `json:"outputRetries,omitempty"`
	// Tools are the workflow's own, and CallTool runs one.
	Tools    []Tool     `json:"tools,omitempty"`
	CallTool ToolCaller `json:"-"`
	Skills   []Skill    `json:"skills,omitempty"`
	// Nested says another run is waiting for this one, through a tool of its
	// own. It then needs no place among those that may run at once: it would
	// wait for the one the other holds.
	Nested   bool     `json:"nested,omitempty"`
	Limits   Limits   `json:"limits"`
	Provider Provider `json:"provider"`
}

// Usage counts a run's tokens, as the agent reported them.
type Usage struct {
	InputTokens      int64 `json:"inputTokens"`
	OutputTokens     int64 `json:"outputTokens"`
	CacheReadTokens  int64 `json:"cacheReadTokens"`
	CacheWriteTokens int64 `json:"cacheWriteTokens"`
}

// FileChange is one file the run left different.
type FileChange struct {
	Path   string `json:"path"`
	Change string `json:"change"` // added, modified or deleted
}

// Result is what a finished run answers.
type Result struct {
	Text       string          `json:"text"`
	Structured json.RawMessage `json:"structured,omitempty"`
	SessionID  string          `json:"sessionId"`
	Model      string          `json:"model,omitempty"`
	Turns      int             `json:"turns"`
	Usage      Usage           `json:"usage"`
	// CostUSD is the agent's own estimate at list prices. Nil when the agent
	// does not know the model's price.
	CostUSD               *float64     `json:"costUsd"`
	DurationMS            int64        `json:"durationMs"`
	ChangedFiles          []FileChange `json:"changedFiles"`
	ChangedFilesTruncated bool         `json:"changedFilesTruncated,omitempty"`
	// Denied names the tools the agent asked for and was refused.
	Denied []string `json:"denied,omitempty"`
	// Notes are what the reader of a run should know about how it was set up.
	Notes []string `json:"notes,omitempty"`
	// Replayed says the run is an earlier one, whose step was started again.
	Replayed bool `json:"replayed,omitempty"`
}

// Progress receives one short line for each thing the agent does.
type Progress func(line string)

func (progress Progress) emit(format string, args ...any) {
	if progress != nil {
		progress(clip(fmt.Sprintf(format, args...), 400))
	}
}

// without is the same, for a run that holds secrets.
func (progress Progress) without(secrets []string) Progress {
	if progress == nil {
		return nil
	}
	return func(line string) {
		for _, secret := range secrets {
			line = strings.ReplaceAll(line, secret, "[redacted]")
		}
		progress(line)
	}
}

// Info is what a runner can do now.
type Info struct {
	// Agents maps each agent to why it cannot run, empty when it can.
	Agents        map[Agent]string `json:"agents"`
	MaxPermission Permission       `json:"maxPermission"`
	Confinement   string           `json:"confinement"`
}

// Runner runs coding agents.
type Runner interface {
	Run(ctx context.Context, request Request, progress Progress) (Result, error)
	Info(ctx context.Context) (Info, error)
	// PurgeTenant deletes a tenant's folders and sessions.
	PurgeTenant(ctx context.Context, tenant string) error
}

// Code says what kind of failure an Error is.
type Code string

const (
	CodeRefused     Code = "refused"
	CodeUnavailable Code = "unavailable"
	CodeInterrupted Code = "interrupted"
	CodeTimeout     Code = "timeout"
	CodeCancelled   Code = "cancelled"
	CodeMaxTurns    Code = "max_turns"
	CodeMaxBudget   Code = "max_budget"
	CodeOutputLimit Code = "output_limit"
	CodeProvider    Code = "provider"
	CodeAgent       Code = "agent"
	CodeAnswer      Code = "answer"
)

// Error is a run that did not finish. Its message is written for whoever reads
// the node's error, and holds no secret.
type Error struct {
	Code    Code   `json:"code"`
	Message string `json:"message"`
}

func (err *Error) Error() string { return err.Message }

func failf(code Code, format string, args ...any) *Error {
	return &Error{Code: code, Message: fmt.Sprintf(format, args...)}
}

// CodeOf is an error's code, or empty when it is not an *Error.
func CodeOf(err error) Code {
	var failure *Error
	if errors.As(err, &failure) {
		return failure.Code
	}
	return ""
}

const (
	maxPromptBytes = 1 << 20
	maxSchemaBytes = 64 << 10
	maxCommands    = 50

	maxOutputRetries = 10
)

var (
	// A model name reaches an argument vector, never a shell; the pattern
	// keeps it from being read as a flag.
	modelPattern   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/@\[\]-]{0,199}$`)
	branchPattern  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/-]{0,199}$`)
	segmentPattern = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._-]{0,99}$`)
	// commandPattern leaves out everything a shell or either agent's rule
	// syntax gives a meaning: quotes, brackets, commas, redirections, `$`, `&`,
	// `;` and `|`. A `*` may only be the last word.
	commandPattern = regexp.MustCompile(`^[A-Za-z0-9._/][A-Za-z0-9._/:=@+-]*( [A-Za-z0-9._/:=@+-]+)*( \*)?$`)
	sessionPattern = regexp.MustCompile(`^cas_[0-9a-f]{32}$`)
)

// CheckFolder says why a folder name cannot be used, or nil.
func CheckFolder(folder string) error {
	segments := strings.Split(folder, "/")
	if folder == "" || len(segments) > 10 {
		return errors.New("the folder must be a relative path such as my-repo or team/my-repo")
	}
	for _, segment := range segments {
		if !segmentPattern.MatchString(segment) {
			return fmt.Errorf("the folder %q must be a relative path whose parts start with a letter, a digit or _ and hold only letters, digits, dots, - and _", clip(folder, 120))
		}
	}
	return nil
}

// CheckCommand says why a command cannot be allowed, or nil.
func CheckCommand(command string) error {
	if !commandPattern.MatchString(command) || len(command) > 200 {
		return fmt.Errorf("the allowed command %q must be a plain command such as `npm test` or `go test *`: no quotes, pipes, redirections or variables, and * only as the last word", clip(command, 120))
	}
	return nil
}

// CheckModel says why a model name cannot be used, or nil. Empty is the
// agent's own default.
func CheckModel(model string) error {
	if model != "" && !modelPattern.MatchString(model) {
		return fmt.Errorf("the model %q is not a model name", clip(model, 120))
	}
	return nil
}

// CheckRepository says why a repository cannot be cloned, or nil.
func CheckRepository(repository Repository) error {
	target, err := url.Parse(repository.URL)
	if err != nil || target.Scheme != "https" || target.Hostname() == "" || target.User != nil ||
		target.RawQuery != "" || target.Fragment != "" || (target.Port() != "" && target.Port() != "443") {
		return errors.New("the repository must be a plain https:// address with no user, password, query or port")
	}
	if repository.Branch != "" && (!branchPattern.MatchString(repository.Branch) || strings.Contains(repository.Branch, "..")) {
		return fmt.Errorf("the branch %q is not a branch name", clip(repository.Branch, 120))
	}
	return nil
}

// Check says why a request can never run, whatever the deployment allows.
func (request Request) Check() error {
	switch request.Agent {
	case ClaudeCode, OpenCode:
	default:
		return failf(CodeRefused, "the agent %q is not one this server knows", clip(string(request.Agent), 60))
	}
	if strings.TrimSpace(request.Prompt) == "" {
		return failf(CodeRefused, "the prompt is empty")
	}
	if len(request.Prompt)+len(request.Instructions) > maxPromptBytes {
		return failf(CodeRefused, "the prompt is larger than %d KiB; put the material in a file in the folder and name it", maxPromptBytes>>10)
	}
	if strings.ContainsRune(request.Prompt, 0) || strings.ContainsRune(request.Instructions, 0) {
		return failf(CodeRefused, "the prompt holds a NUL character")
	}
	if !request.Permission.Valid() {
		return failf(CodeRefused, "the permission %q is not one this server knows", clip(string(request.Permission), 60))
	}
	if err := CheckFolder(request.Folder); err != nil {
		return failf(CodeRefused, "%s", err)
	}
	if err := CheckModel(request.Model); err != nil {
		return failf(CodeRefused, "%s", err)
	}
	if request.Permission == PermissionCommands && len(request.Commands) == 0 {
		return failf(CodeRefused, "list at least one allowed command, or choose a permission without commands")
	}
	if len(request.Commands) > maxCommands {
		return failf(CodeRefused, "at most %d allowed commands can be listed", maxCommands)
	}
	for _, command := range request.Commands {
		if err := CheckCommand(command); err != nil {
			return failf(CodeRefused, "%s", err)
		}
	}
	if request.Repository != nil {
		if err := CheckRepository(*request.Repository); err != nil {
			return failf(CodeRefused, "%s", err)
		}
	}
	if request.SessionID != "" && !sessionPattern.MatchString(request.SessionID) {
		return failf(CodeRefused, "the session to continue is not one a Coding Agent node returned")
	}
	if len(request.OutputSchema) > 0 {
		var schema map[string]any
		if len(request.OutputSchema) > maxSchemaBytes || json.Unmarshal(request.OutputSchema, &schema) != nil {
			return failf(CodeRefused, "the output schema must be a JSON Schema object of at most %d KiB", maxSchemaBytes>>10)
		}
	}
	if request.OutputRetries < 0 || request.OutputRetries > maxOutputRetries {
		return failf(CodeRefused, "an answer can be asked for again at most %d times", maxOutputRetries)
	}
	for _, check := range []func() error{request.checkConversation, request.checkTools, request.checkSkills} {
		if err := check(); err != nil {
			return err
		}
	}
	if request.Limits.MaxTurns < 0 || request.Limits.MaxBudgetUSD < 0 || request.Limits.Timeout < 0 {
		return failf(CodeRefused, "a limit cannot be negative")
	}
	return request.checkProvider()
}

func (request Request) checkProvider() error {
	if request.Provider.Kind.SignsIn() {
		known := signIns[request.Provider.Kind]
		if known.agent != request.Agent {
			return failf(CodeRefused, "%s cannot use a %s subscription", request.Agent.Label(), known.label)
		}
		if request.Provider.APIKey != "" || request.Provider.BaseURL != "" {
			return failf(CodeRefused, "a run uses a subscription or an API key, and not both")
		}
		if request.Agent == OpenCode && request.Model == "" {
			return failf(CodeRefused, "OpenCode needs a model name")
		}
		return nil
	}
	switch request.Provider.Kind {
	case ProviderAnthropic:
	case ProviderOpenAI, ProviderOpenRouter, ProviderOpenAICompatible:
		if request.Agent == ClaudeCode {
			return failf(CodeRefused, "Claude Code needs an Anthropic API key")
		}
	default:
		return failf(CodeRefused, "the provider %q is not one this server knows", clip(string(request.Provider.Kind), 60))
	}
	if request.Agent == OpenCode && request.Model == "" {
		return failf(CodeRefused, "OpenCode needs a model name")
	}
	if strings.TrimSpace(string(request.Provider.APIKey)) == "" {
		return failf(CodeRefused, "the credential holds no API key")
	}
	if strings.ContainsAny(string(request.Provider.APIKey), "\r\n\x00") {
		return failf(CodeRefused, "the API key holds a line break")
	}
	target, err := url.Parse(request.Provider.BaseURL)
	if err != nil || (target.Scheme != "https" && target.Scheme != "http") || target.Hostname() == "" ||
		target.User != nil || target.RawQuery != "" || target.Fragment != "" {
		return failf(CodeRefused, "the provider's base URL is not a plain http or https address")
	}
	return nil
}

// clip shortens text to at most limit bytes, on a character boundary, and drops
// control characters other than a line break's worth of space.
func clip(text string, limit int) string {
	text = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return ' '
		}
		return r
	}, strings.ToValidUTF8(text, "�"))
	if len(text) <= limit {
		return text
	}
	cut := limit
	for cut > 0 && text[cut]&0xC0 == 0x80 {
		cut--
	}
	return text[:cut] + "…"
}

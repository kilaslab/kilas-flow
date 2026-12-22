package codingagent

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
)

// openCodeDriver runs `opencode run`.
//
// Its configuration is given whole in one variable, and the folder's own
// opencode.json, plugins and skills are switched off, so a cloned repository
// cannot add a plugin, which is code, or widen the rules. --auto, which allows
// what no rule denies, is never passed.
type openCodeDriver struct{}

// openCodeConfiguration are the names OpenCode loads configuration and plugins
// from in a folder and the folders above it.
var openCodeConfiguration = []string{".opencode", "opencode.json", "opencode.jsonc"}

// ownConfiguration names the first of openCodeConfiguration between a folder and
// root, or nothing. OpenCode 1.19 runs the plugins it finds there whatever
// --pure and OPENCODE_DISABLE_PROJECT_CONFIG say, and a plugin is a program: a
// run that may not use commands would run one as it starts.
func ownConfiguration(folder, root string) string {
	for directory := folder; directory == root || within(directory, root); directory = filepath.Dir(directory) {
		for _, name := range openCodeConfiguration {
			if _, err := os.Lstat(filepath.Join(directory, name)); err == nil {
				return name
			}
		}
	}
	return ""
}

// openCodeProviderID is how the configuration names an endpoint OpenCode does
// not know.
const openCodeProviderID = "endpoint"

func (openCodeDriver) command(plan launchPlan) (command, error) {
	// Everything is denied, then what the level allows is allowed again: the
	// last rule that matches wins, and OpenCode keeps the order of the keys.
	rules := []rule{{"*", "deny"}, {"read", "allow"}, {"glob", "allow"}, {"grep", "allow"}, {"list", "allow"}}
	if plan.Permission != PermissionReadOnly {
		rules = append(rules, rule{"edit", "allow"})
	}
	switch plan.Permission {
	case PermissionCommands:
		commands := []rule{{"*", "deny"}}
		for _, pattern := range plan.Commands {
			commands = append(commands, rule{pattern, "allow"})
		}
		rules = append(rules, rule{"bash", ordered(commands)})
	case PermissionFull:
		rules = append(rules, rule{"bash", "allow"})
	}
	for _, tool := range plan.Tools {
		rules = append(rules, rule{toolServerName + "_" + tool.Name, "allow"})
	}
	if len(plan.SkillSet.Names) == 0 {
		rules = append(rules, rule{"external_directory", "deny"})
	} else {
		skills := []rule{{"*", "deny"}}
		for _, name := range plan.SkillSet.Names {
			skills = append(skills, rule{name, "allow"})
		}
		rules = append(rules, rule{"skill", ordered(skills)},
			rule{"external_directory", ordered{{"*", "deny"}, {plan.SkillSet.folder() + "/*", "allow"}}})
	}

	providerID, provider := openCodeProvider(plan)
	configuration := map[string]any{
		"share": "disabled", "autoupdate": false, "snapshot": false,
		"enabled_providers": []string{providerID},
		"permission":        ordered(rules),
	}
	if !plan.Provider.Kind.SignsIn() {
		provider["options"] = map[string]any{"baseURL": plan.ModelURL + "/v1", "apiKey": plan.Token}
		// Named here too, so a model newer than the installed OpenCode still
		// runs. A subscription has its own list of models.
		provider["models"] = map[string]any{plan.Model: map[string]any{}}
		configuration["provider"] = map[string]any{providerID: provider}
	}
	if plan.ToolsURL != "" {
		configuration["mcp"] = map[string]any{toolServerName: map[string]any{
			"type": "remote", "url": plan.ToolsURL, "enabled": true, "oauth": false, "timeout": plan.Limits.Timeout.Milliseconds(),
			"headers": map[string]string{"Authorization": "Bearer " + plan.ToolsToken},
		}}
	}
	if len(plan.SkillSet.Names) > 0 {
		configuration["skills"] = map[string]any{"paths": []string{plan.SkillSet.folder()}}
	}
	if plan.Instructions != "" {
		file := filepath.Join(plan.Temp, "instructions.md")
		if err := os.WriteFile(file, []byte(plan.Instructions), 0o600); err != nil {
			return command{}, err
		}
		configuration["instructions"] = []string{file}
	}
	encoded, err := json.Marshal(configuration)
	if err != nil {
		return command{}, err
	}
	args := []string{"run", "--pure", "--format", "json", "--model", providerID + "/" + plan.Model, "--title", "KilasFlow"}
	if plan.Resume {
		args = append(args, "--session", plan.NativeSession)
	}
	env := []string{
		"OPENCODE_CONFIG_CONTENT=" + string(encoded),
		"OPENCODE_DISABLE_PROJECT_CONFIG=1", "OPENCODE_DISABLE_AUTOUPDATE=1", "OPENCODE_DISABLE_MODELS_FETCH=1",
		"OPENCODE_DISABLE_LSP_DOWNLOAD=1", "OPENCODE_DISABLE_CLAUDE_CODE=1", "OPENCODE_DISABLE_EXTERNAL_SKILLS=1",
	}
	if !plan.Provider.Kind.SignsIn() {
		// OpenCode's own plugins are what its subscriptions work through.
		env = append(env, "OPENCODE_DISABLE_DEFAULT_PLUGINS=1")
	}
	prompt := plan.Prompt
	if plan.Shape != nil {
		prompt += "\n\n" + plan.Shape.instructions()
	}
	return command{Path: plan.Program, Args: args, Dir: plan.Folder, Stdin: prompt, Env: env}, nil
}

func openCodeProvider(plan launchPlan) (id string, settings map[string]any) {
	if known, signsIn := signIns[plan.Provider.Kind]; signsIn {
		return known.native, map[string]any{}
	}
	switch plan.Provider.Kind {
	case ProviderAnthropic, ProviderOpenAI, ProviderOpenRouter:
		return string(plan.Provider.Kind), map[string]any{}
	}
	return openCodeProviderID, map[string]any{"npm": "@ai-sdk/openai-compatible", "name": "Endpoint"}
}

// rule is one permission: a tool or pattern, and what it gets.
type rule struct {
	Key   string
	Value any
}

// ordered writes rules as a JSON object in the order they are given, which a Go
// map would not keep.
type ordered []rule

// MarshalJSON implements json.Marshaler.
func (rules ordered) MarshalJSON() ([]byte, error) {
	var out strings.Builder
	out.WriteByte('{')
	for index, entry := range rules {
		if index > 0 {
			out.WriteByte(',')
		}
		key, err := json.Marshal(entry.Key)
		if err != nil {
			return nil, err
		}
		value, err := json.Marshal(entry.Value)
		if err != nil {
			return nil, err
		}
		out.Write(key)
		out.WriteByte(':')
		out.Write(value)
	}
	out.WriteByte('}')
	return []byte(out.String()), nil
}

func (openCodeDriver) reader(plan launchPlan, progress Progress) reader {
	return &openCodeReader{plan: plan, progress: progress}
}

type openCodeLine struct {
	Type      string `json:"type"`
	SessionID string `json:"sessionID"`
	Part      struct {
		Text  string `json:"text"`
		Tool  string `json:"tool"`
		State struct {
			Status string         `json:"status"`
			Error  string         `json:"error"`
			Input  map[string]any `json:"input"`
		} `json:"state"`
		Reason string `json:"reason"`
		Tokens struct {
			Input     int64 `json:"input"`
			Output    int64 `json:"output"`
			Reasoning int64 `json:"reasoning"`
			Cache     struct {
				Read  int64 `json:"read"`
				Write int64 `json:"write"`
			} `json:"cache"`
		} `json:"tokens"`
		Cost float64 `json:"cost"`
	} `json:"part"`
	Error struct {
		Name string `json:"name"`
		Data struct {
			Message    string `json:"message"`
			StatusCode int    `json:"statusCode"`
		} `json:"data"`
	} `json:"error"`
}

type openCodeReader struct {
	plan     launchPlan
	progress Progress
	session  string
	text     []string
	turns    int
	usage    Usage
	cost     float64
	reason   string
	denied   []string
	failure  *Error
}

func (reader *openCodeReader) line(raw []byte) error {
	var line openCodeLine
	if !decodeLine(raw, &line) {
		return nil
	}
	if line.SessionID != "" {
		reader.session = line.SessionID
	}
	switch line.Type {
	case "step_start":
		if reader.turns == 0 {
			reader.progress.emit("OpenCode started with %s", reader.plan.Model)
		}
		// Only the text of the last turn is the answer, as Claude Code's is.
		reader.text = nil
		reader.turns++
		if reader.turns > reader.plan.Limits.MaxTurns {
			return failf(CodeMaxTurns, "OpenCode reached the limit of %d turns before it finished", reader.plan.Limits.MaxTurns)
		}
	case "text":
		if text := strings.TrimSpace(line.Part.Text); text != "" {
			reader.text = append(reader.text, text)
			reader.progress.emit("%s", text)
		}
	case "tool_use":
		if line.Part.State.Status == "error" && strings.Contains(line.Part.State.Error, "rule which prevents") {
			reader.denied = addDenied(reader.denied, line.Part.Tool)
			reader.progress.emit("Refused: %s", describeTool(line.Part.Tool, line.Part.State.Input))
			return nil
		}
		reader.progress.emit("%s", describeTool(line.Part.Tool, line.Part.State.Input))
	case "step_finish":
		tokens := line.Part.Tokens
		reader.usage.InputTokens += tokens.Input
		reader.usage.OutputTokens += tokens.Output + tokens.Reasoning
		reader.usage.CacheReadTokens += tokens.Cache.Read
		reader.usage.CacheWriteTokens += tokens.Cache.Write
		reader.cost += line.Part.Cost
		reader.reason = line.Part.Reason
		if limit := reader.plan.Limits.MaxBudgetUSD; limit > 0 && reader.cost >= limit && line.Part.Reason != "stop" {
			return failf(CodeMaxBudget, "OpenCode reached the cost limit of $%.2f before it finished", limit)
		}
	case "error":
		if status := line.Error.Data.StatusCode; status != 0 {
			reader.failure = providerFailure(status, line.Error.Data.Message)
		} else {
			reader.failure = failf(CodeAgent, "OpenCode failed%s", saying(line.Error.Data.Message))
		}
	}
	return nil
}

func (reader *openCodeReader) finish(ended exit, stderr string) (outcome, error) {
	made := outcome{
		Result: Result{
			Text: strings.Join(reader.text, "\n\n"), Model: reader.plan.Model, Turns: reader.turns, Usage: reader.usage,
			Denied: reader.denied,
		},
		NativeSession: reader.session,
	}
	// OpenCode reports zero for a model whose price it does not know, and tokens
	// that cost nothing are no answer to what a run cost.
	if reader.cost > 0 {
		made.CostUSD = &reader.cost
	}
	switch {
	case reader.failure != nil:
		return made, reader.failure
	case ended.Code != 0 || ended.Signal != "" || reader.turns == 0:
		return made, failf(CodeAgent, "OpenCode ended (%s) without finishing%s", describeExit(ended), saying(stderr))
	}
	return made, nil
}

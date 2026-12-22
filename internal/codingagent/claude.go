package codingagent

import (
	"encoding/json"
	"strconv"
	"strings"
)

// claudeDriver runs Claude Code in its print mode.
//
// --restricted leaves out every settings file but an administrator's, keeps the
// file tools inside the folder and refuses the bypass mode; --safe-mode leaves
// out hooks, plugins, skills, MCP servers and CLAUDE.md, so a cloned repository
// cannot configure the agent that reads it; --permission-prompts none denies
// whatever would have asked a person. --bare is not used, though it is Claude
// Code's own suggestion for scripts, because it takes the Write, Glob and Grep
// tools away.
type claudeDriver struct{}

func (claudeDriver) command(plan launchPlan) (command, error) {
	tools := []string{"Read", "Glob", "Grep"}
	mode := "dontAsk"
	var allowed []string
	if plan.Permission != PermissionReadOnly {
		tools = append(tools, "Edit", "Write")
		mode = "acceptEdits"
	}
	switch plan.Permission {
	case PermissionCommands:
		tools = append(tools, "Bash")
		for _, pattern := range plan.Commands {
			allowed = append(allowed, "Bash("+pattern+")")
		}
	case PermissionFull:
		tools = append(tools, "Bash")
		allowed = append(allowed, "Bash")
	}
	args := []string{
		"--print", "--output-format", "stream-json", "--verbose",
		"--restricted", "--safe-mode", "--strict-mcp-config", "--disable-slash-commands", "--setting-sources=",
		"--permission-prompts", "none", "--permission-mode", mode,
		"--tools=" + strings.Join(tools, ","),
		"--max-turns", strconv.Itoa(plan.Limits.MaxTurns),
	}
	if len(allowed) > 0 {
		args = append(args, "--allowedTools="+strings.Join(allowed, ","))
	}
	if plan.Limits.MaxBudgetUSD > 0 {
		args = append(args, "--max-budget-usd", strconv.FormatFloat(plan.Limits.MaxBudgetUSD, 'f', -1, 64))
	}
	if plan.Model != "" {
		args = append(args, "--model", plan.Model)
	}
	if plan.Instructions != "" {
		args = append(args, "--append-system-prompt="+plan.Instructions)
	}
	if len(plan.OutputSchema) > 0 {
		args = append(args, "--json-schema="+string(plan.OutputSchema))
	}
	if plan.Resume {
		args = append(args, "--resume", plan.NativeSession)
	} else {
		args = append(args, "--session-id", plan.NativeSession)
	}
	prompt := plan.Prompt
	if strings.HasPrefix(strings.TrimSpace(prompt), "/") {
		// Claude Code reads a prompt that starts with a slash as one of its own
		// commands and answers that it has none, spending the run on nothing.
		prompt = "Task: " + strings.TrimSpace(prompt)
	}
	env := []string{
		"CLAUDE_CODE_TMPDIR=" + plan.Temp,
		"CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1", "DISABLE_AUTOUPDATER=1",
	}
	switch {
	case plan.SignInToken != "":
		env = append(env, "CLAUDE_CODE_OAUTH_TOKEN="+string(plan.SignInToken))
	case plan.SignInFile != "":
		// Where the sign-in alone is kept, apart from this conversation's own
		// directory. Claude Code renews it by writing a new file over the old.
		env = append(env, "CLAUDE_SECURESTORAGE_CONFIG_DIR="+plan.SignInFile)
	default:
		env = append(env, "ANTHROPIC_BASE_URL="+plan.ModelURL, "ANTHROPIC_API_KEY="+plan.Token)
	}
	if plan.Provider.Kind.SignsIn() {
		// The account's own connectors, a mailbox among them, are not the run's.
		env = append(env, "ENABLE_CLAUDEAI_MCP_SERVERS=false")
	}
	return command{Path: plan.Program, Args: args, Dir: plan.Folder, Stdin: prompt, Env: env}, nil
}

func (claudeDriver) reader(_ launchPlan, progress Progress) reader {
	return &claudeReader{progress: progress}
}

type claudeUsage struct {
	Input      int64 `json:"input_tokens"`
	Output     int64 `json:"output_tokens"`
	CacheRead  int64 `json:"cache_read_input_tokens"`
	CacheWrite int64 `json:"cache_creation_input_tokens"`
}

type claudeLine struct {
	Type      string `json:"type"`
	Subtype   string `json:"subtype"`
	SessionID string `json:"session_id"`
	Model     string `json:"model"`
	ToolName  string `json:"tool_name"`
	// ErrorStatus is what the provider answered a call that is tried again.
	ErrorStatus int `json:"error_status"`
	Message     struct {
		Content json.RawMessage `json:"content"`
	} `json:"message"`

	IsError          bool            `json:"is_error"`
	Result           string          `json:"result"`
	StructuredOutput json.RawMessage `json:"structured_output"`
	NumTurns         int             `json:"num_turns"`
	TotalCost        *float64        `json:"total_cost_usd"`
	Usage            claudeUsage     `json:"usage"`
	APIErrorStatus   int             `json:"api_error_status"`
	Errors           []string        `json:"errors"`
	Denials          []struct {
		ToolName string `json:"tool_name"`
	} `json:"permission_denials"`
	ModelUsage map[string]json.RawMessage `json:"modelUsage"`
}

type claudeReader struct {
	progress Progress
	model    string
	session  string
	denied   []string
	result   *claudeLine
}

func (reader *claudeReader) line(raw []byte) error {
	var line claudeLine
	if !decodeLine(raw, &line) {
		return nil
	}
	switch {
	case line.Type == "system" && line.Subtype == "init":
		reader.model, reader.session = line.Model, line.SessionID
		reader.progress.emit("Claude Code started with %s", line.Model)
	case line.Type == "system" && line.Subtype == "permission_denied":
		reader.denied = addDenied(reader.denied, line.ToolName)
		reader.progress.emit("Refused: %s", line.ToolName)
	case line.Type == "system" && line.Subtype == "api_retry":
		switch line.ErrorStatus {
		case 401, 403, 404:
			// Claude Code tries even these again, for minutes; the answer will
			// not change.
			return providerFailure(line.ErrorStatus, "")
		}
		reader.progress.emit("The model provider did not answer (HTTP %d); trying again", line.ErrorStatus)
	case line.Type == "assistant":
		var content []struct {
			Type  string         `json:"type"`
			Text  string         `json:"text"`
			Name  string         `json:"name"`
			Input map[string]any `json:"input"`
		}
		if json.Unmarshal(line.Message.Content, &content) != nil {
			return nil
		}
		for _, block := range content {
			switch {
			case block.Type == "tool_use":
				reader.progress.emit("%s", describeTool(block.Name, block.Input))
			case block.Type == "text" && strings.TrimSpace(block.Text) != "":
				reader.progress.emit("%s", block.Text)
			}
		}
	case line.Type == "result":
		reader.result = &line
	}
	return nil
}

func (reader *claudeReader) finish(ended exit, stderr string) (outcome, error) {
	last := reader.result
	if last == nil {
		return outcome{Result: Result{Model: reader.model, Denied: reader.denied}, NativeSession: reader.session},
			failf(CodeAgent, "Claude Code ended (%s) without a result%s", describeExit(ended), saying(stderr))
	}
	for _, denial := range last.Denials {
		reader.denied = addDenied(reader.denied, denial.ToolName)
	}
	made := outcome{
		Result: Result{
			Text: last.Result, Structured: last.StructuredOutput, Model: reader.model, Turns: last.NumTurns,
			Denied: reader.denied,
			Usage: Usage{InputTokens: last.Usage.Input, OutputTokens: last.Usage.Output,
				CacheReadTokens: last.Usage.CacheRead, CacheWriteTokens: last.Usage.CacheWrite},
		},
		NativeSession: last.SessionID,
		TotalCost:     last.TotalCost,
	}
	if string(made.Structured) == "null" {
		made.Structured = nil
	}
	switch {
	case last.Subtype == "error_max_turns":
		return made, failf(CodeMaxTurns, "Claude Code reached the limit of turns before it finished")
	case last.Subtype == "error_max_budget_usd":
		return made, failf(CodeMaxBudget, "Claude Code reached the cost limit before it finished")
	case last.APIErrorStatus != 0:
		return made, providerFailure(last.APIErrorStatus, last.Result)
	case last.IsError || last.Subtype != "success":
		detail := last.Result
		if detail == "" {
			detail = strings.Join(last.Errors, "; ")
		}
		return made, failf(CodeAgent, "Claude Code failed%s", saying(detail))
	}
	return made, nil
}

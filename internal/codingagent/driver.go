package codingagent

import (
	"encoding/json"
	"strings"
)

// launchPlan is what a driver needs to know to write an agent's command line.
type launchPlan struct {
	Request
	// Program is the agent's executable, with every link resolved.
	Program string
	// Home is the session's own home directory, and Temp the run's scratch.
	Home string
	Temp string
	// Folder is the folder's absolute path.
	Folder string
	// ModelURL is where the run's model proxy listens, and Token what it asks.
	ModelURL string
	Token    string
	// SignInToken or SignInFile is the machine's own sign-in, in a run that uses
	// one: a token, or the path its program keeps it at and renews it in.
	SignInToken Secret
	SignInFile  string
	// EgressURL is the run's web proxy, or empty when nothing but the model
	// proxy is reached.
	EgressURL string
	// ToolsURL and ToolsToken are the run's MCP server, when the workflow gives
	// it tools.
	ToolsURL, ToolsToken string
	// SkillSet is the run's skills, when it has any.
	SkillSet skillSet
	// Shape is what the answer has to fit, or nil.
	Shape *answerShape
	// NativeSession is the agent's own ID for the conversation: the one to
	// continue, or for Claude Code the one to start. Resume says which.
	NativeSession string
	Resume        bool
}

// driver knows one agent's command line and what it prints.
type driver interface {
	// command is the program to run. It writes files, if any, beneath Home or
	// Temp.
	command(plan launchPlan) (command, error)
	// reader follows the agent's output.
	reader(plan launchPlan, progress Progress) reader
}

// reader reads what an agent prints, a line at a time.
type reader interface {
	// line reads one line. An error ends the run.
	line(raw []byte) error
	// finish turns what was read into a result once the agent ended.
	finish(ended exit, stderr string) (outcome, error)
}

// outcome is what a reader made of a run, before the runner adds what it knows
// itself.
type outcome struct {
	Result
	// NativeSession is the agent's own ID for the conversation.
	NativeSession string
	// TotalCost is the conversation's cost so far, where the agent reports that
	// rather than the run's.
	TotalCost *float64
}

func driverFor(agent Agent) driver {
	if agent == OpenCode {
		return openCodeDriver{}
	}
	return claudeDriver{}
}

// baseEnvironment is everything an agent's environment holds besides its own
// settings. Nothing is taken from this process's but where programs are and how
// certificates are found: its configuration, and with it the database's address
// and every key, stays out.
func baseEnvironment(plan launchPlan, inherit func(string) string) []string {
	path := inherit("PATH")
	if path == "" {
		path = "/usr/local/bin:/usr/bin:/bin"
	}
	env := []string{
		"PATH=" + path, "HOME=" + plan.Home, "TMPDIR=" + plan.Temp, "PWD=" + plan.Folder,
		// Only what a conversation is continued from is kept between runs.
		"XDG_DATA_HOME=" + plan.Home + "/.local/share",
		"XDG_CONFIG_HOME=" + plan.Temp + "/config", "XDG_STATE_HOME=" + plan.Temp + "/state", "XDG_CACHE_HOME=" + plan.Temp + "/cache",
		"LANG=C.UTF-8", "TERM=dumb", "NO_COLOR=1", "CI=1", "SHELL=/bin/sh",
		"GIT_TERMINAL_PROMPT=0",
		// The run's own proxy is on the loopback interface and is not to be
		// reached through the other one.
		"NO_PROXY=127.0.0.1,localhost", "no_proxy=127.0.0.1,localhost",
	}
	for _, name := range []string{"SSL_CERT_FILE", "SSL_CERT_DIR", "TZ"} {
		if value := inherit(name); value != "" {
			env = append(env, name+"="+value)
		}
	}
	if plan.EgressURL != "" {
		for _, name := range []string{"HTTPS_PROXY", "https_proxy", "HTTP_PROXY", "http_proxy"} {
			env = append(env, name+"="+plan.EgressURL)
		}
	}
	return env
}

// describeTool is one progress line for a tool call: the tool, and the file,
// command or pattern it was given.
func describeTool(name string, input map[string]any) string {
	for _, key := range []string{"file_path", "filePath", "path", "command", "pattern", "description"} {
		if value, ok := input[key].(string); ok && strings.TrimSpace(value) != "" {
			return name + " " + value
		}
	}
	return name
}

// addDenied notes a refused tool once.
func addDenied(denied []string, tool string) []string {
	if tool == "" || len(denied) >= 50 {
		return denied
	}
	for _, known := range denied {
		if known == tool {
			return denied
		}
	}
	return append(denied, clip(tool, 60))
}

func decodeLine(raw []byte, into any) bool {
	return len(raw) > 0 && raw[0] == '{' && json.Unmarshal(raw, into) == nil
}

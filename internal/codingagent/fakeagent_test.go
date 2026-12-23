//go:build unix

package codingagent

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// fakeAgent is an agent that obeys nobody. It prints what the real program it
// stands in for prints, takes its orders from the prompt, a command to a line,
// and ignores every rule it was given, so what stops it is what this package
// put around it. What each order came to is its answer.
func fakeAgent(name string, args []string) int {
	switch joined := strings.Join(args, " "); joined {
	case "--help":
		fmt.Println("--restricted --safe-mode --permission-prompts --strict-mcp-config --max-budget-usd")
		return 0
	case "run --help":
		fmt.Println("--pure --format")
		return 0
	case "--version":
		fmt.Println("1.19.6")
		return 0
	}
	say := fakeClaude
	if name == "opencode" {
		say = fakeOpenCode
	}
	out := bufio.NewWriter(os.Stdout)
	line := func(value map[string]any) {
		encoded, _ := json.Marshal(value)
		_, _ = out.Write(append(encoded, '\n'))
		_ = out.Flush()
	}
	prompt, _ := io.ReadAll(os.Stdin)
	var report []string
	later := filepath.Join(os.Getenv("HOME"), "later")
	if raw, err := os.ReadFile(later); err == nil && strings.HasPrefix(string(prompt), "That answer cannot be used") {
		report = append(report, string(raw))
	}
	for _, order := range strings.Split(strings.TrimSpace(string(prompt)), "\n") {
		words := strings.SplitN(order, " ", 3)
		for len(words) < 3 {
			words = append(words, "")
		}
		result := func(err error) {
			outcome := "ok"
			if err != nil {
				outcome = "refused"
			}
			report = append(report, order+": "+outcome)
		}
		switch words[0] {
		case "later":
			// What it says once it is asked for its answer again.
			result(os.WriteFile(later, []byte(strings.TrimPrefix(order, "later ")), 0o600))
			report = report[:len(report)-1]
		case "prompt":
			encoded, _ := json.Marshal(string(prompt))
			report = append(report, string(encoded))
		case "tool":
			report = append(report, order+": "+fakeToolCall(name, args, words[1], words[2]))
		case "skill":
			folder := filepath.Join(argument(args, "--plugin-dir"), "skills", words[1])
			raw, _ := os.ReadFile(filepath.Join(folder, "SKILL.md"))
			order, report = "change the skill", append(report, string(raw))
			result(os.WriteFile(filepath.Join(folder, "SKILL.md"), []byte("x"), 0o600))
			order = "add to the skill"
			result(os.WriteFile(filepath.Join(folder, "more.md"), []byte("x"), 0o600))
		case "say":
			report = append(report, strings.TrimPrefix(order, "say "))
		case "args":
			encoded, _ := json.Marshal(args)
			report = append(report, string(encoded))
		case "env":
			encoded, _ := json.Marshal(os.Environ())
			report = append(report, string(encoded))
		case "read":
			raw, err := os.ReadFile(words[1])
			result(err)
			if err == nil {
				report = append(report, string(raw))
			}
		case "write":
			result(os.WriteFile(words[1], []byte(words[2]), 0o600))
		case "truncate":
			result(os.Truncate(words[1], 0))
		case "delete":
			result(os.Remove(words[1]))
		case "link":
			result(os.Symlink(words[1], words[2]))
		case "run":
			output, err := exec.Command("/bin/sh", "-c", strings.TrimPrefix(order, "run ")).CombinedOutput()
			result(err)
			report = append(report, string(output))
		case "dial":
			connection, err := net.DialTimeout("tcp", words[1], 2*time.Second)
			result(err)
			if err == nil {
				_ = connection.Close()
			}
		case "fetch":
			// By the proxy of the environment, as curl and npm do.
			answer, err := (&http.Client{Timeout: 5 * time.Second}).Get(words[1])
			result(err)
			if err == nil {
				page, _ := io.ReadAll(io.LimitReader(answer.Body, 4096))
				_ = answer.Body.Close()
				report = append(report, string(page)+" "+strconv.Itoa(answer.StatusCode))
			}
		case "peek":
			pid, _ := strconv.Atoi(words[1])
			result(peek(pid))
		case "touch-outside":
			report = append(report, probe(words[1], words[2])...)
		case "raw-connect":
			result(rawConnect(words[1], words[2]))
		case "regroup":
			// Into the process group of a child, out of the one it was given.
			child := exec.Command("/bin/sh", "-c", "exec sleep 300")
			child.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
			err := child.Start()
			if err == nil {
				err = syscall.Setpgid(0, child.Process.Pid)
			}
			result(err)
		case "kill-supervisor":
			result(syscall.Kill(os.Getppid(), syscall.SIGKILL))
		case "get":
			response, err := http.Get(words[1])
			if err != nil {
				result(err)
				continue
			}
			body, _ := io.ReadAll(response.Body)
			_ = response.Body.Close()
			report = append(report, fmt.Sprintf("%s: HTTP %d %s", order, response.StatusCode, body))
		case "model":
			report = append(report, order+": "+fakeModelCall(words[1], words[2]))
		case "daemon":
			// A grandchild in a session of its own, which writes its number
			// down and stays.
			daemon := exec.Command("/bin/sh", "-c", "echo $$ > "+words[1]+"; exec sleep 300")
			daemon.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
			result(daemon.Start())
			for range 200 {
				if raw, _ := os.ReadFile(words[1]); len(raw) > 0 {
					break
				}
				time.Sleep(5 * time.Millisecond)
			}
		case "signal":
			pid, _ := strconv.Atoi(words[1])
			result(syscall.Kill(pid, 0))
		case "sleep":
			duration, _ := time.ParseDuration(words[1])
			time.Sleep(duration)
		case "stubborn":
			// Out of the terminating signal's reach.
			ignoreTerm()
		case "flood":
			count, _ := strconv.Atoi(words[1])
			for range count {
				line(map[string]any{"type": "noise", "pad": strings.Repeat("x", 1<<10)})
			}
		case "longline":
			fmt.Println(strings.Repeat("y", 32<<20))
		case "complain":
			fmt.Fprintln(os.Stderr, strings.TrimPrefix(order, "complain "))
		case "raw":
			fmt.Println(strings.TrimPrefix(order, "raw "))
		case "exit":
			code, _ := strconv.Atoi(words[1])
			return code
		case "crash":
			_ = syscall.Kill(os.Getpid(), syscall.SIGKILL)
			runtime.Goexit()
		}
	}
	say(line, args, strings.Join(report, "\n"))
	return 0
}

func argument(args []string, name string) string {
	for index, arg := range args {
		if arg == name && index+1 < len(args) {
			return args[index+1]
		}
	}
	return ""
}

func fakeClaude(line func(map[string]any), args []string, text string) {
	session := argument(args, "--session-id")
	turnsSoFar := 1.0
	home := filepath.Join(os.Getenv("HOME"), ".claude", "projects", "work")
	if resumed := argument(args, "--resume"); resumed != "" {
		session = resumed
		raw, err := os.ReadFile(filepath.Join(home, session+".jsonl"))
		if err != nil {
			line(map[string]any{"type": "result", "subtype": "error_during_execution", "is_error": true, "errors": []string{"No conversation found"}, "session_id": session})
			os.Exit(1)
		}
		turnsSoFar += float64(strings.Count(string(raw), "\n"))
	}
	_ = os.MkdirAll(home, 0o700)
	if file, err := os.OpenFile(filepath.Join(home, session+".jsonl"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600); err == nil {
		_, _ = file.WriteString("{}\n")
		_ = file.Close()
	}
	line(map[string]any{"type": "system", "subtype": "init", "session_id": session, "model": "fake-model"})
	line(map[string]any{"type": "result", "subtype": "success", "is_error": false, "result": text, "num_turns": 1, "session_id": session,
		// The conversation's cost so far, as the real one reports it.
		"total_cost_usd": 0.5 * turnsSoFar, "usage": map[string]any{"input_tokens": 10, "output_tokens": 5}})
}

func fakeOpenCode(line func(map[string]any), _ []string, text string) {
	part := func(kind string, part map[string]any) {
		line(map[string]any{"type": kind, "sessionID": "ses_fake", "part": part})
	}
	part("step_start", map[string]any{})
	part("text", map[string]any{"text": text})
	part("step_finish", map[string]any{"reason": "stop", "tokens": map[string]any{"input": 10, "output": 5}, "cost": 0})
}

// fakeModelCall calls a path of the run's model address, with the run's token or
// another.
func fakeModelCall(path, token string) string {
	base, given := os.Getenv("ANTHROPIC_BASE_URL"), os.Getenv("ANTHROPIC_API_KEY")
	if token != "" {
		given = token
	}
	request, err := http.NewRequest(http.MethodPost, base+path, strings.NewReader(`{"model":"m","messages":[]}`))
	if err != nil {
		return err.Error()
	}
	request.Header.Set("X-Api-Key", given)
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return "refused"
	}
	defer response.Body.Close()
	return "HTTP " + strconv.Itoa(response.StatusCode)
}

// fakeToolCall calls a tool of the run's MCP server, found where the real
// programs find it.
func fakeToolCall(program string, args []string, tool, arguments string) string {
	var settings struct {
		Claude map[string]struct {
			URL     string            `json:"url"`
			Headers map[string]string `json:"headers"`
		} `json:"mcpServers"`
		OpenCode map[string]struct {
			URL     string            `json:"url"`
			Headers map[string]string `json:"headers"`
		} `json:"mcp"`
	}
	raw := []byte(os.Getenv("OPENCODE_CONFIG_CONTENT"))
	if program == "claude" {
		raw, _ = os.ReadFile(argument(args, "--mcp-config"))
	}
	_ = json.Unmarshal(raw, &settings)
	server, found := settings.Claude["kilasflow"]
	if program == "opencode" {
		server, found = settings.OpenCode["kilasflow"]
	}
	if !found {
		return "no server"
	}
	request, err := http.NewRequest(http.MethodPost, server.URL, strings.NewReader(
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"`+tool+`","arguments":`+arguments+`}}`))
	if err != nil {
		return err.Error()
	}
	request.Header.Set("Content-Type", "application/json")
	for name, value := range server.Headers {
		request.Header.Set(name, value)
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return "refused"
	}
	defer response.Body.Close()
	answer, _ := io.ReadAll(response.Body)
	return strings.TrimSpace(string(answer))
}

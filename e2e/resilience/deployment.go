package main

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	mathrand "math/rand/v2"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

// Deployment is one KilasFlow installation this tool owns: a data directory,
// a database, a set of keys and the processes serving them. The keys and the
// ports stay the same for its whole life, so one installation can be stopped
// under one binary and started under another, which is what an upgrade is.
type Deployment struct {
	Name   string
	Dir    string // working directory: configuration, logs, ./data
	Driver string // sqlite or postgres
	DSN    string
	// Split runs one API process beside Workers worker processes instead of
	// one process that does both. PostgreSQL only.
	Split   bool
	Workers int
	// Settings are merged over the base configuration, section by section.
	Settings map[string]map[string]any
	// Environment is added to every process, after the keys.
	Environment []string
	// WorkerDSN, when set, is the database address of the nth worker (from 0),
	// so one worker can be cut off while the others are not.
	WorkerDSN func(ordinal int) string

	OperatorKey string
	keys        []string
	port        int
	metricsPort int

	mu        sync.Mutex
	processes []*Process
	started   int
	workers   int
}

// Process is one running kilasflow.
type Process struct {
	Role        string
	LogPath     string
	MetricsPort int
	cmd         *exec.Cmd
	exited      chan struct{}
	waitErr     error
}

func randomBytes(size int) []byte {
	buffer := make([]byte, size)
	// crypto/rand.Read never fails on the platforms Go supports.
	_, _ = rand.Read(buffer)
	return buffer
}

func randomKey() string { return base64.StdEncoding.EncodeToString(randomBytes(32)) }

// ports counts through the ports below those that systems hand out for outgoing
// connections (32768 and up on Linux). An installation is stopped and started on
// the same port many times, and one from that range can by then belong to a
// connection of the load.
var ports atomic.Uint32

const (
	firstPort = 20000
	portCount = 12000
)

func init() { ports.Store(mathrand.Uint32N(portCount)) }

// freePort answers a port nobody listens on, another one each time.
func freePort() (int, error) {
	for range portCount {
		port := firstPort + int(ports.Add(1)%portCount)
		listener, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port))
		if err == nil {
			return port, listener.Close()
		}
	}
	return 0, errors.New("no port is free")
}

const (
	bootstrapEmail    = "owner@upgrade.test"
	bootstrapPassword = "correct-horse-battery-staple"
)

// NewDeployment prepares an installation and starts nothing. Its keys live in
// memory and in the environment of the processes, never on disk.
func NewDeployment(name, workDir, driver, dsn string) (*Deployment, error) {
	dir := filepath.Join(workDir, name)
	if err := os.MkdirAll(filepath.Join(dir, "data"), 0o700); err != nil {
		return nil, err
	}
	port, err := freePort()
	if err != nil {
		return nil, err
	}
	metricsPort, err := freePort()
	if err != nil {
		return nil, err
	}
	operator := "kfa1_" + hex.EncodeToString(randomBytes(6)) + "_" + base64.RawURLEncoding.EncodeToString(randomBytes(32))
	if driver == "sqlite" {
		dsn = "./data/kilasflow.db"
	}
	return &Deployment{
		Name: name, Dir: dir, Driver: driver, DSN: dsn, Workers: 1,
		Settings: map[string]map[string]any{}, OperatorKey: operator,
		port: port, metricsPort: metricsPort,
		keys: []string{
			"KILASFLOW_AUTH_OPERATOR_KEY=" + operator,
			"KILASFLOW_AUTH_SIGNING_KEY=" + randomKey(),
			"KILASFLOW_ENCRYPTION_KEY=" + randomKey(),
			"KILASFLOW_EMBED_SIGNING_KEY=" + randomKey(),
			"KILASFLOW_NOTIFICATIONS_SIGNING_KEY=" + randomKey(),
			"KILASFLOW_BOOTSTRAP_PASSWORD=" + bootstrapPassword,
		},
	}, nil
}

// BaseURL is where the API and the webhooks answer.
func (deployment *Deployment) BaseURL() string {
	return fmt.Sprintf("http://127.0.0.1:%d", deployment.port)
}

// DataDir is the directory a file backup copies.
func (deployment *Deployment) DataDir() string { return filepath.Join(deployment.Dir, "data") }

func (deployment *Deployment) writeConfig(metricsPort int, dsn, name string) (string, error) {
	config := map[string]map[string]any{
		"server":   {"host": "127.0.0.1", "port": deployment.port, "public_url": deployment.BaseURL()},
		"database": {"driver": deployment.Driver, "dsn": dsn},
		"auth": {
			"enabled": true, "cookie_insecure": true, "bootstrap_email": bootstrapEmail,
		},
		"metrics": {"enabled": true, "host": "127.0.0.1", "port": metricsPort},
		// The tool's own calls must never meet a rate limit: what is under
		// test is the data, not the limiter.
		"ratelimit": {"run_per_minute": 1000000, "webhook_per_minute": 1000000, "events_per_minute": 1000000},
		"execution": {"max_concurrent": 4, "wait_sweep_interval": "1s"},
	}
	for section, values := range deployment.Settings {
		if config[section] == nil {
			config[section] = map[string]any{}
		}
		maps.Copy(config[section], values)
	}
	// JSON is valid YAML, and it spares the tool an encoder.
	encoded, err := json.MarshalIndent(config, "", "  ")
	if err != nil {
		return "", err
	}
	path := filepath.Join(deployment.Dir, name)
	return path, os.WriteFile(path, encoded, 0o600)
}

// environment is what every process of the deployment is given. The parent's
// own KILASFLOW_* variables are dropped: they would override the file.
func (deployment *Deployment) environment() []string {
	var environment []string
	for _, entry := range os.Environ() {
		if !strings.HasPrefix(entry, "KILASFLOW_") {
			environment = append(environment, entry)
		}
	}
	environment = append(environment, deployment.keys...)
	return append(environment, deployment.Environment...)
}

func (deployment *Deployment) spawn(binary, role string) (*Process, error) {
	deployment.mu.Lock()
	deployment.started++
	ordinal := deployment.started
	deployment.mu.Unlock()

	metricsPort, dsn := deployment.metricsPort, deployment.DSN
	if role == "worker" {
		if deployment.WorkerDSN != nil {
			dsn = deployment.WorkerDSN(deployment.workers)
		}
		deployment.workers++
		// Every process has its own metrics listener, on its own port.
		port, err := freePort()
		if err != nil {
			return nil, err
		}
		metricsPort = port
	}
	configPath, err := deployment.writeConfig(metricsPort, dsn, fmt.Sprintf("config-%02d.yaml", ordinal))
	if err != nil {
		return nil, err
	}
	logPath := filepath.Join(deployment.Dir, fmt.Sprintf("%02d-%s-%s.log", ordinal, filepath.Base(binary), role))
	logFile, err := os.Create(logPath)
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(binary, "--config", configPath, "--role", role)
	cmd.Dir = deployment.Dir
	cmd.Env = deployment.environment()
	cmd.Stdout, cmd.Stderr = logFile, logFile
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		logFile.Close()
		return nil, fmt.Errorf("start %s: %w", binary, err)
	}
	process := &Process{Role: role, LogPath: logPath, MetricsPort: metricsPort, cmd: cmd, exited: make(chan struct{})}
	go func() {
		process.waitErr = cmd.Wait()
		logFile.Close()
		close(process.exited)
	}()
	deployment.mu.Lock()
	deployment.processes = append(deployment.processes, process)
	deployment.mu.Unlock()
	return process, nil
}

// errExited is a process that ended before it served.
var errExited = errors.New("kilasflow exited during boot")

// Start boots the deployment under binary and returns once it answers ready.
// Split, the workers start first and the API after them.
func (deployment *Deployment) Start(ctx context.Context, binary string) error {
	if !deployment.Split {
		process, err := deployment.spawn(binary, "both")
		if err != nil {
			return err
		}
		return deployment.awaitReady(ctx, process)
	}
	for range deployment.Workers {
		if _, err := deployment.StartWorker(ctx, binary); err != nil {
			return err
		}
	}
	process, err := deployment.spawn(binary, "api")
	if err != nil {
		return err
	}
	return deployment.awaitReady(ctx, process)
}

// StartWorker adds one worker process and waits until its metrics listener,
// the only one it has, answers.
func (deployment *Deployment) StartWorker(ctx context.Context, binary string) (*Process, error) {
	process, err := deployment.spawn(binary, "worker")
	if err != nil {
		return nil, err
	}
	return process, awaitURL(ctx, process, fmt.Sprintf("http://127.0.0.1:%d/metrics", process.MetricsPort))
}

func (deployment *Deployment) awaitReady(ctx context.Context, process *Process) error {
	return awaitURL(ctx, process, deployment.BaseURL()+"/api/v1/ready")
}

func awaitURL(ctx context.Context, process *Process, url string) error {
	client := &http.Client{Timeout: 2 * time.Second}
	deadline := time.Now().Add(90 * time.Second)
	for {
		if !process.Alive() {
			return fmt.Errorf("%w: %s", errExited, process.LastLine())
		}
		if response, err := client.Get(url); err == nil {
			_, _ = io.Copy(io.Discard, response.Body)
			response.Body.Close()
			if response.StatusCode == http.StatusOK {
				return nil
			}
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("%s did not answer 200 within 90s; see %s", url, process.LogPath)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(50 * time.Millisecond):
		}
	}
}

// Processes returns the processes that are still running.
func (deployment *Deployment) Processes() []*Process {
	deployment.mu.Lock()
	defer deployment.mu.Unlock()
	alive := deployment.processes[:0]
	for _, process := range deployment.processes {
		if process.Alive() {
			alive = append(alive, process)
		}
	}
	deployment.processes = alive
	return append([]*Process(nil), alive...)
}

// Stop ends every process the way an orchestrator does: SIGTERM, then SIGKILL
// after 30 seconds. It reports a process that had to be killed.
func (deployment *Deployment) Stop() error {
	var errs []error
	processes := deployment.Processes()
	for _, process := range processes {
		_ = process.cmd.Process.Signal(syscall.SIGTERM)
	}
	for _, process := range processes {
		select {
		case <-process.exited:
		case <-time.After(30 * time.Second):
			process.Kill()
			errs = append(errs, fmt.Errorf("%s ignored SIGTERM for 30s; see %s", process.Role, process.LogPath))
		}
	}
	return errors.Join(errs...)
}

// Kill ends every process at once, with no chance to settle anything.
func (deployment *Deployment) Kill() {
	for _, process := range deployment.Processes() {
		process.Kill()
	}
}

// Kill sends SIGKILL to the process and everything it started.
func (process *Process) Kill() {
	_ = syscall.Kill(-process.cmd.Process.Pid, syscall.SIGKILL)
	<-process.exited
}

// PID is the process ID.
func (process *Process) PID() int { return process.cmd.Process.Pid }

// Dump ends the process with SIGQUIT, on which the Go runtime writes every
// goroutine to the log, and returns how many there were by what started them.
func (process *Process) Dump() (map[string]int, error) {
	if err := process.cmd.Process.Signal(syscall.SIGQUIT); err != nil {
		return nil, err
	}
	<-process.exited
	content, err := os.ReadFile(process.LogPath)
	if err != nil {
		return nil, err
	}
	origins := map[string]int{}
	_, dump, found := strings.Cut(string(content), "SIGQUIT: quit")
	if !found {
		return nil, fmt.Errorf("%s holds no goroutine dump", process.LogPath)
	}
	for stack := range strings.SplitSeq(dump, "\n\n") {
		if !strings.HasPrefix(stack, "goroutine ") {
			continue
		}
		origin := "main"
		if _, after, there := strings.Cut(stack, "created by "); there {
			origin, _, _ = strings.Cut(after, " in goroutine")
			origin, _, _ = strings.Cut(origin, "\n")
		}
		origins[origin]++
	}
	return origins, nil
}

// Alive reports whether the process is still running.
func (process *Process) Alive() bool {
	select {
	case <-process.exited:
		return false
	default:
		return true
	}
}

// LastLine is the last line the process logged, which for a refused boot is
// the reason.
func (process *Process) LastLine() string {
	content, err := os.ReadFile(process.LogPath)
	if err != nil {
		return err.Error()
	}
	lines := strings.Split(strings.TrimSpace(string(content)), "\n")
	return lines[len(lines)-1]
}

// RunOnce runs the binary with extra arguments under the deployment's
// configuration and returns what it printed: how an operator runs
// `-reseal-credentials`.
func (deployment *Deployment) RunOnce(ctx context.Context, binary string, arguments ...string) (string, error) {
	configPath, err := deployment.writeConfig(deployment.metricsPort, deployment.DSN, "config-once.yaml")
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, binary, append([]string{"--config", configPath}, arguments...)...)
	cmd.Dir = deployment.Dir
	cmd.Env = deployment.environment()
	output, err := cmd.CombinedOutput()
	return string(output), err
}

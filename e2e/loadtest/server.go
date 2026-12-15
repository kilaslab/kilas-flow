package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5"
)

// databasePrefix marks every database this tool creates. The tool only ever
// drops a database whose name starts with it.
const databasePrefix = "kf_loadtest_"

// Instance is one kilasflow process the tool started, on a database of its own.
type Instance struct {
	cmd         *exec.Cmd
	BaseURL     string
	MetricsURL  string
	LogPath     string
	DSN         string
	Database    string
	operatorKey string
	exited      chan struct{}
}

// ServerOptions is the deployment configuration one scenario runs under.
type ServerOptions struct {
	Binary           string
	AdminDSN         string
	WorkDir          string
	Scenario         string
	MaxConcurrent    int
	MaxOpenConns     int
	WebhookPerMinute int
	// MaxQueuedPerTenant, when positive, is written as
	// execution.max_queued_per_tenant.
	MaxQueuedPerTenant int
	StubEndpoint       string // host:port of the loopback stub, "" for none
	PGStatStatements   bool
	ExtraEnvironment   []string
	ConfigDescription  map[string]any // filled in with what was written
}

func randomBytes(bytesLen int) ([]byte, error) {
	buffer := make([]byte, bytesLen)
	_, err := rand.Read(buffer)
	return buffer, err
}

// randomKey is 32 random bytes in standard base64, the shape the server's
// encryption and signing keys take.
func randomKey() (string, error) {
	buffer, err := randomBytes(32)
	return base64.StdEncoding.EncodeToString(buffer), err
}

func freePort() (int, error) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer listener.Close()
	return listener.Addr().(*net.TCPAddr).Port, nil
}

// dsnForDatabase swaps the database name of a URL-form DSN.
func dsnForDatabase(adminDSN, database string) (string, error) {
	parsed, err := url.Parse(adminDSN)
	if err != nil || (parsed.Scheme != "postgres" && parsed.Scheme != "postgresql") {
		return "", fmt.Errorf("the admin DSN must be a postgres:// URL")
	}
	parsed.Path = "/" + database
	return parsed.String(), nil
}

// createDatabase makes a fresh UTF8 database for one scenario, dropping a
// leftover of the same name first. Only names under databasePrefix are ever
// dropped.
func createDatabase(ctx context.Context, adminDSN, name string, statStatements bool) error {
	if !strings.HasPrefix(name, databasePrefix) {
		return fmt.Errorf("refusing to manage database %q: not under %q", name, databasePrefix)
	}
	conn, err := pgx.Connect(ctx, adminDSN)
	if err != nil {
		return fmt.Errorf("connect with the admin DSN: %w", err)
	}
	defer conn.Close(ctx)
	identifier := pgx.Identifier{name}.Sanitize()
	if _, err := conn.Exec(ctx, "DROP DATABASE IF EXISTS "+identifier+" WITH (FORCE)"); err != nil {
		return fmt.Errorf("drop leftover database: %w", err)
	}
	if _, err := conn.Exec(ctx, "CREATE DATABASE "+identifier+" ENCODING 'UTF8' TEMPLATE template0"); err != nil {
		return fmt.Errorf("create database: %w", err)
	}
	if statStatements {
		dsn, err := dsnForDatabase(adminDSN, name)
		if err != nil {
			return err
		}
		scenarioConn, err := pgx.Connect(ctx, dsn)
		if err != nil {
			return err
		}
		defer scenarioConn.Close(ctx)
		if _, err := scenarioConn.Exec(ctx, "CREATE EXTENSION IF NOT EXISTS pg_stat_statements"); err != nil {
			return fmt.Errorf("pg_stat_statements was asked for but is not loadable (shared_preload_libraries): %w", err)
		}
	}
	return nil
}

func dropDatabase(ctx context.Context, adminDSN, name string) error {
	if !strings.HasPrefix(name, databasePrefix) {
		return fmt.Errorf("refusing to drop %q", name)
	}
	conn, err := pgx.Connect(ctx, adminDSN)
	if err != nil {
		return err
	}
	defer conn.Close(ctx)
	_, err = conn.Exec(ctx, "DROP DATABASE IF EXISTS "+pgx.Identifier{name}.Sanitize()+" WITH (FORCE)")
	return err
}

// StartInstance creates the scenario's database, writes its configuration and
// boots kilasflow, returning once the API answers. The three keys the server
// needs are generated here and handed to the child through its environment
// only: they are never written to disk or printed.
func StartInstance(ctx context.Context, options ServerOptions) (*Instance, error) {
	database := databasePrefix + options.Scenario
	if err := createDatabase(ctx, options.AdminDSN, database, options.PGStatStatements); err != nil {
		return nil, err
	}
	dsn, err := dsnForDatabase(options.AdminDSN, database)
	if err != nil {
		return nil, err
	}
	apiPort, err := freePort()
	if err != nil {
		return nil, err
	}
	metricsPort, err := freePort()
	if err != nil {
		return nil, err
	}
	dir := filepath.Join(options.WorkDir, options.Scenario)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	outbound := map[string]any{}
	if options.StubEndpoint != "" {
		host, _, _ := net.SplitHostPort(options.StubEndpoint)
		// Exactly one loopback endpoint is let through the private-address
		// guard; allow_private_networks stays false.
		outbound["allowed_hosts"] = []string{host}
		outbound["allowed_private_endpoints"] = []string{options.StubEndpoint}
	}
	config := map[string]any{
		"server":   map[string]any{"host": "127.0.0.1", "port": apiPort},
		"database": map[string]any{"driver": "postgres", "dsn": dsn, "max_open_conns": options.MaxOpenConns},
		"auth":     map[string]any{"enabled": true},
		"outbound": outbound,
		"metrics":  map[string]any{"enabled": true, "host": "127.0.0.1", "port": metricsPort, "tenant_label": "on", "top_tenants": 1000},
		"ratelimit": map[string]any{
			"store": "memory", "webhook_per_minute": options.WebhookPerMinute,
		},
		"execution": executionConfig(options),
		"binary":    map[string]any{"root": filepath.Join(dir, "binary")},
		"sql":       map[string]any{"sqlite_root": filepath.Join(dir, "sqlite")},
		"code":      map[string]any{"cache_dir": filepath.Join(dir, "codecache")},
		"sidecar":   map[string]any{"runtime_dir": filepath.Join(dir, "sidecar")},
		"log":       map[string]any{"level": "warn"},
	}
	// JSON is valid YAML, and it spares the tool a YAML encoder.
	encoded, err := json.MarshalIndent(config, "", "  ")
	if err != nil {
		return nil, err
	}
	configPath := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(configPath, encoded, 0o600); err != nil {
		return nil, err
	}
	redacted := map[string]any{}
	for key, value := range config {
		redacted[key] = value
	}
	redacted["database"] = map[string]any{"driver": "postgres", "max_open_conns": options.MaxOpenConns}
	options.ConfigDescription["config"] = redacted

	signingKey, err := randomKey()
	if err != nil {
		return nil, err
	}
	encryptionKey, err := randomKey()
	if err != nil {
		return nil, err
	}
	operatorSecret, err := randomBytes(32)
	if err != nil {
		return nil, err
	}
	prefix, err := randomBytes(6)
	if err != nil {
		return nil, err
	}
	operatorKey := "kfa1_" + hex.EncodeToString(prefix) + "_" + base64.RawURLEncoding.EncodeToString(operatorSecret)

	logPath := filepath.Join(dir, "server.log")
	logFile, err := os.Create(logPath)
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(options.Binary, "--config", configPath)
	cmd.Dir = dir
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	// The parent's KILASFLOW_* variables would override the file, so they are
	// dropped: the configuration a result records is the one that ran.
	for _, entry := range os.Environ() {
		if !strings.HasPrefix(entry, "KILASFLOW_") {
			cmd.Env = append(cmd.Env, entry)
		}
	}
	cmd.Env = append(cmd.Env,
		"KILASFLOW_AUTH_SIGNING_KEY="+signingKey,
		"KILASFLOW_ENCRYPTION_KEY="+encryptionKey,
		"KILASFLOW_AUTH_OPERATOR_KEY="+operatorKey,
	)
	cmd.Env = append(cmd.Env, options.ExtraEnvironment...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		logFile.Close()
		return nil, fmt.Errorf("start %s: %w", options.Binary, err)
	}
	instance := &Instance{
		cmd:         cmd,
		BaseURL:     fmt.Sprintf("http://127.0.0.1:%d", apiPort),
		MetricsURL:  fmt.Sprintf("http://127.0.0.1:%d/metrics", metricsPort),
		LogPath:     logPath,
		DSN:         dsn,
		Database:    database,
		operatorKey: operatorKey,
		exited:      make(chan struct{}),
	}
	go func() {
		_ = cmd.Wait()
		logFile.Close()
		close(instance.exited)
	}()
	deadline := time.Now().Add(60 * time.Second)
	for {
		select {
		case <-instance.exited:
			return nil, fmt.Errorf("kilasflow exited during boot; see %s", logPath)
		default:
		}
		response, err := http.Get(instance.BaseURL + "/api/v1/ready")
		if err == nil {
			response.Body.Close()
			if response.StatusCode == http.StatusOK {
				return instance, nil
			}
		}
		if time.Now().After(deadline) {
			instance.Stop()
			return nil, fmt.Errorf("kilasflow did not become ready within 60s; see %s", logPath)
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// PID is the server's process ID.
func (instance *Instance) PID() int { return instance.cmd.Process.Pid }

// Alive reports whether the server process is still running.
func (instance *Instance) Alive() bool {
	select {
	case <-instance.exited:
		return false
	default:
		return true
	}
}

// Stop ends the server: SIGTERM, then SIGKILL after 30 seconds.
func (instance *Instance) Stop() {
	if !instance.Alive() {
		return
	}
	_ = instance.cmd.Process.Signal(syscall.SIGTERM)
	select {
	case <-instance.exited:
	case <-time.After(30 * time.Second):
		_ = instance.cmd.Process.Kill()
		<-instance.exited
	}
}

// apiClient is a small JSON client for the provisioning calls.
type apiClient struct {
	base   string
	token  string
	client *http.Client
}

func (api apiClient) do(ctx context.Context, method, path string, body, into any) error {
	var reader io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			return err
		}
		reader = bytes.NewReader(encoded)
	}
	request, err := http.NewRequestWithContext(ctx, method, api.base+path, reader)
	if err != nil {
		return err
	}
	request.Header.Set("Authorization", "Bearer "+api.token)
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	response, err := api.client.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	payload, _ := io.ReadAll(response.Body)
	if response.StatusCode/100 != 2 {
		return fmt.Errorf("%s %s: %d %s", method, path, response.StatusCode, strings.TrimSpace(string(payload)))
	}
	if into != nil {
		return json.Unmarshal(payload, into)
	}
	return nil
}

// ProvisionedTenant is one tenant ready to receive load.
type ProvisionedTenant struct {
	ID         string
	Group      string
	WorkflowID string
	WebhookURL string
}

// Provision creates every tenant of the scenario with one API key and one
// active webhook workflow, eight tenants at a time. The tenant keys live in
// memory only.
func (instance *Instance) Provision(ctx context.Context, groups []TenantGroup, document map[string]any) ([]ProvisionedTenant, error) {
	operator := apiClient{base: instance.BaseURL + "/api/v1", token: instance.operatorKey, client: &http.Client{Timeout: 30 * time.Second}}
	type job struct {
		index int
		group TenantGroup
		name  string
	}
	var jobs []job
	for _, group := range groups {
		for i := 0; i < group.Count; i++ {
			jobs = append(jobs, job{index: len(jobs), group: group, name: TenantName(group, i)})
		}
	}
	tenants := make([]ProvisionedTenant, len(jobs))
	work := make(chan job)
	var firstErr error
	var mu sync.Mutex
	var wg sync.WaitGroup
	for w := 0; w < 8; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for item := range work {
				tenant, err := provisionOne(ctx, operator, item.name, item.group, document)
				mu.Lock()
				if err != nil && firstErr == nil {
					firstErr = fmt.Errorf("provision %s: %w", item.name, err)
				}
				tenants[item.index] = tenant
				mu.Unlock()
			}
		}()
	}
	for _, item := range jobs {
		work <- item
	}
	close(work)
	wg.Wait()
	return tenants, firstErr
}

func provisionOne(ctx context.Context, operator apiClient, name string, group TenantGroup, document map[string]any) (ProvisionedTenant, error) {
	if err := operator.do(ctx, http.MethodPost, "/tenants", map[string]any{"id": name, "name": name}, nil); err != nil {
		return ProvisionedTenant{}, err
	}
	if group.MaxConcurrentExecutions > 0 {
		patch := map[string]any{"settings": map[string]any{"limits": map[string]any{"maxConcurrentExecutions": group.MaxConcurrentExecutions}}}
		if err := operator.do(ctx, http.MethodPatch, "/tenants/"+name, patch, nil); err != nil {
			return ProvisionedTenant{}, err
		}
	}
	var key struct {
		Token string `json:"token"`
	}
	if err := operator.do(ctx, http.MethodPost, "/tenants/"+name+"/api-keys", map[string]any{"label": "loadtest"}, &key); err != nil {
		return ProvisionedTenant{}, err
	}
	tenantAPI := apiClient{base: operator.base, token: key.Token, client: operator.client}
	var workflow struct {
		ID string `json:"id"`
	}
	if err := tenantAPI.do(ctx, http.MethodPost, "/workflows", document, &workflow); err != nil {
		return ProvisionedTenant{}, err
	}
	if err := tenantAPI.do(ctx, http.MethodPost, "/workflows/"+workflow.ID+"/activate", nil, nil); err != nil {
		return ProvisionedTenant{}, err
	}
	var hooks []struct {
		URL string `json:"url"`
	}
	if err := tenantAPI.do(ctx, http.MethodGet, "/workflows/"+workflow.ID+"/webhooks", nil, &hooks); err != nil {
		return ProvisionedTenant{}, err
	}
	if len(hooks) != 1 || hooks[0].URL == "" {
		return ProvisionedTenant{}, errors.New("the workflow has no webhook address")
	}
	return ProvisionedTenant{ID: name, Group: group.Label, WorkflowID: workflow.ID, WebhookURL: hooks[0].URL}, nil
}

// executionConfig is the execution section: the worker count, and the
// per-tenant queue bound when the scenario sets one.
func executionConfig(options ServerOptions) map[string]any {
	section := map[string]any{"max_concurrent": options.MaxConcurrent}
	if options.MaxQueuedPerTenant > 0 {
		section["max_queued_per_tenant"] = options.MaxQueuedPerTenant
	}
	return section
}

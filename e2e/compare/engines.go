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
	"net/http"
	"net/http/cookiejar"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/kilaslab/kilas-flow/internal/ai/openaitest"
)

// Every container and database this tool makes carries this prefix, and it
// removes nothing else.
const prefix = "kf-compare-"

const (
	postgresPort = 55434
	redisPort    = 56380
	kilasPort    = 18090
	n8nPort      = 18091
	lockPort     = 18089
)

// kilasNode is KilasFlow with its Code nodes on Node.js.
const kilasNode = "kilasflow-node"

// Options is the machine layout and the images, the same for every engine.
type Options struct {
	KilasImage, KilasNodeImage, N8nImage, PostgresImage, RedisImage string
	AppCPUs, BackendCPUs                                            string
	MemoryMiB                                                       int
	CPUs                                                            float64 // docker's --cpus; 0 is no limit
	KilasWorkers, Pool                                              int     // 0 is each product's own default
	N8nHeapMiB                                                      int     // 0 leaves it to Node.js
	Stub                                                            string  // host:port
	slow                                                            *slowService
	model                                                           *openaitest.Server
}

// Engine is one running engine with its own fresh database.
type Engine struct {
	Kind       string // kilasflow, kilasNode, n8n or n8n-queue
	Database   string // postgres or sqlite
	options    Options
	containers []string
	usage      Usage
	base       string
	dbName     string
	token      string       // kilasflow tenant key
	client     *http.Client // n8n session
	urls       map[string]string
	ids        map[string]string
	firstReady time.Duration
}

func docker(ctx context.Context, environment []string, arguments ...string) (string, error) {
	command := exec.CommandContext(ctx, "docker", arguments...)
	command.Env = append(os.Environ(), environment...)
	var stdout, stderr bytes.Buffer
	command.Stdout, command.Stderr = &stdout, &stderr
	if err := command.Run(); err != nil {
		return "", fmt.Errorf("docker %s: %w: %s", arguments[0], err, strings.TrimSpace(stderr.String()))
	}
	return strings.TrimSpace(stdout.String()), nil
}

func secret(size int) []byte {
	buffer := make([]byte, size)
	_, _ = rand.Read(buffer) // never fails, by its own contract
	return buffer
}

// StartBackends runs the PostgreSQL and Redis containers the engines use. They
// have a core of their own, so neither engine competes with its database.
func StartBackends(ctx context.Context, options Options) (func(), error) {
	stop := func() {
		_, _ = docker(context.Background(), nil, "rm", "-f", "-v", prefix+"postgres", prefix+"redis")
	}
	stop()
	_, err := docker(ctx, nil, "run", "-d", "--name", prefix+"postgres", "--network", "host",
		"--cpuset-cpus", options.BackendCPUs, "-e", "POSTGRES_USER=bench", "-e", "POSTGRES_HOST_AUTH_METHOD=trust",
		options.PostgresImage, "-c", "port="+strconv.Itoa(postgresPort), "-c", "listen_addresses=127.0.0.1",
		"-c", "max_connections=200", "-c", "shared_buffers=512MB")
	if err != nil {
		return stop, err
	}
	for range 120 {
		// Over TCP: the image's first initialisation listens on the socket only.
		if _, err = docker(ctx, nil, "exec", prefix+"postgres", "pg_isready", "-h", "127.0.0.1", "-p", strconv.Itoa(postgresPort), "-U", "bench"); err == nil {
			return stop, nil
		}
		time.Sleep(500 * time.Millisecond)
	}
	return stop, fmt.Errorf("postgres never became ready: %w", err)
}

func query(ctx context.Context, database, statement string) (string, error) {
	return docker(ctx, nil, "exec", prefix+"postgres", "psql", "-h", "127.0.0.1", "-p", strconv.Itoa(postgresPort),
		"-U", "bench", "-d", database, "-Atc", statement)
}

// StartEngine creates a fresh database, runs the engine on it and returns once
// it reports ready.
func StartEngine(ctx context.Context, kind, database string, options Options) (*Engine, error) {
	engine := &Engine{Kind: kind, Database: database, options: options, urls: map[string]string{}, ids: map[string]string{}}
	engine.dbName = "compare_" + hex.EncodeToString(secret(4))
	if database == "postgres" {
		if _, err := query(ctx, "bench", "CREATE DATABASE "+engine.dbName); err != nil {
			return engine, err
		}
	}
	var err error
	if engine.isKilas() {
		err = engine.startKilas(ctx)
	} else {
		err = engine.startN8n(ctx)
	}
	return engine, err
}

// isKilas is whether the engine is KilasFlow, whatever runs its JavaScript.
func (e *Engine) isKilas() bool { return e.Kind == "kilasflow" || e.Kind == kilasNode }

func (e *Engine) run(ctx context.Context, name, image string, memoryMiB int, secrets map[string]string, public []string, command ...string) error {
	full := prefix + name
	_, _ = docker(ctx, nil, "rm", "-f", "-v", full)
	arguments := []string{"run", "-d", "--name", full, "--network", "host", "--cpuset-cpus", e.options.AppCPUs,
		"--memory", strconv.Itoa(memoryMiB) + "m", "--memory-swap", strconv.Itoa(memoryMiB) + "m"}
	if e.options.CPUs > 0 {
		cpus := e.options.CPUs
		if e.Kind == "n8n-queue" {
			cpus /= 3 // one share for each of its three processes
		}
		arguments = append(arguments, "--cpus", strconv.FormatFloat(cpus, 'f', 2, 64))
	}
	if e.Kind == kilasNode {
		// Docker's own profile refuses the namespaces the workers are confined in.
		arguments = append(arguments, "--security-opt", "seccomp=unconfined", "--security-opt", "apparmor=unconfined")
	}
	var environment []string
	for key, value := range secrets {
		// Name only: the value stays out of the argument list.
		arguments = append(arguments, "-e", key)
		environment = append(environment, key+"="+value)
	}
	for _, entry := range public {
		arguments = append(arguments, "-e", entry)
	}
	arguments = append(append(arguments, image), command...)
	id, err := docker(ctx, environment, arguments...)
	// Even a container that failed to start exists and has to be removed.
	e.containers = append(e.containers, full)
	if err != nil {
		return err
	}
	e.usage.ids = append(e.usage.ids, id)
	return nil
}

func (e *Engine) startKilas(ctx context.Context) error {
	operator := "kfa1_" + hex.EncodeToString(secret(6)) + "_" + base64.RawURLEncoding.EncodeToString(secret(32))
	host, _, _ := strings.Cut(e.options.Stub, ":")
	public := []string{
		"KILASFLOW_SERVER_HOST=127.0.0.1", "KILASFLOW_SERVER_PORT=" + strconv.Itoa(kilasPort),
		"KILASFLOW_AUTH_ENABLED=true", "KILASFLOW_LOG_LEVEL=warn",
		// n8n has no webhook allowance; leaving this one on would measure it.
		"KILASFLOW_RATELIMIT_WEBHOOK_PER_MINUTE=1000000",
		"KILASFLOW_OUTBOUND_ALLOWED_HOSTS=" + host, "KILASFLOW_OUTBOUND_ALLOWED_PRIVATE_ENDPOINTS=" + e.options.Stub,
	}
	if e.options.KilasWorkers > 0 {
		public = append(public, "KILASFLOW_EXECUTION_MAX_CONCURRENT="+strconv.Itoa(e.options.KilasWorkers))
	}
	if e.Database == "postgres" {
		if e.options.Pool > 0 {
			public = append(public, "KILASFLOW_DATABASE_MAX_OPEN_CONNS="+strconv.Itoa(e.options.Pool))
		}
		public = append(public, "KILASFLOW_DATABASE_DRIVER=postgres",
			fmt.Sprintf("KILASFLOW_DATABASE_DSN=postgres://bench@127.0.0.1:%d/%s?sslmode=disable", postgresPort, e.dbName))
	}
	image := e.options.KilasImage
	if e.Kind == kilasNode {
		image = e.options.KilasNodeImage
		public = append(public, "KILASFLOW_CODE_JAVASCRIPT_ENGINE=node")
	}
	begin := time.Now()
	err := e.run(ctx, "kilasflow", image, e.options.MemoryMiB, map[string]string{
		"KILASFLOW_AUTH_SIGNING_KEY":  base64.StdEncoding.EncodeToString(secret(32)),
		"KILASFLOW_ENCRYPTION_KEY":    base64.StdEncoding.EncodeToString(secret(32)),
		"KILASFLOW_AUTH_OPERATOR_KEY": operator,
	}, public)
	if err != nil {
		return err
	}
	e.base = "http://127.0.0.1:" + strconv.Itoa(kilasPort)
	if err := e.waitReady(ctx); err != nil {
		return err
	}
	e.firstReady = time.Since(begin)
	e.client = &http.Client{Timeout: 30 * time.Second}
	e.token = operator
	if err := e.call(ctx, http.MethodPost, "/api/v1/tenants", map[string]any{"id": "bench", "name": "bench"}, nil); err != nil {
		return err
	}
	var key struct {
		Token string `json:"token"`
	}
	if err := e.call(ctx, http.MethodPost, "/api/v1/tenants/bench/api-keys", map[string]any{"label": "compare"}, &key); err != nil {
		return err
	}
	e.token = key.Token
	return nil
}

func (e *Engine) startN8n(ctx context.Context) error {
	public := []string{
		"N8N_LISTEN_ADDRESS=127.0.0.1", "N8N_PORT=" + strconv.Itoa(n8nPort), "N8N_LOG_LEVEL=warn", "GENERIC_TIMEZONE=UTC",
		// Nothing leaves the machine: no telemetry, version check or templates.
		"N8N_DIAGNOSTICS_ENABLED=false", "N8N_VERSION_NOTIFICATIONS_ENABLED=false", "N8N_TEMPLATES_ENABLED=false",
		"N8N_PERSONALIZATION_ENABLED=false", "N8N_COMMUNITY_PACKAGES_ENABLED=false", "N8N_SECURE_COOKIE=false",
	}
	if e.options.N8nHeapMiB > 0 {
		public = append(public, "NODE_OPTIONS=--max-old-space-size="+strconv.Itoa(e.options.N8nHeapMiB))
	}
	if e.Database == "postgres" {
		public = append(public, "DB_TYPE=postgresdb", "DB_POSTGRESDB_HOST=127.0.0.1", "DB_POSTGRESDB_PORT="+strconv.Itoa(postgresPort),
			"DB_POSTGRESDB_DATABASE="+e.dbName, "DB_POSTGRESDB_USER=bench", "DB_POSTGRESDB_PASSWORD=unused")
		if pool := e.options.Pool; pool > 0 {
			if e.Kind == "n8n-queue" {
				pool = max(pool/3, 2) // one share for each of its three processes
			}
			public = append(public, "DB_POSTGRESDB_POOL_SIZE="+strconv.Itoa(pool))
		}
	}
	secrets := map[string]string{"N8N_ENCRYPTION_KEY": hex.EncodeToString(secret(24))}
	e.base = "http://127.0.0.1:" + strconv.Itoa(n8nPort)
	begin := time.Now()
	if e.Kind == "n8n-queue" {
		// One main and two workers share the same two cores and the same total
		// memory the single container gets.
		if _, err := docker(ctx, nil, "rm", "-f", "-v", prefix+"redis"); err != nil {
			return err
		}
		if _, err := docker(ctx, nil, "run", "-d", "--name", prefix+"redis", "--network", "host", "--cpuset-cpus", e.options.BackendCPUs,
			e.options.RedisImage, "redis-server", "--port", strconv.Itoa(redisPort), "--bind", "127.0.0.1", "--save", ""); err != nil {
			return err
		}
		public = append(public, "EXECUTIONS_MODE=queue", "QUEUE_BULL_REDIS_HOST=127.0.0.1", "QUEUE_BULL_REDIS_PORT="+strconv.Itoa(redisPort))
		share := e.options.MemoryMiB / 3
		main := append(public[:len(public):len(public)], "N8N_RUNNERS_BROKER_PORT=18095")
		if err := e.run(ctx, "n8n", e.options.N8nImage, share, secrets, main); err != nil {
			return err
		}
		if err := e.waitReady(ctx); err != nil {
			return err
		}
		for worker := 1; worker <= 2; worker++ {
			own := append(public[:len(public):len(public)], "N8N_RUNNERS_BROKER_PORT="+strconv.Itoa(18095+worker),
				"QUEUE_HEALTH_CHECK_PORT="+strconv.Itoa(18097+worker))
			if err := e.run(ctx, "n8n-worker-"+strconv.Itoa(worker), e.options.N8nImage, share, secrets, own, "worker", "--concurrency=16"); err != nil {
				return err
			}
		}
	} else if err := e.run(ctx, "n8n", e.options.N8nImage, e.options.MemoryMiB, secrets, public); err != nil {
		return err
	}
	if err := e.waitReady(ctx); err != nil {
		return err
	}
	e.firstReady = time.Since(begin)

	jar, err := cookiejar.New(nil)
	if err != nil {
		return err
	}
	e.client = &http.Client{Timeout: 30 * time.Second, Jar: jar}
	// The instance's own owner form, on a throwaway local instance. The
	// password lives in this process only.
	return e.call(ctx, http.MethodPost, "/rest/owner/setup", map[string]any{
		"email": "bench@example.invalid", "firstName": "Bench", "lastName": "Owner", "password": "Kf" + hex.EncodeToString(secret(12)) + "Z9",
	}, nil)
}

func (e *Engine) readyURL() string {
	if e.isKilas() {
		return e.base + "/api/v1/ready"
	}
	return e.base + "/healthz/readiness"
}

func (e *Engine) waitReady(ctx context.Context) error {
	client := &http.Client{Timeout: 2 * time.Second}
	deadline := time.Now().Add(2 * time.Minute)
	for attempt := 0; time.Now().Before(deadline) && ctx.Err() == nil; attempt++ {
		if attempt%100 == 99 {
			if state, _ := docker(ctx, nil, "inspect", "-f", "{{.State.Running}}", e.containers[0]); state == "false" {
				break
			}
		}
		response, err := client.Get(e.readyURL())
		if err == nil {
			response.Body.Close()
			if response.StatusCode == http.StatusOK {
				return nil
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	logs, _ := exec.Command("docker", "logs", "--tail", "20", e.containers[0]).CombinedOutput()
	return fmt.Errorf("%s did not become ready: %s", e.Kind, logs)
}

func (e *Engine) call(ctx context.Context, method, path string, body, into any) error {
	var reader io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			return err
		}
		reader = bytes.NewReader(encoded)
	}
	request, err := http.NewRequestWithContext(ctx, method, e.base+path, reader)
	if err != nil {
		return err
	}
	request.Header.Set("Content-Type", "application/json")
	if e.token != "" {
		request.Header.Set("Authorization", "Bearer "+e.token)
	} else {
		request.Header.Set("browser-id", "kilasflow-compare")
	}
	response, err := e.client.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	raw, err := io.ReadAll(response.Body)
	if err != nil {
		return err
	}
	if response.StatusCode/100 != 2 {
		return fmt.Errorf("%s %s: %d %.500s", method, path, response.StatusCode, raw)
	}
	if into == nil {
		return nil
	}
	return json.Unmarshal(raw, into)
}

// Install loads one workload, with progress saving on or off, and activates it.
// A workflow it calls is loaded first, so that its ID is known.
func (e *Engine) Install(ctx context.Context, workload Workload, progress bool) error {
	doc := workload.Document("http://" + e.options.Stub)
	called := map[string]string{}
	if workload.Child != nil {
		child, err := e.activate(ctx, workload.Child(), nil, nil, progress)
		if err != nil {
			return fmt.Errorf("%s: the called workflow: %w", workload.Key, err)
		}
		encoded, err := json.Marshal(doc)
		if err != nil {
			return err
		}
		doc = nil
		if err := json.Unmarshal(bytes.ReplaceAll(encoded, []byte(childID), []byte(child)), &doc); err != nil {
			return err
		}
		called[child] = child
	}
	var attach *attachment
	if workload.Credential != nil {
		var err error
		if attach, err = e.createCredential(ctx, *workload.Credential); err != nil {
			return fmt.Errorf("%s: the credential: %w", workload.Key, err)
		}
	}
	id, err := e.activate(ctx, doc, called, attach, progress)
	if err != nil {
		return fmt.Errorf("%s: %w", workload.Key, err)
	}
	e.ids[workload.Key] = id
	if !e.isKilas() {
		e.urls[workload.Key] = e.base + "/webhook/" + workload.Key
		return nil
	}
	var hooks []struct{ URL string }
	if err := e.call(ctx, http.MethodGet, "/api/v1/workflows/"+id+"/webhooks", nil, &hooks); err != nil {
		return err
	}
	if len(hooks) != 1 {
		return errors.New(workload.Key + ": the workflow has no single webhook address")
	}
	e.urls[workload.Key] = hooks[0].URL
	if strings.HasPrefix(hooks[0].URL, "/") {
		e.urls[workload.Key] = e.base + hooks[0].URL
	}
	return nil
}

// attachment is a credential the engine holds and the node that uses it.
type attachment struct{ node, credentialType, id string }

func (e *Engine) createCredential(ctx context.Context, credential Credential) (*attachment, error) {
	path, values := "/rest/credentials", "data"
	if e.isKilas() {
		path, values = "/api/v1/credentials", "fields"
	}
	var created struct {
		ID   string
		Data struct{ ID string }
	}
	err := e.call(ctx, http.MethodPost, path, map[string]any{
		"name": credential.Type, "type": credential.Type, values: credential.Fields("http://" + e.options.Stub),
	}, &created)
	return &attachment{credential.Node, credential.Type, created.ID + created.Data.ID}, err
}

// to gives the node its credential, where value is the reference the engine's
// own document format wants.
func (a *attachment) to(nodes []any, value any) error {
	for _, entry := range nodes {
		if node := entry.(map[string]any); node["name"] == a.node {
			node["credentials"] = map[string]any{a.credentialType: value}
			return nil
		}
	}
	return fmt.Errorf("no node is named %q", a.node)
}

// activate loads one exported document, activates it and returns its ID. called
// maps the workflow IDs in the document to those of this engine, for an import
// that asks. attach is the credential one of its nodes needs, or nil.
func (e *Engine) activate(ctx context.Context, doc map[string]any, called map[string]string, attach *attachment, progress bool) (string, error) {
	doc["settings"].(map[string]any)["saveExecutionProgress"] = progress
	if attach != nil {
		if err := attach.to(doc["nodes"].([]any), map[string]any{"id": attach.id, "name": attach.credentialType}); err != nil {
			return "", err
		}
	}
	if !e.isKilas() {
		var created struct {
			Data struct{ ID, VersionID string } `json:"data"`
		}
		if err := e.call(ctx, http.MethodPost, "/rest/workflows", doc, &created); err != nil {
			return "", err
		}
		return created.Data.ID, e.call(ctx, http.MethodPost, "/rest/workflows/"+created.Data.ID+"/activate", map[string]any{"versionId": created.Data.VersionID}, nil)
	}
	var imported struct {
		Workflow struct {
			ID            string
			LatestVersion struct{ Document map[string]any }
		}
		Unsupported []struct {
			Severity, Field, NodeName, Reason string
			CredentialTypes                   []string
		}
	}
	if err := e.call(ctx, http.MethodPost, "/api/v1/workflows/import", map[string]any{"format": "n8n", "name": doc["name"], "workflow": doc, "workflowIds": called}, &imported); err != nil {
		return "", err
	}
	for _, issue := range imported.Unsupported {
		// An import leaves credentials behind, and says so on each node.
		missing := attach != nil && issue.NodeName == attach.node && slices.Contains(issue.CredentialTypes, attach.credentialType)
		if issue.Severity == "blocking" && !missing {
			return "", fmt.Errorf("the import blocks on %s %s: %s", issue.NodeName, issue.Field, issue.Reason)
		}
	}
	path := "/api/v1/workflows/" + imported.Workflow.ID
	if attach != nil {
		draft := imported.Workflow.LatestVersion.Document
		delete(draft, "id")
		if err := attach.to(draft["nodes"].([]any), attach.id); err != nil {
			return "", err
		}
		if err := e.call(ctx, http.MethodPut, path, draft, nil); err != nil {
			return "", err
		}
	}
	return imported.Workflow.ID, e.call(ctx, http.MethodPost, path+"/activate", nil, nil)
}

// Saved counts the workload's runs the engine itself recorded as succeeded and
// everything else it recorded for it. Only on PostgreSQL.
func (e *Engine) Saved(ctx context.Context, key string) (succeeded, other int, err error) {
	statement := `SELECT count(*) FILTER (WHERE status = 'success'), count(*) FILTER (WHERE status <> 'success') FROM execution_entity WHERE "workflowId" = '` + e.ids[key] + `'`
	if e.isKilas() {
		statement = `SELECT count(*) FILTER (WHERE status = 'succeeded'), count(*) FILTER (WHERE status <> 'succeeded') FROM executions WHERE workflow_id = '` + e.ids[key] + `'`
	}
	row, err := query(ctx, e.dbName, statement)
	if err != nil {
		return 0, 0, err
	}
	_, err = fmt.Sscanf(row, "%d|%d", &succeeded, &other)
	return succeeded, other, err
}

func settled(succeeded, other, want, failed int) bool {
	return succeeded >= want && succeeded+other <= want+failed
}

// Settle waits until the engine has recorded want successful runs, so a tail
// of saving after the answer is charged to the workload that caused it. Each
// of the failed requests may have left one run more, however that ended.
func (e *Engine) Settle(ctx context.Context, key string, want, failed int) (succeeded, other int, err error) {
	if e.Database != "postgres" {
		time.Sleep(2 * time.Second)
		return 0, 0, nil
	}
	for deadline := time.Now().Add(time.Minute); ; time.Sleep(250 * time.Millisecond) {
		succeeded, other, err = e.Saved(ctx, key)
		if err != nil || settled(succeeded, other, want, failed) {
			return succeeded, other, err
		}
		if time.Now().After(deadline) {
			return succeeded, other, fmt.Errorf("%d runs stored as succeeded and %d as something else, for %d answers and %d failed requests", succeeded, other, want, failed)
		}
	}
}

// Restart stops the engine, starts it again and returns how long it took from
// the start command until the named workflow answered correctly.
func (e *Engine) Restart(ctx context.Context, workload Workload) (time.Duration, error) {
	if _, err := docker(ctx, nil, append([]string{"stop", "-t", "30"}, e.containers...)...); err != nil {
		return 0, err
	}
	payload, check, err := request(workload)
	if err != nil {
		return 0, err
	}
	client := newClient(1)
	begin := time.Now()
	if _, err := docker(ctx, nil, append([]string{"start"}, e.containers...)...); err != nil {
		return 0, err
	}
	for time.Since(begin) < 2*time.Minute {
		if err = deliver(ctx, client, e.urls[workload.Key], payload, check); err == nil {
			return time.Since(begin), nil
		}
		time.Sleep(10 * time.Millisecond)
	}
	return 0, fmt.Errorf("%s did not serve again: %w", e.Kind, err)
}

// dead says why the engine no longer runs, or nothing. It asks Docker only when
// a container's cgroup is gone, so it may be called often.
func (e *Engine) dead() error {
	if _, err := e.usage.MemoryMiB(); err == nil {
		return nil
	}
	for _, name := range e.containers {
		state, err := docker(context.Background(), nil, "inspect", "-f", "exit code {{.State.ExitCode}}, out of memory: {{.State.OOMKilled}}", name)
		if err != nil || !strings.HasPrefix(state, "exit code 0,") {
			return errors.Join(fmt.Errorf("%s stopped: %s", name, state), err)
		}
	}
	return fmt.Errorf("%s stopped", e.Kind)
}

// Stop removes the engine's containers and its database.
func (e *Engine) Stop() {
	ctx := context.Background()
	if len(e.containers) > 0 {
		_, _ = docker(ctx, nil, append([]string{"rm", "-f", "-v"}, e.containers...)...)
	}
	if e.Kind == "n8n-queue" {
		_, _ = docker(ctx, nil, "rm", "-f", "-v", prefix+"redis")
	}
	if e.Database == "postgres" {
		_, _ = query(ctx, "bench", "DROP DATABASE IF EXISTS "+e.dbName+" WITH (FORCE)")
	}
}

func request(workload Workload) ([]byte, *checker, error) {
	payload, err := json.Marshal(workload.Payload)
	if err != nil {
		return nil, nil, err
	}
	expected, err := json.Marshal(workload.Expect)
	if err != nil {
		return nil, nil, err
	}
	want, err := canonical(expected)
	return payload, &checker{want: want}, err
}

//go:build linux

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/codingagent"
	"github.com/kilaslab/kilas-flow/internal/config"
	"github.com/kilaslab/kilas-flow/internal/database"
	"github.com/kilaslab/kilas-flow/nodes"
)

const commandsOperatorKey = "kfa1_0123456789ab_commands-boot-test-operator-secret"

// workspace calls the API as one tenant's key.
type workspace struct {
	d   *agentDeployment
	key string
	// session is the cookies of somebody who signed in, instead of a key.
	session http.CookieJar
}

func (w workspace) call(method, path string, body, into any) (int, string) {
	w.d.t.Helper()
	var payload io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			w.d.t.Fatal(err)
		}
		payload = bytes.NewReader(encoded)
	}
	request, err := http.NewRequestWithContext(w.d.t.Context(), method, fmt.Sprintf("http://127.0.0.1:%d/api/v1%s", w.d.port, path), payload)
	if err != nil {
		w.d.t.Fatal(err)
	}
	request.Header.Set("Content-Type", "application/json")
	if w.key != "" {
		request.Header.Set("Authorization", "Bearer "+w.key)
	}
	response, err := (&http.Client{Jar: w.session}).Do(request)
	if err != nil {
		return 0, err.Error()
	}
	defer func() { _ = response.Body.Close() }()
	raw, _ := io.ReadAll(response.Body)
	if into != nil && response.StatusCode < 300 {
		if err := json.Unmarshal(raw, into); err != nil {
			w.d.t.Fatalf("%s %s: %v: %.300s", method, path, err, raw)
		}
	}
	return response.StatusCode, string(raw)
}

func (w workspace) save(name string, documentNodes ...map[string]any) string {
	w.d.t.Helper()
	connections := []any{}
	for index, node := range documentNodes {
		node["typeVersion"], node["position"] = 1, map[string]any{"x": 200 * index, "y": 0}
		if index > 0 {
			connections = append(connections, map[string]any{"id": fmt.Sprintf("c%d", index), "kind": "main",
				"source": map[string]any{"nodeId": documentNodes[index-1]["id"], "port": "main"}, "target": map[string]any{"nodeId": node["id"], "port": "main"}})
		}
	}
	var saved struct {
		ID string `json:"id"`
	}
	if code, body := w.call(http.MethodPost, "/workflows", map[string]any{"schemaVersion": 1, "name": name, "settings": map[string]any{}, "nodes": documentNodes, "connections": connections}, &saved); code != http.StatusCreated {
		w.d.t.Fatalf("save %s: %d %s", name, code, body)
	}
	return saved.ID
}

func (w workspace) activate(id string) {
	w.d.t.Helper()
	if code, body := w.call(http.MethodPost, "/workflows/"+id+"/activate", nil, nil); code != http.StatusOK {
		w.d.t.Fatalf("activate: %d %s", code, body)
	}
}

// run runs a workflow by hand to its end.
func (w workspace) run(server *agentProcess, id string) (status, everything string) {
	w.d.t.Helper()
	var started struct {
		ID string `json:"id"`
	}
	if code, body := w.call(http.MethodPost, "/workflows/"+id+"/run", map[string]any{}, &started); code != http.StatusAccepted {
		return "refused", body
	}
	w.d.eventually("the run", server, func() bool {
		var execution struct {
			Status string `json:"status"`
		}
		code, body := w.call(http.MethodGet, "/executions/"+started.ID, nil, &execution)
		status, everything = execution.Status, body
		return code == http.StatusOK && status != "queued" && status != "running"
	})
	return status, everything
}

func manualNode() map[string]any {
	return map[string]any{"id": "start", "name": "Start", "type": "kilasflow.manual", "parameters": map[string]any{}}
}

func commandNode(line string) map[string]any {
	return map[string]any{"id": "render", "name": "Render", "type": nodes.ExecuteCommandNodeType, "parameters": map[string]any{"command": line}}
}

// commandsDatabase is an empty database for one server.
func commandsDatabase(t *testing.T, driver string) (config.Database, []string) {
	t.Helper()
	if driver == "sqlite" {
		path := filepath.Join(t.TempDir(), "kilasflow.db")
		return config.Database{Driver: driver, DSN: path}, []string{"KILASFLOW_DATABASE_DSN=" + path}
	}
	admin := os.Getenv("KILASFLOW_TEST_POSTGRES_DSN")
	if admin == "" {
		t.Skip("set KILASFLOW_TEST_POSTGRES_DSN to run the PostgreSQL half")
	}
	location, err := url.Parse(admin)
	if err != nil {
		t.Fatal(err)
	}
	db, err := database.Open(context.Background(), config.Database{Driver: driver, DSN: admin}, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	name := fmt.Sprintf("kilasflow_commands_%d", time.Now().UnixNano())
	if err := db.Exec("CREATE DATABASE " + name).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = db.Exec("DROP DATABASE " + name + " WITH (FORCE)")
		_ = db.Close()
	})
	location.Path = "/" + name
	return config.Database{Driver: driver, DSN: location.String()}, []string{"KILASFLOW_DATABASE_DRIVER=postgres", "KILASFLOW_DATABASE_DSN=" + location.String()}
}

// Execute Command in the real binary, on each database: who has it, what a command
// finds, and what is left of it when the server is killed under it.
func TestExecuteCommandInTheRealServer(t *testing.T) {
	if testing.Short() {
		t.Skip("boots the server")
	}
	for _, driver := range []string{"sqlite", "postgres"} {
		t.Run(driver, func(t *testing.T) {
			stored, where := commandsDatabase(t, driver)
			d := &agentDeployment{t: t, binary: os.Args[0], dir: t.TempDir(), port: freeAgentPort(t)}
			boot := func(env ...string) *agentProcess {
				process := d.start("server", append(append([]string{
					"KILASFLOW_TEST_BOOT_HELPER=1", "KILASFLOW_AUTH_ENABLED=true", "KILASFLOW_AUTH_SIGNING_KEY=" + strings.Repeat("cd", 32),
					"KILASFLOW_AUTH_OPERATOR_KEY=" + commandsOperatorKey, "KILASFLOW_FILES_ROOT=" + filepath.Join(d.dir, "files"),
				}, where...), env...), "-test.run=^TestBootHelperProcess$")
				d.eventually("the server is ready", process, func() bool { return d.call(http.MethodGet, "/ready", nil, nil) == http.StatusOK })
				return process
			}
			server := boot()
			operator := workspace{d: d, key: commandsOperatorKey}
			if code, body := operator.call(http.MethodPost, "/tenants", map[string]any{"id": "acme", "name": "Acme"}, nil); code != http.StatusCreated {
				t.Fatalf("create a customer: %d %s", code, body)
			}
			keyOf := func(tenant string) workspace {
				var made struct {
					Token string `json:"token"`
				}
				if code, body := operator.call(http.MethodPost, "/tenants/"+tenant+"/api-keys", map[string]any{"label": "boot test"}, &made); code != http.StatusCreated || made.Token == "" {
					t.Fatalf("a key of %s: %d %s", tenant, code, body)
				}
				return workspace{d: d, key: made.Token}
			}
			owner, customer := keyOf("default"), keyOf("acme")

			script := "echo made > made.txt; pwd; env"
			if os.Geteuid() != 0 { // root reads every process's environment
				script += `
				server=$(sed -n 's/^PPid:[^0-9]*//p' /proc/$PPID/status); cat /proc/$PPID/environ /proc/$server/environ || echo and no more`
			}
			look := owner.save("Look", manualNode(), commandNode(script))
			status, everything := owner.run(server, look)
			if status != "succeeded" || !strings.Contains(everything, filepath.Join("files", "default")) {
				t.Fatalf("%s: %s\n%s", status, everything, server.log)
			}
			for _, secret := range []string{"KILASFLOW_AUTH", "KILASFLOW_ENCRYPTION", strings.Repeat("ab", 32), strings.Repeat("cd", 32), commandsOperatorKey} {
				if strings.Contains(everything, secret) {
					t.Errorf("the command found %q:\n%s", secret, everything)
				}
			}
			called := owner.save("Called", map[string]any{"id": "in", "name": "In", "type": nodes.ExecuteWorkflowTriggerType, "parameters": map[string]any{}}, commandNode("echo from below"))
			owner.activate(called)
			caller := owner.save("Caller", manualNode(), map[string]any{"id": "call", "name": "Call", "type": nodes.ExecuteWorkflowNodeType, "parameters": map[string]any{"workflowId": called}})
			if status, everything := owner.run(server, caller); status != "succeeded" || !strings.Contains(everything, "from below") {
				t.Errorf("through another workflow: %s: %s", status, everything)
			}
			theirs := customer.save("Theirs", manualNode(), commandNode("id"))
			if status, everything := customer.run(server, theirs); status != "refused" || !strings.Contains(everything, "node.not_available") {
				t.Errorf("a customer's command: %s: %s", status, everything)
			}

			// An endpoint whose author chose nothing may answer without storing
			// its run first. Never one with a command: it did something.
			folder := filepath.Join(d.dir, "files", "default")
			endpoint := owner.save("Endpoint",
				map[string]any{"id": "in", "name": "In", "type": "kilasflow.apiEndpoint", "parameters": map[string]any{"method": "GET", "version": "v1", "path": "/render", "options": map[string]any{"execution": "automatic"}}},
				commandNode("echo $$ >> started.txt; test -f go || sleep 300; echo done"),
				map[string]any{"id": "out", "name": "Out", "type": "kilasflow.respondToWebhook", "parameters": map[string]any{"respondWith": "json", "responseBody": `{"ok":true}`}})
			owner.activate(endpoint)
			var listing struct {
				BaseURL string `json:"baseUrl"`
			}
			owner.call(http.MethodGet, "/endpoints", nil, &listing)
			base := strings.TrimSuffix(listing.BaseURL[strings.Index(listing.BaseURL, "/endpoints/"):], "/")
			go func() {
				if response, err := http.Get(fmt.Sprintf("http://127.0.0.1:%d%s/v1/render", d.port, base)); err == nil {
					_ = response.Body.Close()
				}
			}()
			started := func() []int {
				raw, _ := os.ReadFile(filepath.Join(folder, "started.txt"))
				var pids []int
				for _, field := range strings.Fields(string(raw)) {
					var pid int
					_, _ = fmt.Sscan(field, &pid)
					pids = append(pids, pid)
				}
				return pids
			}
			d.eventually("the command is under way", server, func() bool { return len(started()) == 1 })
			_ = server.command.Process.Kill()
			<-server.exited
			ended := time.Now().Add(15 * time.Second)
			for syscall.Kill(started()[0], 0) == nil {
				if time.Now().After(ended) {
					t.Fatal("the command outlived the server")
				}
				time.Sleep(20 * time.Millisecond)
			}
			db, err := database.Open(context.Background(), stored, slog.New(slog.DiscardHandler))
			if err != nil {
				t.Fatal(err)
			}
			// The lease of a dead process runs out by itself; this is that moment.
			held := db.Exec("UPDATE executions SET lease_expires_at = ? WHERE status = 'running' AND lease_owner <> ''", time.Now().Add(-time.Second).UTC())
			if held.Error != nil || held.RowsAffected != 1 {
				t.Errorf("the kill left %d runs held (%v), want the one", held.RowsAffected, held.Error)
			}
			_ = db.Close()
			if err := os.WriteFile(filepath.Join(folder, "go"), nil, 0o644); err != nil {
				t.Fatal(err)
			}

			// The same database under a server that grants the customer the node.
			server = boot("KILASFLOW_NODES_GRANT=" + nodes.ExecuteCommandNodeType + "=acme")
			d.eventually("the run is executed again", server, func() bool {
				var page struct {
					Items []struct {
						Status string `json:"status"`
					} `json:"items"`
				}
				owner.call(http.MethodGet, "/executions?limit=10&workflowId="+endpoint, nil, &page)
				return len(page.Items) == 1 && page.Items[0].Status == "succeeded"
			})
			if len(started()) != 2 {
				t.Errorf("the command was started %d times, want once before the kill and once after", len(started()))
			}
			confined := confinesHere(t)
			status, everything = customer.run(server, theirs)
			switch {
			case confined == nil && status != "succeeded":
				t.Errorf("granted: %s: %s", status, everything)
			case confined != nil && (status != "failed" || !strings.Contains(everything, confined.Error())):
				t.Errorf("granted, on a machine that cannot confine it: %s: %s", status, everything)
			}
			server.stop(t)

			// Switched off, the stored workflow fails saying how to switch it on.
			server = boot("KILASFLOW_COMMANDS_MODE=off")
			if status, everything := owner.run(server, look); status != "failed" || !strings.Contains(everything, "KILASFLOW_COMMANDS_MODE") {
				t.Errorf("switched off: %s: %s", status, everything)
			}
			server.stop(t)

			// Without sign-in it runs only when the operator says so.
			anybody := workspace{d: d, key: ""}
			server = boot("KILASFLOW_AUTH_ENABLED=false")
			if status, everything := anybody.run(server, look); status != "failed" || !strings.Contains(everything, "KILASFLOW_AUTH_ENABLED") {
				t.Errorf("without sign-in: %s: %s", status, everything)
			}
			server.stop(t)
			server = boot("KILASFLOW_AUTH_ENABLED=false", "KILASFLOW_COMMANDS_MODE=on")
			if status, everything := anybody.run(server, look); status != "succeeded" {
				t.Errorf("without sign-in, switched on: %s: %s", status, everything)
			}
		})
	}
}

// A new server asks for a sign-in before it has an owner, and "everybody signs in"
// alone must not open the node to its first visitor.
func TestExecuteCommandWaitsForTheOwnerOfANewServer(t *testing.T) {
	if testing.Short() {
		t.Skip("boots a server")
	}
	d := &agentDeployment{t: t, binary: os.Args[0], dir: t.TempDir(), port: freeAgentPort(t)}
	files := filepath.Join(d.dir, "files")
	server := d.start("server", []string{
		"KILASFLOW_TEST_BOOT_HELPER=1", "KILASFLOW_AUTH_ENABLED=auto", "KILASFLOW_FILES_ROOT=" + files,
		"KILASFLOW_DATABASE_DSN=" + filepath.Join(d.dir, "kilasflow.db"),
	}, "-test.run=^TestBootHelperProcess$")
	d.eventually("the server is ready", server, func() bool { return d.call(http.MethodGet, "/ready", nil, nil) == http.StatusOK })
	if !strings.Contains(server.log.String(), "available=false") {
		t.Errorf("the node is there before the owner:\n%s", server.log)
	}
	visitor := workspace{d: d}
	refused := func(when string, calls ...[2]string) {
		t.Helper()
		for _, call := range calls {
			if code, body := visitor.call(call[0], call[1], map[string]any{"schemaVersion": 1, "name": "x", "nodes": []any{}, "connections": []any{}, "settings": map[string]any{}}, nil); code != http.StatusUnauthorized {
				t.Errorf("%s, a visitor's %s %s: %d %s", when, call[0], call[1], code, body)
			}
		}
	}
	refused("without an owner", [2]string{http.MethodPost, "/workflows"}, [2]string{http.MethodGet, "/node-types"})

	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	owner := workspace{d: d, session: jar}
	if code, body := owner.call(http.MethodPost, "/setup/owner", map[string]any{"email": "owner@example.com", "password": "a-long-password-1"}, nil); code >= 300 {
		t.Fatalf("create the owner: %d %s", code, body)
	}
	id := owner.save("Mark", manualNode(), commandNode("echo made >> made.txt"))
	refused("with one", [2]string{http.MethodPost, "/workflows/" + id + "/run"}, [2]string{http.MethodPost, "/workflows"})
	if status, everything := owner.run(server, id); status != "succeeded" {
		t.Fatalf("the owner's command: %s %s", status, everything)
	}
	if made, err := os.ReadFile(filepath.Join(files, "default", "made.txt")); err != nil || string(made) != "made\n" {
		t.Errorf("made %q, %v; want the owner's one run", made, err)
	}
}

// What a visitor left on a server that asked nobody to sign in outlives the owner's
// arrival: a workflow, a run that waits, an API key. None of it gets a command by it.
func TestExecuteCommandStaysOffWhereAnybodyCouldEdit(t *testing.T) {
	if testing.Short() {
		t.Skip("boots a server three times")
	}
	d := &agentDeployment{t: t, binary: os.Args[0], dir: t.TempDir(), port: freeAgentPort(t)}
	files := filepath.Join(d.dir, "files")
	boot := func(name string, settings ...string) *agentProcess {
		t.Helper()
		server := d.start(name, append([]string{
			"KILASFLOW_TEST_BOOT_HELPER=1", "KILASFLOW_FILES_ROOT=" + files, "KILASFLOW_DATABASE_DSN=" + filepath.Join(d.dir, "kilasflow.db"),
		}, settings...), "-test.run=^TestBootHelperProcess$")
		d.eventually("the server is ready", server, func() bool { return d.call(http.MethodGet, "/ready", nil, nil) == http.StatusOK })
		return server
	}
	open := boot("open", "KILASFLOW_AUTH_ENABLED=false")
	visitor := workspace{d: d}
	planted := visitor.save("Planted", manualNode(), commandNode("echo planted >> ran.txt"))
	waiting := visitor.save("Waiting", manualNode(),
		map[string]any{"id": "wait", "name": "Wait", "type": "kilasflow.wait", "parameters": map[string]any{"resume": "timeInterval", "amount": 10, "unit": "seconds"}},
		commandNode("echo waited >> ran.txt"))
	var key struct {
		Token string `json:"token"`
	}
	if code, body := visitor.call(http.MethodPost, "/api-keys", map[string]any{"label": "visitor"}, &key); code != http.StatusCreated || key.Token == "" {
		t.Fatalf("make a key: %d %s", code, body)
	}
	var waits struct {
		ID string `json:"id"`
	}
	if code, body := visitor.call(http.MethodPost, "/workflows/"+waiting+"/run", map[string]any{}, &waits); code != http.StatusAccepted {
		t.Fatalf("start the run that waits: %d %s", code, body)
	}
	open.stop(t)

	server := boot("claimed", "KILASFLOW_AUTH_ENABLED=auto")
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	owner := workspace{d: d, session: jar}
	_, code, _ := strings.Cut(server.log.String(), "/setup#")
	code, _, _ = strings.Cut(code, "\n")
	if status, body := owner.call(http.MethodPost, "/setup/owner", map[string]any{"email": "owner@example.com", "password": "a-long-password-1", "code": strings.Trim(code, "\" ")}, nil); status >= 300 {
		t.Fatalf("create the owner: %d %s", status, body)
	}
	withKey := workspace{d: d, key: key.Token}
	for who, try := range map[string]func() (string, string){
		"the visitor's workflow": func() (string, string) { return withKey.run(server, planted) },
		"the visitor's key": func() (string, string) {
			return withKey.run(server, withKey.save("New", manualNode(), commandNode("echo key >> ran.txt")))
		},
		"the owner": func() (string, string) {
			return owner.run(server, owner.save("Own", manualNode(), commandNode("echo own >> ran.txt")))
		},
	} {
		if status, everything := try(); status == "succeeded" || !strings.Contains(everything, "KILASFLOW_COMMANDS_MODE=on") {
			t.Errorf("%s, before the operator said that commands may run: %s %s", who, status, everything)
		}
	}
	d.eventually("the waiting run ends", server, func() bool {
		var execution struct {
			Status string `json:"status"`
		}
		status, _ := owner.call(http.MethodGet, "/executions/"+waits.ID, nil, &execution)
		return status == http.StatusOK && execution.Status == "failed"
	})
	if ran, err := os.ReadFile(filepath.Join(files, "default", "ran.txt")); err == nil {
		t.Errorf("commands ran: %s", ran)
	}
	server.stop(t)

	// The operator looked it over.
	server = boot("looked over", "KILASFLOW_AUTH_ENABLED=auto", "KILASFLOW_COMMANDS_MODE=on")
	if status, everything := owner.run(server, owner.save("Own", manualNode(), commandNode("echo own >> ran.txt"))); status != "succeeded" {
		t.Errorf("the owner's command, switched on: %s %s", status, everything)
	}
}

// confinesHere is why this machine cannot confine a customer's command, or nil.
func confinesHere(t *testing.T) error {
	t.Helper()
	return codingagent.ProgramConfinement()
}

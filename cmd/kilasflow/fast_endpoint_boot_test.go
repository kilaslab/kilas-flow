//go:build linux

package main

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/config"
	"github.com/kilaslab/kilas-flow/internal/database"
)

// A fast endpoint in the real binary, through the two ways a server ends. A
// kill loses the requests in flight, as the editor says it does, and nothing
// else: every run that was answered a moment before is stored, none is left
// half written, and the restarted server serves on. A stop loses nothing.
func TestAFastEndpointAcrossAKillAndAStop(t *testing.T) {
	acrossAKillAndAStop(t, "fast")
}

// An endpoint whose author chose nothing loses nothing in a kill either: its
// request had an effect, so its run was stored before, and is run again.
func TestAnAutomaticEndpointAcrossAKillAndAStop(t *testing.T) {
	acrossAKillAndAStop(t, "automatic")
}

func acrossAKillAndAStop(t *testing.T, execution string) {
	if testing.Short() {
		t.Skip("boots the server twice")
	}
	var reached atomic.Int64
	release := make(chan struct{})
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/slow" {
			reached.Add(1)
			select {
			case <-release:
			case <-r.Context().Done():
			}
		}
		_, _ = io.WriteString(w, `{"ok":true}`)
	}))
	defer upstream.Close()

	d := &agentDeployment{t: t, binary: os.Args[0], dir: t.TempDir(), port: freeAgentPort(t)}
	boot := func() *agentProcess {
		process := d.start("server", []string{
			"KILASFLOW_TEST_BOOT_HELPER=1", "KILASFLOW_LOG_LEVEL=warn", "KILASFLOW_AUTH_ENABLED=false",
			"KILASFLOW_OUTBOUND_ALLOWED_PRIVATE_ENDPOINTS=" + strings.TrimPrefix(upstream.URL, "http://"),
		}, "-test.run=^TestBootHelperProcess$")
		d.eventually("the server is ready", process, func() bool { return d.call(http.MethodGet, "/ready", nil, nil) == http.StatusOK })
		return process
	}
	server := boot()

	deploy := func(name string, middle ...any) string {
		nodes := []any{map[string]any{"id": "in", "name": "In", "type": "kilasflow.apiEndpoint", "typeVersion": 1, "position": map[string]any{"x": 0, "y": 0},
			"parameters": map[string]any{"method": "GET", "version": "v1", "path": "/" + name, "options": map[string]any{"execution": execution}}}}
		nodes = append(nodes, middle...)
		nodes = append(nodes, map[string]any{"id": "out", "name": "Out", "type": "kilasflow.respondToWebhook", "typeVersion": 1, "position": map[string]any{"x": 400, "y": 0},
			"parameters": map[string]any{"respondWith": "json", "responseBody": `{"ok":true}`}})
		connections := []any{}
		for index := range len(nodes) - 1 {
			connections = append(connections, map[string]any{"id": fmt.Sprintf("c%d", index), "kind": "main",
				"source": map[string]any{"nodeId": nodes[index].(map[string]any)["id"], "port": "main"},
				"target": map[string]any{"nodeId": nodes[index+1].(map[string]any)["id"], "port": "main"}})
		}
		var saved struct {
			ID string `json:"id"`
		}
		if code := d.call(http.MethodPost, "/workflows", map[string]any{"schemaVersion": 1, "name": name, "settings": map[string]any{}, "nodes": nodes, "connections": connections}, &saved); code != http.StatusCreated {
			t.Fatalf("create %s: %d", name, code)
		}
		if code := d.call(http.MethodPost, "/workflows/"+saved.ID+"/activate", nil, nil); code != http.StatusOK {
			t.Fatalf("activate %s: %d", name, code)
		}
		return saved.ID
	}
	quick := deploy("quick")
	slow := deploy("slow", map[string]any{"id": "ask", "name": "Ask", "type": "kilasflow.httpRequest", "typeVersion": 1,
		"position": map[string]any{"x": 200, "y": 0}, "parameters": map[string]any{"method": "GET", "url": upstream.URL + "/slow"}})
	var listing struct {
		BaseURL string `json:"baseUrl"`
	}
	d.call(http.MethodGet, "/endpoints", nil, &listing)
	base := listing.BaseURL[strings.Index(listing.BaseURL, "/endpoints/"):]
	get := func(name string) int {
		response, err := http.Get(fmt.Sprintf("http://127.0.0.1:%d%s/v1/%s", d.port, strings.TrimSuffix(base, "/"), name))
		if err != nil {
			return 0
		}
		defer func() { _ = response.Body.Close() }()
		_, err = io.Copy(io.Discard, response.Body)
		if err != nil {
			return 0
		}
		return response.StatusCode
	}
	stored := func(workflowID string) map[string]int {
		var page struct {
			Items []struct {
				Status string `json:"status"`
			} `json:"items"`
		}
		if code := d.call(http.MethodGet, "/executions?limit=100&workflowId="+workflowID, nil, &page); code != http.StatusOK {
			t.Fatalf("list the runs: %d", code)
		}
		statuses := map[string]int{}
		for _, item := range page.Items {
			statuses[item.Status]++
		}
		return statuses
	}

	for range 20 {
		if status := get("quick"); status != http.StatusOK {
			t.Fatalf("quick answered %d:\n%s", status, server.log)
		}
	}
	d.eventually("the answered runs are stored", server, func() bool { return stored(quick)["succeeded"] == 20 })

	inFlight := make(chan int, 3)
	for range 3 {
		go func() { inFlight <- get("slow") }()
	}
	d.eventually("the slow requests are under way", server, func() bool { return reached.Load() == 3 })
	if err := server.command.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	<-server.exited
	for range 3 {
		if status := <-inFlight; status != 0 {
			t.Errorf("a request the server died under got %d", status)
		}
	}

	if execution != "fast" {
		// The leases of a dead process run out by themselves; this is that
		// moment, without the wait.
		db, err := database.Open(context.Background(), config.Database{Driver: "sqlite", DSN: filepath.Join(d.dir, "server", "kilasflow.db")}, slog.New(slog.DiscardHandler))
		if err != nil {
			t.Fatal(err)
		}
		held := db.Exec("UPDATE executions SET lease_expires_at = ? WHERE status = 'running' AND lease_owner <> ''", time.Now().Add(-time.Second).UTC())
		if held.Error != nil || held.RowsAffected != 3 {
			t.Errorf("the kill left %d runs held (%v), want the three in flight", held.RowsAffected, held.Error)
		}
		if err := db.Close(); err != nil {
			t.Fatal(err)
		}
	}
	server = boot()
	if got := stored(quick); got["succeeded"] != 20 || len(got) != 1 {
		t.Errorf("after the kill %v runs are stored, want the 20 that were answered", got)
	}
	finished := 1
	if execution == "fast" {
		if got := stored(slow); len(got) != 0 {
			t.Errorf("the lost requests left %v behind, want nothing", got)
		}
	} else {
		finished += 3
		d.eventually("the three runs are executed again", server, func() bool { return reached.Load() == 6 })
	}
	if status := get("quick"); status != http.StatusOK {
		t.Errorf("after the restart quick answered %d", status)
	}

	before := reached.Load()
	go func() { inFlight <- get("slow") }()
	d.eventually("the slow request is under way", server, func() bool { return reached.Load() == before+1 })
	stopping := make(chan struct{})
	go func() {
		defer close(stopping)
		server.stop(t)
	}()
	time.Sleep(300 * time.Millisecond)
	close(release)
	if status := <-inFlight; status != http.StatusOK {
		t.Errorf("the request a stop found under way got %d:\n%s", status, server.log)
	}
	<-stopping
	boot()
	if got := stored(slow); got["succeeded"] != finished || len(got) != 1 {
		t.Errorf("after the stop %v runs are stored, want the %d it waited for", got, finished)
	}
	if got := stored(quick); got["succeeded"] != 21 {
		t.Errorf("after the stop %v quick runs are stored, want 21", got)
	}
}

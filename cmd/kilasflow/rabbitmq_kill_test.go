package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"

	"github.com/kilaslab/kilas-flow/internal/config"
	"github.com/kilaslab/kilas-flow/internal/consumer/consumertest"
	"github.com/kilaslab/kilas-flow/internal/database"
	"github.com/kilaslab/kilas-flow/internal/rabbitmq/rabbittest"
)

// killableServer is the built binary on a database that outlives it.
type killableServer struct {
	t        *testing.T
	binary   string
	dir      string
	port     int
	database config.Database
	allowed  string
	process  *exec.Cmd
	log      *consumertest.Log
}

func (s *killableServer) start() {
	s.t.Helper()
	s.log = &consumertest.Log{}
	s.process = exec.Command(s.binary, "serve")
	s.process.Dir = s.dir
	s.process.Env = []string{
		"PATH=" + os.Getenv("PATH"), "HOME=" + s.dir, "TMPDIR=" + os.TempDir(),
		"KILASFLOW_SERVER_HOST=127.0.0.1", "KILASFLOW_SERVER_PORT=" + strconv.Itoa(s.port),
		"KILASFLOW_DATABASE_DRIVER=" + s.database.Driver, "KILASFLOW_DATABASE_DSN=" + s.database.DSN,
		"KILASFLOW_AUTH_ENABLED=false", "KILASFLOW_ENCRYPTION_KEY=" + base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{7}, 32)),
		"KILASFLOW_OUTBOUND_ALLOWED_PRIVATE_ENDPOINTS=" + s.allowed,
	}
	s.process.Stdout, s.process.Stderr = s.log, s.log
	if err := s.process.Start(); err != nil {
		s.t.Fatal(err)
	}
	s.waitFor("the server to answer", func() bool {
		response, err := http.Get(fmt.Sprintf("http://127.0.0.1:%d/readyz", s.port))
		if err != nil {
			return false
		}
		_ = response.Body.Close()
		return response.StatusCode == http.StatusOK
	})
}

// kill ends the process as the kernel does when memory runs out.
func (s *killableServer) kill() {
	_ = s.process.Process.Kill()
	_ = s.process.Wait()
}

func (s *killableServer) waitFor(what string, reached func() bool) {
	s.t.Helper()
	deadline := time.Now().Add(90 * time.Second)
	for !reached() {
		if time.Now().After(deadline) {
			s.t.Fatalf("waited for %s; the server's log:\n%s", what, s.log)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func (s *killableServer) post(path string, body any) map[string]any {
	s.t.Helper()
	payload, _ := json.Marshal(body)
	response, err := http.Post(fmt.Sprintf("http://127.0.0.1:%d/api/v1%s", s.port, path), "application/json", bytes.NewReader(payload))
	if err != nil {
		s.t.Fatal(err)
	}
	defer response.Body.Close()
	answer, _ := io.ReadAll(response.Body)
	var decoded map[string]any
	if err := json.Unmarshal(answer, &decoded); err != nil || response.StatusCode >= 300 {
		s.t.Fatalf("POST %s = %d: %s", path, response.StatusCode, answer)
	}
	return decoded
}

// The server dies while it consumes, with a run stored whose message was not
// acknowledged as likely as not. Started again, it runs every message, and none
// that has an ID twice.
func TestAKilledServerLosesNoRabbitMQMessage(t *testing.T) {
	if testing.Short() {
		t.Skip("builds and starts the binary")
	}
	rabbittest.Start(t)
	binary := filepath.Join(t.TempDir(), "kilasflow")
	if output, err := exec.CommandContext(t.Context(), "go", "build", "-o", binary, ".").CombinedOutput(); err != nil {
		t.Fatalf("build the binary: %v\n%s", err, output)
	}
	for _, driver := range []string{"sqlite", "postgres"} {
		t.Run(driver, func(t *testing.T) {
			// Most of the time is spent waiting for the dead process's lease.
			t.Parallel()
			const count = 1500
			broker := rabbittest.Start(t)
			listener, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			server := &killableServer{t: t, binary: binary, dir: t.TempDir(), port: listener.Addr().(*net.TCPAddr).Port, allowed: broker.Endpoint(), database: consumertest.Settings(t, driver)}
			_ = listener.Close()
			server.start()
			t.Cleanup(server.kill)

			fields := map[string]string{"hostname": broker.Host, "port": broker.Port, "username": broker.User, "password": broker.Pass, "vhost": "/", "ssl": "false"}
			if tested := server.post("/credential-types/rabbitmq/test", map[string]any{"fields": fields}); tested["ok"] != true {
				t.Fatalf("credential test = %v", tested)
			}
			credential := server.post("/credentials", map[string]any{"name": "RabbitMQ", "type": "rabbitmq", "fields": fields})
			queue := broker.Queue(nil)
			workflow := server.post("/workflows", map[string]any{
				"schemaVersion": 1, "name": "Orders", "connections": []any{}, "settings": map[string]any{},
				"nodes": []any{map[string]any{
					"id": "in", "name": "RabbitMQ Trigger", "type": "kilasflow.rabbitmqTrigger", "typeVersion": 1, "position": map[string]any{"x": 0, "y": 0},
					"parameters": map[string]any{"queue": queue}, "credentials": map[string]any{"rabbitmq": credential["id"]},
				}},
			})
			server.post("/workflows/"+workflow["id"].(string)+"/activate", map[string]any{})

			db, err := database.Open(context.Background(), server.database, slog.New(slog.NewTextHandler(io.Discard, nil)))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = db.Close() })
			runs := func() (contents map[string]int, total int) {
				var inputs [][]byte
				if err := db.DB.Table("executions").Where("\"trigger\" = 'queue'").Pluck("input", &inputs).Error; err != nil {
					t.Fatal(err)
				}
				contents = map[string]int{}
				for _, input := range inputs {
					var item struct{ Content string }
					if err := json.Unmarshal(input, &item); err != nil {
						t.Fatal(err)
					}
					contents[item.Content]++
				}
				return contents, len(inputs)
			}
			stored := func() int { _, total := runs(); return total }

			messages := make([]amqp.Publishing, count)
			for number := range messages {
				messages[number] = amqp.Publishing{MessageId: strconv.Itoa(number), Body: []byte(strconv.Itoa(number))}
			}
			broker.Publish(queue, messages...)
			server.waitFor("some runs", func() bool { return stored() > 50 })
			server.kill()
			if got := stored(); got >= count {
				t.Fatalf("all %d messages were stored before the server died", got)
			}
			server.start()
			server.waitFor("the rest of the runs", func() bool { return stored() >= count })
			broker.WaitEmpty(queue)
			contents, total := runs()
			if len(contents) != count || total != count {
				t.Errorf("%d runs of %d messages, want one for each of %d", total, len(contents), count)
			}

			// Asked to stop, it leaves the broker and its lease behind.
			_ = server.process.Process.Signal(os.Interrupt)
			_ = server.process.Wait()
			var leased int64
			if err := db.DB.Table("poll_cursors").Where("lease_owner <> ''").Count(&leased).Error; err != nil || leased != 0 {
				t.Errorf("%d leases were kept after a clean stop (%v)", leased, err)
			}
			if _, consumers := broker.Depth(queue); consumers != 0 {
				t.Errorf("%d consumers are left", consumers)
			}
		})
	}
}

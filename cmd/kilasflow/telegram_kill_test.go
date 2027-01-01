package main

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/consumer/consumertest"
	"github.com/kilaslab/kilas-flow/internal/database"
)

// botAPI is a Bot API with one bot. It holds a call until an update arrives, ends
// the older of two calls with a conflict, and sends an update again until a higher
// offset confirms it.
type botAPI struct {
	*httptest.Server
	mu        sync.Mutex
	waiting   []int
	news      chan struct{}
	ended     chan struct{}
	conflicts int
}

func newBotAPI(t *testing.T) *botAPI {
	api := &botAPI{news: make(chan struct{})}
	api.Server = httptest.NewServer(http.HandlerFunc(api.serve))
	t.Cleanup(api.Close)
	return api
}

func (api *botAPI) serve(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	var asked struct{ Offset, Timeout int }
	_ = json.NewDecoder(r.Body).Decode(&asked)
	if !strings.HasSuffix(r.URL.Path, "/getUpdates") {
		_, _ = w.Write([]byte(`{"ok":true,"result":true}`))
		return
	}
	ended := make(chan struct{})
	api.mu.Lock()
	if api.ended != nil {
		close(api.ended)
	}
	api.ended = ended
	api.waiting = slices.DeleteFunc(api.waiting, func(id int) bool { return id < asked.Offset })
	api.mu.Unlock()
	defer func() {
		api.mu.Lock()
		defer api.mu.Unlock()
		if api.ended == ended {
			api.ended = nil
		}
	}()
	timeout := time.After(time.Duration(asked.Timeout) * time.Second)
	for over := false; ; {
		api.mu.Lock()
		result, news := []map[string]any{}, api.news
		for _, id := range api.waiting {
			result = append(result, map[string]any{"update_id": id, "message": map[string]any{"text": "hello"}})
		}
		api.mu.Unlock()
		if over || len(result) > 0 {
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": result})
			return
		}
		select {
		case <-news:
		case <-r.Context().Done():
			return
		case <-timeout:
			over = true
		case <-ended:
			api.mu.Lock()
			api.conflicts++
			api.mu.Unlock()
			w.WriteHeader(http.StatusConflict)
			_, _ = w.Write([]byte(`{"ok":false,"error_code":409,"description":"Conflict: terminated by other getUpdates request"}`))
			return
		}
	}
}

func (api *botAPI) send(ids ...int) {
	api.mu.Lock()
	defer api.mu.Unlock()
	api.waiting = append(api.waiting, ids...)
	close(api.news)
	api.news = make(chan struct{})
}

func (api *botAPI) state() (left, conflicts int, asked bool) {
	api.mu.Lock()
	defer api.mu.Unlock()
	return len(api.waiting), api.conflicts, api.ended != nil
}

// Of two servers on one database one polls the bot. When it is killed or stopped,
// the other goes on, and every update starts one run.
func TestTwoServersPollATelegramBotOneAtATime(t *testing.T) {
	if testing.Short() {
		t.Skip("builds and starts the binary")
	}
	settings := consumertest.Settings(t, "postgres")
	binary := filepath.Join(t.TempDir(), "kilasflow")
	if output, err := exec.CommandContext(t.Context(), "go", "build", "-o", binary, ".").CombinedOutput(); err != nil {
		t.Fatalf("build the binary: %v\n%s", err, output)
	}
	bot := newBotAPI(t)
	servers := make([]*killableServer, 2)
	for index := range servers {
		listener, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		servers[index] = &killableServer{t: t, binary: binary, dir: t.TempDir(), port: listener.Addr().(*net.TCPAddr).Port, allowed: strings.TrimPrefix(bot.URL, "http://"), database: settings}
		_ = listener.Close()
		servers[index].start()
		t.Cleanup(servers[index].kill)
	}
	first, second := servers[0], servers[1]
	db, err := database.Open(context.Background(), settings, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	runs := func() (ids []int) {
		var inputs [][]byte
		if err := db.DB.Table("executions").Pluck("input", &inputs).Error; err != nil {
			t.Fatal(err)
		}
		for _, input := range inputs {
			var update struct {
				ID int `json:"update_id"`
			}
			if err := json.Unmarshal(input, &update); err != nil {
				t.Fatal(err)
			}
			ids = append(ids, update.ID)
		}
		slices.Sort(ids)
		return ids
	}
	confirmed := func() bool { left, _, _ := bot.state(); return left == 0 }
	polled := func() bool { _, _, asked := bot.state(); return asked }

	credential := first.post("/credentials", map[string]any{"name": "Bot", "type": "telegramApi", "fields": map[string]string{"accessToken": "123:ABC", "baseUrl": bot.URL}})
	workflow := first.post("/workflows", map[string]any{
		"schemaVersion": 1, "name": "Bot", "connections": []any{}, "settings": map[string]any{},
		"nodes": []any{map[string]any{
			"id": "in", "name": "Telegram Trigger", "type": "kilasflow.telegramTrigger", "typeVersion": 1, "position": map[string]any{"x": 0, "y": 0},
			"parameters": map[string]any{"path": "bot", "updates": []any{"message"}, "delivery": "polling"}, "credentials": map[string]any{"telegramApi": credential["id"]},
		}},
	})
	activate := "/workflows/" + workflow["id"].(string)
	first.post(activate+"/activate", map[string]any{})
	bot.send(1, 2, 3)
	first.waitFor("the first updates", confirmed)
	// Two looks of the other server, which began before the workflow was active.
	time.Sleep(11 * time.Second)
	if _, conflicts, asked := bot.state(); conflicts != 0 || !asked {
		t.Errorf("%d conflicts, and the bot is polled: %v; want one server that polls", conflicts, asked)
	}

	polling, other := first, second
	if strings.Contains(second.log.String(), "polling Telegram for updates") {
		polling, other = second, first
	}
	polling.kill()
	bot.send(4, 5)
	other.waitFor("the other server to take over", confirmed)

	// Back again, it leaves the bot to the one that has it, until that one stops.
	polling.start()
	time.Sleep(6 * time.Second)
	stopped := time.Now()
	_ = other.process.Process.Signal(os.Interrupt)
	_ = other.process.Wait()
	bot.send(6)
	polling.waitFor("the restarted server to take over", confirmed)
	if took := time.Since(stopped); took > 20*time.Second {
		t.Errorf("it took %s after a clean stop, want the lease given back", took)
	}

	// Switched off, nobody polls, and what comes waits for the workflow.
	polling.post(activate+"/deactivate", map[string]any{})
	polling.waitFor("the poll to end", func() bool { return !polled() })
	bot.send(7)
	time.Sleep(6 * time.Second)
	if polled() {
		t.Error("a bot is polled whose workflow is switched off")
	}
	polling.post(activate+"/activate", map[string]any{})
	polling.waitFor("the update that waited", confirmed)

	if got, want := runs(), []int{1, 2, 3, 4, 5, 6, 7}; !slices.Equal(got, want) {
		t.Errorf("runs of the updates %v, want %v", got, want)
	}
	if _, conflicts, _ := bot.state(); conflicts != 0 {
		t.Errorf("%d calls ended with a conflict", conflicts)
	}
}

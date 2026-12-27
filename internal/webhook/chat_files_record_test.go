package webhook_test

// Where the files of a public chat message are, from the moment the server
// takes the message until its run is deleted: in binary storage, under the
// run, and never in the database. Every case runs on SQLite, and on PostgreSQL
// when KILASFLOW_TEST_POSTGRES_DSN is set, and reads the whole database back
// rather than the columns the code is known to write.

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/danielgtaylor/huma/v2/humatest"

	"github.com/kilaslab/kilas-flow/internal/api/handlers"
	"github.com/kilaslab/kilas-flow/internal/binary"
	"github.com/kilaslab/kilas-flow/internal/chatfiles"
	"github.com/kilaslab/kilas-flow/internal/config"
	"github.com/kilaslab/kilas-flow/internal/database"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/webhook"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// uploadedText is what a visitor uploads: long enough that neither it nor its
// base64 can be in the database by chance.
const uploadedText = "a visitor's private invoice, number 4711-0815, which only binary storage may hold"

type fixedTenant struct{ scope repository.TenantScope }

func (tenant fixedTenant) Resolve(context.Context) repository.TenantScope { return tenant.scope }

// fileSite is a chat site whose database, file storage and executions API a
// test can look into.
type fileSite struct {
	chatSite
	files      *binary.FileStore
	root       string
	executions *repository.GORMExecutionStore
	api        humatest.TestAPI
}

func newFileSite(t *testing.T, db *database.DB, tenant repository.TenantScope) fileSite {
	t.Helper()
	root := t.TempDir()
	files, err := binary.NewFileStore(root, 4<<10)
	if err != nil {
		t.Fatalf("NewFileStore() error = %v", err)
	}
	h := newHarnessConfigured(t, db, tenant, func(deps *engine.ServiceDeps) { deps.Binaries = files })
	triggers := webhook.NewRegistry()
	if err := nodes.RegisterTriggerKinds(triggers); err != nil {
		t.Fatalf("RegisterTriggerKinds() error = %v", err)
	}
	boundary := webhook.NewHandler(h.workflows, h.runner, h.credentials, h.broker, webhook.Limits{
		MaxBodyBytes: 64 << 10, ResponseTimeout: 10 * time.Second, ChatTimeout: 10 * time.Second,
	}).WithTriggers(triggers).WithBinaries(files)
	executions := repository.NewExecutionStore(db.DB)
	_, api := humatest.New(t)
	handlers.NewExecutions(h.runtime, executions, h.broker, fixedTenant{tenant}, h.registry).WithBinaries(files).Register(api)
	return fileSite{chatSite: chatSite{harness: h, boundary: boundary}, files: files, root: root, executions: executions, api: api}
}

func eachFileSite(t *testing.T, check func(t *testing.T, site fileSite)) {
	t.Run("sqlite", func(t *testing.T) {
		quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
		db, err := database.Open(context.Background(), config.Database{Driver: "sqlite", DSN: filepath.Join(t.TempDir(), "files.db")}, quiet)
		if err != nil {
			t.Fatalf("Open() error = %v", err)
		}
		t.Cleanup(func() { _ = db.Close() })
		if err := database.Migrate(db, quiet); err != nil {
			t.Fatalf("Migrate() error = %v", err)
		}
		check(t, newFileSite(t, db, repository.TenantScope{ID: repository.DefaultTenantID}))
	})
	t.Run("postgres", func(t *testing.T) {
		tenant := repository.TenantScope{ID: "chat-files-record"}
		db, _ := splitPostgres(t, tenant)
		check(t, newFileSite(t, db, tenant))
	})
}

// upload is a message with one text file.
func upload(address, session, contents string) *http.Request {
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	_ = writer.WriteField("action", "sendMessage")
	_ = writer.WriteField("sessionId", session)
	_ = writer.WriteField("chatInput", "see attached")
	header := textproto.MIMEHeader{}
	header.Set("Content-Disposition", `form-data; name="files"; filename="invoice.txt"`)
	header.Set("Content-Type", "text/plain")
	part, _ := writer.CreatePart(header)
	_, _ = part.Write([]byte(contents))
	_ = writer.Close()
	request := httptest.NewRequest(http.MethodPost, address, &body)
	request.Header.Set("Content-Type", writer.FormDataContentType())
	return request
}

func (site fileSite) activateChat(t *testing.T, options map[string]any, extra ...workflow.Node) (workflow.StoredWorkflow, string) {
	t.Helper()
	merged := map[string]any{"allowFileUploads": true}
	for key, value := range options {
		merged[key] = value
	}
	if len(extra) == 0 {
		extra = []workflow.Node{replyNode("reply", "got it")}
	}
	stored := site.activate(t, chatDocument("Files", publicChat(merged, nil), extra...))
	return stored, site.url(t, stored)
}

// queueUpload sends a message with a file and returns its run while no worker
// has claimed it. The caller finishes the run through finish.
func (site fileSite) queueUpload(t *testing.T, address string) (executionID string, answered <-chan *httptest.ResponseRecorder) {
	t.Helper()
	before := site.queuedCount()
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		recorder := httptest.NewRecorder()
		site.boundary.ServeHTTP(recorder, upload(address, "s-1", uploadedText))
		done <- recorder
	}()
	deadline := time.Now().Add(5 * time.Second)
	for site.queuedCount() == before {
		if time.Now().After(deadline) {
			t.Fatal("the message was not queued")
		}
		time.Sleep(2 * time.Millisecond)
	}
	return site.lastExecution(t), done
}

func (site fileSite) finish(t *testing.T, answered <-chan *httptest.ResponseRecorder) {
	t.Helper()
	site.drain(t)
	select {
	case answer := <-answered:
		if answer.Code != http.StatusOK {
			t.Fatalf("answer = %d %s", answer.Code, answer.Body)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the chat was not answered")
	}
}

// holdsUpload reports whether text carries the upload, as it was sent or as
// base64 at any alignment.
func holdsUpload(text string) bool {
	if strings.Contains(text, uploadedText) || strings.Contains(text, "4711-0815") {
		return true
	}
	for shift := range 3 {
		if strings.Contains(text, base64.StdEncoding.EncodeToString([]byte(uploadedText[shift:shift+36]))) {
			return true
		}
	}
	return false
}

// databaseIsClean reads every row of every table and fails when one holds the
// upload.
func (site fileSite) databaseIsClean(t *testing.T, when string) {
	t.Helper()
	list := `SELECT name FROM sqlite_master WHERE type = 'table'`
	if site.db.Dialector.Name() == "postgres" {
		list = `SELECT table_name FROM information_schema.tables WHERE table_schema = current_schema() AND table_type = 'BASE TABLE'`
	}
	var tables []string
	if err := site.db.Raw(list).Scan(&tables).Error; err != nil || len(tables) < 10 {
		t.Fatalf("list tables: %d found, error = %v", len(tables), err)
	}
	seen := false
	for _, table := range tables {
		rows, err := site.db.Raw(fmt.Sprintf(`SELECT * FROM %q`, table)).Rows()
		if err != nil {
			t.Fatalf("read %s: %v", table, err)
		}
		columns, err := rows.Columns()
		if err != nil {
			t.Fatalf("read %s: %v", table, err)
		}
		values, targets := make([]any, len(columns)), make([]any, len(columns))
		for index := range values {
			targets[index] = &values[index]
		}
		for rows.Next() {
			if err := rows.Scan(targets...); err != nil {
				t.Fatalf("read a row of %s: %v", table, err)
			}
			for index, value := range values {
				text := fmt.Sprint(value)
				if raw, isBytes := value.([]byte); isBytes {
					text = string(raw)
				}
				seen = seen || strings.Contains(text, "invoice.txt")
				if holdsUpload(text) {
					t.Errorf("%s: %s.%s holds the uploaded file: %.300s", when, table, columns[index], text)
				}
			}
		}
		if err := rows.Err(); err != nil {
			t.Fatalf("read %s: %v", table, err)
		}
		_ = rows.Close()
	}
	if !seen {
		t.Fatalf("%s: no row names invoice.txt, so this read did not see the run at all", when)
	}
}

// apiIsClean fails when the executions API serves the upload for a run.
func (site fileSite) apiIsClean(t *testing.T, when, executionID string) {
	t.Helper()
	answer := site.api.Get("/executions/" + executionID)
	if answer.Code != http.StatusOK || !strings.Contains(answer.Body.String(), "invoice.txt") {
		t.Fatalf("%s: GET execution = %d %s, want the run naming its file", when, answer.Code, answer.Body)
	}
	if holdsUpload(answer.Body.String()) {
		t.Errorf("%s: the executions API serves the uploaded file: %s", when, answer.Body)
	}
}

// storedFiles are the files in binary storage, marks of unfinished uploads
// included, relative to its root.
func (site fileSite) storedFiles(t *testing.T) []string {
	t.Helper()
	var found []string
	err := filepath.WalkDir(site.root, func(path string, entry fs.DirEntry, err error) error {
		if errors.Is(err, fs.ErrNotExist) && path != site.root {
			// The server deleted the folder after it was listed.
			return nil
		}
		if err == nil && !entry.IsDir() {
			relative, _ := filepath.Rel(site.root, path)
			found = append(found, filepath.ToSlash(relative))
		}
		return err
	})
	if err != nil {
		t.Fatalf("walk binary storage: %v", err)
	}
	return found
}

// runFile is the contents of the first file on a run's trigger item, read as
// the run itself reads it.
func (site fileSite) runFile(t *testing.T, executionID string) string {
	t.Helper()
	record, err := site.runtime.Get(context.Background(), site.tenant, executionID)
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	for _, run := range record.NodeRuns {
		var ports [][]workflow.Item
		if run.NodeID != "chat" || json.Unmarshal(run.Output, &ports) != nil || len(ports) == 0 || len(ports[0]) == 0 {
			continue
		}
		body, _, err := site.files.Get(binary.Scope{TenantID: site.tenant.ID, ExecutionID: executionID}, ports[0][0].Binary["data0"].ID)
		if err != nil {
			t.Fatalf("read the run's file: %v", err)
		}
		defer body.Close()
		contents, _ := io.ReadAll(body)
		return string(contents)
	}
	t.Fatalf("run %s (%s, %s) has no trigger item", executionID, record.Status, record.Error)
	return ""
}

func (site fileSite) deleteRun(t *testing.T, executionID string) {
	t.Helper()
	if err := site.executions.DeleteFinished(context.Background(), site.tenant, executionID, site.runtime.DiscardBinaries); err != nil {
		t.Fatalf("DeleteFinished() error = %v", err)
	}
}

func TestAnUploadIsNeverInTheDatabase(t *testing.T) {
	eachFileSite(t, func(t *testing.T, site fileSite) {
		_, address := site.activateChat(t, nil)
		id, answered := site.queueUpload(t, address)
		site.databaseIsClean(t, "queued")
		site.apiIsClean(t, "queued", id)
		site.finish(t, answered)
		site.databaseIsClean(t, "finished")
		site.apiIsClean(t, "finished", id)
		if contents := site.runFile(t, id); contents != uploadedText {
			t.Errorf("the run's file = %q", contents)
		}
		if stored := site.storedFiles(t); len(stored) != 1 {
			t.Errorf("binary storage holds %v, want the one file and no mark", stored)
		}
		site.deleteRun(t, id)
		if stored := site.storedFiles(t); len(stored) != 0 {
			t.Errorf("after the run was deleted binary storage holds %v", stored)
		}
	})
}

// A run that pauses keeps a checkpoint of its items; the resume and the reply
// are written beside it.
func TestAnUploadIsNotInAWaitingRunsCheckpoint(t *testing.T) {
	eachFileSite(t, func(t *testing.T, site fileSite) {
		_, address := site.activateChat(t, map[string]any{"responseMode": webhook.ChatRespondNodes}, workflow.Node{
			ID: "ask", Name: "Ask", Type: engine.RespondToChatNodeType, TypeVersion: workflow.V(1),
			Parameters: map[string]any{"message": "Which one?", "waitUserReply": true},
		}, replyNode("reply", "got it"))
		if answer := site.serve(upload(address, "s-1", uploadedText)); answer.Code != http.StatusOK {
			t.Fatalf("answer = %d %s", answer.Code, answer.Body)
		}
		id := site.lastExecution(t)
		if status, _, err := site.executions.ExecutionState(context.Background(), site.tenant, id); err != nil || status != execution.StatusWaiting {
			t.Fatalf("status = %s, error = %v, want a waiting run", status, err)
		}
		site.databaseIsClean(t, "waiting")
		site.apiIsClean(t, "waiting", id)
		if answer := site.serve(chatPost(address, `{"action":"sendMessage","sessionId":"s-1","chatInput":"the first"}`)); answer.Code != http.StatusOK {
			t.Fatalf("reply = %d %s", answer.Code, answer.Body)
		}
		if status, _, err := site.executions.ExecutionState(context.Background(), site.tenant, id); err != nil || status != execution.StatusSucceeded {
			t.Fatalf("status = %s, error = %v, want the same run finished", status, err)
		}
		site.databaseIsClean(t, "resumed")
	})
}

func TestARunCancelledInTheQueueLeavesNoUpload(t *testing.T) {
	eachFileSite(t, func(t *testing.T, site fileSite) {
		_, address := site.activateChat(t, nil)
		id, answered := site.queueUpload(t, address)
		record, err := site.runtime.Cancel(context.Background(), site.tenant, id)
		if err != nil || record.Status != execution.StatusCancelled {
			t.Fatalf("Cancel() = %s, %v", record.Status, err)
		}
		<-answered
		site.databaseIsClean(t, "cancelled")
		site.apiIsClean(t, "cancelled", id)
		site.deleteRun(t, id)
		if stored := site.storedFiles(t); len(stored) != 0 {
			t.Errorf("after the run was deleted binary storage holds %v", stored)
		}
	})
}

// A worker that dies with the run leaves it to another, which starts it over
// from the same input: the same file, not a second copy.
func TestARunTakenOverByAnotherWorkerUsesTheSameUpload(t *testing.T) {
	eachFileSite(t, func(t *testing.T, site fileSite) {
		_, address := site.activateChat(t, nil)
		id, answered := site.queueUpload(t, address)
		before := site.storedFiles(t)
		claimed, _, found, err := site.executions.ClaimNext(context.Background(), "dead-worker", time.Now().Add(500*time.Millisecond))
		if err != nil || !found || claimed.ID != id {
			t.Fatalf("ClaimNext() = %s, %v, %v", claimed.ID, found, err)
		}
		// The dead worker had finished the trigger.
		if _, err := site.executions.CreateNodeRun(context.Background(), site.tenant, execution.NodeRun{
			TenantID: site.tenant.ID, ExecutionID: id, NodeID: "chat", Attempt: 1, Sequence: 1,
			Status: execution.StatusSucceeded, Input: json.RawMessage(`{}`), Output: json.RawMessage(`[[]]`),
			StartedAt: time.Now(), LeaseOwner: claimed.LeaseOwner,
		}); err != nil {
			t.Fatalf("CreateNodeRun() error = %v", err)
		}
		time.Sleep(600 * time.Millisecond)
		site.finish(t, answered)
		site.databaseIsClean(t, "taken over")
		if contents := site.runFile(t, id); contents != uploadedText {
			t.Errorf("the run's file = %q", contents)
		}
		if after := site.storedFiles(t); len(before) != 1 || !slices.Equal(after, before) {
			t.Errorf("binary storage holds %v, want the one file it held before, %v", after, before)
		}
	})
}

// A retry has files of its own: it outlives the run it repeats, and is refused
// in words when there is nothing left to copy.
func TestARetryKeepsTheUploadWithoutTheOriginal(t *testing.T) {
	eachFileSite(t, func(t *testing.T, site fileSite) {
		_, address := site.activateChat(t, nil)
		original, answered := site.queueUpload(t, address)
		site.finish(t, answered)

		retry := func(id string) string {
			answer := site.api.Post("/executions/"+id+"/retry", map[string]any{})
			var created struct {
				ID      string `json:"id"`
				RetryOf string `json:"retryOf"`
			}
			if answer.Code != http.StatusCreated || json.Unmarshal(answer.Body.Bytes(), &created) != nil || created.RetryOf != id {
				t.Fatalf("retry = %d %s", answer.Code, answer.Body)
			}
			if holdsUpload(answer.Body.String()) {
				t.Errorf("the retry's answer serves the uploaded file: %s", answer.Body)
			}
			return created.ID
		}
		retried := retry(original)
		// Deleted while the retry is still queued, as retention may.
		site.deleteRun(t, original)
		site.drain(t)
		if contents := site.runFile(t, retried); contents != uploadedText {
			t.Errorf("the retry's file = %q", contents)
		}
		site.databaseIsClean(t, "retried")

		second := retry(retried)
		site.drain(t)
		site.deleteRun(t, second)
		if contents := site.runFile(t, retried); contents != uploadedText {
			t.Errorf("deleting its retry changed the run's file to %q", contents)
		}

		if err := site.files.DeleteExecution(binary.Scope{TenantID: site.tenant.ID, ExecutionID: retried}); err != nil {
			t.Fatal(err)
		}
		answer := site.api.Post("/executions/"+retried+"/retry", map[string]any{})
		if answer.Code != http.StatusConflict || !strings.Contains(answer.Body.String(), "send the message again") {
			t.Errorf("a retry with no file left = %d %s, want a 409 that says so", answer.Code, answer.Body)
		}
		if stored := site.storedFiles(t); len(stored) != 0 {
			t.Errorf("the refused retry left %v", stored)
		}
	})
}

// A run from before uploads were stored ahead of the run holds base64 in its
// input. It is not served, and its retry holds none.
func TestARunFromBeforeTheUpgradeIsRetriedWithoutBase64(t *testing.T) {
	eachFileSite(t, func(t *testing.T, site fileSite) {
		stored, _ := site.activateChat(t, nil)
		input, _ := json.Marshal(map[string]any{
			"action": "sendMessage", "sessionId": "s-1", "chatInput": "see attached", "big": json.Number("12345678901234567890"),
			chatfiles.Key: []any{map[string]any{"fileName": "invoice.txt", "mimeType": "text/plain",
				"data": base64.StdEncoding.EncodeToString([]byte(uploadedText))}},
		})
		old, err := site.executions.QueueTriggered(context.Background(), site.tenant, stored.ID, stored.ActiveVersion.ID, execution.TriggerWebhook, "chat", input)
		if err != nil {
			t.Fatalf("QueueTriggered() error = %v", err)
		}
		site.apiIsClean(t, "queued before the upgrade", old.ID)
		site.drain(t)
		if contents := site.runFile(t, old.ID); contents != uploadedText {
			t.Errorf("the old run's file = %q", contents)
		}
		site.apiIsClean(t, "ran after the upgrade", old.ID)

		answer := site.api.Post("/executions/"+old.ID+"/retry", map[string]any{})
		var created struct {
			ID string `json:"id"`
		}
		if answer.Code != http.StatusCreated || json.Unmarshal(answer.Body.Bytes(), &created) != nil {
			t.Fatalf("retry = %d %s", answer.Code, answer.Body)
		}
		site.drain(t)
		if contents := site.runFile(t, created.ID); contents != uploadedText {
			t.Errorf("the retry's file = %q", contents)
		}
		if record, _ := site.runtime.Get(context.Background(), site.tenant, created.ID); !bytes.Contains(record.Input, []byte("12345678901234567890")) {
			t.Errorf("the retry's input changed a number: %s", record.Input)
		}
		site.deleteRun(t, old.ID)
		site.databaseIsClean(t, "the old run deleted")
	})
}

// Some triggers take the sender's own fields as their item. One that happens to
// use the chat's key is not a chat message: its run is retried as it arrived.
func TestARunOfAnotherTriggerIsRetriedAsItArrived(t *testing.T) {
	eachFileSite(t, func(t *testing.T, site fileSite) {
		stored := site.activate(t, workflow.Document{
			SchemaVersion: workflow.CurrentSchemaVersion, Name: "Not a chat",
			Nodes: []workflow.Node{{ID: "hook", Name: "Hook", Type: nodes.WebhookNodeType, TypeVersion: workflow.V(1),
				Parameters: map[string]any{"path": "not-a-chat", "httpMethod": "POST"}}},
			Connections: []workflow.Connection{}, Settings: map[string]any{},
		})
		for name, input := range map[string]string{
			"an id":    `{"$chatFiles":[{"fileName":"a.txt","id":"bin_nowhere"}]}`,
			"contents": `{"$chatFiles":[{"fileName":"a.txt","data":"aGVsbG8="}]}`,
		} {
			original, err := site.executions.QueueTriggered(context.Background(), site.tenant, stored.ID, stored.ActiveVersion.ID,
				execution.TriggerWebhook, "hook", json.RawMessage(input))
			if err != nil {
				t.Fatalf("QueueTriggered() error = %v", err)
			}
			site.drain(t)
			answer := site.api.Post("/executions/"+original.ID+"/retry", map[string]any{})
			var created struct {
				ID string `json:"id"`
			}
			if answer.Code != http.StatusCreated || json.Unmarshal(answer.Body.Bytes(), &created) != nil {
				t.Errorf("%s: retry = %d %s, want 201", name, answer.Code, answer.Body)
				continue
			}
			if record, err := site.runtime.Get(context.Background(), site.tenant, created.ID); err != nil || string(record.Input) != input {
				t.Errorf("%s: the retry's input = %s, %v, want %s", name, record.Input, err, input)
			}
			site.drain(t)
		}
		if left := site.storedFiles(t); len(left) != 0 {
			t.Errorf("binary storage holds %v, want nothing", left)
		}
	})
}

// lostCommitStore stores an execution or not, and answers that it could not
// tell, as a connection lost during the commit does.
type lostCommitStore struct {
	*repository.GORMExecutionStore
	commits bool
}

func (store lostCommitStore) QueueTriggeredAs(ctx context.Context, tenant repository.TenantScope, executionID, workflowID, versionID string, trigger execution.Trigger, nodeID string, input json.RawMessage) (execution.Record, error) {
	if store.commits {
		if _, err := store.GORMExecutionStore.QueueTriggeredAs(ctx, tenant, executionID, workflowID, versionID, trigger, nodeID, input); err != nil {
			return execution.Record{}, err
		}
	}
	return execution.Record{}, errors.New("connection lost")
}

// Files whose run was refused go at once. Files whose run may or may not have
// been stored wait for the sweep, which keeps them for a run that exists.
func TestAnUploadWhoseRunWasNotQueuedIsDeleted(t *testing.T) {
	eachFileSite(t, func(t *testing.T, site fileSite) {
		ctx := context.Background()
		stored, _ := site.activateChat(t, nil)
		binding := repository.WebhookBinding{
			TenantID: site.tenant.ID, WorkflowID: stored.ID, WorkflowVersionID: stored.ActiveVersion.ID, NodeID: "chat",
		}
		message := json.RawMessage(`{"action":"sendMessage","sessionId":"s-1","chatInput":"see attached"}`)
		files := []chatfiles.File{{Name: "invoice.txt", MimeType: "text/plain", Data: []byte(uploadedText)}}
		exists := func(ctx context.Context, tenantID, executionID string) (bool, error) {
			_, _, err := site.executions.ExecutionState(ctx, repository.TenantScope{ID: tenantID}, executionID)
			if errors.Is(err, repository.ErrNotFound) {
				return false, nil
			}
			return err == nil, err
		}
		sweep := func() int {
			t.Helper()
			deleted, err := chatfiles.Sweep(ctx, site.files, exists, time.Now().Add(time.Second))
			if err != nil {
				t.Fatalf("Sweep() error = %v", err)
			}
			return deleted
		}

		stale := binding
		stale.WorkflowVersionID = "wfv_gone"
		if _, err := site.runtime.QueueWebhookFiles(ctx, stale, message, files); !errors.Is(err, repository.ErrNotFound) {
			t.Fatalf("queueing on a version that is not active = %v, want ErrNotFound", err)
		}
		if left := site.storedFiles(t); len(left) != 0 {
			t.Errorf("the refused message left %v", left)
		}

		lossy := func(commits bool) {
			t.Helper()
			service, err := engine.NewService(engine.ServiceDeps{
				Executions: lostCommitStore{site.executions, commits}, Catalog: site.registry, Runner: engine.NewRunner(site.executors),
				WorkerID: "lossy", DefaultTimeout: time.Second, Binaries: site.files,
			})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := service.QueueWebhookFiles(ctx, binding, message, files); err == nil {
				t.Fatal("a lost connection was reported as a queued run")
			}
			if left := site.storedFiles(t); len(left) != 2 {
				t.Fatalf("binary storage holds %v, want the file and its mark", left)
			}
		}
		lossy(false)
		if deleted, err := chatfiles.Sweep(ctx, site.files, exists, time.Now().Add(-chatfiles.HoldGrace)); err != nil || deleted != 0 {
			t.Errorf("a sweep within the grace period deleted %d, error = %v", deleted, err)
		}
		if deleted := sweep(); deleted != 1 || len(site.storedFiles(t)) != 0 {
			t.Errorf("the sweep deleted %d and left %v", deleted, site.storedFiles(t))
		}

		lossy(true)
		if deleted := sweep(); deleted != 0 || len(site.storedFiles(t)) != 1 {
			t.Errorf("the sweep deleted %d of a stored run's files and left %v, want its file alone", deleted, site.storedFiles(t))
		}
		site.drain(t)
	})
}

func TestAnUploadLargerThanBinaryStorageTakesIsRefused(t *testing.T) {
	eachFileSite(t, func(t *testing.T, site fileSite) {
		_, address := site.activateChat(t, nil)
		answer := site.serve(upload(address, "s-1", strings.Repeat("x", 5<<10)))
		if answer.Code != http.StatusRequestEntityTooLarge {
			t.Errorf("answer = %d %s, want 413", answer.Code, answer.Body)
		}
		if site.queuedCount() != 0 || len(site.storedFiles(t)) != 0 {
			t.Errorf("the refused message queued %d runs and left %v", site.queuedCount(), site.storedFiles(t))
		}
	})
}

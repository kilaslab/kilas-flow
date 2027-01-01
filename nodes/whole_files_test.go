package nodes_test

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"math"
	"math/rand/v2"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"runtime/metrics"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/ai"
	"github.com/kilaslab/kilas-flow/internal/binary"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/runmemory"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// mostHeap is how much more memory is in use at any time of work than before it.
func mostHeap(work func()) int64 {
	defer debug.SetGCPercent(debug.SetGCPercent(5))
	heap := func() int64 {
		sample := []metrics.Sample{{Name: "/memory/classes/heap/objects:bytes"}}
		metrics.Read(sample)
		return int64(sample[0].Value.Uint64())
	}
	runtime.GC()
	before, most := heap(), int64(0)
	stop, stopped := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(stopped)
		for {
			select {
			case <-stop:
				return
			case <-time.After(200 * time.Microsecond):
				most = max(most, heap()-before)
			}
		}
	}()
	work()
	close(stop)
	<-stopped
	return most
}

// mostHeld is how much more memory is held at any time of work than before it, without what
// only waits to be collected. That can be several megabytes on a busy computer. It looks
// less often than mostHeap, so it is for what is held for long.
func mostHeld(work func()) int64 {
	held := func() int64 {
		runtime.GC()
		sample := []metrics.Sample{{Name: "/gc/heap/live:bytes"}}
		metrics.Read(sample)
		return int64(sample[0].Value.Uint64())
	}
	before, most := held(), int64(0)
	var over atomic.Bool
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		for !over.Load() {
			most = max(most, held()-before)
		}
	}()
	work()
	over.Store(true)
	<-stopped
	return most
}

// whileWaiting is called by the services below when they have a whole request and have
// not answered it yet.
var whileWaiting atomic.Pointer[func()]

func waitedFor() {
	if called := whileWaiting.Load(); called != nil {
		(*called)()
	}
}

// drain is a service that keeps nothing it is sent.
func drain(t *testing.T, answer string) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		waitedFor()
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, answer)
	}))
	t.Cleanup(server.Close)
	return server
}

// openAIApp makes the OpenAI step ready to run with these parameters. That takes more
// memory than some files, so it is done before anything is measured.
func openAIApp(t *testing.T, address string, parameters map[string]any) func(context.Context, []workflow.Item, engine.BinaryStore) error {
	t.Helper()
	parameters["modelId"], parameters["baseUrl"] = modelLocator("whisper-1"), address
	executors := engine.NewRegistry()
	if err := nodes.RegisterExecutors(executors, localPolicy(), sqlGuard(), ai.NewLoopRuntime(), nil, nil); err != nil {
		t.Fatal(err)
	}
	step := appNodeIR(t, nodes.OpenAIAppNodeType, nodes.OpenAICredentialType, parameters)
	executor, found := executors.Lookup(step.Definition.ExecutorID)
	if !found {
		t.Fatal("the node has no executor")
	}
	return func(ctx context.Context, items []workflow.Item, store engine.BinaryStore) error {
		_, err := executor.Execute(ctx, step, workflow.NodeInput{"main": items}, engine.Request{Credentials: openAICredentialWithURL(address), Binaries: store})
		return err
	}
}

// drainMail is a mail server that keeps no mail.
func drainMail(t *testing.T) (host, port string) {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	go func() {
		for {
			connection, err := listener.Accept()
			if err != nil {
				return
			}
			go func() {
				defer connection.Close()
				lines := bufio.NewReader(connection)
				say := func(line string) { _, _ = io.WriteString(connection, line+"\r\n") }
				say("220 mail")
				for text := false; ; {
					line, err := lines.ReadSlice('\n')
					if err != nil {
						return
					}
					switch command := strings.ToUpper(string(line[:min(4, len(line))])); {
					case text && string(line) == ".\r\n":
						text = false
						waitedFor()
						say("250 kept nowhere")
					case text:
					case command == "DATA":
						text = true
						say("354 go on")
					case command == "QUIT":
						say("221 bye")
						return
					default:
						say("250 ok")
					}
				}
			}()
		}
	}()
	host, port, _ = net.SplitHostPort(listener.Addr().String())
	return host, port
}

// A step that sends a stored file asks for the memory of it, and of the copies that it
// makes, before it reads it. times is how often it has the file, and the largest file
// that a server with some memory for runs can send follows from it.
func TestStepsAskForTheFilesTheySend(t *testing.T) {
	const size, outlook = 6 << 20, 3 << 20
	contents, random := make([]byte, size), rand.New(rand.NewPCG(1, 2))
	for index := range contents {
		contents[index] = byte(random.Uint32())
	}
	kinds := aiRegistry(t)
	model := drain(t, `{"choices":[{"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"text":"ok"}`)
	google := drain(t, `{"id":"1"}`)
	t.Cleanup(nodes.SetGoogleAPIRootsForTest(google.URL+"/drive/v3", google.URL+"/gmail"))
	host, port := drainMail(t)
	github := drain(t, `{"content":{"sha":"1"},"commit":{"sha":"2"}}`)
	var linkedIn *httptest.Server
	linkedIn = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		waitedFor()
		w.Header().Set("x-restli-id", "urn:li:share:1")
		_, _ = fmt.Fprintf(w, `{"value":{"uploadUrl":%q,"image":"urn:li:image:1"}}`, linkedIn.URL+"/upload")
	}))
	t.Cleanup(linkedIn.Close)
	attached := map[string]any{"attachmentsUi": map[string]any{"attachmentsBinary": []any{map[string]any{"property": "data"}}}}
	for name, test := range map[string]struct {
		times float64
		// waiting is how much of it is still counted while the service has each request
		// and has not answered.
		waiting   []float64
		mediaType string
		run       func(ctx context.Context, items []workflow.Item, store engine.BinaryStore) error
	}{
		"Send Email": {2.5, []float64{1.36}, "application/pdf", func(ctx context.Context, items []workflow.Item, store engine.BinaryStore) error {
			_, err := nodes.NewEmailSendExecutor(localPolicy()).Execute(ctx, workflow.IRNode{Name: "Mail", Credentials: map[string]string{nodes.SMTPCredentialType: "cred"}, Parameters: map[string]any{
				"fromEmail": "a@example.test", "toEmail": "b@example.test", "subject": "s", "text": "t",
				"options": map[string]any{"fileAttachments": "data"},
			}}, workflow.NodeInput{"main": items}, engine.Request{Binaries: store, Credentials: smtpCredential(map[string]string{"host": host, "port": port, "secure": "false"})})
			return err
		}},
		"Gmail": {5, []float64{5}, "application/pdf", func(ctx context.Context, items []workflow.Item, store engine.BinaryStore) error {
			request := secretRequest(google, nodes.GmailCredentialType)
			request.Binaries = store
			_, err := nodes.NewGmailExecutor(allowing(google)).Execute(ctx, workflow.IRNode{Name: "Gmail", Type: nodes.GmailNodeType, Credentials: map[string]string{nodes.GmailCredentialType: "cred"},
				Parameters: map[string]any{"operation": "send", "to": "a@example.test", "subject": "s", "message": "t", "options": attached}},
				workflow.NodeInput{"main": items}, request)
			return err
		}},
		"Google Drive": {1, []float64{1, 1}, "application/pdf", func(ctx context.Context, items []workflow.Item, store engine.BinaryStore) error {
			request := secretRequest(google, nodes.GoogleDriveCredentialType)
			request.Binaries = store
			_, err := nodes.NewGoogleDriveExecutor(allowing(google)).Execute(ctx, workflow.IRNode{Name: "Drive", Type: nodes.GoogleDriveNodeType, Credentials: map[string]string{nodes.GoogleDriveCredentialType: "cred"},
				Parameters: map[string]any{"operation": "upload", "name": "a.pdf"}}, workflow.NodeInput{"main": items}, request)
			return err
		}},
		"Google Drive, new content": {1, []float64{1, 0}, "application/pdf", func(ctx context.Context, items []workflow.Item, store engine.BinaryStore) error {
			request := secretRequest(google, nodes.GoogleDriveCredentialType)
			request.Binaries = store
			_, err := nodes.NewGoogleDriveExecutor(allowing(google)).Execute(ctx, workflow.IRNode{Name: "Drive", Type: nodes.GoogleDriveNodeType, Credentials: map[string]string{nodes.GoogleDriveCredentialType: "cred"},
				Parameters: map[string]any{"operation": "update", "fileId": "1", "changeFileContent": true}}, workflow.NodeInput{"main": items}, request)
			return err
		}},
		"AI Agent": {4.5, []float64{1.4}, "image/jpeg", func(ctx context.Context, items []workflow.Item, store engine.BinaryStore) error {
			definition, _ := kinds.Lookup(nodes.AgentNodeType, workflow.V(1))
			input := agentModelInput(model.URL)
			input["main"] = items
			_, err := nodes.NewAgentExecutor(ai.NewLoopRuntime(), localPolicy(), nil).Execute(ctx, workflow.IRNode{ID: "agent", Name: "Agent", Type: nodes.AgentNodeType, TypeVersion: workflow.V(1),
				Parameters: map[string]any{"prompt": "hi"}, Definition: definition}, input, engine.Request{Credentials: bearerResolver(), Binaries: store})
			return err
		}},
		"Basic LLM Chain": {4.5, []float64{1.4}, "image/jpeg", func(ctx context.Context, items []workflow.Item, store engine.BinaryStore) error {
			definition, _ := kinds.Lookup(nodes.ChainNodeType, workflow.V(1))
			_, err := nodes.NewChainExecutor(localPolicy(), 0).Execute(ctx, workflow.IRNode{ID: "chain", Name: "Chain", Type: nodes.ChainNodeType, TypeVersion: workflow.V(1),
				Parameters: map[string]any{"promptType": "define", "text": "hi"}, Definition: definition}, chainModelInput(model.URL, items...), engine.Request{Credentials: bearerResolver(), Binaries: store})
			return err
		}},
		"GitHub": {1.4, []float64{1.4}, "application/pdf", func(ctx context.Context, items []workflow.Item, store engine.BinaryStore) error {
			_, err := nodes.NewGitHubExecutor(allowing(github)).Execute(ctx, ghIR(map[string]any{"resource": "file", "operation": "create", "owner": "octo", "repository": "hello",
				"filePath": "a.pdf", "binaryData": true, "binaryPropertyName": "data", "commitMessage": "m"}),
				workflow.NodeInput{"main": items}, engine.Request{Credentials: ghCredentials(github.URL), Binaries: store})
			return err
		}},
		"LinkedIn": {1, []float64{1, 1, 0}, "image/png", func(ctx context.Context, items []workflow.Item, store engine.BinaryStore) error {
			request := secretRequest(linkedIn, nodes.LinkedInCredentialType)
			request.Binaries = store
			_, err := nodes.NewLinkedInExecutorAt(allowing(linkedIn), linkedIn.URL, linkedIn.URL).Execute(ctx, workflow.IRNode{Name: "LinkedIn", Type: nodes.LinkedInNodeType, Credentials: map[string]string{nodes.LinkedInCredentialType: "cred"},
				Parameters: map[string]any{"postAs": "person", "person": "abc123", "text": "hi", "shareMediaCategory": "IMAGE", "binaryPropertyName": "data"}}, workflow.NodeInput{"main": items}, request)
			return err
		}},
		"Outlook, two files": {3.5, []float64{3.5}, "application/pdf", func(ctx context.Context, items []workflow.Item, store engine.BinaryStore) error {
			// A message carries 3 MB, so its files are parts of the one that the others send.
			for index := range items {
				files := map[string]workflow.BinaryRef{}
				for _, name := range []string{"a", "b"} {
					file, err := store.Put(name, "application/pdf", bytes.NewReader(contents[:outlook/2]))
					if err != nil {
						return err
					}
					files[name] = file
				}
				items[index].Binary = files
			}
			_, err := nodes.NewMicrosoftOutlookExecutorAt(allowing(google), google.URL).Execute(ctx, chatIR(nodes.MicrosoftOutlookNodeType, nodes.MicrosoftOutlookCredentialType, map[string]any{
				"resource": "message", "operation": "send", "toRecipients": "b@example.test", "subject": "s", "bodyContent": "t",
				"additionalFields": map[string]any{"attachments": map[string]any{"attachments": []any{map[string]any{"binaryPropertyName": "a, b"}}}},
			}), workflow.NodeInput{"main": items}, engine.Request{Binaries: store, Credentials: chatCredentials{"cred": engine.Credential{
				Name: "Outlook", Type: nodes.MicrosoftOutlookCredentialType, Fields: map[string]string{"access_token": "t"}, AllowedDomains: []string{httptestHost(google.URL)},
			}}})
			return err
		}},
		"Transcribe audio":  {1, []float64{1}, "audio/mpeg", openAIApp(t, model.URL, map[string]any{"resource": "audio", "operation": "transcribe"})},
		"Analyze a picture": {4.5, []float64{1.4}, "image/png", openAIApp(t, model.URL, map[string]any{"resource": "image", "operation": "analyze", "text": "what is it"})},
	} {
		t.Run(name, func(t *testing.T) {
			size := float64(size)
			if strings.HasPrefix(name, "Outlook") {
				size = outlook
			}
			files, err := binary.NewFileStore(t.TempDir(), int64(2*size))
			if err != nil {
				t.Fatal(err)
			}
			store := binary.For(files, "tenant-1", "exec-1")
			reference, err := store.Put("file.bin", test.mediaType, bytes.NewReader(contents[:int(size)]))
			if err != nil {
				t.Fatal(err)
			}
			item := workflow.Item{JSON: map[string]any{}, Binary: map[string]workflow.BinaryRef{"data": reference}}
			asked := int64(test.times * size)
			run := func(room int64, items ...workflow.Item) (err error, left int64) {
				account := runmemory.New(room, false).Account()
				defer account.Close()
				ctx, _ := runmemory.Begin(t.Context(), account)
				return test.run(ctx, items, store), account.Data()
			}
			if err, _ := run(asked*9/10, item); !runmemory.Refused(err) {
				t.Errorf("%v, want a refusal where there is less room", err)
			}
			// The files of one item are let go before those of the next.
			if err, _ := run(asked+4<<20, item, item, item); err != nil {
				t.Error(err)
			}
			account := runmemory.New(asked+4<<20, false).Account()
			defer account.Close()
			ctx, _ := runmemory.Begin(t.Context(), account)
			var waiting []float64
			look := func() {
				if len(waiting) == len(test.waiting) {
					t.Error("more requests than expected")
					return
				}
				// The step may learn a little later that the request is out.
				want, held := test.waiting[len(waiting)], 0.0
				for range 200 {
					if held = float64(account.Data()) / size; held <= want+0.02 {
						break
					}
					time.Sleep(5 * time.Millisecond)
				}
				waiting = append(waiting, math.Round(held*100)/100)
			}
			whileWaiting.Store(&look)
			err = test.run(ctx, []workflow.Item{item}, store)
			whileWaiting.Store(nil)
			if err != nil || len(waiting) != len(test.waiting) {
				t.Errorf("%d requests, want %d: %v", len(waiting), len(test.waiting), err)
			}
			for index, held := range waiting {
				if math.Abs(held-test.waiting[index]) > 0.02 {
					t.Errorf("%v times the file is held while the service answers, want %v", waiting, test.waiting)
					break
				}
			}
			// Memory that nothing uses any more counts until it is collected, so the least
			// of a few times is the closest.
			most := int64(math.MaxInt64)
			for range 5 {
				var left int64
				most = min(most, mostHeap(func() { err, left = run(asked+4<<20, item) }))
				if err != nil || left != 0 {
					t.Errorf("%v, and %d bytes are not given back", err, left)
				}
			}
			t.Logf("%.1f times the file at the most, %.1f asked for", float64(most)/size, test.times)
			if float64(most) > 1.25*test.times*size+4<<20 && !nodes.BuffersTakeTwice() { // The step itself takes some too.
				t.Errorf("%.1f times the file is in memory, and %.1f asked for", float64(most)/size, test.times)
			}
		})
	}
}

// Read/Write Files copies between the tenant's folder and the store, so a file of any
// size takes next to no memory, and the step asks for none.
func TestReadWriteFileHoldsNoFile(t *testing.T) {
	const size = 24 << 20
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "tenant-a"), 0o700); err != nil {
		t.Fatal(err)
	}
	sum := func() [32]byte {
		contents := bytes.Repeat([]byte("0123456789abcde\n"), size/16)
		if err := os.WriteFile(filepath.Join(root, "tenant-a", "large"), contents, 0o600); err != nil {
			t.Fatal(err)
		}
		return sha256.Sum256(contents)
	}()
	files, err := binary.NewFileStore(t.TempDir(), 32<<20)
	if err != nil {
		t.Fatal(err)
	}
	executors := engine.NewRegistry()
	if err := nodes.RegisterExecutors(executors, localPolicy(), sqlGuard(), nil, nil, nil, nodes.WithFilesRoot(root, 32<<20)); err != nil {
		t.Fatal(err)
	}
	executor, _ := executors.Lookup(nodes.ReadWriteFileExecutorID)
	account := runmemory.New(1<<20, false).Account()
	defer account.Close()
	ctx, _ := runmemory.Begin(t.Context(), account)
	request := engine.Request{Binaries: binary.For(files, "tenant-a", "exec-1"), Execution: engine.ExecutionContext{ID: "exec-1", TenantID: "tenant-a"}}
	var read [][]workflow.Item
	most := mostHeld(func() {
		if read, err = executor.Execute(ctx, flowNode(t, nodes.ReadWriteFileNodeType, readParameters("/large")), workflow.NodeInput{"main": {{JSON: map[string]any{}}}}, request); err != nil {
			t.Fatal(err)
		}
		if _, err = executor.Execute(ctx, flowNode(t, nodes.ReadWriteFileNodeType, map[string]any{"operation": "write", "fileName": "/copy", "dataPropertyName": "data"}),
			workflow.NodeInput{"main": read[0]}, request); err != nil {
			t.Fatal(err)
		}
	})
	if file := read[0][0]; file.JSON["mimeType"] != "text/plain; charset=utf-8" || file.JSON["fileSize"] != float64(size) || file.Binary["data"].Size != size {
		t.Errorf("read %#v", file)
	}
	copied, err := os.ReadFile(filepath.Join(root, "tenant-a", "copy"))
	if err != nil || sha256.Sum256(copied) != sum {
		t.Errorf("the copy differs: %d bytes, %v", len(copied), err)
	}
	if most > 6<<20 {
		t.Errorf("%d bytes were held for a file of %d", most, size)
	}
}

// The limits hold though no file is read into memory: that of one file, also for one
// that only the store may have, and that of all files one step reads.
func TestReadWriteFileKeepsItsLimitsWithoutReadingFiles(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "tenant-a"), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"a", "b", "c", "d", "e", "f", "g", "h", "i"} {
		path := filepath.Join(root, "tenant-a", name+".many")
		if err := os.WriteFile(path, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Truncate(path, 30<<20); err != nil {
			t.Fatal(err)
		}
	}
	executors := engine.NewRegistry()
	if err := nodes.RegisterExecutors(executors, localPolicy(), sqlGuard(), nil, nil, nil, nodes.WithFilesRoot(root, 32<<20)); err != nil {
		t.Fatal(err)
	}
	executor, _ := executors.Lookup(nodes.ReadWriteFileExecutorID)
	files, err := binary.NewFileStore(t.TempDir(), 40<<20)
	if err != nil {
		t.Fatal(err)
	}
	store := binary.For(files, "tenant-a", "exec-1")
	request := engine.Request{Binaries: store, Execution: engine.ExecutionContext{ID: "exec-1", TenantID: "tenant-a"}}
	if _, err := executor.Execute(t.Context(), flowNode(t, nodes.ReadWriteFileNodeType, readParameters("/*.many")), workflow.NodeInput{"main": {{JSON: map[string]any{}}}}, request); err == nil || !strings.Contains(err.Error(), "together") {
		t.Errorf("nine files of 30 MB: %v", err)
	}
	large, err := store.Put("large", "text/plain", io.LimitReader(endless{}, 33<<20))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := executor.Execute(t.Context(), flowNode(t, nodes.ReadWriteFileNodeType, map[string]any{"operation": "write", "fileName": "/large", "dataPropertyName": "data"}),
		workflow.NodeInput{"main": {{JSON: map[string]any{}, Binary: map[string]workflow.BinaryRef{"data": large}}}}, request); err == nil || !strings.Contains(err.Error(), "is larger than") {
		t.Errorf("a file of 33 MB: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "tenant-a", "large")); !os.IsNotExist(err) {
		t.Errorf("a file that is too large was written, %v", err)
	}
}

type endless struct{}

func (endless) Read(into []byte) (int, error) { return len(into), nil }

// A step asks for the pictures that it sends, which are the first four, those that its
// messages name, or none, and not for all that its item has.
func TestAModelStepAsksForThePicturesThatItSends(t *testing.T) {
	const size = 1 << 20
	server := drain(t, `{"choices":[{"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`)
	files, err := binary.NewFileStore(t.TempDir(), 32<<20)
	if err != nil {
		t.Fatal(err)
	}
	store := binary.For(files, "tenant-1", "exec-1")
	item := workflow.Item{JSON: map[string]any{}, Binary: map[string]workflow.BinaryRef{}}
	for index := range 12 {
		ref, err := store.Put("a.png", "image/png", strings.NewReader(strings.Repeat("x", size)))
		if err != nil {
			t.Fatal(err)
		}
		item.Binary[fmt.Sprintf("p%02d", index)] = ref
	}
	row := func(name string) any {
		return map[string]any{"type": "human", "messageType": "imageBinary", "binaryImageDataKey": name}
	}
	for _, test := range []struct {
		name       string
		times      float64
		agent      bool
		parameters map[string]any
	}{
		{"agent", 4, true, map[string]any{"prompt": "hi"}},
		{"agent without", 0, true, map[string]any{"prompt": "hi", "passthroughBinaryImages": false}},
		{"chain", 4, false, map[string]any{"promptType": "define", "text": "hi"}},
		{"chain without", 0, false, map[string]any{"promptType": "define", "text": "hi", "passthroughBinaryImages": false}},
		{"chain with rows", 6, false, map[string]any{"promptType": "define", "text": "hi", "messages": map[string]any{"messageValues": []any{row("p03"), row("p03")}}}},
	} {
		run := func(room int64) (err error) {
			account := runmemory.New(room, false).Account()
			defer account.Close()
			ctx, _ := runmemory.Begin(t.Context(), account)
			if test.agent {
				definition, _ := aiRegistry(t).Lookup(nodes.AgentNodeType, workflow.V(1))
				input := agentModelInput(server.URL)
				input["main"] = []workflow.Item{item}
				_, err = nodes.NewAgentExecutor(ai.NewLoopRuntime(), localPolicy(), nil).Execute(ctx, workflow.IRNode{ID: "agent", Name: "Agent", Type: nodes.AgentNodeType, TypeVersion: workflow.V(1),
					Parameters: test.parameters, Definition: definition}, input, engine.Request{Credentials: bearerResolver(), Binaries: store})
				return err
			}
			definition, _ := aiRegistry(t).Lookup(nodes.ChainNodeType, workflow.V(1))
			_, err = nodes.NewChainExecutor(localPolicy(), 0).Execute(ctx, workflow.IRNode{ID: "chain", Name: "Chain", Type: nodes.ChainNodeType, TypeVersion: workflow.V(1),
				Parameters: test.parameters, Definition: definition}, chainModelInput(server.URL, item), engine.Request{Credentials: bearerResolver(), Binaries: store})
			return err
		}
		if err := run(int64(test.times*4.5*size) + 2<<20); err != nil {
			t.Errorf("%s: %v", test.name, err)
		}
		if test.times > 0 {
			if err := run(int64(test.times*4.5*size) - 1); !runmemory.Refused(err) {
				t.Errorf("%s: %v, want a refusal with less", test.name, err)
			}
		}
	}
}

type breakingStore struct {
	engine.BinaryStore
	after int64
}

type bodyOf struct {
	io.Reader
	io.Closer
}

func (b breakingStore) Get(id string) (io.ReadCloser, workflow.BinaryRef, error) {
	body, ref, err := b.BinaryStore.Get(id)
	if err != nil {
		return nil, ref, err
	}
	return bodyOf{io.MultiReader(io.LimitReader(body, b.after), badDisk{}), body}, ref, nil
}

type badDisk struct{}

func (badDisk) Read([]byte) (int, error) { return 0, errors.New("input/output error") }

// Contents that cannot be read to their end leave the file as it was.
func TestReadWriteFileKeepsAFileThatItCannotReplace(t *testing.T) {
	for _, appendTo := range []bool{false, true} {
		root := t.TempDir()
		dir := filepath.Join(root, "tenant-a")
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "f"), []byte(strings.Repeat("old ", 1000)), 0o600); err != nil {
			t.Fatal(err)
		}
		files, err := binary.NewFileStore(t.TempDir(), 32<<20)
		if err != nil {
			t.Fatal(err)
		}
		store := binary.For(files, "tenant-a", "exec-1")
		ref, err := store.Put("x", "text/plain", strings.NewReader(strings.Repeat("new", 100000)))
		if err != nil {
			t.Fatal(err)
		}
		_, err = nodes.NewReadWriteFileExecutor(root, 32<<20).Execute(t.Context(), flowNode(t, nodes.ReadWriteFileNodeType, map[string]any{"operation": "write", "fileName": "/f", "dataPropertyName": "data", "options": map[string]any{"append": appendTo}}),
			workflow.NodeInput{"main": {{JSON: map[string]any{}, Binary: map[string]workflow.BinaryRef{"data": ref}}}},
			engine.Request{Binaries: breakingStore{store, 50000}, Execution: engine.ExecutionContext{ID: "exec-1", TenantID: "tenant-a"}})
		if err == nil || !strings.Contains(err.Error(), "could not be read") {
			t.Errorf("append %v: %v", appendTo, err)
		}
		if after, _ := os.ReadFile(filepath.Join(dir, "f")); string(after) != strings.Repeat("old ", 1000) {
			t.Errorf("append %v: the file was changed, it has %d bytes", appendTo, len(after))
		}
	}
}

package webhook

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"strings"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/events"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/shutdown"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// chatNodeRun is one node's run as an execution records it.
func chatNodeRun(nodeID string, sequence int, status execution.Status, items ...map[string]any) execution.NodeRun {
	port := make([]workflow.Item, 0, len(items))
	for _, item := range items {
		port = append(port, workflow.Item{JSON: item})
	}
	output, _ := json.Marshal([][]workflow.Item{port})
	return execution.NodeRun{NodeID: nodeID, Sequence: sequence, Status: status, Output: output}
}

func chatBinding(parameters map[string]any) repository.WebhookBinding {
	return repository.WebhookBinding{
		TenantID: streamTenant, WorkflowID: "wf-chat", NodeID: "chat", Route: "route-chat",
		Parameters: parameters,
	}
}

// A chat answers with the last executed node's first item (n8n's rule):
// whatever a later node did to the agent's text — blanked it, rewrote it,
// replaced it with a record, dropped it — is the answer, and nothing earlier
// is walked back to. Unlike a webhook answering from its last node, a last
// node that put out nothing answers {} rather than being passed over.
func TestAChatRepliesWithTheLastNodesFirstItem(t *testing.T) {
	t.Parallel()
	succeeded, skipped, failed := execution.StatusSucceeded, execution.StatusSkipped, execution.StatusFailed
	for name, test := range map[string]struct {
		runs       []execution.NodeRun
		output     string // the execution's own
		want       string
		wantNodeID string
		empty      bool
	}{
		"a guardrails step that blanks the agent's text wins": {
			runs: []execution.NodeRun{
				chatNodeRun("chat", 1, succeeded, map[string]any{"chatInput": "hi"}),
				chatNodeRun("agent", 2, succeeded, map[string]any{"output": "raw text with a secret"}),
				chatNodeRun("guard", 3, succeeded, map[string]any{"output": ""}),
			},
			want: `{"output":""}`, wantNodeID: "guard",
		},
		"a later write that says nothing is still the answer": {
			runs: []execution.NodeRun{
				chatNodeRun("agent", 2, succeeded, map[string]any{"output": "Hello!"}),
				chatNodeRun("table", 3, succeeded, map[string]any{"id": float64(7)}),
			},
			want: `{"id":7}`, wantNodeID: "table",
		},
		"a data table's run keeps no rows, and its rows are the answer": {
			runs: []execution.NodeRun{
				chatNodeRun("agent", 2, succeeded, map[string]any{"output": "Hello!"}),
				{NodeID: "table", Sequence: 3, Status: succeeded, Output: json.RawMessage(`{"datastore":{"ids":[7],"rows":1}}`)},
			},
			output: `{"table":[[{"json":{"id":7,"output":"saved"}}]]}`,
			want:   `{"id":7,"output":"saved"}`, wantNodeID: "table",
		},
		"the first item of several": {
			runs: []execution.NodeRun{chatNodeRun("split", 2, succeeded, map[string]any{"text": "one"}, map[string]any{"text": "two"})},
			want: `{"text":"one"}`, wantNodeID: "split",
		},
		"order is by sequence, not by position": {
			runs: []execution.NodeRun{
				chatNodeRun("late", 5, succeeded, map[string]any{"output": "late"}),
				chatNodeRun("early", 2, succeeded, map[string]any{"output": "early"}),
			},
			want: `{"output":"late"}`, wantNodeID: "late",
		},
		// A chat model runs even where the agent it serves is on a branch
		// nobody took. What it puts out is its settings, not an answer.
		"a sub-node that ran last is not the last node": {
			runs: []execution.NodeRun{
				chatNodeRun("agent", 1, succeeded, map[string]any{"output": "kept"}),
				chatNodeRun("model", 2, succeeded, map[string]any{"$ai": map[string]any{"kind": "chatModel", "credentialId": "cred_1"}}),
			},
			want: `{"output":"kept"}`, wantNodeID: "agent",
		},
		"skipped and failed runs are passed over": {
			runs: []execution.NodeRun{
				chatNodeRun("agent", 1, succeeded, map[string]any{"output": "kept"}),
				chatNodeRun("branch", 2, skipped, map[string]any{"output": "never ran"}),
				chatNodeRun("broken", 3, failed, map[string]any{"output": "half"}),
			},
			want: `{"output":"kept"}`, wantNodeID: "agent",
		},
		// n8n's last-node-executed rule: a last node that dropped the item
		// answers an empty object, never an earlier node's text.
		"a last node that put out nothing answers {}": {
			runs: []execution.NodeRun{
				chatNodeRun("set", 1, succeeded, map[string]any{"output": "RAW"}),
				chatNodeRun("filter", 2, succeeded),
				chatNodeRun("after", 3, skipped),
			},
			want: `{}`, wantNodeID: "filter", empty: true,
		},
		"only the trigger ran": {
			runs: []execution.NodeRun{chatNodeRun("chat", 1, succeeded, map[string]any{"chatInput": "hi"})},
			want: `{"chatInput":"hi"}`, wantNodeID: "chat",
		},
		"nothing put out an item": {
			runs: []execution.NodeRun{chatNodeRun("empty", 1, succeeded)},
			want: `{}`, wantNodeID: "empty", empty: true,
		},
		"no node succeeded": {
			runs: []execution.NodeRun{chatNodeRun("branch", 1, skipped, map[string]any{"output": "never ran"})},
			want: `{}`, wantNodeID: "chat", empty: true,
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			reply, nodeID, found := chatReply(execution.Record{Status: succeeded, NodeRuns: test.runs, Output: json.RawMessage(test.output)}, "chat")
			encoded, _ := json.Marshal(reply)
			if string(encoded) != test.want || nodeID != test.wantNodeID || found == test.empty {
				t.Errorf("reply = %s from %q (found %v), want %s from %q (found %v)", encoded, nodeID, found, test.want, test.wantNodeID, !test.empty)
			}
		})
	}
}

// ndjson splits a streamed chat answer into its chunks, skipping keep-alive
// lines, and checks that each is one JSON object with nothing the caller
// should not see.
func ndjson(t *testing.T, body string) []map[string]any {
	t.Helper()
	var chunks []map[string]any
	for _, line := range strings.Split(body, "\n") {
		if line == "" {
			continue
		}
		var chunk map[string]any
		if err := json.Unmarshal([]byte(line), &chunk); err != nil {
			t.Fatalf("line %q is not a JSON object: %v", line, err)
		}
		chunks = append(chunks, chunk)
	}
	return chunks
}

// chatSummary is the chunks as type[:content], with each node's opaque label
// replaced by the order it first appeared in, so a test reads the sequence.
func chatSummary(t *testing.T, chunks []map[string]any) string {
	t.Helper()
	labels := map[string]string{}
	parts := make([]string, 0, len(chunks))
	for _, chunk := range chunks {
		part := chunk["type"].(string)
		if metadata, ok := chunk["metadata"].(map[string]any); ok {
			label := metadata["nodeId"].(string)
			if _, seen := labels[label]; !seen {
				labels[label] = fmt.Sprintf("n%d", len(labels)+1)
			}
			part += "@" + labels[label]
			if metadata["runIndex"] != float64(0) || metadata["itemIndex"] != float64(0) {
				t.Errorf("metadata = %v, want runIndex and itemIndex 0", metadata)
			}
			if stamp, ok := metadata["timestamp"].(float64); !ok || stamp <= 0 {
				t.Errorf("metadata = %v, want a millisecond timestamp", metadata)
			}
		}
		if content, ok := chunk["content"].(string); ok {
			part += ":" + content
		}
		parts = append(parts, part)
	}
	return strings.Join(parts, " ")
}

func runChatStream(t *testing.T, handler *Handler, runner *streamRunner, binding repository.WebhookBinding, publish func(), finish func()) *httptest.ResponseRecorder {
	t.Helper()
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/webhook/route-chat", nil)
	done := make(chan struct{})
	go func() {
		defer close(done)
		handler.streamChat(recorder, request, request, binding, execution.Record{ID: streamExecution, TenantID: streamTenant})
	}()
	runner.waitPolling(t)
	if publish != nil {
		publish()
	}
	if finish != nil {
		finish()
	}
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the chat stream did not end")
	}
	return recorder
}

// The chunks of a streamed chat answer, in order: each node begins before its
// first text, its text follows as items, every begun node ends when the run
// does, a recovered run resets, a run that streamed nothing sends its reply
// whole, and a failure ends in the generic error. No chunk names a node, a
// model or the workflow.
func TestAStreamedChatAnswerIsSentAsOrderedChunks(t *testing.T) {
	t.Parallel()
	succeeded := execution.StatusSucceeded
	for name, test := range map[string]struct {
		publish func(*events.Broker)
		// streamNodes is the binding's $streamNodes, as Extract carries a
		// chat's agents; nil leaves the key out.
		streamNodes []string
		status      execution.Status
		runs        []execution.NodeRun
		want        string
	}{
		"only the chat's agents stream": {
			publish: func(broker *events.Broker) {
				broker.Publish(delta("classifier", "billing"))
				broker.Publish(delta("writer", "Hel"))
				broker.Publish(delta("extractor", "leaked text"))
				broker.Publish(delta("writer", "lo"))
			},
			streamNodes: []string{"writer"},
			status:      succeeded, runs: []execution.NodeRun{chatNodeRun("writer", 2, succeeded, map[string]any{"output": "Hello"})},
			want: "begin@n1 item@n1:Hel item@n1:lo end@n1",
		},
		"a chat with no agent streams nothing until its reply": {
			publish: func(broker *events.Broker) {
				broker.Publish(delta("chain", "leaked text"))
			},
			streamNodes: []string{},
			status:      succeeded, runs: []execution.NodeRun{chatNodeRun("set", 3, succeeded, map[string]any{"output": "whole"})},
			want: "begin@n1 item@n1:whole end@n1",
		},
		"an agent whose model answered with nothing": {
			streamNodes: []string{"writer"},
			status:      succeeded, runs: []execution.NodeRun{chatNodeRun("writer", 2, succeeded, map[string]any{"output": "", "iterations": 1})},
			want: "",
		},
		"two streaming nodes": {
			publish: func(broker *events.Broker) {
				broker.Publish(delta("classifier", "billing"))
				broker.Publish(delta("writer", "Hel"))
				broker.Publish(delta("classifier", ""))
				broker.Publish(delta("writer", "lo"))
			},
			status: succeeded, runs: []execution.NodeRun{chatNodeRun("writer", 2, succeeded, map[string]any{"output": "Hello"})},
			want: "begin@n1 item@n1:billing begin@n2 item@n2:Hel item@n2:lo end@n1 end@n2",
		},
		"a recovered run starts over": {
			publish: func(broker *events.Broker) {
				broker.Publish(delta("writer", "first try"))
				broker.Publish(recoveredStart())
				broker.Publish(delta("writer", "second try"))
			},
			status: succeeded, runs: []execution.NodeRun{chatNodeRun("writer", 2, succeeded, map[string]any{"output": "second try"})},
			want: "begin@n1 item@n1:first try reset begin@n1 item@n1:second try end@n1",
		},
		"recovered before any text has nothing to reset": {
			publish: func(broker *events.Broker) {
				broker.Publish(recoveredStart())
				broker.Publish(delta("writer", "only try"))
			},
			status: succeeded, runs: []execution.NodeRun{chatNodeRun("writer", 2, succeeded, map[string]any{"output": "only try"})},
			want: "begin@n1 item@n1:only try end@n1",
		},
		"a run that never streams sends its reply whole": {
			status: succeeded,
			runs: []execution.NodeRun{
				chatNodeRun("chat", 1, succeeded, map[string]any{"chatInput": "hi"}),
				chatNodeRun("set", 2, succeeded, map[string]any{"output": "Set by hand"}),
			},
			want: "begin@n1 item@n1:Set by hand end@n1",
		},
		"a reply with no output or text is sent as its JSON": {
			status: succeeded,
			runs:   []execution.NodeRun{chatNodeRun("set", 2, succeeded, map[string]any{"total": float64(3)})},
			want:   `begin@n1 item@n1:{"total":3} end@n1`,
		},
		"a recovered run that then streams nothing sends its reply whole": {
			publish: func(broker *events.Broker) {
				broker.Publish(delta("writer", "lost"))
				broker.Publish(recoveredStart())
			},
			status: succeeded, runs: []execution.NodeRun{chatNodeRun("set", 2, succeeded, map[string]any{"output": "whole"})},
			want: "begin@n1 item@n1:lost reset begin@n2 item@n2:whole end@n2",
		},
		"a failure after text ends what began, then errs": {
			publish: func(broker *events.Broker) {
				broker.Publish(delta("writer", "partial"))
			},
			status: execution.StatusFailed,
			runs:   []execution.NodeRun{chatNodeRun("writer", 2, execution.StatusFailed)},
			want:   "begin@n1 item@n1:partial end@n1 error@n1:Error in workflow",
		},
		"a failure with nothing streamed": {
			status: execution.StatusCancelled,
			want:   "error@n1:Error in workflow",
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			broker := events.NewBroker(events.BrokerOptions{})
			runner := runningRunner()
			handler := newStreamHandler(runner, broker, Limits{})
			var publish func()
			if test.publish != nil {
				publish = func() { test.publish(broker) }
			}
			var parameters map[string]any
			if test.streamNodes != nil {
				parameters = map[string]any{streamNodesParameter: test.streamNodes}
			}
			recorder := runChatStream(t, handler, runner, chatBinding(parameters), publish, func() {
				runner.finish(test.status, test.runs...)
			})
			body := recorder.Body.String()
			for _, hidden := range []string{"writer", "classifier", "secret-model-name", "wf-chat", streamExecution, "leaked text"} {
				if strings.Contains(body, hidden) {
					t.Errorf("stream %q names %q", body, hidden)
				}
			}
			if got := chatSummary(t, ndjson(t, body)); got != test.want {
				t.Errorf("chunks = %s\nwant     %s", got, test.want)
			}
			for header, want := range map[string]string{
				"Content-Type":      "application/json; charset=utf-8",
				"Cache-Control":     "no-cache, no-transform",
				"X-Accel-Buffering": "no",
			} {
				if got := recorder.Header().Get(header); got != want {
					t.Errorf("%s = %q, want %q", header, got, want)
				}
			}
		})
	}
}

// A node's label is its position among the nodes the answer has named, from
// "0", stable for the node within the answer and never its ID.
func TestAChatNodeLabelIsPositional(t *testing.T) {
	t.Parallel()
	chunks := &chatChunks{}
	for _, step := range []struct{ nodeID, want string }{
		{"agent-7f3a", "0"}, {"writer", "1"}, {"agent-7f3a", "0"}, {"chat", "2"}, {"writer", "1"},
	} {
		if got := chunks.label(step.nodeID); got != step.want {
			t.Errorf("label(%q) = %q, want %q", step.nodeID, got, step.want)
		}
	}
	if fresh := (&chatChunks{}).label("writer"); fresh != "0" {
		t.Errorf("a new answer labels its first node %q, want \"0\"", fresh)
	}
}

// The node a failed run names is the last one to fail.
func TestFailedNodeIDIsTheLastFailure(t *testing.T) {
	t.Parallel()
	record := execution.Record{NodeRuns: []execution.NodeRun{
		chatNodeRun("late", 7, execution.StatusFailed),
		chatNodeRun("early", 2, execution.StatusFailed),
		chatNodeRun("fine", 9, execution.StatusSucceeded),
	}}
	if got := failedNodeID(record, "chat"); got != "late" {
		t.Errorf("failedNodeID = %q, want the failure with the highest sequence", got)
	}
	if got := failedNodeID(execution.Record{}, "chat"); got != "chat" {
		t.Errorf("failedNodeID of a run with no failure = %q, want the fallback", got)
	}
}

// A run the server's shutdown cancelled while the caller was still there ends
// the stream in words for a chat visitor, as a held answer's 503 does for a
// webhook's sender; a run cancelled any other way, the released context
// ending for another cause included, is the generic failure.
func TestAStreamedChatCancelledByShutdownSaysSo(t *testing.T) {
	t.Parallel()
	for name, cause := range map[string]error{"during a shutdown": shutdown.ErrStopping, "with no shutdown": nil, "released for another cause": context.Canceled} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			runner := runningRunner()
			handler := newStreamHandler(runner, events.NewBroker(events.BrokerOptions{}), Limits{})
			releasedContext, stop := context.WithCancelCause(context.Background())
			defer stop(nil)
			request := httptest.NewRequest(http.MethodPost, "/webhook/route-chat", nil)
			released := request.WithContext(releasedContext)
			recorder := httptest.NewRecorder()
			done := make(chan struct{})
			go func() {
				defer close(done)
				handler.streamChat(recorder, request, released, chatBinding(nil), execution.Record{ID: streamExecution, TenantID: streamTenant})
			}()
			runner.waitPolling(t)
			if cause != nil {
				stop(cause)
			}
			runner.finish(execution.StatusCancelled)
			select {
			case <-done:
			case <-time.After(5 * time.Second):
				t.Fatal("the chat stream did not end")
			}
			chunks := ndjson(t, recorder.Body.String())
			want := "Error in workflow"
			if cause == shutdown.ErrStopping {
				want = chatShutdownCancelledDetail
			}
			if len(chunks) != 1 || chunks[0]["type"] != "error" || chunks[0]["content"] != want {
				t.Errorf("chunks = %v, want one error saying %q", chunks, want)
			}
		})
	}
}

// A caller who leaves ends the stream at once, and the run is left to finish.
func TestAChatStreamStopsWhenItsCallerLeaves(t *testing.T) {
	t.Parallel()
	broker := events.NewBroker(events.BrokerOptions{})
	runner := runningRunner()
	handler := newStreamHandler(runner, broker, Limits{})
	ctx, cancel := context.WithCancel(context.Background())
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/webhook/route-chat", nil).WithContext(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		handler.streamChat(recorder, request, request, chatBinding(nil), execution.Record{ID: streamExecution, TenantID: streamTenant})
	}()
	runner.waitPolling(t)
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("the chat stream outlived its caller")
	}
	if strings.TrimSpace(recorder.Body.String()) != "" {
		t.Errorf("stream %q wrote after its caller left", recorder.Body)
	}
	runner.mu.Lock()
	defer runner.mu.Unlock()
	if runner.record.Status != execution.StatusRunning {
		t.Errorf("run status = %s, want it left running", runner.record.Status)
	}
}

// A run that outlives the chat timeout ends in an error chunk saying so.
func TestAChatStreamEndsAtItsTimeLimit(t *testing.T) {
	t.Parallel()
	runner := runningRunner()
	// The chat timeout bounds a streamed answer, not the API stream ceiling.
	handler := newStreamHandler(runner, events.NewBroker(events.BrokerOptions{}), Limits{ChatTimeout: 60 * time.Millisecond, StreamTimeout: time.Hour})
	recorder := runChatStream(t, handler, runner, chatBinding(nil), nil, nil)
	chunks := ndjson(t, recorder.Body.String())
	if len(chunks) != 1 || chunks[0]["type"] != "error" || !strings.Contains(chunks[0]["content"].(string), "in time") {
		t.Errorf("chunks = %v, want one error saying the run did not finish in time", chunks)
	}
}

// A conversation is answered newest-first within both bounds, oldest first on
// the wire, in LangChain's serialisation, with nothing but human and AI turns.
func TestAChatHistoryIsSerializedWithinItsBounds(t *testing.T) {
	t.Parallel()
	shown := serializeChatHistory([]ChatMessage{
		{Role: ChatRoleHuman, Content: "hi"},
		{Role: "tool", Content: "a tool's result"},
		{Role: ChatRoleAI, Content: "hello"},
		{Role: "system", Content: "be brief"},
	})
	encoded, _ := json.Marshal(shown)
	want := `[{"id":["langchain_core","messages","HumanMessage"],"kwargs":{"additional_kwargs":{},"content":"hi","response_metadata":{}},"lc":1,"type":"constructor"},` +
		`{"id":["langchain_core","messages","AIMessage"],"kwargs":{"additional_kwargs":{},"content":"hello","response_metadata":{}},"lc":1,"type":"constructor"}]`
	if string(encoded) != want {
		t.Errorf("history = %s\nwant      %s", encoded, want)
	}

	many := make([]ChatMessage, 0, 250)
	for index := range 250 {
		many = append(many, ChatMessage{Role: ChatRoleHuman, Content: fmt.Sprintf("m%d", index)})
	}
	capped := serializeChatHistory(many)
	if len(capped) != maxChatHistoryMessages {
		t.Fatalf("kept %d messages, want %d", len(capped), maxChatHistoryMessages)
	}
	if first := capped[0].(map[string]any)["kwargs"].(map[string]any)["content"]; first != "m50" {
		t.Errorf("first kept = %v, want m50: the newest are kept", first)
	}

	large := strings.Repeat("x", 200<<10)
	big := serializeChatHistory([]ChatMessage{
		{Role: ChatRoleHuman, Content: large}, {Role: ChatRoleAI, Content: large},
		{Role: ChatRoleHuman, Content: large}, {Role: ChatRoleAI, Content: "short"},
	})
	encoded, _ = json.Marshal(big)
	if len(encoded) > maxChatHistoryBytes || len(big) != 3 {
		t.Errorf("kept %d messages in %d bytes, want the newest 3 within %d", len(big), len(encoded), maxChatHistoryBytes)
	}
	if empty := serializeChatHistory(nil); empty == nil || len(empty) != 0 {
		t.Errorf("no history = %#v, want an empty list, never null", empty)
	}
}

// multipartBody builds a multipart chat message.
func multipartBody(t *testing.T, fields map[string]string, files ...[3]string) ([]byte, string) {
	t.Helper()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	for name, value := range fields {
		if err := writer.WriteField(name, value); err != nil {
			t.Fatal(err)
		}
	}
	for _, file := range files {
		header := textproto.MIMEHeader{}
		header.Set("Content-Disposition", fmt.Sprintf(`form-data; name="files"; filename=%q`, file[0]))
		if file[1] != "" {
			header.Set("Content-Type", file[1])
		}
		part, err := writer.CreatePart(header)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = part.Write([]byte(file[2]))
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return body.Bytes(), writer.FormDataContentType()
}

const pngBytes = "\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR"

// Every way a message can be wrong is refused with a status and a detail that
// says what to fix, and a good one in either encoding reads the same.
func TestAChatMessageIsHeldToTheProtocol(t *testing.T) {
	t.Parallel()
	uploads := chatSettings{allowFiles: true, mimeTypes: "*"}
	images := chatSettings{allowFiles: true, mimeTypes: "image/*, application/pdf"}
	plain := chatSettings{mimeTypes: "*"}
	long := strings.Repeat("a", MaxChatInputBytes+1)
	bigMetadata := `{"blob":"` + strings.Repeat("b", MaxChatMetadataBytes) + `"}`

	type multipartCase struct {
		fields map[string]string
		files  [][3]string
	}
	for name, test := range map[string]struct {
		settings    chatSettings
		contentType string
		body        string
		form        *multipartCase
		status      int
		detail      string
	}{
		"a message":                    {settings: plain, contentType: "application/json", body: `{"action":"sendMessage","sessionId":"s-1","chatInput":"hi"}`},
		"no content type is JSON":      {settings: plain, body: `{"action":"sendMessage","sessionId":"s-1","chatInput":"hi"}`},
		"a load needs no input":        {settings: plain, contentType: "application/json", body: `{"action":"loadPreviousSession","sessionId":"s-1"}`},
		"an empty message with a file": {settings: uploads, form: &multipartCase{fields: map[string]string{"action": "sendMessage", "sessionId": "s-1", "chatInput": ""}, files: [][3]string{{"a.png", "image/png", pngBytes}}}},
		"no body":                      {settings: plain, contentType: "application/json", status: 400, detail: "no body"},
		"not JSON":                     {settings: plain, contentType: "application/json", body: `{"action":`, status: 400, detail: "not valid JSON"},
		"not an object":                {settings: plain, contentType: "application/json", body: `["sendMessage"]`, status: 400, detail: "JSON object"},
		"nested too deep":              {settings: plain, contentType: "application/json", body: strings.Repeat("[", maxBodyDepth+1) + strings.Repeat("]", maxBodyDepth+1), status: 400, detail: "too deeply"},
		"no action":                    {settings: plain, contentType: "application/json", body: `{"sessionId":"s-1","chatInput":"hi"}`, status: 400, detail: "action is required"},
		"an unknown action":            {settings: plain, contentType: "application/json", body: `{"action":"deleteSession","sessionId":"s-1"}`, status: 400, detail: "sendMessage or loadPreviousSession"},
		"an action that is not text":   {settings: plain, contentType: "application/json", body: `{"action":1,"sessionId":"s-1"}`, status: 400, detail: "action must be a string"},
		"no session":                   {settings: plain, contentType: "application/json", body: `{"action":"sendMessage","chatInput":"hi"}`, status: 400, detail: "sessionId is required"},
		"a session with a slash":       {settings: plain, contentType: "application/json", body: `{"action":"sendMessage","sessionId":"../x","chatInput":"hi"}`, status: 400, detail: "1 to 128 characters"},
		"a session too long":           {settings: plain, contentType: "application/json", body: `{"action":"sendMessage","sessionId":"` + strings.Repeat("s", 129) + `","chatInput":"hi"}`, status: 400, detail: "1 to 128 characters"},
		"a session that is a number":   {settings: plain, contentType: "application/json", body: `{"action":"sendMessage","sessionId":7,"chatInput":"hi"}`, status: 400, detail: "sessionId must be a string"},
		"no message text":              {settings: plain, contentType: "application/json", body: `{"action":"sendMessage","sessionId":"s-1"}`, status: 400, detail: "chatInput is required"},
		"message text that is a list":  {settings: plain, contentType: "application/json", body: `{"action":"sendMessage","sessionId":"s-1","chatInput":["hi"]}`, status: 400, detail: "chatInput must be a string"},
		"message text too long":        {settings: plain, contentType: "application/json", body: `{"action":"sendMessage","sessionId":"s-1","chatInput":"` + long + `"}`, status: 400, detail: "16 KiB"},
		"metadata that is a list":      {settings: plain, contentType: "application/json", body: `{"action":"sendMessage","sessionId":"s-1","chatInput":"hi","metadata":[1]}`, status: 400, detail: "metadata must be a JSON object"},
		"metadata too large":           {settings: plain, contentType: "application/json", body: `{"action":"sendMessage","sessionId":"s-1","chatInput":"hi","metadata":` + bigMetadata + `}`, status: 400, detail: "4 KiB"},
		"a form when files are off":    {settings: plain, form: &multipartCase{fields: map[string]string{"action": "sendMessage", "sessionId": "s-1", "chatInput": "hi"}}, status: 415, detail: "does not take files"},
		"another content type":         {settings: plain, contentType: "text/plain", body: "hi", status: 415, detail: "application/json"},
		"metadata in a form that is not JSON": {settings: uploads, form: &multipartCase{fields: map[string]string{
			"action": "sendMessage", "sessionId": "s-1", "chatInput": "hi", "metadata": "{",
		}}, status: 400, detail: "metadata must be a JSON object"},
		"metadata in a form nested too deep": {settings: uploads, form: &multipartCase{fields: map[string]string{
			"action": "sendMessage", "sessionId": "s-1", "chatInput": "hi",
			"metadata": `{"a":` + strings.Repeat("[", maxBodyDepth) + strings.Repeat("]", maxBodyDepth) + `}`,
		}}, status: 400, detail: "metadata nests too deeply"},
		"metadata in a form nested as deep as a body may": {settings: uploads, form: &multipartCase{fields: map[string]string{
			"action": "sendMessage", "sessionId": "s-1", "chatInput": "hi",
			"metadata": `{"a":` + strings.Repeat("[", maxBodyDepth-2) + strings.Repeat("]", maxBodyDepth-2) + `}`,
		}}},
		"eleven files": {settings: uploads, form: &multipartCase{
			fields: map[string]string{"action": "sendMessage", "sessionId": "s-1", "chatInput": "hi"},
			files:  repeatedFiles(11),
		}, status: 400, detail: "at most 10 files"},
		"a file the chat does not take": {settings: images, form: &multipartCase{
			fields: map[string]string{"action": "sendMessage", "sessionId": "s-1", "chatInput": "hi"},
			files:  [][3]string{{"notes.txt", "text/plain", "plain words"}},
		}, status: 400, detail: "does not take text/plain"},
		"a page dressed as a picture": {settings: images, form: &multipartCase{
			fields: map[string]string{"action": "sendMessage", "sessionId": "s-1", "chatInput": "hi"},
			files:  [][3]string{{"photo.png", "image/png", "<!DOCTYPE html><html><script>alert(1)</script></html>"}},
		}, status: 400, detail: "text/html"},
		"files with a load": {settings: uploads, form: &multipartCase{
			fields: map[string]string{"action": "loadPreviousSession", "sessionId": "s-1"},
			files:  [][3]string{{"a.png", "image/png", pngBytes}},
		}, status: 400, detail: "sendMessage action only"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			delivery := Delivery{ContentType: test.contentType, RawBody: []byte(test.body)}
			if test.form != nil {
				delivery.RawBody, delivery.ContentType = multipartBody(t, test.form.fields, test.form.files...)
			}
			message, refusal := readChatMessage(delivery, test.settings)
			if test.status == 0 {
				if refusal != nil {
					t.Fatalf("refused %d %q, want it read", refusal.status, refusal.detail)
				}
				if message.sessionID != "s-1" {
					t.Errorf("message = %+v, want session s-1", message)
				}
				return
			}
			if refusal == nil {
				t.Fatalf("read %+v, want a %d refusal", message, test.status)
			}
			if refusal.status != test.status || !strings.Contains(refusal.detail, test.detail) {
				t.Errorf("refused %d %q, want %d naming %q", refusal.status, refusal.detail, test.status, test.detail)
			}
		})
	}
}

func repeatedFiles(count int) [][3]string {
	files := make([][3]string, 0, count)
	for index := range count {
		files = append(files, [3]string{fmt.Sprintf("f%d.png", index), "image/png", pngBytes})
	}
	return files
}

// A file is held to the list by what it says it is and by what it is; a type
// the sniffer cannot pin down is left to the declared one, and a missing
// declaration is read from the file's name.
func TestAChatFileIsCheckedByItsTypeAndItsContents(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		allowed, fileName, declared, contents string
		wantType                              string
		refused                               bool
	}{
		"allow all takes anything":       {allowed: "*", fileName: "x.bin", declared: "application/x-thing", contents: "<html>", wantType: "application/x-thing"},
		"an exact type":                  {allowed: "application/pdf", fileName: "a.pdf", declared: "application/pdf", contents: "%PDF-1.7", wantType: "application/pdf"},
		"a family":                       {allowed: "image/*", fileName: "a.png", declared: "image/png", contents: pngBytes, wantType: "image/png"},
		"a type with parameters":         {allowed: "text/csv", fileName: "a.csv", declared: "text/csv; charset=utf-8", contents: "a,b\n1,2", wantType: "text/csv"},
		"no declared type, read by name": {allowed: "image/*", fileName: "a.png", contents: pngBytes, wantType: "image/png"},
		"octet-stream is read by name":   {allowed: "application/pdf", fileName: "a.pdf", declared: "application/octet-stream", contents: "%PDF-1.7", wantType: "application/pdf"},
		"a type no machine lists":        {allowed: "application/x-ndjson", fileName: "log.ndjson", contents: "{}", wantType: "application/x-ndjson"},
		"a document in a zip container":  {allowed: "application/vnd.openxmlformats-officedocument.wordprocessingml.document", fileName: "a.docx", declared: "application/vnd.openxmlformats-officedocument.wordprocessingml.document", contents: "PK\x03\x04rest", wantType: "application/vnd.openxmlformats-officedocument.wordprocessingml.document"},
		"an SVG with an XML prolog":      {allowed: "image/*", fileName: "a.svg", declared: "image/svg+xml", contents: `<?xml version="1.0"?><svg/>`, wantType: "image/svg+xml"},
		"declared outside the list":      {allowed: "image/*", fileName: "a.pdf", declared: "application/pdf", contents: "%PDF-1.7", refused: true},
		"a PDF named as a picture":       {allowed: "image/*", fileName: "a.png", declared: "image/png", contents: "%PDF-1.7", refused: true},
		"case and spacing in the list":   {allowed: " IMAGE/PNG ,application/pdf", fileName: "a.png", declared: "Image/PNG", contents: pngBytes, wantType: "image/png"},
		"an empty list takes anything":   {allowed: "", fileName: "a.txt", declared: "text/plain", contents: "x", wantType: "text/plain"},
		"a path in the file name is cut": {allowed: "*", fileName: `..\..\secret/a.txt`, declared: "text/plain", contents: "x", wantType: "text/plain"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			file, refusal := checkChatFile(test.fileName, test.declared, []byte(test.contents), test.allowed)
			if test.refused {
				if refusal == nil {
					t.Fatalf("admitted %+v, want it refused", file)
				}
				return
			}
			if refusal != nil {
				t.Fatalf("refused: %s", refusal.detail)
			}
			if file.MimeType != test.wantType {
				t.Errorf("type = %q, want %q", file.MimeType, test.wantType)
			}
			if strings.ContainsAny(file.Name, `/\`) {
				t.Errorf("file name = %q, want no path", file.Name)
			}
		})
	}
}

// The page's policy admits the nonce and nothing else as script, and frames
// only where the allowed origins say: an entry that is not an origin cannot
// add a directive.
func TestAChatPagePolicyFollowsTheAllowedOrigins(t *testing.T) {
	t.Parallel()
	handler := NewHandler(nil, nil, nil, nil, Limits{})
	policyFor := func(handler *Handler, options map[string]any, authentication string) string {
		parameters := map[string]any{"options": options}
		if authentication != "" {
			parameters["authentication"] = authentication
		}
		binding := chatBinding(parameters)
		return handler.chatPagePolicy("N0nce", binding, chatSettingsOf(binding))
	}
	for name, test := range map[string]struct {
		allowed string
		want    string
		// wantSignedIn is the ending for the same list on a chat that
		// requires a KilasFlow sign-in.
		wantSignedIn string
	}{
		"no list":            {allowed: "", want: "frame-ancestors *", wantSignedIn: "frame-ancestors 'self'"},
		"any origin":         {allowed: "*", want: "frame-ancestors *", wantSignedIn: "frame-ancestors 'self'"},
		"a star in the list": {allowed: "https://a.example, *", want: "frame-ancestors *", wantSignedIn: "frame-ancestors 'self'"},
		"named origins": {
			allowed:      "https://a.example,\n  https://B.example:8443/\thttp://c.example",
			want:         "frame-ancestors 'self' https://a.example https://b.example:8443 http://c.example",
			wantSignedIn: "frame-ancestors 'self' https://a.example https://b.example:8443 http://c.example",
		},
		"a directive smuggled in": {
			allowed:      "https://a.example; script-src 'self', javascript:alert(1), https://c.example/path",
			want:         "frame-ancestors 'self'",
			wantSignedIn: "frame-ancestors 'self'",
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			for authentication, want := range map[string]string{"none": test.want, ChatAuthUser: test.wantSignedIn} {
				policy := policyFor(handler, map[string]any{"allowedOrigins": test.allowed}, authentication)
				if !strings.HasSuffix(policy, "; "+want) {
					t.Errorf("%s: policy = %q, want it to end %q", authentication, policy, want)
				}
				if strings.Count(policy, "script-src") != 1 || !strings.Contains(policy, "script-src 'nonce-N0nce';") {
					t.Errorf("policy = %q, want one script-src admitting the nonce alone", policy)
				}
				for _, directive := range []string{"img-src 'self' data: blob:;", "require-trusted-types-for 'script';"} {
					if !strings.Contains(policy, directive) {
						t.Errorf("policy = %q, want %q", policy, directive)
					}
				}
				if strings.Contains(policy, "https:;") || strings.Contains(policy, " https: ") {
					t.Errorf("policy = %q admits any https source", policy)
				}
			}
		})
	}
	public := NewHandler(nil, nil, nil, nil, Limits{}).WithPublicURL("https://flows.example/kf/")
	if policy := policyFor(public, nil, ""); !strings.Contains(policy, "connect-src 'self' https://flows.example;") {
		t.Errorf("policy = %q, want the public origin beside the page's own", policy)
	}
}

// CORS and frame-ancestors read the list the same way: commas, whitespace and
// line breaks separate entries, and a trailing slash or upper case does not
// keep a browser's Origin from matching.
func TestAllowedOriginsAreReadOneWay(t *testing.T) {
	t.Parallel()
	binding := chatBinding(map[string]any{"options": map[string]any{"allowedOrigins": " https://A.example/ ,https://b.example\n\thttps://c.example:8443 ,, "}})
	if got := strings.Join(originEntries(binding), " "); got != "https://a.example https://b.example https://c.example:8443" {
		t.Errorf("entries = %q", got)
	}
	for _, origin := range []string{"https://a.example", "https://b.example", "https://c.example:8443"} {
		request := httptest.NewRequest(http.MethodPost, "/webhook/route-chat/chat", nil)
		request.Header.Set("Origin", origin)
		recorder := httptest.NewRecorder()
		applyCORS(recorder, request, binding)
		if recorder.Header().Get("Access-Control-Allow-Origin") != origin {
			t.Errorf("CORS for %s = %q, want it allowed", origin, recorder.Header().Get("Access-Control-Allow-Origin"))
		}
	}
}

// The trusted page policy replaces the sandbox only for the exact value the
// boundary handed over; a workflow's header of the same shape is sandboxed.
func TestOnlyTheTrustedPolicyEscapesTheSandbox(t *testing.T) {
	t.Parallel()
	trusted := "default-src 'none'; script-src 'nonce-abc'"

	kept := httptest.NewRecorder()
	writer := &sandboxedWriter{ResponseWriter: kept}
	writer.Header().Set("Content-Security-Policy", trusted)
	if !trustPolicy(writer, trusted) {
		t.Fatal("trustPolicy did not find the sandboxed writer")
	}
	writer.WriteHeader(http.StatusOK)
	if got := kept.Header().Get("Content-Security-Policy"); got != trusted {
		t.Errorf("policy = %q, want the trusted one kept", got)
	}

	forged := httptest.NewRecorder()
	other := &sandboxedWriter{ResponseWriter: forged}
	other.Header().Set("Content-Security-Policy", trusted)
	other.WriteHeader(http.StatusOK)
	if got := forged.Header().Get("Content-Security-Policy"); got != responsePolicy {
		t.Errorf("policy = %q, want the sandbox over a policy nobody trusted", got)
	}

	doubled := httptest.NewRecorder()
	twice := &sandboxedWriter{ResponseWriter: doubled}
	twice.Header().Add("Content-Security-Policy", trusted)
	twice.Header().Add("Content-Security-Policy", "script-src *")
	trustPolicy(twice, trusted)
	twice.WriteHeader(http.StatusOK)
	if got := doubled.Header().Values("Content-Security-Policy"); len(got) != 1 || got[0] != responsePolicy {
		t.Errorf("policies = %q, want the sandbox when a second policy was added", got)
	}
	if trustPolicy(httptest.NewRecorder(), trusted) {
		t.Error("trustPolicy reported a sandboxed writer where there is none")
	}
}

// Author text reaches the page as data only: nothing in a title, an opening
// message or the custom CSS can close the config element or start a script.
func TestAChatPageKeepsAuthorTextInsideItsData(t *testing.T) {
	t.Parallel()
	hostile := `</script><script>alert(1)</script><!--` + "\u2028\u2029&"
	data, err := scriptJSON(chatPageConfig{
		I18n:            map[string]string{"title": hostile},
		InitialMessages: []string{hostile},
		CustomCSS:       hostile + `} body { background: url("javascript:x") }`,
	})
	if err != nil {
		t.Fatalf("scriptJSON() error = %v", err)
	}
	page := renderChatPage(hostile, data, "/chat-widget/v1/hosted.js", "n0nce")
	if count := strings.Count(strings.ToLower(page), "</script"); count != 2 {
		t.Errorf("page closes a script %d times, want twice (the config and the widget):\n%s", count, page)
	}
	if count := strings.Count(strings.ToLower(page), "<script"); count != 2 {
		t.Errorf("page opens a script %d times, want twice:\n%s", count, page)
	}
	start := strings.Index(page, `id="kilasflow-chat-config">`) + len(`id="kilasflow-chat-config">`)
	end := strings.Index(page[start:], "</script>")
	if inside := page[start : start+end]; strings.ContainsAny(inside, "<>&\u2028\u2029") {
		t.Errorf("the config carries a raw <, >, & or line separator a script element could misread:\n%s", inside)
	}
	if strings.Contains(page, "<!--") {
		t.Errorf("page carries raw author markup:\n%s", page)
	}
	var config chatPageConfig
	if err := json.Unmarshal([]byte(page[start:start+end]), &config); err != nil {
		t.Fatalf("the config is not JSON: %v", err)
	}
	if config.I18n["title"] != hostile || config.InitialMessages[0] != hostile {
		t.Errorf("config = %+v, want the author's text intact as data", config)
	}
	if !strings.Contains(page, "<title>&lt;/script&gt;") {
		t.Errorf("title is not escaped:\n%s", page)
	}
}

// A message is answered in the chat's mode, except that loading a session by
// hand never streams, and a mode this server does not serve — which only a
// document that skipped validation carries — answers from the run's result.
func TestAChatMessageIsAnsweredInItsMode(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		mode, action, want string
	}{
		{"", ChatActionSend, ChatRespondLastNode},
		{ChatRespondLastNode, ChatActionSend, ChatRespondLastNode},
		{ChatRespondStreaming, ChatActionSend, ChatRespondStreaming},
		{ChatRespondStreaming, ChatActionLoad, ChatRespondLastNode},
		{ChatRespondNode, ChatActionSend, ChatRespondNode},
		{ChatRespondNode, ChatActionLoad, ChatRespondNode},
		{ChatRespondNodes, ChatActionSend, ChatRespondLastNode},
		{"somethingElse", ChatActionSend, ChatRespondLastNode},
	} {
		if got := chatAnswerMode(chatSettings{responseMode: test.mode}, test.action); got != test.want {
			t.Errorf("mode %q, action %s answers %s, want %s", test.mode, test.action, got, test.want)
		}
	}
}

// Read slots are per workspace: one tenant at its bound does not hold up
// another, and a caller who leaves while waiting is not left holding a slot.
func TestChatReadSlotsArePerTenant(t *testing.T) {
	t.Parallel()
	var set chatReadSlots
	var releases []func()
	for range maxChatHistoryReadsPerTenant {
		release, ok := set.acquire(context.Background(), "tenant-a", time.Second)
		if !ok {
			t.Fatal("a slot under the bound was refused")
		}
		releases = append(releases, release)
	}
	if _, ok := set.acquire(context.Background(), "tenant-a", 20*time.Millisecond); ok {
		t.Error("a slot past the bound was granted")
	}
	if release, ok := set.acquire(context.Background(), "tenant-b", 20*time.Millisecond); !ok {
		t.Error("another tenant was held up by tenant-a's reads")
	} else {
		release()
	}
	gone, cancel := context.WithCancel(context.Background())
	cancel()
	if _, ok := set.acquire(gone, "tenant-a", time.Second); ok {
		t.Error("a caller who left was granted a slot")
	}
	releases[0]()
	if release, ok := set.acquire(context.Background(), "tenant-a", time.Second); !ok {
		t.Error("a freed slot was not granted")
	} else {
		release()
	}
}

// manyPartForm is a multipart body of count small fields.
func manyPartForm(t *testing.T, count int) (*bytes.Buffer, string) {
	t.Helper()
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	for index := range count {
		if err := form.WriteField(fmt.Sprintf("f%d", index), "x"); err != nil {
			t.Fatal(err)
		}
	}
	if err := form.Close(); err != nil {
		t.Fatal(err)
	}
	return &body, form.FormDataContentType()
}

// A chat and an MCP server read their raw body themselves, so the generic
// decode is not run for them: a multipart body of thousands of parts sent to a
// chat that takes no files is refused with 415 by the chat's own reader, and
// was never parsed into a delivery body on the way. Any other trigger still
// gets its body decoded.
func TestAChatsBodyIsNotDecodedGenerically(t *testing.T) {
	t.Parallel()
	triggers := NewRegistry()
	for nodeType, kind := range map[string]TriggerKind{"test.chat": {Chat: true}, "test.mcp": {MCP: true}, "test.hook": {Shape: ShapeEnvelope}} {
		if err := triggers.Register(nodeType, kind); err != nil {
			t.Fatal(err)
		}
	}
	handler := NewHandler(nil, nil, nil, nil, Limits{MaxBodyBytes: 1 << 20}).WithTriggers(triggers)
	for nodeType, wantDecoded := range map[string]bool{"test.chat": false, "test.mcp": false, "test.hook": true} {
		body, contentType := manyPartForm(t, 5000)
		request := httptest.NewRequest(http.MethodPost, "/webhook/route-chat/chat", body)
		request.Header.Set("Content-Type", contentType)
		binding := chatBinding(map[string]any{"public": true})
		binding.NodeType = nodeType
		delivery, err := handler.readDelivery(request, binding, nil)
		if err != nil {
			t.Fatalf("%s: readDelivery() error = %v", nodeType, err)
		}
		if decoded := delivery.Body != nil; decoded != wantDecoded {
			t.Errorf("%s: body decoded = %v, want %v", nodeType, decoded, wantDecoded)
		}
		if nodeType == "test.chat" {
			if _, refusal := readChatMessage(delivery, chatSettingsOf(binding)); refusal == nil || refusal.status != http.StatusUnsupportedMediaType {
				t.Errorf("a form to a chat without uploads = %+v, want 415", refusal)
			}
		}
	}
}

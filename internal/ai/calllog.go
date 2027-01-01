package ai

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"strconv"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/kilaslab/kilas-flow/internal/execution"
)

// The call log is the durable record of what an AI node did: every model call
// and every tool call, in order, each with what went in, what came out, what
// it cost and how long it took. It travels on the ai.* events while the node
// runs and is written with the node's own run row, so an execution read later
// shows the same tree the live view showed.
//
// Its bounds are fixed rather than configured. Execution data has no general
// size limit to follow — the one per-node bound that exists is the Code node's
// console (code.javascript_max_console_bytes, 64 KiB) — and a log is written
// by a model, not by the workflow's author, so the bound has to hold whatever
// the model says:
//
//   - one text field (a message's content or reasoning, a tool's input,
//     output or error) keeps its first MaxCallTextBytes;
//   - one call keeps at most MaxCallEntryBytes of what went in and as much of
//     what came out, and the messages it lists get half of the first;
//   - one node run keeps at most MaxCallLogBytes of payload across its calls,
//     after which a call is recorded with its name, status, timing and token
//     counts but without its payload;
//   - one node run keeps at most MaxCallLogEntries calls, after which calls
//     are counted and not recorded.
//
// Whatever is cut says so: the field's name and its original size in bytes
// are kept in the entry's Truncated map.
const (
	MaxCallTextBytes  = 8 << 10
	MaxCallEntryBytes = 64 << 10
	MaxCallLogBytes   = 512 << 10
	MaxCallLogEntries = 1000
)

// CallKind says what a logged call invoked.
type CallKind string

const (
	CallModel CallKind = "model"
	CallTool  CallKind = "tool"
)

// CallPurpose says why a model call was made. Two calls to the same model in
// one item are otherwise the same row twice over — same name, same item —
// and a reader debugging a run needs to know which was the answer and which
// was the retry, or which turn of an agent's loop a call was, without
// counting rows.
type CallPurpose string

const (
	// CallStep is one turn of an agent's tool loop; Iteration numbers it.
	CallStep CallPurpose = "step"
	// CallAnswer is the call that asks for an item's answer: a chain's, or a
	// provider app node's.
	CallAnswer CallPurpose = "answer"
	// CallRepair asks again because the answer did not match the output
	// schema; Iteration is the attempt, so the first repair is 2.
	CallRepair CallPurpose = "repair"
	// CallSummary shortens an agent's conversation when it has grown past the
	// size the agent was given; Iteration is the turn it came before.
	CallSummary CallPurpose = "summary"
)

// CallStatus is where a logged call stands.
type CallStatus string

const (
	CallRunning CallStatus = "running"
	// CallWaiting is a tool call the run is paused on.
	CallWaiting   CallStatus = "waiting"
	CallCompleted CallStatus = "completed"
	CallFailed    CallStatus = "failed"
)

// Fields named in CallEntry.Truncated and CallMessage.Truncated.
const (
	truncatedContent   = "content"
	truncatedReasoning = "reasoning"
	truncatedToolCalls = "toolCalls"
	truncatedInput     = "input"
	truncatedOutput    = "output"
	truncatedError     = "error"
	// truncatedEntry marks a call whose whole payload was left out because
	// the node run's log had reached MaxCallLogBytes.
	truncatedEntry = "entry"
)

// CallMessage is one conversation turn as the log keeps it.
//
// It is a Message without what a log must never hold: images are a count,
// never their bytes, and long text is cut to MaxCallTextBytes.
type CallMessage struct {
	Role       Role       `json:"role"`
	Content    string     `json:"content,omitempty"`
	Reasoning  string     `json:"reasoning,omitempty"`
	ToolCalls  []ToolCall `json:"toolCalls,omitempty"`
	ToolCallID string     `json:"toolCallId,omitempty"`
	Name       string     `json:"name,omitempty"`
	// Images is how many pictures travelled with the turn. Their bytes stay
	// in the binary store and are never copied into a log.
	Images int `json:"images,omitempty"`
	// Truncated maps a field that was cut to its original size in bytes.
	Truncated map[string]int `json:"truncated,omitempty"`
}

// CallEntry is one model call or one tool call.
//
// An entry is published twice — once when the call starts and once when it
// ends — and the two halves are merged by ID, so a reader that joins late
// still gets a whole row from the half it saw.
type CallEntry struct {
	ID string `json:"id"`
	// ParentID is the call this one happened inside: the model call that asked
	// for a tool, or the tool call that made a model call of its own.
	ParentID string   `json:"parentId,omitempty"`
	Kind     CallKind `json:"kind"`
	// Name is the model's name or the tool's.
	Name string `json:"name"`
	// Source is the display name of the sub-node that provided a tool.
	Source string `json:"source,omitempty"`
	// Item is the index of the input item the call was made for.
	Item int `json:"item"`
	// Iteration is the turn of an agent's loop, or the attempt of a chain's
	// answer, counting from one.
	Iteration int `json:"iteration,omitempty"`
	// Purpose is why a model call was made. Absent on a tool call, on a model
	// call a tool made (its parent says why), and in logs written before it
	// existed.
	Purpose   CallPurpose `json:"purpose,omitempty"`
	Status    CallStatus  `json:"status"`
	StartedAt time.Time   `json:"startedAt"`
	// DurationMs is absent while the call runs.
	DurationMs *int64 `json:"durationMs,omitempty"`

	// Messages are the turns this model call added to the conversation.
	// PreviousMessages is how many turns before them were sent as well; they
	// are the messages, responses and tool results of the calls listed above
	// this one, and repeating them in every call would grow the log with the
	// square of the conversation.
	Messages         []CallMessage `json:"messages,omitempty"`
	PreviousMessages int           `json:"previousMessages,omitempty"`
	// OmittedMessages is how many of this call's own turns were left out
	// because they did not fit the entry.
	OmittedMessages int          `json:"omittedMessages,omitempty"`
	Response        *CallMessage `json:"response,omitempty"`
	Usage           *Usage       `json:"usage,omitempty"`
	FinishReason    string       `json:"finishReason,omitempty"`

	// Input is a tool call's arguments: the JSON the model sent, or a JSON
	// string when that text did not parse or had to be cut.
	Input  json.RawMessage `json:"input,omitempty"`
	Output string          `json:"output,omitempty"`
	Error  string          `json:"error,omitempty"`

	// Truncated maps a field that was cut to its original size in bytes.
	Truncated map[string]int `json:"truncated,omitempty"`
}

// CallLog is the calls of one node run, in the order they started.
type CallLog struct {
	Entries []CallEntry `json:"entries"`
	// DroppedEntries counts calls past MaxCallLogEntries.
	DroppedEntries int `json:"droppedEntries,omitempty"`

	index map[string]int
	used  int
	// dropped are the calls already counted in DroppedEntries: a call is
	// published in two halves and is one dropped call, not two.
	dropped map[string]struct{}
}

// Apply merges one published half of a call into the log.
//
// It enforces the log's bounds on its own account rather than trusting the
// publisher: the recorder below already keeps to them, but the log is what
// gets stored, and an executor that publishes entries some other way must not
// be able to grow a row without limit.
func (log *CallLog) Apply(update CallEntry) {
	if update.ID == "" {
		return
	}
	if log.index == nil {
		log.index = make(map[string]int, len(log.Entries))
		for position, entry := range log.Entries {
			log.index[entry.ID] = position
			log.used += entry.payloadBytes()
		}
	}
	size := update.payloadBytes()
	if size > MaxCallEntryBytes || log.used+size > MaxCallLogBytes {
		update.dropPayload(size)
		size = 0
	}
	if position, known := log.index[update.ID]; known {
		log.used += size
		log.Entries[position].merge(update)
		return
	}
	if len(log.Entries) >= MaxCallLogEntries {
		if _, counted := log.dropped[update.ID]; !counted {
			if log.dropped == nil {
				log.dropped = map[string]struct{}{}
			}
			log.dropped[update.ID] = struct{}{}
			log.DroppedEntries++
		}
		return
	}
	log.used += size
	log.index[update.ID] = len(log.Entries)
	log.Entries = append(log.Entries, update)
}

// merge folds a later half of the same call into the entry.
func (entry *CallEntry) merge(update CallEntry) {
	entry.Status = update.Status
	if update.DurationMs != nil {
		entry.DurationMs = update.DurationMs
	}
	if len(update.Messages) > 0 {
		entry.Messages = update.Messages
		entry.PreviousMessages = update.PreviousMessages
		entry.OmittedMessages = update.OmittedMessages
	}
	if update.Response != nil {
		entry.Response = update.Response
	}
	if update.Usage != nil {
		entry.Usage = update.Usage
	}
	if update.FinishReason != "" {
		entry.FinishReason = update.FinishReason
	}
	if len(update.Input) > 0 {
		entry.Input = update.Input
	}
	if update.Output != "" {
		entry.Output = update.Output
	}
	if update.Error != "" {
		entry.Error = update.Error
	}
	for field, size := range update.Truncated {
		if entry.Truncated == nil {
			entry.Truncated = map[string]int{}
		}
		entry.Truncated[field] = size
	}
}

// payloadBytes is the size of what an entry carries beyond its header.
func (entry CallEntry) payloadBytes() int {
	size := len(entry.Input) + len(entry.Output) + len(entry.Error)
	for _, message := range entry.Messages {
		size += message.bytes()
	}
	if entry.Response != nil {
		size += entry.Response.bytes()
	}
	return size
}

// dropPayload leaves the entry's header and removes everything else, noting
// how much was removed.
func (entry *CallEntry) dropPayload(size int) {
	entry.Messages, entry.Response = nil, nil
	entry.Input, entry.Output, entry.Error = nil, "", ""
	entry.PreviousMessages, entry.OmittedMessages = 0, 0
	entry.Truncated = map[string]int{truncatedEntry: size}
}

func (message CallMessage) bytes() int {
	size := len(message.Content) + len(message.Reasoning)
	for _, call := range message.ToolCalls {
		size += len(call.Name) + len(call.Arguments)
	}
	return size
}

// CallRecorder builds the entries of one node run.
//
// One recorder serves every item the node processes, because the payload
// budget is the node run's, not the item's. Every method is safe on a nil
// recorder and returns nil, so a caller that keeps no log publishes events
// exactly as it did before the log existed.
type CallRecorder struct {
	*callCounter
	item    int
	logged  int
	sources map[string]string
	// inside is the tool call whose calls this recorder keeps, for an agent
	// that is itself a tool. It is empty for the node's own agent.
	inside string
}

// callCounter is what every recorder of one node run shares: the numbering of
// its calls and the size budget they are charged to.
type callCounter struct {
	mu     sync.Mutex
	prefix string
	next   int
	used   int
	scrub  func(string) string
	now    func() time.Time
}

// NewCallRecorder starts the log of one node run.
//
// scrub withholds the secrets the node has resolved from a piece of text. It
// runs before anything is cut, because a secret cut in half by a size limit
// no longer matches and its first half would be kept. Nil scrubs nothing.
func NewCallRecorder(scrub func(string) string) *CallRecorder {
	// A node resolved one item at a time runs once per item and its rows
	// share one stored log, so a counter alone would repeat an ID.
	var random [4]byte
	_, _ = rand.Read(random[:])
	return &CallRecorder{callCounter: &callCounter{
		prefix: hex.EncodeToString(random[:]), scrub: scrub, now: func() time.Time { return time.Now().UTC() },
	}}
}

// under returns a recorder for an agent that runs inside a tool call: a
// conversation of its own whose calls belong to that one.
func (recorder *CallRecorder) under(call *CallEntry) *CallRecorder {
	return &CallRecorder{callCounter: recorder.callCounter, item: call.Item, inside: call.ID}
}

// SetToolSource names the sub-node that provides a tool.
func (recorder *CallRecorder) SetToolSource(tool, node string) {
	if recorder == nil || tool == "" || node == "" {
		return
	}
	recorder.mu.Lock()
	defer recorder.mu.Unlock()
	if recorder.sources == nil {
		recorder.sources = map[string]string{}
	}
	recorder.sources[tool] = node
}

// BeginItem starts the calls of one input item: a new conversation, so the
// first model call lists every message it sends.
func (recorder *CallRecorder) BeginItem(index int) {
	if recorder == nil {
		return
	}
	recorder.mu.Lock()
	defer recorder.mu.Unlock()
	recorder.item, recorder.logged = index, 0
}

// StartModel records a model call of the agent's own loop. messages is the
// whole conversation being sent; the entry lists the turns added since the
// previous call.
func (recorder *CallRecorder) StartModel(iteration int, model string, messages []Message) *CallEntry {
	return recorder.StartModelFor(CallStep, iteration, model, messages)
}

// StartModelFor is StartModel for a call made for another purpose: a chain's
// answer and its repairs, or a provider app node's one call per item. The
// conversation rule is the same — the entry lists the turns added since the
// item's previous call — so a repair lists only the ask to fix the answer,
// whose rejected text is the previous call's response.
func (recorder *CallRecorder) StartModelFor(purpose CallPurpose, iteration int, model string, messages []Message) *CallEntry {
	return recorder.startModel("", purpose, iteration, model, messages, true)
}

// StartSummary records the model call that shortens an agent's conversation.
// It is a request of its own, so the entry lists all of it.
func (recorder *CallRecorder) StartSummary(iteration int, model string, messages []Message) *CallEntry {
	return recorder.startModel("", CallSummary, iteration, model, messages, false)
}

// RestartConversation makes the next model call list every message it sends:
// what it sends no longer begins with what the last one was sent, or a call
// that failed left no answer for the next one to follow.
func (recorder *CallRecorder) RestartConversation() {
	if recorder == nil {
		return
	}
	recorder.mu.Lock()
	defer recorder.mu.Unlock()
	recorder.logged = 0
}

func (recorder *CallRecorder) startModel(parentID string, purpose CallPurpose, iteration int, model string, messages []Message, conversation bool) *CallEntry {
	if recorder == nil {
		return nil
	}
	recorder.mu.Lock()
	defer recorder.mu.Unlock()
	entry := recorder.open(parentID, CallModel, model, iteration)
	entry.Purpose = purpose
	fresh := messages
	if conversation {
		if recorder.logged <= len(messages) {
			entry.PreviousMessages = recorder.logged
			fresh = messages[recorder.logged:]
		}
		// The response joins the conversation as its next turn and is shown
		// on this entry, so the next call does not list it again.
		recorder.logged = len(messages) + 1
	}
	entry.Messages, entry.OmittedMessages = recorder.boundMessages(fresh)
	recorder.spend(entry)
	return entry
}

// FinishModel records how a model call ended. It returns the second half of
// the entry StartModel returned.
func (recorder *CallRecorder) FinishModel(started *CallEntry, response ModelResponse, err error) *CallEntry {
	if recorder == nil || started == nil {
		return nil
	}
	recorder.mu.Lock()
	defer recorder.mu.Unlock()
	entry := recorder.close(started)
	if err != nil {
		entry.Status = CallFailed
		entry.Error = recorder.boundText(&entry.Truncated, truncatedError, err.Error())
	} else {
		message := recorder.boundMessage(response.Message)
		message.Role = RoleAssistant
		entry.Response = &message
		usage := response.Usage
		entry.Usage = &usage
		entry.FinishReason = response.FinishReason
	}
	recorder.spend(entry)
	return entry
}

// StartTool records a tool call the model asked for. parentID is the model
// call that asked.
func (recorder *CallRecorder) StartTool(parentID string, iteration int, name string, arguments json.RawMessage) *CallEntry {
	if recorder == nil {
		return nil
	}
	recorder.mu.Lock()
	defer recorder.mu.Unlock()
	entry := recorder.open(parentID, CallTool, name, iteration)
	entry.Source = recorder.sources[name]
	if len(arguments) > 0 {
		input, original := recorder.boundJSON(arguments)
		entry.Input = input
		if original > 0 {
			entry.Truncated = map[string]int{truncatedInput: original}
		}
	}
	recorder.spend(entry)
	return entry
}

// FinishTool records how a tool call ended: its output, or the failure the
// model was told about.
func (recorder *CallRecorder) FinishTool(started *CallEntry, output string, failure string) *CallEntry {
	if recorder == nil || started == nil {
		return nil
	}
	recorder.mu.Lock()
	defer recorder.mu.Unlock()
	entry := recorder.close(started)
	if failure != "" {
		entry.Status = CallFailed
		entry.Error = recorder.boundText(&entry.Truncated, truncatedError, failure)
	} else {
		entry.Output = recorder.boundText(&entry.Truncated, truncatedOutput, output)
	}
	recorder.spend(entry)
	return entry
}

// WaitTool records that a tool call has no answer yet and the run is paused
// on it.
func (recorder *CallRecorder) WaitTool(started *CallEntry) *CallEntry {
	if recorder == nil || started == nil {
		return nil
	}
	entry := *started
	entry.Status = CallWaiting
	// The start carried them, and an update says only what changed.
	entry.Input, entry.Truncated = nil, nil
	return &entry
}

// ContinueConversation takes up the conversation of a paused run, whose last
// model call was sent sent turns: the next call lists what was added since.
func (recorder *CallRecorder) ContinueConversation(sent int) {
	if recorder == nil {
		return
	}
	recorder.mu.Lock()
	defer recorder.mu.Unlock()
	recorder.logged = sent + 1
}

// open starts an entry's first half.
func (recorder *CallRecorder) open(parentID string, kind CallKind, name string, iteration int) *CallEntry {
	recorder.next++
	if parentID == "" {
		parentID = recorder.inside
	}
	return &CallEntry{
		ID: recorder.prefix + "-" + strconv.Itoa(recorder.next), ParentID: parentID,
		Kind: kind, Name: name, Item: recorder.item, Iteration: iteration,
		Status: CallRunning, StartedAt: recorder.now(),
	}
}

// close starts an entry's second half: the same header, completed, timed.
func (recorder *CallRecorder) close(started *CallEntry) *CallEntry {
	duration := recorder.now().Sub(started.StartedAt).Milliseconds()
	return &CallEntry{
		ID: started.ID, ParentID: started.ParentID, Kind: started.Kind, Name: started.Name,
		Source: started.Source, Item: started.Item, Iteration: started.Iteration, Purpose: started.Purpose,
		Status: CallCompleted, StartedAt: started.StartedAt, DurationMs: &duration,
	}
}

// spend charges an entry's payload to the node run's budget, or removes the
// payload when the budget is gone.
func (recorder *CallRecorder) spend(entry *CallEntry) {
	size := entry.payloadBytes()
	if size > MaxCallEntryBytes || recorder.used+size > MaxCallLogBytes {
		entry.dropPayload(size)
		return
	}
	recorder.used += size
}

// boundMessages keeps the newest turns that fit half an entry, and the system
// prompt when it leads them: the instructions and the latest turns are what a
// reader debugging a call needs, and a long stored history is what does not
// fit.
func (recorder *CallRecorder) boundMessages(messages []Message) ([]CallMessage, int) {
	if len(messages) == 0 {
		return nil, 0
	}
	budget := MaxCallEntryBytes / 2
	bounded := make([]CallMessage, len(messages))
	keep := make([]bool, len(messages))
	if messages[0].Role == RoleSystem {
		bounded[0] = recorder.boundMessage(messages[0])
		keep[0] = true
		budget -= bounded[0].bytes()
	}
	for index := len(messages) - 1; index >= 0 && !keep[index]; index-- {
		message := recorder.boundMessage(messages[index])
		if message.bytes() > budget {
			break
		}
		budget -= message.bytes()
		bounded[index], keep[index] = message, true
	}
	kept := make([]CallMessage, 0, len(messages))
	for index, message := range bounded {
		if keep[index] {
			kept = append(kept, message)
		}
	}
	return kept, len(messages) - len(kept)
}

func (recorder *CallRecorder) boundMessage(message Message) CallMessage {
	bounded := CallMessage{
		Role: message.Role, ToolCallID: message.ToolCallID, Name: message.Name, Images: len(message.Images),
	}
	bounded.Content = recorder.boundText(&bounded.Truncated, truncatedContent, message.Content)
	bounded.Reasoning = recorder.boundText(&bounded.Truncated, truncatedReasoning, message.Reasoning)
	if len(message.ToolCalls) > 0 {
		bounded.ToolCalls = make([]ToolCall, 0, len(message.ToolCalls))
		original := 0
		for _, call := range message.ToolCalls {
			arguments, cut := recorder.boundJSON(call.Arguments)
			original += cut
			bounded.ToolCalls = append(bounded.ToolCalls, ToolCall{ID: call.ID, Name: call.Name, Arguments: arguments})
		}
		if original > 0 {
			markTruncated(&bounded.Truncated, truncatedToolCalls, original)
		}
	}
	return bounded
}

// withhold returns err with the secrets the node has resolved taken out of its
// text, or err itself when it holds none.
func (recorder *CallRecorder) withhold(err error) error {
	if recorder == nil || recorder.scrub == nil || err == nil {
		return err
	}
	text := err.Error()
	scrubbed := recorder.scrub(text)
	if scrubbed == text {
		return err
	}
	return &withheldError{text: scrubbed, cause: err}
}

// withheldError is an error whose text had a secret in it. What it is stays
// readable: only its words are changed.
type withheldError struct {
	text  string
	cause error
}

func (err *withheldError) Error() string { return err.text }

func (err *withheldError) Unwrap() error { return err.cause }

// boundText scrubs a text field and cuts it to MaxCallTextBytes on a rune
// boundary, noting the original size when it cut.
func (recorder *CallRecorder) boundText(truncated *map[string]int, field, text string) string {
	if recorder.scrub != nil {
		text = recorder.scrub(text)
	}
	if len(text) <= MaxCallTextBytes {
		return text
	}
	markTruncated(truncated, field, len(text))
	return cutText(text, MaxCallTextBytes)
}

// boundJSON scrubs and redacts a JSON value and returns it, or a JSON string
// of its first MaxCallTextBytes when it is too long or is not JSON at all.
// The second result is the original size when the value was cut, else zero.
func (recorder *CallRecorder) boundJSON(raw json.RawMessage) (json.RawMessage, int) {
	if len(raw) == 0 {
		return nil, 0
	}
	text := string(raw)
	if recorder.scrub != nil {
		text = recorder.scrub(text)
	}
	if json.Valid([]byte(text)) {
		// Redacted while it is still an object: once cut it is a string, and
		// key-based redaction can no longer see a key inside it.
		redacted := execution.Redact(json.RawMessage(text))
		text = string(redacted)
		// Compacted, so indentation does not count towards the cut.
		var compact bytes.Buffer
		if err := json.Compact(&compact, redacted); err == nil {
			text = compact.String()
		}
		if len(text) <= MaxCallTextBytes {
			return json.RawMessage(text), 0
		}
	}
	original := 0
	if len(text) > MaxCallTextBytes {
		original = len(text)
		text = cutText(text, MaxCallTextBytes)
	}
	return jsonString(text), original
}

func markTruncated(truncated *map[string]int, field string, size int) {
	if *truncated == nil {
		*truncated = map[string]int{}
	}
	(*truncated)[field] = size
}

// cutText returns at most limit bytes of text without splitting a rune.
func cutText(text string, limit int) string {
	if len(text) <= limit {
		return text
	}
	for limit > 0 && !utf8.RuneStart(text[limit]) {
		limit--
	}
	return text[:limit]
}

// A tool that calls a model of its own makes a call the agent's loop never
// sees. The scope a tool runs under lets it record that call as a child of
// the tool call, the way RecordToolUsage lets it report the tokens.

type callScopeKey struct{}

type callScope struct {
	recorder *CallRecorder
	parent   *CallEntry
	// progress publishes calls while the tool is still running.
	progress func(calls []CallEntry)
	mu       sync.Mutex
	nested   []CallEntry
}

func withCallScope(ctx context.Context, recorder *CallRecorder, parent *CallEntry, progress func([]CallEntry)) (context.Context, *callScope) {
	if recorder == nil || parent == nil {
		return ctx, nil
	}
	scope := &callScope{recorder: recorder, parent: parent, progress: progress}
	return context.WithValue(ctx, callScopeKey{}, scope), scope
}

// AgentInTool is what an agent that runs inside a tool call reports to: a
// recorder that keeps its calls under the tool's, and a sink that shows them
// while they happen (EventToolProgress). Its other events stay inside, because
// a reader of the outer agent's events would take them for that agent's own
// turns and text. Called anywhere else it returns nil, nil.
func AgentInTool(ctx context.Context) (*CallRecorder, EventSink) {
	scope, _ := ctx.Value(callScopeKey{}).(*callScope)
	if scope == nil {
		return nil, nil
	}
	return scope.recorder.under(scope.parent), func(event Event) {
		calls := event.Nested
		if event.Call != nil {
			calls = append([]CallEntry{*event.Call}, calls...)
		}
		if len(calls) > 0 {
			scope.progress(calls)
		}
	}
}

// calls returns the calls made inside the tool call, in order.
func (scope *callScope) calls() []CallEntry {
	if scope == nil {
		return nil
	}
	scope.mu.Lock()
	defer scope.mu.Unlock()
	return scope.nested
}

// CompleteInTool makes one model call from inside a tool and records it under
// the tool call that is running. Called anywhere else it is model.Complete.
func CompleteInTool(ctx context.Context, model ChatModel, request ModelRequest) (ModelResponse, error) {
	scope, _ := ctx.Value(callScopeKey{}).(*callScope)
	if scope == nil {
		return model.Complete(ctx, request)
	}
	started := scope.recorder.startModel(scope.parent.ID, "", 0, request.Model, request.Messages, false)
	response, err := model.Complete(ctx, request)
	if finished := scope.recorder.FinishModel(started, response, err); finished != nil {
		started.merge(*finished)
		scope.mu.Lock()
		scope.nested = append(scope.nested, *started)
		scope.mu.Unlock()
	}
	return response, err
}

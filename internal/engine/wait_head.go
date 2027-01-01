package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"

	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/runmemory"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// largestInputKept is how much text of a pause's input is kept in the head of a
// large checkpoint. Only the one who resumes the run needs more.
const largestInputKept = 1 << 20

// headsRemembered is how many heads are kept, of at most about
// largestInputKept each.
const headsRemembered = 64

// checkpointHeads remembers the heads of large checkpoints. Pages and chats ask
// for the same one every second while a run waits, and a checkpoint never
// changes.
type checkpointHeads struct {
	mu    sync.Mutex
	heads map[uint]json.RawMessage
}

func (known *checkpointHeads) get(waitID uint) json.RawMessage {
	known.mu.Lock()
	defer known.mu.Unlock()
	return known.heads[waitID]
}

func (known *checkpointHeads) put(waitID uint, head json.RawMessage) {
	known.mu.Lock()
	defer known.mu.Unlock()
	if known.heads == nil || len(known.heads) >= headsRemembered {
		known.heads = map[uint]json.RawMessage{}
	}
	known.heads[waitID] = head
}

// withHead gives a wait whose checkpoint the store left out, because it is
// large, a checkpoint that says the same about the wait and holds none of the
// run's data. It is for those who show or follow a wait; WholeWait is for who
// ends it.
func (service *Service) withHead(ctx context.Context, wait repository.Wait) (repository.Wait, error) {
	if len(wait.Checkpoint) > 0 || wait.CheckpointBytes == 0 {
		return wait, nil
	}
	if wait.Checkpoint = service.heads.get(wait.ID); len(wait.Checkpoint) > 0 {
		return wait, nil
	}
	whole, done, err := service.WholeWait(ctx, wait)
	if err != nil {
		return repository.Wait{}, err
	}
	defer done()
	if wait.Checkpoint, err = shortCheckpoint(whole.Checkpoint); err != nil {
		return repository.Wait{}, err
	}
	service.heads.put(wait.ID, wait.Checkpoint)
	return wait, nil
}

// WholeWait is the wait with its whole checkpoint. done is called when that is
// not needed any more.
func (service *Service) WholeWait(ctx context.Context, wait repository.Wait) (whole repository.Wait, done func(), err error) {
	if wait.CheckpointBytes == 0 {
		return wait, func() {}, nil
	}
	if bytes := dataCopies * wait.CheckpointBytes; runmemory.From(ctx) != nil || service.memory == nil || bytes <= smallRead {
		done, err = service.ReadMemory(ctx, bytes)
	} else {
		// Asked for as an answer is: with it a run goes on, or is shown how it can.
		var account *runmemory.Account
		account, err = service.takeToRead(ctx, service.memory.Answer(), bytes, readWait)
		done = account.Close
	}
	if err != nil {
		return repository.Wait{}, nil, err
	}
	if wait.Checkpoint, err = service.executions.WaitCheckpoint(ctx, wait.ID); err != nil {
		done()
		return repository.Wait{}, nil, err
	}
	return wait, done, nil
}

// shortCheckpoint is a checkpoint with only what it says about its wait.
func shortCheckpoint(raw []byte) (json.RawMessage, error) { return shortened(raw, largestInputKept) }

// endedCheckpoint is what stays of the checkpoint of a wait that ended with its run (see
// leftWhenOver).
func endedCheckpoint(wait repository.Wait) ([]byte, error) {
	left, err := shortened(wait.Checkpoint, 0)
	if err != nil {
		return nil, err
	}
	if _, serves := FormPageOf(wait); !serves && (wait.Mode == WaitModeInterval || wait.Mode == WaitModeUntil) {
		return []byte{}, nil
	}
	return left, nil
}

// shortened is a checkpoint without the run's data but for an input of up to most bytes.
func shortened(raw []byte, most int) (json.RawMessage, error) {
	head, err := readCheckpointHead(raw)
	if err != nil {
		return nil, err
	}
	_, rest, err := readShared(raw)
	if err != nil {
		return nil, err
	}
	var also struct {
		ContinueAtLimit bool               `json:"continueAtLimit"`
		Completed       map[string]present `json:"completed"`
		Pending         []struct {
			NodeID string `json:"nodeId"`
		} `json:"pending"`
	}
	if err := json.Unmarshal(rest, &also); err != nil {
		return nil, fmt.Errorf("decode wait checkpoint: %w", err)
	}
	short := shortenedCheckpoint{
		// None of its data is in a list any more.
		Version: min(head.Version, checkpointVersionReenter), SuspendNode: head.SuspendNode, Reenter: bool(head.Reenter),
		ChatMessage: head.ChatMessage, ContinueAtLimit: also.ContinueAtLimit, ResumeMethod: head.ResumeMethod, Page: head.Page,
		Completed: make(map[string]bool, len(also.Completed)), Pending: also.Pending,
	}
	if head.Partial {
		short.Partial = &struct{}{}
	}
	for nodeID := range also.Completed {
		short.Completed[nodeID] = true
	}
	if short.InputLeftOut = longerThan(head.Input, most); !short.InputLeftOut {
		short.Input = head.Input
	}
	return json.Marshal(short)
}

// shortenedCheckpoint is what shortCheckpoint writes.
type shortenedCheckpoint struct {
	Version         int                `json:"version"`
	SuspendNode     string             `json:"suspendNode"`
	Partial         *struct{}          `json:"partial,omitempty"`
	Reenter         bool               `json:"reenter,omitempty"`
	Input           workflow.NodeInput `json:"input,omitempty"`
	InputLeftOut    bool               `json:"inputLeftOut,omitempty"`
	ChatMessage     string             `json:"chatMessage,omitempty"`
	ContinueAtLimit bool               `json:"continueAtLimit,omitempty"`
	ResumeMethod    string             `json:"resumeMethod,omitempty"`
	Page            json.RawMessage    `json:"page,omitempty"`
	Completed       map[string]bool    `json:"completed,omitempty"`
	Pending         any                `json:"pending,omitempty"`
}

// overCheckpoint is shortCheckpoint for an answered wait, without its input: only who
// answers needs that.
func overCheckpoint(whole Checkpoint) ([]byte, error) {
	type pending struct {
		NodeID string `json:"nodeId"`
	}
	waiting := make([]pending, 0, len(whole.Pending))
	for _, node := range whole.Pending {
		waiting = append(waiting, pending{node.NodeID})
	}
	short := shortenedCheckpoint{
		Version: min(whole.Version, checkpointVersionReenter), SuspendNode: whole.SuspendNode, Reenter: len(whole.Reenter) > 0,
		InputLeftOut: len(whole.Input) > 0, ChatMessage: whole.ChatMessage, ContinueAtLimit: whole.ContinueAtLimit, ResumeMethod: whole.ResumeMethod, Page: whole.Page,
		Completed: make(map[string]bool, len(whole.Completed)), Pending: waiting,
	}
	if whole.Partial != nil {
		short.Partial = &struct{}{}
	}
	for nodeID := range whole.Completed {
		short.Completed[nodeID] = true
	}
	return json.Marshal(short)
}

// longerThan reports whether the items of an input are longer than most.
func longerThan(input workflow.NodeInput, most int) bool {
	for _, items := range input {
		for _, item := range items {
			if most -= dataSize(item.JSON, most); most < 0 {
				return true
			}
		}
	}
	return false
}

// WholeWaitReader reads the checkpoint of a wait that came without all of it.
// Service is one.
type WholeWaitReader interface {
	WholeWait(ctx context.Context, wait repository.Wait) (whole repository.Wait, done func(), err error)
}

// ReadChatPause is ChatPauseOf for the one who answers the chat, who needs the
// items as well, however many they are. from is where the wait came from.
func ReadChatPause(ctx context.Context, from any, wait repository.Wait) (ChatPause, bool, error) {
	pause, readable := ChatPauseOf(wait)
	reader, can := from.(WholeWaitReader)
	if !readable || !pause.ItemsLeftOut || !can {
		return pause, readable && !pause.ItemsLeftOut, nil
	}
	whole, done, err := reader.WholeWait(ctx, wait)
	if err != nil {
		return ChatPause{}, false, err
	}
	defer done()
	pause, readable = ChatPauseOf(whole)
	return pause, readable, nil
}

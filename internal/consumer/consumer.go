// Package consumer keeps long-lived message consumers running: triggers that
// hold a subscription open at a message broker instead of asking for new items
// at intervals, as package poller does.
//
// A broker's messages are at-least-once here. A run is in the database before
// its message is acknowledged, so nothing that dies in between loses one, and a
// message the broker sends again is recognised by its Key.
package consumer

import (
	"context"
	"encoding/json"
	"log/slog"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/triggerproblem"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// Message is one broker message as a run receives it.
type Message struct {
	// Key names the message for good: a broker that sends it again sends the same key.
	// Empty for a message that has no identity, which is never held to be a repeat.
	Key string
	// Repeat says the broker may have sent this message before. Only such a message is
	// compared with the ones already stored; see Deliver.
	Repeat bool
	// JSON is the item the run starts with.
	JSON map[string]any
	// Object is that item where the broker sent it as a JSON object, in place of
	// JSON: it can wait for its turn, and taken apart it is ten times as large.
	Object json.RawMessage
}

// Item is what the run starts with, whichever field holds it.
func (message Message) Item() any {
	if message.Object != nil {
		return message.Object
	}
	return message.JSON
}

// Deliver stores a run for one message. It returns nil once the run is in the database, or
// once a run of the same Key was found there, and only then may the message be acknowledged.
// It waits while the workspace's queue is full. After an error the message must stay with
// the broker and Consume must return.
type Deliver func(ctx context.Context, message Message) error

// Claim is one trigger this process consumes for.
type Claim struct {
	TriggerID                       string // the row's ID, stable while the workflow stays active
	TenantID, WorkflowID, VersionID string
	Node                            workflow.Node
	Document                        workflow.Document
	Request                         engine.Request // credentials of the tenant
	Logger                          *slog.Logger
	// MaxMessageBytes is the largest message that may start a run, the limit
	// webhook bodies have. A handler reads no larger one and returns TooLarge.
	MaxMessageBytes int64
	// Budget bounds the messages this process holds. A handler asks it for the
	// size of a message before it reads the message, for the claim's TenantID,
	// and gives the bytes back once the message is stored or given up.
	Budget *Budget
	// Connected is called when the subscription stands; it ends the backoff.
	Connected func()
	// Impaired says what is wrong while the subscription stands, and None once
	// nothing is any more: a topic of which a part cannot be read. It is shown
	// beside the trigger and changes nothing else, and may come before Connected.
	Impaired func(problem triggerproblem.Code)
}

// Handler holds one subscription open. Consume blocks until ctx ends (then it returns nil
// after leaving the broker in order) or the subscription fails. An error that is
// marked with Lasting is tried again less often. What the editor says about it is
// triggerproblem.Of of the error.
type Handler interface {
	Consume(ctx context.Context, claim Claim, deliver Deliver) error
}

package webhook

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"time"

	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/repository"
)

// A form's first page starts a run, and nothing about a plain HTML post says
// whether it is the first: a second press of the button while the answer is on
// its way, and a reload of the thank-you page, send the same request again.
// The pages run no script, so the page itself carries what tells them apart:
// every copy that is served holds a value of its own, and the same answers
// from the same copy are one submission.
//
// It is remembered as a delivery claim, the row a webhook sender's own
// delivery ID is remembered by, so it holds across server processes and on
// both databases, and a server that died between the claim and the run leaves
// a claim the repeat finishes (see acceptRun).
//
// The later pages of a form need none of this: each is its run's own wait,
// whose token one submission spends.

const (
	// formSendKeyField is the hidden field that carries the value.
	formSendKeyField = "kilasflow-send-key"

	// formSendWindow is how long a submission is remembered. A tab left open
	// on the thank-you page is reloaded by the browser itself hours later.
	formSendWindow = 24 * time.Hour

	// formSendKeyLength is the length of a value newSendKey mints.
	formSendKeyLength = 22
)

// newSendKey mints the value of one copy of a page. Without one the page
// works as before, and only a repeat is not recognised.
func newSendKey() string {
	var random [16]byte
	if _, err := rand.Read(random[:]); err != nil {
		return ""
	}
	return base64.RawURLEncoding.EncodeToString(random[:])
}

// takeSendKey removes the page's value from a submission and answers the
// identifier it is claimed by: the value and the answers together. With the
// value alone, somebody who goes back, corrects an answer and sends again
// would be thanked for something nobody received.
//
// Empty when the submission carries no value, which is every program that
// posts to the form on its own: two equal posts of such a program are two
// submissions.
func takeSendKey(delivery *Delivery) string {
	fields, ok := delivery.Body.(map[string]any)
	if !ok {
		return ""
	}
	key, present := fields[formSendKeyField]
	if !present {
		return ""
	}
	delete(fields, formSendKeyField)
	value, ok := key.(string)
	if !ok || len(value) != formSendKeyLength {
		return ""
	}
	// The decoded answers, not the raw body: a browser draws a new multipart
	// boundary for every post.
	answers, err := json.Marshal(fields)
	if err != nil {
		return ""
	}
	sum := sha256.New()
	sum.Write([]byte(value))
	sum.Write([]byte{0})
	sum.Write(answers)
	return "form:" + hex.EncodeToString(sum.Sum(nil))
}

type formSendContextKey struct{}

func withFormSend(r *http.Request, id string) {
	*r = *r.WithContext(context.WithValue(r.Context(), formSendContextKey{}, id))
}

func formSendFrom(r *http.Request) (string, bool) {
	id, ok := r.Context().Value(formSendContextKey{}).(string)
	return id, ok
}

// sentBefore answers a submission that was received already the way the first
// one is answered: the caller goes on with the run that one started, so the
// person reads the same thank-you page, or is sent on to the same next page.
// A run that is not there any more was still received.
func (handler *Handler) sentBefore(w http.ResponseWriter, r *http.Request, binding repository.WebhookBinding, executionID string) (execution.Record, bool) {
	if executionID != "" {
		if record, err := handler.storedRun(r, binding, executionID); err == nil {
			return record, true
		}
	}
	handler.respondImmediate(w, r, binding, handler.triggers.Lookup(binding.NodeType))
	return execution.Record{}, false
}

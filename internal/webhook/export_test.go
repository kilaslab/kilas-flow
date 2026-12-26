package webhook

import (
	"net/http"
	"time"

	"github.com/kilaslab/kilas-flow/internal/chatfiles"
	"github.com/kilaslab/kilas-flow/internal/repository"
)

// ReadDeliveryForTest exposes delivery capture so a shape test can build one
// from a real *http.Request rather than by hand, which is what makes the
// raw-body assertions meaningful.
func ReadDeliveryForTest(handler *Handler, r *http.Request, binding repository.WebhookBinding) (Delivery, error) {
	return handler.readDelivery(r, binding, nil)
}

// ChatMessageForTest reads a chat POST the way a live one is read — the
// delivery capture, then the chat protocol over the binding's settings — and
// returns the trigger item it would queue for an anonymous caller and the files
// it would store beside it, or the status it is refused with. err is the capture's own refusal (the body
// limit), before the protocol is reached.
func ChatMessageForTest(handler *Handler, r *http.Request, binding repository.WebhookBinding) (item map[string]any, files []chatfiles.File, refused int, err error) {
	delivery, err := handler.readDelivery(r, binding, nil)
	if err != nil {
		return nil, nil, 0, err
	}
	message, refusal := readChatMessage(delivery, chatSettingsOf(binding))
	if refusal != nil {
		return nil, nil, refusal.status, nil
	}
	return message.item(ChatCaller{}), message.files, 0, nil
}

// MaxBodyDepthForTest is how deeply a value the execution store keeps may
// nest.
const MaxBodyDepthForTest = maxBodyDepth

// WithClockForTest sets the clock a hosted form page reads expiry against, so
// a test can stand after a wait's deadline without sleeping to it.
func (handler *FormWaiting) WithClockForTest(now func() time.Time) *FormWaiting {
	handler.now = now
	return handler
}

// WithChatReadWaitForTest shortens how long a history load waits for a read
// slot, so a test of the refusal does not sleep the full wait.
func (handler *Handler) WithChatReadWaitForTest(wait time.Duration) *Handler {
	handler.chatReadWait = wait
	return handler
}

// WithFilterClockForTest pins what `$now` and `$today` read in a trigger's
// filter.
func (handler *Handler) WithFilterClockForTest(now func() time.Time) *Handler {
	handler.now = now
	return handler
}

// MaxChatHistoryReadsForTest is how many history loads one workspace may have
// in flight.
const MaxChatHistoryReadsForTest = maxChatHistoryReadsPerTenant

// WithUploadTimesForTest shortens how long an upload may send nothing and how
// long it waits for a place, so a test of either refusal does not sleep it.
func (handler *Handler) WithUploadTimesForTest(grace, wait time.Duration) *Handler {
	handler.uploadGrace, handler.uploads.wait = grace, wait
	return handler
}

// MaxCallerUploadsForTest is how many uploads to one workspace may arrive from
// one address at once, and MaxCallerSignedUploadsForTest how many signed ones.
const (
	MaxCallerUploadsForTest       = maxCallerUploads
	MaxCallerSignedUploadsForTest = maxCallerSignedUploads
)

// WithoutDeliveryHeaderForTest is the chat's binding with no deliveryIdHeader.
var WithoutDeliveryHeaderForTest = withoutDeliveryHeader

// WithEventStreamTimesForTest shortens what an event stream waits for.
func (handler *Handler) WithEventStreamTimesForTest(lifetime, keepAlive, write time.Duration) *Handler {
	handler.streamTimes.lifetime, handler.streamTimes.keepAlive, handler.streamTimes.write = lifetime, keepAlive, write
	return handler
}

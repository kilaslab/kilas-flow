package webhook

import (
	"context"
	"errors"
	"reflect"

	"github.com/kilaslab/kilas-flow/internal/repository"
)

// A request is matched to its workflow's version when it arrives, and a version
// published a moment later refuses to have the older one begin. Nothing has run
// then, so the request goes to the new version by itself. A run that has begun to
// act is stored, and ends on the version it began with.

// publishedAttempts is how often a request is begun while its workflow is
// published again and again.
const publishedAttempts = 5

// published is binding as it stands now, and whether the request goes to it: to
// another version, whose trigger asks of a request just what the last one did.
// With other settings the request would have to pass its gates anew.
func (handler *Handler) published(ctx context.Context, binding repository.WebhookBinding) (repository.WebhookBinding, bool) {
	current, err := handler.bindings.Resolve(ctx, binding.Method, binding.Route)
	if err != nil || current.WorkflowVersionID == binding.WorkflowVersionID {
		return repository.WebhookBinding{}, false
	}
	same := current
	same.WorkflowVersionID, same.Captured = binding.WorkflowVersionID, binding.Captured
	return current, reflect.DeepEqual(same, binding)
}

// queuePublished queues a run of binding, or of the version that replaced it
// before the run was stored.
func (handler *Handler) queuePublished(ctx context.Context, binding repository.WebhookBinding, queue func(repository.WebhookBinding) error) error {
	err := queue(binding)
	for attempt := 1; attempt < publishedAttempts && errors.Is(err, repository.ErrNotFound); attempt++ {
		current, found := handler.published(ctx, binding)
		if !found {
			break
		}
		binding = current
		err = queue(binding)
	}
	return err
}

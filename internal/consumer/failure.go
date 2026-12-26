package consumer

import (
	"errors"
	"fmt"
	"math/rand/v2"
	"time"

	"github.com/kilaslab/kilas-flow/internal/triggerproblem"
)

// lasting marks a failure that somebody has to do something about.
type lasting struct{ error }

func (failure lasting) Unwrap() error { return failure.error }

// Lasting marks a failure that comes again at every try until a person acts: a
// login that is refused, a queue that does not exist, a message that is too
// large. A trigger whose Consume returns one tries again after a minute, then
// less and less often, down to every half hour. Every try has the broker hand
// out messages and take them back, and some brokers drop one they did that with
// too often. A new version of the workflow and an edited credential are tried at
// once, whatever the failure was.
//
// What may pass by itself, such as a broker that is away, is not lasting.
func Lasting(err error) error {
	if err == nil {
		return nil
	}
	return lasting{err}
}

// IsLasting reports whether a failure was marked with Lasting.
func IsLasting(err error) bool {
	var marked lasting
	return errors.As(err, &marked)
}

// TooLarge is what Consume returns at a message of more than limit bytes, which
// is Claim.MaxMessageBytes. It is lasting.
func TooLarge(size, limit int64) error {
	return Lasting(triggerproblem.As(triggerproblem.TooLarge, fmt.Errorf("a message of %d bytes is larger than the %d bytes this server takes; it stays with the broker, and nothing behind it runs, until it is taken out or an operator raises webhook.max_body_bytes (KILASFLOW_WEBHOOK_MAX_BODY_BYTES)", size, limit)))
}

// Backoff is how long a trigger waits after a failure: First, then twice as
// long after each further one, up to Most.
type Backoff struct {
	First, Most time.Duration
}

var (
	defaultRetry        = Backoff{First: time.Second, Most: time.Minute}
	defaultLastingRetry = Backoff{First: time.Minute, Most: 30 * time.Minute}
)

// after is the wait when so many failures came before this one.
func (backoff Backoff) after(failures int) time.Duration {
	delay := backoff.First
	for range failures {
		if delay >= backoff.Most/2 {
			return backoff.Most
		}
		delay *= 2
	}
	return min(delay, backoff.Most)
}

// spread takes up to half off a wait, so that the consumers of a broker that
// went away do not come back together.
func spread(wait time.Duration) time.Duration {
	return wait/2 + rand.N(wait/2+1)
}

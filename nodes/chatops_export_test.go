package nodes

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/kilaslab/kilas-flow/internal/safehttp"
)

// The chat-ops executors call fixed vendor addresses, so a test aims one at a
// stand-in through these and leaves everything else as composition builds it.

func NewSlackExecutorAt(policy safehttp.Policy, root string) *SlackExecutor {
	executor := NewSlackExecutor(policy)
	executor.api.root = strings.TrimRight(root, "/")
	return executor
}

// WithSleep replaces the wait before a rate-limited Slack call is sent
// again, so a test records it instead of waiting.
func (executor *SlackExecutor) WithSleep(sleep func(context.Context, time.Duration) error) *SlackExecutor {
	executor.sleep = sleep
	return executor
}

func NewDiscordExecutorAt(policy safehttp.Policy, root, webhookScheme string, webhookHosts ...string) *DiscordExecutor {
	executor := NewDiscordExecutor(policy)
	executor.api.root = strings.TrimRight(root, "/")
	executor.webhookScheme, executor.webhookHosts = webhookScheme, webhookHosts
	return executor
}

// NewWhatsAppExecutorAt aims the WhatsApp executor at a stand-in for the
// Graph API. Its rate-limit waits are recorded, not slept; Waits reads them.
func NewWhatsAppExecutorAt(policy safehttp.Policy, root string) *WhatsAppExecutor {
	executor := NewWhatsAppExecutor(policy)
	executor.api.root = strings.TrimRight(root, "/")
	executor.sleep = func(ctx context.Context, wait time.Duration) error {
		whatsAppWaits.Lock()
		defer whatsAppWaits.Unlock()
		whatsAppWaits.by[executor] = append(whatsAppWaits.by[executor], wait)
		return ctx.Err()
	}
	return executor
}

var whatsAppWaits = struct {
	sync.Mutex
	by map[*WhatsAppExecutor][]time.Duration
}{by: map[*WhatsAppExecutor][]time.Duration{}}

// Waits is every rate-limit wait this executor asked for, in order.
func (executor *WhatsAppExecutor) Waits() []time.Duration {
	whatsAppWaits.Lock()
	defer whatsAppWaits.Unlock()
	return append([]time.Duration(nil), whatsAppWaits.by[executor]...)
}

// FetchMediaFrom has the executor download media from a stand-in instead of
// Meta's media host: the scheme and host a returned media URL must name.
func (executor *WhatsAppExecutor) FetchMediaFrom(scheme, host string) *WhatsAppExecutor {
	executor.mediaScheme, executor.mediaHosts = scheme, []string{host}
	return executor
}

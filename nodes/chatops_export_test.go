package nodes

import (
	"context"
	"strings"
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

func NewWhatsAppExecutorAt(policy safehttp.Policy, root string) *WhatsAppExecutor {
	executor := NewWhatsAppExecutor(policy)
	executor.api.root = strings.TrimRight(root, "/")
	return executor
}

package nodes_test

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/webhook"
	"github.com/kilaslab/kilas-flow/nodes"
)

// pollServer is one server process on the database it shares with others.
type pollServer struct {
	*pollDatabase
	pollers   *nodes.TelegramPollers
	lifecycle nodes.TelegramLifecycle
	trigger   webhook.LifecycleContext
	// away has the server's questions about its triggers fail.
	away atomic.Bool
}

func (server *pollServer) WebhookRoutesOfType(ctx context.Context, nodeType string) ([]repository.WebhookBinding, error) {
	if server.away.Load() {
		return nil, errors.New("the database is away")
	}
	return server.pollDatabase.WebhookRoutesOfType(ctx, nodeType)
}

func (server *pollServer) ReleaseTriggers(ctx context.Context, owner string, routes []string) error {
	if server.away.Load() {
		return errors.New("the database is away")
	}
	return server.pollDatabase.ReleaseTriggers(ctx, owner, routes)
}

// rotatingCredential is a bot credential that can be edited.
type rotatingCredential struct {
	telegramCredential
	token *atomic.Pointer[string]
}

func (credential rotatingCredential) ResolveCredential(ctx context.Context, id string) (engine.Credential, error) {
	token := credential.token.Load()
	if token == nil {
		return engine.Credential{}, errors.New("the credential was deleted")
	}
	resolved, err := credential.telegramCredential.ResolveCredential(ctx, id)
	resolved.Fields["accessToken"] = *token
	return resolved, err
}

// botToken is the token of bot 123 or another.
func botToken(token string) *atomic.Pointer[string] {
	stored := &atomic.Pointer[string]{}
	stored.Store(&token)
	return stored
}

const pollTestLease = 600 * time.Millisecond

// serve starts a server that looks at its triggers as a real one does, with a lease
// that a test can wait for.
func serve(t *testing.T, database *pollDatabase, updates *telegramUpdates, token *atomic.Pointer[string]) *pollServer {
	t.Helper()
	policy, address := updates.at(t)
	server := &pollServer{pollDatabase: database, trigger: telegramLifecycleContext(t, policy, address, map[string]any{"delivery": "polling"})}
	binding := &server.trigger.Binding
	binding.TenantID, binding.WorkflowID, binding.WorkflowVersionID = "tenant-a", "wf_1", "v1"
	resolver := rotatingCredential{telegramCredential{baseURL: address}, token}
	server.trigger.Credentials = resolver
	server.pollers = nodes.NewTelegramPollers(t.Context(), policy, database).WithStore(server).PaceForTest(20*time.Millisecond, pollTestLease)
	server.lifecycle = nodes.NewTelegramLifecycle(server.pollers)
	hooks := webhook.NewLifecycleRegistry()
	if err := nodes.RegisterLifecycles(hooks, server.pollers); err != nil {
		t.Fatal(err)
	}
	coordinator := webhook.NewCoordinator(hooks, nil, policy, func(string) engine.CredentialResolver { return resolver }, "", slog.Default())
	server.pollers.Follow(func(ctx context.Context, triggers []repository.WebhookBinding) {
		coordinator.Resume(ctx, nodes.TelegramTriggerLifecycleID, triggers)
	})
	t.Cleanup(server.pollers.Close)
	return server
}

// activate publishes the workflow through this server and has the server register
// its trigger before another one finds it.
func (server *pollServer) activate(t *testing.T) {
	t.Helper()
	if _, err := server.LeaseTriggers(t.Context(), server.pollers.OwnerForTest(), []repository.WebhookBinding{server.trigger.Binding}, pollTestLease); err != nil {
		t.Fatal(err)
	}
	server.publish(&server.trigger.Binding)
	if err := server.lifecycle.Create(t.Context(), server.trigger); err != nil {
		t.Fatal(err)
	}
}

func (server *pollServer) polls() bool { return len(server.pollers.Running()) > 0 }

func newPollDatabase() *pollDatabase { return &pollDatabase{claims: map[string]string{}} }

func wantRuns(t *testing.T, database *pollDatabase, updates int) {
	t.Helper()
	want := make([]string, updates)
	for index := range want {
		want[index] = fmt.Sprint("v1:", index+1)
	}
	if got := database.started(); !slices.Equal(got, want) {
		t.Errorf("runs = %v, want each of %d updates once and in order", got, updates)
	}
}

// Two servers on one database: one of them asks Telegram, which would end the
// older of two calls with a conflict.
func TestTwoServersDoNotAskTelegramBoth(t *testing.T) {
	t.Parallel()
	updates, database := &telegramUpdates{}, &pollDatabase{}
	defer pollTogether(t, database, updates)()
	defer pollTogether(t, database, updates)()
	for id := range 20 {
		updates.arrive(id + 1)
		time.Sleep(10 * time.Millisecond)
	}
	waitUntil(t, "the updates were not confirmed", func() bool { return updates.left() == 0 })
	if got := updates.conflicted(); got != 0 {
		t.Errorf("Telegram ended %d calls with a conflict", got)
	}
	wantRuns(t, database, 20)
}

// A server that stops gives its triggers to the others, also one that the workflow
// was not active for when it started.
func TestAnotherServerPollsWhenOneStops(t *testing.T) {
	t.Parallel()
	updates, database := &telegramUpdates{}, newPollDatabase()
	first, second := serve(t, database, updates, botToken("123:ABC")), serve(t, database, updates, botToken("123:ABC"))
	first.activate(t)
	updates.arrive(1, 2, 3)
	waitUntil(t, "the updates were not confirmed", func() bool { return updates.left() == 0 })
	time.Sleep(2 * pollTestLease)
	if !first.polls() || second.polls() || updates.conflicted() != 0 {
		t.Errorf("first polls: %v, second polls: %v, %d conflicts; want the first alone", first.polls(), second.polls(), updates.conflicted())
	}
	stopped := time.Now()
	first.pollers.Close()
	updates.arrive(4, 5)
	waitUntil(t, "nobody polled after the server had stopped", func() bool { return updates.left() == 0 })
	if took := time.Since(stopped); took >= pollTestLease/2 {
		t.Errorf("another server took over after %s, want before the lease ran out", took)
	}
	wantRuns(t, database, 5)
}

// A server that dies in the middle of a batch has told Telegram nothing of it. The
// next one is sent the whole batch and runs the rest.
func TestAnotherServerFinishesTheBatchOfOneThatDied(t *testing.T) {
	t.Parallel()
	updates, database := &telegramUpdates{}, newPollDatabase()
	first, second := serve(t, database, updates, botToken("123:ABC")), serve(t, database, updates, botToken("123:ABC"))
	died := make(chan struct{})
	var once sync.Once
	database.before = func(payload string) error {
		if strings.Contains(payload, `"update_id":3`) {
			once.Do(func() {
				first.away.Store(true)
				go first.pollers.Close()
				waitUntil(t, "the first server went on", func() bool { return !first.polls() })
				close(died)
			})
		}
		return nil
	}
	first.activate(t)
	updates.arrive(1, 2, 3, 4)
	<-died
	if got := updates.left(); got != 4 {
		t.Errorf("%d updates left at Telegram, want the whole batch", got)
	}
	waitUntil(t, "the batch was not confirmed", func() bool { return updates.left() == 0 })
	if !second.polls() {
		t.Error("the second server does not poll")
	}
	wantRuns(t, database, 4)
}

// A server that can't renew its lease stops before another may take it.
func TestAServerWithoutItsDatabaseStopsPollingInTime(t *testing.T) {
	t.Parallel()
	updates, database := &telegramUpdates{}, newPollDatabase()
	first, second := serve(t, database, updates, botToken("123:ABC")), serve(t, database, updates, botToken("123:ABC"))
	first.activate(t)
	first.away.Store(true)
	waitUntil(t, "the first server went on", func() bool { return !first.polls() })
	if second.polls() {
		t.Error("the second server polled before the first had stopped")
	}
	waitUntil(t, "the second server did not take over", second.polls)
	first.away.Store(false)
	updates.arrive(1, 2)
	waitUntil(t, "the updates were not confirmed", func() bool { return updates.left() == 0 })
	time.Sleep(100 * time.Millisecond)
	if first.polls() || updates.conflicted() != 0 {
		t.Errorf("first polls: %v, %d conflicts; want the second alone", first.polls(), updates.conflicted())
	}
	wantRuns(t, database, 2)
}

// The workflow is switched off through a server that does not poll for it, and on
// again.
func TestAPollingWorkflowIsSwitchedOffAndOnByAnyServer(t *testing.T) {
	t.Parallel()
	updates, database := &telegramUpdates{}, newPollDatabase()
	first, second := serve(t, database, updates, botToken("123:ABC")), serve(t, database, updates, botToken("123:ABC"))
	first.activate(t)
	if err := second.lifecycle.Delete(t.Context(), second.trigger); err != nil {
		t.Fatal(err)
	}
	database.publish(nil)
	waitUntil(t, "the first server went on", func() bool { return !first.polls() })
	updates.arrive(1)
	time.Sleep(50 * time.Millisecond)
	if updates.left() != 1 || len(database.started()) != 0 {
		t.Errorf("%d updates left and runs %v, want it left for when the workflow is on again", updates.left(), database.started())
	}
	first.activate(t)
	waitUntil(t, "nobody polls for the workflow", func() bool { return updates.left() == 0 })
	if first.polls() == second.polls() || updates.conflicted() != 0 {
		t.Errorf("first polls: %v, second polls: %v; want one of them", first.polls(), second.polls())
	}
	wantRuns(t, database, 1)
}

// A credential edited while the workflow is active is used for the next call. The
// offset stays with the same bot and a new token, and begins anew for another bot:
// its updates have lower numbers, and the old offset would throw them away.
func TestAPollerFollowsItsCredential(t *testing.T) {
	t.Parallel()
	updates, database := &telegramUpdates{}, newPollDatabase()
	token := botToken("123:ABC")
	serve(t, database, updates, token).activate(t)
	updates.arrive(100)
	waitUntil(t, "the first bot's update was not confirmed", func() bool { return updates.left() == 0 })

	renewed, other := "123:DEF", "456:GHI"
	token.Store(&renewed)
	uses := func(token string) func() bool {
		return func() bool {
			updates.mu.Lock()
			defer updates.mu.Unlock()
			return updates.tokens[len(updates.tokens)-1] == token
		}
	}
	waitUntil(t, "the new token was not used", uses(renewed))
	token.Store(&other)
	waitUntil(t, "the other bot was not asked", uses(other))
	updates.arrive(5)
	waitUntil(t, "the other bot's update was not confirmed", func() bool { return updates.left() == 0 })
	if got, want := database.started(), []string{"v1:100", "v1:5"}; !slices.Equal(got, want) {
		t.Errorf("runs = %v, want %v", got, want)
	}
}

// A batch whose runs have started, and that Telegram was not told of, comes again when
// another server takes over. A new token for the bot in the meantime, or an upgrade,
// starts none of them twice.
func TestAnUpdateRunsOnceUnderANewTokenAndAfterAnUpgrade(t *testing.T) {
	t.Parallel()
	t.Run("a new token", func(t *testing.T) {
		t.Parallel()
		updates, database := &telegramUpdates{}, newPollDatabase()
		token := botToken("123:ABC")
		first := serve(t, database, updates, token)
		first.activate(t)
		updates.arrive(1, 2)
		waitUntil(t, "the batch was not confirmed", func() bool { return updates.left() == 0 })
		first.pollers.Close()

		renewed := "123:DEF"
		token.Store(&renewed)
		updates.arrive(1, 2, 3)
		serve(t, database, updates, token)
		waitUntil(t, "the second server did not confirm the batch", func() bool { return updates.left() == 0 })
		wantRuns(t, database, 3)
	})
	t.Run("an upgrade", func(t *testing.T) {
		t.Parallel()
		updates, database := &telegramUpdates{}, newPollDatabase()
		server := serve(t, database, updates, botToken("123:ABC"))
		route := server.trigger.Binding.Route
		former := fmt.Sprintf("telegram:%.8x:", sha256.Sum256([]byte("123:ABC")))
		// The first has its run, and the server went down before the second had.
		database.claims[route+former+"1"] = "exec_before"
		database.claims[route+former+"2"] = repository.PendingDelivery("exec_pending")
		server.activate(t)
		updates.arrive(1, 2, 3)
		waitUntil(t, "the batch was not confirmed", func() bool { return updates.left() == 0 })
		if got, want := database.started(), []string{"v1:2", "v1:3"}; !slices.Equal(got, want) {
			t.Errorf("runs = %v, want %v", got, want)
		}
		database.mu.Lock()
		defer database.mu.Unlock()
		if got := database.claims[route+former+"2"]; got != "exec_pending" {
			t.Errorf("the second update's claim names %q, want the run it was taken for", got)
		}
	})
}

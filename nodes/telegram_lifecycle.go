package nodes

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/kilaslab/kilas-flow/internal/consumer"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/panics"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
	"github.com/kilaslab/kilas-flow/internal/triggerproblem"
	"github.com/kilaslab/kilas-flow/internal/webhook"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// TelegramLifecycle registers and unregisters a bot's webhook.
//
// It is Go rather than a request descriptor because the secret it sends is
// derived from the bot token and the route, and a descriptor is templates over
// credential fields — it cannot compute an HMAC. The trade is deliberate: a
// descriptor covers a service whose registration is one templated call, and
// Telegram's is not one of them.
type TelegramLifecycle struct {
	pollers *TelegramPollers
}

// NewTelegramLifecycle builds the hook. A nil poller supervisor leaves polling
// unavailable and says so at activation rather than pretending to start one.
func NewTelegramLifecycle(pollers *TelegramPollers) TelegramLifecycle {
	return TelegramLifecycle{pollers: pollers}
}

var (
	_ webhook.TriggerLifecycle  = TelegramLifecycle{}
	_ webhook.ResumingLifecycle = TelegramLifecycle{}
)

// CheckExists reports whether Telegram already points at this route.
//
// It compares the registered URL, not merely whether one exists. A bot pointing
// somewhere else is not registered for *this* workflow, and treating it as
// though it were would leave the workflow silently unreachable — which, since
// Telegram allows one webhook per bot, is exactly what happens when two
// workflows share a credential.
func (lifecycle TelegramLifecycle) CheckExists(ctx context.Context, lifecycleContext webhook.LifecycleContext) (bool, error) {
	if telegramPolling(lifecycleContext) {
		return false, nil
	}
	bot, err := telegramCredentialFor(ctx, lifecycleContext)
	if err != nil {
		return false, err
	}
	body, err := telegramCall(ctx, lifecycleContext.HTTP, bot, "getWebhookInfo", nil)
	if err != nil {
		return false, err
	}
	var answer struct {
		Result struct {
			URL string `json:"url"`
		} `json:"result"`
	}
	if err := json.Unmarshal(body, &answer); err != nil {
		return false, nil
	}
	return answer.Result.URL == lifecycleContext.PublicURL, nil
}

// Create registers the webhook, or starts the poller.
func (lifecycle TelegramLifecycle) Create(ctx context.Context, lifecycleContext webhook.LifecycleContext) error {
	bot, err := telegramCredentialFor(ctx, lifecycleContext)
	if err != nil {
		return err
	}
	if telegramPolling(lifecycleContext) {
		if lifecycle.pollers == nil {
			return fmt.Errorf("this deployment cannot poll Telegram; use webhook delivery")
		}
		// Telegram refuses getUpdates while a webhook is set, and the resulting
		// error names neither cause nor cure — so the webhook is removed first,
		// every time, rather than only when we think one exists.
		if _, err := telegramCall(ctx, lifecycleContext.HTTP, bot, "deleteWebhook", nil); err != nil {
			return fmt.Errorf("could not clear the existing webhook before polling: %w", err)
		}
		return lifecycle.pollers.Start(lifecycleContext)
	}

	if !strings.HasPrefix(lifecycleContext.PublicURL, "https://") {
		// setWebhook accepts only HTTPS, and its own error for this is opaque.
		return fmt.Errorf(
			"Telegram delivers only to an HTTPS address, and this server's public URL is %q. Set a public HTTPS URL, or switch this trigger's Delivery to polling for local development.",
			lifecycleContext.PublicURL)
	}
	arguments := map[string]any{
		"url":          lifecycleContext.PublicURL,
		"secret_token": TelegramSecret(bot.token, lifecycleContext.Binding.Route),
	}
	if allowed := TelegramAllowedUpdates(lifecycleContext.Binding.Parameters); len(allowed) > 0 {
		arguments["allowed_updates"] = allowed
	}
	_, err = telegramCall(ctx, lifecycleContext.HTTP, bot, "setWebhook", arguments)
	return err
}

// Resume starts the poller of an active trigger again after the server's
// start, or after the server that had it is gone. A webhook is still set at
// Telegram and needs nothing. A credential that can't be read is the poller's to
// ask for again.
func (lifecycle TelegramLifecycle) Resume(_ context.Context, lifecycleContext webhook.LifecycleContext) error {
	if !telegramPolling(lifecycleContext) {
		return nil
	}
	return lifecycle.pollers.Start(lifecycleContext)
}

// Delete unregisters it, or stops the poller.
func (lifecycle TelegramLifecycle) Delete(ctx context.Context, lifecycleContext webhook.LifecycleContext) error {
	if lifecycle.pollers != nil {
		lifecycle.pollers.Stop(lifecycleContext.Binding.Route)
	}
	if telegramPolling(lifecycleContext) {
		return nil
	}
	bot, err := telegramCredentialFor(ctx, lifecycleContext)
	if err != nil {
		return err
	}
	_, err = telegramCall(ctx, lifecycleContext.HTTP, bot, "deleteWebhook", nil)
	return err
}

func telegramPolling(lifecycleContext webhook.LifecycleContext) bool {
	mode, _ := lifecycleContext.Binding.Parameters["delivery"].(string)
	return mode == "polling"
}

// telegramBot is what a Bot API call needs from its credential: the token and
// the address, and the credential itself, whose domain bound every call is
// checked against.
type telegramBot struct {
	token      string
	baseURL    string
	credential engine.Credential
}

// numbersLike reports whether other numbers its updates as this bot does, so that
// an offset of one means the same to the other. A bot keeps its number, which is
// the part of the token before the colon, when it is given a new token.
func (bot telegramBot) numbersLike(other telegramBot) bool {
	return bot.number() == other.number() && bot.baseURL == other.baseURL
}

func (bot telegramBot) number() string {
	number, _, _ := strings.Cut(bot.token, ":")
	return number
}

// delivery names an update for its claim. Two bots number their updates alike, and a
// trigger can change its bot, while a new token for the same bot changes nothing.
func (bot telegramBot) delivery(update int) string {
	return fmt.Sprintf("telegram:%.8x:%d", sha256.Sum256([]byte(bot.number()+" "+bot.baseURL)), update)
}

// formerDelivery is the name that an update had before, with the whole token in it.
func (bot telegramBot) formerDelivery(update int) string {
	return fmt.Sprintf("telegram:%.8x:%d", sha256.Sum256([]byte(bot.token)), update)
}

// telegramCredentialFor resolves the trigger's Telegram credential.
//
// The type is checked as the engine checks a node's credential: a credential
// of another type bound here would have its secret sent to the Bot API as a
// token.
func telegramCredentialFor(ctx context.Context, lifecycleContext webhook.LifecycleContext) (telegramBot, error) {
	if lifecycleContext.Credentials == nil {
		return telegramBot{}, fmt.Errorf("credentials are not available to this trigger")
	}
	references, _ := lifecycleContext.Binding.Parameters["$credentials"].(map[string]any)
	id, _ := references[TelegramCredentialType].(string)
	if strings.TrimSpace(id) == "" {
		return telegramBot{}, triggerproblem.As(triggerproblem.CredentialMissing,
			fmt.Errorf("this trigger needs a %s credential to register itself", TelegramCredentialType))
	}
	credential, err := lifecycleContext.Credentials.ResolveCredential(ctx, id)
	if err != nil {
		return telegramBot{}, fmt.Errorf("resolve the Telegram credential: %w", err)
	}
	if err := credential.CheckType(TelegramCredentialType); err != nil {
		return telegramBot{}, triggerproblem.As(triggerproblem.CredentialUnusable, err)
	}
	bot, err := telegramBotFrom(credential)
	return bot, triggerproblem.As(triggerproblem.CredentialUnusable, err)
}

// telegramBotFrom reads the token and address out of a Telegram credential.
func telegramBotFrom(credential engine.Credential) (telegramBot, error) {
	token := strings.TrimSpace(credential.Fields["accessToken"])
	if token == "" {
		return telegramBot{}, fmt.Errorf("the Telegram credential has no access token")
	}
	return telegramBot{token: token, baseURL: TelegramBaseURL(credential.Fields["baseUrl"]), credential: credential}, nil
}

// telegramCall makes one Bot API call through the egress policy.
func telegramCall(ctx context.Context, policy safehttp.Policy, bot telegramBot, method string, arguments map[string]any) ([]byte, error) {
	target, err := telegramEndpoint(bot.baseURL, "/bot"+bot.token+"/"+method)
	if err != nil {
		return nil, err
	}
	if err := policy.CheckURL(target); err != nil {
		return nil, err
	}

	var body []byte
	if arguments != nil {
		encoded, marshalErr := json.Marshal(arguments)
		if marshalErr != nil {
			return nil, marshalErr
		}
		body = encoded
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, target.String(), bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	// The token rides in the path, so the credential's domain bound is checked
	// against the host it is about to be sent to, and its redirect scope is
	// bound to the request: the same checks the engine applies to a node's
	// own request, rather than a copy of them.
	if err := bot.credential.ScopeRequest(request); err != nil {
		return nil, err
	}
	response, err := safehttp.NewClient(policy).Do(request)
	if err != nil {
		// The URL carries the bot token in its path, and this error reaches
		// activation's answer and the polling loop's Warn line on every
		// failure: only the scheme and host go on.
		return nil, safehttp.RedactError(err)
	}
	defer response.Body.Close()
	contents, _, err := policy.ReadResponse(response)
	if err != nil {
		return nil, err
	}

	var answer struct {
		OK          bool   `json:"ok"`
		Description string `json:"description"`
	}
	_ = json.Unmarshal(contents, &answer)
	if response.StatusCode >= 400 || !answer.OK {
		reason := answer.Description
		if reason == "" {
			reason = fmt.Sprintf("the Telegram API answered %d", response.StatusCode)
		}
		// The Bot API repeats the request URL in some errors, and the URL
		// contains the token, so only the description is carried out.
		return nil, &telegramAPIError{method: method, status: response.StatusCode, reason: reason}
	}
	return contents, nil
}

// telegramAPIError is the Bot API's refusal of one call: the method, the HTTP
// status and the API's own description, never the URL (it holds the token).
type telegramAPIError struct {
	method string
	status int
	reason string
}

func (err *telegramAPIError) Error() string {
	return fmt.Sprintf("%s failed: %s", err.method, err.reason)
}

// TriggerProblem names the refusal for a trigger's state.
func (err *telegramAPIError) TriggerProblem() triggerproblem.Code {
	switch {
	case err.status < http.StatusBadRequest:
		return triggerproblem.UnexpectedAnswer
	case err.status == http.StatusNotFound:
		// What a token that is none gets.
		return triggerproblem.LoginRefused
	case err.status == http.StatusConflict:
		// Another program asks for this bot's updates, or has them sent to it.
		return triggerproblem.InUse
	}
	return triggerproblem.OfStatus(err.status)
}

// TelegramPollers owns one getUpdates loop per active polling trigger that is
// this process's.
//
// Telegram ends the older of two calls for one bot, so of several processes on one
// database only one asks for a trigger: the one that has its lease. Another takes
// over when that one stops or dies, and goes on with what Telegram was not told is
// done. An update that started a run already starts no other, because its claim is
// in the database (see queue).
type TelegramPollers struct {
	policy safehttp.Policy
	runner webhook.Runner
	store  TelegramPollStore
	root   context.Context
	stop   context.CancelFunc
	// owner names this process's leases.
	owner string
	// askAgain is telegramAskAgain as it was when the pollers were made, and
	// interval and lease are the consumers'. A test can have them shorter.
	askAgain, interval, lease time.Duration
	// alone is how long no other program has asked for a bot before a trigger that
	// shared it counts as working again.
	alone time.Duration
	// followed is closed once Follow has given the leases back.
	followed chan struct{}

	mu      sync.Mutex
	running map[string]*telegramPoll
	// leased holds the routes this process had a lease of.
	leased map[string]struct{}
}

// telegramPoll is the loop of one trigger.
type telegramPoll struct {
	// ending ends when the loop is to stop, and done once it has.
	ending context.Context
	stop   context.CancelFunc
	done   chan struct{}
	// lapse stops the loop shortly before the lease runs out.
	lapse *time.Timer
}

// NewTelegramPollers builds the supervisor. The root context outlives any
// single activation request: a poller cancelled when its HTTP request finished
// would stop the moment it started.
func NewTelegramPollers(root context.Context, policy safehttp.Policy, runner webhook.Runner) *TelegramPollers {
	root, stop := context.WithCancel(root)
	return &TelegramPollers{
		policy: policy, runner: runner, root: root, stop: stop, owner: "poller_" + rand.Text(),
		askAgain: telegramAskAgain, interval: consumer.DefaultInterval, lease: consumer.DefaultLease, alone: 2 * time.Minute,
		running: map[string]*telegramPoll{}, leased: map[string]struct{}{},
	}
}

// TelegramPollStore is what the pollers read and write beside the runs: the
// triggers as they are now, whose they are, and which updates have started a run.
type TelegramPollStore interface {
	WebhookRoutes(ctx context.Context, tenant repository.TenantScope, workflowID string) ([]repository.WebhookBinding, error)
	WebhookRoutesOfType(ctx context.Context, nodeType string) ([]repository.WebhookBinding, error)
	ClaimDelivery(ctx context.Context, tenantID, route, deliveryID, executionID string, window time.Duration) (string, bool, error)
	DeliveryClaimed(ctx context.Context, tenantID, route, deliveryID string) (bool, error)
	LeaseTriggers(ctx context.Context, owner string, triggers []repository.WebhookBinding, lease time.Duration) (held map[string]bool, err error)
	ReleaseTriggers(ctx context.Context, owner string, routes []string) error
	ReportPoller(ctx context.Context, tenantID, route string, state repository.ConsumerState) error
	ForgetPoller(ctx context.Context, tenantID, route string) error
}

// WithStore has the pollers follow their triggers in the database, share them with
// the other processes there, and start one run for each update. Call it before the
// first Start, and Follow after it.
func (pollers *TelegramPollers) WithStore(store TelegramPollStore) *TelegramPollers {
	pollers.store = store
	return pollers
}

// telegramStoreTimeout bounds one question about the leases.
const telegramStoreTimeout = 5 * time.Second

// Start begins polling for one binding, replacing any existing loop for it. When
// another process polls for it, that one goes on and this one has nothing to do.
func (pollers *TelegramPollers) Start(lifecycleContext webhook.LifecycleContext) error {
	if pollers == nil || pollers.runner == nil {
		return fmt.Errorf("this deployment cannot poll Telegram; use webhook delivery")
	}
	binding := lifecycleContext.Binding
	asked := time.Now()
	if pollers.store != nil {
		question, cancel := context.WithTimeout(pollers.root, telegramStoreTimeout)
		defer cancel()
		held, err := pollers.store.LeaseTriggers(question, pollers.owner, []repository.WebhookBinding{binding}, pollers.lease)
		if err != nil {
			// Follow asks again.
			slog.Default().Warn("a Telegram trigger could not be leased yet", "route", binding.Route, "workflow", binding.WorkflowID, "error", err)
			return nil
		}
		if !held[binding.Route] {
			pollers.Stop(binding.Route)
			return nil
		}
	}

	poll := &telegramPoll{done: make(chan struct{})}
	poll.ending, poll.stop = context.WithCancel(pollers.root)
	pollers.mu.Lock()
	before := pollers.running[binding.Route]
	pollers.running[binding.Route] = poll
	if pollers.store != nil {
		pollers.leased[binding.Route] = struct{}{}
		poll.lapse = time.AfterFunc(pollers.untilLapse(asked), func() {
			slog.Default().Warn("polling Telegram stops because its lease could not be renewed", "route", binding.Route, "workflow", binding.WorkflowID)
			poll.stop()
		})
	}
	pollers.mu.Unlock()
	if before != nil {
		before.stop()
	}

	go func() {
		defer func() {
			poll.stop()
			if poll.lapse != nil {
				poll.lapse.Stop()
			}
			pollers.mu.Lock()
			if pollers.running[binding.Route] == poll {
				delete(pollers.running, binding.Route)
			}
			pollers.mu.Unlock()
			close(poll.done)
		}()
		if before != nil {
			<-before.done
		}
		told := &telegramState{pollers: pollers, binding: binding}
		defer told.forget()
		told.say(poll.ending, repository.ConsumerState{})
		pollers.loop(poll.ending, lifecycleContext, told)
	}()
	return nil
}

// untilLapse is how long a loop may go on whose lease was asked for at asked: a
// third of the lease is left then, for the last call to end before another process
// may begin.
func (pollers *TelegramPollers) untilLapse(asked time.Time) time.Duration {
	return time.Until(asked.Add(pollers.lease - pollers.lease/3))
}

// Stop ends the loop for one binding, if there is one.
func (pollers *TelegramPollers) Stop(route string) {
	if pollers == nil {
		return
	}
	if poll := pollers.current(route); poll != nil {
		poll.stop()
	}
}

func (pollers *TelegramPollers) current(route string) *telegramPoll {
	pollers.mu.Lock()
	defer pollers.mu.Unlock()
	return pollers.running[route]
}

// Running lists the routes being polled, for diagnostics and tests.
func (pollers *TelegramPollers) Running() []string {
	if pollers == nil {
		return nil
	}
	pollers.mu.Lock()
	defer pollers.mu.Unlock()
	routes := make([]string, 0, len(pollers.running))
	for route, poll := range pollers.running {
		if poll.ending.Err() == nil {
			routes = append(routes, route)
		}
	}
	return routes
}

// Follow keeps polling for the triggers that no other process polls for, until the
// root context ends or Close is called: those that were active when the server
// started, and those whose server is gone. resume is given the ones to begin with,
// and calls Start for each.
func (pollers *TelegramPollers) Follow(resume func(context.Context, []repository.WebhookBinding)) {
	pollers.followed = make(chan struct{})
	go func() {
		defer close(pollers.followed)
		ticker := time.NewTicker(pollers.interval)
		defer ticker.Stop()
		failures := 0
		for {
			err := panics.Catch(slog.Default(), "following the Telegram triggers", func() error { return pollers.look(resume) })
			if pollers.root.Err() != nil {
				pollers.leave()
				return
			}
			if err == nil {
				failures = 0
			} else {
				if failures%12 == 0 {
					slog.Default().Error("the Telegram triggers that poll could not be read or leased; they stop before their leases run out", "error", err)
				}
				failures++
			}
			select {
			case <-pollers.root.Done():
			case <-ticker.C:
			}
		}
	}()
}

// Close ends every loop and waits until the leases are given back.
func (pollers *TelegramPollers) Close() {
	pollers.stop()
	if pollers.followed != nil {
		<-pollers.followed
	}
}

// look makes what runs here match what the database says.
func (pollers *TelegramPollers) look(resume func(context.Context, []repository.WebhookBinding)) error {
	// Read first. A loop that is started while the database is asked may be for a
	// trigger that the answer does not have yet.
	pollers.mu.Lock()
	running := maps.Clone(pollers.running)
	pollers.mu.Unlock()
	question, cancel := context.WithTimeout(pollers.root, telegramStoreTimeout)
	defer cancel()
	bindings, err := pollers.store.WebhookRoutesOfType(question, TelegramTriggerNodeType)
	if err != nil {
		return err
	}
	bindings = slices.DeleteFunc(bindings, func(binding repository.WebhookBinding) bool {
		return !telegramPolling(webhook.LifecycleContext{Binding: binding})
	})
	asked := time.Now()
	held, err := pollers.store.LeaseTriggers(question, pollers.owner, bindings, pollers.lease)
	if err != nil {
		return err
	}
	for route, poll := range running {
		switch {
		case !held[route]:
			poll.stop()
		case poll.lapse.Stop():
			// One that has fired has stopped the loop for good.
			poll.lapse.Reset(pollers.untilLapse(asked))
		}
	}
	pollers.mu.Lock()
	for route := range held {
		pollers.leased[route] = struct{}{}
	}
	bindings = slices.DeleteFunc(bindings, func(binding repository.WebhookBinding) bool {
		poll := pollers.running[binding.Route]
		return !held[binding.Route] || poll != nil && poll.ending.Err() == nil
	})
	pollers.mu.Unlock()
	if len(bindings) > 0 {
		resume(pollers.root, bindings)
	}
	return nil
}

// leave waits for the loops, which end with the root context, and gives back the
// leases of those that did.
func (pollers *TelegramPollers) leave() {
	pollers.mu.Lock()
	running, leased := maps.Clone(pollers.running), maps.Clone(pollers.leased)
	pollers.mu.Unlock()
	deadline := time.NewTimer(pollers.lease / 3)
	defer deadline.Stop()
	inTime := true
	for route, poll := range running {
		if inTime {
			select {
			case <-poll.done:
				continue
			case <-deadline.C:
				inTime = false
			}
		}
		select {
		case <-poll.done:
		default:
			delete(leased, route)
		}
	}
	answer, cancel := context.WithTimeout(context.WithoutCancel(pollers.root), telegramStoreTimeout)
	defer cancel()
	if err := pollers.store.ReleaseTriggers(answer, pollers.owner, slices.Collect(maps.Keys(leased))); err != nil {
		slog.Default().Warn("the leases of Telegram triggers could not be given back; another server polls once they run out", "error", err)
	}
}

// monthAdmitter says whether a workspace has runs left for the month. The
// engine's Service implements it.
type monthAdmitter interface {
	AdmitMonth(ctx context.Context, tenantID string) error
}

// telegramAskAgain is how often a workspace without runs left is asked about. A
// test can have it shorter.
var telegramAskAgain = 10 * time.Second

// loop calls getUpdates until it is cancelled.
//
// Long polling rather than a timer: `timeout` holds the connection open until
// an update arrives, so an idle bot costs one open request rather than a
// request a second, and a message is delivered as soon as it exists.
func (pollers *TelegramPollers) loop(ctx context.Context, lifecycleContext webhook.LifecycleContext, told *telegramState) {
	binding := lifecycleContext.Binding
	logger := slog.Default().With("route", binding.Route, "workflow", binding.WorkflowID, "node", binding.NodeID)
	logger.Info("polling Telegram for updates")
	defer logger.Info("stopped polling Telegram")

	var bot telegramBot
	// confirmed is the offset Telegram knows. What is below it is not sent again,
	// to this process or the next.
	offset, confirmed := 0, 0
	failures, refused := 0, 0
	// failed waits after a failure. Backing off matters: a bot whose token was
	// revoked would otherwise hammer the API in a tight loop for as long as the
	// workflow stays active.
	failed := func(err error) {
		if ctx.Err() != nil {
			return
		}
		told.failed(ctx, err)
		failures++
		wait := telegramBackoff(failures)
		logger.Warn("polling Telegram failed", "error", err, "retryIn", wait)
		select {
		case <-ctx.Done():
		case <-time.After(wait):
		}
	}
	for {
		if ctx.Err() != nil {
			return
		}
		// Another process may have switched the workflow off or published another
		// version of it. What Telegram has is then the next poller's.
		current, active := pollers.published(ctx, binding)
		if !active {
			return
		}
		binding, lifecycleContext.Binding = current, current
		// Read for every call, because the credential may have been changed or
		// deleted since the last one.
		now, err := telegramCredentialFor(ctx, lifecycleContext)
		if err != nil {
			failed(err)
			continue
		}
		if !now.numbersLike(bot) {
			offset, confirmed = 0, 0
		}
		bot = now
		// Telegram keeps an update for a day until it is confirmed, which the next
		// call with a higher offset does. So a workspace that has used its runs for
		// the month asks for no more, and has the last day's updates once it may
		// start runs again. The updates that did start one are confirmed first: a
		// restart in the meantime would have them run twice.
		if pollers.outOfRuns(ctx, binding) {
			if confirmed < offset {
				if _, err := pollers.fetch(ctx, binding, bot, offset, 0); err == nil {
					confirmed = offset
				}
			}
			told.again(ctx)
			select {
			case <-ctx.Done():
				return
			case <-time.After(pollers.askAgain):
			}
			continue
		}
		var updates []map[string]any
		err = panics.Catch(logger, "polling Telegram", func() (err error) {
			updates, err = pollers.fetch(ctx, binding, bot, offset, told.wait())
			return err
		})
		if err != nil {
			failed(err)
			continue
		}
		failures, confirmed = 0, offset
		if refused == 0 {
			told.works(ctx)
		}

		for _, update := range updates {
			// Those left over have not been confirmed, and come again.
			if pollers.outOfRuns(ctx, binding) {
				break
			}
			id, _ := update["update_id"].(float64)
			// An update that panics is dropped: fetched again it would do the
			// same.
			var queued error
			if err := panics.Catch(logger, "a polled update", func() error {
				queued = pollers.deliver(ctx, binding, bot, int(id), update)
				return nil
			}); err != nil {
				logger.Warn("a polled update could not be queued", "error", err)
			}
			if ctx.Err() != nil {
				return
			}
			if queued != nil && refused < telegramQueueAttempts {
				// Not confirmed, so Telegram sends it again.
				refused++
				wait := telegramBackoff(refused)
				if !errors.Is(queued, repository.ErrNotFound) {
					told.failed(ctx, queued)
					logger.Warn("a polled update could not be queued yet", "error", queued, "retryIn", wait)
				} else {
					// The workflow has just changed.
					wait = 0
				}
				select {
				case <-ctx.Done():
					return
				case <-time.After(wait):
				}
				break
			}
			if queued != nil {
				logger.Warn("a polled update could not be queued", "error", queued)
			}
			refused = 0
			// The next call acknowledges this one. Telegram redelivers
			// anything from the offset on, so advancing past a queued update
			// is what stops it arriving twice.
			offset = max(offset, int(id)+1)
		}
	}
}

// telegramState tells the database how the trigger of a loop is doing, which the
// editor and the API show.
type telegramState struct {
	pollers *TelegramPollers
	binding repository.WebhookBinding
	// now was written at.
	now repository.ConsumerState
	at  time.Time
	// contested is when Telegram last said that another program asks too.
	contested time.Time
}

// telegramStateAgain is how often a state that stays the same is written again.
const telegramStateAgain = repository.PollerStateLasts / 3

func (state *telegramState) say(ctx context.Context, now repository.ConsumerState) {
	if state.pollers.store == nil || now == state.now && time.Since(state.at) < telegramStateAgain {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, telegramStoreTimeout)
	defer cancel()
	if err := state.pollers.store.ReportPoller(ctx, state.binding.TenantID, state.binding.Route, now); err != nil {
		if ctx.Err() == nil {
			slog.Default().Warn("the state of a Telegram trigger could not be stored", "route", state.binding.Route, "error", err)
		}
		// Said again with the next call.
		state.at = time.Time{}
	} else {
		state.at = time.Now()
	}
	state.now = now
}

// failed names what keeps the trigger from its updates.
func (state *telegramState) failed(ctx context.Context, err error) {
	problem := triggerproblem.Of(err)
	if problem == triggerproblem.InUse {
		state.contested = time.Now()
	}
	state.say(ctx, repository.ConsumerState{Problem: problem})
}

// works is a call that Telegram answered. Two programs that ask for one bot end each
// other's calls in turns, so that each has some that are answered: the trigger works
// once it was left alone for a while.
func (state *telegramState) works(ctx context.Context) {
	if state.now.Problem == triggerproblem.InUse && time.Since(state.contested) < state.pollers.alone {
		state.again(ctx)
		return
	}
	state.say(ctx, repository.ConsumerState{Connected: true})
}

// again says what was said last.
func (state *telegramState) again(ctx context.Context) { state.say(ctx, state.now) }

// wait is how long the next call may take, in seconds. One that is to show whether
// the trigger works is answered at once.
func (state *telegramState) wait() int {
	if state.now.Connected || state.now.Problem == triggerproblem.InUse {
		return telegramPollSeconds
	}
	return 0
}

// forget ends the state with the loop.
func (state *telegramState) forget() {
	if state.pollers.store == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(state.pollers.root), telegramStoreTimeout)
	defer cancel()
	if err := state.pollers.store.ForgetPoller(ctx, state.binding.TenantID, state.binding.Route); err != nil {
		slog.Default().Warn("the state of a Telegram trigger could not be deleted; it lapses by itself", "route", state.binding.Route, "error", err)
	}
}

// telegramQueueAttempts is how often an update that could not be queued is asked
// for again before it is dropped, so that one that never can does not hold up
// those behind it.
const telegramQueueAttempts = 5

// published is the trigger as the database has it, and whether it still polls.
// When it cannot be read, nothing has changed as far as anybody knows.
func (pollers *TelegramPollers) published(ctx context.Context, binding repository.WebhookBinding) (repository.WebhookBinding, bool) {
	if pollers.store == nil {
		return binding, true
	}
	bindings, err := pollers.store.WebhookRoutes(ctx, repository.TenantScope{ID: binding.TenantID}, binding.WorkflowID)
	if err != nil {
		return binding, true
	}
	for _, current := range bindings {
		if current.Route == binding.Route {
			return current, telegramPolling(webhook.LifecycleContext{Binding: current})
		}
	}
	return binding, false
}

// outOfRuns reports a workspace that has used its runs for the month.
func (pollers *TelegramPollers) outOfRuns(ctx context.Context, binding repository.WebhookBinding) bool {
	month, limited := pollers.runner.(monthAdmitter)
	return limited && month.AdmitMonth(ctx, binding.TenantID) != nil
}

// deliver queues a run for one update, unless the trigger filters it out.
func (pollers *TelegramPollers) deliver(ctx context.Context, binding repository.WebhookBinding, bot telegramBot, id int, update map[string]any) error {
	payload, err := json.Marshal(update)
	if err != nil || !pollers.accepts(binding, update) {
		return nil
	}
	return pollers.queue(ctx, binding, bot, id, payload)
}

// telegramUpdateWindow is how long an update is known to have started a run.
// Telegram sends one that was not confirmed for a day.
const telegramUpdateWindow = 25 * time.Hour

// queue starts the run of one update, once: a server that stops before it has
// confirmed an update is sent it again, and so is another that polls the same
// bot. The claim names the run before it exists, as a webhook's does, so one
// whose server died in between is finished under the same ID.
func (pollers *TelegramPollers) queue(ctx context.Context, binding repository.WebhookBinding, bot telegramBot, id int, payload json.RawMessage) error {
	runner, ok := pollers.runner.(telegramClaimedRunner)
	if !ok || pollers.store == nil {
		_, err := pollers.runner.QueueWebhook(ctx, binding, payload)
		return err
	}
	delivery := bot.delivery(id)
	former, err := pollers.store.DeliveryClaimed(ctx, binding.TenantID, binding.Route, bot.formerDelivery(id))
	if err != nil {
		return err
	}
	if former {
		// Claimed before the upgrade: it has its run, or gets it under that claim.
		delivery = bot.formerDelivery(id)
	}
	for range 3 {
		minted, mintErr := workflow.NewID("exec")
		if mintErr != nil {
			return mintErr
		}
		owner, claimed, claimErr := pollers.store.ClaimDelivery(ctx, binding.TenantID, binding.Route, delivery, repository.PendingDelivery(minted), telegramUpdateWindow)
		if claimErr != nil {
			return claimErr
		}
		runID, pending := repository.DeliveryExecution(owner)
		if !claimed && !pending {
			return nil
		}
		_, err = runner.QueueWebhookClaimed(ctx, runID, repository.QueuedClaim{Route: binding.Route, DeliveryID: delivery, Window: telegramUpdateWindow}, binding, payload)
		if err == nil || ctx.Err() != nil || errors.Is(err, repository.ErrNotFound) {
			return err
		}
		// Another process may have queued it meanwhile, which the claim says.
	}
	return err
}

// telegramClaimedRunner queues a run under the ID that a claim names. The
// engine's Service implements it.
type telegramClaimedRunner interface {
	QueueWebhookClaimed(ctx context.Context, executionID string, claim repository.QueuedClaim, binding repository.WebhookBinding, payload json.RawMessage) (execution.Record, error)
}

// accepts applies the same restriction filters the HTTP boundary applies, so
// the two delivery modes behave identically.
func (pollers *TelegramPollers) accepts(binding repository.WebhookBinding, update map[string]any) bool {
	accepted, reason := TelegramFilter(webhook.Delivery{Binding: binding, Body: update})
	if !accepted {
		slog.Default().Info("a polled update was filtered out by its trigger",
			"route", binding.Route, "workflow", binding.WorkflowID, "reason", reason)
	}
	return accepted
}

// fetch asks for the updates from offset on, waiting so many seconds for one, and
// confirms those before it.
func (pollers *TelegramPollers) fetch(ctx context.Context, binding repository.WebhookBinding, bot telegramBot, offset, wait int) ([]map[string]any, error) {
	arguments := map[string]any{"timeout": wait, "offset": offset}
	if allowed := TelegramAllowedUpdates(binding.Parameters); len(allowed) > 0 {
		arguments["allowed_updates"] = allowed
	}
	// The long poll holds the connection open, so the policy's own timeout has
	// to be longer than the poll or every call would be cancelled mid-wait.
	policy := pollers.policy
	if policy.Timeout > 0 && policy.Timeout < telegramPollTimeout {
		policy.Timeout = telegramPollTimeout
	}
	body, err := telegramCall(ctx, policy, bot, "getUpdates", arguments)
	if err != nil {
		return nil, err
	}
	var answer struct {
		Result []map[string]any `json:"result"`
	}
	if err := json.Unmarshal(body, &answer); err != nil {
		return nil, triggerproblem.As(triggerproblem.UnexpectedAnswer, fmt.Errorf("getUpdates returned something that is not JSON: %w", err))
	}
	return answer.Result, nil
}

// telegramBackoff grows to a minute and stops there. Longer would make a
// recovered bot look dead; shorter would keep a revoked token hot.
func telegramBackoff(failures int) time.Duration {
	wait := time.Duration(failures) * 2 * time.Second
	if wait > time.Minute {
		return time.Minute
	}
	return wait
}

const (
	telegramPollSeconds = 25
	telegramPollTimeout = 40 * time.Second
)

// RegisterLifecycles installs the trigger lifecycle hooks this package ships.
//
// It exists so composition and the binding test call the same function: a test
// that built its own registry would assert that composition agrees with the
// test, which is not the property anybody wants.
func RegisterLifecycles(registry *webhook.LifecycleRegistry, pollers *TelegramPollers) error {
	return registry.Register(TelegramTriggerLifecycleID, NewTelegramLifecycle(pollers))
}

// RegisterTriggerKinds installs how this package's triggers shape and check
// their deliveries.
func RegisterTriggerKinds(registry *webhook.Registry) error {
	for nodeType, kind := range map[string]webhook.TriggerKind{
		// The n8n shape, not KilasFlow's own envelope: an imported webhook's
		// workflow reads `$json.body`, `$json.query`, `$json.headers`,
		// `$json.params`, `$json.webhookUrl` and `$json.executionMode`, and
		// none of those six keys existed under the envelope.
		WebhookNodeType: {Shape: webhook.ShapeN8NCore, Files: webhookFiles},
		// An API endpoint hands its workflow the same item, so a request's
		// body, query, headers and path parameters read the same in both. It
		// always takes a file as a file.
		APIEndpointNodeType: {
			Shape: webhook.ShapeN8NCore,
			Files: func(repository.WebhookBinding) (webhook.FileNaming, bool) { return webhook.FileNaming{}, true },
		},
		FormTriggerNodeType:     FormTriggerKind(),
		TelegramTriggerNodeType: TelegramTriggerKind(),
		SlackTriggerNodeType:    SlackTriggerKind(),
		WhatsAppTriggerNodeType: WhatsAppTriggerKind(),
		MCPTriggerNodeType:      MCPTriggerKind(),
		ChatTriggerNodeType:     ChatTriggerKind(),
	} {
		if err := registry.Register(nodeType, kind); err != nil {
			return err
		}
	}
	return nil
}

// TelegramDefaultBaseURL is the Bot API's public address.
const TelegramDefaultBaseURL = "https://api.telegram.org"

// TelegramBaseURL is where a credential says its Bot API lives.
//
// Telegram publishes a local Bot API server, and a deployment running one has
// no route to the public host at all. It is a credential field rather than
// server configuration because it belongs to the bot: two bots on one server
// can legitimately live behind different addresses.
func TelegramBaseURL(configured string) string {
	if trimmed := strings.TrimSpace(configured); trimmed != "" {
		return strings.TrimSuffix(trimmed, "/")
	}
	return TelegramDefaultBaseURL
}

// telegramEndpoint joins a base URL and a Bot API path.
func telegramEndpoint(baseURL, path string) (*url.URL, error) {
	base, err := url.Parse(TelegramBaseURL(baseURL))
	if err != nil {
		return nil, fmt.Errorf("the Telegram credential's base URL is unusable: %w", err)
	}
	if base.Scheme == "" || base.Host == "" {
		return nil, fmt.Errorf("the Telegram credential's base URL must be absolute, such as %s", TelegramDefaultBaseURL)
	}
	joined := *base
	joined.Path = strings.TrimSuffix(base.Path, "/") + path
	return &joined, nil
}

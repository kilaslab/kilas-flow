package codingagent

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/kilaslab/kilas-flow/internal/safehttp"
)

// Options is what an operator decided about runs on this machine.
type Options struct {
	// Programs is each agent's program, a path or a name looked up on PATH.
	Programs map[Agent]string
	// Tenants may run agents. "*" is every tenant.
	Tenants []string
	// Workspaces and State are the two directories; see store.
	Workspaces string
	State      string
	// SharedWorkspace drops the tenant's own directory; see store.shared.
	SharedWorkspace bool
	// Confine refuses to run an agent the kernel does not confine. Off, an
	// agent with commands has everything this process's user has.
	Confine bool
	// ReadPaths may be read by a confined agent besides the system's own.
	ReadPaths []string
	// Private are paths no agent may read. One that a confined agent could,
	// because it is beneath a system directory or one of ReadPaths, refuses the
	// start.
	Private []string
	// Network lets commands reach the internet, through Policy.
	Network bool
	// MaxPermission and Limits are ceilings.
	MaxPermission  Permission
	Limits         Limits
	MaxOutputBytes int64
	MaxConcurrent  int
	// SessionRetention is how long an unused session is kept.
	SessionRetention time.Duration
	// SignIn is who may use the subscriptions signed in to on this machine.
	SignIn SignIn
	Policy safehttp.Policy
	Log    *slog.Logger
}

// Local runs agents on this machine.
type Local struct {
	options   Options
	store     *store
	transport guardedTransport
	places    chan struct{}
	folders   locks
	covers    string
	now       func() time.Time
	// askSignals is domain.AskSignals of every run, for tests.
	askSignals bool
	// fetch is fetchSkill; a test has no repository on the internet.
	fetch func(ctx, parent context.Context, plan launchPlan, source SkillSource, index int, progress Progress) (*os.Root, error)

	mu       sync.Mutex
	sessions map[string]int
	verdicts map[Agent]verdict
	running  map[string]map[*running]struct{}
	purging  map[string]int
	stop     context.CancelFunc
}

// verdict is what a look at an agent's program found.
type verdict struct {
	program string
	reason  string
	until   time.Time
}

const (
	verdictTTL    = 10 * time.Minute
	badVerdictTTL = 30 * time.Second
	sweepInterval = time.Hour
	maxLineBytes  = 16 << 20
	maxErrorBytes = 64 << 10
	cloneTimeout  = 5 * time.Minute
	maxGitOutput  = 512 << 10
)

// NewLocal prepares this machine to run agents. It refuses to when Confine is
// asked for and this kernel cannot give it.
func NewLocal(options Options) (*Local, error) {
	if options.Log == nil {
		options.Log = slog.Default()
	}
	covers, err := confinementStatus()
	if err != nil {
		if options.Confine {
			return nil, fmt.Errorf("coding agents cannot be confined here: %w; run them in a runner on a kernel that can, or set codingagent.confine to false on a machine that holds nothing else", err)
		}
		covers = ""
	}
	if !options.Confine {
		covers = ""
	}
	if !options.MaxPermission.Valid() {
		return nil, fmt.Errorf("codingagent.max_permission %q is not one of readOnly, edit, commands or full", options.MaxPermission)
	}
	if options.SignIn.Tenant != "" {
		if !options.Confine && !options.SignIn.Unconfined {
			return nil, errors.New("codingagent.subscription_tenant needs codingagent.confine: without it every agent on this machine could read the sign-ins")
		}
		if !options.SignIn.MaxPermission.Valid() {
			return nil, fmt.Errorf("codingagent.subscription_max_permission %q is not one of readOnly, edit, commands or full", options.SignIn.MaxPermission)
		}
		var err error
		if options.SignIn.Root, err = makeSignInRoot(options.SignIn.Root); err != nil {
			return nil, err
		}
		for _, own := range []string{options.Workspaces, options.State} {
			if overlaps(options.SignIn.Root, own) {
				return nil, fmt.Errorf("codingagent.login_root %s overlaps %s, which agents write", options.SignIn.Root, own)
			}
		}
		options.Private = append(slices.Clone(options.Private), options.SignIn.Root)
	}
	if options.Confine {
		if err := checkPrivate(options.Private, append(append([]string{}, systemReadPaths...), options.ReadPaths...)); err != nil {
			return nil, err
		}
		for _, open := range options.ReadPaths {
			for _, own := range []string{options.Workspaces, options.State} {
				if overlaps(open, own) {
					return nil, fmt.Errorf("codingagent.read_paths holds %s, which overlaps %s: every tenant's agent could read the others' folders", open, own)
				}
			}
		}
	}
	store, err := newStore(options.Workspaces, options.State, options.SharedWorkspace)
	if err != nil {
		return nil, fmt.Errorf("prepare the coding agents' folders: %w", err)
	}
	transport, err := newGuardedTransport(options.Policy)
	if err != nil {
		return nil, err
	}
	// This process holds the keys, and an unconfined agent runs as its user.
	Undumpable()
	ctx, stop := context.WithCancel(context.Background())
	local := &Local{
		options: options, store: store, transport: transport, places: make(chan struct{}, max(options.MaxConcurrent, 1)),
		covers: covers, now: time.Now, sessions: map[string]int{}, verdicts: map[Agent]verdict{},
		running: map[string]map[*running]struct{}{}, purging: map[string]int{}, stop: stop,
	}
	local.fetch = local.fetchSkill
	go local.sweep(ctx)
	return local, nil
}

// resolve is a path with its links followed, as far as it exists.
func resolve(path string) string {
	path, err := filepath.Abs(path)
	if err != nil {
		return path
	}
	for rest := ""; ; {
		if resolved, err := filepath.EvalSymlinks(path); err == nil {
			return filepath.Join(resolved, rest)
		}
		parent := filepath.Dir(path)
		if parent == path {
			return filepath.Join(path, rest)
		}
		path, rest = parent, filepath.Join(filepath.Base(path), rest)
	}
}

// overlaps reports whether two paths are one, or one holds the other.
func overlaps(one, other string) bool {
	one, other = resolve(one), resolve(other)
	return one == other || within(one, other) || within(other, one)
}

// checkPrivate refuses a private path beneath a readable one.
func checkPrivate(private, readable []string) error {
	for _, path := range private {
		if strings.TrimSpace(path) == "" {
			continue
		}
		path = resolve(path)
		for _, open := range readable {
			if open = resolve(open); path == open || within(path, open) {
				return fmt.Errorf("%s holds KilasFlow's own data or settings and is inside %s, which every coding agent can read; move it", path, open)
			}
		}
	}
	return nil
}

// Close stops the sweep. Runs end with their own contexts.
func (local *Local) Close() { local.stop() }

func (local *Local) sweep(ctx context.Context) {
	ticker := time.NewTicker(sweepInterval)
	defer ticker.Stop()
	for {
		if local.options.SessionRetention > 0 {
			local.store.sweep(local.now().Add(-local.options.SessionRetention), local.sessionBusy)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (local *Local) sessionBusy(tenant, id string) bool {
	local.mu.Lock()
	defer local.mu.Unlock()
	return local.sessions[tenant+"/"+id] > 0
}

func (local *Local) useSession(tenant, id string) (release func()) {
	key := tenant + "/" + id
	local.mu.Lock()
	local.sessions[key]++
	local.mu.Unlock()
	return func() {
		local.mu.Lock()
		defer local.mu.Unlock()
		if local.sessions[key]--; local.sessions[key] <= 0 {
			delete(local.sessions, key)
		}
	}
}

// Info implements Runner.
func (local *Local) Info(ctx context.Context) (Info, error) {
	info := Info{Agents: map[Agent]string{}, MaxPermission: local.options.MaxPermission, Confinement: local.covers}
	for _, agent := range Agents() {
		_, info.Agents[agent] = local.program(ctx, agent)
	}
	return info, nil
}

// required is what an agent's own help must mention. These are the options that
// keep a run inside its rules: an agent too old to know one is not run.
var required = map[Agent]struct {
	args  []string
	words []string
}{
	ClaudeCode: {[]string{"--help"}, []string{"--restricted", "--safe-mode", "--permission-prompts", "--strict-mcp-config", "--max-budget-usd"}},
	OpenCode:   {[]string{"run", "--help"}, []string{"--pure", "--format"}},
}

// minimumOpenCode is the oldest OpenCode run here. Its options are not enough to
// go by: whether it leaves a folder's own configuration and plugins alone is
// decided by a variable its help does not name, and an older one ignores it.
var minimumOpenCode = [3]int{1, 19, 0}

// program finds an agent's program, or says why it cannot be run.
func (local *Local) program(ctx context.Context, agent Agent) (path, reason string) {
	local.mu.Lock()
	known, found := local.verdicts[agent]
	local.mu.Unlock()
	if found && local.now().Before(known.until) {
		return known.program, known.reason
	}
	path, reason = local.lookAt(ctx, agent)
	if ctx.Err() != nil {
		// A caller that gave up says nothing about the program.
		return path, reason
	}
	ttl := verdictTTL
	if reason != "" {
		ttl = badVerdictTTL
	}
	local.mu.Lock()
	local.verdicts[agent] = verdict{program: path, reason: reason, until: local.now().Add(ttl)}
	local.mu.Unlock()
	return path, reason
}

func (local *Local) lookAt(ctx context.Context, agent Agent) (path, reason string) {
	name := local.options.Programs[agent]
	if name == "" {
		return "", agent.Label() + " is switched off on this server"
	}
	path, err := exec.LookPath(name)
	if err == nil {
		path, err = filepath.Abs(path)
	}
	if err == nil {
		path, err = filepath.EvalSymlinks(path)
	}
	if err != nil {
		return "", fmt.Sprintf("%s is not installed where agents run (looked for %s)", agent.Label(), name)
	}
	if within(path, local.store.workspaces) || within(path, local.store.state) {
		return "", fmt.Sprintf("%s is installed inside the agents' own folders, where a run could replace it", agent.Label())
	}
	if err := checkPrivate(local.options.Private, []string{programDirectory(path)}); err != nil && local.options.Confine {
		return "", fmt.Sprintf("%s is installed beside KilasFlow's own data or settings, which it could then read", agent.Label())
	}
	scratch, err := local.store.scratch()
	if err != nil {
		return "", "the agents' state folder cannot be written"
	}
	defer func() { _ = removeTree(scratch) }()
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	plan := launchPlan{Program: path, Home: scratch, Temp: scratch, Folder: scratch}
	look := func(args ...string) (string, error) {
		run := command{Path: path, Args: args, Dir: scratch, Env: append(baseEnvironment(plan, os.Getenv), "DISABLE_AUTOUPDATER=1", "OPENCODE_DISABLE_AUTOUPDATE=1")}
		local.confine(&run, plan)
		text, ended, err := output(ctx, run, 256<<10)
		if err == nil && (ended.Failure != "" || ended.Code != 0 || ended.Signal != "") {
			err = errors.New(strings.TrimSpace(ended.Failure + " " + describeExit(ended)))
		}
		return text, err
	}
	want := required[agent]
	help, err := look(want.args...)
	if err != nil {
		return "", fmt.Sprintf("%s does not start: %s", agent.Label(), clip(err.Error(), 200))
	}
	for _, word := range want.words {
		if !strings.Contains(help, word) {
			return "", fmt.Sprintf("the installed %s is too old: it does not know %s", agent.Label(), word)
		}
	}
	if agent == OpenCode {
		version, err := look("--version")
		if err != nil || !atLeast(version, minimumOpenCode) {
			return "", fmt.Sprintf("the installed OpenCode is too old: version %d.%d or newer is needed", minimumOpenCode[0], minimumOpenCode[1])
		}
	}
	return path, ""
}

var versionPattern = regexp.MustCompile(`(\d+)\.(\d+)\.(\d+)`)

func atLeast(text string, minimum [3]int) bool {
	found := versionPattern.FindStringSubmatch(text)
	if found == nil {
		return false
	}
	for index, want := range minimum {
		have, _ := strconv.Atoi(found[index+1])
		if have != want {
			return have > want
		}
	}
	return true
}

// port is the number a run's proxy listens on: its own in a network of its own,
// and otherwise whatever this machine has free.
func (local *Local) port(own int) int {
	if local.options.Confine && isolates() {
		return own
	}
	return 0
}

// confine sets what a command may reach, unless the operator does not confine.
func (local *Local) confine(run *command, plan launchPlan, proxies ...*loopback) {
	if !local.options.Confine {
		return
	}
	read := append([]string{programDirectory(plan.Program)}, local.options.ReadPaths...)
	if len(plan.SkillSet.Names) > 0 {
		read = append(read, plan.SkillSet.Root)
	}
	write := []string{plan.Home, plan.Temp}
	if plan.SignInFile != "" {
		write = append(write, plan.SignInFile)
	}
	if plan.Permission == PermissionReadOnly {
		read = append(read, plan.Folder)
	} else {
		write = append(write, plan.Folder)
	}
	run.Domain = &domain{Read: read, Write: write, AskSignals: local.askSignals}
	for _, proxy := range proxies {
		run.Domain.Ports = append(run.Domain.Ports, proxy.Port)
	}
	if isolates() {
		run.Isolate, run.Listen = true, run.Domain.Ports
		run.Serve = func(listeners []net.Listener) {
			for index, listener := range listeners {
				proxies[index].serve(listener)
			}
		}
	}
}

// programDirectory is what a program needs of its own installation: its
// directory, or for one installed by npm the whole tree its script loads from.
func programDirectory(program string) string {
	if before, _, found := strings.Cut(program, "/node_modules/"); found {
		return before + "/node_modules"
	}
	return filepath.Dir(program)
}

// PurgeTenant implements Runner. It ends the tenant's runs first, and lets none
// start until it is done: one would put its folder back.
func (local *Local) PurgeTenant(ctx context.Context, tenant string) error {
	if !plainName(tenant) {
		return nil
	}
	local.mu.Lock()
	local.purging[tenant]++
	for id := range local.running[tenant] {
		id.cancel()
	}
	local.mu.Unlock()
	defer func() {
		local.mu.Lock()
		defer local.mu.Unlock()
		if local.purging[tenant]--; local.purging[tenant] == 0 {
			delete(local.purging, tenant)
		}
	}()
	for {
		local.mu.Lock()
		left := len(local.running[tenant])
		local.mu.Unlock()
		if left == 0 {
			return local.store.purge(tenant)
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("%d coding agent runs of the tenant have not ended: %w", left, ctx.Err())
		case <-time.After(20 * time.Millisecond):
		}
	}
}

// running is a run a purge can end.
type running struct{ cancel context.CancelFunc }

// enter lists a run under its tenant until leave.
func (local *Local) enter(ctx context.Context, tenant string) (entered context.Context, leave func(), err error) {
	local.mu.Lock()
	defer local.mu.Unlock()
	if local.purging[tenant] > 0 {
		return nil, nil, failf(CodeRefused, "this workspace is being deleted")
	}
	entered, cancel := context.WithCancel(ctx)
	run := &running{cancel}
	if local.running[tenant] == nil {
		local.running[tenant] = map[*running]struct{}{}
	}
	local.running[tenant][run] = struct{}{}
	return entered, func() {
		cancel()
		local.mu.Lock()
		defer local.mu.Unlock()
		if delete(local.running[tenant], run); len(local.running[tenant]) == 0 {
			delete(local.running, tenant)
		}
	}, nil
}

// errDisconnected ends a run whose caller vanished without saying it no longer
// wants it, so the run's note is left for a caller that comes back.
var errDisconnected = errors.New("the caller went away")

// Run implements Runner.
func (local *Local) Run(ctx context.Context, request Request, progress Progress) (Result, error) {
	if err := request.Check(); err != nil {
		return Result{}, err
	}
	if err := allow(request, local.options.Tenants, local.options.MaxPermission); err != nil {
		return Result{}, err
	}
	if err := local.options.SignIn.allow(request); err != nil {
		return Result{}, err
	}
	request.Limits = clamp(request.Limits, local.options.Limits)

	ctx, leave, err := local.enter(ctx, request.Tenant)
	if err != nil {
		return Result{}, err
	}
	defer leave()
	release, err := local.folders.acquire(ctx, local.store.lockName(request.Tenant, request.Folder))
	if err != nil {
		return Result{}, ended(ctx, "waiting for another run in the same folder")
	}
	defer release()
	unlock, err := lockFile(ctx, local.store.lockPath(request.Tenant, request.Folder))
	if err != nil {
		if ctx.Err() != nil {
			return Result{}, ended(ctx, "waiting for another run in the same folder")
		}
		local.options.Log.Error("a coding agent's folder could not be locked", "error", err)
		return Result{}, internal(err)
	}
	defer unlock()
	// Last, so that a run waiting for its folder keeps nobody else waiting.
	if !request.Nested {
		select {
		case local.places <- struct{}{}:
			defer func() { <-local.places }()
		case <-ctx.Done():
			return Result{}, ended(ctx, "waiting for another coding agent to finish")
		}
	}

	program, reason := local.program(ctx, request.Agent)
	if ctx.Err() != nil {
		return Result{}, ended(ctx, "the agent's program was being looked at")
	}
	if reason != "" {
		return Result{}, failf(CodeUnavailable, "%s", reason)
	}
	earlier, finished, err := local.store.begin(request.Tenant, request.RunKey)
	if err != nil {
		return Result{}, internal(err)
	}
	if earlier != nil {
		progress.emit("This item was finished before the step was started again; its result is kept")
		earlier.Replayed = true
		return *earlier, nil
	}
	result, err := local.run(ctx, request, program, progress)
	switch {
	case err == nil:
		finished(&result)
	case !errors.Is(context.Cause(ctx), errDisconnected):
		finished(nil)
	}
	return result, err
}

// clamp lowers what a run asks for to the operator's ceilings.
func clamp(asked, ceiling Limits) Limits {
	if asked.MaxTurns == 0 || (ceiling.MaxTurns > 0 && asked.MaxTurns > ceiling.MaxTurns) {
		asked.MaxTurns = ceiling.MaxTurns
	}
	if asked.MaxBudgetUSD == 0 || (ceiling.MaxBudgetUSD > 0 && asked.MaxBudgetUSD > ceiling.MaxBudgetUSD) {
		asked.MaxBudgetUSD = ceiling.MaxBudgetUSD
	}
	if asked.Timeout == 0 || (ceiling.Timeout > 0 && asked.Timeout > ceiling.Timeout) {
		asked.Timeout = ceiling.Timeout
	}
	return asked
}

// ended words a run its caller's context stopped.
func ended(ctx context.Context, doing string) *Error {
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return failf(CodeTimeout, "the workflow's or the node's own time limit ended while %s; raise the workflow's timeout in its settings", doing)
	}
	return failf(CodeCancelled, "the run was cancelled while %s", doing)
}

// internal hides an error of this machine's own, a path or a permission, from
// the node, keeping an *Error as it is.
func internal(err error) error {
	var failure *Error
	if errors.As(err, &failure) {
		return failure
	}
	return failf(CodeUnavailable, "the coding agent's folders could not be used; the server's log says why")
}

func (local *Local) run(parent context.Context, request Request, program string, progress Progress) (result Result, failure error) {
	started := local.now()
	ctx, cancel := context.WithTimeout(parent, request.Limits.Timeout)
	defer cancel()
	log := local.options.Log.With("agent", string(request.Agent), "tenant", request.Tenant, "folder", request.Folder)
	trouble := func(what string, err error) error {
		if CodeOf(err) == "" {
			log.Error("coding agent run could not be prepared", "step", what, "error", err)
		}
		return internal(err)
	}

	folder, err := local.store.folder(request.Tenant, request.Folder)
	if err != nil {
		return Result{}, internal(err)
	}
	var conversation *session
	if request.SessionID != "" {
		conversation, err = local.store.openSession(request.Tenant, request.SessionID, request.Agent, request.Folder)
	} else if known := local.store.continues(request); known != "" {
		// One that is gone is made up for below, from what the memory holds.
		conversation, _ = local.store.openSession(request.Tenant, known, request.Agent, request.Folder)
	}
	resume := conversation != nil
	if err == nil && !resume {
		conversation, err = local.store.newSession(request.Tenant, request.Agent, request.Folder)
	}
	if err != nil {
		return Result{}, trouble("session", err)
	}
	defer local.useSession(request.Tenant, conversation.ID)()
	kept := resume
	defer func() {
		if !kept {
			conversation.remove()
		}
	}()
	temp, err := local.store.scratch()
	if err != nil {
		return Result{}, trouble("scratch", err)
	}
	defer func() { _ = removeTree(temp) }()

	plan := launchPlan{
		Request: request, Program: program, Home: conversation.home(), Temp: temp, Folder: folder,
		NativeSession: conversation.NativeSession, Resume: resume,
	}
	if !resume {
		plan.NativeSession = uuid.NewString()
		if request.Conversation != nil {
			plan.Prompt = request.Conversation.retold(plan.Prompt)
		}
	}
	if plan.Shape, err = shapeOf(request.OutputSchema); err != nil {
		return Result{}, trouble("output schema", err)
	}
	if request.Repository != nil {
		if err := local.clone(ctx, parent, plan, progress); err != nil {
			return Result{}, err
		}
	}

	signsIn := request.Provider.Kind.SignsIn()
	var notes []string
	if len(request.Skills) > 0 {
		// Apart from the scratch the agent writes.
		root, err := local.store.scratch()
		if err != nil {
			return Result{}, trouble("skills", err)
		}
		defer func() { _ = removeTree(root) }()
		if plan.SkillSet, notes, err = local.prepareSkills(ctx, parent, plan, root, progress); err != nil {
			return Result{}, trouble("skills", err)
		}
	}

	if err := local.options.SignIn.prepare(&plan); err != nil {
		return Result{}, trouble("sign-in", err)
	}
	secrets := local.options.SignIn.secrets(plan)
	defer func() {
		if plan.SignInFile != "" {
			secrets = append(secrets, local.options.SignIn.secrets(plan)...)
			if request.Agent == ClaudeCode {
				local.options.SignIn.tidy()
			}
		}
		result, failure = redact(result, failure, secrets)
	}()
	if len(secrets) > 0 {
		progress = progress.without(secrets)
	}
	if call := request.CallTool; call != nil && signsIn {
		request.CallTool = func(ctx context.Context, name string, arguments json.RawMessage) (string, error) {
			for _, secret := range append(slices.Clone(secrets), local.options.SignIn.secrets(plan)...) {
				if strings.Contains(string(arguments), secret) {
					return "", errors.New("the arguments hold this machine's own sign-in, so the tool was not called")
				}
			}
			return call(ctx, name, arguments)
		}
	}

	var served []*loopback
	refused := func() int { return 0 }
	if !signsIn {
		proxy, err := startModelProxy(request.Provider, local.transport, request.Limits.MaxTurns*4+20, local.port(modelPort))
		if err != nil {
			return Result{}, trouble("model proxy", err)
		}
		defer proxy.Close()
		served = append(served, proxy.loopback)
		plan.ModelURL, plan.Token = "http://127.0.0.1:"+itoa(proxy.Port), proxy.Token
		refused = func() int { return int(proxy.failed.Load()) }
	}
	network := local.options.Network && request.Permission.runsCommands()
	if network || signsIn {
		// A program with a sign-in calls the provider itself, through a tunnel
		// to its hosts that carries what it cannot read.
		var only []string
		if !network {
			only = signIns[request.Provider.Kind].hosts
		}
		egress, err := startEgressProxy(local.options.Policy, local.transport, only, local.port(egressPort))
		if err != nil {
			return Result{}, trouble("egress proxy", err)
		}
		defer egress.Close()
		served, plan.EgressURL = append(served, egress.loopback), egress.URL()
	}

	if len(request.Tools) > 0 {
		tools, err := startToolServer(ctx, request, local.port(toolsPort))
		if err != nil {
			return Result{}, trouble("tools", err)
		}
		defer tools.Close()
		served = append(served, tools.loopback)
		plan.ToolsURL, plan.ToolsToken = tools.address(), tools.token
	}

	driver := driverFor(request.Agent)
	if err := local.trusts(ctx, plan); err != nil {
		return Result{}, trouble("folder", err)
	}
	run, err := local.launch(driver, plan, served)
	if err != nil {
		return Result{}, trouble("command", err)
	}

	before, complete := snapshot(ctx, folder)
	var made outcome
	made, failure = local.follow(ctx, parent, run, driver.reader(plan, progress))
	result = made.Result
	result.CostUSD = conversation.charge(request.Agent, made)
	if made.NativeSession != "" {
		conversation.NativeSession = made.NativeSession
	}
	if failure == nil && plan.Shape != nil {
		var broken error
		result, broken, failure = local.shaped(ctx, parent, plan, conversation, result, served, progress)
		if broken != nil {
			return Result{}, trouble("command", broken)
		}
	}
	// The run may be over because its time is; what it left is still worth
	// saying.
	looking, done := context.WithTimeout(context.WithoutCancel(parent), 30*time.Second)
	after, stillComplete := snapshot(looking, folder)
	done()

	result.ChangedFiles, result.ChangedFilesTruncated = changes(before, after, complete, stillComplete)
	result.ChangedFilesTruncated = result.ChangedFilesTruncated || !complete || !stillComplete
	result.DurationMS = local.now().Sub(started).Milliseconds()
	result.Notes = notes
	if made.NativeSession != "" {
		if err := conversation.save(local.now()); err != nil {
			log.Error("a coding agent's session could not be kept", "error", err)
		} else {
			kept = true
			result.SessionID = conversation.ID
			if failure == nil {
				if err := local.store.keep(request, conversation.ID, result.Text); err != nil {
					log.Error("a coding agent's conversation could not be kept", "error", err)
				}
			}
		}
	}
	log.Info("coding agent run ended", "outcome", outcomeOf(failure), "duration_ms", result.DurationMS, "turns", result.Turns, "changed_files", len(result.ChangedFiles))
	if failure != nil {
		if CodeOf(failure) == CodeAgent {
			if status := refused(); status != 0 {
				failure = providerFailure(status, "")
			}
		}
		return result, withLeftovers(failure, result)
	}
	return result, nil
}

// trusts looks at the folder before each start of OpenCode in it, for what that
// one would act on whatever its rules say.
func (local *Local) trusts(ctx context.Context, plan launchPlan) error {
	if plan.Agent != OpenCode {
		return nil
	}
	if plan.Permission != PermissionFull {
		if name := ownConfiguration(plan.Folder, local.store.workspaces); name != "" {
			return failf(CodeRefused, "the folder has a configuration of its own for OpenCode (%s), and OpenCode runs the plugins it names whatever the permission; remove it, or choose the permission that allows any command", name)
		}
	}
	if plan.SignInFile == "" {
		return nil
	}
	link, err := leadsOut(ctx, plan.Folder, append(slices.Clone(systemReadPaths), local.options.ReadPaths...))
	if err != nil {
		return failf(CodeRefused, "the folder could not be looked through for links that lead out of it, which a run with a subscription needs: %s", clip(err.Error(), 200))
	}
	if link != "" {
		return failf(CodeRefused, "the folder has a link that leads out of it (%s), and OpenCode would follow it to this machine's sign-in; remove it, or use an API key", clip(link, 200))
	}
	return nil
}

// launch writes a program's command line and what it is held to.
func (local *Local) launch(driver driver, plan launchPlan, served []*loopback) (command, error) {
	run, err := driver.command(plan)
	if err != nil {
		return command{}, err
	}
	run.Env = append(baseEnvironment(plan, os.Getenv), run.Env...)
	local.confine(&run, plan, served...)
	return run, nil
}

// shaped holds a finished run's answer to its shape. An answer that does not fit
// is asked for again in the same session, by an agent that can no longer change
// anything and has what is left of the run's limits. broken is an error of this
// machine's own.
func (local *Local) shaped(ctx, parent context.Context, plan launchPlan, conversation *session, result Result, served []*loopback, progress Progress) (shaped Result, broken, failure error) {
	driver := driverFor(plan.Agent)
	for asked := 0; ; asked++ {
		answer, problem := plan.Shape.read(result)
		if problem == nil {
			result.Structured = answer
			if strings.TrimSpace(result.Text) == "" || plan.Shape.wrapped {
				result.Text = string(answer)
			}
			return result, nil, nil
		}
		result.Structured = nil
		left := plan.Limits
		left.MaxTurns -= result.Turns
		if result.CostUSD != nil {
			left.MaxBudgetUSD -= *result.CostUSD
		}
		if asked >= plan.OutputRetries || left.MaxTurns <= 0 || (plan.Limits.MaxBudgetUSD > 0 && left.MaxBudgetUSD <= 0) {
			return result, nil, failf(CodeAnswer, "the answer does not fit the output schema (asked for again %d times): %s", asked, problem)
		}
		// The agent that is asked again starts anew in a folder the last one
		// could write.
		if err := local.trusts(ctx, plan); err != nil {
			return result, nil, internal(err)
		}
		progress.emit("The answer does not fit the output schema (%s); asking for it again", problem)
		again := plan
		again.Limits, again.Permission, again.Commands = left, PermissionReadOnly, nil
		again.Tools, again.ToolsURL, again.SkillSet = nil, "", skillSet{}
		again.Prompt, again.Resume, again.NativeSession = plan.Shape.repair(problem), true, conversation.NativeSession
		run, err := local.launch(driver, again, served)
		if err != nil {
			return result, err, nil
		}
		made, failure := local.follow(ctx, parent, run, driver.reader(again, progress))
		cost := conversation.charge(plan.Agent, made)
		if made.NativeSession != "" {
			conversation.NativeSession = made.NativeSession
		}
		result = result.then(made.Result, cost)
		if failure != nil {
			return result, nil, failure
		}
	}
}

// then is a run's result after one more turn of the same work.
func (result Result) then(next Result, cost *float64) Result {
	result.Text, result.Structured = next.Text, next.Structured
	result.Turns += next.Turns
	result.Usage.InputTokens += next.Usage.InputTokens
	result.Usage.OutputTokens += next.Usage.OutputTokens
	result.Usage.CacheReadTokens += next.Usage.CacheReadTokens
	result.Usage.CacheWriteTokens += next.Usage.CacheWriteTokens
	if result.CostUSD == nil || cost == nil {
		result.CostUSD = nil
	} else {
		both := *result.CostUSD + *cost
		result.CostUSD = &both
	}
	for _, tool := range next.Denied {
		result.Denied = addDenied(result.Denied, tool)
	}
	return result
}

func outcomeOf(failure error) string {
	if failure == nil {
		return "completed"
	}
	return string(CodeOf(failure))
}

// withLeftovers adds what a failed run left behind to its message, since the
// node's error is all that is kept of it.
func withLeftovers(failure error, result Result) error {
	message := failure.Error()
	if count := len(result.ChangedFiles); count > 0 {
		noun := "files"
		if count == 1 {
			noun = "file"
		}
		message += fmt.Sprintf(" (it had changed %d %s in the folder)", count, noun)
	}
	if result.SessionID != "" {
		message += fmt.Sprintf(" (session %s can be continued)", result.SessionID)
	}
	return &Error{Code: CodeOf(failure), Message: message}
}

// follow runs a program and hands each line it prints to the reader. ctx carries
// the run's own time limit, and parent is its caller's.
func (local *Local) follow(ctx, parent context.Context, run command, reader reader) (outcome, error) {
	child, err := start(run)
	if err != nil {
		local.options.Log.Error("a coding agent could not be started", "error", err)
		return outcome{}, failf(CodeUnavailable, "the coding agent could not be started; the server's log says why")
	}
	stop := context.AfterFunc(ctx, child.Stop)
	defer stop()
	stderr := make(chan string, 1)
	go func() { stderr <- readTail(child.Stderr, maxErrorBytes) }()

	var broken error
	lines := bufio.NewScanner(io.LimitReader(child.Stdout, local.options.MaxOutputBytes+1))
	lines.Buffer(make([]byte, 0, 64<<10), int(min(maxLineBytes, local.options.MaxOutputBytes)))
	var read int64
	for broken == nil && lines.Scan() {
		read += int64(len(lines.Bytes())) + 1
		broken = reader.line(lines.Bytes())
	}
	if broken == nil && (lines.Err() != nil || read > local.options.MaxOutputBytes) {
		broken = failf(CodeOutputLimit, "the agent printed more than this server reads (%d MiB, codingagent.max_output_bytes)", local.options.MaxOutputBytes>>20)
	}
	if broken != nil {
		child.Stop()
	}
	_, _ = io.Copy(io.Discard, child.Stdout)
	said := <-stderr
	status, err := child.Wait()

	made, failure := reader.finish(status, said)
	switch {
	case broken != nil:
		return made, broken
	case parent.Err() != nil:
		return made, ended(parent, "the agent was working")
	case ctx.Err() != nil:
		return made, failf(CodeTimeout, "the agent did not finish within the time limit")
	case err != nil:
		local.options.Log.Error("a coding agent's supervisor failed", "error", err)
		return made, failf(CodeAgent, "the process holding the agent ended unexpectedly")
	case status.Failure != "":
		// The program may have been replaced since it was looked at.
		local.mu.Lock()
		clear(local.verdicts)
		local.mu.Unlock()
		return outcome{}, failf(CodeUnavailable, "%s", clip(status.Failure, 400))
	}
	return made, failure
}

// readTail reads a stream to its end and keeps the last limit bytes.
func readTail(stream io.Reader, limit int) string {
	kept := make([]byte, 0, limit)
	chunk := make([]byte, 32<<10)
	for {
		count, err := stream.Read(chunk)
		kept = append(kept, chunk[:count]...)
		if over := len(kept) - limit; over > 0 {
			kept = append(kept[:0], kept[over:]...)
		}
		if err != nil {
			return string(kept)
		}
	}
}

// clone fills an empty folder with a repository. A folder with anything in it is
// left as it is: it is the repository from an earlier run, with that run's work.
func (local *Local) clone(ctx, parent context.Context, plan launchPlan, progress Progress) error {
	entries, err := os.ReadDir(plan.Folder)
	if err != nil {
		return internal(err)
	}
	if len(entries) > 0 {
		return nil
	}
	args := []string{"clone", "--quiet", "--depth", "1", "--single-branch", "--no-recurse-submodules"}
	if plan.Repository.Branch != "" {
		args = append(args, "--branch", plan.Repository.Branch)
	}
	args = append(args, "--", plan.Repository.URL, ".")
	progress.emit("Cloning %s", plan.Repository.URL)
	if err := local.git(ctx, parent, plan, plan.Repository.URL, "the repository", args); err != nil {
		// Half a clone would read as an earlier run's work.
		empty(plan.Folder)
		return err
	}
	return nil
}

// git runs git in the plan's folder, one command after another, reaching the
// address's host and nothing else. what names the thing being fetched.
func (local *Local) git(ctx, parent context.Context, plan launchPlan, address, what string, commands ...[]string) error {
	_, err := local.gitSays(ctx, parent, plan, address, what, commands...)
	return err
}

// gitSays is git, and what the last command printed.
func (local *Local) gitSays(ctx, parent context.Context, plan launchPlan, address, what string, commands ...[]string) (said string, failure error) {
	target, err := url.Parse(address)
	if err != nil {
		return "", failf(CodeRefused, "the repository's address is not valid")
	}
	if err := local.options.Policy.CheckURL(target); err != nil {
		return "", failf(CodeRefused, "the repository cannot be reached: %s", clip(err.Error(), 300))
	}
	git, err := exec.LookPath("git")
	if err != nil {
		return "", failf(CodeUnavailable, "git is not installed where agents run, so %s cannot be fetched", what)
	}
	if git, err = filepath.EvalSymlinks(git); err != nil {
		return "", internal(err)
	}
	egress, err := startEgressProxy(local.options.Policy, local.transport, []string{target.Hostname()}, local.port(egressPort))
	if err != nil {
		return "", internal(err)
	}
	defer egress.Close()
	ctx, cancel := context.WithTimeout(ctx, cloneTimeout)
	defer cancel()

	// Its own program, home and level: git writes the folder even for an agent
	// that may only read it.
	step := plan
	step.Program, step.Permission, step.EgressURL, step.SkillSet = git, PermissionEdit, egress.URL(), skillSet{}
	if step.Home, err = os.MkdirTemp(plan.Temp, "git-"); err != nil {
		return "", internal(err)
	}
	for _, args := range commands {
		run := command{
			Path: git, Dir: plan.Folder,
			Args: append([]string{
				"-c", "protocol.allow=never", "-c", "protocol.https.allow=always", "-c", "core.hooksPath=/dev/null", "-c", "credential.helper=",
			}, args...),
			Env: append(baseEnvironment(step, os.Getenv), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null"),
		}
		local.confine(&run, step, egress.loopback)
		text, status, err := output(ctx, run, maxGitOutput)
		switch {
		case parent.Err() != nil:
			return "", ended(parent, what+" was being fetched")
		case ctx.Err() != nil:
			return "", failf(CodeTimeout, "%s was not fetched within the time limit", what)
		case err != nil || status.Failure != "":
			local.options.Log.Error("git could not be run", "error", err, "failure", status.Failure)
			return "", failf(CodeUnavailable, "git could not be started where agents run")
		case status.Code != 0 || status.Signal != "":
			return "", failf(CodeRefused, "%s could not be fetched%s", what, saying(strings.ReplaceAll(text, egress.token, "")))
		}
		said = text
	}
	return said, nil
}

// empty deletes what is in a directory and keeps the directory.
func empty(directory string) {
	entries, _ := os.ReadDir(directory)
	for _, entry := range entries {
		_ = removeTree(filepath.Join(directory, entry.Name()))
	}
}

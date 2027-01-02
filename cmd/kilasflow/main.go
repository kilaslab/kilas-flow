// Command kilasflow runs the embeddable workflow automation engine: REST API,
// webhook server, and the editor SPA, from a single binary.
package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/kilaslab/kilas-flow/internal/activation"
	"github.com/kilaslab/kilas-flow/internal/agentmcp"
	"github.com/kilaslab/kilas-flow/internal/ai"
	"github.com/kilaslab/kilas-flow/internal/api"
	"github.com/kilaslab/kilas-flow/internal/api/handlers"
	"github.com/kilaslab/kilas-flow/internal/api/middleware"
	"github.com/kilaslab/kilas-flow/internal/auth"
	"github.com/kilaslab/kilas-flow/internal/binary"
	"github.com/kilaslab/kilas-flow/internal/chatfiles"
	"github.com/kilaslab/kilas-flow/internal/cli"
	"github.com/kilaslab/kilas-flow/internal/codingagent"
	"github.com/kilaslab/kilas-flow/internal/config"
	"github.com/kilaslab/kilas-flow/internal/consumer"
	"github.com/kilaslab/kilas-flow/internal/credentials"
	"github.com/kilaslab/kilas-flow/internal/database"
	"github.com/kilaslab/kilas-flow/internal/datastore"
	"github.com/kilaslab/kilas-flow/internal/embed"
	"github.com/kilaslab/kilas-flow/internal/endpointaddr"
	"github.com/kilaslab/kilas-flow/internal/endpointdocs"
	"github.com/kilaslab/kilas-flow/internal/endpointlog"
	"github.com/kilaslab/kilas-flow/internal/endpoints"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/events"
	"github.com/kilaslab/kilas-flow/internal/eventstream"
	"github.com/kilaslab/kilas-flow/internal/expression"
	"github.com/kilaslab/kilas-flow/internal/freshcache"
	"github.com/kilaslab/kilas-flow/internal/hostevents"
	"github.com/kilaslab/kilas-flow/internal/idempotency"
	"github.com/kilaslab/kilas-flow/internal/jsrun"
	"github.com/kilaslab/kilas-flow/internal/jsworker"
	"github.com/kilaslab/kilas-flow/internal/loadoptions"
	"github.com/kilaslab/kilas-flow/internal/mcpoauth"
	"github.com/kilaslab/kilas-flow/internal/metrics"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/nodepack"
	"github.com/kilaslab/kilas-flow/internal/outbound"
	"github.com/kilaslab/kilas-flow/internal/poller"
	"github.com/kilaslab/kilas-flow/internal/ratelimit"
	"github.com/kilaslab/kilas-flow/internal/redisclient"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/routing"
	"github.com/kilaslab/kilas-flow/internal/runcode"
	"github.com/kilaslab/kilas-flow/internal/runmemory"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
	"github.com/kilaslab/kilas-flow/internal/scheduler"
	"github.com/kilaslab/kilas-flow/internal/signin"
	"github.com/kilaslab/kilas-flow/internal/sqlnode"
	"github.com/kilaslab/kilas-flow/internal/tenantlimits"
	"github.com/kilaslab/kilas-flow/internal/tenantpurge"
	"github.com/kilaslab/kilas-flow/internal/tenantsettings"
	"github.com/kilaslab/kilas-flow/internal/tools"
	"github.com/kilaslab/kilas-flow/internal/updates"
	"github.com/kilaslab/kilas-flow/internal/wasmpack"
	"github.com/kilaslab/kilas-flow/internal/webhook"
	"github.com/kilaslab/kilas-flow/nodes"
	"github.com/kilaslab/kilas-flow/packs/telegram"
	"github.com/kilaslab/kilas-flow/packs/waha"
)

// version is overridden at build time with -ldflags "-X main.version=...".
var version = "0.1.0-dev"

func main() {
	// A JavaScript worker is this binary started again by the server's pool,
	// with its own marker in an environment that holds nothing else. It reads
	// no flags and no configuration, and serves jobs on stdin until the
	// server closes it.
	if jsworker.IsWorker() {
		os.Exit(jsworker.Serve(os.Stdin, os.Stdout))
	}

	// So is the process that holds a coding agent, and the one that confines
	// itself and becomes it.
	if code, handled := codingagent.ServeRole(); handled {
		os.Exit(code)
	}

	// `kilasflow` with no subcommand, or with only flags, still serves: the
	// container entrypoint and every Compose file depend on it. CLI verbs never
	// parse the server's flags; when the CLI does not claim the invocation it
	// returns handled=false and run() takes over.
	args := os.Args[1:]
	if len(args) > 0 && args[0] == agentRunnerVerb {
		if err := runAgentRunner(args[1:]); err != nil {
			reportFatal(err)
			os.Exit(1)
		}
		return
	}
	if code, handled := cli.Run(cli.Env{Args: args, Stdin: os.Stdin, Stdout: os.Stdout, Stderr: os.Stderr, Getenv: os.Getenv, TTY: cli.IsTTY(os.Stdout), Version: version}); handled {
		os.Exit(code)
	}

	// The hand-back does not consume the word it hands back on: `serve` is
	// still sitting in argv, and run() refuses a leftover positional, so the
	// explicit spelling of "serve" would print the server's usage and exit 1.
	// The CLI owns the verb's spelling; this drops it so both spellings reach
	// the server's flag parsing with the same arguments.
	if err := run(cli.ServerArgs(args)); err != nil {
		reportFatal(err)
		os.Exit(1)
	}
}

// reportFatal prints the reason this process is exiting.
//
// The format comes from KILASFLOW_LOG_FORMAT alone rather than from the loaded
// configuration, because the configuration file is often exactly what failed to
// load. It matters for the same reason: the Docker image defaults to JSON, so a
// boot failure in a crash loop printed as plain text is the one line a log
// shipper cannot parse — and that is the line an operator needs.
func reportFatal(err error) {
	if strings.EqualFold(strings.TrimSpace(os.Getenv("KILASFLOW_LOG_FORMAT")), "json") {
		slog.New(slog.NewJSONHandler(os.Stderr, nil)).
			Error("kilasflow exited", "error", err.Error())
		return
	}
	fmt.Fprintf(os.Stderr, "kilasflow: %v\n", err)
}

// serverUsage is what -help prints. The flags belong to the server; the
// commands of the same binary have a help of their own, which nobody finds who
// is not told of it.
func serverUsage(flags *flag.FlagSet) {
	_, _ = fmt.Fprint(flags.Output(), "kilasflow [flags] starts the server.\n"+
		"kilasflow help lists the commands that work with a running one.\n\nFlags of the server:\n")
	flags.PrintDefaults()
}

// run wires the application from constructors, so every dependency is explicit
// and there is no global service locator to unpick later.
//
// args are the server's own arguments, with the explicit `serve` verb already
// removed by ServerArgs; they are parsed here rather than read from os.Args
// because the word that selected this path is not a flag the server defines.
func run(args []string) error {
	configPath := flag.String("config", "config.yaml", "path to the configuration file")
	showVersion := flag.Bool("version", false, "print the version and exit")
	workerIDOverride := flag.String("worker-id", "", "worker identity recorded in lease_owner (default: host-qualified and unique per process)")
	roleOverride := flag.String("role", "", "process role: api, worker, or both (default both)")
	reseal := flag.Bool("reseal-credentials", false,
		"seal every stored credential and webhook lifecycle state again under the primary encryption key, then exit (see the key rotation guide)")
	createOwner := flag.String("create-owner", "",
		"create the owner account with this email address, for a server without a browser, then exit; the password is read from standard input")
	resetPassword := flag.String("reset-password", "",
		"give the account with this email address a new password, read from standard input, then exit; it signs that account out everywhere")
	backups := backupFlags(flag.CommandLine)
	flag.Usage = func() { serverUsage(flag.CommandLine) }
	_ = flag.CommandLine.Parse(args)

	// A leftover argument is a mistake, and answering it by starting a server is
	// the worst possible way to report one: `kilasflow version` used to boot a
	// full instance on the default port, against ./data, from whatever directory
	// the operator happened to be in. Refusing is the only safe reading of an
	// argument this binary does not define.
	if flag.NArg() > 0 {
		flag.Usage()
		return fmt.Errorf("unexpected argument %q: this binary takes flags only (see -h)", flag.Arg(0))
	}

	// The path is only required when the operator named it. `config.yaml` is
	// the name the binary looks for by default, and its absence is how a
	// deployment that is configured entirely from the environment starts; a
	// path somebody typed, on the other hand, is either there or a mistake
	// worth stopping for. Telling the two apart is what flag.Visit is for.
	configNamed := false
	var emptyAddress error
	flag.Visit(func(visited *flag.Flag) {
		switch {
		case visited.Name == "config":
			configNamed = true
		// An address that came out empty, from a variable nobody set, must not
		// start a server in place of the command that was asked for.
		case (visited.Name == "create-owner" || visited.Name == "reset-password") && visited.Value.String() == "":
			emptyAddress = fmt.Errorf("-%s needs an email address", visited.Name)
		case backups.isEmpty(visited):
			emptyAddress = fmt.Errorf("-%s needs the name of a file, or - for a stream", visited.Name)
		}
	})
	if emptyAddress != nil {
		return emptyAddress
	}

	if *showVersion {
		fmt.Println(version)
		return nil
	}

	load := config.Load
	if backups.asked() {
		if configNamed {
			load = config.LoadExplicit
		}
		return backups.run(load, *configPath)
	}

	installBootLogger(os.Stdout)
	if configNamed {
		load = config.LoadExplicit
	}
	cfg, err := load(*configPath)
	if err != nil {
		return err
	}

	role, err := parseProcessRole(*roleOverride)
	if err != nil {
		return err
	}
	if err := validateRoleForDriver(role, cfg.Database.Driver); err != nil {
		return err
	}
	if err := validateRuns(role, cfg.Execution.MaxConcurrent); err != nil {
		return err
	}

	log := newLogger(cfg.Log)
	log.Info("starting kilasflow", "version", version, "role", string(role), "config", *configPath, "config_named", configNamed)
	if limit := limitMemory(os.DirFS("/sys/fs/cgroup")); limit > 0 {
		log.Info("the heap is held to the container's memory", "limitMiB", limit>>20)
	}
	fitContainer(&cfg, containerMemory(os.DirFS("/sys/fs/cgroup")), log)
	if expression.SetMemory(cfg.Execution.ExpressionMemoryMB) {
		log.Warn("a few large expressions at once can fill this server's memory: execution.expression_memory_mb is more than an eighth of it",
			"key", "execution.expression_memory_mb", "expressionMiB", cfg.Execution.ExpressionMemoryMB)
	}

	// Binary storage is on by default, so this only fires when an operator
	// turned it off. It fires because the symptom otherwise appears much later
	// and somewhere else: a downloaded file is decoded as text and the node
	// reports success, which reads as the remote service sending nonsense
	// rather than as this server having nowhere to put a payload.
	if strings.TrimSpace(cfg.Binary.Root) == "" {
		log.Warn("binary storage is disabled (binary.root is empty): file downloads, Telegram media, and attachments will fail or be decoded as text",
			"key", "binary.root", "env", "KILASFLOW_BINARY_ROOT")
	}
	// Said once, because it changes what a workflow can do on this machine.
	if root := strings.TrimSpace(cfg.Files.Root); root != "" {
		log.Info("the Read/Write Files from Disk node is on: each tenant reads and writes files in its own folder under files.root",
			"files.root", root)
	}

	// Cancelled on SIGINT/SIGTERM, which unwinds the server and the database.
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	db, err := openDatabase(ctx, cfg, log)
	if err != nil {
		return err
	}
	var configurationChanges freshcache.Changes
	if err := repository.WatchConfiguration(db.DB, configurationChanges.Changed); err != nil {
		return fmt.Errorf("watch the configuration: %w", err)
	}
	defer func() {
		if err := db.Close(); err != nil {
			log.Error("closing database", "error", err)
		}
	}()
	if cfg.Database.CopyBeforeUpgrade {
		copyBeforeUpgrade(ctx, cfg.Database, db, log)
	}
	if err := database.Migrate(db, log); err != nil {
		return err
	}
	// Maintenance passes, not servers: they need the schema and the keys and
	// nothing else, so they run before anything starts listening or polling.
	switch {
	case *reseal:
		return resealCredentials(ctx, cfg, db, log)
	case *createOwner != "":
		return createOwnerAccount(ctx, cfg.Auth, repository.NewAuthStore(db.DB), *createOwner, os.Stdin, os.Stdout)
	case *resetPassword != "":
		return resetAccountPassword(ctx, repository.NewAuthStore(db.DB), *resetPassword, os.Stdin, os.Stdout)
	}
	warnAboutTheClock(ctx, db, log)
	// The row store behind data tables and the datastore node. Built here
	// because this is the only place holding the database handle and the
	// table prefix together; the API, the node executors and the option
	// loaders all receive the same engine. A bad prefix refuses the boot
	// rather than serving half-named tables.
	datastoreEngine, err := datastore.NewEngine(db, cfg.Database.TablePrefix)
	if err != nil {
		return err
	}
	// The operator's datastore bounds ride into the engine here, beside the
	// prefix: Validate already refused anything non-positive, so this cannot
	// fail on a configuration Load accepted.
	if err := datastoreEngine.SetLimits(datastore.Limits{
		MaxDatastoresPerTenant: cfg.Datastore.MaxDatastoresPerTenant,
		MaxColumnsPerDatastore: cfg.Datastore.MaxColumnsPerDatastore,
		MaxRowsPerDatastore:    cfg.Datastore.MaxRowsPerDatastore,
		MaxValueBytes:          cfg.Datastore.MaxValueBytes,
	}); err != nil {
		return err
	}
	// The datastores this engine serves are migrated before the listener
	// opens: a datastore this build cannot serve refuses boot the way a
	// failed schema migration does, and the resume tick behind the pass
	// clears a straggler an older peer creates during a rolling upgrade.
	if err := bootDatastoreFleet(ctx, datastoreEngine, log); err != nil {
		return err
	}
	nodeRegistry := node.NewRegistry()
	if err := nodes.RegisterAll(nodeRegistry); err != nil {
		return fmt.Errorf("register built-in nodes: %w", err)
	}

	// The vector store lives in the installation's own database: the same
	// database the guard below refuses to workflow credentials. SQLite carries
	// an exact-scan store sized for the default install; PostgreSQL uses
	// pgvector. Absence only costs vector runs — every other node validates
	// and executes unchanged — so a missing extension warns rather than
	// refusing to boot.
	vectorReason := nodes.VectorUnavailableReason(cfg.Database.Driver)
	var vectorStore nodes.VectorStore = nodes.NewDisabledVectorStore(vectorReason)
	switch cfg.Database.Driver {
	case "sqlite":
		if sqldb, err := db.DB.DB(); err != nil {
			log.Warn("vector store unavailable", "reason", err)
			vectorReason = err.Error()
			vectorStore = nodes.NewDisabledVectorStore(vectorReason)
		} else {
			vectorStore = nodes.NewSQLiteVectorStore(sqldb, cfg.Database.TablePrefix)
		}
	case "postgres":
		if sqldb, err := db.DB.DB(); err != nil {
			log.Warn("vector store unavailable", "reason", err)
		} else if err := nodes.ProbeVectorExtension(ctx, sqldb); err != nil {
			log.Warn("vector store unavailable", "reason", err)
			vectorReason = err.Error()
			vectorStore = nodes.NewDisabledVectorStore(vectorReason)
		} else {
			vectorReason = ""
			vectorStore = nodes.NewPostgresVectorStore(sqldb, cfg.Database.TablePrefix)
		}
	}
	if err := nodes.RegisterVectorNodes(nodeRegistry, vectorReason); err != nil {
		return fmt.Errorf("register vector nodes: %w", err)
	}
	executorRegistry := engine.NewRegistry()
	// Built once, before anything that needs it, so a DSN the guard cannot
	// resolve stops the boot rather than reaching three call sites that would
	// each have to decide what to do about it.
	sqlGuard, err := databaseGuard(cfg.Database)
	if err != nil {
		return err
	}
	// One process egress policy for HTTP and SQL alike: the same outbound
	// section that governs workflow HTTP requests governs database targets,
	// so allow_private_networks: true permits a private database and false
	// refuses it.
	sqlGuard.Policy = outboundPolicy(cfg.Outbound)
	// Where a SQLite credential's file may live. Resolved once here so every
	// call site confines to the same directory whatever the working
	// directory is when a node later runs.
	sqlGuard.SQLite, err = sqliteFiles(cfg.SQL, log)
	if err != nil {
		return err
	}
	// Connections the database nodes keep between runs. Closed when run()
	// returns, after the executions using them have drained.
	sqlGuard.Pool = sqlnode.NewPool(cfg.SQL.PoolConnections, cfg.SQL.PoolIdleTime)
	defer sqlGuard.Pool.Close()
	redisPool := redisclient.NewPool(cfg.SQL.PoolConnections, cfg.SQL.PoolIdleTime)
	defer redisPool.Close()
	// The Go toolchain is not in the distroless image, so a default install
	// cannot compile a Code node. That is reported through the node catalogue,
	// with what the operator must provide, rather than discovered when a
	// workflow runs — see internal/runcode/doc.go.
	codeCompiler := buildCodeCompiler(cfg.Code)
	// The Code node's caches default to memory. A configured directory makes
	// both the compiled artifacts and wazero's translations survive a restart,
	// which matters most on the deployment that cannot compile its way back:
	// with no toolchain, an evicted artifact is gone for good. An unusable
	// directory warns and falls back rather than refusing to boot, because a
	// cache is an optimisation and a broken one must not be an outage.
	codeArtifacts, moduleCache := buildCodeCaches(cfg.Code, log)
	// Workers are killed when run() returns, after the executions using them
	// have drained.
	javaScript, closeJavaScript, err := javaScriptRuntime(cfg.Code, log)
	if err != nil {
		return err
	}
	defer closeJavaScript()
	// Off by default. Where it is on, its runs end with the executions they
	// belong to, which have drained when run() returns.
	agents, err := setupCodingAgents(cfg, *configPath, role, peopleOf(repository.NewAuthStore(db.DB).ListUsers), log)
	if err != nil {
		return err
	}
	defer agents.close()
	// Made further down, after the settings had their chance to create the owner.
	var signIn *signin.Gate
	installations := repository.NewAuthStore(db.DB)
	commands := setupCommands(cfg, func(ctx context.Context) (string, error) { return unowned(ctx, signIn, installations) }, log)
	agentMemory, err := buildAgentMemory(ctx, cfg.AI, role, db, log)
	if err != nil {
		return err
	}
	if err := nodes.RegisterExecutors(executorRegistry, outboundPolicy(cfg.Outbound), sqlGuard,
		ai.NewLoopRuntime(), agentMemory.store, codeCompiler,
		nodes.WithDatabaseCeiling(databaseCeiling(cfg.SQL)), nodes.WithVectorStore(vectorStore),
		nodes.WithDatastoreEngine(datastoreEngine),
		nodes.WithCodeCaches(codeArtifacts, moduleCache),
		nodes.WithNodeCatalog(nodeRegistry),
		nodes.WithFilesRoot(cfg.Files.Root, cfg.Binary.MaxBytes),
		nodes.WithCodingAgents(agents.Runner),
		nodes.WithCommands(commands),
		nodes.WithRedisPool(redisPool),
		javaScript); err != nil {
		return fmt.Errorf("register built-in executors: %w", err)
	}
	// Declarative node packs run on one interpreter rather than shipping Go.
	// The registry is empty until a pack registers into it; the executor is
	// installed regardless so a pack does not also have to install a runtime.
	routes := routing.NewRegistry()
	if err := nodes.RegisterRoutingExecutor(executorRegistry, outboundPolicy(cfg.Outbound), routes, nodeRegistry); err != nil {
		return fmt.Errorf("register the declarative routing executor: %w", err)
	}
	// Edit-time option loading. It reaches a customer's service through the
	// same egress policy an HTTP node uses — the operator's, not the library
	// default, which is what this line said and did not do: a loader ignored
	// allowed_hosts entirely, so a deployment that restricted egress found the
	// restriction applied at run time and not while editing. It also ignored
	// allow_private_networks, so the reverse held too and a deployment that
	// permitted them found its loaders blocked. A loader aimed at a disallowed
	// host now fails the same way — and a pack registers its own internal loaders
	// into it, which is why it is built here rather than at the API.
	optionLoader := loadoptions.NewResolver(outboundPolicy(cfg.Outbound), 30*time.Second)
	// Database introspection, under the same guard the executors receive: a
	// SQLite credential naming KilasFlow's own database is refused at edit time
	// exactly as it is at run time.
	if err := loadoptions.RegisterSQL(optionLoader, sqlGuard); err != nil {
		return fmt.Errorf("register the database option loaders: %w", err)
	}
	// The Google Sheets pickers read Google as the credential, under the same
	// egress policy and the credential's own allowed hosts.
	if err := loadoptions.RegisterGoogleSheets(optionLoader); err != nil {
		return fmt.Errorf("register the Google Sheets option loaders: %w", err)
	}
	if err := loadoptions.RegisterGoogleCalendar(optionLoader); err != nil {
		return fmt.Errorf("register the Google Calendar option loader: %w", err)
	}
	// The Airtable pickers read Airtable's metadata API as the token, under the
	// same checks.
	if err := loadoptions.RegisterAirtable(optionLoader); err != nil {
		return fmt.Errorf("register the Airtable option loaders: %w", err)
	}
	if err := loadoptions.RegisterSupabase(optionLoader); err != nil {
		return fmt.Errorf("register the Supabase option loader: %w", err)
	}
	// Generated node packs. The definitions, their routing and their option
	// loaders are registered together: a pack whose runtime is missing fails
	// here rather than on its first execution.
	// Webhook lifecycle hooks: how a trigger registers itself with the service
	// that will deliver to it.
	webhookLifecycles := webhook.NewLifecycleRegistry()
	// How each trigger type shapes an inbound delivery. KilasFlow's own webhook
	// keeps the envelope it has always produced; a pack-supplied trigger names
	// the shape it wants rather than shipping Go code to build one.
	webhookTriggers := webhook.NewRegistry()
	if err := nodes.RegisterTriggerKinds(webhookTriggers); err != nil {
		return fmt.Errorf("register webhook triggers: %w", err)
	}

	packTriggers := nodepack.NewTriggerRegistry()
	if err := executorRegistry.Register(nodepack.TriggerExecutorID, nodepack.NewTriggerExecutor(packTriggers, outboundPolicy(cfg.Outbound))); err != nil {
		return fmt.Errorf("register the pack trigger executor: %w", err)
	}
	if err := telegram.Register(nodeRegistry, routes, executorRegistry, optionLoader); err != nil {
		return fmt.Errorf("register the Telegram node pack: %w", err)
	}
	if err := waha.Register(waha.Deps{
		Definitions: nodeRegistry, Routes: routes, Triggers: packTriggers,
		Deliveries: webhookTriggers, Lifecycles: webhookLifecycles,
		Executors: executorRegistry, Options: optionLoader,
	}); err != nil {
		return fmt.Errorf("register the WAHA node pack: %w", err)
	}
	// Directory-sourced packs: the no-rebuild install path. Loaded here, at
	// composition before the registry is shared, through the same Decode →
	// Load → Register path as the embedded packs above. An empty or absent
	// directory is silent; any pack failure refuses the boot, naming the pack
	// and the reason rather than serving a half-registered catalogue.
	// Module packs are the third kind: a wasip1 module beside its manifest,
	// audited before it is reachable. The registry holds what the loader
	// approves, and the executor that runs them is installed here rather than
	// by the pack, so a pack cannot name its own binding. The translation cache
	// is the one the Code node already uses, so a module is translated once per
	// process rather than once per run.
	modulePacks := wasmpack.NewRegistry(moduleCache)
	if err := executorRegistry.Register(wasmpack.ExecutorID,
		wasmpack.NewExecutor(modulePacks, nodeRegistry, wasmpack.HostDeps{
			Policy:  outboundPolicy(cfg.Outbound),
			Modules: moduleCache,
		})); err != nil {
		return fmt.Errorf("register the module pack executor: %w", err)
	}
	warnInterruptedPackReplaces(log, cfg.Packs.Dir)
	if err := nodepack.LoadDir(nodepack.DirDeps{
		Definitions: nodeRegistry, Routes: routes, Triggers: packTriggers,
		Deliveries: webhookTriggers, Lifecycles: webhookLifecycles,
		Executors: executorRegistry, Options: optionLoader,
		Modules: modulePacks, Context: ctx,
		// A directory pack's credentialTypes extend the global catalogue
		// here, once, before anything reads credentials.Default(); the
		// sidecar below extends it next, and nothing does afterwards.
		Credentials: credentials.Default(),
	}, cfg.Packs.Dir); err != nil {
		return fmt.Errorf("load directory node packs: %w", err)
	}
	// Every pack has registered its routing: a native operation (one the
	// server's own Go runs) with no handler installed refuses the boot here,
	// naming it, rather than failing each run of a workflow that uses it.
	if err := nodes.CheckRoutingNatives(executorRegistry); err != nil {
		return fmt.Errorf("check the node packs' native operations: %w", err)
	}
	// The agent-tool forms of pack nodes (Telegram's), after every pack and
	// before packs.visible_to, so each form is registered with its base's
	// scope and follows any override applied to the base below.
	if err := nodes.RegisterPackToolForms(nodeRegistry); err != nil {
		return fmt.Errorf("register the pack nodes' tool forms: %w", err)
	}

	// packs.visible_to: the operator's override of what each pack's manifest
	// declared. It stays AFTER the last node registration — this block belongs
	// after every embedded and directory pack, and after anything a future
	// loader registers — because an override naming a type that is not
	// registered refuses the boot, so a scope applied too early would refuse a
	// boot that is about to become valid.
	//
	// Every process role is given the same value from the same configuration.
	// The API hides an invisible node, but the worker is the authority: a worker
	// started without this key would accept and run what the API refused.
	grants, err := cfg.Packs.VisibilityGrants()
	if err != nil {
		return err
	}
	if err := nodeRegistry.ApplyVisibility(grants); err != nil {
		return fmt.Errorf("apply packs.visible_to: %w", err)
	}
	// The tenant list, not only a count: a mistyped tenant ID is the one
	// mistake in this block that is otherwise invisible from the inside, and
	// this line is where an operator notices it.
	scopes := nodeRegistry.Scopes()
	scopedTypes := make([]string, 0, len(scopes))
	for nodeType := range scopes {
		scopedTypes = append(scopedTypes, nodeType)
	}
	sort.Strings(scopedTypes)
	for _, nodeType := range scopedTypes {
		log.Info("node type is scoped to tenants", "type", nodeType, "tenants", scopes[nodeType])
	}

	// nodes.allow and nodes.deny: which built-ins a tenant may use. The
	// built-in counterpart of packs.visible_to, applied here for the same
	// reason: it refuses a type that is not registered, so it belongs after
	// every registration above, and every process role gets the same value
	// because the worker is the authority at claim. A tenant's own lists
	// (the "nodes" settings section) are attached below, once the tenant
	// settings cache exists.
	nodeRules, err := cfg.Nodes.AvailabilityRules()
	if err != nil {
		return err
	}
	if err := nodeRegistry.ApplyAvailability(nodeRules); err != nil {
		return fmt.Errorf("apply nodes.allow, nodes.deny and nodes.grant: %w", err)
	}
	// Whose the built-ins that reach this machine are.
	if err := nodeRegistry.SetHome(homeTenant(cfg.Auth)); err != nil {
		return fmt.Errorf("auth.bootstrap_tenant: %w", err)
	}
	// The entries as written, so a mistyped tenant ID, the one mistake the
	// registry cannot catch, is visible to the operator here.
	allowedEntries, deniedEntries, grantedEntries := nodeRegistry.AvailabilityRulesApplied()
	if len(allowedEntries) > 0 {
		log.Info("built-in node types are limited by an allow list", "entries", allowedEntries)
	}
	if len(deniedEntries) > 0 {
		log.Info("built-in node types are denied", "entries", deniedEntries)
	}
	if len(grantedEntries) > 0 {
		log.Warn("tenants are granted node types that are otherwise only in the server's own workspace", "entries", grantedEntries)
	}

	// The JavaScript sidecar is opt-in and off by default. It is loaded here,
	// before the registry is shared and before anything reads
	// credentials.Default(), because a community package's credential types
	// register into that global catalogue. A declined sidecar returns nil and
	// changes nothing: no Node process, no runtime directory, no node on PATH.
	sidecarRuntime, err := setupSidecar(ctx, cfg.Sidecar, sidecarDeps{
		Definitions: nodeRegistry,
		Executors:   executorRegistry,
		Credentials: credentials.Default(),
		Policy:      outboundPolicy(cfg.Outbound),
		Log:         log,
	})
	if err != nil {
		return err
	}
	// After the sidecar, whose packages declare credential types too: what a
	// pack names is judged against all there is.
	warnBrokenPackReferences(log, cfg.Packs.Dir)
	if sidecarRuntime != nil {
		// Children die after the workers have drained: this defer runs when
		// run() returns, after runtime.Drain below.
		defer sidecarRuntime.Close()
	}

	// What this deployment cannot run, for the node catalogue to stamp on the
	// way out. The sidecar report is appended only when it was booted, so a
	// declined sidecar leaves the Code-node answer exactly as it was.
	availability := mergeAvailability(nodeAvailability(codeCompiler), javaScriptAvailability(cfg.Code), agents.report, commandAvailability(commands))
	if sidecarRuntime != nil {
		availability = mergeAvailability(availability, sidecarRuntime.Availability)
	}

	// Credentials are optional at boot: an install with no key still runs
	// workflows, and only credential operations report that it is unconfigured.
	// Failing startup instead would make the key mandatory for every user.
	// That holds only when no manager is configured: a manager that is named
	// but unreachable refuses startup, because a transient network error
	// silently disabling every credential is worse than not starting.
	var oauthSigningKey, derivedSessionKey []byte
	var credentialStore *repository.GORMCredentialStore
	var credentialCipher *credentials.Cipher
	keys, keyErr := loadCredentialKeys(ctx, cfg, log)
	switch {
	case errors.Is(keyErr, credentials.ErrNoKey):
		log.Warn("credential encryption key is not set; credential storage is disabled",
			"variable", cfg.Security.EncryptionKeyEnv)
		credentialStore = repository.NewCredentialStore(db.DB, nil)
	case keyErr != nil:
		return fmt.Errorf("credential encryption key: %w", keyErr)
	default:
		oauthSigningKey, derivedSessionKey = keys.oauthState, keys.sessions
		credentialStore = repository.NewCredentialStore(db.DB, keys.cipher)
		credentialCipher = keys.cipher
		warnOtherKey(ctx, cfg, credentialStore, log)
	}
	oauthHTTP := safehttp.NewClient(outboundPolicy(cfg.Outbound))
	credentialsRepo := repository.NewRefreshingCredentialStore(
		credentialStore, oauthHTTP, "",
		cfg.Google.ClientID, strings.TrimSpace(os.Getenv(cfg.Google.ClientSecretEnv)),
		// A generic OAuth2 credential names its own token endpoint, so it
		// passes the same pre-flight check a node's request does.
		repository.WithTokenURLPolicy(outboundPolicy(cfg.Outbound)),
		// And a refresh token is spent under a lease every replica sees, so
		// two of them never send one a rotating provider retires on use.
		repository.WithRenewalLease(repository.NewIdempotencyStore(db.DB)),
	)

	// Embedding is opt-in: with no signing key the endpoints report that
	// clearly and the middleware refuses every token, rather than the editor
	// silently being frameable.
	var embedIssuer *embed.Issuer
	if embedKey, err := signingKeyFromEnvironment(cfg.Embed.SigningKeyEnv, log); err == nil {
		issuer, issuerErr := newEmbedIssuer(embedKey, cfg)
		if issuerErr != nil {
			return fmt.Errorf("configure embed sessions: %w", issuerErr)
		}
		embedIssuer = issuer
	} else if !errors.Is(err, credentials.ErrNoKey) {
		return fmt.Errorf("embed signing key: %w", err)
	} else {
		log.Warn("embed signing key is not set; embedded editor sessions are disabled",
			"variable", cfg.Embed.SigningKeyEnv)
	}

	// Whether this server asks for a sign-in is asked of signIn wherever it
	// matters, and never of the configuration: with auth.enabled on auto it
	// changes while the server runs, when the owner account is created.
	authStore := repository.NewAuthStore(db.DB)
	sessionKey, err := sessionSigningKey(ctx, cfg.Auth, derivedSessionKey, authStore, log)
	if err != nil {
		return fmt.Errorf("auth signing key: %w", err)
	}
	authIssuer, err := auth.NewIssuer(sessionKey, cfg.Auth.SessionTTL, nil)
	if err != nil {
		return fmt.Errorf("configure authentication: %w", err)
	}
	if err := bootstrapIdentity(ctx, cfg.Auth, authStore, log); err != nil {
		return err
	}
	signIn = signin.New(cfg.Auth.Enabled, authStore)
	if role.runsAPI() {
		if err := announceSignIn(ctx, cfg, signIn, authStore, os.Stdout, log); err != nil {
			return err
		}
	}
	announceCommands(ctx, cfg, signIn, commands, log)

	executions := repository.NewExecutionStore(db.DB)
	room := newRoomKeeper(ctx, cfg, signIn.NewDefaults, db.DB, executions, log)
	// Request idempotency over the same database. The keys are durable rather
	// than an in-process map, so a retry that lands on another replica still
	// replays the first outcome.
	idempotencyService, err := idempotency.NewService(repository.NewIdempotencyStore(db.DB), idempotency.Options{
		Retention: cfg.Idempotency.Retention,
		Log:       log,
	})
	if err != nil {
		return fmt.Errorf("configure idempotency: %w", err)
	}
	endpointAnswers := repository.NewEndpointAnswerStore(db.DB)
	scheduleTriggers := repository.ScheduleExtractor(readingTexts(nodeRegistry, scheduler.DefaultTimezone(scheduler.Extract(nodes.ScheduleType), cfg.Execution.DefaultTimezone)))
	// Injecting the extractor keeps node-type knowledge out of persistence
	// while still letting webhook bindings be synced inside the activation
	// transaction.
	workflows := repository.NewWorkflowStore(db.DB).
		WithWebhooks(readingTexts(nodeRegistry, webhook.Extract(nodeRegistry, nodes.WebhookPath))).
		// Activation refuses a document whose Execute Sub-workflow or Workflow
		// Tool node calls a workflow that is not active. Read at activation
		// rather than at run time on purpose: a call resolves its target when
		// it runs, so the alternative is publishing a workflow that fails
		// halfway through, after its earlier nodes have already done their work.
		WithSubworkflows(nodes.SubworkflowCalls).
		WithSchedules(scheduleTriggers, scheduler.Next).
		WithPolls(readingTexts(nodeRegistry, nodes.ExtractPollsIn(cfg.Execution.DefaultTimezone))).
		// Host-event subscriptions, the same in-activation-transaction sync
		// the other trigger families hold, so an active workflow is reachable
		// by published event the moment it goes live.
		WithHostEvents(readingTexts(nodeRegistry, hostevents.Extract(nodeRegistry))).
		// The tools a workflow publishes to the host's own agent, likewise.
		WithTools(readingTexts(nodeRegistry, nodes.ExtractTools)).
		WithRetention(repository.RetentionPolicy{
			MaxAge:      cfg.History.Retention,
			MaxVersions: cfg.History.MaxVersions,
		})

	// Tenant notifications. A tenant names its endpoint in the notifications
	// section of its settings, and the event is written to the outbox in the
	// same transaction as the change it reports, so a committed failure always
	// has its notification. Without a signing key nothing is written: an event
	// that could only ever be sent unsigned is not queued.
	notificationsKey := notificationsSigningKey(cfg.Notifications, log)
	outbox := repository.NewOutboxStore(db.DB)
	if len(notificationsKey) > 0 {
		executions.WithOutbox(outbound.Router())
		workflows.WithOutbox(outbound.Router())
	}

	// The Execute Sub-workflow node's list mode. Registered here because this
	// is the only place that has both the loader registry and the workflow
	// store; the node names the loader and never reaches storage itself.
	if err := optionLoader.RegisterInternal(nodes.WorkflowListLoader, loadoptions.Workflows(
		func(ctx context.Context, tenant repository.TenantScope) ([]loadoptions.WorkflowOption, error) {
			// The summaries listing, not the dashboard's page of them: a
			// picker offers the tenant's workflows and has no cursor to
			// continue from, so it asks for the largest page the store will
			// serve rather than the default.
			page, err := workflows.ListSummaries(ctx, tenant, repository.WorkflowFilter{Limit: repository.MaxWorkflowPageSize})
			if err != nil {
				return nil, err
			}
			listed := make([]loadoptions.WorkflowOption, 0, len(page.Workflows))
			for _, candidate := range page.Workflows {
				listed = append(listed, loadoptions.WorkflowOption{
					ID: candidate.ID, Name: candidate.Name, Active: candidate.Active,
				})
			}
			return listed, nil
		})); err != nil {
		return fmt.Errorf("register the workflow option loader: %w", err)
	}
	// The Host Event trigger's picker: the event types the packs this server
	// carries declare, offered per tenant. Registered here for the same reason
	// as the workflow list — this is the only place holding both the loader
	// registry and the node registry the catalogues live in.
	if err := optionLoader.RegisterInternal(nodes.HostEventEventsLoader, loadoptions.HostEvents(nodeRegistry)); err != nil {
		return fmt.Errorf("register the host events option loader: %w", err)
	}
	// The HTTP Request node's "Credential Type" picker under
	// `authentication: predefinedCredentialType`: every stored type the node
	// can sign a request with, read at request time so a pack's types count.
	// It lists types, never credentials, so it needs no tenant data.
	if err := optionLoader.RegisterInternal(nodes.HTTPCredentialTypesLoader, func(context.Context, loadoptions.Scope) (loadoptions.Result, error) {
		offered := nodes.HTTPCredentialTypeOptions()
		options := make([]loadoptions.Option, 0, len(offered))
		for _, option := range offered {
			options = append(options, loadoptions.Option{Label: option.Label, Value: fmt.Sprint(option.Value)})
		}
		return loadoptions.Result{Options: options}, nil
	}); err != nil {
		return fmt.Errorf("register the HTTP credential types option loader: %w", err)
	}
	// The Workflow Tool's inputs mapper. It reads the target's active revision,
	// the one a tool call runs, so the form never lists a field the model would
	// not be offered; the parsing is nodes.DeclaredWorkflowInputs, the same
	// code the tool offers its schema from.
	if err := optionLoader.RegisterSchema(nodes.WorkflowInputsLoader, loadoptions.WorkflowInputs(
		func(ctx context.Context, tenant repository.TenantScope, workflowID string) ([]loadoptions.WorkflowInputField, bool, error) {
			document, err := executions.ActiveDocument(ctx, tenant, workflowID)
			if err != nil {
				return nil, false, err
			}
			trigger, found := nodes.SubworkflowTriggerOf(document)
			if !found {
				return nil, false, nil
			}
			declared, defines := nodes.DeclaredWorkflowInputs(trigger)
			fields := make([]loadoptions.WorkflowInputField, 0, len(declared))
			for _, input := range declared {
				fields = append(fields, loadoptions.WorkflowInputField{Name: input.Name, Type: input.Type})
			}
			return fields, defines, nil
		})); err != nil {
		return fmt.Errorf("register the workflow inputs schema loader: %w", err)
	}
	// The data-table locator's From-list mode and the column mapper's schema.
	// Registered here because this is the only place holding the loader
	// registry and the row store together; the node names the loaders and
	// never reaches storage itself.
	if err := loadoptions.RegisterDatastores(optionLoader, datastoreEngine); err != nil {
		return fmt.Errorf("register the data table loaders: %w", err)
	}
	schedules := repository.NewScheduleStore(db.DB).WithTriggers(scheduleTriggers, scheduler.Next)
	variables := repository.NewVariableStore(db.DB)
	memory := containerMemory(os.DirFS("/sys/fs/cgroup"))
	runmemory.Container(memory)
	if roomy := runmemory.CollectLess(machineMemory(os.DirFS("/proc"))); roomy > 0 {
		log.Debug("the heap may take more memory than it needs", "mebibytes", roomy>>20)
	}
	history := liveHistory(memory)
	eventBroker := events.NewBroker(events.BrokerOptions{FinishedBytes: history, QuietBytes: history})
	// What Send Event nodes publish, and the connections that listen.
	eventStreams := eventstream.NewHub()
	eventStreams.Limit(cfg.Webhook.MaxStreamsPerTenant, cfg.Webhook.MaxStreams)
	// Binary payloads live on a filesystem root, never in the database. An
	// unset root leaves the store nil, and a node that needs one then fails
	// with a message saying so rather than silently dropping an attachment.
	var binaries binary.Store
	if strings.TrimSpace(cfg.Binary.Root) != "" {
		fileStore, err := binary.NewFileStore(cfg.Binary.Root, cfg.Binary.MaxBytes)
		if err != nil {
			return fmt.Errorf("configure binary storage: %w", err)
		}
		if memory > 0 && memory < settledBelow {
			fileStore.Settle()
		}
		binaries = fileStore
		// Data table file columns keep their bytes in the same store, under
		// a directory no execution can name. A file is bounded by both
		// datastore.max_file_bytes and binary.max_bytes.
		fileLimit := min(cfg.Datastore.MaxFileBytes, cfg.Binary.MaxBytes)
		datastoreEngine.SetFileStorage(fileStore, fileLimit, func(err error) {
			log.Warn("a data table file outlived its cell; it is removed with its table or tenant", "error", err)
		})
	}
	// Cross-process fan-out rides the same PostgreSQL the queue does: every
	// worker publishes its events' identifiers, every API process
	// republishes them into its own broker for live browsers, and every
	// holder listens for cancellation interrupts. Pooled and post-commit —
	// the row was already written, so a delivery failure is logged by the
	// service and never fails the run. SQLite keeps the single-process
	// path: no LISTEN/NOTIFY, no second process (see validateRoleForDriver).
	var relaySend func(channel string, payloads []string) error
	if cfg.Database.Driver == "postgres" {
		relaySend = repository.Notifier(db.DB)
	}
	// The observability registry, built before the runtime so the engine and
	// the webhook boundary report into it from their first moment. Nil when
	// the endpoint is off: nothing collects, nothing changes, and the helper
	// that hands it to a dependency keeps a nil registry out of the interface
	// (a typed nil inside a non-nil interface is not nil, and the dependency
	// would dereference it on the first report).
	// The per-tenant rate limiter, shared by every ingress a tenant can
	// drive: webhook deliveries, the run API and the events API. The store is
	// the deployment's choice — in-memory for one process, the database when
	// several sit behind a load balancer and must share one allowance.
	var rateLimitStore ratelimit.Store
	if cfg.RateLimit.Store == "database" {
		rateLimitStore = ratelimit.NewGORMStore(db.DB)
	} else {
		rateLimitStore = ratelimit.NewMemoryStore()
	}
	// Per-tenant settings: each consumer registers its section, and the
	// cache is what hot paths read them through. The rate limiter is the
	// first reader — a tenant's rateLimit section replaces the defaults below.
	tenantSettingsRegistry := tenantsettings.NewRegistry()
	if err := ratelimit.RegisterSettings(tenantSettingsRegistry); err != nil {
		return err
	}
	// The "nodes" section is the tenant API's half of nodes.allow and
	// nodes.deny: a tenant's own lists, added to the deployment's. The node
	// registry reads them through the same cache, so the catalogue, the
	// compiler and the worker's claim all see a PATCH within the cache TTL.
	if err := nodeRegistry.RegisterSettings(tenantSettingsRegistry); err != nil {
		return err
	}
	// The "notifications" section: the endpoint a tenant's events go to and
	// which events it hears. The outbox router reads it from the settings the
	// state change's own transaction read, never through this cache.
	if err := outbound.RegisterSettings(tenantSettingsRegistry); err != nil {
		return err
	}
	// The "limits" section: the tenant's plan quotas. The repository enforces
	// them inside the activating and claiming transactions, reading the
	// stored section there rather than through this cache, so a quota holds
	// across every process the moment the PATCH commits.
	if err := tenantlimits.RegisterSettings(tenantSettingsRegistry); err != nil {
		return err
	}
	// endpoints: whether a tenant publishes its API reference.
	if err := endpointdocs.RegisterSettings(tenantSettingsRegistry); err != nil {
		return err
	}
	tenantSettings := tenantsettings.NewCache(tenantSettingsRegistry, authStore)
	nodeRegistry.SetTenantAvailabilitySource(node.SettingsAvailability{Cache: tenantSettings})
	// The API host serves the server's own workspace, the one a fresh
	// installation makes and the one every caller works in without sign-in.
	// Each workspace may also name a host of its own, read with every request
	// that may be sent to one and kept a moment; a change this process makes
	// is seen by its next request.
	var workspaceHosts *endpointaddr.Hosts
	if cfg.Endpoints.WorkspaceHosts {
		workspaceHosts = endpointaddr.NewHosts(workflows, hostExempt(cfg), &configurationChanges)
	}
	endpointAddress := endpointaddr.New(cfg.Endpoints.PublicURL, homeTenant(cfg.Auth)).WithHosts(workspaceHosts, cfg.Server.PublicURL)
	rateLimiter := ratelimit.NewService(rateLimitStore, map[string]int{
		ratelimit.BucketRun:     cfg.RateLimit.RunPerMinute,
		ratelimit.BucketWebhook: cfg.RateLimit.WebhookPerMinute,
		ratelimit.BucketEvents:  cfg.RateLimit.EventsPerMinute,
	}).WithOverrides(ratelimit.SettingsOverrides{Cache: tenantSettings})
	metricsRegistry := newMetricsRegistry(cfg)
	// The trigger coordinator is built before the runtime because three
	// collaborators need it: the workflow handler activates and deactivates
	// through it, the KilasFlow node does the same from inside a run (on a
	// worker-only process too), and a tenant deletion stops a tenant's
	// triggers through the same coordinator, so the hooks it resolves are the
	// ones the activation registered.
	triggerCoordinator := webhook.NewCoordinator(
		webhookLifecycles, workflows, outboundPolicy(cfg.Outbound),
		func(tenantID string) engine.CredentialResolver {
			return engine.NewTenantCredentials(credentialsRepo, repository.TenantScope{ID: tenantID})
		},
		cfg.Server.PublicURL, log,
	)
	// What a trigger's registration captures — a subscription id, the secret a
	// service signs with — is kept on its route, sealed with the credential
	// cipher, and the webhook boundary reads it back when a delivery is
	// verified. Set here, before the listener opens, on the store both of them
	// already hold. With no key there is no state at all, and a trigger that
	// captures is refused before it registers rather than after, when the id it
	// could not keep would leave a registration nothing can remove.
	workflows.WithLifecycleState(credentialCipher)
	if credentialCipher != nil {
		triggerCoordinator.WithState(workflows)
	}
	runtime, err := engine.NewService(engine.ServiceDeps{
		Logger:         log,
		Memory:         runmemory.New(runMemory(cfg.Execution.RunMemoryMB, memory, machineMemory(os.DirFS("/proc"))), db.Name() == "postgres").In(memory),
		CompiledMemory: memory / compiledShare,
		Executions:     executions,
		Binaries:       binaries,
		Events:         eventBroker,
		Metrics:        metricsObserver(metricsRegistry),
		Catalog:        nodeRegistry,
		Runner:         engine.NewRunner(executorRegistry),
		Credentials:    credentialsRepo,
		// What a workflow's Code nodes keep between runs with
		// $getWorkflowStaticData, saved after its successful production runs.
		StaticData: repository.NewStaticDataStore(db.DB),
		Dedupe:     repository.NewDedupeStore(db.DB),
		// What Execution Data nodes save about their runs, beside the
		// executions themselves so it is read, filtered and deleted with them.
		CustomData:   executions,
		EventStreams: eventStreams,
		// The KilasFlow node's workflows: listed and read from the store, and
		// switched on and off through the API's own activation path.
		WorkflowManager: activation.New(workflows, nodeRegistry, triggerCoordinator).WithAdvisor(nodes.DatastoreAdvice(datastoreEngine)),
		// Which terminal-execution log lines are written (log.execution_level):
		// info for every run, warn for failed runs only, off for none.
		ExecutionLogLevel: cfg.Log.ExecutionLevel,
		// How deep one tenant's queue may grow from webhook deliveries before
		// the next is refused with 429 (execution.max_queued_per_tenant).
		MaxQueuedPerTenant: cfg.Execution.MaxQueuedPerTenant,
		RunsPerMonth:       tenantlimits.PerMonth(tenantSettings, log),
		WaitingRuns:        cfg.WaitingRuns(),
		// Named so a called workflow starts from its sub-workflow trigger and
		// not from a webhook or schedule it also happens to carry.
		SubworkflowTriggerType: nodes.ExecuteWorkflowTriggerType,
		// Named for the same reason: an error workflow starts from its Error
		// Trigger, not from whatever else its document roots.
		ErrorTriggerType: nodes.ErrorTriggerNodeType,
		WorkerID:         resolveWorkerID(*workerIDOverride),
		DefaultTimeout:   cfg.Execution.DefaultTimeout,
		// The ceiling a workflow's own settings.executionTimeout is clamped
		// to, and how often an expired durable wait is settled when no exact
		// timer survived a restart.
		MaxTimeout:    cfg.Execution.MaxTimeout,
		SweepInterval: cfg.Execution.WaitSweepInterval,
		// The instance zone a workflow inherits when it names none, so a
		// schedule written for the operator's own time is not read as UTC.
		DefaultTimezone: cfg.Execution.DefaultTimezone,
		// The allowlist behind `$env`. It reaches no further than the
		// KILASFLOW_WORKFLOW_ENV_ prefix, so a workflow can never read the
		// database DSN or the credential master key out of this process.
		Environment: workflowEnvironment(),
		// The tenant's own variables behind `$vars`, read once per execution.
		Variables:   variables,
		RelayPrefix: cfg.Database.TablePrefix,
		RelaySend:   relaySend,
		// server.public_url prefixes the resume links handed to waiting
		// executions. Empty renders path-only links for a same-origin setup.
		PublicBaseURL: cfg.Server.PublicURL,
	})
	if err != nil {
		return fmt.Errorf("configure execution runtime: %w", err)
	}
	// The gauges, registered now that the runtime they read exists. Queue
	// depth comes from the database at scrape time; the running and capacity
	// gauges read the runtime's own worker pool, so both sides of "how close
	// is this process to its ceiling" come from one scrape.
	if metricsRegistry != nil {
		if err := metricsRegistry.RegisterGauge("kilasflow_execution_queue_depth",
			"Executions waiting for a worker, across every tenant. Read from the database at scrape time.",
			func(ctx context.Context) (float64, error) {
				depth, err := executions.QueueDepth(ctx)
				if err != nil {
					return 0, err
				}
				return float64(depth), nil
			}); err != nil {
			return fmt.Errorf("register the queue depth gauge: %w", err)
		}
		if err := metricsRegistry.RegisterGauge("kilasflow_executions_running",
			"Executions this process is running right now, against its worker capacity.",
			func(_ context.Context) (float64, error) {
				return float64(runtime.InFlight()), nil
			}); err != nil {
			return fmt.Errorf("register the running gauge: %w", err)
		}
		if err := metricsRegistry.RegisterGauge("kilasflow_execution_worker_capacity",
			"The execution.max_concurrent worker pool size this process was started with.",
			func(_ context.Context) (float64, error) {
				return float64(runtime.Capacity()), nil
			}); err != nil {
			return fmt.Errorf("register the capacity gauge: %w", err)
		}
		if err := registerTenantLoadGauges(metricsRegistry, executions); err != nil {
			return err
		}
		if err := watchEventStreams(metricsRegistry, eventStreams); err != nil {
			return err
		}
	}
	// The host → workflow fan-out: one published event, one execution per
	// active workflow listening for it. Built from the same store that keeps
	// the subscriptions and the same runtime every other trigger queues
	// through, so an event lands in the durable queue exactly the way a
	// webhook delivery does.
	hostEventService := hostevents.NewService(workflows, workflows, runtime, 0)
	toolService := tools.NewService(workflows, runtime, webhook.NewAnswers(runtime, eventBroker), cfg.Webhook.ResponseTimeout)
	webhookHandler := startWebhookHandler(role, cfg, workflows, runtime, credentialsRepo, eventBroker, webhookTriggers, metricsObserver(metricsRegistry), rateLimiter, log).WithEventStreams(eventStreams).WithRoom(room.Full)
	// The keys a tenant's API endpoints accept. With the database store their
	// per-key buckets share it, so every process draws one key's allowance
	// from one bucket. In memory they stay apart from the tenant-wide buckets,
	// so many keys cannot crowd those out.
	endpointKeys := repository.NewEndpointKeyStore(db.DB)
	var sharedKeyLimits ratelimit.Store
	if cfg.RateLimit.Store == "database" {
		sharedKeyLimits = rateLimitStore
	}
	webhookHandler.WithEndpointKeys(endpointKeys, sharedKeyLimits)
	// A Respond to Webhook node that answers with a file publishes only its
	// reference; the boundary streams the contents from the store the run
	// wrote them to, the same one the execution file download reads.
	webhookHandler.WithBinaries(binaries)
	// Somebody filling a form in stays with it while its workflow pauses. The
	// key is made from the one that signs sessions, which every server on the
	// database has.
	formFollow, err := webhook.NewFormFollow(sessionKey, nodeRegistry, webhookTriggers, executions)
	if err != nil {
		return fmt.Errorf("configure hosted forms: %w", err)
	}
	webhookHandler.WithFormFollow(formFollow.WithLogger(log))
	// A public chat: the address its hosted page names, the memory it reads a
	// returning visitor's conversation from, and who it admits when only
	// KilasFlow users may chat.
	wireChat(webhookHandler, cfg, chatWiring{
		signIn: signIn,
		memory: agentMemory.store, sqlGuard: sqlGuard, credentials: credentialsRepo,
		authStore: authStore, authIssuer: authIssuer, embedIssuer: embedIssuer, workflows: workflows,
	})
	// The endpoint request log: one row per request an API endpoint answered,
	// written in batches off the request path. Run outlives the shutdown
	// signal: Close, deferred here, runs after the server has answered its
	// last request and before the database close registered above (defers
	// unwind in reverse), so rows of requests answered during shutdown are
	// still written.
	endpointRequests := repository.NewEndpointRequestStore(db.DB)
	endpointRequestLog := endpointlog.New(endpointRequests, endpointlog.Options{Logger: log})
	go endpointRequestLog.Run(ctx)
	defer endpointRequestLog.Close()
	webhookHandler.WithEndpointRequests(endpointRequestLog)

	// What a request with an Idempotency-Key was answered, for its retries. As
	// long as the management API remembers a key.
	webhookHandler.WithEndpointAnswers(endpointAnswers, cfg.Idempotency.Retention)

	// Telegram's development delivery mode. The supervisor's context is the
	// server's, not an activation request's: a poller cancelled when its HTTP
	// request finished would stop the moment it started.
	telegramPollers := nodes.NewTelegramPollers(ctx, outboundPolicy(cfg.Outbound), webhookHandler.QueueRunner()).WithStore(workflows)
	if err := nodes.RegisterLifecycles(webhookLifecycles, telegramPollers); err != nil {
		return fmt.Errorf("register webhook lifecycles: %w", err)
	}
	// Every trigger's hook binding is verified now that the packs and the
	// built-ins have registered theirs, so a node declaring a hook nobody
	// registered fails here rather than silently never registering at its
	// first activation.
	if err := webhook.VerifyLifecycleBindings(nodeRegistry.LifecycleIDs(), webhookLifecycles); err != nil {
		return fmt.Errorf("verify webhook lifecycles: %w", err)
	}

	// One binary, selectable role. The default (both) is today's behaviour:
	// workers, scheduler and API in one process. A split deployment runs
	// one api process (API + scheduler, no workers) beside N worker
	// processes (workers, no API, no scheduler): the scheduler stays
	// single by role, and several api/both processes stay safe anyway
	// because ClaimDue advances the due time inside the same transaction
	// that reads it.
	// The signal does not stop the workers' runs; Drain does, at the end of
	// the shutdown window (see drainWorkersOnSignal). This context is only the
	// hard stop behind it, for a run() that returns early with an error.
	workerCtx, stopWorkers := context.WithCancel(context.WithoutCancel(ctx))
	defer stopWorkers()
	workersDrained := closedDrain()
	if role.runsWorkers() && role.runsAPI() && cfg.Execution.FastConcurrency > 0 {
		// Before the listener opens, so a fast endpoint is never queued
		// because it was called early.
		if err := runtime.EnableFast(engine.FastOptions{
			Concurrency:       cfg.Execution.FastConcurrency,
			TenantConcurrency: tenantlimits.Concurrency(tenantSettings, log, 0),
			Changes:           &configurationChanges,
		}); err != nil {
			return fmt.Errorf("enable fast endpoints: %w", err)
		}
	}
	if role.runsWorkers() && role.runsAPI() {
		if err := runtime.EnableInline(engine.InlineOptions{
			Concurrency:       cfg.Execution.MaxConcurrent,
			TenantConcurrency: tenantlimits.Concurrency(tenantSettings, log, 1),
			Changes:           &configurationChanges,
		}); err != nil {
			return fmt.Errorf("enable inline runs: %w", err)
		}
	}
	if role.runsWorkers() {
		if err := runtime.Start(workerCtx, cfg.Execution.MaxConcurrent); err != nil {
			return fmt.Errorf("start execution runtime: %w", err)
		}
		workersDrained = drainWorkersOnSignal(ctx, runtime.Drain, cfg.Server.ShutdownTimeout)
		// The notification dispatcher runs beside the workers, one per
		// worker process. Several are safe together: each claims one outbox
		// row at a time under a lease, so two never deliver the same row at
		// once.
		if len(notificationsKey) > 0 {
			// The workflow egress policy, with the notification timeout in
			// place of outbound.timeout: the lease is derived from it.
			notificationPolicy := outboundPolicy(cfg.Outbound)
			notificationPolicy.Timeout = cfg.Notifications.Timeout
			dispatcher, err := outbound.New(outbound.Options{
				Store:       outbox,
				Secret:      outbound.DerivedSecrets(notificationsKey),
				Policy:      notificationPolicy,
				WorkerID:    resolveWorkerID(*workerIDOverride) + "/notifications",
				MaxAttempts: cfg.Notifications.MaxAttempts,
				Logger:      log,
			})
			if err != nil {
				return fmt.Errorf("configure the notification dispatcher: %w", err)
			}
			dispatcher.Start(ctx)
		}
	}
	// PostgreSQL wakes idle workers in every process the moment an execution
	// is queued, instead of leaving each process to find it on its next poll
	// tick. SQLite has no LISTEN/NOTIFY and keeps the tick as its wake path.
	if cfg.Database.Driver == "postgres" && role.runsWorkers() {
		go func() {
			_ = runtime.WatchQueue(ctx, cfg.Database.DSN, cfg.Database.TablePrefix, func(err error) {
				log.Error("execution wake listener dropped; the poll interval remains the fallback", "error", err)
			})
		}()
		// The cancel listener lives as long as the workers, not the signal: a
		// run kept going through the drain window can still be cancelled from
		// another process, and should hear it in milliseconds rather than on
		// the status poll's next tick.
		go func() {
			_ = runtime.WatchCancellations(workerCtx, cfg.Database.DSN, cfg.Database.TablePrefix, func(err error) {
				log.Error("execution cancel listener dropped; the status poll remains the fallback", "error", err)
			})
		}()
	}
	// API processes republish worker events into their own broker so a
	// browser connected here sees runs executing elsewhere live.
	if cfg.Database.Driver == "postgres" && role.runsAPI() {
		go func() {
			_ = runtime.WatchRemoteEvents(ctx, cfg.Database.DSN, cfg.Database.TablePrefix, func(err error) {
				log.Error("execution event listener dropped; live fan-out pauses until it reconnects", "error", err)
			})
		}()
		go func() {
			_ = runtime.WatchEventStreams(ctx, cfg.Database.DSN, cfg.Database.TablePrefix, func(err error) {
				log.Error("event stream listener dropped; open streams end and reconnect once it is back", "error", err)
			}, func(err error) {
				log.Error("an event from another server could not be read, and its listeners here miss it", "error", err)
			})
		}()
	}
	if role.runsScheduler() {
		cronService, err := scheduler.New(scheduler.Options{
			Schedules: schedules,
			Queue: func(ctx context.Context, tenantID, workflowID, versionID, triggerNodeID string, payload json.RawMessage) error {
				_, err := runtime.QueueScheduled(ctx, tenantID, workflowID, versionID, triggerNodeID, payload)
				return err
			},
			Logger: log,
		})
		if err != nil {
			return fmt.Errorf("configure scheduler: %w", err)
		}
		cronService.Start(ctx)
		triggerRequest := func(tenantID string) engine.Request {
			return engine.Request{
				Credentials: engine.NewTenantCredentials(credentialsRepo, repository.TenantScope{ID: tenantID}),
				Execution:   engine.ExecutionContext{TenantID: tenantID},
			}
		}
		pollService, pollErr := poller.New(poller.Options{
			Cursors:         repository.NewPollCursorStore(db.DB),
			Versions:        versionsReadingTexts{workflows, nodeRegistry},
			Handlers:        nodes.PollHandlers(outboundPolicy(cfg.Outbound)),
			Queue:           runtime.QueuePolled,
			Admit:           runtime.AdmitMonth,
			Request:         triggerRequest,
			WorkerID:        resolveWorkerID(*workerIDOverride),
			Places:          pollPlaces(memory, outboundPolicy(cfg.Outbound).MaxResponseBytes),
			Logger:          log,
			DefaultTimezone: cfg.Execution.DefaultTimezone,
		})
		if pollErr != nil {
			return fmt.Errorf("configure poller: %w", pollErr)
		}
		pollService.Start(ctx)
		// Before the database closes, like the consumers below.
		defer pollService.Close()
		// Triggers that hold a subscription at a message broker open. Close,
		// deferred here, waits for the messages being stored and gives the
		// leases back before the database closes; it begins at the signal.
		consumers, consumerErr := consumer.New(consumer.Options{
			Store:    repository.NewPollCursorStore(db.DB),
			Versions: versionsReadingTexts{workflows, nodeRegistry},
			Handlers: nodes.ConsumerHandlers(outboundPolicy(cfg.Outbound)),
			// nodes.deny and the like, which can change under an active workflow.
			Available: nodeRegistry.VisibleTo,
			Queue:     runtime,
			Request:   triggerRequest,
			WorkerID:  resolveWorkerID(*workerIDOverride),
			Logger:    log,

			PerTenant:  cfg.Execution.MaxConsumersPerTenant,
			PerProcess: cfg.Execution.MaxConsumers,
			StopWithin: min(cfg.Server.ShutdownTimeout, consumer.DefaultLease/3),
			// A message is a delivery from outside, like a webhook's body.
			MaxMessageBytes: cfg.Webhook.MaxBodyBytes,
		})
		if consumerErr != nil {
			return fmt.Errorf("configure consumers: %w", consumerErr)
		}
		consumers.Start(ctx)
		defer consumers.Close()
	}
	// Retention runs beside the scheduler: both sweep on their own clocks, prune
	// idempotently, and refuse to start when retention is off — so sweeping the
	// same database from several processes is safe rather than coordinated.
	startHistorySweeper(ctx, cfg.History, workflows, log)
	startExecutionPruner(ctx, cfg.Execution, executions, runtime.DiscardBinaries, log)
	startRunCountPruner(ctx, cfg.Execution, executions, runtime.DiscardBinaries, log)
	room.start(ctx, runtime.DiscardBinaries)
	startUnsavedExecutionSweeper(ctx, executions, runtime.DiscardBinaries, log)
	startHeldFilesSweeper(ctx, binaries, executions, log)
	startOutboxPruner(ctx, cfg.Notifications, outbox, log)
	go endpointlog.Sweep(ctx, endpointRequests, time.Hour, log, nil)
	go webhook.SweepDeliveries(ctx, workflows, time.Hour, log, nil)
	go webhook.SweepEndpointAnswers(ctx, endpointAnswers, idempotencySweepInterval, log, nil)
	// Expired keys cost disk, not correctness: the claim enforces expiry too.
	// Stop waits for the sweep in flight and runs before the database close
	// registered above, because defers unwind in reverse.
	idempotencySweeper := startIdempotencySweeper(ctx, role, idempotencyService, log)
	defer idempotencySweeper.Stop()

	// The metrics listener runs for every process role, deliberately placed
	// ahead of the worker-only return: the workers are where executions
	// actually run, and an endpoint that only existed on the API process would
	// report a split deployment's least interesting half. Its own goroutine
	// shuts it down when the context ends.
	_ = startMetricsListener(ctx, cfg, metricsRegistry, log)

	// A worker-only process has no listener: it runs until SIGINT/SIGTERM
	// and then until its workers have drained, rather than exiting while they
	// still hold leases.
	if !role.runsAPI() {
		log.Info("worker role running without the HTTP API; waiting for shutdown")
		<-ctx.Done()
		logWorkersDrained(log, <-workersDrained)
		return nil
	}
	// Telegram triggers that poll do so from one of the API processes: this one
	// takes those that no other has, now and when another one is gone. Close,
	// deferred here, gives them back before the database closes; it begins at the
	// signal.
	telegramPollers.Follow(func(ctx context.Context, triggers []repository.WebhookBinding) {
		triggerCoordinator.Resume(ctx, nodes.TelegramTriggerLifecycleID, triggers)
	})
	defer telegramPollers.Close()
	// The tenant purge is the one place that deletes across every store, so it
	// is assembled from their own purge boundaries rather than reached through
	// a repository. Binaries, sessions and triggers are optional in the Deps
	// sense: a process without payload storage, without sessions or without
	// inbound triggers skips those steps instead of failing them.
	tenantPurger, err := tenantpurge.New(tenantpurge.Deps{
		Logger:     log,
		Runs:       executions,
		Rows:       repository.NewTenantPurger(db.DB),
		Datastores: datastoreEngine,
		Binaries:   binaries,
		// The Read/Write Files from Disk node's folders: without files.root
		// there is nothing to remove and the step finds nothing.
		Files:    nodes.NewReadWriteFileExecutor(cfg.Files.Root, cfg.Binary.MaxBytes),
		Commands: commandFolders(cfg),
		Agents:   agents.Runner,
		Sessions: agentMemory.tenantForgetter(),
		// The process that ran its community nodes, with their credentials.
		Processes: sidecarRuntime,
		Triggers:  triggerCoordinator,
		// The same catalogue read the workflow handler's lifecycleIDs does, so
		// stopping a trigger resolves the hook its activation used.
		TriggerLifecycles: func() map[string]string {
			declared := map[string]string{}
			for _, definition := range nodeRegistry.List() {
				if definition.LifecycleID != "" {
					declared[definition.Type] = definition.LifecycleID
				}
			}
			return declared
		},
		Protected: []string{repository.OperatorTenantID},
	})
	if err != nil {
		return fmt.Errorf("configure tenant purge: %w", err)
	}
	// Off, both stay nil, and nil has to reach the endpoint as no interface at
	// all.
	var apps *mcpoauth.Server
	var signedInApps agentmcp.SignedInApps
	appGrants := repository.NewOAuthStore(db.DB)
	if cfg.MCP.Enabled && cfg.MCP.OAuth {
		apps = mcpoauth.New(mcpoauth.Options{
			Store: appGrants, SignIn: signIn, Sessions: dashboardSessions(cfg, signIn, authIssuer, authStore),
			PublicURL: cfg.Server.PublicURL, HTTPPolicy: outboundPolicy(cfg.Outbound), Logger: log,
		})
		signedInApps = apps
	}
	go mcpoauth.Sweep(ctx, appGrants, log)
	updateChecker := updates.New(version, safehttp.NewClient(outboundPolicy(cfg.Outbound)), cfg.Updates.Check)
	if role.runsAPI() {
		go updateChecker.Watch(ctx, log.With("component", "updates"))
	}
	server := api.NewServer(api.Deps{
		Updates:           updateChecker,
		Home:              homeTenant(cfg.Auth),
		Config:            cfg,
		Logger:            log,
		DB:                handlers.Pinger(db),
		NodeRegistry:      nodeRegistry,
		Workflows:         workflows,
		Executions:        executions,
		Binaries:          binaries,
		Datastores:        datastoreEngine,
		ImportMemory:      memory / importShare,
		Schedules:         schedules,
		TriggerStatus:     repository.NewPollCursorStore(db.DB),
		CredentialRepairs: repository.NewPollCursorStore(db.DB),
		Variables:         variables,
		EndpointKeys:      endpointKeys,
		EndpointRequests:  endpointRequests,
		Overview:          repository.NewOverviewStore(db.DB),
		Usage:             repository.NewUsageStore(db.DB),
		NotificationLog:   outbox,
		Webhook:           webhookHandler,
		Endpoints: endpoints.NewRouter(workflows, webhookHandler.Following(&configurationChanges), webhook.ApplyCORS).Following(&configurationChanges).WithLogger(log).
			WithPublicDocs(endpointdocs.PublicDocs{Cache: tenantSettings}).WithAddress(endpointAddress),
		EndpointAddress: endpointAddress,
		HomeTenant:      homeTenant(cfg.Auth),
		HostExempt:      hostExempt(cfg),
		Credentials:     credentialsRepo,
		OptionLoader:    optionLoader,
		CredentialResolverFor: func(tenant repository.TenantScope) loadoptions.CredentialResolver {
			return credentialLookup{store: credentialsRepo, tenant: tenant}
		},
		TriggerCoordinator: triggerCoordinator,
		ActivationAdvisor:  nodes.DatastoreAdvice(datastoreEngine),
		Events:             eventBroker,
		EmbedIssuer:        embedIssuer,
		Tenants:            handlers.NewSignInTenants(signIn),
		SignIn:             signIn,
		Agents: func(router http.Handler) http.Handler {
			return agentmcp.New(agentmcp.Options{
				API: router, SignIn: signIn, Keys: authStore, Apps: signedInApps, Version: version,
				PublicURL: cfg.Server.PublicURL, Logger: log,
			})
		},
		Apps:                apps,
		AppGrants:           appGrants,
		Owners:              authStore,
		AuthStore:           authStore,
		AuthIssuer:          authIssuer,
		ExecutionController: runtime,
		ResumeService:       runtime,
		FormWaits:           runtime,
		FormFollow:          formFollow,
		NodeAvailability:    availability,
		// Its own executor over the run's compiler and caches, so a dry run's
		// build is the next run's cache hit.
		CodeChecker:     nodes.NewCodeExecutorWith(codeCompiler, codeArtifacts, moduleCache, runcode.DefaultLimits()),
		HTTPPolicy:      outboundPolicy(cfg.Outbound),
		DatabaseGuard:   sqlGuard,
		SessionMemory:   agentMemory.workflowForgetter(),
		Idempotency:     idempotencyService,
		TenantPurger:    tenantPurger,
		HostEvents:      hostEventService,
		Tools:           toolService,
		RateLimiter:     rateLimiter,
		TenantSettings:  tenantSettings,
		Version:         version,
		OAuthSigningKey: oauthSigningKey,
		OAuthHTTP:       oauthHTTP,

		ReceiveBuffer: receiveBuffer(memory),
	})

	// The HTTP surface and the workers drain side by side, both from the
	// signal and both inside server.shutdown_timeout, so the process is gone
	// within one window rather than two back to back. A request in flight may
	// queue a run after the signal: the workers have stopped claiming by then,
	// so it stays queued for another process rather than being started here
	// and cut short. A sync webhook waiting on a run is released at the signal
	// with every other request (see api.Server.Run), so it cannot outlast the
	// window either; the run it waited for still settles durably.
	serveErr := server.Run(ctx)
	// A listener that failed returns before any signal; ending the signal
	// context here starts the drain then, rather than waiting on one forever.
	stop()
	logWorkersDrained(log, <-workersDrained)

	return serveErr
}

// drainWorkersOnSignal starts the workers' graceful drain the moment ctx — the
// signal context — ends, and reports Drain's result on the returned channel.
//
// The drain starts at the signal rather than after the HTTP server has shut
// down, because the window is the operator's and counts from the signal: a
// rolling restart that waits server.shutdown_timeout for the listener and then
// another for the workers overruns a termination grace period sized to the
// setting. Drain stops the claiming at once, lets the runs in flight finish
// inside the window, and cancels and settles what is left before its deadline,
// because a worker stuck in a node that ignores cancellation must not hold the
// process open — the lease expiry reclaims it, which is the same recovery as a
// crash.
func drainWorkersOnSignal(ctx context.Context, drain func(context.Context) error, window time.Duration) <-chan error {
	drained := make(chan error, 1)
	go func() {
		<-ctx.Done()
		drainCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), window)
		defer cancel()
		drained <- drain(drainCtx)
	}()
	return drained
}

// closedDrain is the drain result of a process that runs no workers.
func closedDrain() <-chan error {
	drained := make(chan error, 1)
	drained <- nil
	return drained
}

// logWorkersDrained reports how the drain ended. Logged rather than returned
// as a second error: a run left in flight is already accounted for by its
// lease, and the operator needs the line saying the wait did not finish.
func logWorkersDrained(log *slog.Logger, err error) {
	if err != nil {
		log.Error("workers did not finish draining before the shutdown window closed", "error", err)
		return
	}
	log.Info("workers drained")
}

// startWebhookHandler builds the inbound webhook boundary and, in a process
// that serves the HTTP API, states its authentication posture once at boot.
//
// The deployment switch and the posture line that reports it live in one
// function rather than as two call sites in run() so a merge cannot drop one on
// its own: cmd/kilasflow/main.go is a cross-ticket contention file, and a
// dropped RequireAuthentication line used to leave webhook.require_auth loaded
// into the configuration but unenforced, with every package still green.
// TestWebhookRequireAuthSwitchIsWiredAtBoot drives this function and fails if
// either the switch or the posture line disappears.
func startWebhookHandler(
	role processRole,
	cfg config.Config,
	bindings repository.WebhookRepository,
	runner webhook.Runner,
	credentialStore repository.CredentialRepository,
	broker *events.Broker,
	triggers *webhook.Registry,
	observer metrics.Observer,
	limiter webhook.RateLimiter,
	log *slog.Logger,
) *webhook.Handler {
	handler := webhook.NewHandler(bindings, runner, credentialStore, broker, webhook.Limits{
		MaxBodyBytes:    cfg.Webhook.MaxBodyBytes,
		MaxUploadBytes:  cfg.Webhook.MaxUploadBytes,
		ResponseTimeout: cfg.Webhook.ResponseTimeout,
		DeliveryWindow:  repository.DefaultDeliveryWindow,
		// A streaming endpoint stays open while its run goes on, so its
		// ceiling is the run's own: the longest a run may last. Zero there
		// means no ceiling, and the handler's default of an hour applies.
		StreamTimeout: cfg.Execution.MaxTimeout,
		// Zero is the handler's default and a negative value turns the
		// per-network chat limit off, as the setting documents.
		ChatCallerPerMinute: cfg.Webhook.ChatCallerPerMinute,
	}).WithTriggers(triggers).WithLogger(log).
		// The deployment posture towards unauthenticated deliveries. Off means
		// every trigger keeps the answer it gave before this setting existed.
		RequireAuthentication(cfg.Webhook.RequireAuth).
		// The same registry the engine reports into: the inbound surface and
		// the runs it starts are one story on one scrape.
		WithMetrics(observer).
		// One tenant's flood must not spend the shared queue for everybody
		// else; the allowance is per tenant and refused before a delivery
		// claim exists.
		WithRateLimiter(limiter)

	// Claimed only for a process that serves the API: a worker-only process has
	// no webhook surface, so a posture line for one would be a line about
	// nothing.
	if role.runsAPI() {
		handler.LogPosture()
	}
	return handler
}

// chatWiring is what a public Chat Trigger's boundary is composed from.
type chatWiring struct {
	signIn      *signin.Gate
	memory      ai.Memory
	sqlGuard    sqlnode.Guard
	credentials engine.CredentialStore
	authStore   repository.AuthRepository
	authIssuer  *auth.Issuer
	embedIssuer *embed.Issuer
	workflows   middleware.WorkflowReader
}

// dashboardSessions knows who is signed in to the dashboard, for a request
// outside the API: the same cookie and the same check of the account.
func dashboardSessions(cfg config.Config, signIn middleware.SignIn, issuer *auth.Issuer, accounts repository.AuthRepository) *middleware.SessionGate {
	return middleware.NewSessionGate(middleware.AuthOptions{
		SignIn:   signIn,
		Sessions: issuer,
		Users:    accounts,
		Cookies:  auth.SessionCookies{Insecure: cfg.Auth.CookieInsecure, PublicURL: cfg.Server.PublicURL},
	})
}

// wireChat gives the webhook boundary what a public chat needs beyond a
// webhook's.
//
// The history reader resolves memories over the agent's own store, the
// workflow egress policy and a credential resolver confined to the chat's
// tenant, so a returning visitor is shown exactly the conversation the agent
// keeps. The sign-in check is the API gate's own: the same cookie, the same
// revalidation of the account, the same embed verifier. Both of its halves
// stay closed where the API's are: with sign-in off no session is admitted,
// and with no embed signing key no token is.
func wireChat(handler *webhook.Handler, cfg config.Config, wiring chatWiring) {
	handler.WithPublicURL(cfg.Server.PublicURL)
	handler.WithChatHistory(nodes.NewChatHistoryReader(wiring.memory, wiring.sqlGuard, outboundPolicy(cfg.Outbound),
		func(tenant repository.TenantScope) engine.CredentialResolver {
			return engine.NewTenantCredentials(wiring.credentials, tenant)
		}))
	sessions := dashboardSessions(cfg, wiring.signIn, wiring.authIssuer, wiring.authStore)
	// A nil issuer must reach the check as a nil interface, not a typed nil:
	// see the same care in api.NewServer.
	var embeds middleware.EmbedVerifier
	if wiring.embedIssuer != nil {
		embeds = wiring.embedIssuer
	}
	callers := middleware.NewChatCallers(sessions, embeds, cfg.Server.PublicURL, wiring.workflows)
	handler.WithChatIdentity(webhook.ChatIdentityFunc(callers.Identify))
}

// processRole is one selectable shape of the single binary. The default
// (both) is today's behaviour — API, workers and scheduler in one process —
// so an upgrade that sets nothing runs exactly as before. A split
// deployment runs one api process beside N worker processes.
type processRole string

const (
	processRoleBoth   processRole = "both"
	processRoleAPI    processRole = "api"
	processRoleWorker processRole = "worker"
)

// parseProcessRole normalises the --role flag. "workers" is accepted for
// the ticket's wording and means the same as "worker".
func parseProcessRole(raw string) (processRole, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "both":
		return processRoleBoth, nil
	case "api":
		return processRoleAPI, nil
	case "worker", "workers":
		return processRoleWorker, nil
	default:
		return "", fmt.Errorf("role %q must be api, worker, or both", raw)
	}
}

func (role processRole) runsAPI() bool {
	return role == processRoleBoth || role == processRoleAPI
}

func (role processRole) runsWorkers() bool {
	return role == processRoleBoth || role == processRoleWorker
}

// runsScheduler keeps the scheduler single by role: api and both run it,
// workers do not. Several api/both processes stay safe anyway because
// ClaimDue advances the due time inside the same transaction that reads it,
// so a due time still fires exactly once.
func (role processRole) runsScheduler() bool {
	return role == processRoleBoth || role == processRoleAPI
}

// clockTolerance is how far this machine's clock may be from the database's
// before the log says so. A worker takes over runs that are still going once
// it is two thirds of a lease, forty seconds, ahead of the others.
const clockTolerance = 10 * time.Second

func warnAboutTheClock(ctx context.Context, db *database.DB, log *slog.Logger) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	ahead, err := repository.ClockDifference(ctx, db.DB)
	if err != nil {
		log.Debug("the clock was not compared with the database's", "error", err)
		return
	}
	if ahead.Abs() > clockTolerance {
		log.Warn("this machine's clock and the database's differ. Run NTP on both: a worker whose clock is 40 seconds ahead of another's starts runs a second time while they are still going",
			"ahead", ahead.Round(time.Millisecond).String())
	}
}

// validateRoleForDriver refuses a multi-process configuration on a driver
// that cannot host it, at startup with an explanation rather than under
// load. SQLite has one writer, no LISTEN/NOTIFY, and one file: two
// processes on it are a corruption story, not a scaling story.
func validateRoleForDriver(role processRole, driver string) error {
	if role != processRoleBoth && driver == "sqlite" {
		return fmt.Errorf("role %q requires the postgres driver: sqlite supports a single process only (one writer, no LISTEN/NOTIFY)", string(role))
	}
	return nil
}

// validateRuns refuses a server that has no place for a run, by the setting's
// name: the engine would, in words an operator cannot look up. An api process
// runs none, so there 0 is as good as any number.
func validateRuns(role processRole, most int) error {
	if role.runsWorkers() && most < 1 {
		return fmt.Errorf("execution.max_concurrent is %d; it must be at least 1, or remove it for the default of %d",
			most, config.Default().Execution.MaxConcurrent)
	}
	return nil
}

// resolveWorkerID returns the explicit --worker-id when set, otherwise a
// host-qualified unique default. Two processes must never share an identity:
// the pid alone repeats across hosts (every container starts at 1), so the
// default carries the hostname, the pid, and a random suffix. Colliding IDs
// cannot cross-fence another worker's writes — ClaimNext stamps every claim
// with a fresh lease id — but they make every log line and every future
// "which worker ran this" answer wrong.
func resolveWorkerID(override string) string {
	if trimmed := strings.TrimSpace(override); trimmed != "" {
		return trimmed
	}
	return defaultWorkerID()
}

// defaultWorkerID builds the per-process identity. Randomness is best-effort:
// if it fails the pid plus the process start time still separates this
// process from any other on the same host.
func defaultWorkerID() string {
	host := "unknown"
	if name, err := os.Hostname(); err == nil && strings.TrimSpace(name) != "" {
		host = strings.TrimSpace(name)
	}
	host = strings.ReplaceAll(host, "/", "-")
	host = strings.ReplaceAll(host, " ", "-")
	if len(host) > 48 {
		host = host[:48]
	}
	var suffix [4]byte
	if _, err := rand.Read(suffix[:]); err != nil {
		return fmt.Sprintf("kilasflow-%s-%d-%d", host, os.Getpid(), time.Now().UnixNano())
	}
	return fmt.Sprintf("kilasflow-%s-%d-%s", host, os.Getpid(), hex.EncodeToString(suffix[:]))
}

// historySweepInterval is how often the age bound on workflow history is
// enforced. History is measured in days at the shortest, so sweeping hourly is
// already far finer than any retention an operator would configure, and a
// coarser sweep keeps a large installation from paying for a full scan often.
const historySweepInterval = time.Hour

// startHistorySweeper enforces the age bound on workflow version history.
//
// The count bound rides on SaveDraft's own transaction, but an age bound has to
// fire for a workflow nobody is saving — which is exactly the workflow whose
// history has gone stale — so it needs a clock of its own.
//
// If V2-p6-7 ever puts more than one process on the same database this needs
// the advisory-lock treatment the scheduler already has; until then a duplicated
// sweep is merely wasteful, because pruning is idempotent.
func startHistorySweeper(ctx context.Context, cfg config.History, store *repository.GORMWorkflowStore, log *slog.Logger) {
	// Nothing to enforce when history is unbounded, and starting a goroutine to
	// discover that every hour would be pure cost.
	if cfg.Retention <= 0 {
		return
	}
	go func() {
		ticker := time.NewTicker(historySweepInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				pruned, err := store.PruneAllVersions(ctx)
				if err != nil && ctx.Err() == nil {
					// Logged rather than fatal: failing to prune costs disk,
					// while stopping the server over it costs the customer their
					// automation.
					log.Error("pruning workflow history", "error", err)
					continue
				}
				if pruned > 0 {
					log.Info("pruned workflow history", "versions", pruned)
				}
			}
		}
	}()
}

// executionSweepInterval is how often expired executions are looked for.
//
// More often than the history sweep because an execution is written per run
// rather than per edit, so this is the table that actually grows; still slow
// enough that an installation with retention off pays nothing and one with it
// on pays a bounded index scan four times an hour.
const executionSweepInterval = 15 * time.Minute

// idempotencySweepInterval is how often expired idempotency keys are deleted.
//
// A variable rather than a constant only so the wiring test can watch a sweep
// land instead of waiting ten minutes for the production interval; nothing in
// the composition root writes it.
var idempotencySweepInterval = idempotency.DefaultSweepInterval

// startIdempotencySweeper deletes expired idempotency keys for the roles that
// serve the API.
//
// Only the API roles need it: the keys are written by HTTP handlers, and a
// worker process never claims one. The helper returns a nil Sweeper for a
// worker — and for a service the composition root could not build — and Stop
// tolerates a nil receiver, so the shutdown path has no conditional.
func startIdempotencySweeper(ctx context.Context, role processRole, service *idempotency.Service, log *slog.Logger) *idempotency.Sweeper {
	if !role.runsAPI() || service == nil {
		return nil
	}
	return idempotency.StartSweeper(ctx, service, idempotencySweepInterval, log)
}

// startExecutionPruner enforces the age bound on execution history.
//
// Nothing deleted an execution before this existed: every run stored its input,
// its output and its error, and every node attempt stored three more payloads,
// and a busy tenant's database grew without bound with no knob anywhere to stop
// it.
//
// Several KilasFlow processes may sweep the same database at once. That is safe
// rather than coordinated: the prune re-states its age and status predicates in
// the DELETE, so a batch another process already took removes nothing and the
// loser simply stops early.
func startExecutionPruner(
	ctx context.Context,
	cfg config.Execution,
	store *repository.GORMExecutionStore,
	discard func(tenantID, executionID string) error,
	log *slog.Logger,
) {
	// Retention off is the default, and a goroutine that wakes every quarter of
	// an hour to discover that would be pure cost.
	if cfg.Retention <= 0 {
		return
	}
	go func() {
		ticker := time.NewTicker(executionSweepInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				pruned, err := store.PruneExpired(ctx, repository.ExecutionRetention{MaxAge: cfg.Retention}, discard)
				if err != nil && ctx.Err() == nil {
					// Logged rather than fatal, for the same reason the history
					// sweep is: failing to prune costs disk, while stopping the
					// server over it costs the customer their automation.
					log.Error("pruning execution history", "error", err)
				}
				if pruned > 0 {
					log.Info("pruned execution history", "executions", pruned)
				}
			}
		}
	}()
}

// runCountSweepInterval is how often runs beyond execution.retention_runs are
// looked for. Short, because this is the bound on what a flood of calls may
// store, and the look reads little: one index, up to the count that is kept.
const runCountSweepInterval = time.Minute

// startRunCountPruner enforces the bound on how many runs each tenant keeps.
// Several processes may sweep at once, as with startExecutionPruner.
func startRunCountPruner(
	ctx context.Context,
	cfg config.Execution,
	store *repository.GORMExecutionStore,
	discard func(tenantID, executionID string) error,
	log *slog.Logger,
) {
	if cfg.RetentionRuns <= 0 {
		return
	}
	go func() {
		ticker := time.NewTicker(runCountSweepInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				pruned, err := store.PruneBeyond(ctx, cfg.RetentionRuns, discard)
				if err != nil && ctx.Err() == nil {
					// Logged rather than fatal, as in startExecutionPruner.
					log.Error("pruning runs beyond the number to keep", "error", err)
				}
				if pruned > 0 {
					log.Info("pruned runs beyond the number to keep", "executions", pruned)
				}
			}
		}
	}()
}

// unsavedSweepInterval is how often runs that their workflow's settings say
// not to keep are looked for (FEAT-5xp08w).
//
// Much shorter than executionSweepInterval: these runs are scheduled for
// deletion a few minutes after they end (engine.DefaultUnsavedGrace), and a
// workflow that keeps none of its runs is usually a high-volume one, so a
// quarter-hour tick would hold several times the grace period's worth of
// them. The query is an index range on discard_after that finds nothing on an
// installation where no workflow uses the settings.
const unsavedSweepInterval = time.Minute

// startUnsavedExecutionSweeper deletes finished runs whose workflow's save
// settings said not to keep them, once their grace period has passed.
//
// Unlike retention it always runs: the settings are per workflow, so there is
// no instance switch that could say nobody uses them. It deletes through the
// same path as retention (payload discard first, then the row with its node
// runs, waits and plans), and like retention it is idempotent, so every
// process role can run it against one database.
func startUnsavedExecutionSweeper(
	ctx context.Context,
	store *repository.GORMExecutionStore,
	discard func(tenantID, executionID string) error,
	log *slog.Logger,
) {
	if store == nil {
		return
	}
	go func() {
		ticker := time.NewTicker(unsavedSweepInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				discarded, err := store.DiscardUnsaved(ctx, time.Now(), 0, discard)
				if err != nil && ctx.Err() == nil {
					// Logged rather than fatal, as the retention sweep is: a run
					// that outlives its grace period costs disk, not correctness.
					log.Error("discarding executions that are not kept", "error", err)
				}
				if discarded > 0 {
					log.Info("discarded executions that are not kept", "executions", discarded)
				}
			}
		}
	}()
}

// startHeldFilesSweeper deletes the files of chat messages and requests that
// were stored but whose run never was: the process died in between, or lost the
// database while it queued the run. It is the only thing that can find them, because
// every other deletion starts from an execution (see package chatfiles). It
// looks once at start, since a crash is what leaves them, and then on the
// retention tick; the look is one directory that is almost always empty. The files
// that a crash left half written are in another one.
func startHeldFilesSweeper(ctx context.Context, store binary.Store, executions *repository.GORMExecutionStore, log *slog.Logger) {
	if store == nil || executions == nil {
		return
	}
	exists := func(ctx context.Context, tenantID, executionID string) (bool, error) {
		_, _, err := executions.ExecutionState(ctx, repository.TenantScope{ID: tenantID}, executionID)
		if errors.Is(err, repository.ErrNotFound) {
			return false, nil
		}
		return err == nil, err
	}
	go func() {
		ticker := time.NewTicker(executionSweepInterval)
		defer ticker.Stop()
		for {
			deleted, err := chatfiles.Sweep(ctx, store, exists, time.Now().Add(-chatfiles.HoldGrace))
			if err != nil && ctx.Err() == nil {
				log.Error("deleting the files of requests that never became a run", "error", err)
			}
			if deleted > 0 {
				log.Info("deleted the files of requests that never became a run", "requests", deleted)
			}
			unfinished, err := store.DropPartial(time.Now().Add(-binary.PartialGrace))
			if err != nil {
				log.Error("deleting files that were never written to their end", "error", err)
			}
			if unfinished > 0 {
				log.Info("deleted files that were never written to their end", "files", unfinished)
			}
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
}

// startOutboxPruner bounds the notification delivery log to
// notifications.retention. It runs on every process role, like the execution
// pruner, because deleting by created_at is idempotent and safe from several
// processes at once, and it runs even without a signing key: rows written
// before the key was removed still have to age out.
func startOutboxPruner(ctx context.Context, cfg config.Notifications, store *repository.GORMOutboxStore, log *slog.Logger) {
	if cfg.Retention <= 0 {
		return
	}
	go func() {
		ticker := time.NewTicker(executionSweepInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				pruned, err := store.PruneOutbound(ctx, time.Now().Add(-cfg.Retention))
				if err != nil && ctx.Err() == nil {
					log.Error("pruning the notification delivery log", "error", err)
				}
				if pruned > 0 {
					log.Info("pruned the notification delivery log", "events", pruned)
				}
			}
		}
	}()
}

// notificationsSigningKey reads the key tenant notification secrets are
// derived from. Its value is used as bytes, so the operator derives a tenant's
// secret from exactly what they put in the variable. Empty means
// notifications are off, which is said once at boot rather than discovered.
func notificationsSigningKey(cfg config.Notifications, log *slog.Logger) []byte {
	if cfg.SigningKeyEnv == "" {
		return nil
	}
	value := os.Getenv(cfg.SigningKeyEnv)
	if value == "" {
		log.Info("tenant notifications are off: no signing key", "variable", cfg.SigningKeyEnv)
		return nil
	}
	if len(value) < 32 {
		log.Warn("the notifications signing key is shorter than 32 bytes; generate one with openssl rand -base64 32",
			"variable", cfg.SigningKeyEnv)
	}
	return []byte(value)
}

// databaseGuard names the files a SQLite workflow credential must never open.
//
// A workflow that could open KilasFlow's own database would be able to read
// every credential, workflow, and execution in the installation, so the path
// is passed explicitly rather than inferred inside the node.
func databaseGuard(cfg config.Database) (sqlnode.Guard, error) {
	if cfg.DSN == "" {
		return sqlnode.Guard{}, nil
	}
	if cfg.Driver == "postgres" {
		target, err := sqlnode.ParseInternalTarget(sqlnode.DriverPostgres, cfg.DSN)
		if err != nil {
			// Fatal for the same reason as the SQLite path below: a guard
			// that cannot resolve its own identity still returns "allowed"
			// for every credential, and the install would look protected
			// and not be.
			return sqlnode.Guard{}, fmt.Errorf("the database guard could not resolve the configured DSN, "+
				"so a workflow credential naming KilasFlow's own database could not be refused: %w", err)
		}
		return sqlnode.Guard{Internal: target}, nil
	}
	// Resolved through the same function that opens the file, so the guarded
	// path and the opened path can never be derived differently. They were:
	// the DSN went in raw, and `file:./data/kilasflow.db` resolved to a path
	// no credential could ever match, which turned the guard into a silent
	// no-op protecting nothing.
	path, err := database.SQLitePath(cfg.DSN)
	if err != nil {
		// Fatal rather than an empty guard. A guard that cannot resolve its
		// own path still returns "allowed" for every credential, and nothing
		// anywhere would say so — the install would look protected and not be.
		// Refusing to boot is the only failure mode an operator can see.
		return sqlnode.Guard{}, fmt.Errorf("the database guard could not resolve the configured DSN, "+
			"so a workflow credential naming KilasFlow's own database could not be refused: %w", err)
	}
	if path == "" {
		// An in-memory database has no file for a credential to reach.
		return sqlnode.Guard{}, nil
	}
	return sqlnode.Guard{InternalPaths: []string{path}}, nil
}

// sqliteFiles turns the sql section's SQLite keys into the confinement every
// SQLite credential is opened under, and says at boot when it is not the
// confined default: an operator who turned confinement off, or the type off
// entirely, should see that in the log rather than discover it from a tenant.
func sqliteFiles(cfg config.SQLNodes, log *slog.Logger) (sqlnode.SQLiteFiles, error) {
	if cfg.SQLiteUnconfined {
		log.Warn("SQLite credentials are unconfined (sql.sqlite_unconfined is true): "+
			"every tenant can open or create any file this process can; use this only on a single-tenant install",
			"key", "sql.sqlite_unconfined", "env", "KILASFLOW_SQL_SQLITE_UNCONFINED")
		return sqlnode.SQLiteFiles{Unconfined: true}, nil
	}
	root := strings.TrimSpace(cfg.SQLiteRoot)
	if root == "" {
		log.Info("SQLite credentials are disabled (sql.sqlite_root is empty)",
			"key", "sql.sqlite_root", "env", "KILASFLOW_SQL_SQLITE_ROOT")
		return sqlnode.SQLiteFiles{}, nil
	}
	absolute, err := filepath.Abs(root)
	if err != nil {
		return sqlnode.SQLiteFiles{}, fmt.Errorf("resolve sql.sqlite_root %q: %w", root, err)
	}
	return sqlnode.SQLiteFiles{Root: absolute}, nil
}

// buildCodeCompiler wires the two Code keys that reach the toolchain.
//
// GoBinary is what an operator points at a toolchain they mounted themselves,
// which is the only way to give the distroless image one without putting a
// compiler in the image. CacheDir is the Go build cache, kept beside the
// artifact cache so that a read-only root filesystem with one writable data
// volume can still build.
func buildCodeCompiler(cfg config.Code) *runcode.ToolchainCompiler {
	compiler := runcode.NewToolchainCompiler()
	if cfg.GoBinary != "" {
		compiler.GoBinary = cfg.GoBinary
	}
	if cfg.CacheDir != "" {
		compiler.CacheDir = runcode.GoBuildDir(cfg.CacheDir)
	}
	return compiler
}

// buildCodeCaches opens the Code node's caches, or the in-memory ones when the
// deployment did not configure a directory.
//
// Every failure here is a warning, never a failed boot. What the caches buy is
// speed and survival across a restart; refusing to start because a cache
// directory is unwritable would turn an optimisation into an outage, and the
// server has a perfectly good in-memory behaviour to fall back on.
func buildCodeCaches(cfg config.Code, log *slog.Logger) (runcode.Cache, *runcode.ModuleCache) {
	if cfg.CacheDir == "" {
		return runcode.NewMemoryCache(), runcode.NewModuleCache()
	}
	// Translations from an older runtime version can never be loaded by this
	// one, so they are removed at boot rather than counted against a budget
	// for the rest of the installation's life.
	if removed, err := runcode.PruneStaleVersions(cfg.CacheDir, runcode.RuntimeVersion); err != nil {
		log.Warn("could not prune Code caches from older host versions", "dir", cfg.CacheDir, "error", err)
	} else if len(removed) > 0 {
		log.Info("pruned Code caches from older host versions", "dir", cfg.CacheDir, "removed", len(removed))
	}

	artifacts, err := runcode.NewDiskCache(cfg.CacheDir, runcode.RuntimeVersion, cfg.CacheMaxBytes)
	if err != nil {
		log.Warn("the Code cache directory is unusable, so Code caches are in memory only",
			"key", "code.cache_dir", "dir", cfg.CacheDir, "error", err)
		return runcode.NewMemoryCache(), runcode.NewModuleCache()
	}
	modules, err := runcode.NewPersistentModuleCache(cfg.CacheDir, runcode.RuntimeVersion)
	if err != nil {
		log.Warn("the Code translation cache could not be opened, so Code caches are in memory only",
			"key", "code.cache_dir", "dir", cfg.CacheDir, "error", err)
		return runcode.NewMemoryCache(), runcode.NewModuleCache()
	}
	artifacts.OnError(func(err error) { log.Warn("Code cache", "error", err) })
	return artifacts, modules
}

// nodeAvailability reports the nodes this deployment cannot run.
//
// Only the Code node, for now, and only because compiling Go needs a toolchain
// the distroless image does not carry. Evaluated per request rather than once
// at startup, so a compiler that becomes reachable is picked up without a
// restart — and, more importantly, so one that goes away is too.
func nodeAvailability(compiler runcode.Compiler) func() map[string]string {
	return func() map[string]string {
		if compiler != nil && compiler.Available() {
			return nil
		}
		// One explanation, written once in internal/runcode, so the catalogue,
		// the run-time error and the editor's status cannot drift apart.
		return map[string]string{nodes.CodeNodeType: runcode.DescribeUnavailable(compiler)}
	}
}

// javaScriptRuntime hands the JavaScript Code node its runtime, built from
// the code.javascript_* keys: a pool of worker processes, so a script that
// runs away inside one built-in call costs a worker and never the server,
// each confined on Linux as far as the kernel allows, or run as the
// configured worker user. It turns the node off when the operator did.
// close stops the workers. A configured worker user the server cannot start
// a worker as stops the boot, naming the keys, rather than failing every
// JavaScript run after it. So does a code.javascript_engine of node on a
// server with no Node.js it can use, or one that cannot confine it: it never
// falls back to goja, which would hide that the key did nothing.
func javaScriptRuntime(cfg config.Code, log *slog.Logger) (option nodes.ExecutorOption, close func(), err error) {
	if !cfg.JavaScriptEnabled {
		return nodes.WithoutJavaScript(nodes.JavaScriptDisabled), func() {}, nil
	}
	var node *jsworker.NodeRuntime
	if cfg.JavaScriptEngine == config.JavaScriptEngineNode {
		if node, err = jsworker.FindNode(context.Background(), cfg.JavaScriptNodePath); err != nil {
			return nil, nil, fmt.Errorf("code.javascript_engine node, code.javascript_node_path %q: %w", cfg.JavaScriptNodePath, err)
		}
	}
	container := containerMemory(os.DirFS("/sys/fs/cgroup"))
	heapCeiling := javaScriptHeapCeiling(cfg.JavaScriptHeapCeilingMB, container)
	if cfg.JavaScriptHeapCeilingMB == 0 && heapCeiling < jsrun.DefaultHeapCeiling {
		log.Info("each JavaScript Code node is held to half the container's memory",
			"limitMiB", heapCeiling>>20, "containerMiB", container>>20, "key", "code.javascript_heap_ceiling_mb")
	}
	pool := jsworker.New(jsworker.Options{
		Node: node,
		Limits: jsrun.Limits{
			Timeout:         cfg.JavaScriptTimeout,
			MaxInputBytes:   cfg.JavaScriptMaxInputBytes,
			MaxOutputBytes:  cfg.JavaScriptMaxOutputBytes,
			MaxConsoleBytes: cfg.JavaScriptMaxConsoleBytes,
			MaxHostCalls:    cfg.JavaScriptMaxHostCalls,
		},
		MaxConcurrent: cfg.JavaScriptMaxConcurrent,
		HeapCeiling:   heapCeiling,
		Logger:        log.With("component", "javascript-workers"),
		UID:           cfg.JavaScriptWorkerUID,
		GID:           cfg.JavaScriptWorkerGID,
	})
	if cfg.JavaScriptWorkerUID > 0 {
		if err := pool.Start(); err != nil {
			pool.Close()
			return nil, nil, fmt.Errorf("code.javascript_worker_uid %d, code.javascript_worker_gid %d: %w", cfg.JavaScriptWorkerUID, cfg.JavaScriptWorkerGID, err)
		}
	}
	if node != nil {
		if err := pool.Start(); err != nil {
			pool.Close()
			return nil, nil, fmt.Errorf("code.javascript_engine node: %w", err)
		}
		log.Info("JavaScript Code nodes run on Node.js", "version", node.Version, "path", node.Path)
	}
	// PROTOTYPE, for a benchmark: a body whose first line is #py runs as Python.
	if kind := os.Getenv("KILASFLOW_PROTO_PYTHON"); kind != "" {
		snakes := jsworker.New(jsworker.Options{
			Python: kind, Python3: os.Getenv("KILASFLOW_PROTO_PYTHON3"),
			Limits:        jsrun.Limits{Timeout: cfg.JavaScriptTimeout, MaxInputBytes: cfg.JavaScriptMaxInputBytes, MaxOutputBytes: cfg.JavaScriptMaxOutputBytes, MaxConsoleBytes: cfg.JavaScriptMaxConsoleBytes},
			MaxConcurrent: cfg.JavaScriptMaxConcurrent, HeapCeiling: heapCeiling, Logger: log.With("component", "python-workers"),
		})
		return nodes.WithJSRunner(twoLanguages{pool, snakes}), func() { pool.Close(); snakes.Close() }, nil
	}
	return nodes.WithJSRunner(pool), pool.Close, nil
}

// twoLanguages is the prototype's: see javaScriptRuntime.
type twoLanguages struct{ javaScript, python jsrun.Engine }

func (both twoLanguages) Run(ctx context.Context, task jsrun.Task) (jsrun.Result, error) {
	if strings.HasPrefix(task.Source, "#py\n") {
		return both.python.Run(ctx, task)
	}
	return both.javaScript.Run(ctx, task)
}

// javaScriptAvailability reports the JavaScript Code node unavailable only
// when the operator turned it off: goja is linked into the binary, and a
// server that cannot run the node engine does not boot, so there is nothing
// else a deployment could lack.
func javaScriptAvailability(cfg config.Code) func() map[string]string {
	if cfg.JavaScriptEnabled {
		return nil
	}
	return func() map[string]string {
		return map[string]string{nodes.JSCodeNodeType: nodes.JavaScriptDisabled}
	}
}

// defaultAgentMemorySessionsPerTenant bounds how many agent conversations one
// tenant may retain in the in-process memory store (ai.memory_store: memory).
// A workflow document cannot raise it. The database store is bounded per
// tenant by ai.max_memory_messages_per_tenant instead, besides each node's own
// window and age and the sweep.
const defaultAgentMemorySessionsPerTenant = 1000

// chatMemorySweepInterval is how often expired agent-memory turns are deleted
// from the database. A var so a test can shorten it; nothing else writes it.
var chatMemorySweepInterval = 15 * time.Minute

// agentMemoryStores is the conversation store the AI Agent's memory nodes use, with
// the in-process store kept beside it when that is the one chosen: only the
// in-process store has to be told about a deleted workflow or tenant, because
// the database store's rows go in the same transactions as the rest.
type agentMemoryStores struct {
	store   ai.Memory
	process *ai.BufferMemory
}

// tenantForgetter is nil unless conversations live in this process. Returned
// as a nil interface, not a nil pointer in one, so the purge skips the step.
func (memory agentMemoryStores) tenantForgetter() tenantpurge.SessionForgetter {
	if memory.process == nil {
		return nil
	}
	return memory.process
}

// workflowForgetter is the same for workflow deletion.
func (memory agentMemoryStores) workflowForgetter() handlers.SessionForgetter {
	if memory.process == nil {
		return nil
	}
	return memory.process
}

// buildAgentMemory picks the conversation store ai.memory_store names.
//
// The database store is shared by every process on the same database, so a
// session's turns read the same whichever worker runs them; its sweep runs in
// every process, safely, for the reason the execution pruner's does. The
// in-process store keeps the old behaviour, and is warned about where it is
// known to be wrong: a process started with --role api or worker is one of
// several, and each holds its own history of every session.
func buildAgentMemory(ctx context.Context, cfg config.AI, role processRole, db *database.DB, log *slog.Logger) (agentMemoryStores, error) {
	if cfg.MemoryStore == "memory" {
		if warning := inProcessMemoryWarning(role); warning != "" {
			log.Warn(warning, "key", "ai.memory_store", "env", "KILASFLOW_AI_MEMORY_STORE", "role", string(role))
		}
		// One tenant's chat volume is another tenant's memory pressure, so
		// each tenant keeps a bounded number of conversations and the
		// least-recently-touched session is evicted first.
		process, err := ai.NewBufferMemory(ai.Retention{}, nil,
			ai.WithPerTenantSessionLimit(defaultAgentMemorySessionsPerTenant))
		if err != nil {
			return agentMemoryStores{}, fmt.Errorf("configure agent memory: %w", err)
		}
		return agentMemoryStores{store: process, process: process}, nil
	}
	store, err := repository.NewChatMemoryStore(db.DB, ai.Retention{}, nil,
		repository.WithMessagesPerTenant(cfg.MaxMemoryMessagesPerTenant))
	if err != nil {
		return agentMemoryStores{}, fmt.Errorf("configure agent memory: %w", err)
	}
	startChatMemoryPruner(ctx, store, log)
	return agentMemoryStores{store: store}, nil
}

// inProcessMemoryWarning is the boot warning for in-process memory, or empty
// when this process may well be the only one. A process in the default role
// can still be one of several replicas, which no process can see from inside,
// so that case is documented rather than guessed at.
func inProcessMemoryWarning(role processRole) string {
	if role == processRoleBoth {
		return ""
	}
	return "agent memory is in-process (ai.memory_store: memory) while this server runs as one of several processes: " +
		"each process keeps its own history of every conversation, so consecutive turns of one session can see different histories, " +
		"and every history is lost on restart. Set ai.memory_store to database"
}

// startChatMemoryPruner deletes agent-memory turns whose node's maximum age
// has passed. Logged rather than fatal, like the execution pruner: a missed
// sweep costs disk until the next one, and stopping the server over it would
// cost the customer their automation.
func startChatMemoryPruner(ctx context.Context, store *repository.GORMChatMemoryStore, log *slog.Logger) {
	// Read before the goroutine starts, not inside it: a pruner left running
	// by one test must not read the variable while a later test sets it.
	interval := chatMemorySweepInterval
	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				pruned, err := store.PruneExpired(ctx, 0)
				if err != nil && ctx.Err() == nil {
					log.Error("pruning agent memory", "error", err)
				}
				if pruned > 0 {
					log.Info("pruned agent memory", "messages", pruned)
				}
			}
		}
	}()
}

// warnInterruptedPackReplaces says which packs an interrupted `kilasflow pack
// install --replace` left aside. The loader passes over them, so without this
// the server would start without a pack and say nothing.
func warnInterruptedPackReplaces(log *slog.Logger, dir string) {
	interrupted, err := nodepack.InterruptedReplaces(dir)
	if err != nil {
		log.Warn("what an interrupted pack install left in the packs directory could not be read", "dir", dir, "error", err)
	}
	for _, left := range interrupted {
		log.Warn(left.String(), "pack", left.Pack, "installed", left.Live)
	}
}

// warnBrokenPackReferences says what in the installed packs loads and cannot
// work: a delivery shape, a credential type or a template field that names
// nothing. `kilasflow pack install` refuses such a pack. One that is already
// here only gets this line, because a server that refused to start over it
// would stop every workflow that does not use it.
func warnBrokenPackReferences(log *slog.Logger, dir string) {
	packs, err := nodepack.ListPackDirs(dir)
	if err == nil {
		var issues []nodepack.Issue
		issues, err = nodepack.DirIssues(credentials.Default(), packs)
		for _, issue := range issues {
			log.Warn("part of a node pack cannot work: "+issue.Message, "pack", issue.File, "field", issue.Path)
		}
	}
	if err != nil {
		log.Warn("the installed node packs could not be checked", "dir", dir, "error", err)
	}
}

// databaseCeiling is the deployment's bound on what a SQL node's parameters
// may ask for, which a workflow document cannot raise.
func databaseCeiling(cfg config.SQLNodes) sqlnode.Ceiling {
	return sqlnode.Ceiling{MaxRows: cfg.MaxRows, MaxTimeout: cfg.MaxStatementTimeout}
}

func outboundPolicy(cfg config.OutboundHTTP) safehttp.Policy {
	policy := safehttp.DefaultPolicy()
	policy.AllowPrivateNetworks = cfg.AllowPrivateNetworks
	policy.AllowedHosts = append([]string(nil), cfg.AllowedHosts...)
	policy.AllowedPrivateEndpoints = append([]string(nil), cfg.AllowedPrivateEndpoints...)
	if cfg.MaxRedirects > 0 {
		policy.MaxRedirects = cfg.MaxRedirects
	}
	if cfg.MaxResponseBytes > 0 {
		policy.MaxResponseBytes = cfg.MaxResponseBytes
	}
	if cfg.Timeout > 0 {
		policy.Timeout = cfg.Timeout
	}
	return policy
}

// masterKey resolves the credential master key: from the external secrets
// manager when the secrets section names one, from the environment
// otherwise. The two absences stay distinguishable: nothing configured is
// ErrNoKey (boot continues with credential storage disabled), while a named
// but unreachable manager is ErrManagerUnreachable (boot refuses). A
// transient network error at boot silently disabling every credential would
// be worse than not starting, so the manager path never degrades into the
// no-key one.
func masterKey(ctx context.Context, cfg config.Config) ([]byte, credentials.KeyFormat, error) {
	if strings.TrimSpace(cfg.Secrets.ManagerAddr) == "" {
		return credentials.KeyFromEnvironmentFormat(cfg.Security.EncryptionKeyEnv)
	}
	policy := outboundPolicy(cfg.Outbound)
	provider, err := credentials.NewVaultProvider(
		cfg.Secrets.ManagerAddr, os.Getenv(cfg.Secrets.ManagerTokenEnv), policy)
	if err != nil {
		return nil, 0, fmt.Errorf("%w: %v", credentials.ErrManagerUnreachable, err)
	}
	if err := provider.Health(ctx); err != nil {
		return nil, 0, fmt.Errorf("%w: %v", credentials.ErrManagerUnreachable, err)
	}
	key, format, err := credentials.KeyFromManagerFormat(ctx, provider, cfg.Secrets.MasterKey)
	if err != nil {
		// Partial configuration is rejected by config.Validate, so a NoKey
		// here means the reference itself is empty: refusing beats running
		// an install whose operator believes the manager is in charge.
		if errors.Is(err, credentials.ErrNoKey) {
			return nil, 0, fmt.Errorf("secrets.master_key is required when secrets.manager_addr is set: %w", err)
		}
		return nil, 0, err
	}
	return key, format, nil
}

// loadCredentialKeys reads the credential master key and returns everything
// this process uses it for: the cipher that seals credentials and webhook
// lifecycle state, and the key that signs the OAuth Connect state.
//
// ErrNoKey passes through unchanged so the caller can start with credential
// storage disabled; any other error refuses the boot.
func loadCredentialKeys(ctx context.Context, cfg config.Config, log *slog.Logger) (masterKeys, error) {
	key, format, err := masterKey(ctx, cfg)
	if err != nil {
		return masterKeys{}, err
	}
	if strings.TrimSpace(cfg.Secrets.ManagerAddr) == "" {
		warnRawKey(log, format, "variable", cfg.Security.EncryptionKeyEnv)
	} else {
		warnRawKey(log, format, "secret", cfg.Secrets.MasterKey)
	}
	secondary, err := secondaryKey(cfg, log)
	if err != nil {
		return masterKeys{}, err
	}
	keys, err := credentialKeys(key, secondary)
	if err != nil {
		return masterKeys{}, err
	}
	// Legacy payloads carry no AAD, so while they open, a copy taken before
	// the reseal could open in another row. An operator who has resealed
	// everything refuses them for good.
	if cfg.Security.LegacySeals == config.LegacySealsRefuse {
		keys.cipher = keys.cipher.RefusingLegacySeals()
	}
	return keys, nil
}

// secondaryKey reads the rotation key: the previous master key, which opens
// what it sealed and seals nothing. It is read from the environment even when
// the primary comes from a secrets manager, because it is a temporary setting
// an operator adds for one rotation. Unset is the normal state and is not an
// error; a value that is not a key refuses the boot, since silently ignoring
// it would leave every row the old key sealed unreadable.
func secondaryKey(cfg config.Config, log *slog.Logger) ([]byte, error) {
	name := strings.TrimSpace(cfg.Security.SecondaryEncryptionKeyEnv)
	if name == "" {
		return nil, nil
	}
	key, format, err := credentials.KeyFromEnvironmentFormat(name)
	switch {
	case errors.Is(err, credentials.ErrNoKey):
		return nil, nil
	case err != nil:
		return nil, fmt.Errorf("secondary credential encryption key: %w", err)
	}
	warnRawKey(log, format, "variable", name)
	log.Info("a secondary credential encryption key is configured: it opens payloads it sealed and seals nothing",
		"variable", name)
	return key, nil
}

// unopenableHint says what to do about payloads no configured key opens. It
// names the variable the secondary key is read from, or the setting to point
// at one when the operator has cleared it, and the legacy-seals switch when
// that is what refused them.
func unopenableHint(cfg config.Config) string {
	hint := "configure the key that sealed them as the secondary encryption key"
	if variable := strings.TrimSpace(cfg.Security.SecondaryEncryptionKeyEnv); variable != "" {
		hint += " (" + variable + ")"
	} else {
		hint += " (set security.secondary_encryption_key_env, which is empty, to the variable holding it)"
	}
	hint += " and run -reseal-credentials again before removing it"
	if cfg.Security.LegacySeals == config.LegacySealsRefuse {
		hint += "; security.legacy_seals is refuse, so a payload sealed before v1 does not open under any key: set it to open for the reseal"
	}
	return hint
}

// warnOtherKey says at boot that the server runs with another key than the
// credentials were saved with. Otherwise the first sign of it is a run that
// fails, hours later. The server starts all the same: a person who lost the key
// for good has to be able to make the credentials again.
func warnOtherKey(ctx context.Context, cfg config.Config, store *repository.GORMCredentialStore, log *slog.Logger) {
	other, err := store.OpensNone(ctx)
	if err != nil {
		log.Warn("the encryption key was not checked against the stored credentials", "error", err)
	}
	if other {
		log.Error("the encryption key does not open the stored credentials: start the server with the key they were saved with, or edit each credential and enter its secrets again",
			"variable", cfg.Security.EncryptionKeyEnv, "security.legacy_seals", cfg.Security.LegacySeals)
	}
}

// resealCredentials is the -reseal-credentials pass: every credential and
// every captured webhook lifecycle value that is not sealed as v1 under the
// primary key is sealed again. It is safe to run while servers are serving —
// each write is a compare-and-swap — and safe to run twice.
//
// It fails when any payload could not be opened, because that means a key
// that sealed it is missing from the keyring, and removing the secondary key
// now would make that row unreadable for good.
func resealCredentials(ctx context.Context, cfg config.Config, db *database.DB, log *slog.Logger) error {
	keys, err := loadCredentialKeys(ctx, cfg, log)
	if err != nil {
		return fmt.Errorf("-reseal-credentials needs the credential encryption key: %w", err)
	}
	stored, err := repository.NewCredentialStore(db.DB, keys.cipher).Reseal(ctx)
	if err != nil {
		return err
	}
	log.Info("credentials resealed", "resealed", stored.Resealed, "current", stored.Current,
		"skipped", stored.Skipped, "unopenable", len(stored.Unopenable))
	captured, err := repository.NewWorkflowStore(db.DB).WithLifecycleState(keys.cipher).ResealLifecycleState(ctx)
	if err != nil {
		return err
	}
	log.Info("webhook lifecycle state resealed", "resealed", captured.Resealed, "current", captured.Current,
		"skipped", captured.Skipped, "unopenable", len(captured.Unopenable))
	unopenable := append(append([]string{}, stored.Unopenable...), captured.Unopenable...)
	for _, credentialID := range stored.Unopenable {
		log.Error("credential payload could not be opened with the configured keys", "credential", credentialID)
	}
	for _, route := range captured.Unopenable {
		log.Error("webhook lifecycle state could not be opened with the configured keys", "row", route)
	}
	if len(unopenable) > 0 {
		return fmt.Errorf("%d sealed payloads could not be opened with the configured keys: %s",
			len(unopenable), unopenableHint(cfg))
	}
	return nil
}

// credentialKeys derives the credential cipher and the OAuth signing key from
// the master key, with the rotation key, when there is one, as the cipher's
// secondary.
//
// The signing key is an HKDF output of the master key rather than the master
// key itself: the state and PKCE verifier it makes travel through URLs and
// cookies, and nothing computed from them should have touched the key that
// seals every stored secret. A Connect popup that is open while this key
// changes — at the upgrade that introduced the derivation, or at a rotation —
// fails once and the user presses Connect again.
func credentialKeys(master, secondary []byte) (masterKeys, error) {
	var older [][]byte
	if len(secondary) > 0 {
		older = append(older, secondary)
	}
	cipher, err := credentials.NewCipher(master, older...)
	if err != nil {
		return masterKeys{}, err
	}
	oauthKey, err := credentials.DeriveKey(master, credentials.OAuthStateKeyInfo)
	if err != nil {
		return masterKeys{}, fmt.Errorf("derive the oauth signing key: %w", err)
	}
	sessionKey, err := credentials.DeriveKey(master, sessionKeyInfo)
	if err != nil {
		return masterKeys{}, fmt.Errorf("derive the session signing key: %w", err)
	}
	return masterKeys{cipher: cipher, oauthState: oauthKey, sessions: sessionKey}, nil
}

// signingKeyFromEnvironment reads a 32-byte key the way the master key is read
// and warns when it is a raw string. The embed and auth signing keys go
// through it.
func signingKeyFromEnvironment(name string, log *slog.Logger) ([]byte, error) {
	key, format, err := credentials.KeyFromEnvironmentFormat(name)
	if err != nil {
		return nil, err
	}
	warnRawKey(log, format, "variable", name)
	return key, nil
}

// warnRawKey says, once per key at boot, that a key is a 32-character string
// used as its own bytes. It is accepted — refusing it would lock the
// installation out of everything sealed under it — but a typed passphrase is
// not 256 bits of randomness, and the fix is a generated key and a rotation.
// The key itself is never logged.
func warnRawKey(log *slog.Logger, format credentials.KeyFormat, attrs ...any) {
	if format != credentials.KeyFormatRaw {
		return
	}
	log.Warn("key holds a 32-character string used as raw key bytes, not a generated key: "+
		"generate one with openssl rand -base64 32 and rotate to it", attrs...)
}

// workflowEnvironment is the allowlist behind the `$env` expression root.
//
// Only variables under KILASFLOW_WORKFLOW_ENV_ are exposed, so a workflow can
// never read the database DSN or the credential master key out of the process
// environment.
func workflowEnvironment() map[string]string {
	const prefix = "KILASFLOW_WORKFLOW_ENV_"
	exposed := map[string]string{}
	for _, entry := range os.Environ() {
		name, value, found := strings.Cut(entry, "=")
		if !found {
			continue
		}
		if key, ok := strings.CutPrefix(name, prefix); ok && key != "" {
			exposed[key] = value
		}
	}
	return exposed
}

// newLogger builds the structured logger described by the configuration.
//
// It also installs the result as the process default. Two things need it:
// configuration warnings are emitted while the config is being loaded — before
// this function could return one — and a handler that logs its own internal
// failure has no logger threaded to it, only a request context. Without the
// default they would land on stderr in a different shape from every other line,
// which is exactly the line an operator would then fail to find.
func newLogger(cfg config.Log) *slog.Logger {
	level, _ := parseLevel(cfg.Level)
	opts := &slog.HandlerOptions{Level: level}

	var handler slog.Handler
	if cfg.Format == "json" {
		handler = slog.NewJSONHandler(os.Stdout, opts)
	} else {
		handler = slog.NewTextHandler(os.Stdout, opts)
	}

	logger := slog.New(handler)
	slog.SetDefault(logger)
	if _, known := parseLevel(cfg.Level); !known {
		logger.Warn("log.level is not a level, so the server logs from info up",
			"level", cfg.Level, "use", "debug, info, warn or error")
	}
	return logger
}

// installBootLogger makes the process default the text handler newLogger
// builds, until newLogger replaces it.
//
// The configuration warns while it is being read, before the configured logger
// exists. Through slog's built-in default those lines read
// `2026/09/26 23:45:59 WARN ...` on stderr, unlike every `time=... level=...`
// line after them, so the one saying a setting was ignored was the line a
// collector parsed differently. A JSON deployment is answered by the config
// package itself, which knows the merged format by then.
func installBootLogger(out io.Writer) {
	slog.SetDefault(slog.New(slog.NewTextHandler(out, nil)))
}

// parseLevel reads log.level, and says whether it is one. Anything else is info:
// a misspelled level must not keep a server from starting.
func parseLevel(level string) (slog.Level, bool) {
	if level == "" {
		return slog.LevelInfo, true
	}
	var parsed slog.Level
	if err := parsed.UnmarshalText([]byte(level)); err != nil {
		return slog.LevelInfo, false
	}

	return parsed, true
}

// credentialLookup resolves a credential under one tenant, for edit-time option
// loading. It is scoped at construction so a request naming another tenant's
// credential resolves to nothing rather than to a secret.
type credentialLookup struct {
	store  repository.CredentialRepository
	tenant repository.TenantScope
}

func (lookup credentialLookup) Resolve(ctx context.Context, credentialID string) (credentials.Record, map[string]string, error) {
	return lookup.store.Resolve(ctx, lookup.tenant, credentialID)
}

// newMetricsRegistry builds the observability registry the configuration asks
// for: nil when the endpoint is off, which is the deployment where nothing
// about the server's own behaviour is exposed.
func newMetricsRegistry(cfg config.Config) *metrics.Registry {
	if !cfg.Metrics.Enabled {
		return nil
	}
	return metrics.NewRegistry(cfg.Metrics.TenantLabel, cfg.Metrics.TopTenants)
}

// metricsObserver hands a registry to a dependency that reports through the
// Observer interface, keeping the typed-nil trap out of the wiring: a nil
// *metrics.Registry boxed into the interface would not read as nil to the
// dependency, and the first report would dereference it.
func metricsObserver(registry *metrics.Registry) metrics.Observer {
	if registry == nil {
		return nil
	}
	return registry
}

// startMetricsListener serves the text exposition format on the configuration's
// own listener, never on the public API.
//
// It runs for every process role, deliberately: the workers are where
// executions actually run, and a metrics endpoint that only existed on the API
// process would report a split deployment's least interesting half. The
// listener is the security boundary — the series carry tenant labels and queue
// depths, which are the operator's to share — which is why the default bind is
// loopback and enabling it at all is the operator's decision.
//
// A helper rather than a call site in run() for the same reason
// startWebhookHandler is: cmd/kilasflow/main.go is a cross-ticket contention
// file, and the switch plus the boot line live in one function a merge cannot
// drop half of. TestMetricsListenerIsWiredAtBoot drives it.
func startMetricsListener(ctx context.Context, cfg config.Config, registry *metrics.Registry, log *slog.Logger) *http.Server {
	if !cfg.Metrics.Enabled {
		return nil
	}
	address := fmt.Sprintf("%s:%d", cfg.Metrics.Host, cfg.Metrics.Port)
	server := &http.Server{
		Addr:              address,
		Handler:           metrics.Handler(registry),
		ReadHeaderTimeout: cfg.Server.ReadHeaderTimeout,
	}
	// Bound synchronously rather than inside the goroutine: an address this
	// process cannot have is a boot problem the caller learns now, and a
	// scraper never sees a refused connection on a listener that believed it
	// was up.
	listener, err := net.Listen("tcp", address)
	if err != nil {
		log.Error("the metrics endpoint could not bind", "addr", address, "error", err)
		return nil
	}
	go func() {
		log.Info("metrics endpoint listening", "addr", address, "tenant_label", cfg.Metrics.TenantLabel)
		if err := server.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Error("the metrics listener failed", "addr", address, "error", err)
		}
	}()
	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		if err := server.Shutdown(shutdownCtx); err != nil {
			log.Error("the metrics listener did not shut down cleanly", "error", err)
		}
	}()
	return server
}

// tenantLoad is the per-tenant read the tenant load gauges take: the
// execution store's two counts, as an interface so the wiring can be tested
// without a database.
type tenantLoad interface {
	QueuedByTenant(ctx context.Context) (map[string]int64, error)
	InProgressByTenant(ctx context.Context) (map[string]int64, error)
}

// registerTenantLoadGauges adds the two gauges that say whose work is waiting
// and whose is running: queued and in-progress executions per tenant, read
// from the database at scrape time. They render only with the tenant label on
// or top, like every other tenant series; with it off the deployment-wide
// queue depth already says everything they could.
func registerTenantLoadGauges(registry *metrics.Registry, load tenantLoad) error {
	gauges := []struct {
		name, help string
		read       func(context.Context) (map[string]int64, error)
	}{
		{"kilasflow_tenant_executions_queued",
			"Executions waiting for a worker, per tenant. Read from the database at scrape time.",
			load.QueuedByTenant},
		{"kilasflow_tenant_executions_in_progress",
			"Top-level executions running or being cancelled, per tenant, across every process: the load the concurrency quota and fair claiming count.",
			load.InProgressByTenant},
	}
	for _, gauge := range gauges {
		read := gauge.read
		if err := registry.RegisterTenantGauge(gauge.name, gauge.help, func(ctx context.Context) (map[string]float64, error) {
			counts, err := read(ctx)
			if err != nil {
				return nil, err
			}
			values := make(map[string]float64, len(counts))
			for tenant, count := range counts {
				values[tenant] = float64(count)
			}
			return values, nil
		}); err != nil {
			return fmt.Errorf("register the %s gauge: %w", gauge.name, err)
		}
	}
	return nil
}

// watchEventStreams has the registry report the event streams this process
// holds, those it turns away and lets go, and the events sent to them.
func watchEventStreams(registry *metrics.Registry, streams *eventstream.Hub) error {
	streams.WatchedBy(registry)
	if err := registry.RegisterGauge("kilasflow_event_streams_open",
		"Event streams this process holds open right now.",
		func(context.Context) (float64, error) { return float64(streams.Open()), nil }); err != nil {
		return fmt.Errorf("register the open event streams gauge: %w", err)
	}
	if err := registry.RegisterGauge("kilasflow_event_stream_capacity",
		"The webhook.max_streams this process was started with.",
		func(context.Context) (float64, error) { return float64(streams.Capacity()), nil }); err != nil {
		return fmt.Errorf("register the event stream capacity gauge: %w", err)
	}
	if err := registry.RegisterTenantGauge("kilasflow_tenant_event_streams_open",
		"Event streams this process holds open right now, per tenant.",
		func(context.Context) (map[string]float64, error) {
			open := map[string]float64{}
			for tenant, count := range streams.OpenByTenant() {
				open[tenant] = float64(count)
			}
			return open, nil
		}); err != nil {
		return fmt.Errorf("register the tenants' event streams gauge: %w", err)
	}
	return nil
}

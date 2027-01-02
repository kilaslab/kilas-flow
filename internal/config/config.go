// Package config loads kilasflow configuration from defaults, an optional YAML
// file, and KILASFLOW_* environment variables, in that order of increasing
// precedence.
package config

import (
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net"
	"net/url"
	"os"
	"reflect"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/knadh/koanf/parsers/yaml"
	"github.com/knadh/koanf/providers/env"
	"github.com/knadh/koanf/providers/file"
	"github.com/knadh/koanf/providers/structs"
	"github.com/knadh/koanf/v2"

	"github.com/kilaslab/kilas-flow/internal/datetime"
	"github.com/kilaslab/kilas-flow/internal/embed"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
)

// EnvPrefix is the prefix for environment overrides, e.g. KILASFLOW_SERVER_PORT.
const EnvPrefix = "KILASFLOW_"

// Config is the root configuration document.
//
// Every section below is one word long, and that is a load-bearing rule, not a
// style: envKeyToPath treats the first underscore after KILASFLOW_ as the
// section separator, so a section named `outbound_http` or `workflow_history`
// could never be reached by an environment override. Name any new section a
// single word or KILASFLOW_* overrides for it will silently do nothing.
//
// Precedence is defaults, then the YAML file, then KILASFLOW_* environment
// variables. The reference page and config.example.yaml are generated from
// these structs by scripts/config-reference.go — edit the comments here and
// regenerate, never the outputs by hand.
type Config struct {
	Server        Server        `koanf:"server"`
	Database      Database      `koanf:"database"`
	Datastore     Datastore     `koanf:"datastore"`
	Security      Security      `koanf:"security"`
	Secrets       Secrets       `koanf:"secrets"`
	Auth          Auth          `koanf:"auth"`
	Outbound      OutboundHTTP  `koanf:"outbound"`
	Webhook       Webhook       `koanf:"webhook"`
	Endpoints     Endpoints     `koanf:"endpoints"`
	Metrics       Metrics       `koanf:"metrics"`
	RateLimit     RateLimit     `koanf:"ratelimit"`
	Embed         Embed         `koanf:"embed"`
	Branding      Branding      `koanf:"branding"`
	Execution     Execution     `koanf:"execution"`
	History       History       `koanf:"history"`
	Idempotency   Idempotency   `koanf:"idempotency"`
	Notifications Notifications `koanf:"notifications"`
	SQL           SQLNodes      `koanf:"sql"`
	Credential    Credential    `koanf:"credential"`
	Binary        Binary        `koanf:"binary"`
	Files         Files         `koanf:"files"`
	Packs         Packs         `koanf:"packs"`
	Nodes         Nodes         `koanf:"nodes"`
	Google        Google        `koanf:"google"`
	Log           Log           `koanf:"log"`
	Sidecar       Sidecar       `koanf:"sidecar"`
	Code          Code          `koanf:"code"`
	AI            AI            `koanf:"ai"`
	CodingAgent   CodingAgent   `koanf:"codingagent"`
	Commands      Commands      `koanf:"commands"`
	MCP           MCP           `koanf:"mcp"`
	Updates       Updates       `koanf:"updates"`

	// runsSet and poolSet are what an operator set of execution.max_concurrent and
	// the connections to the database, for LowerRuns.
	runsSet bool
	poolSet Database
}

// Updates configures how the server learns of newer versions.
type Updates struct {
	// Check has the server ask api.github.com once a day for the newest release
	// and for published security faults. What it finds is in its log and in the
	// dashboard. GitHub sees the address the question comes from, and nothing
	// about the server. Nothing is installed. Off, it asks only when somebody
	// presses the button in Settings or runs `kilasflow updates check`.
	// Env: KILASFLOW_UPDATES_CHECK. Default: false.
	Check bool `koanf:"check"`
}

// MCP configures the address AI agents connect to, /mcp on this server.
type MCP struct {
	// Enabled says whether the server answers agents at /mcp.
	//
	// An agent reaches nothing there without an API key that has scopes, and
	// then only what the same key may do through the API. A server that asks
	// nobody to sign in does not answer agents, whatever this says.
	Enabled bool `koanf:"enabled"`
	// OAuth lets an app sign in to /mcp instead of bringing a key, which is the
	// only way in that Claude, ChatGPT and OpenAI Dots have. Somebody with an
	// account here opens the app's request in the browser, sees where the answer
	// goes and chooses what the app may do. Settings lists the connected apps.
	//
	// Any app may ask, so the page to do it on is open to whoever can reach this
	// server. It needs server.public_url with https, or http on localhost.
	//
	// Turning it off takes the access of the connected apps away until it is on
	// again. Settings goes on listing them, so that you can disconnect them.
	OAuth bool `koanf:"oauth"`
}

// validateMCPOAuth refuses a sign-in for apps that could not work. All its
// addresses are made from server.public_url, and what goes through them opens a
// workspace, so nobody on the way may read it.
func (c Config) validateMCPOAuth() error {
	if !c.MCP.OAuth {
		return nil
	}
	if !c.MCP.Enabled {
		return errors.New("mcp.oauth lets apps sign in to /mcp, which mcp.enabled turns off: turn mcp.enabled on, or mcp.oauth off")
	}
	address := strings.TrimSpace(c.Server.PublicURL)
	if address == "" {
		return errors.New("mcp.oauth needs server.public_url, the https address apps reach this server at, such as https://flows.example.com")
	}
	parsed, err := url.Parse(address)
	switch {
	case err != nil:
		return fmt.Errorf("server.public_url: %w", err)
	case parsed.Scheme != "https" && !isLoopbackHost(parsed.Hostname()):
		return fmt.Errorf("mcp.oauth needs server.public_url to start with https (http only on localhost), and it is %q", address)
	// A bare ? or # is no part of what url.Parse returns, and would end up in
	// the middle of every address made from this one.
	case strings.Trim(parsed.Path, "/") != "", strings.ContainsAny(address, "?#"):
		return fmt.Errorf("mcp.oauth needs server.public_url without a path, ? or #, and it is %q", address)
	case !embed.IsPlainHost(parsed.Host) || isUnspecifiedHost(parsed.Hostname()):
		return fmt.Errorf("mcp.oauth needs server.public_url with the host name apps reach this server at, such as https://flows.example.com, and it is %q", address)
	}
	return nil
}

// isUnspecifiedHost says whether a host is an address a server listens on and
// nobody can go to.
func isUnspecifiedHost(host string) bool {
	ip := net.ParseIP(host)
	return ip != nil && ip.IsUnspecified()
}

func isLoopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// Server holds HTTP listener settings.
type Server struct {
	// Host is the interface to bind, e.g. "0.0.0.0" or "127.0.0.1".
	// Env: KILASFLOW_SERVER_HOST. Default: "0.0.0.0".
	Host string `koanf:"host"`
	// Port is the TCP port to listen on. Must be 1-65535.
	// Env: KILASFLOW_SERVER_PORT. Default: 8080.
	Port int `koanf:"port"`
	// PublishedOn is the address and port this server is reached at when a
	// container hides them, as "address:port". compose.yaml sets it to what it
	// publishes; set it yourself only if you write your own.
	//
	// It names the links in the log. And on a new server it says whether only
	// this computer can reach the port: the visitor who creates the owner
	// account needs no code from the log if that address is a loopback one.
	//
	// Leave it empty when the container uses the host's network: nothing is
	// published then, and the server sees its visitors itself.
	PublishedOn string `koanf:"published_on"`
	// ReadHeaderTimeout bounds reading one request's headers.
	// Env: KILASFLOW_SERVER_READ_HEADER_TIMEOUT. Default: 10s.
	ReadHeaderTimeout time.Duration `koanf:"read_header_timeout"`
	// ShutdownTimeout bounds graceful drain on SIGINT/SIGTERM, counted from
	// the signal. Workers stop claiming at once; runs already executing keep
	// going until the window closes less a settle margin of min(2s, a quarter
	// of it), and are then cancelled and written as cancelled with their
	// lease released. 0 cancels in-flight runs at once without waiting for
	// them to settle: one still unwritten when the process exits keeps its
	// lease until it expires and is then reclaimed, as after a crash.
	// A webhook that holds its caller until the workflow answers keeps waiting
	// through the drain, stopping a quarter of the window (at most one second)
	// before it ends; a caller whose run has not answered by then gets 503.
	// Env: KILASFLOW_SERVER_SHUTDOWN_TIMEOUT. Default: 15s.
	ShutdownTimeout time.Duration `koanf:"shutdown_timeout"`

	// PublicURL is how this instance is reachable from the internet, without a
	// trailing slash. A webhook lifecycle hook has to tell a remote service
	// where to deliver, and the listen address is not that: an instance behind
	// a proxy or a tunnel binds one address and is reached at another. A value
	// that is no absolute http or https URL stops the server from starting.
	//
	// Empty disables self-registration rather than guessing, because a bot
	// registered against a wrong address receives nothing and reports success.
	//
	// It is also this instance's own origin, which the embedded editor's saves
	// and runs and a hosted chat page's messages carry. Empty takes that from
	// the request's scheme and Host, so behind a proxy that rewrites Host an
	// embedded editor cannot save or run, and a hosted chat with allowed
	// origins refuses its own page, until this is set. Set it on an
	// internet-facing instance: without it, any name that resolves to this
	// instance counts as its own origin.
	PublicURL string `koanf:"public_url"`
}

// Addr returns the host:port the server binds to.
func (s Server) Addr() string {
	return fmt.Sprintf("%s:%d", s.Host, s.Port)
}

// Database selects and configures the internal persistence backend.
//
// This is kilasflow's own storage. It is deliberately unrelated to the SQL nodes a
// workflow may use, which are configured through credentials.
type Database struct {
	// Driver selects the backend: "sqlite" (default, zero infrastructure) or
	// "postgres". Anything else is refused at boot.
	// Env: KILASFLOW_DATABASE_DRIVER. Default: "sqlite".
	Driver string `koanf:"driver"`
	// DSN is the connection string. A SQLite path (a file that is created with
	// its parent directories if missing) or a PostgreSQL URL.
	// Required: boot fails when it is empty.
	// Env: KILASFLOW_DATABASE_DSN. Default: "./data/kilasflow.db".
	DSN string `koanf:"dsn"`

	// TablePrefix namespaces every KilasFlow table, index and constraint for
	// a database shared with another application: with "kflow_" the install
	// owns kflow_workflows instead of workflows, and coexists with a host
	// schema that already has its own workflows table and an index literally
	// named idx_workflows_tenant_updated.
	//
	// Empty (the default) leaves every identifier exactly as it is today, so
	// an existing install upgrades untouched. A non-empty prefix must be
	// lowercase letters, digits and underscores ending in an underscore, and
	// at most 16 characters (MaxTablePrefixLength) so every identifier stays within
	// PostgreSQL's 63-byte limit. It is fixed for the life of an install:
	// starting with a different prefix than the database already holds
	// refuses to boot rather than creating a second empty schema alongside
	// the populated one. A prefix is a naming convention, not access
	// control: anything holding this connection can still read every
	// prefixed table.
	// Env: KILASFLOW_DATABASE_TABLE_PREFIX. Default: "".
	TablePrefix string `koanf:"table_prefix"`

	// CopyBeforeUpgrade keeps a copy of a SQLite database before a new version
	// changes it, beside it and with `.before-upgrade-` and the schema version
	// at the end of its name. Only the newest copy is kept. None is made on a
	// disk with too little room, or on PostgreSQL.
	// Env: KILASFLOW_DATABASE_COPY_BEFORE_UPGRADE. Default: true.
	CopyBeforeUpgrade bool `koanf:"copy_before_upgrade"`

	// MaxOpenConns and MaxIdleConns size the connection pool. Zero on either
	// means "work one out", which PoolSize does from the driver and the
	// configured execution concurrency — see it for the sizes and for why they
	// cannot be constants in Default().
	MaxOpenConns int `koanf:"max_open_conns"`
	// MaxIdleConns caps idle connections kept warm. Zero follows MaxOpenConns:
	// an idle bound lower than open churns a TLS handshake and a backend fork
	// per query exactly when the server is busiest.
	MaxIdleConns int `koanf:"max_idle_conns"`
}

// Datastore bounds the data tables a tenant may build. A datastore is a real
// table created by runtime DDL inside the operator's own database, so an
// unbounded one hands a host application's end users the ability to grow
// unbounded tables inside a production database. Every bound refuses the
// write and evicts nothing.
//
// The section name is one word for the same reason Outbound, SQL and Binary
// are: envKeyToPath treats the first underscore as the section separator, so
// a two-word section could never be set from the environment.
//
// The defaults repeat datastore.DefaultLimits rather than importing them:
// the datastore package imports this one for MaxTablePrefixLength, so the
// import would be a cycle. A test in the datastore package pins the two
// together.
type Datastore struct {
	// MaxDatastoresPerTenant caps how many data tables one tenant may own.
	// Env: KILASFLOW_DATASTORE_MAX_DATASTORES_PER_TENANT. Default: 100.
	MaxDatastoresPerTenant int `koanf:"max_datastores_per_tenant"`
	// MaxColumnsPerDatastore caps the user columns of one data table.
	// Env: KILASFLOW_DATASTORE_MAX_COLUMNS_PER_DATASTORE. Default: 100.
	MaxColumnsPerDatastore int `koanf:"max_columns_per_datastore"`
	// MaxRowsPerDatastore caps the rows of one data table.
	// Env: KILASFLOW_DATASTORE_MAX_ROWS_PER_DATASTORE. Default: 100000.
	MaxRowsPerDatastore int `koanf:"max_rows_per_datastore"`
	// MaxValueBytes caps one unbounded value: a string or raw bytes. Numbers,
	// booleans and dates bind fixed-width and are exempt.
	// Env: KILASFLOW_DATASTORE_MAX_VALUE_BYTES. Default: 1048576.
	MaxValueBytes int `koanf:"max_value_bytes"`
	// MaxFileBytes bounds one file uploaded to a data table's file column.
	// binary.max_bytes bounds it too: the smaller of the two applies. File
	// columns need binary storage (binary.root); without it they cannot be
	// created.
	// Env: KILASFLOW_DATASTORE_MAX_FILE_BYTES. Default: 10485760 (10 MiB).
	MaxFileBytes int64 `koanf:"max_file_bytes"`
}

// MaxTablePrefixLength caps Database.TablePrefix so that the longest table,
// index or constraint identifier the migrations create still fits
// PostgreSQL's 63-byte limit once prefixed. Identifiers are ASCII by
// validation, so characters and bytes coincide. The budget also leaves room
// for the per-datastore tables a later milestone creates at run time, whose
// names this ticket never sees: lengthen this only after re-measuring every
// identifier the migrations define.
const MaxTablePrefixLength = 16

// Pool sizing bounds, used when the operator has set neither key.
const (
	// poolHeadroom is reserved for everything that is not an execution worker:
	// the scheduler, the history sweeper, the execution pruner, the webhook
	// receiver and every API request. Without it a burst of runs starves the
	// endpoint the operator is watching those runs from.
	poolHeadroom = 5
	// minimumPoolSize keeps a single-worker install from serialising its whole
	// API behind that one execution.
	minimumPoolSize = 4
	// maximumDerivedPoolSize stays well under PostgreSQL's stock
	// max_connections of 100, which several KilasFlow processes and whatever
	// else uses that server all draw on. A derived default that cannot connect
	// is worse than one that is a little small, so a deployment that really
	// wants more sets max_open_conns itself.
	maximumDerivedPoolSize = 50
)

// PoolSize returns the open and idle connection counts for this database,
// deriving whichever the operator left unset from maxConcurrent.
//
// SQLite derives to one because database.Open pins it there regardless: the
// single-writer pin and the WAL pragma set are a pair, and a configuration
// reporting fifteen while the pool holds one sends an operator hunting the
// wrong thing. Everything else follows the worker count, because "PostgreSQL
// unlocks concurrency" is only true if the workers have connections to run on.
func (d Database) PoolSize(maxConcurrent int) (open, idle int) {
	open, idle = d.MaxOpenConns, d.MaxIdleConns
	if open <= 0 {
		if d.Driver == "sqlite" {
			open = 1
		} else {
			open = min(max(maxConcurrent+poolHeadroom, minimumPoolSize), maximumDerivedPoolSize)
		}
	}
	if idle <= 0 {
		// Idle matches open rather than sitting at some fraction of it. A pool
		// whose idle bound is lower spends a sustained burst opening a
		// connection, using it once and destroying it, which costs a TLS
		// handshake and a backend fork per query at exactly the moment the
		// server is busiest. ConnMaxLifetime still recycles them.
		idle = open
	}
	return open, idle
}

// validateTablePrefix rejects a table prefix that would build identifiers
// PostgreSQL refuses or silently truncates. Truncation is the hazard, not
// refusal: past byte 63 two names that differ only at the tail collapse into
// one, and CREATE INDEX IF NOT EXISTS then skips the second without complaint
// while the constraint it was meant to enforce never exists.
// validatePublicURL refuses a server.public_url that names no http(s) origin.
//
// The value is this instance's own origin wherever one is compared — the
// embedded editor's saves, a hosted chat page's messages, KilasFlow user auth
// on a chat — and a value with no scheme or host (flows.example, ftp://…,
// https://) reads as no origin at all, so every one of those checks would
// refuse the instance's own pages with nothing in the log to say why.
func validatePublicURL(raw string) error {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" || parsed.User != nil {
		return fmt.Errorf("server.public_url %q must be an absolute http or https URL, such as https://flows.example.com", raw)
	}
	return nil
}

func validateTablePrefix(prefix string) error {
	if prefix == "" {
		return nil
	}
	if len(prefix) > MaxTablePrefixLength {
		return fmt.Errorf("database.table_prefix %q is %d characters, longer than the maximum %d", prefix, len(prefix), MaxTablePrefixLength)
	}
	if !strings.HasSuffix(prefix, "_") {
		return fmt.Errorf("database.table_prefix %q must end in an underscore", prefix)
	}
	for _, character := range prefix {
		switch {
		case character >= 'a' && character <= 'z',
			character >= '0' && character <= '9',
			character == '_':
		default:
			return fmt.Errorf("database.table_prefix %q must hold only lowercase letters, digits and underscores", prefix)
		}
	}
	return nil
}

// Security holds secret-material settings.
type Security struct {
	// EncryptionKeyEnv names the environment variable holding the AES-256-GCM
	// master key used to encrypt stored credentials. The key itself is never
	// read from the config file.
	//
	// Optional at boot: when the named variable holds no key the server still
	// starts and still runs workflows, but credential storage is disabled —
	// reads and writes report unconfigured. Generate one before storing
	// anything (openssl rand -base64 32). The key is never used directly:
	// payloads are sealed under an HKDF-derived key and bound to their tenant,
	// id and type. To change it, follow the key rotation procedure
	// (security.secondary_encryption_key_env and -reseal-credentials);
	// replacing it outright makes every credential already stored
	// undecryptable.
	// Env: KILASFLOW_SECURITY_ENCRYPTION_KEY_ENV.
	// Default: "KILASFLOW_ENCRYPTION_KEY".
	EncryptionKeyEnv string `koanf:"encryption_key_env"`
	// SecondaryEncryptionKeyEnv names the environment variable holding the
	// previous master key during a key rotation. It opens payloads sealed
	// under that key and never seals one: every write uses the primary key.
	// It is read from the environment even when the primary key comes from a
	// secrets manager. Leave the variable unset outside a rotation; once
	// `kilasflow -reseal-credentials` reports no row left to reseal, unset it.
	// Env: KILASFLOW_SECURITY_SECONDARY_ENCRYPTION_KEY_ENV.
	// Default: "KILASFLOW_ENCRYPTION_KEY_SECONDARY".
	SecondaryEncryptionKeyEnv string `koanf:"secondary_encryption_key_env"`
	// LegacySeals decides whether credential payloads sealed before payloads
	// were versioned still open: "open" or "refuse". Such a payload is not
	// bound to its row, so while it opens, a copy of it taken before
	// `kilasflow -reseal-credentials` upgraded the stored rows — a dump, a
	// backup, a replica — could be placed in another row and open there.
	// Keep "open" until a reseal reports nothing left to reseal, then set
	// "refuse" so no legacy payload opens again under any key.
	// Env: KILASFLOW_SECURITY_LEGACY_SEALS.
	// Default: "open".
	LegacySeals string `koanf:"legacy_seals"`
}

// The two values security.legacy_seals takes.
const (
	LegacySealsOpen   = "open"
	LegacySealsRefuse = "refuse"
)

// Google holds the optional platform Google Cloud OAuth client. Tenants can
// still paste their own client id and secret on a credential; empty fields
// here mean Connect only works when the credential itself carries a client.
type Google struct {
	// ClientID is the platform Google Cloud OAuth client id. Empty means every
	// tenant must supply their own on the credential.
	// Env: KILASFLOW_GOOGLE_CLIENT_ID. Default: "".
	ClientID string `koanf:"client_id"`
	// ClientSecretEnv names the environment variable holding the platform
	// Google Cloud OAuth client secret. The secret itself is never read from
	// the config file.
	// Env: KILASFLOW_GOOGLE_CLIENT_SECRET_ENV.
	// Default: "KILASFLOW_GOOGLE_CLIENT_SECRET".
	ClientSecretEnv string `koanf:"client_secret_env"`
}

// Secrets sources the credential master key from an external secrets manager
// instead of the process environment.
//
// The koanf section is a single word for the same reason Outbound is:
// envKeyToPath treats the first underscore as the section separator, so a
// section named `secret_manager` could never be reached by an environment
// override.
//
// All empty (the default) leaves the environment path exactly as before: the
// manager is only consulted when an address is set, and a set address with
// no token variable or no master-key reference refuses to boot rather than
// silently running with credential storage disabled.
type Secrets struct {
	// ManagerAddr is the secrets manager address, e.g. Vault's
	// "https://vault.internal:8200". Empty disables the manager path.
	// Env: KILASFLOW_SECRETS_MANAGER_ADDR. Default: "".
	ManagerAddr string `koanf:"manager_addr"`
	// ManagerTokenEnv names the environment variable holding the manager
	// token. The token itself is never read from the config file, for the
	// same reason the credential master key is not: a file is copied, an
	// environment is not.
	// Env: KILASFLOW_SECRETS_MANAGER_TOKEN_ENV. Default: "".
	ManagerTokenEnv string `koanf:"manager_token_env"`
	// MasterKey is the reference (path) of the credential master key inside
	// the manager, e.g. "prod/master-key". It decodes exactly like the
	// environment path — base64, hex, or raw 32 bytes — so a key can move
	// from one source to the other without being re-encoded.
	// Env: KILASFLOW_SECRETS_MASTER_KEY. Default: "".
	MasterKey string `koanf:"master_key"`
}

// Auth turns identity on and describes how the first account is created.
//
// The koanf section is a single word for the same reason Outbound is:
// envKeyToPath treats the first underscore as the section separator, so a
// section named `auth_session` could never be reached by an environment
// override.
type Auth struct {
	// Enabled says whether this server asks for a sign-in: auto, true or false.
	//
	// auto leaves it to the server. A new one asks its first visitor to create
	// the owner account and requires a sign-in from then on. One that was
	// already in use without accounts keeps working as it did, and invites its
	// operator to create that account, which turns sign-in on.
	//
	// true always requires one, and false never does: with false, anyone who
	// can reach the port owns the server.
	Enabled AuthMode `koanf:"enabled"`
	// SigningKeyEnv names the environment variable holding the session and
	// stream-ticket signing key: exactly 32 bytes, encoded as base64, hex, or
	// raw bytes (`openssl rand -base64 32`). Like the credential and embed keys,
	// it never comes from the config file.
	//
	// You need no key of your own. Without one the server derives it from the
	// credential encryption key, or, when there is none of those either, makes
	// one up and keeps it in the database. Set it to be able to change it, which
	// signs everybody out.
	//
	// It is deliberately a different variable from the embed key. One key
	// signing both would mean a forged value of either kind could be presented
	// as the other the moment either payload grew a field the other's parser
	// also accepts.
	SigningKeyEnv string `koanf:"signing_key_env"`
	// SessionTTL is how long a dashboard login lasts. Sessions are stateless,
	// so this is also the longest a stolen session cookie keeps working: there
	// is no server-side revocation to cut it short.
	SessionTTL time.Duration `koanf:"session_ttl"`
	// CookieInsecure always drops the Secure attribute and the __Host- prefix
	// from the session cookie.
	//
	// You should not need it. A sign-in over HTTPS gets the protected cookie,
	// and one over plain HTTP gets the unprotected one, because a browser keeps
	// no other there. Setting this gives up the protection over HTTPS too.
	CookieInsecure bool `koanf:"cookie_insecure"`
	// BootstrapTenant is the tenant a fresh installation creates.
	BootstrapTenant string `koanf:"bootstrap_tenant"`
	// BootstrapEmail is the address of the first account, for a server nobody
	// opens in a browser. It is created once and only on an installation that
	// has none: a deployment that already has users is
	// never handed another owner by an environment variable somebody forgot to
	// remove.
	BootstrapEmail string `koanf:"bootstrap_email"`
	// BootstrapPasswordEnv names the variable holding the first account's
	// password, which needs at least 8 characters. The password never comes
	// from the file, and it is used once.
	BootstrapPasswordEnv string `koanf:"bootstrap_password_env"`
	// OperatorKeyEnv names the variable holding the operator's API key: the
	// one credential that may provision customers. It is registered at boot
	// rather than minted, because the value exists in the environment before
	// the process starts. The key itself never comes from the file.
	// Env: KILASFLOW_AUTH_OPERATOR_KEY_ENV. Default: "KILASFLOW_AUTH_OPERATOR_KEY".
	OperatorKeyEnv string `koanf:"operator_key_env"`
}

// OutboundHTTP bounds requests workflow nodes make to the outside world.
//
// The koanf section is a single word because envKeyToPath treats the first
// underscore as the section separator: a section named `outbound_http` could
// never be reached by an environment override.
//
// The defaults assume a hosted install where a workflow URL is tenant-authored
// and must not be able to reach the cloud metadata service or a neighbouring
// internal service. A self-hosted operator opts out explicitly.
type OutboundHTTP struct {
	// AllowPrivateNetworks lifts the private-address guard for every outbound
	// workflow request. Default false: with it off a workflow URL cannot reach
	// loopback, RFC 1918 ranges, or the cloud metadata service, which is what
	// stops a tenant-authored URL probing the network the server runs in.
	// Prefer allowed_private_endpoints for a single loopback dependency.
	// Env: KILASFLOW_OUTBOUND_ALLOW_PRIVATE_NETWORKS. Default: false.
	AllowPrivateNetworks bool `koanf:"allow_private_networks"`
	// AllowedHosts restricts outbound requests to these hosts when non-empty
	// ("example.com", "*.internal.example"). Empty means no host restriction
	// beyond the private-address guard.
	// Env: KILASFLOW_OUTBOUND_ALLOWED_HOSTS. Default: [].
	AllowedHosts []string `koanf:"allowed_hosts"`
	// AllowedPrivateEndpoints admits one `host:port` at a time through the
	// private-address guard while leaving it on for everything else, which is
	// what an install running a model server or a test stub on loopback needs
	// instead of `allow_private_networks: true`. The two settings are not
	// alternatives of the same size: this one names an endpoint, that one
	// hands every outbound request the whole internal network.
	//
	// An entry that is not a host and a port is refused at startup rather than
	// ignored, because an allowance that quietly grants nothing reads as the
	// guard being broken. See safehttp.Policy.AllowedPrivateEndpoints for what
	// the grant does and does not cover.
	AllowedPrivateEndpoints []string `koanf:"allowed_private_endpoints"`
	// MaxRedirects bounds how many redirects one outbound request follows;
	// every hop is re-checked against the policy.
	// Env: KILASFLOW_OUTBOUND_MAX_REDIRECTS. Default: 5.
	MaxRedirects int `koanf:"max_redirects"`
	// MaxResponseBytes bounds how much of one response is read into memory, in
	// bytes. Larger bodies are refused, not truncated.
	// Env: KILASFLOW_OUTBOUND_MAX_RESPONSE_BYTES. Default: 8388608 (8 MiB).
	MaxResponseBytes int64 `koanf:"max_response_bytes"`
	// Timeout bounds one whole outbound request.
	// Env: KILASFLOW_OUTBOUND_TIMEOUT. Default: 30s.
	Timeout time.Duration `koanf:"timeout"`
}

// Endpoints says where the API that workflows serve is reached.
type Endpoints struct {
	// PublicURL is a host of its own for the API, such as
	// https://api.example.com, without a path. The default workspace
	// (auth.bootstrap_tenant) is then served at its root, as
	// https://api.example.com/v1/products, and the API page, the editor and
	// the OpenAPI documents give that address. The host answers the API and
	// nothing else: no dashboard and no /api.
	//
	// Point the name at this server, or at the proxy in front of it, which has
	// to pass the Host on. Every workspace also stays at
	// /endpoints/<handle> on the instance, so addresses given out before keep
	// working. Empty serves the API at the handle only. A value that is no
	// http or https origin, or that is the instance's own host, stops the
	// server from starting.
	// Env: KILASFLOW_ENDPOINTS_PUBLIC_URL. Default: empty.
	PublicURL string `koanf:"public_url"`
	// WorkspaceHosts lets each workspace serve its API at a domain of its own,
	// which it proves with a DNS record. Turned off, none can be set, and those
	// that were set answer no API.
	// Env: KILASFLOW_ENDPOINTS_WORKSPACE_HOSTS. Default: true.
	WorkspaceHosts bool `koanf:"workspace_hosts"`
}

// validateEndpointsPublicURL refuses an API host the router could not serve
// at its root: no origin, a path or query under it, or the instance's own
// host, whose dashboard and /api would then answer as endpoints.
func (c Config) validateEndpointsPublicURL() error {
	raw := strings.TrimSpace(c.Endpoints.PublicURL)
	if raw == "" {
		return nil
	}
	parsed, err := url.Parse(raw)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" || parsed.User != nil ||
		(parsed.Path != "" && parsed.Path != "/") || parsed.RawQuery != "" || parsed.Fragment != "" {
		return fmt.Errorf("endpoints.public_url %q must be an http or https origin with no path, such as https://api.example.com", raw)
	}
	if instance, err := url.Parse(strings.TrimSpace(c.Server.PublicURL)); err == nil && instance.Host != "" &&
		strings.EqualFold(instance.Hostname(), parsed.Hostname()) {
		return fmt.Errorf("endpoints.public_url %q must be a host of its own, not server.public_url's", raw)
	}
	return nil
}

// Webhook bounds one inbound trigger request.
type Webhook struct {
	// MaxBodyBytes is the largest inbound delivery accepted, in bytes. It is
	// also the largest message a trigger takes from a message broker. A run
	// holds what it starts with several times over: raise this to no more than
	// a sixteenth of execution.run_memory_mb, which is 2 MB on a server with
	// 128 MB, 6 with 256 and 16 with 512. A larger one is accepted, and its
	// run may fail for want of memory.
	// Env: KILASFLOW_WEBHOOK_MAX_BODY_BYTES. Default: 1048576 (1 MiB).
	MaxBodyBytes int64 `koanf:"max_body_bytes"`
	// MaxUploadBytes is the largest request that brings files to an API
	// endpoint, to a form with a file field, or to a webhook that receives
	// files, in bytes. The files go to binary storage as they arrive, so they
	// are not held in memory; the text fields beside them stay within
	// max_body_bytes, and each file within binary.max_bytes. A request signed with HMAC is held in memory until its
	// signature is checked, so there the limit is 16 MiB at the most. A value
	// below max_body_bytes counts as max_body_bytes.
	// Env: KILASFLOW_WEBHOOK_MAX_UPLOAD_BYTES. Default: 33554432 (32 MiB).
	MaxUploadBytes int64 `koanf:"max_upload_bytes"`
	// ResponseTimeout bounds one trigger delivery end to end.
	// Env: KILASFLOW_WEBHOOK_RESPONSE_TIMEOUT. Default: 30s.
	ResponseTimeout time.Duration `koanf:"response_timeout"`
	// RequireAuth refuses a delivery to any webhook trigger whose
	// authentication mode is none. Off by default; on is a deployment-wide
	// posture change. A trigger that verifies its own senders counts as
	// authenticated — Telegram's secret header, a pack trigger holding an HMAC
	// secret — while an IP allow-list alone does not. The refusal is a 403 that
	// names the workflow (not for an API endpoint, whose address is public) and
	// the fix, and hosted form pages face the same gate
	// (a CORS preflight does not, because it cannot carry a credential).
	// Env: KILASFLOW_WEBHOOK_REQUIRE_AUTH. Default: false.
	RequireAuth bool `koanf:"require_auth"`
	// ChatCallerPerMinute is how many messages (a sent message or a history
	// load) one caller network may send one public chat a minute, with a
	// burst of as many. It is checked before the tenant's webhook allowance,
	// so a network past its share spends none of it. A caller is its address
	// (an IPv6 address counts by its /64): behind a reverse proxy every
	// visitor shares the proxy's address, and an office behind one NAT shares
	// one allowance, so raise this or turn it off and rate-limit at the proxy
	// there. Zero means the default; a negative value turns the limit off.
	// Env: KILASFLOW_WEBHOOK_CHAT_CALLER_PER_MINUTE. Default: 30.
	ChatCallerPerMinute int `koanf:"chat_caller_per_minute"`
	// MaxStreams is how many event streams one server process holds open, for
	// every workspace together. An event stream is a browser that waits for
	// live updates: a Respond to Webhook node opened it, and Send Event nodes
	// write to it. Each one is a connection and an open file, so raise the
	// process's limit of open files with this. One more is answered 503.
	// Env: KILASFLOW_WEBHOOK_MAX_STREAMS. Default: 5000.
	MaxStreams int `koanf:"max_streams"`
	// MaxStreamsPerTenant is how many of them one workspace may have in one
	// server process. One more is answered 429.
	// Env: KILASFLOW_WEBHOOK_MAX_STREAMS_PER_TENANT. Default: 2000.
	MaxStreamsPerTenant int `koanf:"max_streams_per_tenant"`
}

// Metrics configures the opt-in Prometheus endpoint.
//
// Off by default, and off is a deployment where nothing about the server's
// own behaviour is exposed: no second listener, no series collected. When it
// is on, the endpoint is served on its own listener, deliberately never on
// the public API — the series carry tenant labels and queue depths, which are
// the operator's to share, not the API's.
//
// The section name is one word because envKeyToPath treats the first
// underscore as the section separator, so a two-word section could never be
// set from the environment.
type Metrics struct {
	// Enabled turns the endpoint on: a second listener serving the text
	// exposition format on Host:Port, on every process role, so the workers
	// that actually run executions report too.
	// Env: KILASFLOW_METRICS_ENABLED. Default: false.
	Enabled bool `koanf:"enabled"`
	// Host is the address the metrics listener binds to. The default is
	// loopback, because the series are for the operator's scraper on the same
	// host or network, and an internet-facing bind is a deployment's explicit
	// decision to make.
	// Env: KILASFLOW_METRICS_HOST. Default: "127.0.0.1".
	Host string `koanf:"host"`
	// Port is the port the metrics listener binds to. Required when the
	// endpoint is enabled.
	// Env: KILASFLOW_METRICS_PORT. Default: 9090.
	Port int `koanf:"port"`
	// TenantLabel decides whether the tenant-scoped series carry a tenant
	// label: "off" records none, "on" records one per tenant unbounded, and
	// "top" records one for the top-N tenants by observation count and folds
	// the rest into tenant="other". A label per tenant is a cardinality
	// decision only the operator can make, which is why none is the default.
	// Env: KILASFLOW_METRICS_TENANT_LABEL. Default: "off".
	TenantLabel string `koanf:"tenant_label"`
	// TopTenants is how many tenants keep their own label when tenant_label
	// is "top".
	// Env: KILASFLOW_METRICS_TOP_TENANTS. Default: 10.
	TopTenants int `koanf:"top_tenants"`
}

// RateLimit bounds how much of each ingress one tenant can drive: webhook
// deliveries, the run API and the events API. One tenant flooding any of them
// starves the others through the shared queue, so the allowance is per
// tenant and per surface, and a refusal happens before any execution or
// delivery claim exists.
//
// The section name is one word because envKeyToPath treats the first
// underscore as the section separator, so a two-word section could never be
// set from the environment.
type RateLimit struct {
	// Store is where the buckets live: "memory" for a single process, or
	// "database" to share one allowance across every process of a deployment
	// — the only right answer when several server processes sit behind a load
	// balancer, because separate in-memory buckets each grant the full rate.
	// Env: KILASFLOW_RATELIMIT_STORE. Default: "memory".
	Store string `koanf:"store"`
	// RunPerMinute is how many runs one tenant may start through the API per
	// minute: a run by hand, a draft run, a retry and a tool call. The number is also the burst: the
	// bucket holds a full minute's allowance and refills at a sixtieth of it
	// per second.
	// Env: KILASFLOW_RATELIMIT_RUN_PER_MINUTE. Default: 120.
	RunPerMinute int `koanf:"run_per_minute"`
	// WebhookPerMinute is how many inbound webhook deliveries one tenant's
	// endpoints accept per minute.
	// Env: KILASFLOW_RATELIMIT_WEBHOOK_PER_MINUTE. Default: 600.
	WebhookPerMinute int `koanf:"webhook_per_minute"`
	// EventsPerMinute is how many events one tenant may publish per minute,
	// through POST /events.
	// Env: KILASFLOW_RATELIMIT_EVENTS_PER_MINUTE. Default: 600.
	EventsPerMinute int `koanf:"events_per_minute"`
}

// Embed configures the iframe editor surface.
//
// The allowlist is empty by default, which means embedding is off: an operator
// opts in per origin rather than discovering their editor is frameable
// anywhere.
type Embed struct {
	// SigningKeyEnv names the environment variable holding the token signing
	// key: exactly 32 bytes, encoded as base64, hex, or raw bytes. Like the
	// credential key, it never comes from the config file.
	//
	// Optional at boot: with no key the session endpoints report themselves
	// unconfigured and every embed token is refused, with a warning at boot.
	// Env: KILASFLOW_EMBED_SIGNING_KEY_ENV. Default: "KILASFLOW_EMBED_SIGNING_KEY".
	//
	// Generate one with `openssl rand -base64 32`. A longer key is refused at
	// boot rather than truncated: the error names the length, and reading it
	// after a truncated key silently shipped would be much worse.
	SigningKeyEnv string `koanf:"signing_key_env"`
	// AllowedOrigins is the per-origin allowlist for the iframe editor. Empty
	// fails closed: even with a key set, no page may host the editor until its
	// origin is listed here.
	// Env: KILASFLOW_EMBED_ALLOWED_ORIGINS. Default: [].
	AllowedOrigins []string `koanf:"allowed_origins"`
	// SessionTTL is how long an embed session token lives when the host does
	// not ask for a lifetime (ttlSeconds when it mints the session). It is a
	// default, not a ceiling: a host may ask for longer, and no token ever
	// outlives 30 minutes whatever is asked or configured here. A value below
	// one second or above 30 minutes is refused at startup rather than clamped,
	// so the file never says one lifetime while the server enforces another.
	// Write a unit (15m): a bare number in YAML is read as nanoseconds. Tokens
	// travel through a host page and sit in a browser, so a leaked one should
	// stay useful only briefly.
	// Env: KILASFLOW_EMBED_SESSION_TTL. Default: 15m.
	SessionTTL time.Duration `koanf:"session_ttl"`
}

// Branding is the deployment-wide default for the white-label values an
// embedded editor session carries.
//
// A host that passes its own branding when it mints a session overrides these
// field by field; a host that passes none gets them, in the mint response and in
// the session token. They reach only the embedded editor, the surface a host's
// end users see: the operator dashboard keeps its own name, logo and icon.
type Branding struct {
	// Name is the product name drawn in the header of an embedded editor whose
	// session names none: letters, digits, spaces and simple punctuation, up to
	// 60 characters. Empty draws no name.
	// Env: KILASFLOW_BRANDING_NAME. Default: "".
	Name string `koanf:"name"`
	// Logo is the logo URL drawn in that header when a session gives none: an
	// absolute https URL. Empty draws no logo; with neither a name nor a logo
	// the editor shows no header at all.
	// Env: KILASFLOW_BRANDING_LOGO. Default: "".
	Logo string `koanf:"logo"`
}

// AI holds the deployment decisions the AI nodes need.
//
// The section name is one word for the reason History's is: the first
// underscore of an environment variable separates the section from the key.
type AI struct {
	// MemoryStore is where a Simple Memory node keeps its conversations:
	// "database" in this server's own database, where a conversation survives
	// a restart and every worker process reads the same history, or "memory"
	// in this process alone, where a restart forgets it and two processes keep
	// two different histories of one session.
	//
	// Either way a conversation is bounded by the node's own Maximum messages
	// and Maximum age, and in the database a background sweep deletes the
	// turns whose age has passed even when the session never returns. A
	// conversation is deleted with its workflow and with its tenant.
	// Env: KILASFLOW_AI_MEMORY_STORE. Default: "database".
	MemoryStore string `koanf:"memory_store"`
	// MaxMemoryMessagesPerTenant bounds how many messages one tenant's
	// Simple Memory conversations may hold in the database (memory_store:
	// database), across all its workflows and sessions. Session ids come
	// from end users' chat clients, so without it one tenant could grow the
	// shared table without limit. A write that takes a tenant past it
	// evicts that tenant's least recently written conversations, whole,
	// until it holds a hundredth less than the bound (exactly the bound
	// below 100); the conversation being written is never evicted for its
	// own sake, only trimmed to its newest messages if it alone holds more.
	// Another tenant's conversations are never counted or evicted. A
	// tenant's limits.maxChatMemoryMessages setting replaces it for that
	// tenant. The in-process store (memory_store: memory) keeps its own
	// ceiling of 1000 conversations per tenant instead.
	// Env: KILASFLOW_AI_MAX_MEMORY_MESSAGES_PER_TENANT. Default: 100000.
	MaxMemoryMessagesPerTenant int `koanf:"max_memory_messages_per_tenant"`
}

// Execution bounds workflow runs.
type Execution struct {
	// MaxConcurrent bounds how many workflow runs work at once. Runs with
	// little data that wait for an HTTP Request step or an AI model do not
	// count, unless this is set: then it bounds all runs under way. Nor does
	// one run of a tenant with no other at work, once long runs of others have
	// had all places for a second. The
	// PostgreSQL pool derives from it (workers plus headroom), so raising it
	// raises the pool with it; SQLite always writes on one connection. In a
	// container with less than 128 MiB of memory it is 4 unless it is set.
	// Env: KILASFLOW_EXECUTION_MAX_CONCURRENT. Default: 10.
	MaxConcurrent int `koanf:"max_concurrent"`
	// DefaultTimeout bounds one workflow run end to end, for a workflow that
	// names no executionTimeout of its own. Two minutes rather than one: an
	// AI agent on a local or reasoning model routinely spends longer than a
	// minute before it answers, and a stock budget that ends such runs makes
	// the default install look broken.
	// Env: KILASFLOW_EXECUTION_DEFAULT_TIMEOUT. Default: 2m.
	DefaultTimeout time.Duration `koanf:"default_timeout"`
	// Retention deletes an execution once it has been finished for longer than
	// this, along with its node runs and its stored binary payloads.
	//
	// Zero keeps every execution, for the same reason History.Retention does:
	// an operator who has never configured retention must not discover that
	// installing a new build deleted the run history they were about to debug.
	// Turning it on is how an installation stops growing without bound, which
	// until this key existed it had no way to do at all.
	// Env: KILASFLOW_EXECUTION_RETENTION. Default: 0 (keep everything).
	Retention time.Duration `koanf:"retention"`
	// RetentionRuns is how many runs each workspace keeps. Once a minute the
	// oldest finished ones beyond that are deleted, with their node runs and
	// their stored binary payloads. Set it beside retention, which goes by age
	// alone, so that many calls in a short time can't fill the disk. The runs of
	// one workspace never push out those of another, and a run that waits stays.
	// Env: KILASFLOW_EXECUTION_RETENTION_RUNS. Default: 0 (keep everything).
	RetentionRuns int `koanf:"retention_runs"`
	// MakeRoom deletes the oldest finished runs, with their stored binary
	// payloads, when the disk of a SQLite database runs low: when less than 1 GB is
	// left, or less than two fifths of a disk smaller than 2.5 GB. It stops as soon
	// as there is that much room again. Each workspace keeps its newest 100 runs,
	// and a run that is queued, at work or waiting always stays. If the disk fills
	// up all the same, webhooks, forms, chats and API endpoints get a 503 until
	// there is room. After a minute of that, where the runs are what fills it, newer
	// ones go too, down to the last one of each workspace.
	//
	// auto switches this on for a new server and leaves it off where a database
	// from before version 0.2.0 is in use, so that an upgrade deletes nothing.
	// Such a server only says in its log that the disk runs low.
	//
	// It can't see the disk of a PostgreSQL server: set retention_runs there.
	// Env: KILASFLOW_EXECUTION_MAKE_ROOM. Default: auto.
	MakeRoom Automatic `koanf:"make_room"`
	// WaitSweepInterval is how often the server looks for waits that are over and
	// whose own timer is lost: a wait goes on at its exact time, unless the server that
	// held the timer has gone. The server looks once when it starts, too.
	// Env: KILASFLOW_EXECUTION_WAIT_SWEEP_INTERVAL. Default: 10s.
	WaitSweepInterval time.Duration `koanf:"wait_sweep_interval"`
	// MaxTimeout is the ceiling a workflow's own settings.executionTimeout is
	// clamped to, in the spirit of n8n's EXECUTIONS_TIMEOUT_MAX. Zero means no
	// ceiling beyond the workflow's own value; DefaultTimeout stays the budget
	// for a workflow that names none.
	// Env: KILASFLOW_EXECUTION_MAX_TIMEOUT. Default: 1h.
	MaxTimeout time.Duration `koanf:"max_timeout"`
	// MaxQueuedPerTenant bounds how many executions one tenant may have
	// waiting for a worker before a webhook delivery to it is refused with
	// 429 Too Many Requests and a Retry-After header. A flood to one tenant's
	// webhooks then stops at this depth instead of growing the shared queue
	// without bound; the sender retries, and nothing already queued is lost.
	// Only requests to the webhook URL (including forms, API endpoints and an
	// MCP Server Trigger's tool list and tool calls) and workflows started in
	// the background by another are refused, the latter by failing the node
	// that starts them: schedules, polls (Telegram's included), host events and
	// runs started from the editor or the API still queue, since nothing would
	// retry them. A trigger that consumes from a message broker waits instead,
	// and its messages with the broker. The count and the insert are separate
	// statements, so concurrent deliveries can pass it by a few. Zero turns the
	// bound off.
	// Env: KILASFLOW_EXECUTION_MAX_QUEUED_PER_TENANT. Default: 10000.
	MaxQueuedPerTenant int `koanf:"max_queued_per_tenant"`
	// RunMemoryMB is how much memory, in MiB, the data of large runs may take
	// together in one process: what their steps put out, which a run keeps until
	// it ends, the copies made while a step is saved, what a script is handed,
	// and finished runs that are read back, which wait up to 30 seconds. A step that needs more
	// than there is at all fails, and names this setting. One that would fit
	// without the other large runs waits for them, up to two minutes. Runs with
	// less than 1 MB of data never wait. Zero is 60 percent of the container's
	// memory limit, less than that below 700 MB (256 MB of 512, 102 of 256, 32 of
	// 128), or half of the machine's memory where there is no limit.
	// Env: KILASFLOW_EXECUTION_RUN_MEMORY_MB. Default: 0.
	RunMemoryMB int `koanf:"run_memory_mb"`
	// MaxConsumersPerTenant bounds how many triggers of one tenant's active
	// workflows may hold a connection to a message broker open, in the whole
	// deployment. The oldest ones have the places; a newer one waits until one
	// of them is deactivated, and the log names the tenant.
	// Env: KILASFLOW_EXECUTION_MAX_CONSUMERS_PER_TENANT. Default: 50.
	MaxConsumersPerTenant int `koanf:"max_consumers_per_tenant"`
	// MaxConsumers bounds the same connections of one process, over all
	// tenants. Every trigger past it waits, whichever tenant it belongs to,
	// for a place or for another process that runs the scheduler.
	// Env: KILASFLOW_EXECUTION_MAX_CONSUMERS. Default: 1000.
	MaxConsumers int `koanf:"max_consumers"`
	// ExpressionMemoryMB is how much the texts, lists and objects may take that
	// one `{{ }}` makes and still holds. An expression past it fails its node.
	// Its result may take twice as much, because most of that can be the item's
	// own data. The process takes a few times as much for a moment, so few large
	// expressions run at once. Zero is 128 MiB, or a sixteenth of the server's
	// memory where that is less.
	// Env: KILASFLOW_EXECUTION_EXPRESSION_MEMORY_MB. Default: 0.
	ExpressionMemoryMB int `koanf:"expression_memory_mb"`
	// FastConcurrency is how many requests to fast API endpoints (Execution
	// set to Fast in the node's Options) this process runs at once, beside the
	// MaxConcurrent runs of its workers, and runs that only wait for another
	// service count as they do there. A request past it waits up to a
	// second for a place, tenants taking turns and none holding more than three
	// quarters of them, and is then refused with 503 and a Retry-After. Zero
	// turns fast execution off: those endpoints are queued like any other. So
	// they are in a process that serves the API without workers (--role=api).
	// Env: KILASFLOW_EXECUTION_FAST_CONCURRENCY. Default: 32.
	FastConcurrency int `koanf:"fast_concurrency"`
	// DefaultTimezone is the instance's IANA zone, used by a workflow whose
	// settings.timezone is absent or is n8n's literal "DEFAULT". Empty means
	// UTC, which is what a server with no configured zone has always used.
	// Env: KILASFLOW_EXECUTION_DEFAULT_TIMEZONE. Default: "".
	DefaultTimezone string `koanf:"default_timezone"`
}

// History bounds how much workflow version history an installation keeps.
//
// Both keys default to unbounded, which is what an existing deployment gets on
// upgrade: an operator who has never configured retention must never discover
// that installing a new build deleted a customer's history. Retention here is a
// configuration knob rather than a licence tier — for a white-label deployment
// it is the operator, not the vendor, who decides how much history a customer
// keeps.
//
// The section name is one word for the same reason Outbound, SQL, Credential
// and Binary are: envKeyToPath treats the first underscore as the section
// separator, so a section called workflow_history could never be reached by
// KILASFLOW_WORKFLOW_HISTORY_RETENTION.
type History struct {
	// Retention drops versions older than this. Zero keeps every age.
	Retention time.Duration `koanf:"retention"`
	// MaxVersions keeps only the newest N revisions of one workflow. Zero keeps
	// every count.
	MaxVersions int `koanf:"max_versions"`
}

// Idempotency bounds how long a request's Idempotency-Key is remembered.
//
// The section name is one word for the same reason History, Outbound and
// Binary are: envKeyToPath treats the first underscore as the section
// separator, so a two-word section could never be set from the environment.
type Idempotency struct {
	// Retention is how long a completed request's key is remembered, by the
	// management API and by the API endpoints workflows serve. Within it, a
	// retry carrying the same key from the same tenant is answered with the
	// first request's outcome and repeats no side effect; a key past its
	// retention behaves as never seen and the request runs again. Bounded to
	// between 1m and 720h.
	//
	// An API endpoint keeps each answer in the database for as long, up to
	// 1 MiB of it. Endpoints with many such requests or large answers need the
	// disk space for that: 10,000 answers of 20 KB a day are about 200 MB.
	//
	// If you set execution.retention (default 0, keep everything, so there is
	// nothing to align with by default), keep this at or below it: a replay of
	// a run whose execution has been pruned returns an id that no longer
	// resolves.
	// Env: KILASFLOW_IDEMPOTENCY_RETENTION. Default: 24h.
	Retention time.Duration `koanf:"retention"`
}

// The bounds idempotency.retention is validated against. A retention under a
// minute would expire a key before a retrying client could plausibly use it,
// and one over thirty days is a ledger rather than a retry guard.
const (
	MinIdempotencyRetention = time.Minute
	MaxIdempotencyRetention = 30 * 24 * time.Hour
)

// Notifications configures the signed deliveries a tenant receives when one
// of its runs fails or completes, or a workflow is activated or deactivated.
//
// A tenant chooses its endpoint and events in the notifications section of
// its settings (PATCH /api/v1/tenants/{id}). The event is written to
// a durable outbox in the same transaction as the change it reports, and a
// dispatcher in every worker process delivers it at least once, retrying with
// a capped exponential backoff and dead-lettering it after max_attempts. Each
// tenant's deliveries are signed with a secret derived from one deployment
// key, so no secret is stored in a settings document.
type Notifications struct {
	// SigningKeyEnv names the environment variable holding the key every
	// tenant's signing secret is derived from: any non-empty value, at least
	// 32 bytes recommended (`openssl rand -base64 32`). Like the other keys,
	// it never comes from the config file. A tenant's secret is
	// base64(HMAC-SHA256(key, "kilasflow-notifications:" + tenant id)).
	//
	// While the variable is unset no notification is written at all, whatever
	// a tenant's settings say: an event that could only ever be sent unsigned
	// is not queued.
	// Env: KILASFLOW_NOTIFICATIONS_SIGNING_KEY_ENV. Default: "KILASFLOW_NOTIFICATIONS_SIGNING_KEY".
	SigningKeyEnv string `koanf:"signing_key_env"`
	// MaxAttempts is how many times one event is attempted before it is
	// dead-lettered: kept in the delivery log, never sent again. Bounded to
	// between 1 and 50.
	// Env: KILASFLOW_NOTIFICATIONS_MAX_ATTEMPTS. Default: 8.
	MaxAttempts int `koanf:"max_attempts"`
	// Retention is how long an event stays in the delivery log, delivered,
	// dead or still pending. Bounded to between 1h and 2160h (90 days).
	// Env: KILASFLOW_NOTIFICATIONS_RETENTION. Default: 168h.
	Retention time.Duration `koanf:"retention"`
	// Timeout bounds one delivery attempt, connection and response included.
	// It is separate from outbound.timeout, which a slow API a workflow calls
	// may need raised: a notification endpoint should answer quickly, and one
	// that hangs costs a dispatcher lane for this long per attempt. The rest of
	// the outbound egress policy (allowed hosts, the private-network guard)
	// applies unchanged. Bounded to between 1s and 60s.
	// Env: KILASFLOW_NOTIFICATIONS_TIMEOUT. Default: 10s.
	Timeout time.Duration `koanf:"timeout"`
}

// The bounds notifications.max_attempts and notifications.retention are
// validated against.
const (
	MaxNotificationAttempts     = 50
	MinNotificationRetention    = time.Hour
	MaxNotificationRetention    = 90 * 24 * time.Hour
	MinNotificationTimeout      = time.Second
	MaxNotificationTimeout      = time.Minute
	defaultNotificationAttempts = 8
)

// SQLNodes bounds what a workflow document may ask a database node for.
//
// This is not KilasFlow's own database — that is Database above. It bounds the
// SQL nodes, whose limits come from parameters a tenant authors and which may
// be expressions over an incoming item: without a ceiling, `{{ $json.maxRows }}`
// behind a webhook lets the caller choose how much of the customer's database
// this server buffers into memory.
//
// The section name is one word for the same reason Outbound and Binary are:
// envKeyToPath treats the first underscore as the section separator, so a
// two-word section could never be set from the environment.
type SQLNodes struct {
	// MaxRows is the largest row buffer a node may ask for. Zero falls back to
	// sqlnode's own ceiling rather than meaning unbounded.
	MaxRows int `koanf:"max_rows"`
	// MaxStatementTimeout is the longest a single statement may run.
	MaxStatementTimeout time.Duration `koanf:"max_statement_timeout"`
	// SQLiteRoot is the directory SQLite credentials are confined to. Each
	// tenant gets its own subdirectory, created on first use, and a SQLite
	// credential's path is read relative to it: `orders.db` for tenant acme is
	// `<sqlite_root>/acme/orders.db`. Absolute paths, `..` escapes, symbolic
	// links, and anything that is not a regular file are refused.
	//
	// A credential's path used to be read as the process would read it, so any
	// tenant could open every other tenant's files, and create a file anywhere
	// the server can write. The default sits beside the default SQLite
	// database, inside whatever volume the operator already mounted.
	//
	// Setting it to the empty string disables SQLite credentials: a test or a
	// node run using one is refused and names this key.
	// Env: KILASFLOW_SQL_SQLITE_ROOT. Default: "./data/sqlite".
	SQLiteRoot string `koanf:"sqlite_root"`
	// SQLiteUnconfined reads a SQLite credential's path as the process would —
	// absolute, or relative to the working directory — and ignores
	// sqlite_root. This is the behaviour before confinement, kept for a
	// single-tenant install whose credentials already name files elsewhere on
	// disk. Every tenant on such an install can open every file the server
	// can, so never turn it on where tenants do not trust each other; the
	// server warns at boot while it is on. KilasFlow's own database, and
	// anything that is not a regular file, stay refused either way.
	// Env: KILASFLOW_SQL_SQLITE_UNCONFINED. Default: false.
	SQLiteUnconfined bool `koanf:"sqlite_unconfined"`
	// PoolConnections is how many connections the PostgreSQL, MySQL and Redis
	// nodes keep open between runs, for each credential. The next node run with the
	// same credential takes one instead of connecting again, which for a short
	// query is most of its time.
	//
	// Runs take turns with them: with all of them in use, a run waits up to a
	// tenth of a second for one to come back before it opens one more, which is
	// closed again after it. So this is what a credential settles at, and not a
	// limit on slow statements. Idle connections count toward the database's own
	// connection limit; when it has none left for a run, they are closed to
	// make room, which does nothing for other programs that use the database. A
	// PostgreSQL or MySQL session is wiped between two runs (settings, roles,
	// locks, temporary tables), so nothing one run set reaches the next.
	// Workspaces never share a connection. Zero closes every connection after
	// its run.
	// Env: KILASFLOW_SQL_POOL_CONNECTIONS. Default: 10.
	PoolConnections int `koanf:"pool_connections"`
	// PoolIdleTime is how long an unused connection is kept. Every connection
	// is closed after five minutes, used or not.
	// Env: KILASFLOW_SQL_POOL_IDLE_TIME. Default: 1m.
	PoolIdleTime time.Duration `koanf:"pool_idle_time"`
}

// Credential bounds the credential test endpoint.
//
// The endpoint opens an outbound connection to wherever a stored credential
// points, so it is a probe anyone who can reach the API can aim. Its own
// deadline, rather than the server's, is what stops a target that accepts a
// connection and then never answers from holding a request — and a worker —
// open for the whole of the server's much longer window.
//
// The section name is one word for the same reason Outbound, SQL and Binary
// are: envKeyToPath treats the first underscore as the section separator.
type Credential struct {
	// TestTimeout bounds one credential test end to end.
	TestTimeout time.Duration `koanf:"test_timeout"`
}

// Binary configures where item payloads are stored.
//
// The section name is one word deliberately: the environment override maps the
// first underscore in KILASFLOW_* to the section separator, so a two-word
// section could never be set from the environment.
type Binary struct {
	// Root is the directory payloads are written under.
	//
	// It has a default rather than being off, because it used to be off: a
	// stock install and the container image ran with no binary storage at all,
	// and the HTTP Request node's default autodetect then decoded a downloaded
	// file as text and reported success — a silent corruption that only showed
	// up downstream. A node that needs storage now finds it, and the directory
	// sits beside the default SQLite database, so it is inside whatever volume
	// the operator already mounted.
	//
	// Setting it to the empty string still disables storage deliberately; the
	// server then warns at boot, and every node that needs a payload names
	// this key and its environment variable instead of failing with a message
	// nobody can act on.
	//
	// Every process of one installation shares it, and nothing else may: a
	// server deletes files whose execution its own database does not have,
	// so an installation with another database, a staging copy included,
	// needs a directory of its own. A file that was being written when a server
	// was killed is deleted a day later.
	// Env: KILASFLOW_BINARY_ROOT. Default: "./data/binary".
	Root string `koanf:"root"`
	// MaxBytes bounds one payload. It is enforced while reading, so an
	// oversized response is refused rather than truncated.
	// Env: KILASFLOW_BINARY_MAX_BYTES. Default: 16777216 (16 MiB).
	MaxBytes int64 `koanf:"max_bytes"`
}

// Files configures the Read/Write Files from Disk node: the one place a
// workflow may read or write files on the server's own disk.
//
// The section name is one word for the same reason Binary is: envKeyToPath
// treats the first underscore as the section separator.
type Files struct {
	// Root is the directory the Read/Write Files from Disk node works in. Each
	// tenant gets its own folder below it, created on first use, and every
	// path a workflow names is read inside that folder: a leading slash means
	// the tenant's folder, not the server's filesystem root, so `/data/x.csv`
	// for tenant acme is `<root>/acme/data/x.csv`. A `..` that climbs out of
	// the folder, and a symbolic link that leads out of it, are refused.
	//
	// Empty, the default, turns the node off: a run that reaches it fails and
	// names this key. A multi-tenant server should leave it empty unless every
	// tenant may keep files on this machine; the node does not enforce a disk
	// quota, so set one on the volume. A file is read or written up to
	// binary.max_bytes, and the node needs binary storage (binary.root).
	//
	// It must be a folder of its own: the server refuses to start when it is,
	// contains or sits inside binary.root, sql.sqlite_root, code.cache_dir,
	// sidecar.runtime_dir, sidecar.packages_dir or packs.dir, when it is or
	// contains the SQLite database's folder, or when it contains
	// sidecar.node_path or code.go_binary, because a tenant named after a
	// folder in it would reach that data. Deleting a tenant removes its
	// folder.
	// Env: KILASFLOW_FILES_ROOT. Default: "" (off).
	Root string `koanf:"root"`
}

// Packs configures directory-loaded node packs: the install path that needs
// no rebuild. Each immediate subdirectory of Dir is one pack, carrying a
// pack.json manifest beside the pack.sha256 checksum the operator approved.
//
// The section name is one word for the same reason Binary is: envKeyToPath
// treats the first underscore as the section separator, so a two-word
// section could never be set from the environment.
type Packs struct {
	// Dir is the directory packs are loaded from at startup, before the
	// registry is shared. Empty disables directory loading, and an absent or
	// empty directory is a normal silent condition, so the default deployment
	// is unchanged. A pack that fails to load refuses the whole boot, naming
	// the pack and the reason.
	// Env: KILASFLOW_PACKS_DIR. Default: "".
	Dir string `koanf:"dir"`
	// VisibleTo overrides which tenants each node type is visible to, as
	// `"<node type>=<tenant id>"` list entries. The list REPLACES what a pack's
	// manifest declared for that type, so an operator can widen or narrow a
	// scope without editing pinned manifest bytes; there is no wildcard.
	//
	// It applies to any type a pack registers, embedded or from Dir: one entry
	// per type, so a WAHA install needs one for pack.waha and one for
	// pack.wahaTrigger. Types with no entry stay visible to every tenant, and a
	// built-in can never be scoped. An entry naming a type that is not
	// registered, or a tenant ID that is not a tenant ID, refuses the boot.
	//
	// Give every process the same value. The API role hides an invisible node,
	// but the worker is the authority: a worker started without this key accepts
	// and runs what the API would have refused.
	// Env: KILASFLOW_PACKS_VISIBLE_TO. Default: [].
	VisibleTo []string `koanf:"visible_to"`
}

// Nodes decides which built-in node types a tenant may use. packs.visible_to
// scopes a node pack to tenants; a built-in cannot be scoped that way, because
// the engine names some of them. This is the built-in counterpart: an allow list
// and a deny list, each for every tenant or for one, so a SaaS can keep SQLite
// (a file path on the server), Code, Postgres or HTTP Request away from its
// customers.
//
// The section name is one word for the same reason Binary is: envKeyToPath
// treats the first underscore as the section separator, so a two-word section
// could never be set from the environment.
type Nodes struct {
	// Allow limits the built-ins a tenant may use, as `"<node type>"` (every
	// tenant) or `"<node type>=<tenant id>"` (one tenant) list entries. The
	// allow list that applies to a tenant is every entry without a tenant plus
	// every entry naming it, and the tenant's own nodes.allow settings; when it
	// is not empty, only the built-ins on it are available to that tenant, plus
	// the types the engine names itself (the sub-workflow trigger and the error
	// trigger), which are always available. Empty, the default, limits nothing.
	//
	// It applies to built-in types only: a pack's nodes keep packs.visible_to. A
	// hidden type behaves like a node scoped to other tenants: absent from the
	// catalogue, refused as node.not_available at compile, activation and claim.
	// An entry naming a type that is not a registered built-in refuses the boot.
	//
	// Give every process the same value. The API role hides an unavailable node,
	// but the worker is the authority: a worker started without this key accepts
	// and runs what the API would have refused.
	// Env: KILASFLOW_NODES_ALLOW. Default: [].
	Allow []string `koanf:"allow"`
	// Deny hides built-ins from a tenant, written like nodes.allow. Deny wins:
	// a type on both lists is hidden. The deny list that applies to a tenant is
	// every entry without a tenant plus every entry naming it, and the tenant's
	// own nodes.deny settings, added together, so a tenant setting can add to
	// what the deployment denies but never lift it.
	//
	// The engine-required types, kilasflow.errorTrigger and
	// kilasflow.executeWorkflowTrigger, cannot be denied: an entry naming one
	// refuses the boot, because a tenant's error workflows and sub-workflow
	// calls would break from the inside. An entry naming a type that is not a
	// registered built-in refuses the boot too, so a typo fails closed.
	// Env: KILASFLOW_NODES_DENY. Default: [].
	Deny []string `koanf:"deny"`
	// Grant gives a tenant a built-in that is otherwise only in the server's own
	// workspace (auth.bootstrap_tenant), as `"<node type>=<tenant id>"` list
	// entries. `kilasflow.executeCommand` is the one such type: it runs programs
	// on the server's machine, so a tenant made for a customer is without it
	// until it is named here or in that tenant's own nodes.grant settings, which
	// only the operator writes. nodes.allow does not grant it, and nodes.deny
	// takes it away again.
	//
	// Give every process the same value, as with nodes.deny.
	// Env: KILASFLOW_NODES_GRANT. Default: [].
	Grant []string `koanf:"grant"`
}

// Sidecar configures the opt-in JavaScript sidecar that runs programmatic
// community nodes: a real execute() a declarative pack cannot replicate.
//
// It is off by default, and off is byte-for-byte the deployment this section
// did not change: no Node process, no runtime directory, and Node is never
// looked for on PATH.
//
// The section name is one word for the same reason Binary is: envKeyToPath
// treats the first underscore as the section separator, so a two-word section
// could never be set from the environment.
type Sidecar struct {
	// Enabled turns the sidecar on. When it is on, every process that boots
	// with it on needs a Node binary and the packages below at startup,
	// because the node catalogue is read from them at boot.
	// Env: KILASFLOW_SIDECAR_ENABLED. Default: false.
	Enabled bool `koanf:"enabled"`
	// NodePath is the operator-installed Node 24 LTS binary. Empty searches
	// PATH, which is what a development machine wants and what a container
	// without one should set explicitly.
	// Env: KILASFLOW_SIDECAR_NODE_PATH. Default: "" meaning node from PATH.
	NodePath string `koanf:"node_path"`
	// PackagesDir holds the installed packages: either an npm --prefix
	// directory containing node_modules/, or one directory per flat package.
	// It is required when the sidecar is enabled.
	// Env: KILASFLOW_SIDECAR_PACKAGES_DIR. Default: "".
	PackagesDir string `koanf:"packages_dir"`
	// Packages is the allowlist of package names to load. Transitive
	// dependencies and packages not named here are never loaded by the runner.
	// It must name at least one package when the sidecar is enabled.
	// Env: KILASFLOW_SIDECAR_PACKAGES (comma-separated). Default: empty.
	Packages []string `koanf:"packages"`
	// RuntimeDir holds the extracted runner and one socket directory per
	// process. It must be writable and on a local filesystem.
	// Env: KILASFLOW_SIDECAR_RUNTIME_DIR. Default: "./data/sidecar".
	RuntimeDir string `koanf:"runtime_dir"`
	// Wrapper is an argv prefix the child runs under, for an isolation tool
	// such as a sandbox launcher or setpriv. KilasFlow does not inspect what it
	// isolates, so it is the deployment's own boundary rather than a guarantee
	// this build makes. A wrapper argument containing a comma cannot be set
	// from the environment; use the YAML file for one.
	// Env: KILASFLOW_SIDECAR_WRAPPER (comma-separated). Default: empty.
	Wrapper []string `koanf:"wrapper"`
	// Timeout bounds one node run on a warm process.
	// Env: KILASFLOW_SIDECAR_TIMEOUT. Default: 30s.
	Timeout time.Duration `koanf:"timeout"`
	// SpawnTimeout bounds a cold start: listening, forking, and the child's
	// dial-back.
	// Env: KILASFLOW_SIDECAR_SPAWN_TIMEOUT. Default: 15s.
	SpawnTimeout time.Duration `koanf:"spawn_timeout"`
	// IdleTimeout is how long a tenant's process stays warm between runs
	// before the pool reaps it, and so also how long decrypted credentials can
	// linger in its memory after the last run.
	// Env: KILASFLOW_SIDECAR_IDLE_TIMEOUT. Default: 5m.
	IdleTimeout time.Duration `koanf:"idle_timeout"`
	// MaxHeapMB is the child's JavaScript heap ceiling. It is a heap bound,
	// not a resident-memory one: Buffer and native allocations live outside
	// V8's old space, which is why MaxRSSMB exists as a second bound.
	// Env: KILASFLOW_SIDECAR_MAX_HEAP_MB. Default: 256.
	MaxHeapMB int `koanf:"max_heap_mb"`
	// MaxRSSMB is the resident-set ceiling the host watchdog enforces by
	// polling the child. Zero disables the watchdog; the container limit stays
	// the hard backstop either way.
	// Env: KILASFLOW_SIDECAR_MAX_RSS_MB. Default: 512.
	MaxRSSMB int `koanf:"max_rss_mb"`
	// MaxProcesses caps how many tenant processes the pool holds at once.
	// Env: KILASFLOW_SIDECAR_MAX_PROCESSES. Default: 16.
	MaxProcesses int `koanf:"max_processes"`
	// MaxOutputBytes caps the decoded result payload one run may return.
	// Env: KILASFLOW_SIDECAR_MAX_OUTPUT_BYTES. Default: 4194304 (4 MiB).
	MaxOutputBytes int64 `koanf:"max_output_bytes"`
}

// Code configures the two Code nodes. The Go Code node needs a toolchain and
// a place to keep what it builds. The JavaScript Code node runs on an engine
// linked into the binary, in worker processes the server starts from its own
// executable, and needs only its limits.
//
// The section is one word because envKeyToPath treats the first underscore as
// the section separator, so code.cache_dir is reachable as
// KILASFLOW_CODE_CACHE_DIR while a two-word section could never be set from
// the environment at all. The JavaScript keys are flat for the same reason:
// code.javascript_timeout is KILASFLOW_CODE_JAVASCRIPT_TIMEOUT, where a
// nested code.javascript.timeout could not be reached from the environment.
type Code struct {
	// GoBinary is the go command used to compile Code nodes. It is looked up
	// on PATH when it is not an absolute path.
	// Env: KILASFLOW_CODE_GO_BINARY. Default: "go".
	GoBinary string `koanf:"go_binary"`

	// CacheDir holds compiled artifacts, wazero's translations of them and the
	// toolchain's own build cache. It defaults to a directory inside the data
	// volume, so a container deployment persists all three without extra
	// mounts.
	//
	// Empty keeps every cache in memory, which is what the deployment got
	// before this key existed: compilation is repeated after a restart and
	// every build needs the toolchain again.
	// Env: KILASFLOW_CODE_CACHE_DIR. Default: "./data/codecache".
	CacheDir string `koanf:"cache_dir"`

	// CacheMaxBytes bounds the artifact and translation directories together.
	// Zero means unbounded.
	//
	// Translations are evicted before artifacts, because a translation is
	// rebuilt from the artifact it belongs to while an artifact needs a Go
	// toolchain that this deployment may not have. The default is generous for
	// the same reason: a deployment with no toolchain cannot afford to lose
	// the artifacts, so eviction is a last resort rather than housekeeping.
	// Env: KILASFLOW_CODE_CACHE_MAX_BYTES. Default: 2147483648 (2 GiB).
	CacheMaxBytes int64 `koanf:"cache_max_bytes"`

	// JavaScriptEnabled runs JavaScript Code nodes, including the ones
	// imported from n8n, on the engine javascript_engine names. Turned off,
	// the node is greyed out in the editor and every run is refused, naming
	// this key.
	// Env: KILASFLOW_CODE_JAVASCRIPT_ENABLED. Default: true.
	JavaScriptEnabled bool `koanf:"javascript_enabled"`

	// JavaScriptEngine is what runs JavaScript Code nodes: "goja", the engine
	// linked into the binary, which needs nothing else, or "node", the
	// Node.js at javascript_node_path, whose V8 is several times faster on
	// code that computes a lot. Both give the same answers under the same
	// limits. Node.js is no sandbox, so "node" runs only on Linux and only
	// where the kernel grants a worker every layer of confinement: PID,
	// network and IPC namespaces, a user apart from the server's, and
	// landlock. The server starts one worker at boot and refuses to boot
	// where the kernel does not, which is the case in a container under
	// Docker's default seccomp profile.
	// Env: KILASFLOW_CODE_JAVASCRIPT_ENGINE. Default: "goja".
	JavaScriptEngine string `koanf:"javascript_engine"`

	// JavaScriptNodePath is the Node.js executable the "node" engine runs,
	// version 22.8 or later. KilasFlow ships none. Empty is the node on the
	// server's PATH. It is checked at boot, and not read by the goja engine.
	// Env: KILASFLOW_CODE_JAVASCRIPT_NODE_PATH. Default: "".
	JavaScriptNodePath string `koanf:"javascript_node_path"`

	// JavaScriptTimeout bounds the user's own program in one JavaScript Code
	// node run. Setting up the engine, loading a library, handling the input
	// and output and, with goja, waiting for memory are not counted. A node's
	// own time limit may lower it, never raise it. At most 5m, because a
	// backtracking regular expression can overrun its limit by up to this long.
	// Env: KILASFLOW_CODE_JAVASCRIPT_TIMEOUT. Default: 10s.
	JavaScriptTimeout time.Duration `koanf:"javascript_timeout"`

	// JavaScriptMaxConcurrent bounds how many JavaScript Code nodes run at
	// once across the server, and so how many worker processes run them;
	// more wait their turn. Tenants take turns, and one with no script at work
	// gets a place beside these once the others' have all run for a second. Zero
	// means one per CPU, and in a container with a memory limit no more than one
	// per 64 MiB of it.
	// Env: KILASFLOW_CODE_JAVASCRIPT_MAX_CONCURRENT. Default: 0.
	JavaScriptMaxConcurrent int `koanf:"javascript_max_concurrent"`

	// JavaScriptHeapCeilingMB is one worker process's live heap, in MiB, at
	// which its JavaScript Code node is stopped with a memory-limit error.
	// Scripts run in workers apart from the server, so a runaway script costs
	// a worker, never the server; on Linux a worker that outgrows this in one
	// step is stopped by an address-space limit of four times it plus 3 GiB,
	// or by the kernel, which is asked to choose workers first. Budget up to
	// javascript_max_concurrent workers of this size. Zero means 1024, or half
	// the container's memory limit where that is less.
	// Env: KILASFLOW_CODE_JAVASCRIPT_HEAP_CEILING_MB. Default: 0.
	JavaScriptHeapCeilingMB int `koanf:"javascript_heap_ceiling_mb"`

	// JavaScriptMaxInputBytes bounds a JavaScript Code node's input, as JSON.
	// Larger input is refused before the engine is involved at all.
	// Env: KILASFLOW_CODE_JAVASCRIPT_MAX_INPUT_BYTES. Default: 33554432 (32 MiB).
	JavaScriptMaxInputBytes int64 `koanf:"javascript_max_input_bytes"`

	// JavaScriptMaxOutputBytes bounds the items one JavaScript Code node run
	// returns, as JSON.
	// Env: KILASFLOW_CODE_JAVASCRIPT_MAX_OUTPUT_BYTES. Default: 16777216 (16 MiB).
	JavaScriptMaxOutputBytes int64 `koanf:"javascript_max_output_bytes"`

	// JavaScriptMaxConsoleBytes bounds the console output one JavaScript Code
	// node run keeps. Output past it is dropped, with a marker saying so.
	// Env: KILASFLOW_CODE_JAVASCRIPT_MAX_CONSOLE_BYTES. Default: 65536 (64 KiB).
	JavaScriptMaxConsoleBytes int64 `koanf:"javascript_max_console_bytes"`

	// JavaScriptMaxHostCalls bounds the helper calls a JavaScript Code node's
	// code makes: this.helpers.httpRequest, getBinaryDataBuffer and
	// prepareBinaryData. It is a budget per run in "Run once for all items"
	// mode and per item in "Run once for each item" mode. Waiting for the
	// server is not charged to the time limit, so this is what bounds it.
	// Env: KILASFLOW_CODE_JAVASCRIPT_MAX_HOST_CALLS. Default: 100.
	JavaScriptMaxHostCalls int `koanf:"javascript_max_host_calls"`

	// JavaScriptWorkerUID is the user every JavaScript worker process runs
	// as, on Linux, set together with javascript_worker_gid: a user of its
	// own, with none of the server's groups, so the server's files are out
	// of its reach by their permissions as well, as long as they are not
	// world-readable. It must not be the server's own user. Starting a
	// worker as another user needs CAP_SETUID and CAP_SETGID, which a server
	// running as root has, and the kilasflow binary executable by that user;
	// the server starts one worker at boot and refuses to boot when it
	// cannot, rather than run a script as itself. Unset, each worker
	// runs in user, PID, network and IPC namespaces of its own where the
	// kernel allows them, and as the server's user where it does not; the
	// server logs once which it got. Zero means unset.
	// Env: KILASFLOW_CODE_JAVASCRIPT_WORKER_UID. Default: 0.
	JavaScriptWorkerUID int `koanf:"javascript_worker_uid"`

	// JavaScriptWorkerGID is the group every JavaScript worker process runs
	// as, set together with javascript_worker_uid. Zero means unset.
	// Env: KILASFLOW_CODE_JAVASCRIPT_WORKER_GID. Default: 0.
	JavaScriptWorkerGID int `koanf:"javascript_worker_gid"`

	// PythonEnabled runs Python Code nodes, including the ones imported from
	// n8n. It is an experiment: what it can do may still change, and nobody
	// independent has reviewed its security yet, so switch it on only where you
	// trust everyone who can edit workflows. Python has its
	// standard library, and no pip, network, files or threads. It is there for the
	// server's own workspace alone, never for another tenant or an embed
	// session. It runs on Linux only, and only where the kernel grants a worker
	// every layer of confinement, as javascript_engine: node does, so not in a
	// container under Docker's default seccomp profile. Where it cannot run, the
	// server starts without it and says why in its log and on the node. Turned
	// off, it costs no memory, and an imported Python node is kept as it is,
	// without running.
	// Env: KILASFLOW_CODE_PYTHON_ENABLED. Default: false.
	PythonEnabled bool `koanf:"python_enabled"`

	// PythonTimeout bounds the running time of the code in one Python Code
	// node run. A node's own time limit may lower it, never raise it. At most
	// 5m.
	// Env: KILASFLOW_CODE_PYTHON_TIMEOUT. Default: 10s.
	PythonTimeout time.Duration `koanf:"python_timeout"`

	// PythonMemoryMB is the memory, in MiB, that the code of one Python Code
	// node may fill, from 64 to 2048; the interpreter takes about 20 of it.
	// Code that needs more is stopped with a memory-limit error. Budget up to
	// python_max_concurrent workers of this size. Zero means 512, or half the
	// container's memory limit where that is less.
	// Env: KILASFLOW_CODE_PYTHON_MEMORY_MB. Default: 0.
	PythonMemoryMB int `koanf:"python_memory_mb"`

	// PythonMaxConcurrent bounds how many Python Code nodes run at once, and
	// so how many worker processes run them; more wait their turn. Zero means
	// one per CPU, and in a container with a memory limit no more than one per
	// 128 MiB of it.
	//
	// Python workers run as javascript_worker_uid and javascript_worker_gid
	// where those are set, and the javascript_max_input_bytes,
	// javascript_max_output_bytes and javascript_max_console_bytes limits hold
	// for Python too.
	// Env: KILASFLOW_CODE_PYTHON_MAX_CONCURRENT. Default: 0.
	PythonMaxConcurrent int `koanf:"python_max_concurrent"`
}

// The engines code.javascript_engine names.
const (
	JavaScriptEngineGoja = "goja"
	JavaScriptEngineNode = "node"
)

// MaxJavaScriptTimeout is the highest code.javascript_timeout accepted. A
// backtracking regular expression can overrun a script's limit by about this
// long, so the ceiling is kept to minutes.
const MaxJavaScriptTimeout = 5 * time.Minute

// The bounds of code.python_memory_mb, which are the interpreter's own
// (internal/pyrun).
const (
	MinPythonMemoryMB = 64
	MaxPythonMemoryMB = 2048
)

// Commands configures the Execute Command node, which runs a program on the
// machine, or in the container, that KilasFlow itself runs in.
//
// It is there for the owner of the server: in the server's own workspace
// (auth.bootstrap_tenant), whose commands run as KilasFlow's own user and reach
// what that user reaches. Any other tenant has it only where nodes.grant names
// it, and its commands are then confined by the kernel to that tenant's folder,
// with no network. An embed session and a scoped API key never have it.
//
// The published image holds no shell and no programs, so there is nothing for
// the node to run in it; Dockerfile.commands builds one that has them.
type Commands struct {
	// Mode says whether commands may run: `auto`, `on` or `off`.
	//
	// `auto` runs them on a server that has asked for a sign-in from its first
	// day, once it has its owner. Without a sign-in the server takes everybody who
	// reaches its port for its owner, and a page open in the owner's browser
	// reaches it too, so each of them would have a shell on this machine. What
	// they made then is still there when a sign-in comes later. `on` runs commands
	// on such a server as well: choose it where nobody else could reach the port,
	// or after you looked over its workflows and API keys. `off` runs none.
	// Env: KILASFLOW_COMMANDS_MODE. Default: "auto".
	Mode string `koanf:"mode"`
	// Root holds each tenant's folder that commands start in where files.root is
	// not set. With files.root they start in the tenant's folder there, so a
	// command and the Read/Write Files from Disk node see the same files. The
	// temporary folders of confined commands are always here.
	// Env: KILASFLOW_COMMANDS_ROOT. Default: "./data/commands".
	Root string `koanf:"root"`
	// Variables names variables of the server's own environment that commands in its
	// own workspace also get. Without it they get PATH, HOME, USER, LOGNAME,
	// LANG, LC_ALL, TZ and TMPDIR. A name that starts with KILASFLOW_, or that
	// another setting reads a secret from, is refused.
	// Env: KILASFLOW_COMMANDS_VARIABLES (comma separated). Default: [].
	Variables []string `koanf:"variables"`
	// Timeout ends one command, and everything it started. A node can ask for
	// less, and the workflow's own time limit ends it too, which is
	// execution.default_timeout, two minutes, unless its settings name another.
	// Env: KILASFLOW_COMMANDS_TIMEOUT. Default: "30m".
	Timeout time.Duration `koanf:"timeout"`
	// MaxOutputBytes is how much a command may print. One that prints more to its
	// standard output is ended; of its standard error the end is kept.
	// Env: KILASFLOW_COMMANDS_MAX_OUTPUT_BYTES. Default: 1048576 (1 MiB).
	MaxOutputBytes int64 `koanf:"max_output_bytes"`
	// MaxMemoryMB is the memory a command and everything it started may hold
	// together, looked at a few times a second. Zero sets no limit.
	// Env: KILASFLOW_COMMANDS_MAX_MEMORY_MB. Default: 2048.
	MaxMemoryMB int `koanf:"max_memory_mb"`
	// MaxProcesses is how many processes a command may have at once, looked at
	// with the memory.
	// Env: KILASFLOW_COMMANDS_MAX_PROCESSES. Default: 256.
	MaxProcesses int `koanf:"max_processes"`
	// MaxConcurrent is how many commands of the server's own workspace run at
	// once in this process, and how many of all other tenants together, of which
	// one tenant gets half at most. The next one waits.
	// Env: KILASFLOW_COMMANDS_MAX_CONCURRENT. Default: 4.
	MaxConcurrent int `koanf:"max_concurrent"`
}

// CodingAgent configures the Coding Agent node, which gives Claude Code or
// OpenCode a task to do in a folder. It is the one node that starts a program
// a workflow directs, so it is off until an operator says where that may
// happen; the guide, guides/coding-agent, walks through both ways.
//
// `kilasflow agent-runner` reads the same section, on the machine or in the
// container it runs in: there `mode` means nothing, and everything else but
// `runner_url` is the runner's own.
//
// The section name is one word because envKeyToPath treats the first
// underscore as the section separator.
type CodingAgent struct {
	// Mode says where agents run: `off`, `host` or `runner`.
	//
	// `host` starts them on this machine, as this server's user. The kernel
	// confines each run to its folder (see confine), and still a workflow's
	// author then has a program running beside KilasFlow: choose it on a
	// machine set aside for this, whose workflow authors you trust.
	//
	// `runner` hands runs to a `kilasflow agent-runner` at runner_url, in
	// another container or on another machine, which holds neither the
	// database nor the encryption key. It is the way to go when more than one
	// customer uses the server, and the only one for the published image, which
	// holds no agent.
	// Env: KILASFLOW_CODINGAGENT_MODE. Default: "off".
	Mode string `koanf:"mode"`
	// Tenants lists the tenants whose workflows may run agents. Empty, the
	// default, is the one tenant of a server without customers, `default`.
	// `"*"` is every tenant, whose agents then share a machine with only the
	// kernel's confinement between them. An embed session and a scoped API key
	// may never use the node, whatever this says.
	// Env: KILASFLOW_CODINGAGENT_TENANTS (comma separated). Default: [].
	Tenants []string `koanf:"tenants"`
	// MaxPermission is the most a node may let its agent do: `readOnly`,
	// `edit`, `commands` (edit, and run the commands the node lists) or `full`
	// (edit, and run any command).
	// Env: KILASFLOW_CODINGAGENT_MAX_PERMISSION. Default: "edit".
	MaxPermission string `koanf:"max_permission"`
	// WorkspaceRoot is where the folders agents work in are, each tenant's in a
	// directory of its own. It must hold nothing else of KilasFlow's.
	// Env: KILASFLOW_CODINGAGENT_WORKSPACE_ROOT. Default: "./data/agents/workspaces".
	WorkspaceRoot string `koanf:"workspace_root"`
	// SharedWorkspace drops the tenant's own directory, so a node's folder is
	// one directly inside workspace_root, such as a checkout already there. It
	// needs exactly one tenant.
	// Env: KILASFLOW_CODINGAGENT_SHARED_WORKSPACE. Default: false.
	SharedWorkspace bool `koanf:"shared_workspace"`
	// StateRoot holds the agents' conversations and their scratch.
	// Env: KILASFLOW_CODINGAGENT_STATE_ROOT. Default: "./data/agents/state".
	StateRoot string `koanf:"state_root"`
	// ClaudePath is Claude Code's program, a path or a name on PATH. KilasFlow
	// ships no agent: install the ones you want. Empty switches it off.
	// Env: KILASFLOW_CODINGAGENT_CLAUDE_PATH. Default: "claude".
	ClaudePath string `koanf:"claude_path"`
	// OpenCodePath is OpenCode's program, like claude_path.
	// Env: KILASFLOW_CODINGAGENT_OPENCODE_PATH. Default: "opencode".
	OpenCodePath string `koanf:"opencode_path"`
	// Confine keeps each agent, and everything it starts, to its folder, its
	// own scratch and the system's programs, through the kernel's landlock. It
	// needs Linux 6.2, and the server refuses to start without it. Turned off,
	// an agent that may run commands can do whatever the user it runs as can,
	// which includes reading other tenants' folders.
	// Env: KILASFLOW_CODINGAGENT_CONFINE. Default: true.
	Confine bool `koanf:"confine"`
	// ReadPaths are directories a confined agent may also read and run programs
	// from, such as a toolchain in a home directory.
	// Env: KILASFLOW_CODINGAGENT_READ_PATHS (comma separated). Default: [].
	ReadPaths []string `koanf:"read_paths"`
	// Network lets the commands an agent runs reach the internet, through a web
	// proxy that applies the outbound section's rules: its allowed hosts, and no
	// private address. Off, only the model can be reached. On a kernel before
	// Linux 6.7 a program that ignores the proxy is not stopped.
	// Env: KILASFLOW_CODINGAGENT_NETWORK. Default: false.
	Network bool `koanf:"network"`
	// SubscriptionTenant names the one tenant whose nodes may use the
	// subscriptions signed in to on the machine that runs agents: a Claude plan
	// in Claude Code, ChatGPT or GitHub Copilot in OpenCode. It is for a server
	// that is one person's own, `default` there. Empty, the default, is nobody,
	// and `"*"` is not accepted: a subscription belongs to the person who pays
	// for it, so a tenant with more than one user is refused too. Needs confine.
	//
	// KilasFlow never signs in and never stores a sign-in: its owner does it
	// with the agent's own program, in login_root, or puts what
	// `claude setup-token` printed in CLAUDE_CODE_OAUTH_TOKEN in the
	// environment of the process that runs agents.
	// Env: KILASFLOW_CODINGAGENT_SUBSCRIPTION_TENANT. Default: "".
	SubscriptionTenant string `koanf:"subscription_tenant"`
	// SubscriptionUnconfined lets subscription_tenant work with confine off,
	// which is the only way on a Mac or on Windows: their kernels have no
	// landlock. An agent is then not kept to its folder, so a program it runs
	// could read the sign-in and any file this server's user can. It is for a
	// laptop that is one person's own, whose workflows only that person writes.
	// The server warns at every start while it is on.
	// Env: KILASFLOW_CODINGAGENT_SUBSCRIPTION_UNCONFINED. Default: false.
	SubscriptionUnconfined bool `koanf:"subscription_unconfined"`
	// SubscriptionMaxPermission is the most a run with a subscription may let
	// its agent do, on top of max_permission. The agent's program has to hold
	// the sign-in, so with `commands` or `full` a program that the agent runs
	// could read it: raise it only where you trust what is in the folders.
	// Env: KILASFLOW_CODINGAGENT_SUBSCRIPTION_MAX_PERMISSION. Default: "edit".
	SubscriptionMaxPermission string `koanf:"subscription_max_permission"`
	// LoginRoot is where the sign-ins are: `claude` in it is a Claude Code
	// configuration directory (CLAUDE_CONFIG_DIR), and OpenCode's data directory
	// (XDG_DATA_HOME) is login_root itself. Settings, plugins and hooks put in
	// `claude` are deleted.
	// Env: KILASFLOW_CODINGAGENT_LOGIN_ROOT. Default: "./data/agents/login".
	LoginRoot string `koanf:"login_root"`
	// Timeout is the longest one run may take. The workflow's own time limit
	// (execution.default_timeout, or its settings) ends a run too.
	// Env: KILASFLOW_CODINGAGENT_TIMEOUT. Default: 15m.
	Timeout time.Duration `koanf:"timeout"`
	// MaxTurns is the most times one run may call the model.
	// Env: KILASFLOW_CODINGAGENT_MAX_TURNS. Default: 50.
	MaxTurns int `koanf:"max_turns"`
	// MaxBudgetUSD is the most one run may cost, by the agent's own estimate at
	// list prices in US dollars.
	// Env: KILASFLOW_CODINGAGENT_MAX_BUDGET_USD. Default: 5.
	MaxBudgetUSD float64 `koanf:"max_budget_usd"`
	// MaxOutputBytes is the most one agent may print in a run.
	// Env: KILASFLOW_CODINGAGENT_MAX_OUTPUT_BYTES. Default: 33554432 (32 MiB).
	MaxOutputBytes int64 `koanf:"max_output_bytes"`
	// MaxConcurrent is how many agents run at once; the others wait, on their
	// workflow's time.
	// Env: KILASFLOW_CODINGAGENT_MAX_CONCURRENT. Default: 2.
	MaxConcurrent int `koanf:"max_concurrent"`
	// SessionRetention is how long a conversation nobody continues is kept.
	// Env: KILASFLOW_CODINGAGENT_SESSION_RETENTION. Default: 168h.
	SessionRetention time.Duration `koanf:"session_retention"`
	// RunnerURL is where the runner listens, for mode `runner`. Runs carry API
	// keys, so it must be https unless the host is on this machine or a private
	// network.
	// Env: KILASFLOW_CODINGAGENT_RUNNER_URL. Default: "".
	RunnerURL string `koanf:"runner_url"`
	// RunnerTokenEnv names the environment variable holding the secret the
	// server and its runner share, at least 32 characters
	// (`openssl rand -hex 32`). It never comes from the config file.
	// Env: KILASFLOW_CODINGAGENT_RUNNER_TOKEN_ENV. Default: "KILASFLOW_CODINGAGENT_RUNNER_TOKEN".
	RunnerTokenEnv string `koanf:"runner_token_env"`
	// RunnerListen is the address `kilasflow agent-runner` listens on.
	// Env: KILASFLOW_CODINGAGENT_RUNNER_LISTEN. Default: "127.0.0.1:8090".
	RunnerListen string `koanf:"runner_listen"`
}

// Log configures structured logging.
type Log struct {
	// Level is one of debug, info, warn or error. Unknown values fall back to
	// info rather than refusing to start.
	// Env: KILASFLOW_LOG_LEVEL. Default: "info".
	Level string `koanf:"level"`
	// Format is "text" for local reading or "json" for production log
	// pipelines.
	// Env: KILASFLOW_LOG_FORMAT. Default: "text".
	Format string `koanf:"format"`
	// ExecutionLevel chooses which terminal-execution lines are written. Every
	// execution that reaches a terminal state (succeeded, failed, cancelled)
	// leaves one structured line with its status, execution, workflow, failing
	// node and error: WARN for a failed run, INFO for any other. "info" writes
	// all of them, "warn" only the failed ones, "off" none. The line is also
	// subject to log.level, so a "warn" log.level drops the INFO lines whatever
	// this says.
	// Env: KILASFLOW_LOG_EXECUTION_LEVEL. Default: "info".
	ExecutionLevel string `koanf:"execution_level"`
}

// Default returns the configuration used when nothing is overridden.
func Default() Config {
	return Config{
		Server: Server{
			Host:              "0.0.0.0",
			Port:              8080,
			ReadHeaderTimeout: 10 * time.Second,
			ShutdownTimeout:   15 * time.Second,
		},
		Database: Database{
			Driver:            "sqlite",
			DSN:               "./data/kilasflow.db",
			CopyBeforeUpgrade: true,
			// Left at zero so PoolSize works them out after every layer has
			// merged. A number here could not follow execution.max_concurrent,
			// because koanf cannot tell a default of 1 apart from a file that
			// says 1 — which is how a PostgreSQL install came to run ten
			// execution workers, a scheduler, the webhook handler and every API
			// request through a single connection while config.example.yaml
			// advertised ten.
			MaxOpenConns: 0,
			MaxIdleConns: 0,
		},
		Datastore: Datastore{
			// Kept equal to datastore.DefaultLimits, which a test pins.
			MaxDatastoresPerTenant: 100,
			MaxColumnsPerDatastore: 100,
			MaxRowsPerDatastore:    100_000,
			MaxValueBytes:          1 << 20,
			MaxFileBytes:           10 << 20,
		},
		Security: Security{
			EncryptionKeyEnv:          "KILASFLOW_ENCRYPTION_KEY",
			SecondaryEncryptionKeyEnv: "KILASFLOW_ENCRYPTION_KEY_SECONDARY",
			LegacySeals:               LegacySealsOpen,
		},
		Google: Google{
			ClientSecretEnv: "KILASFLOW_GOOGLE_CLIENT_SECRET",
		},
		Auth: Auth{
			Enabled:       AuthAuto,
			SigningKeyEnv: "KILASFLOW_AUTH_SIGNING_KEY",
			SessionTTL:    12 * time.Hour,
			// Spelled out rather than imported from the repository package,
			// which would point configuration at persistence. It matches
			// repository.DefaultTenantID so that a fresh install and an
			// upgraded one bootstrap into the same tenant, and the rows an
			// upgraded install already has stay reachable.
			BootstrapTenant:      "default",
			BootstrapPasswordEnv: "KILASFLOW_BOOTSTRAP_PASSWORD",
			OperatorKeyEnv:       "KILASFLOW_AUTH_OPERATOR_KEY",
		},
		Outbound: OutboundHTTP{
			AllowPrivateNetworks: false,
			MaxRedirects:         5,
			MaxResponseBytes:     8 << 20,
			Timeout:              30 * time.Second,
		},
		Endpoints: Endpoints{
			WorkspaceHosts: true,
		},
		Webhook: Webhook{
			MaxBodyBytes:        1 << 20,
			MaxUploadBytes:      32 << 20,
			ResponseTimeout:     30 * time.Second,
			RequireAuth:         false,
			ChatCallerPerMinute: 30,
			// Kept equal to eventstream.DefaultStreams and DefaultTenantStreams.
			MaxStreams:          5000,
			MaxStreamsPerTenant: 2000,
		},
		Metrics: Metrics{
			Enabled:     false,
			Host:        "127.0.0.1",
			Port:        9090,
			TenantLabel: "off",
			TopTenants:  10,
		},
		AI: AI{
			// Durable by default, unlike ratelimit.store: a conversation that
			// vanishes on restart, or reads differently on each worker, looks
			// like an agent that forgets for no reason, and the bounds are the
			// node's own either way.
			MemoryStore: "database",
			// Repeats repository.DefaultChatMemoryMessagesPerTenant (a test in
			// cmd/kilasflow pins the two): 2,500 conversations at Simple
			// Memory's default window of 40 messages.
			MaxMemoryMessagesPerTenant: 100_000,
		},
		RateLimit: RateLimit{
			Store:            "memory",
			RunPerMinute:     120,
			WebhookPerMinute: 600,
			EventsPerMinute:  600,
		},
		Embed: Embed{
			SigningKeyEnv: "KILASFLOW_EMBED_SIGNING_KEY",
			SessionTTL:    15 * time.Minute,
		},
		// Empty on purpose. The editor draws a header bar as soon as a name or a
		// logo is present, so any non-empty default — branding.name used to be
		// "KilasFlow" — would add one to every white-label embed that already
		// exists. See Branding.
		Branding: Branding{},
		Execution: Execution{
			MaxConcurrent:  10,
			DefaultTimeout: 2 * time.Minute,
			// Keep every execution. See the field.
			Retention: 0,
			MakeRoom:  Auto,
			// Frequent enough that a wait whose process died is settled soon
			// after the next boot, coarse enough that the sweep is not a
			// per-second query on an idle install.
			WaitSweepInterval: 10 * time.Second,
			// An hour, matching n8n's EXECUTIONS_TIMEOUT_MAX default. A
			// workflow that asks for more than this is asking for a run that
			// holds a worker for the rest of the day.
			MaxTimeout: time.Hour,
			// Deep enough for any burst a sender's retries would also absorb,
			// shallow enough that a flood drains in well under a minute.
			MaxQueuedPerTenant: 10000,
			// Kept equal to consumer.DefaultPerTenant and DefaultPerProcess.
			MaxConsumersPerTenant: 50,
			MaxConsumers:          1000,
			// Kept equal to engine.DefaultFastConcurrency. A fast run spends
			// its time waiting for a database, so more than there are cores.
			FastConcurrency: 32,
		},
		History: History{
			// Keep everything. Deleting a customer's history is not a default
			// anyone should get by not reading the configuration reference.
			Retention:   0,
			MaxVersions: 0,
		},
		Idempotency: Idempotency{
			// On by default, unlike the retention bounds above: a retried
			// request that runs twice is a duplicate the customer did not ask
			// for, and the guarantee is worth more than the day of keys it
			// costs. A day covers the retry a client makes after an outage;
			// it is not meant to be a ledger.
			Retention: 24 * time.Hour,
		},
		Notifications: Notifications{
			SigningKeyEnv: "KILASFLOW_NOTIFICATIONS_SIGNING_KEY",
			MaxAttempts:   defaultNotificationAttempts,
			// A week of delivery log: long enough to diagnose an endpoint
			// that failed over a weekend, short enough that the outbox of a
			// busy tenant stays small.
			Retention: 7 * 24 * time.Hour,
			Timeout:   10 * time.Second,
		},
		SQL: SQLNodes{
			// Both sit well above the node defaults (10,000 rows, 30 seconds):
			// the ceiling exists to stop a document asking for something
			// absurd, not to second-guess an author who knows their own data.
			// Kept equal to sqlnode.DefaultCeiling, which a test pins.
			MaxRows:             50_000,
			MaxStatementTimeout: 5 * time.Minute,
			// Beside the default database and binary.root, so all three
			// share a volume and a backup. See the field for why SQLite
			// credentials are confined by default.
			SQLiteRoot: "./data/sqlite",
			// Kept equal to sqlnode.DefaultPoolIdle and DefaultPoolIdleTime.
			PoolConnections: 10,
			PoolIdleTime:    time.Minute,
		},
		Credential: Credential{
			// Short on purpose. A person is watching this one: a probe that
			// takes half a minute to say "unreachable" has already been given
			// up on.
			TestTimeout: 10 * time.Second,
		},
		Binary: Binary{
			// Beside the default database, so the two share a volume and a
			// backup. See the field for why this is on by default.
			Root:     "./data/binary",
			MaxBytes: 16 << 20,
		},
		Files: Files{
			// Off: a server only touches its own disk for a workflow when
			// the operator says where.
			Root: "",
		},
		Packs: Packs{
			// Empty disables directory loading: the default deployment runs
			// the embedded packs only, exactly as before.
			Dir: "",
		},
		Sidecar: Sidecar{
			// Off by default, and every field below is the value used when an
			// operator turns it on without overriding the limits.
			Enabled:     false,
			RuntimeDir:  "./data/sidecar",
			PackagesDir: "",
			NodePath:    "",
			// Kept equal to sidecar.DefaultLimits, which a test pins. The
			// numbers are conservative because the code across the socket is
			// third party.
			Timeout:        30 * time.Second,
			SpawnTimeout:   15 * time.Second,
			IdleTimeout:    5 * time.Minute,
			MaxHeapMB:      256,
			MaxRSSMB:       512,
			MaxProcesses:   16,
			MaxOutputBytes: 4 << 20,
		},
		MCP: MCP{Enabled: true},
		Commands: Commands{
			Mode:           CommandsAuto,
			Root:           "./data/commands",
			Timeout:        30 * time.Minute,
			MaxOutputBytes: 1 << 20,
			MaxMemoryMB:    2048,
			MaxProcesses:   256,
			MaxConcurrent:  4,
		},
		CodingAgent: CodingAgent{
			// Off, and the narrowest useful ceilings for when it is not.
			Mode:                      "off",
			MaxPermission:             "edit",
			WorkspaceRoot:             "./data/agents/workspaces",
			StateRoot:                 "./data/agents/state",
			SubscriptionMaxPermission: "edit",
			LoginRoot:                 "./data/agents/login",
			ClaudePath:                "claude",
			OpenCodePath:              "opencode",
			Confine:                   true,
			Timeout:                   15 * time.Minute,
			MaxTurns:                  50,
			MaxBudgetUSD:              5,
			MaxOutputBytes:            32 << 20,
			MaxConcurrent:             2,
			SessionRetention:          7 * 24 * time.Hour,
			RunnerTokenEnv:            "KILASFLOW_CODINGAGENT_RUNNER_TOKEN",
			RunnerListen:              "127.0.0.1:8090",
		},
		Code: Code{
			// The go command on PATH, which is what a self-hosted install and
			// a development machine have; the distroless image has neither,
			// and the diagnostic tells its operator to point this somewhere.
			GoBinary: "go",
			// Inside the data volume the Dockerfile already declares, so the
			// caches survive a container restart with nothing extra mounted.
			CacheDir: "./data/codecache",
			// 2 GiB. Generous on purpose: eviction can force a rebuild that a
			// deployment without a toolchain cannot perform at all.
			CacheMaxBytes: 2147483648,
			// The engine is linked into the binary, so there is nothing to
			// install; the limits match jsrun.DefaultLimits.
			JavaScriptEnabled:         true,
			JavaScriptEngine:          JavaScriptEngineGoja,
			JavaScriptNodePath:        "",
			JavaScriptTimeout:         10 * time.Second,
			JavaScriptMaxInputBytes:   32 << 20,
			JavaScriptMaxOutputBytes:  16 << 20,
			JavaScriptMaxConsoleBytes: 64 << 10,
			JavaScriptMaxHostCalls:    100,
			PythonTimeout:             10 * time.Second,
		},
		Log: Log{
			Level:          "info",
			Format:         "text",
			ExecutionLevel: "info",
		},
	}
}

// Load builds a Config from defaults, then the YAML file at path if it exists,
// then KILASFLOW_* environment variables.
//
// A missing config file is not an error here: kilasflow is meant to run with no
// configuration at all, and config.yaml is the name it looks for by default. A
// caller whose operator named the file themselves wants LoadExplicit, where
// absence is a mistake worth stopping for.
func Load(path string) (Config, error) {
	return load(path, false)
}

// LoadExplicit builds a Config the way Load does, but treats a missing file as
// an error.
//
// It exists because silence used to be indistinguishable from success in both
// directions: `kilasflow -config /etc/kilasflow/does-not-exist.yaml` booted on
// defaults with no warning, so an operator who mistyped a path — or who moved a
// file and forgot — believed their egress and storage settings were applied.
func LoadExplicit(path string) (Config, error) {
	return load(path, true)
}

// load merges defaults, an optional file, and the environment, then warns about
// anything in either source that matched no configuration key.
func load(path string, mustExist bool) (Config, error) {
	k := koanf.New(".")

	if err := k.Load(structs.Provider(Default(), "koanf"), nil); err != nil {
		return Config{}, fmt.Errorf("load defaults: %w", err)
	}

	// Out of the defaults, so that a number somebody set can be told from the default.
	k.Delete("execution.max_concurrent")

	fileRead := false
	if path != "" {
		err := k.Load(file.Provider(path), yaml.Parser())
		switch {
		case err == nil:
			fileRead = true
		case isNotExist(err):
			if mustExist {
				return Config{}, fmt.Errorf("config file %s does not exist", path)
			}
		default:
			return Config{}, fmt.Errorf("load %s: %w", path, err)
		}
	}

	// Read before the environment is merged, so a key left over in the tree
	// afterwards is known to come from the file and not from a variable that
	// happens to land on the same path.
	fileKeys := k.Keys()

	// ProviderWithValue rather than Provider so a list-valued key can come from
	// the environment at all: the default decoder turns one string into a
	// one-element slice, which is why outbound.allowed_hosts,
	// outbound.allowed_private_endpoints and embed.allowed_origins used to
	// accept at most one entry from an environment variable — while the
	// generated reference documented an Env var for each of them.
	//
	// The variable behind each path is kept for the unknown-key warning, which
	// has to name it and has to tell a variable the process reads itself from a
	// typo.
	suppliedBy := map[string]string{}
	provider := env.ProviderWithValue(EnvPrefix, ".", func(name, value string) (string, any) {
		path, parsed := envValue(name, value)
		suppliedBy[path] = name
		return path, parsed
	})
	if err := k.Load(provider, nil); err != nil {
		return Config{}, fmt.Errorf("load environment: %w", err)
	}

	var cfg Config
	if err := k.UnmarshalWithConf("", &cfg, koanf.UnmarshalConf{Tag: "koanf"}); err != nil {
		return Config{}, fmt.Errorf("unmarshal config: %w", err)
	}

	// After the merge rather than before it, so an operator who raises only
	// execution.max_concurrent sees the pool follow without also having to
	// know that it exists.
	cfg.poolSet = Database{Driver: cfg.Database.Driver, MaxOpenConns: cfg.Database.MaxOpenConns, MaxIdleConns: cfg.Database.MaxIdleConns}
	if cfg.runsSet = k.Exists("execution.max_concurrent"); !cfg.runsSet {
		cfg.Execution.MaxConcurrent = Default().Execution.MaxConcurrent
	}
	cfg.Database.MaxOpenConns, cfg.Database.MaxIdleConns = cfg.Database.PoolSize(cfg.Execution.MaxConcurrent)
	cfg.Auth.Enabled = cfg.Auth.Enabled.normalize()
	cfg.Execution.MakeRoom = cfg.Execution.MakeRoom.normalize()

	if err := cfg.Validate(); err != nil {
		return Config{}, err
	}

	warnUnknownKeys(cfg, fileKeys, suppliedBy, path, fileRead)
	return cfg, nil
}

// LowerRuns has at most this many runs work at once, unless a number was set, and
// the database pool follow where that was left open too. It reports whether that
// changed anything.
func (c *Config) LowerRuns(most int) bool {
	if c.runsSet || c.Execution.MaxConcurrent <= most {
		return false
	}
	c.Execution.MaxConcurrent = most
	c.Database.MaxOpenConns, c.Database.MaxIdleConns = c.poolSet.PoolSize(most)
	return true
}

// waitingRuns is how many runs may wait for another service for each that works.
const waitingRuns = 50

// WaitingRuns is how many runs may wait for another service beside those that work, or
// 0 where a number of runs was set, which they all count for.
func (c *Config) WaitingRuns() int {
	if c.runsSet {
		return 0
	}
	return waitingRuns * c.Execution.MaxConcurrent
}

// envValue maps one environment variable to a koanf path and value.
//
// A key whose target is a list is split on commas, because that is the only way
// a container deployment with no mounted file can allow two hosts, two private
// endpoints, or two embed origins. Everything else stays a string: a DSN, a
// password, or a path may legitimately contain a comma, and splitting those
// would corrupt a value that was perfectly correct.
func envValue(key, value string) (string, any) {
	path := envKeyToPath(key)
	if listPaths[path] {
		return path, splitList(value)
	}
	return path, value
}

// splitList turns a comma-separated environment value into its entries.
//
// Empty entries are dropped rather than kept as empty strings: an empty string
// in outbound.allowed_hosts is an entry that matches nothing and would read as
// a configured host, and the same in embed.allowed_origins is an origin that
// can never be normalised.
func splitList(value string) []string {
	parts := strings.Split(value, ",")
	entries := make([]string, 0, len(parts))
	for _, part := range parts {
		if trimmed := strings.TrimSpace(part); trimmed != "" {
			entries = append(entries, trimmed)
		}
	}
	return entries
}

// listPaths holds every leaf path whose field is a slice.
//
// Derived from the struct by reflection rather than listed by hand: a
// hand-written list is one more thing to forget when a slice key is added, and
// the way it fails is an environment variable that silently keeps only its
// first entry — the exact defect this exists to remove.
var listPaths = sliceFieldPaths()

// warnUnknownKeys reports every key that matches no field, with the nearest key
// that does when one is close enough to be a plausible correction.
//
// Both a YAML typo and a misspelled KILASFLOW_* variable land here, because
// both reach the merged tree as a path nothing reads: koanf drops what no field
// claims, and the operator is left believing a security setting is in force.
//
// The file's keys and the environment's are checked separately so each warning
// says where its key came from, and names the variable when there is one.
func warnUnknownKeys(cfg Config, fileKeys []string, suppliedBy map[string]string, path string, fileRead bool) {
	known := fieldPaths()
	logger := warningLogger(cfg.Log.Format)
	for _, key := range fileKeys {
		if !known[key] {
			warnUnknownKey(logger, key, configSource(path, fileRead), "", known)
		}
	}

	named := variablesNamedByConfig(cfg)
	for _, key := range slices.Sorted(maps.Keys(suppliedBy)) {
		variable := suppliedBy[key]
		if known[key] || readDirectly(variable, named) {
			continue
		}
		warnUnknownKey(logger, key, "environment", variable, known)
	}
}

// warnUnknownKey logs one unmatched key. The variable is left out for a key
// from the file, and the suggestion is left out when nothing is near enough to
// be a correction rather than a coincidence of length.
func warnUnknownKey(logger *slog.Logger, key, source, variable string, known map[string]bool) {
	attrs := []any{"key", key, "source", source}
	if variable != "" {
		attrs = append(attrs, "variable", variable)
	}
	if nearest := nearestKey(key, known); nearest != "" {
		attrs = append(attrs, "did_you_mean", nearest)
	}
	logger.Warn("configuration key matches nothing and was ignored", attrs...)
}

// Variables under the KILASFLOW_ prefix that the process reads itself, outside
// the configuration tree, and so are not keys that matched nothing.
const (
	// workflowEnvPrefix opens the allowlist behind the $env expression root;
	// workflowEnvironment in cmd/kilasflow reads it.
	workflowEnvPrefix = "KILASFLOW_WORKFLOW_ENV_"
	// externalSecretTokenPrefix is where a secret binding's manager token
	// lives; internal/credentials reads it as BindingTokenEnvPrefix, and a
	// test keeps the two equal.
	externalSecretTokenPrefix = "KILASFLOW_EXTERNAL_SECRET_TOKEN_"
)

// cliVariables are what the kilasflow CLI reads instead of a flag
// (internal/cli), `mcp serve --http` included. It is the same binary as the
// server, so a shell or a container that configures both sets them in the
// server's environment too. A test keeps them equal to what the CLI reads.
var cliVariables = map[string]bool{
	"KILASFLOW_URL":       true,
	"KILASFLOW_TOKEN":     true,
	"KILASFLOW_MCP_TOKEN": true,
}

// makeDevVariable is the port `make dev` runs the editor's own server on. The
// Makefile exports it, so the server beside it has it as well.
const makeDevVariable = "KILASFLOW_WEB_PORT"

// composeVariables are what this repository's Compose files read from .env for
// themselves: the image, the port on the host, the PostgreSQL container's
// account and the agent runner's memory. The same .env is the server's
// env_file, so they reach it too, and "matches nothing and was ignored" about
// the port somebody has just moved reads as if moving it had failed.
var composeVariables = map[string]bool{
	"KILASFLOW_AGENT_RUNNER_MEMORY": true,
	"KILASFLOW_COMMANDS_MEMORY":     true,
	"KILASFLOW_COMMANDS_PACKAGES":   true,
	"KILASFLOW_HOST_ADDRESS":        true,
	"KILASFLOW_HOST_PORT":           true,
	"KILASFLOW_IMAGE":               true,
	"KILASFLOW_POSTGRES_DB":         true,
	"KILASFLOW_POSTGRES_PASSWORD":   true,
	"KILASFLOW_POSTGRES_USER":       true,
}

// readDirectly reports whether the process reads an environment variable itself
// instead of through the configuration tree: one a *_env setting names, a
// workflow variable, a secret binding's manager token, or one of the CLI's. The
// variables of the Compose files and of `make dev` count too: those have read
// them.
//
// Only what is read is exempt. A variable a setting used to name and no longer
// does — the setting was pointed elsewhere — is ignored now, and says so.
func readDirectly(variable string, named map[string]bool) bool {
	return named[variable] ||
		strings.HasPrefix(variable, workflowEnvPrefix) ||
		strings.HasPrefix(variable, externalSecretTokenPrefix) ||
		cliVariables[variable] || composeVariables[variable] || variable == makeDevVariable
}

// variablesNamedByConfig returns the environment variables the configuration
// names rather than holds: the current value of every *_env setting.
//
// The default names come from the same place as a renamed one, so
// KILASFLOW_ENCRYPTION_KEY is covered while security.encryption_key_env is
// untouched and KILASFLOW_MASTER_KEY is covered once it points there. Derived
// from the struct by its koanf tags, like listPaths, because a hand-written
// list is one more thing to forget when a secret is added, and the failure is a
// boot that tells an operator their key was ignored.
func variablesNamedByConfig(cfg Config) map[string]bool {
	names := map[string]bool{}
	collectNamedVariables(reflect.ValueOf(cfg), names)
	return names
}

// collectNamedVariables walks the configuration struct the way
// collectFieldPaths does and records the value of each string field whose key
// ends in _env.
func collectNamedVariables(value reflect.Value, into map[string]bool) {
	for index := range value.NumField() {
		name, tagged := value.Type().Field(index).Tag.Lookup("koanf")
		if !tagged || name == "" || name == "-" {
			continue
		}
		field := value.Field(index)
		for field.Kind() == reflect.Pointer && !field.IsNil() {
			field = field.Elem()
		}
		switch {
		case field.Kind() == reflect.Struct:
			collectNamedVariables(field, into)
		case field.Kind() == reflect.String && strings.HasSuffix(name, "_env"):
			if variable := field.String(); variable != "" {
				into[variable] = true
			}
		}
	}
}

// warningLogger is the logger a loader warning goes through.
//
// The configuration is still being read here, so the logger it configures does
// not exist yet and the warning used to go through slog's default handler:
// text on stderr, which is neither the stream nor the format a deployment
// collects. A JSON pipeline therefore lost the one line saying that a security
// setting had been ignored — the line it exists to hold.
//
// The format is the merged one, so `log.format: json` in the file counts as
// much as KILASFLOW_LOG_FORMAT does: the warnings are raised after the merge,
// when both have been read. A text deployment keeps the default logger, which
// the binary sets to its text handler before loading, so an in-process caller
// — and every test — still reads these warnings from the logger it installed.
func warningLogger(format string) *slog.Logger {
	if strings.EqualFold(strings.TrimSpace(format), "json") {
		return slog.New(slog.NewJSONHandler(os.Stdout, nil))
	}
	return slog.Default()
}

// configSource names the file a key came from, for a warning's benefit.
func configSource(path string, fileRead bool) string {
	if fileRead {
		return path
	}
	return path + " (not found)"
}

// maxSuggestionDistance is how far a suggestion may be from the key it answers.
// Past it the nearest key is a coincidence of length, and offering it sends an
// operator to a setting that has nothing to do with theirs.
const maxSuggestionDistance = 3

// nearestKey finds the configured key closest to an unknown one, so a warning
// names the key the operator probably meant. It returns "" when none is close.
func nearestKey(unknown string, known map[string]bool) string {
	best, bestDistance := "", maxSuggestionDistance+1
	for candidate := range known {
		if distance := editDistance(unknown, candidate); distance < bestDistance {
			best, bestDistance = candidate, distance
		}
	}
	return best
}

// editDistance is the Levenshtein distance between two keys. Keys are short, so
// the quadratic table costs nothing next to reading the file.
func editDistance(left, right string) int {
	previous := make([]int, len(right)+1)
	current := make([]int, len(right)+1)
	for index := range previous {
		previous[index] = index
	}
	for i := 1; i <= len(left); i++ {
		current[0] = i
		for j := 1; j <= len(right); j++ {
			cost := 1
			if left[i-1] == right[j-1] {
				cost = 0
			}
			current[j] = min(previous[j]+1, min(current[j-1]+1, previous[j-1]+cost))
		}
		previous, current = current, previous
	}
	return previous[len(right)]
}

// fieldPaths returns every leaf and section path the Config struct declares.
//
// Sections are included as well as leaves: koanf reports a key for a section
// that holds a scalar only if a file or the environment set one, and a section
// name is never a typo worth warning about on its own.
func fieldPaths() map[string]bool {
	paths := map[string]bool{}
	collectFieldPaths(reflect.TypeOf(Config{}), "", paths, false)
	return paths
}

// sliceFieldPaths returns every leaf path whose field is a slice.
func sliceFieldPaths() map[string]bool {
	paths := map[string]bool{}
	collectFieldPaths(reflect.TypeOf(Config{}), "", paths, true)
	return paths
}

// collectFieldPaths walks the configuration struct through its koanf tags.
//
// onlySlices selects the two jobs this walk does: the full set of known paths,
// and the subset whose values are lists. One walk rather than two, so the two
// answers cannot come from two readings of the same struct that disagree.
func collectFieldPaths(t reflect.Type, prefix string, into map[string]bool, onlySlices bool) {
	for index := range t.NumField() {
		field := t.Field(index)
		name, tagged := field.Tag.Lookup("koanf")
		if !tagged || name == "" || name == "-" {
			continue
		}
		path := name
		if prefix != "" {
			path = prefix + "." + name
		}
		fieldType := field.Type
		for fieldType.Kind() == reflect.Pointer {
			fieldType = fieldType.Elem()
		}
		switch fieldType.Kind() {
		case reflect.Struct:
			if !onlySlices {
				into[path] = true
			}
			collectFieldPaths(fieldType, path, into, onlySlices)
		case reflect.Slice:
			// A slice is a leaf for both jobs: it is a known path, and it is
			// one whose environment value has to be split.
			into[path] = true
		default:
			if !onlySlices {
				into[path] = true
			}
		}
	}
}

// Validate rejects configurations that cannot produce a working server.
func (c Config) Validate() error {
	if c.Server.Port < 1 || c.Server.Port > 65535 {
		return fmt.Errorf("server.port %d out of range", c.Server.Port)
	}

	switch c.Database.Driver {
	case "sqlite", "postgres":
	default:
		return fmt.Errorf("database.driver %q must be sqlite or postgres", c.Database.Driver)
	}

	if c.Database.DSN == "" {
		return fmt.Errorf("database.dsn is required")
	}

	if err := validatePublicURL(c.Server.PublicURL); err != nil {
		return err
	}
	if err := c.validateMCPOAuth(); err != nil {
		return err
	}
	if err := c.validateEndpointsPublicURL(); err != nil {
		return err
	}

	// Zero is the default. A negative limit is a mistake, and taken for the
	// default it would let in what somebody meant to keep out.
	if c.Webhook.MaxUploadBytes < 0 {
		return fmt.Errorf("webhook.max_upload_bytes %d must not be negative", c.Webhook.MaxUploadBytes)
	}

	// Negative is off and zero the default, so only a number past the ceiling
	// is refused: it is not a limit anyone meant, and it would never refuse.
	if c.Webhook.ChatCallerPerMinute > rateLimitPerMinuteCeiling {
		return fmt.Errorf("webhook.chat_caller_per_minute %d must be at most %d (negative turns it off)",
			c.Webhook.ChatCallerPerMinute, rateLimitPerMinuteCeiling)
	}
	if c.Webhook.MaxStreams < 1 || c.Webhook.MaxStreams > maxStreamsCeiling {
		return fmt.Errorf("webhook.max_streams %d must be between 1 and %d", c.Webhook.MaxStreams, maxStreamsCeiling)
	}
	if c.Webhook.MaxStreamsPerTenant < 1 || c.Webhook.MaxStreamsPerTenant > maxStreamsCeiling {
		return fmt.Errorf("webhook.max_streams_per_tenant %d must be between 1 and %d", c.Webhook.MaxStreamsPerTenant, maxStreamsCeiling)
	}

	if err := validateTablePrefix(c.Database.TablePrefix); err != nil {
		return err
	}

	// A negative pool size means "unlimited" to database/sql, which is not
	// something anyone asks for on purpose and is indistinguishable from a
	// typo until the database refuses the connection nobody budgeted for.
	if c.Database.MaxOpenConns < 0 || c.Database.MaxIdleConns < 0 {
		return fmt.Errorf("database.max_open_conns and database.max_idle_conns must not be negative")
	}

	if c.SQL.PoolConnections < 0 || c.SQL.PoolConnections > 100 {
		return fmt.Errorf("sql.pool_connections is %d; expected 0 (off) to 100", c.SQL.PoolConnections)
	}
	if c.SQL.PoolConnections > 0 && (c.SQL.PoolIdleTime < time.Second || c.SQL.PoolIdleTime > 5*time.Minute) {
		return fmt.Errorf("sql.pool_idle_time is %s; expected 1s to 5m", c.SQL.PoolIdleTime)
	}

	// A retention under a minute would expire a key before a retrying client
	// could plausibly use it, and one over thirty days turns the retry guard
	// into a ledger. Zero is included in the refusal: idempotency that never
	// replays is indistinguishable from having none, which is not what an
	// operator setting the key to zero meant to ask for.
	if c.Idempotency.Retention < MinIdempotencyRetention || c.Idempotency.Retention > MaxIdempotencyRetention {
		return fmt.Errorf("idempotency.retention %s must be between %s and %s",
			c.Idempotency.Retention, MinIdempotencyRetention, MaxIdempotencyRetention)
	}

	// Zero attempts would dead-letter every event unsent, and an hour of
	// delivery log is the least that lets an operator see why an endpoint
	// failed; ninety days turns the outbox into an archive.
	if c.Notifications.MaxAttempts < 1 || c.Notifications.MaxAttempts > MaxNotificationAttempts {
		return fmt.Errorf("notifications.max_attempts %d must be between 1 and %d",
			c.Notifications.MaxAttempts, MaxNotificationAttempts)
	}
	if c.Notifications.Retention < MinNotificationRetention || c.Notifications.Retention > MaxNotificationRetention {
		return fmt.Errorf("notifications.retention %s must be between %s and %s",
			c.Notifications.Retention, MinNotificationRetention, MaxNotificationRetention)
	}
	if c.Notifications.Timeout < MinNotificationTimeout || c.Notifications.Timeout > MaxNotificationTimeout {
		return fmt.Errorf("notifications.timeout %s must be between %s and %s",
			c.Notifications.Timeout, MinNotificationTimeout, MaxNotificationTimeout)
	}

	// A negative retention puts the prune cutoff in the future, and every
	// execution ever recorded is older than the future.
	if c.Execution.Retention < 0 {
		return fmt.Errorf("execution.retention %s must not be negative", c.Execution.Retention)
	}
	if c.Execution.RetentionRuns < 0 {
		return fmt.Errorf("execution.retention_runs %d must not be negative", c.Execution.RetentionRuns)
	}
	switch c.Execution.MakeRoom.normalize() {
	case Auto, On, Off:
	default:
		return fmt.Errorf("execution.make_room %q must be auto, true or false", string(c.Execution.MakeRoom))
	}
	if c.Execution.FastConcurrency < 0 || c.Execution.FastConcurrency > 10_000 {
		return fmt.Errorf("execution.fast_concurrency %d must be between 0 and 10000; zero queues fast endpoints", c.Execution.FastConcurrency)
	}
	if c.Execution.ExpressionMemoryMB < 0 || c.Execution.ExpressionMemoryMB > 4096 {
		return fmt.Errorf("execution.expression_memory_mb %d must be between 0 and 4096; zero follows the server's memory", c.Execution.ExpressionMemoryMB)
	}
	if c.Execution.MaxQueuedPerTenant < 0 {
		return fmt.Errorf("execution.max_queued_per_tenant %d must not be negative; zero turns the bound off", c.Execution.MaxQueuedPerTenant)
	}

	if c.Execution.RunMemoryMB < 0 {
		return fmt.Errorf("execution.run_memory_mb %d must not be negative; zero takes the default from the server's memory", c.Execution.RunMemoryMB)
	}

	if c.Execution.MaxConsumersPerTenant < 1 || c.Execution.MaxConsumers < 1 {
		return fmt.Errorf("execution.max_consumers_per_tenant and execution.max_consumers must be at least 1; to offer no trigger that consumes from a message broker, name its node type in nodes.deny")
	}

	// A zero or negative datastore bound refuses every write it gates, which
	// is an outage shaped like a configuration, so it is an error here
	// rather than a quiet refusal later.
	if c.Datastore.MaxDatastoresPerTenant <= 0 {
		return fmt.Errorf("datastore.max_datastores_per_tenant %d must be positive", c.Datastore.MaxDatastoresPerTenant)
	}
	if c.Datastore.MaxColumnsPerDatastore <= 0 {
		return fmt.Errorf("datastore.max_columns_per_datastore %d must be positive", c.Datastore.MaxColumnsPerDatastore)
	}
	if c.Datastore.MaxRowsPerDatastore <= 0 {
		return fmt.Errorf("datastore.max_rows_per_datastore %d must be positive", c.Datastore.MaxRowsPerDatastore)
	}
	if c.Datastore.MaxValueBytes <= 0 {
		return fmt.Errorf("datastore.max_value_bytes %d must be positive", c.Datastore.MaxValueBytes)
	}
	if c.Datastore.MaxFileBytes <= 0 {
		return fmt.Errorf("datastore.max_file_bytes %d must be positive", c.Datastore.MaxFileBytes)
	}

	// A negative budget is not a smaller budget: it would evict every artifact
	// the moment it was written, including the one the operator's toolchain
	// just produced. Zero is the documented way to say unbounded.
	if c.Code.CacheMaxBytes < 0 {
		return fmt.Errorf("code.cache_max_bytes %d must not be negative", c.Code.CacheMaxBytes)
	}

	switch c.Code.JavaScriptEngine {
	case JavaScriptEngineGoja, JavaScriptEngineNode:
	default:
		return fmt.Errorf("code.javascript_engine %q is unknown; it must be %q or %q", c.Code.JavaScriptEngine, JavaScriptEngineGoja, JavaScriptEngineNode)
	}

	// A JavaScript limit of zero or less would read as "no limit" to anyone
	// but the runtime, which treats it as the default; saying so here is
	// clearer than either.
	if c.Code.JavaScriptTimeout <= 0 || c.Code.JavaScriptTimeout > MaxJavaScriptTimeout {
		return fmt.Errorf("code.javascript_timeout %s must be positive and at most %s", c.Code.JavaScriptTimeout, MaxJavaScriptTimeout)
	}
	for _, limit := range []struct {
		key   string
		value int64
	}{
		{"code.javascript_max_input_bytes", c.Code.JavaScriptMaxInputBytes},
		{"code.javascript_max_output_bytes", c.Code.JavaScriptMaxOutputBytes},
		{"code.javascript_max_console_bytes", c.Code.JavaScriptMaxConsoleBytes},
		{"code.javascript_max_host_calls", int64(c.Code.JavaScriptMaxHostCalls)},
	} {
		if limit.value <= 0 {
			return fmt.Errorf("%s %d must be positive", limit.key, limit.value)
		}
	}
	if c.Code.JavaScriptMaxConcurrent < 0 {
		return fmt.Errorf("code.javascript_max_concurrent %d must not be negative; zero means one per CPU", c.Code.JavaScriptMaxConcurrent)
	}
	if c.Code.JavaScriptHeapCeilingMB < 0 {
		return fmt.Errorf("code.javascript_heap_ceiling_mb %d must not be negative; zero means the default", c.Code.JavaScriptHeapCeilingMB)
	}
	if err := validateJavaScriptWorkerUser(c.Code); err != nil {
		return err
	}
	if c.Code.PythonTimeout <= 0 || c.Code.PythonTimeout > MaxJavaScriptTimeout {
		return fmt.Errorf("code.python_timeout %s must be positive and at most %s", c.Code.PythonTimeout, MaxJavaScriptTimeout)
	}
	if memory := c.Code.PythonMemoryMB; memory != 0 && (memory < MinPythonMemoryMB || memory > MaxPythonMemoryMB) {
		return fmt.Errorf("code.python_memory_mb %d must be from %d to %d; zero means the default", memory, MinPythonMemoryMB, MaxPythonMemoryMB)
	}
	if c.Code.PythonMaxConcurrent < 0 {
		return fmt.Errorf("code.python_max_concurrent %d must not be negative; zero means one per CPU", c.Code.PythonMaxConcurrent)
	}

	if err := c.Auth.Enabled.validate(); err != nil {
		return err
	}
	if err := validatePublishedOn(c.Server.PublishedOn); err != nil {
		return err
	}

	// A half-configured manager is worse than none: an address with no token
	// or no master-key reference would fail every fetch at run time, and an
	// addressless token would silently keep the environment path while the
	// operator believes the manager is in charge. All three or none.
	if c.Secrets.ManagerAddr == "" || c.Secrets.ManagerTokenEnv == "" || c.Secrets.MasterKey == "" {
		if c.Secrets.ManagerAddr != "" || c.Secrets.ManagerTokenEnv != "" || c.Secrets.MasterKey != "" {
			return fmt.Errorf("secrets.manager_addr, secrets.manager_token_env and secrets.master_key must be set together")
		}
	}

	// The grammar is safehttp's rather than a second copy of it here. Two
	// copies drift, and the way this one would drift is an operator being told
	// their exemption is well formed by a checker that is not the one deciding
	// whether to honour it.
	for index, entry := range c.Outbound.AllowedPrivateEndpoints {
		if err := safehttp.CheckPrivateEndpoint(entry); err != nil {
			return fmt.Errorf("outbound.allowed_private_endpoints[%d]: %w", index, err)
		}
	}

	// Refused rather than silently falling back to text: an operator who
	// mistypes "json" gets a deployment whose log pipeline quietly discards
	// everything it was configured to collect, and the mistake is invisible
	// from the inside. log.level keeps its documented fallback, because a
	// level that is too high loses detail rather than structure.
	switch c.Log.Format {
	case "text", "json":
	default:
		return fmt.Errorf("log.format %q must be text or json", c.Log.Format)
	}

	// Refused for the same reason as the format: a typo here changes which
	// failed runs reach the log an operator alerts on, and nothing would say so.
	switch c.Log.ExecutionLevel {
	case "info", "warn", "off":
	default:
		return fmt.Errorf("log.execution_level %q must be info, warn or off", c.Log.ExecutionLevel)
	}

	// Refused rather than read as either value: a typo that kept legacy seals
	// open would leave the exposure "refuse" was set to close.
	switch c.Security.LegacySeals {
	case LegacySealsOpen, LegacySealsRefuse:
	default:
		return fmt.Errorf("security.legacy_seals %q must be %s or %s", c.Security.LegacySeals, LegacySealsOpen, LegacySealsRefuse)
	}

	// Checked here so a typo names the key at boot rather than surfacing as
	// every schedule computing its next run in UTC. Empty means UTC, which is
	// what a server with no configured zone has always used.
	if strings.TrimSpace(c.Execution.DefaultTimezone) != "" {
		if _, err := datetime.Zone(c.Execution.DefaultTimezone); err != nil {
			return fmt.Errorf("execution.default_timezone %q: %w", c.Execution.DefaultTimezone, err)
		}
	}

	if err := c.validateEmbed(); err != nil {
		return err
	}

	if err := c.Packs.validateVisibleTo(); err != nil {
		return err
	}

	if err := c.Nodes.validateAvailability(); err != nil {
		return err
	}

	if err := validateSidecar(c.Sidecar); err != nil {
		return err
	}
	if err := c.validateFilesRoot(); err != nil {
		return err
	}
	if err := c.validateCommands(); err != nil {
		return err
	}
	if err := c.validateCodingAgent(); err != nil {
		return err
	}
	if err := validateMetrics(c.Metrics); err != nil {
		return err
	}
	if err := validateRateLimit(c.RateLimit); err != nil {
		return err
	}
	switch c.AI.MemoryStore {
	case "database", "memory":
	default:
		return fmt.Errorf("ai.memory_store %q is not one of database, memory", c.AI.MemoryStore)
	}
	// Zero would evict every conversation on its first write and a negative
	// bound is not a smaller one; neither reads as unbounded, which the
	// table must never be.
	if c.AI.MaxMemoryMessagesPerTenant <= 0 {
		return fmt.Errorf("ai.max_memory_messages_per_tenant %d must be positive", c.AI.MaxMemoryMessagesPerTenant)
	}
	return nil
}

// maxStreamsCeiling is more event streams than one process can have open files.
const maxStreamsCeiling = 1_000_000

// rateLimitPerMinuteCeiling is the highest allowance a rate accepts. A number
// above it is not a rate limit anyone meant to configure, and reading it as
// one would ship a limit that never refuses.
const rateLimitPerMinuteCeiling = 1_000_000

// validateRateLimit refuses a rate limit configuration that cannot mean what
// it says. Unlike the opt-in sections there is no switch: the rates always
// apply, so they are always validated.
func validateRateLimit(cfg RateLimit) error {
	switch cfg.Store {
	case "memory", "database":
	default:
		return fmt.Errorf("ratelimit.store %q is not one of memory, database", cfg.Store)
	}
	for _, rate := range []struct {
		name      string
		perMinute int
	}{
		{"ratelimit.run_per_minute", cfg.RunPerMinute},
		{"ratelimit.webhook_per_minute", cfg.WebhookPerMinute},
		{"ratelimit.events_per_minute", cfg.EventsPerMinute},
	} {
		// One is the floor for the same reason the login limiter refuses an
		// off-by-zero: a rate that can be switched off by a typo is one that
		// will be, silently. An operator who wants no limit sets a ceiling
		// they mean, not a zero that reads as a misconfiguration.
		if rate.perMinute < 1 || rate.perMinute > rateLimitPerMinuteCeiling {
			return fmt.Errorf("%s %d must be 1-%d", rate.name, rate.perMinute, rateLimitPerMinuteCeiling)
		}
	}
	return nil
}

// validateMetrics refuses a metrics configuration that cannot work. It runs
// only when the endpoint is enabled: a declined endpoint is a deployment
// where none of these values is read, so a stray value there must not refuse
// a boot.
func validateMetrics(cfg Metrics) error {
	if !cfg.Enabled {
		return nil
	}
	if cfg.Port < 1 || cfg.Port > 65535 {
		return fmt.Errorf("metrics.port %d is not a port; choose 1-65535", cfg.Port)
	}
	switch cfg.TenantLabel {
	case "off", "on", "top":
	default:
		return fmt.Errorf("metrics.tenant_label %q is not one of off, on, top", cfg.TenantLabel)
	}
	if cfg.TenantLabel == "top" && cfg.TopTenants < 1 {
		return fmt.Errorf("metrics.top_tenants %d must be at least 1 when tenant_label is top", cfg.TopTenants)
	}
	return nil
}

// sidecarHostIsUnix reports whether this build can run the sidecar at all. It
// is a variable so a test can prove the refusal without being on Windows.
var sidecarHostIsUnix = runtime.GOOS != "windows"

// sidecarPackageName is the npm name grammar: a lower-case name with an
// optional @scope/ prefix. Every path segment has to begin with a letter or a
// digit, which is what refuses "..", an absolute path and any name carrying a
// separator — so a package list can never walk out of the packages directory.
var sidecarPackageName = regexp.MustCompile(`^(?:@[a-z0-9][a-z0-9._-]*/)?[a-z0-9][a-z0-9._-]*$`)

// npmPackageNameMax is npm's own length limit for a package name, scope
// included.
const npmPackageNameMax = 214

// maxWorkerID is the highest user or group ID a JavaScript worker may be
// given.
const maxWorkerID = 1<<32 - 2

// validateJavaScriptWorkerUser refuses half a worker user: a user with the
// server's group, or a group with the server's user, would leave the worker
// sharing what the key was set to take away. Zero is unset, since running a
// worker as root would take nothing away at all.
func validateJavaScriptWorkerUser(code Code) error {
	uid, gid := code.JavaScriptWorkerUID, code.JavaScriptWorkerGID
	switch {
	case uid < 0:
		return fmt.Errorf("code.javascript_worker_uid %d must not be negative; zero means unset", uid)
	case gid < 0:
		return fmt.Errorf("code.javascript_worker_gid %d must not be negative; zero means unset", gid)
	case uid > 0 && gid == 0:
		return fmt.Errorf("code.javascript_worker_gid is required when code.javascript_worker_uid is set")
	case gid > 0 && uid == 0:
		return fmt.Errorf("code.javascript_worker_uid is required when code.javascript_worker_gid is set")
	// An ID is 32 bits: past them it would wrap, to root, and all of them
	// set is the kernel's "no ID".
	case int64(uid) > maxWorkerID:
		return fmt.Errorf("code.javascript_worker_uid %d must be at most %d", uid, int64(maxWorkerID))
	case int64(gid) > maxWorkerID:
		return fmt.Errorf("code.javascript_worker_gid %d must be at most %d", gid, int64(maxWorkerID))
	case uid > 0 && runtime.GOOS != "linux":
		return fmt.Errorf("code.javascript_worker_uid is not supported on %s: a JavaScript worker runs as a user of its own on Linux only", runtime.GOOS)
	}
	return nil
}

// validateSidecar refuses a sidecar configuration that cannot work. It runs
// only when the sidecar is enabled: a declined sidecar is a deployment where
// none of these values is read, so a stray value there must not refuse a boot.
func validateSidecar(cfg Sidecar) error {
	if !cfg.Enabled {
		return nil
	}
	if !sidecarHostIsUnix {
		return fmt.Errorf("sidecar.enabled is not supported on %s: the JavaScript sidecar needs a unix host", runtime.GOOS)
	}
	if strings.TrimSpace(cfg.PackagesDir) == "" {
		return fmt.Errorf("sidecar.packages_dir is required when sidecar.enabled is true")
	}
	if strings.TrimSpace(cfg.RuntimeDir) == "" {
		return fmt.Errorf("sidecar.runtime_dir is required when sidecar.enabled is true")
	}
	if len(cfg.Packages) == 0 {
		return fmt.Errorf("sidecar.packages must name at least one package when sidecar.enabled is true")
	}
	for index, name := range cfg.Packages {
		if err := validateSidecarPackageName(name); err != nil {
			return fmt.Errorf("sidecar.packages[%d]: %w", index, err)
		}
	}
	if cfg.Timeout <= 0 {
		return fmt.Errorf("sidecar.timeout %s must be positive", cfg.Timeout)
	}
	if cfg.SpawnTimeout <= 0 {
		return fmt.Errorf("sidecar.spawn_timeout %s must be positive", cfg.SpawnTimeout)
	}
	if cfg.IdleTimeout <= 0 {
		return fmt.Errorf("sidecar.idle_timeout %s must be positive", cfg.IdleTimeout)
	}
	if cfg.MaxHeapMB < 16 {
		return fmt.Errorf("sidecar.max_heap_mb %d must be at least 16", cfg.MaxHeapMB)
	}
	// Zero is allowed and documented: it turns the host-side RSS watchdog off
	// rather than making the bound zero, which would kill every run.
	if cfg.MaxRSSMB < 0 {
		return fmt.Errorf("sidecar.max_rss_mb %d must not be negative", cfg.MaxRSSMB)
	}
	if cfg.MaxProcesses < 1 {
		return fmt.Errorf("sidecar.max_processes %d must be at least 1", cfg.MaxProcesses)
	}
	if cfg.MaxOutputBytes <= 0 {
		return fmt.Errorf("sidecar.max_output_bytes %d must be positive", cfg.MaxOutputBytes)
	}
	return nil
}

// validateSidecarPackageName refuses anything outside the npm name grammar.
func validateSidecarPackageName(name string) error {
	if len(name) > npmPackageNameMax {
		return fmt.Errorf("%q is longer than npm's %d-character limit", name, npmPackageNameMax)
	}
	if !sidecarPackageName.MatchString(name) {
		return fmt.Errorf("%q is not an npm package name", name)
	}
	return nil
}

// envKeyToPath maps an environment variable name to a koanf path.
//
// The config tree is two levels deep and its leaf keys themselves contain
// underscores, so only the first underscore is a section separator:
//
//	KILASFLOW_SERVER_PORT                 -> server.port
//	KILASFLOW_SERVER_READ_HEADER_TIMEOUT  -> server.read_header_timeout
//	KILASFLOW_DATABASE_MAX_OPEN_CONNS     -> database.max_open_conns
//
// Naively replacing every underscore would yield server.read.header.timeout,
// which matches no field and would be silently ignored.
func envKeyToPath(key string) string {
	key = strings.ToLower(strings.TrimPrefix(key, EnvPrefix))

	section, leaf, found := strings.Cut(key, "_")
	if !found {
		return key
	}

	return section + "." + leaf
}

func isNotExist(err error) bool {
	return strings.Contains(err.Error(), "no such file or directory") ||
		strings.Contains(err.Error(), "cannot find the file")
}

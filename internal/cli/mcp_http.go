package cli

// `kilasflow mcp serve --http`: the same tools over the streamable HTTP
// transport, for a client that cannot start a process — KilasFlow's own MCP
// Client Tool among them.
//
// Three decisions shape it, all because a socket is reachable by more than the
// process that started it, and every tool call runs with the credential this
// server was started with:
//
//   - A bearer token is required, with no way to turn it off. It comes from the
//     environment or a file, never a flag value, which would put it in the
//     process listing — the reason `auth login` refuses `--token <value>`.
//   - The listener binds the loopback interface unless the operator says
//     otherwise in so many words (`--http-allow-remote`). The transport is
//     plain HTTP; a remote client belongs behind something that terminates TLS.
//   - Tool calls are answered one at a time, as they are over stdio.
//   - An argument that names a file on this machine is refused, and left out
//     of the tool list, unless the operator lends one directory with
//     `--http-allow-paths`; then every such path is confined to it
//     (mcp_paths.go, files.go). Over stdio the caller is the operator, and a
//     path is theirs to name; over HTTP the caller is whoever holds the token.

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/kilaslab/kilas-flow/internal/mcp"
)

// mcpTokenEnvVar holds the bearer token an HTTP client must present. It is not
// KILASFLOW_TOKEN: that one is the credential this server uses towards the
// KilasFlow API, and a client of this server must not need to hold it.
const mcpTokenEnvVar = "KILASFLOW_MCP_TOKEN"

// mcpMinTokenLength is the shortest token accepted. A token that guards every
// tool — deleting workflows included — should not be guessable, and 32
// characters is what `openssl rand -hex 16` prints.
const mcpMinTokenLength = 32

// mcpShutdownGrace is how long a stopping server lets an in-flight tool call
// finish before the listener is torn down under it.
const mcpShutdownGrace = 10 * time.Second

// mcpServeContext is the context the HTTP server runs under: cancelled on
// SIGINT or SIGTERM. A variable so a test can stop the server without
// signalling its own process.
var mcpServeContext = func(parent context.Context) (context.Context, context.CancelFunc) {
	return signal.NotifyContext(parent, os.Interrupt, syscall.SIGTERM)
}

// mcpServeFlags are `mcp serve`'s own flags. All but tools are about the HTTP
// transport; without --http the server speaks stdio and refuses the others.
type mcpServeFlags struct {
	http        string
	tokenFile   string
	allowRemote bool
	allowPaths  string
	tools       string
}

func registerMCPServeFlags(fs *flag.FlagSet) any {
	flags := &mcpServeFlags{}
	fs.StringVar(&flags.tools, "tools", mcpToolsAll, "which commands to offer as tools: all, or agent for the few an AI agent needs to build and watch workflows")
	fs.StringVar(&flags.http, "http", "", "serve the streamable HTTP transport at this address (a port, or host:port; the host defaults to 127.0.0.1) instead of stdio")
	fs.StringVar(&flags.tokenFile, "http-token-file", "", "file holding the bearer token HTTP clients must send (default: the "+mcpTokenEnvVar+" environment variable)")
	fs.BoolVar(&flags.allowRemote, "http-allow-remote", false, "allow --http to listen on an address other than loopback")
	fs.StringVar(&flags.allowPaths, "http-allow-paths", "", "let tool arguments over --http read and write files, but only inside this directory "+
		"(by default an argument that names a file on this machine is refused over HTTP)")

	return flags
}

// checkStdioFlags refuses the HTTP-only flags on a stdio server, where they
// would be ignored without a word. provided reports whether a flag was given,
// so `--http-allow-paths ""` is refused too rather than read as absent.
func (flags *mcpServeFlags) checkStdioFlags(provided func(string) bool) error {
	if flags.tokenFile != "" || flags.allowRemote || flags.allowPaths != "" || provided("http-allow-paths") {
		return usageError("--http-token-file, --http-allow-remote and --http-allow-paths apply only with --http")
	}

	return nil
}

// mcpOperatorFile is a file of the operator's own that a lent directory must
// not hold: the label names it in the refusal.
type mcpOperatorFile struct {
	label, path string
}

// mcpOperatorFiles are the files the server and its tool calls read their
// credentials and endpoint from. Each tool call reads the configuration file
// again (from HOME, or --config), and --token-file and --http-token-file hold a
// credential; inside a lent directory a caller could read them into a request
// or a parse error, or overwrite them with a response body and redirect the
// operator's next command.
func mcpOperatorFiles(ctx *Context, flags *mcpServeFlags) []mcpOperatorFile {
	files := []mcpOperatorFile{{"the CLI configuration file", defaultConfigPath(ctx.Env)}}
	if ctx.Flags != nil && ctx.Flags.wasProvided("config") {
		files = append(files, mcpOperatorFile{"the --config file", ctx.Flags.Config})
	}
	if ctx.Flags != nil && ctx.Flags.wasProvided("token-file") {
		files = append(files, mcpOperatorFile{"the --token-file", ctx.Flags.TokenFile})
	}
	if flags.tokenFile != "" {
		files = append(files, mcpOperatorFile{"the --http-token-file", flags.tokenFile})
	}

	return files
}

// mcpPathPolicy is how an HTTP server treats path arguments, and the
// filesystem its tool calls open them through: none at all, unless
// --http-allow-paths names a directory to confine them to, and one that does
// not hold any of operatorFiles.
func mcpPathPolicy(flags *mcpServeFlags, provided func(string) bool, operatorFiles []mcpOperatorFile) (mcpPaths, *rootedFiles, error) {
	dir := strings.TrimSpace(flags.allowPaths)
	if dir == "" {
		if provided("http-allow-paths") {
			return 0, nil, usageError("--http-allow-paths needs a directory: the one directory tool calls may read and write")
		}

		return mcpPathsRefused, nil, nil
	}

	rooted, err := openRootedFiles(dir)
	if err != nil {
		return 0, nil, usageError("--http-allow-paths %s: %s", dir, err.Error())
	}
	for _, file := range operatorFiles {
		if rooted.holds(file.path) {
			_ = rooted.root.Close()

			return 0, nil, usageError("--http-allow-paths %s holds %s (%s), which a tool call could then read or "+
				"overwrite: lend a directory that does not contain it", dir, file.label, file.path)
		}
	}

	return mcpPathsConfined, rooted, nil
}

// runMCPServeHTTP serves handler over the streamable HTTP transport until the
// process is told to stop.
func runMCPServeHTTP(ctx *Context, handler *mcpHandler, flags *mcpServeFlags) error {
	token, err := mcpBearerToken(ctx, flags)
	if err != nil {
		return err
	}

	address, err := mcpListenAddress(flags.http, flags.allowRemote)
	if err != nil {
		return err
	}

	// The server answers one tool call at a time, so one with no deadline, such
	// as following a run that never ends, would hold every other client's.
	if ctx.Flags.Timeout <= 0 {
		return usageError("--http needs a --timeout above zero: calls are answered one at a time, and one without a deadline would hold the rest")
	}

	paths, rooted, err := mcpPathPolicy(flags, ctx.Flags.wasProvided, mcpOperatorFiles(ctx, flags))
	if err != nil {
		return err
	}
	handler.paths = paths
	handler.catalogue = handler.catalogue.overHTTP(paths)
	handler.files = deniedFiles{}
	if rooted != nil {
		defer rooted.root.Close()
		handler.files = rooted
	}

	transport, err := mcp.NewServer(handler.info(), handler).HTTPHandler(token)
	if err != nil {
		return usageError("%s", err.Error())
	}

	listener, err := net.Listen("tcp", address)
	if err != nil {
		// Nothing was served yet, so there is no client to restart it from.
		return &ExitError{
			Code: ExitFailure, ErrCode: "mcp_transport", Message: mcpServeVerb + ": " + err.Error(),
			Next: "pass --http another port or address, or stop the program that has this one",
		}
	}

	// From here the server owns the process: it writes no envelope over its
	// own lifetime, and says where it listens on stderr, where an operator
	// reads it and stdout stays empty.
	ctx.Streamed = true
	fmt.Fprintf(stderr(ctx.Env), "kilasflow: mcp serve listening on http://%s%s\n", listener.Addr(), mcp.HTTPPath)
	if rooted != nil {
		fmt.Fprint(stderr(ctx.Env), mcpAllowedPathsNotice(rooted.dir))
	}

	server := &http.Server{
		Handler: transport,
		// A slow client may not hold a connection open by trickling its
		// headers. No write timeout: a tool call's deadline is --timeout,
		// and a second clock here would cut a long run off mid-answer.
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       time.Minute,
		IdleTimeout:       2 * time.Minute,
		MaxHeaderBytes:    64 << 10,
	}

	running, stop := mcpServeContext(ctx.Ctx)
	defer stop()

	served := make(chan error, 1)
	go func() { served <- server.Serve(listener) }()

	select {
	case err := <-served:
		return &ExitError{Code: ExitFailure, ErrCode: "mcp_transport", Message: mcpServeVerb + ": " + err.Error()}
	case <-running.Done():
	}

	shutdown, cancel := context.WithTimeout(context.Background(), mcpShutdownGrace)
	defer cancel()

	if err := server.Shutdown(shutdown); err != nil {
		return &ExitError{Code: ExitFailure, ErrCode: "mcp_transport", Message: mcpServeVerb + ": " + err.Error()}
	}
	if err := <-served; err != nil && !errors.Is(err, http.ErrServerClosed) {
		return &ExitError{Code: ExitFailure, ErrCode: "mcp_transport", Message: mcpServeVerb + ": " + err.Error()}
	}

	return nil
}

// mcpBearerToken resolves the token HTTP clients must present: the file
// --http-token-file names, or KILASFLOW_MCP_TOKEN.
func mcpBearerToken(ctx *Context, flags *mcpServeFlags) (string, error) {
	token := getenv(ctx.Env, mcpTokenEnvVar)
	source := mcpTokenEnvVar

	if flags.tokenFile != "" {
		contents, err := os.ReadFile(flags.tokenFile)
		if err != nil {
			return "", usageError("--http-token-file: %s", err.Error())
		}

		token, source = string(contents), flags.tokenFile
	}

	token = strings.TrimSpace(token)
	switch {
	case token == "":
		return "", usageError("--http needs a bearer token for its clients: set %s"+
			" or pass --http-token-file (for example, the output of `openssl rand -hex 32`)", mcpTokenEnvVar)
	case len(token) < mcpMinTokenLength:
		return "", usageError("the bearer token in %s is %d characters; --http needs at least %d",
			source, len(token), mcpMinTokenLength)
	case strings.ContainsAny(token, " \t\r\n"):
		return "", usageError("the bearer token in %s contains whitespace; a client could not send it in one header", source)
	}

	return token, nil
}

// mcpListenAddress turns --http into a listen address. A bare port, or a port
// with no host, listens on 127.0.0.1; any address that is not loopback is
// refused unless the operator allowed it.
func mcpListenAddress(raw string, allowRemote bool) (string, error) {
	given := strings.TrimSpace(raw)
	raw = given
	if !strings.Contains(raw, ":") {
		raw = ":" + raw
	}

	// The port is checked here rather than left to net.Listen: `--http
	// 127.0.0.1`, a host with the port forgotten, would otherwise reach the
	// listener as a port named "127.0.0.1" and fail as a transport error
	// instead of the usage error it is.
	host, port, err := net.SplitHostPort(raw)
	if err != nil || !validPort(port) {
		return "", usageError("--http %q is not a port or a host:port address (the port is a number from 0 to 65535)", given)
	}

	if host == "" {
		host = "127.0.0.1"
	}

	if !allowRemote && !loopbackHost(host) {
		return "", usageError("--http %s would accept connections from other machines over plain HTTP; "+
			"listen on 127.0.0.1, or pass --http-allow-remote and put the server behind TLS", net.JoinHostPort(host, port))
	}

	return net.JoinHostPort(host, port), nil
}

// loopbackHost reports whether host names this machine's loopback interface.
func loopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}

	ip := net.ParseIP(host)

	return ip != nil && ip.IsLoopback()
}

// validPort reports whether port is a TCP port number, 0 (any free port)
// included.
func validPort(port string) bool {
	_, err := strconv.ParseUint(port, 10, 16)

	return err == nil
}

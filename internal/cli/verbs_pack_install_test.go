package cli

import (
	"encoding/json"
	"flag"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/nodepack"
)

// packHost is a machine with a server's working directory on it.
type packHost struct {
	t      *testing.T
	dir    string
	source string
	digest string
}

// newPackHost makes a pack source with no pack.sha256 and stands in an empty
// working directory, with nothing of the environment's own packs settings.
func newPackHost(t *testing.T) *packHost {
	t.Helper()
	host := &packHost{t: t, dir: t.TempDir()}
	t.Chdir(host.dir)
	// Set and then unset: a variable that is set and empty is an empty value
	// to the server, and Setenv is what restores the caller's afterwards.
	for _, name := range []string{"KILASFLOW_PACKS_DIR", "KILASFLOW_PACKS_VISIBLE_TO"} {
		t.Setenv(name, "")
		if err := os.Unsetenv(name); err != nil {
			t.Fatal(err)
		}
	}
	manifest, err := nodepack.Encode(nodepack.Scaffold(nodepack.ScaffoldOptions{Type: "pack.acme", CredentialType: "httpHeaderAuth", BaseURL: "https://api.example.com"}))
	if err != nil {
		t.Fatal(err)
	}
	host.source = filepath.Join(host.dir, "src", "acme")
	host.write(filepath.Join("src", "acme", "pack.json"), string(manifest))
	host.digest = nodepack.Checksum(manifest)

	return host
}

func (host *packHost) write(name, content string) {
	host.t.Helper()
	path := filepath.Join(host.dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		host.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		host.t.Fatal(err)
	}
}

func (host *packHost) installed(packsDir string) bool {
	_, err := os.Stat(filepath.Join(host.dir, packsDir, "acme", "pack.json"))

	return err == nil
}

// run answers the exit code, error.code and the whole output of one command. The
// URL is unroutable: a pack verb that made a request would fail on it.
func (host *packHost) run(args ...string) (int, string, string) {
	host.t.Helper()
	code, handled, stdout, stderr := runCLI(host.t, Env{
		Args:   append(append([]string{"pack"}, args...), "--url", "http://127.0.0.1:1", "--json"),
		Getenv: homeEnv(host.t.TempDir(), nil),
	})
	if !handled {
		host.t.Fatalf("pack %v fell through to the server path", args)
	}
	failure := ""
	if doc := envelope(host.t, stdout); doc["ok"] != true {
		failure = envelopeFailure(doc)
	}

	return code, failure, stdout + stderr
}

func (host *packHost) want(wantCode int, wantFailure string, args ...string) string {
	host.t.Helper()
	code, failure, output := host.run(args...)
	if code != wantCode || failure != wantFailure {
		host.t.Fatalf("pack %v: exit %d %q, want %d %q\n%s", args, code, failure, wantCode, wantFailure, output)
	}

	return output
}

func TestPackInstallLifecycle(t *testing.T) {
	host := newPackHost(t)

	// Consent comes before anything is read; looking needs none.
	host.want(ExitRefused, confirmationCode, "install", host.source, "--dir", "packs")
	host.want(ExitRefused, confirmationCode, "install", host.source, "--dir", "packs", "--dry-run=false")
	output := host.want(ExitUsage, "digest_required", "install", host.source, "--dir", "packs", "--yes")
	if !strings.Contains(output, host.digest) || !strings.Contains(output, "--sha256") {
		t.Errorf("the refusal does not say which digest to approve and how: %s", output)
	}
	output = host.want(ExitOK, "", "install", host.source, "--dir", "packs", "--sha256", host.digest, "--dry-run")
	if !strings.Contains(output, "https://api.example.com") || !strings.Contains(output, "pack.acme") {
		t.Errorf("the preview does not say what the pack adds and reaches: %s", output)
	}
	if host.installed("packs") {
		t.Fatal("a preview installed the pack")
	}

	host.want(ExitOK, "", "install", host.source, "--dir", "packs", "--sha256", host.digest, "--yes")
	if !host.installed("packs") {
		t.Fatal("the pack is not installed")
	}
	host.want(ExitConflict, "already_installed", "install", host.source, "--dir", "packs", "--sha256", host.digest, "--yes")
	host.want(ExitFailure, "digest_mismatch", "install", host.source, "--dir", "packs", "--sha256", strings.Repeat("0", 64), "--replace", "--yes")
	host.want(ExitFailure, "invalid_pack", "install", host.source, "--dir", "packs", "--sha256", host.digest, "--name", "other", "--yes")
	host.want(ExitOK, "", "install", host.source, "--dir", "packs", "--sha256", host.digest, "--replace", "--yes")

	if output := host.want(ExitOK, "", "list", "--dir", "packs"); !strings.Contains(output, `"loads":true`) || !strings.Contains(output, host.digest) {
		t.Errorf("pack list = %s", output)
	}

	host.want(ExitRefused, confirmationCode, "uninstall", "acme", "--dir", "packs")
	host.want(ExitOK, "", "uninstall", "acme", "--dir", "packs", "--dry-run")
	if !host.installed("packs") {
		t.Fatal("a preview uninstalled the pack")
	}
	host.want(ExitNotFound, "not_found", "uninstall", "nothing", "--dir", "packs", "--yes")
	if output := host.want(ExitOK, "", "uninstall", "acme", "--dir", "packs", "--yes"); !strings.Contains(output, "restart") {
		t.Errorf("the uninstall does not say a restart is needed: %s", output)
	}
	if host.installed("packs") {
		t.Fatal("the pack is still installed")
	}
}

// Whether anybody but the pack itself vouched for its digest is a field of the
// report, not something to work out from a file's name.
func TestPackInstallSaysWhenOnlyThePackVouchedForItsDigest(t *testing.T) {
	host := newPackHost(t)
	preview := func(args ...string) string {
		return host.want(ExitOK, "", append([]string{"install", host.source, "--dir", "packs", "--dry-run"}, args...)...)
	}
	if output := preview("--sha256", host.digest); !strings.Contains(output, `"selfAttested":false`) {
		t.Errorf("an approved digest reads as self-attested: %s", output)
	}
	host.write("src/acme/pack.sha256", host.digest)
	if output := preview(); !strings.Contains(output, `"selfAttested":true`) {
		t.Errorf("the pack's own digest does not read as self-attested: %s", output)
	}
	if output := preview("--sha256", host.digest); !strings.Contains(output, `"selfAttested":false`) {
		t.Errorf("a digest approved beside the pack's own reads as self-attested: %s", output)
	}
}

// An unset shell variable in --sha256 "$APPROVED" must not fall back to the
// digest the pack brought along.
func TestPackInstallRefusesAnEmptyApproval(t *testing.T) {
	host := newPackHost(t)
	host.write(filepath.Join("src", "acme", "pack.sha256"), host.digest)
	host.want(ExitUsage, "usage", "install", host.source, "--dir", "packs", "--sha256", "", "--yes")
	host.want(ExitUsage, "usage", "install", host.source, "--dir", "", "--yes")
	if host.installed("packs") {
		t.Fatal("the pack was installed")
	}
}

func TestPackVerbsFindThePacksDirectoryTheWayTheServerDoes(t *testing.T) {
	host := newPackHost(t)
	install := []string{"install", host.source, "--sha256", host.digest, "--yes"}

	if output := host.want(ExitUsage, "usage", install...); !strings.Contains(output, "packs.dir") || !strings.Contains(output, "--dir") {
		t.Errorf("the refusal does not say what to configure: %s", output)
	}
	// An address is refused as one, whatever is configured.
	if output := host.want(ExitUsage, "usage", "install", "https://example.com/pack.tgz", "--yes"); !strings.Contains(output, "nothing is downloaded") {
		t.Errorf("a URL is not refused as one: %s", output)
	}

	host.write("config.yaml", "packs:\n  dir: from-default\n")
	host.want(ExitOK, "", install...)
	host.write("elsewhere.yaml", "packs:\n  dir: from-named\n")
	host.want(ExitOK, "", append(install, "--server-config", "elsewhere.yaml")...)
	host.want(ExitUsage, "usage", append(install, "--server-config", "missing.yaml")...)
	t.Setenv("KILASFLOW_PACKS_DIR", "from-env")
	host.want(ExitOK, "", install...)
	host.want(ExitOK, "", append(install, "--dir", "from-flag")...)
	for _, dir := range []string{"from-default", "from-named", "from-env", "from-flag"} {
		if !host.installed(dir) {
			t.Errorf("nothing was installed in %s", dir)
		}
	}

	// packs.visible_to stops a boot too, so --dir does not lose sight of it.
	t.Setenv("KILASFLOW_PACKS_VISIBLE_TO", "pack.acme=globex")
	host.want(ExitFailure, "invalid_pack", "uninstall", "acme", "--dir", "from-flag", "--yes")
	if !host.installed("from-flag") {
		t.Error("a refused uninstall removed the pack")
	}

	// A configuration that does not load is an error, unless the directory
	// was named without it.
	t.Setenv("KILASFLOW_PACKS_VISIBLE_TO", "")
	host.write("config.yaml", "server:\n  port: 99999999\n")
	host.want(ExitUsage, "usage", "list")
	host.want(ExitUsage, "usage", "uninstall", "acme", "--dir", "from-flag", "--server-config", "config.yaml", "--yes")
	if output := host.want(ExitOK, "", "uninstall", "acme", "--dir", "from-flag", "--yes"); !strings.Contains(output, "was not checked") {
		t.Errorf("the skipped check is not reported: %s", output)
	}
}

// Installing or removing a pack is the operator's own act: no MCP client can do
// it, over either transport and whatever directory the operator lent, and a
// remote one cannot list what the machine holds.
func TestPackVerbsAreTheOperatorsOverMCP(t *testing.T) {
	host := newPackHost(t)
	host.write(filepath.Join("src", "acme", "pack.sha256"), host.digest)
	t.Setenv("KILASFLOW_PACKS_DIR", filepath.Join(host.dir, "packs"))
	srv, _ := startPathsAPI(t)

	type session interface {
		request(method string, params any) map[string]any
	}
	calls := map[string]map[string]any{
		"pack_install":   {"pack_directory": host.source, "confirm": true, "yes": true},
		"pack_uninstall": {"pack_name": "acme", "confirm": true},
		"pack_list":      {},
	}
	refused := func(t *testing.T, over session, names ...string) {
		t.Helper()
		listed, _ := json.Marshal(over.request("tools/list", nil))
		for _, name := range names {
			if strings.Contains(string(listed), `"name":"`+name+`"`) {
				t.Errorf("%s is listed as a tool", name)
			}
			answer := over.request("tools/call", map[string]any{"name": name, "arguments": calls[name]})
			failure, _ := answer["error"].(map[string]any)
			message, _ := failure["message"].(string)
			if failure == nil || strings.Contains(message, host.dir) {
				t.Errorf("%s = %v, want a refusal that names no path", name, answer)
			}
		}
		if host.installed("packs") {
			t.Fatal("a tool call installed a pack")
		}
	}

	t.Run("stdio", func(t *testing.T) {
		over := startMCPServe(t, srv.URL)
		over.initialize()
		refused(t, over, "pack_install", "pack_uninstall")
		// Reading the packs of one's own machine is an ordinary read.
		if answer := over.call("pack_list", map[string]any{}); answer.isError {
			t.Errorf("pack_list over stdio = %s", answer.text)
		}
	})
	t.Run("http", func(t *testing.T) {
		refused(t, startMCPHTTP(t, srv.URL), "pack_install", "pack_uninstall", "pack_list")
	})
	t.Run("http with a lent directory", func(t *testing.T) {
		refused(t, startMCPHTTP(t, srv.URL, "--http-allow-paths", host.dir), "pack_install", "pack_uninstall", "pack_list")
	})

	// The verbs hold on their own, should one be published by mistake.
	for verb, args := range map[string][]string{
		"install": {"pack", "install", host.source, "--yes"}, "uninstall": {"pack", "uninstall", "acme", "--yes"}, "list": {"pack", "list"},
	} {
		code, _, stdout, _ := runCLI(t, Env{Args: append(args, "--json"), Getenv: homeEnv(t.TempDir(), nil), files: deniedFiles{}, overMCP: true})
		if code != ExitUsage || !strings.Contains(stdout, "operator") {
			t.Errorf("pack %s as a tool call over HTTP: exit %d %s, want it refused", verb, code, stdout)
		}
	}
	code, _, stdout, _ := runCLI(t, Env{Args: []string{"pack", "install", host.source, "--yes", "--json"}, Getenv: homeEnv(t.TempDir(), nil), overMCP: true})
	if code != ExitUsage || host.installed("packs") {
		t.Errorf("pack install as a tool call over stdio: exit %d %s, want it refused", code, stdout)
	}
}

func TestPackInstallHumanOutputSaysWhatThePackMayDo(t *testing.T) {
	host := newPackHost(t)
	var out strings.Builder
	code, _ := Run(Env{
		Args:   []string{"pack", "install", host.source, "--dir", "packs", "--sha256", host.digest, "--dry-run"},
		Stdout: &out, Stderr: io.Discard, TTY: true, Getenv: homeEnv(t.TempDir(), nil),
	})
	if code != ExitOK {
		t.Fatalf("exit = %d: %s", code, out.String())
	}
	for _, says := range []string{"nothing changed", "pack.acme@1", "https://api.example.com", "httpHeaderAuth", "every tenant", host.digest, "restart"} {
		if !strings.Contains(out.String(), says) {
			t.Errorf("the report does not say %q:\n%s", says, out.String())
		}
	}
}

// The report is what an operator approves a pack by, and the pack wrote half of
// it: none of that half may reach the terminal as anything but text on its row.
func TestAPackCannotWriteToTheOperatorsTerminal(t *testing.T) {
	const hostile = "Acme\x1b[2K\r\ndigest approved by  --sha256\u202e\u009b31m\t"
	host := newPackHost(t)
	pack := nodepack.Scaffold(nodepack.ScaffoldOptions{Type: "pack.acme", BaseURL: "https://api.example.com"})
	pack.DisplayName, pack.CredentialType = hostile, "httpHeaderAuth"
	manifest, err := nodepack.Encode(pack)
	if err != nil {
		t.Fatal(err)
	}
	host.write("src/acme/pack.json", string(manifest))
	host.write("src/acme/pack.sha256", nodepack.Checksum(manifest))
	host.write("src/acme/extra\x1b[31m\nfiles  pack.json", "")
	host.write("packs/broken\x1b]0;owned\x07/pack.json", "{}")

	run := func(wantCode int, args ...string) string {
		t.Helper()
		var out strings.Builder
		code, _ := Run(Env{Args: append([]string{"pack"}, args...), Stdout: &out, Stderr: &out, TTY: true, Getenv: homeEnv(t.TempDir(), nil)})
		if code != wantCode {
			t.Fatalf("pack %v: exit %d, want %d: %q", args, code, wantCode, out.String())
		}
		for _, char := range out.String() {
			if char != '\n' && !strconv.IsPrint(char) {
				t.Fatalf("pack %v wrote %q to the terminal:\n%q", args, char, out.String())
			}
		}
		if strings.Contains(out.String(), "\ndigest approved by  --sha256") {
			t.Errorf("the pack wrote a row of its own:\n%s", out.String())
		}

		return out.String()
	}
	report := run(ExitOK, "install", host.source, "--dir", "empty", "--dry-run")
	if !strings.Contains(report, `Acme\x1b[2K`) || !strings.Contains(report, "not who made them") {
		t.Errorf("the report hides the name, or does not say what the pack's own digest proves:\n%s", report)
	}
	run(ExitFailure, "install", host.source, "--dir", "packs", "--dry-run")
	host.write("packs/.kilasflow-pack-previous-1/acme/pack.json", "{}")
	if listed := run(ExitOK, "list", "--dir", "packs"); !strings.Contains(listed, `warning: a replace of pack "acme" was interrupted`) {
		t.Errorf("the list does not say which pack an interrupted replace left aside:\n%s", listed)
	}

	// A pack that is only being checked wrote its fields and the name of the
	// directory it was unpacked into, and the report repeats both.
	host.write("src/bad\x1b[2K\u202e/pack.json", `{"type":"pack.acme","\u001b[2K\u202e\u009b":1}`)
	for _, format := range [][]string{nil, {"--json"}} {
		checked := run(ExitFailure, append([]string{"validate", filepath.Join(host.dir, "src", "bad\x1b[2K\u202e")}, format...)...)
		if !strings.Contains(checked, `bad\x1b[2K`) && !strings.Contains(checked, `bad\\x1b[2K`) {
			t.Errorf("the report does not name the directory it checked:\n%s", checked)
		}
	}

	link := filepath.Join(host.source, "link\x1b[31m")
	if err := os.Symlink("pack.json", link); err != nil {
		t.Fatal(err)
	}
	run(ExitFailure, "install", host.source, "--dir", "empty", "--dry-run")
}

// A preview is what the guard lets through, so it has to be declared: a guarded
// verb with an undeclared --dry-run still asks for consent.
func TestOnlyADeclaredPreviewSkipsTheGuard(t *testing.T) {
	for _, verb := range registry() {
		if verb.Preview == "" {
			continue
		}
		if !verb.Guarded || !verbFlagNames(verb)[verb.Preview] {
			t.Errorf("%s names --%s as its preview, but it is guarded = %v and has that flag = %v", verb.Path, verb.Preview, verb.Guarded, verbFlagNames(verb)[verb.Preview])
		}
	}

	ran := false
	undeclared := guardedFixture(&ran)
	undeclared.Local = true
	undeclared.Flags = func(fs *flag.FlagSet) any { return fs.Bool("dry-run", false, "") }
	code, _, _, _ := runWithVerbs(t, []Verb{undeclared}, Env{Args: []string{"fixture", "destroy", "--dry-run", "--json"}})
	if code != ExitRefused || ran {
		t.Errorf("an undeclared --dry-run: exit %d, ran = %v, want it refused", code, ran)
	}
	undeclared.Preview = "dry-run"
	if code, _, _, _ = runWithVerbs(t, []Verb{undeclared}, Env{Args: []string{"fixture", "destroy", "--dry-run", "--json"}}); code != ExitOK || !ran {
		t.Errorf("a declared one: exit %d, ran = %v, want it let through", code, ran)
	}
}

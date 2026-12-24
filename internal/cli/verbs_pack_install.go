package cli

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/config"
	"github.com/kilaslab/kilas-flow/internal/nodepack"
	"github.com/kilaslab/kilas-flow/internal/packinstall"
)

// Installing, removing and listing the packs of the server on this machine.
//
// These verbs are for the operator of the machine that holds packs.dir, and
// they are local on purpose: a pack is third-party code served to every
// tenant, so no HTTP operation installs one and no credential is enough to. The
// rules are internal/packinstall's; what is here is how an operator names the
// directory, consents and reads the answer.
//
// They open paths directly rather than through localFiles, because the MCP
// adapter never offers a path of theirs to a caller: install and uninstall are
// not tools, and pack list is not one over HTTP. requireOperator is what holds
// if that ever changes by mistake.

// packTargetFlags name the packs directory.
type packTargetFlags struct {
	dir          string
	serverConfig string
}

func (flags *packTargetFlags) register(fs *flag.FlagSet) {
	fs.StringVar(&flags.dir, "dir", "", "the packs directory, instead of the packs.dir the server's configuration names")
	fs.StringVar(&flags.serverConfig, "server-config", "",
		"the server's configuration file, as passed to its -config (default: config.yaml in the working directory, when there is one)")
}

type packInstallFlags struct {
	target  packTargetFlags
	name    string
	sha256  string
	replace bool
	dryRun  bool
}

type packUninstallFlags struct {
	target packTargetFlags
	dryRun bool
}

func packInstallVerb() Verb {
	return Verb{
		Path:    "pack install",
		Example: `kilasflow pack install ./my-pack --dir ./server-packs --yes`,
		Summary: "install a pack directory into the packs directory of the server on this machine (`--dry-run` shows what it adds and may reach)",
		Args:    []Arg{arg("pack directory")},
		Guarded: true, Local: true, Preview: "dry-run",
		Refusal: "puts third-party code and requests in front of every tenant of the server on this machine; " +
			"`--dry-run` shows what the pack adds and may reach",
		Flags: func(fs *flag.FlagSet) any {
			flags := &packInstallFlags{}
			flags.target.register(fs)
			fs.StringVar(&flags.name, "name", "", "the name to install the pack under (default: the directory's own name)")
			fs.StringVar(&flags.sha256, "sha256", "", "the SHA-256 of pack.json you approve; required when the directory has no pack.sha256, checked beside it when it has")
			fs.BoolVar(&flags.replace, "replace", false, "replace the pack that is installed under the same name")
			fs.BoolVar(&flags.dryRun, "dry-run", false, "check everything, report it, and change nothing")

			return flags
		},
		// An unset shell variable must not turn `--sha256 "$APPROVED"` into
		// trusting the digest the pack brought along.
		NotBlank: []string{"dir", "server-config", "name", "sha256"},
		Run:      runPackInstall,
		Human:    humanPackInstall,
	}
}

func packUninstallVerb() Verb {
	return Verb{
		Path:    "pack uninstall",
		Example: `kilasflow pack uninstall my-pack --dir ./server-packs --yes`,
		Summary: "take an installed pack out of the packs directory of the server on this machine (`--dry-run` changes nothing)",
		Args:    []Arg{arg("pack name")},
		Guarded: true, Local: true, Preview: "dry-run",
		Refusal: "deletes the pack's files on this machine, and once the server restarts no tenant can activate or run a workflow that uses its node type",
		Flags: func(fs *flag.FlagSet) any {
			flags := &packUninstallFlags{}
			flags.target.register(fs)
			fs.BoolVar(&flags.dryRun, "dry-run", false, "check everything, report it, and change nothing")

			return flags
		},
		NotBlank: []string{"dir", "server-config"},
		Run:      runPackUninstall,
		Human:    humanPackUninstall,
	}
}

func packListVerb() Verb {
	return Verb{
		Path:    "pack list",
		Example: `kilasflow pack list --dir ./server-packs`,
		Summary: "list the packs installed in the packs directory of the server on this machine, and whether the server would load them",
		Flags: func(fs *flag.FlagSet) any {
			flags := &packTargetFlags{}
			flags.register(fs)

			return flags
		},
		NotBlank: []string{"dir", "server-config"},
		Run:      runPackList,
		Human:    humanPackList,
	}
}

// requireOperator refuses a tool call: over MCP these verbs are withheld
// before they run, and this is the same answer from the verb itself.
func requireOperator(ctx *Context, overStdioToo bool) error {
	if ctx.Env.files != nil || (ctx.Env.overMCP && !overStdioToo) {
		return usageError("%s reads and writes this machine's packs directory, which is its operator's: run it from a terminal there", ctx.Verb.Path)
	}

	return nil
}

// packTarget finds the packs directory the way the server does: the
// configuration file and then the KILASFLOW_ environment, through the server's
// own config.Load. A relative packs.dir is relative to the working directory
// for both.
//
// --dir wins over it. Then the configuration is still read for
// packs.visible_to, which can stop a boot too, but one that does not load is no
// reason to refuse a directory the caller named, unless they named the file.
func packTarget(ctx *Context, flags packTargetFlags) (packinstall.Target, []string, error) {
	load, path := config.Load, "config.yaml"
	if flags.serverConfig != "" {
		load, path = config.LoadExplicit, flags.serverConfig
	}
	cfg, err := load(path)
	if err != nil {
		if flags.dir == "" || flags.serverConfig != "" {
			return packinstall.Target{}, nil, usageError("the server's configuration does not load, so its packs directory is unknown: %v", err).
				withNext("name the file the server starts with in --server-config, or the packs directory in --dir")
		}

		return packinstall.Target{Dir: flags.dir}, []string{
			fmt.Sprintf("the server's configuration does not load, so packs.visible_to was not checked: %v", err)}, nil
	}
	target := packinstall.Target{Dir: cfg.Packs.Dir}
	if flags.dir != "" {
		target.Dir = flags.dir
	}
	if strings.TrimSpace(target.Dir) == "" {
		return packinstall.Target{}, nil, usageError("the server on this machine has no packs directory: packs.dir is not set in %s or in KILASFLOW_PACKS_DIR", path).
			withNext("set packs.dir where the server reads its configuration, name that file in --server-config, or name the directory in --dir")
	}
	if target.VisibleTo, err = cfg.Packs.VisibilityGrants(); err != nil {
		return packinstall.Target{}, nil, usageError("%v", err)
	}

	return target, nil, nil
}

func runPackInstall(ctx *Context, args []string) error {
	if err := requireOperator(ctx, false); err != nil {
		return err
	}
	source, err := requireOneID(args, "pack directory")
	if err != nil {
		return err
	}
	// Before the packs directory is looked for, so an attempt to install from
	// an address hears that first, whatever is configured here.
	if err := packinstall.CheckLocal(source); err != nil {
		return packError(err)
	}
	flags, _ := ctx.VerbFlags.(*packInstallFlags)
	target, warnings, err := packTarget(ctx, flags.target)
	if err != nil {
		return err
	}
	report, err := packinstall.Install(ctx.Ctx, target, packinstall.InstallOptions{
		Source: source, Name: flags.name, SHA256: flags.sha256, Replace: flags.replace, DryRun: flags.dryRun,
	})
	if err != nil {
		return packError(err)
	}
	report.Warnings = append(report.Warnings, warnings...)
	ctx.Data = report
	ctx.Primary = report.Pack.Name

	return nil
}

func runPackUninstall(ctx *Context, args []string) error {
	if err := requireOperator(ctx, false); err != nil {
		return err
	}
	name, err := requireOneID(args, "pack name")
	if err != nil {
		return err
	}
	flags, _ := ctx.VerbFlags.(*packUninstallFlags)
	target, warnings, err := packTarget(ctx, flags.target)
	if err != nil {
		return err
	}
	report, err := packinstall.Uninstall(ctx.Ctx, target, packinstall.UninstallOptions{Name: name, DryRun: flags.dryRun})
	if err != nil {
		return packError(err)
	}
	report.Warnings = append(report.Warnings, warnings...)
	ctx.Data = report
	ctx.Primary = report.Pack.Name

	return nil
}

func runPackList(ctx *Context, args []string) error {
	if err := requireOperator(ctx, true); err != nil {
		return err
	}
	if err := refusePositional(args, "pack list"); err != nil {
		return err
	}
	flags, _ := ctx.VerbFlags.(*packTargetFlags)
	target, warnings, err := packTarget(ctx, *flags)
	if err != nil {
		return err
	}
	listing, err := packinstall.List(ctx.Ctx, target)
	if err != nil {
		return packError(err)
	}
	listing.Warnings = append(listing.Warnings, warnings...)
	names := make([]string, 0, len(listing.Packs))
	for _, pack := range listing.Packs {
		names = append(names, pack.Name)
	}
	ctx.Data = listing
	ctx.Primary = strings.Join(names, "\n")

	return nil
}

// packError maps a refusal onto the exit-code contract.
func packError(err error) error {
	var refused *packinstall.Error
	if !errors.As(err, &refused) {
		return err
	}
	message := plainText(refused.Message)
	switch refused.Kind {
	case packinstall.KindUsage:
		return usageError("%s", message)
	case packinstall.KindDigestRequired:
		return &ExitError{Code: ExitUsage, ErrCode: "digest_required", Message: message}
	case packinstall.KindDigestMismatch:
		return &ExitError{Code: ExitFailure, ErrCode: "digest_mismatch", Message: message}
	case packinstall.KindSource:
		return &ExitError{Code: ExitFailure, ErrCode: "invalid_pack", Message: message,
			Next: "install the directory its author shipped, unpacked, with nothing but the pack's own files in it"}
	case packinstall.KindInvalid:
		failure := &ExitError{Code: ExitFailure, ErrCode: "invalid_pack", Message: message}
		if !nodepack.Invalid(refused.Issues) {
			// The pack is well formed on its own, so its validator has
			// nothing to add.
			failure.Next = "`kilasflow pack list` shows what is installed beside it"

			return failure
		}
		encoded, err := json.Marshal(packIssues(refused.Issues))
		if err != nil {
			return err
		}
		failure.Issues = encoded

		return failure
	case packinstall.KindInstalled:
		return &ExitError{Code: ExitConflict, ErrCode: "already_installed", Message: message}
	case packinstall.KindNotInstalled:
		return &ExitError{Code: ExitNotFound, ErrCode: "not_found", Message: message}
	case packinstall.KindBusy:
		return &ExitError{Code: ExitConflict, ErrCode: "pack_busy", Message: message}
	default:
		return &ExitError{Code: ExitFailure, ErrCode: "error", Message: message}
	}
}

// plainText is text somebody else wrote, on one line and with nothing a
// terminal acts on: a pack's name for itself could otherwise move the cursor,
// recolour or hide a row, or add one of its own ("digest approved by"), in the
// report an operator approves it by. Characters that reorder or hide text are
// written out too.
func plainText(text string) string {
	var out strings.Builder
	for _, char := range text {
		if strconv.IsPrint(char) {
			out.WriteRune(char)
		} else {
			quoted := strconv.QuoteRuneToASCII(char)
			out.WriteString(quoted[1 : len(quoted)-1])
		}
	}

	return out.String()
}

// printPackRows is printKV for values a pack or a directory supplied.
func printPackRows(w io.Writer, rows [][2]string) {
	for index := range rows {
		rows[index][1] = plainText(rows[index][1])
	}
	printKV(w, rows)
}

// packFacts are the rows that say what a pack is and may reach.
func packFacts(pack packinstall.Pack) [][2]string {
	list := func(values []string, none string) string {
		if len(values) == 0 {
			return none
		}

		return strings.Join(values, ", ")
	}
	hosts := list(pack.Hosts, "none named")
	if pack.AnyHost {
		hosts = "any host the server's outbound policy allows: the module picks it"
	}
	rows := [][2]string{
		{"pack", pack.Name},
		{"node type", pack.ID() + " (" + pack.DisplayName + ")"},
		{"kind", pack.Kind},
		{"sha256", pack.SHA256},
		{"requests go to", hosts},
		{"uses credentials", list(pack.CredentialTypes, "none")},
		{"adds credential types", list(pack.AddsCredentialTypes, "none")},
		{"visible to", list(pack.VisibleTo, "every tenant")},
	}
	if pack.Module != nil {
		rows = append(rows, [2]string{"runs code", pack.Module.File + " (sha256 " + pack.Module.SHA256 + ")"},
			[2]string{"module may use", list(pack.Module.Capabilities, "nothing but its items")})
	}

	return rows
}

func printPackNotes(w io.Writer, warnings, next []string) {
	for _, warning := range warnings {
		fmt.Fprintf(w, "warning: %s\n", plainText(warning))
	}
	for _, step := range next {
		fmt.Fprintf(w, "next: %s\n", step)
	}
}

func humanPackInstall(w io.Writer, data any) {
	report, ok := data.(*packinstall.InstallReport)
	if !ok {
		printJSONValue(w, data)

		return
	}
	verdict := "installed"
	if report.DryRun {
		verdict = "nothing changed: this is what an install would do"
	}
	approval := report.ApprovedBy
	if report.SelfAttested {
		approval = "nobody but the pack's own " + nodepack.ChecksumName + ", which proves the files belong together and not who made them " +
			"(--sha256 holds it to the digest its author published)"
	}
	rows := append([][2]string{{"result", verdict}, {"packs directory", report.Dir}}, packFacts(report.Pack)...)
	rows = append(rows, [2]string{"digest approved by", approval}, [2]string{"files", strings.Join(report.Files, ", ")})
	if len(report.Skipped) > 0 {
		rows = append(rows, [2]string{"not installed", strings.Join(report.Skipped, ", ")})
	}
	if report.Replaced != nil {
		rows = append(rows, [2]string{"replaces", report.Replaced.NodeType + "@" + report.Replaced.Version + " (sha256 " + report.Replaced.SHA256 + ")"})
	}
	if len(report.NoLongerServed) > 0 {
		rows = append(rows, [2]string{"no longer served", strings.Join(report.NoLongerServed, ", ")})
	}
	printPackRows(w, rows)
	printPackNotes(w, report.Warnings, report.NextSteps)
}

func humanPackUninstall(w io.Writer, data any) {
	report, ok := data.(*packinstall.UninstallReport)
	if !ok {
		printJSONValue(w, data)

		return
	}
	verdict := "uninstalled"
	if report.DryRun {
		verdict = "nothing changed: this is what an uninstall would do"
	}
	printPackRows(w, [][2]string{
		{"result", verdict},
		{"packs directory", report.Dir},
		{"pack", report.Pack.Name},
		{"no longer served", strings.Join(report.NoLongerServed, ", ")},
	})
	printPackNotes(w, report.Warnings, report.NextSteps)
}

func humanPackList(w io.Writer, data any) {
	listing, ok := data.(*packinstall.Listing)
	if !ok {
		printJSONValue(w, data)

		return
	}
	printPackRows(w, [][2]string{{"packs directory", listing.Dir}, {"server would load it", strconv.FormatBool(listing.Loads)}})
	if listing.Problem != "" {
		fmt.Fprintf(w, "problem: %s\n", plainText(listing.Problem))
	}
	rows := make([][]string, 0, len(listing.Packs))
	for _, pack := range listing.Packs {
		state := pack.Problem
		id := ""
		if state == "" {
			state, id = pack.Kind, pack.ID()
		}
		rows = append(rows, []string{plainText(pack.Name), plainText(id), plainText(state), pack.SHA256})
	}
	printTable(w, []string{"NAME", "NODE TYPE", "KIND", "SHA256"}, rows)
	if len(listing.Ignored) > 0 {
		fmt.Fprintf(w, "ignored by the server: %s\n", plainText(strings.Join(listing.Ignored, ", ")))
	}
	printPackNotes(w, listing.Warnings, nil)
}

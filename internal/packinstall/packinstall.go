package packinstall

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/nodepack"
)

// The working names under nodepack.WorkPrefix. Each is a directory that holds
// one pack directory, except the lock, which is an empty file.
const (
	lockName       = nodepack.WorkPrefix + "lock"
	stagingPrefix  = nodepack.WorkPrefix + "staging-"
	previousPrefix = nodepack.PreviousPrefix
	removedPrefix  = nodepack.WorkPrefix + "removed-"
)

// What an operator has to know after either change, said by every report.
const (
	RestartNote = "Packs are read at startup only: put the same packs directory in front of every KilasFlow process (api and worker), and restart each one."
	RemovedNote = "A workflow that uses a node type no pack serves any more cannot be activated or run once the server restarts. Read `kilasflow workflow list` for the ones to change."
)

// Target is the packs directory and what the server's configuration says about
// it.
type Target struct {
	// Dir is packs.dir.
	Dir string
	// VisibleTo is packs.visible_to, by node type.
	VisibleTo map[string][]string
}

// InstallOptions is one install.
type InstallOptions struct {
	// Source is a directory on this machine holding pack.json.
	Source string
	// Name is the directory to install as; empty is the source's own name.
	Name string
	// SHA256 is the manifest digest the operator approves. Empty takes the
	// source's own pack.sha256.
	SHA256 string
	// Replace allows a pack already installed under Name to be replaced.
	Replace bool
	// DryRun checks everything and changes nothing in the packs directory.
	DryRun bool

	hooks hooks
}

// UninstallOptions is one uninstall.
type UninstallOptions struct {
	Name   string
	DryRun bool

	hooks hooks
}

// hooks are the two moments a test has to reach into: the staged copy before it
// is checked, and a rename that fails.
type hooks struct {
	staged func(dir string)
	rename func(from, to string) error
}

func (h hooks) move(from, to string) error {
	if h.rename != nil {
		return h.rename(from, to)
	}

	return os.Rename(from, to)
}

// Previous is the pack an install replaced.
type Previous struct {
	NodeType string `json:"nodeType"`
	Version  string `json:"version"`
	SHA256   string `json:"sha256"`
}

// InstallReport is what an install did, or would do.
type InstallReport struct {
	DryRun bool `json:"dryRun"`
	// Dir is the packs directory, absolute.
	Dir  string `json:"dir"`
	Pack Pack   `json:"pack"`
	// ApprovedBy says where the approved digest came from: "--sha256" or
	// "pack.sha256".
	ApprovedBy string `json:"approvedBy"`
	// SelfAttested is true when nothing but the pack's own pack.sha256 vouched
	// for the digest: the files belong together, and nobody said whose they are.
	SelfAttested bool `json:"selfAttested"`
	// Replaced is the pack that was there before, or nil.
	Replaced *Previous `json:"replaced"`
	// NoLongerServed is a node type and version the replaced pack served and
	// this one does not.
	NoLongerServed []string `json:"noLongerServed"`
	Files          []string `json:"files"`
	// Skipped are entries of the source that were left behind.
	Skipped   []string `json:"skipped"`
	Warnings  []string `json:"warnings"`
	NextSteps []string `json:"nextSteps"`
}

// UninstallReport is what an uninstall did, or would do.
type UninstallReport struct {
	DryRun         bool     `json:"dryRun"`
	Dir            string   `json:"dir"`
	Pack           Pack     `json:"pack"`
	NoLongerServed []string `json:"noLongerServed"`
	Warnings       []string `json:"warnings"`
	NextSteps      []string `json:"nextSteps"`
}

// Install puts one pack directory into the packs directory, or refuses and
// leaves the directory as it was.
func Install(ctx context.Context, target Target, options InstallOptions) (*InstallReport, error) {
	dir, err := target.resolve()
	if err != nil {
		return nil, err
	}
	read, err := readSource(options.Source)
	if err != nil {
		return nil, err
	}
	name := options.Name
	if name == "" {
		absolute, err := filepath.Abs(options.Source)
		if err != nil {
			return nil, refuse(KindUsage, "cannot resolve %s: %v", options.Source, err)
		}
		name = filepath.Base(absolute)
	}
	if !namePattern.MatchString(name) {
		return nil, refuse(KindUsage, "%q cannot be a pack's name: it becomes one directory, so use letters, digits, dots, dashes and underscores, "+
			"starting with a letter or a digit, at most 100 characters", name)
	}
	approvedBy, err := read.approve(options.SHA256)
	if err != nil {
		return nil, err
	}

	report := &InstallReport{
		DryRun: options.DryRun, Dir: dir, ApprovedBy: approvedBy, SelfAttested: approvedBy == nodepack.ChecksumName,
		Pack: describe(name, read.manifest, read.pack), NoLongerServed: []string{},
		Skipped: append([]string{}, read.skipped...), Warnings: []string{}, NextSteps: []string{RestartNote},
	}
	files := read.files()
	for _, one := range files {
		report.Files = append(report.Files, one.name)
	}

	// A dry run stages in the system's temporary directory and takes no lock,
	// because both would write in the packs directory.
	stagingParent := os.TempDir()
	if !options.DryRun {
		if err := makeDirectory(dir); err != nil {
			return nil, refuse(KindFailed, "cannot create the packs directory: %v", err)
		}
		unlock, err := lock(dir)
		if err != nil {
			return nil, err
		}
		defer unlock()
		restored, err := tidy(dir, options.hooks)
		if err != nil {
			return nil, err
		}
		report.Warnings = append(report.Warnings, restored...)
		stagingParent = dir
	}

	installed, err := liveDirectory(dir, name)
	if err != nil {
		return nil, err
	}
	if installed {
		old, _ := describeInstalled(dir, name)
		if !options.Replace {
			return nil, refuse(KindInstalled, "a pack is already installed as %q in %s: it is %s with digest %s, and this one is %s with digest %s",
				name, dir, orUnreadable(old), old.SHA256, report.Pack.ID(), report.Pack.SHA256)
		}
		report.Replaced = &Previous{NodeType: old.NodeType, Version: old.Version, SHA256: old.SHA256}
		if old.NodeType != "" && old.ID() != report.Pack.ID() {
			report.NoLongerServed = append(report.NoLongerServed, old.ID())
			report.NextSteps = append(report.NextSteps, RemovedNote)
		}
	}

	staging, err := os.MkdirTemp(stagingParent, stagingPrefix)
	if err != nil {
		return nil, refuse(KindFailed, "cannot create a staging directory: %v", err)
	}
	defer os.RemoveAll(staging)
	staged := filepath.Join(staging, name)
	if err := writeStaged(staged, files); err != nil {
		return nil, refuse(KindFailed, "cannot copy the pack into %s: %v", staging, err)
	}
	if options.hooks.staged != nil {
		options.hooks.staged(staged)
	}
	if err := verifyStaged(staged, files); err != nil {
		return nil, err
	}

	before, err := nodepack.ListPackDirs(dir)
	if err != nil {
		return nil, refuse(KindFailed, "%v", err)
	}
	after := append(without(before, name), nodepack.PackDir{Parent: staging, Name: name})
	types, err := boot(ctx, after, target.VisibleTo)
	if err != nil {
		if warning := explainedByScope(ctx, err, before, target.VisibleTo); warning == "" {
			return nil, refusedInstall(ctx, err, before, target, report.Pack, read, staging)
		} else {
			report.Warnings = append(report.Warnings, warning)
		}
	}
	if types != nil {
		// What loads and still cannot work: the server only logs it for a pack
		// it finds at boot, so this is the moment to refuse it.
		issues, err := nodepack.DirIssues(types, []nodepack.PackDir{{Parent: staging, Name: name}})
		if err != nil {
			return nil, refuse(KindFailed, "%v", err)
		}
		issues = slices.DeleteFunc(issues, func(issue nodepack.Issue) bool { return issue.Warning })
		if len(issues) > 0 {
			refused := refuse(KindInvalid, "the pack loads, but part of it cannot work: %s: %s", issues[0].Path, issues[0].Message)
			for index := range issues {
				issues[index].File = nodepack.ManifestName
			}
			refused.Issues = issues

			return nil, refused
		}
		for _, credentialType := range report.Pack.CredentialTypes {
			if _, known := types.Get(credentialType); !known {
				report.Warnings = append(report.Warnings, fmt.Sprintf(
					"the node asks for a credential of type %q, which neither the server nor an installed pack declares, so nobody can attach one", credentialType))
			}
		}
	}
	if options.DryRun {
		return report, nil
	}

	if err := activate(dir, name, staged, installed, options.hooks); err != nil {
		return nil, err
	}

	return report, nil
}

// Uninstall takes one pack directory out of the packs directory, or refuses and
// leaves the directory as it was.
func Uninstall(ctx context.Context, target Target, options UninstallOptions) (*UninstallReport, error) {
	dir, err := target.resolve()
	if err != nil {
		return nil, err
	}
	name := options.Name
	// Looser than an install's rule, so a directory somebody copied in by hand
	// can be taken out again, and still one name in this directory.
	if name == "" || name != filepath.Base(name) || !filepath.IsLocal(name) || name == "." || strings.ContainsAny(name, `/\`) ||
		strings.HasPrefix(name, nodepack.WorkPrefix) {
		return nil, refuse(KindUsage, "%q is not the name of an installed pack: name the pack, not a path", name)
	}
	report := &UninstallReport{DryRun: options.DryRun, Dir: dir, NoLongerServed: []string{}, Warnings: []string{}, NextSteps: []string{RestartNote}}

	if _, err := os.Stat(dir); err == nil && !options.DryRun {
		unlock, err := lock(dir)
		if err != nil {
			return nil, err
		}
		defer unlock()
		restored, err := tidy(dir, options.hooks)
		if err != nil {
			return nil, err
		}
		report.Warnings = append(report.Warnings, restored...)
	}
	installed, err := liveDirectory(dir, name)
	if err != nil {
		return nil, err
	}
	if !installed {
		return nil, refuse(KindNotInstalled, "no pack is installed as %q in %s", name, dir)
	}

	described, unreadable := describeInstalled(dir, name)
	report.Pack = described
	if unreadable == nil {
		report.NoLongerServed = append(report.NoLongerServed, described.ID())
		report.NextSteps = append(report.NextSteps, RemovedNote)
	}

	before, err := nodepack.ListPackDirs(dir)
	if err != nil {
		return nil, refuse(KindFailed, "%v", err)
	}
	if _, err := boot(ctx, without(before, name), target.VisibleTo); err != nil {
		// Taking a pack out may be how an operator repairs a server that does
		// not start, so only a set that loads now is protected.
		if _, already := boot(ctx, before, target.VisibleTo); already == nil {
			return nil, refuse(KindInvalid, "the server would refuse to start without this pack: %v", err)
		}
		report.Warnings = append(report.Warnings, fmt.Sprintf("the server will still refuse to start with the packs that stay: %v", err))
	}
	if options.DryRun {
		return report, nil
	}

	removed, err := os.MkdirTemp(dir, removedPrefix)
	if err != nil {
		return nil, refuse(KindFailed, "cannot take the pack out of %s: %v", dir, err)
	}
	if err := options.hooks.move(filepath.Join(dir, name), filepath.Join(removed, name)); err != nil {
		_ = os.Remove(removed)

		return nil, refuse(KindFailed, "cannot take the pack out of %s: %v", dir, err)
	}
	syncDir(dir)
	if err := os.RemoveAll(removed); err != nil {
		report.Warnings = append(report.Warnings, fmt.Sprintf("the pack is uninstalled, but its files are still in %s, which the server ignores: %v", removed, err))
	}

	return report, nil
}

// Installed is one entry of a packs directory.
type Installed struct {
	Pack
	// Problem is why the pack does not load on its own, or empty.
	Problem string `json:"problem,omitempty"`
}

// Listing is what a packs directory holds and what a server would make of it.
type Listing struct {
	Dir string `json:"dir"`
	// Loads reports whether a server started on this directory now would load
	// all of it; Problem is what it would stop with.
	Loads   bool        `json:"loads"`
	Problem string      `json:"problem,omitempty"`
	Packs   []Installed `json:"packs"`
	// Ignored are entries a server passes over although somebody may take one
	// for a pack: a symbolic link, a stray file, an unfinished install.
	Ignored []string `json:"ignored"`
	// Warnings are packs an interrupted replace left aside, which the server
	// passes over too.
	Warnings []string `json:"warnings"`
}

// List reads a packs directory and changes nothing. An absent directory holds
// no packs, as it does for the server.
func List(ctx context.Context, target Target) (*Listing, error) {
	dir, err := target.resolve()
	if err != nil {
		return nil, err
	}
	packs, err := nodepack.ListPackDirs(dir)
	if err != nil {
		return nil, refuse(KindFailed, "%v", err)
	}
	listing := &Listing{Dir: dir, Loads: true, Packs: []Installed{}, Ignored: []string{}, Warnings: []string{}}
	loaded := map[string]bool{lockName: true}
	for _, pack := range packs {
		loaded[pack.Name] = true
		described, unreadable := describeInstalled(dir, pack.Name)
		one := Installed{Pack: described}
		if unreadable != nil {
			one.Problem = unreadable.Error()
		}
		listing.Packs = append(listing.Packs, one)
	}
	entries, err := os.ReadDir(dir)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, refuse(KindFailed, "cannot list %s: %v", dir, err)
	}
	for _, entry := range entries {
		if !loaded[entry.Name()] {
			listing.Ignored = append(listing.Ignored, entry.Name())
		}
	}
	interrupted, err := nodepack.InterruptedReplaces(dir)
	if err != nil {
		listing.Warnings = append(listing.Warnings, err.Error())
	}
	for _, left := range interrupted {
		listing.Warnings = append(listing.Warnings, left.String())
	}
	if _, err := boot(ctx, packs, target.VisibleTo); err != nil {
		listing.Loads, listing.Problem = false, err.Error()
	}

	return listing, nil
}

// resolve is the packs directory as one absolute path with its links followed,
// so every rename stays on the filesystem that holds the packs.
func (target Target) resolve() (string, error) {
	if strings.TrimSpace(target.Dir) == "" {
		return "", refuse(KindUsage, "no packs directory is configured: set packs.dir in the server's configuration file or KILASFLOW_PACKS_DIR")
	}
	dir, err := filepath.Abs(strings.TrimSpace(target.Dir))
	if err != nil {
		return "", refuse(KindUsage, "cannot resolve the packs directory %q: %v", target.Dir, err)
	}
	resolved, err := filepath.EvalSymlinks(dir)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return dir, nil
	case err != nil:
		return "", refuse(KindFailed, "cannot read the packs directory %s: %v", dir, err)
	}
	if info, err := os.Stat(resolved); err != nil || !info.IsDir() {
		return "", refuse(KindUsage, "the packs directory %s is not a directory", dir)
	}

	return resolved, nil
}

// approve settles which digest the operator approved and holds the source to
// it. It answers where the approval came from.
func (read *source) approve(given string) (string, error) {
	digest := nodepack.Checksum(read.manifest)
	if read.checksum == nil && strings.TrimSpace(given) == "" {
		refused := refuse(KindDigestRequired, "nobody has approved this pack's digest: the directory has no %s and no --sha256 was given. "+
			"The digest of its %s is %s", nodepack.ChecksumName, nodepack.ManifestName, digest)
		refused.Digest = digest

		return "", refused
	}
	approvedBy := nodepack.ChecksumName
	if read.checksum != nil {
		fields := strings.Fields(string(read.checksum))
		if len(fields) == 0 || !isDigest(fields[0]) {
			return "", refuse(KindDigestMismatch, "%s holds no SHA-256 digest", nodepack.ChecksumName)
		}
		if !strings.EqualFold(fields[0], digest) {
			return "", refuse(KindDigestMismatch, "%s does not match %s: it records %s and the file's digest is %s",
				nodepack.ManifestName, nodepack.ChecksumName, strings.ToLower(fields[0]), digest)
		}
	}
	if given = strings.TrimSpace(given); given != "" {
		if !isDigest(given) {
			return "", refuse(KindUsage, "--sha256 takes the 64 hexadecimal characters of a SHA-256 digest, not %q", given)
		}
		if !strings.EqualFold(given, digest) {
			return "", refuse(KindDigestMismatch, "%s is not the one that was approved: --sha256 is %s and the file's digest is %s",
				nodepack.ManifestName, strings.ToLower(given), digest)
		}
		approvedBy = "--sha256"
	}
	if read.module != nil {
		if got := nodepack.Checksum(read.module.content); !strings.EqualFold(got, strings.TrimSpace(read.pack.Module.SHA256)) {
			return "", refuse(KindDigestMismatch, "%s is not the module its manifest pins: the manifest says %s and the file's digest is %s",
				read.module.name, read.pack.Module.SHA256, got)
		}
	}

	return approvedBy, nil
}

func isDigest(text string) bool {
	decoded, err := hex.DecodeString(text)

	return err == nil && len(decoded) == 32
}

// files are what is written, in order: the manifest, the checksum of exactly
// those bytes, the module and the documents.
func (read *source) files() []file {
	files := []file{
		{name: nodepack.ManifestName, content: read.manifest},
		{name: nodepack.ChecksumName, content: []byte(nodepack.Checksum(read.manifest) + "  " + nodepack.ManifestName + "\n")},
	}
	if read.module != nil {
		files = append(files, *read.module)
	}

	return append(files, read.documents...)
}

// writeStaged writes the copy and flushes it, so a rename that survives a power
// cut never names files that did not.
func writeStaged(dir string, files []file) error {
	if err := os.Mkdir(dir, 0o755); err != nil {
		return err
	}
	for _, one := range files {
		path := filepath.Join(dir, one.name)
		opened, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
		if err != nil {
			return err
		}
		_, err = opened.Write(one.content)
		// Said again because the umask had its say in the open: the server
		// may run as another user than the operator.
		err = errors.Join(err, opened.Chmod(0o644), opened.Sync(), opened.Close())
		if err != nil {
			return err
		}
	}
	syncDir(dir)

	return os.Chmod(dir, 0o755)
}

// verifyStaged reads the copy back from disk and compares it with the bytes
// that were approved.
func verifyStaged(dir string, files []file) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return refuse(KindFailed, "cannot read the copy back: %v", err)
	}
	if len(entries) != len(files) {
		return refuse(KindDigestMismatch, "the copy holds %d files where %d were written; nothing was installed", len(entries), len(files))
	}
	for _, one := range files {
		content, err := os.ReadFile(filepath.Join(dir, one.name))
		if err != nil {
			return refuse(KindFailed, "cannot read the copy back: %v", err)
		}
		if !bytes.Equal(content, one.content) {
			return refuse(KindDigestMismatch, "the copy of %s is not what was approved; nothing was installed", one.name)
		}
	}

	return nil
}

// activate moves the staged pack to its live name.
//
// A replaced pack is moved aside first and only deleted once the new one is in
// place. If the second rename fails the old pack goes back; if the process dies
// between the two, the next install or uninstall puts it back (tidy).
func activate(dir, name, staged string, replacing bool, hooks hooks) error {
	live := filepath.Join(dir, name)
	if !replacing {
		if err := hooks.move(staged, live); err != nil {
			return refuse(KindFailed, "cannot move the pack into %s: %v", dir, err)
		}
		syncDir(dir)

		return nil
	}

	aside, err := os.MkdirTemp(dir, previousPrefix)
	if err != nil {
		return refuse(KindFailed, "cannot move the installed pack aside: %v", err)
	}
	kept := filepath.Join(aside, name)
	if err := hooks.move(live, kept); err != nil {
		_ = os.Remove(aside)

		return refuse(KindFailed, "cannot move the installed pack aside: %v", err)
	}
	if err := hooks.move(staged, live); err != nil {
		if back := hooks.move(kept, live); back != nil {
			return refuse(KindFailed, "cannot move the pack into %s: %v. The pack it was to replace is in %s and could not be moved back (%v): "+
				"move it to %s yourself, or run the install again", dir, err, kept, back, live)
		}
		_ = os.Remove(aside)

		return refuse(KindFailed, "cannot move the pack into %s: %v. The installed pack is back in place", dir, err)
	}
	syncDir(dir)
	// The loader ignores what is left if this fails, and the next install
	// removes it.
	_ = os.RemoveAll(aside)

	return nil
}

// tidy clears what an interrupted run left behind. The caller holds the lock,
// so nothing it finds is in use.
func tidy(dir string, hooks hooks) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, refuse(KindFailed, "cannot list %s: %v", dir, err)
	}
	var restored []string
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		left := filepath.Join(dir, entry.Name())
		switch {
		case strings.HasPrefix(entry.Name(), previousPrefix):
			packs, err := os.ReadDir(left)
			if err != nil {
				return nil, refuse(KindFailed, "cannot read %s: %v", left, err)
			}
			for _, pack := range packs {
				live := filepath.Join(dir, pack.Name())
				if _, err := os.Lstat(live); !errors.Is(err, fs.ErrNotExist) {
					continue
				}
				if err := hooks.move(filepath.Join(left, pack.Name()), live); err != nil {
					return nil, refuse(KindFailed, "an interrupted replace left pack %q in %s, and it cannot be moved back: %v", pack.Name(), left, err)
				}
				restored = append(restored, fmt.Sprintf("an earlier replace of pack %q was interrupted; the pack it was replacing was put back first", pack.Name()))
			}
		case strings.HasPrefix(entry.Name(), stagingPrefix), strings.HasPrefix(entry.Name(), removedPrefix):
		default:
			continue
		}
		if err := os.RemoveAll(left); err != nil {
			return nil, refuse(KindFailed, "cannot remove %s, which an interrupted run left behind: %v", left, err)
		}
	}

	return restored, nil
}

// lock keeps two installs out of each other's way. The file stays: removing it
// would let a third run lock a different file of the same name.
func lock(dir string) (func(), error) {
	path := filepath.Join(dir, lockName)
	opened, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR|openNoFollow, 0o600)
	if err != nil {
		return nil, refuse(KindFailed, "cannot write in the packs directory: %v", err)
	}
	held, err := tryLock(opened)
	if err != nil || !held {
		_ = opened.Close()
		if err != nil {
			return nil, refuse(KindFailed, "cannot lock %s: %v", path, err)
		}

		return nil, refuse(KindBusy, "another pack install or uninstall is running in %s", dir)
	}

	return func() { _ = opened.Close() }, nil
}

// makeDirectory creates the packs directory and the parents it lacks, readable
// whatever the operator's umask says: the server may run as another user, and a
// packs directory it cannot list stops its start.
func makeDirectory(dir string) error {
	if _, err := os.Stat(dir); !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if parent := filepath.Dir(dir); parent != dir {
		if err := makeDirectory(parent); err != nil {
			return err
		}
	}
	if err := os.Mkdir(dir, 0o755); err != nil {
		if errors.Is(err, fs.ErrExist) {
			return nil
		}

		return err
	}

	return os.Chmod(dir, 0o755)
}

// liveDirectory reports whether name is an installed pack, and refuses a name
// something else has: the loader passes over a link or a file, so neither is a
// pack to replace or remove. Nor is a directory with files and no manifest: a
// mistyped --dir must not let an uninstall delete somebody's own directory.
func liveDirectory(dir, name string) (bool, error) {
	info, err := os.Lstat(filepath.Join(dir, name))
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return false, nil
	case err != nil:
		return false, refuse(KindFailed, "cannot read %s: %v", filepath.Join(dir, name), err)
	case !info.IsDir():
		return false, refuse(KindFailed, "%s is not a directory, so the server does not load it as a pack; move it out of the way yourself", filepath.Join(dir, name))
	}
	live := filepath.Join(dir, name)
	if _, err := os.Lstat(filepath.Join(live, nodepack.ManifestName)); errors.Is(err, fs.ErrNotExist) {
		if entries, err := os.ReadDir(live); err != nil || len(entries) > 0 {
			return false, refuse(KindFailed, "%s holds no %s, so it is not a pack and its files are left alone; check the packs directory, or move it out of the way yourself",
				live, nodepack.ManifestName)
		}
	}

	return true, nil
}

func without(packs []nodepack.PackDir, name string) []nodepack.PackDir {
	kept := make([]nodepack.PackDir, 0, len(packs)+1)
	for _, pack := range packs {
		if pack.Name != name {
			kept = append(kept, pack)
		}
	}

	return kept
}

// explainedByScope is the warning for a packs.visible_to entry that already
// stops the server without this pack, or empty when the refusal is about the
// pack. Two packs whose entries are both written before either is installed
// could otherwise never be installed at all.
func explainedByScope(ctx context.Context, err error, before []nodepack.PackDir, visibleTo map[string][]string) string {
	if !isScopeError(err) {
		return ""
	}
	if _, already := boot(ctx, before, visibleTo); !isScopeError(already) {
		return ""
	}

	return fmt.Sprintf("the server will refuse to start until this is fixed too: %v", err)
}

// refusedInstall says why the server would not start with this pack, and whose
// problem that is.
func refusedInstall(ctx context.Context, cause error, before []nodepack.PackDir, target Target, pack Pack, read *source, staging string) error {
	if _, already := boot(ctx, before, target.VisibleTo); already != nil && already.Error() == cause.Error() {
		return refuse(KindInvalid, "the packs that are already installed do not load, with or without this one: %v", cause)
	}
	refused := refuse(KindInvalid, "the server would refuse to start with this pack: %v", cause)
	if _, alone := boot(ctx, []nodepack.PackDir{{Parent: staging, Name: pack.Name}}, nil); alone != nil {
		refused.Issues = nodepack.ValidateBytes(read.manifest, nodepack.ManifestName)

		return refused
	}
	for _, other := range before {
		if described, err := describeInstalled(other.Parent, other.Name); err == nil && other.Name != pack.Name && described.ID() == pack.ID() {
			refused.Message += fmt.Sprintf(". The installed pack %q already serves %s; to put this one in its place, install it with --name %s --replace",
				other.Name, pack.ID(), other.Name)
		}
	}

	return refused
}

func orUnreadable(pack Pack) string {
	if pack.NodeType == "" {
		return "a pack whose manifest does not read"
	}

	return pack.ID()
}

// syncDir flushes a directory's own entries. Not every filesystem can, and a
// rename that is not flushed is still a whole one.
func syncDir(dir string) {
	if opened, err := os.Open(dir); err == nil {
		_ = opened.Sync()
		_ = opened.Close()
	}
}

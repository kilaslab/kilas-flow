package cli

// How a verb reaches a path its caller named.
//
// On a terminal, and over `mcp serve` on stdio, the caller is the person who
// started the process, so a path means what it means to their shell: the
// operating system resolves it against the working directory, with their
// rights. Over `mcp serve --http` the caller is whoever holds the bearer
// token, possibly on another machine, and a path argument would lend this
// machine's filesystem to them — read /etc/passwd as a "workflow document",
// write a response body over a file. So every place a verb opens, reads,
// writes, lists or stats a path that came from its arguments goes through
// localFiles, and the MCP adapter decides which one a tool call gets:
//
//   - osFiles, the operating system, for the CLI and for stdio;
//   - deniedFiles over HTTP by default, which refuses every path;
//   - rootedFiles over HTTP with --http-allow-paths, which confines every
//     path to one directory with os.Root, so `..`, an absolute path elsewhere
//     and a symbolic link that leads out are all refused by the kernel-backed
//     walk rather than by string checks.
//
// The adapter also refuses a path argument before the verb runs, with a
// sentence that says what to do instead (mcp_paths.go). This layer is what
// makes that refusal hold for a path the adapter did not know to look for: a
// verb whose caller-named path goes straight to the os package would bypass it,
// and TestVerbsOpenCallerPathsOnlyThroughLocalFiles is what fails when one does
// (TestMCPHTTPTouchesNoPathWithoutTheOptIn watches only this layer).
//
// Not routed through here, deliberately: the CLI's own configuration and token
// files (--config, --token-file, --http-token-file) are the operator's, named
// on the command line that started the process and never by a tool call.

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// localFiles is the filesystem a verb opens caller-named paths through.
type localFiles interface {
	ReadFile(name string) ([]byte, error)
	WriteFile(name string, data []byte, perm fs.FileMode) error
	MkdirAll(name string, perm fs.FileMode) error
	// ReadDir lists a directory sorted by name, as os.ReadDir does.
	ReadDir(name string) ([]fs.DirEntry, error)
	Stat(name string) (fs.FileInfo, error)
	Lstat(name string) (fs.FileInfo, error)
	// Abs is the absolute path name stands for here: against the working
	// directory for the operating system, against the root for a confined
	// filesystem.
	Abs(name string) (string, error)
	// WorkingDir is the directory a relative location resolves under: the
	// process's working directory, or the root of a confined filesystem.
	WorkingDir() (string, error)
}

// localFS is the filesystem this invocation opens caller-named paths through.
func (env Env) localFS() localFiles {
	if env.files == nil {
		return osFiles{}
	}

	return env.files
}

// osFiles is the operating system's filesystem, resolved the way a shell
// resolves a path.
type osFiles struct{}

func (osFiles) ReadFile(name string) ([]byte, error) { return os.ReadFile(name) }
func (osFiles) WriteFile(name string, data []byte, perm fs.FileMode) error {
	return os.WriteFile(name, data, perm)
}
func (osFiles) MkdirAll(name string, perm fs.FileMode) error { return os.MkdirAll(name, perm) }
func (osFiles) ReadDir(name string) ([]fs.DirEntry, error)   { return os.ReadDir(name) }
func (osFiles) Stat(name string) (fs.FileInfo, error)        { return os.Stat(name) }
func (osFiles) Lstat(name string) (fs.FileInfo, error)       { return os.Lstat(name) }
func (osFiles) Abs(name string) (string, error)              { return filepath.Abs(name) }
func (osFiles) WorkingDir() (string, error)                  { return os.Getwd() }

// errPathsOverHTTP is why deniedFiles refuses. It is the error a verb wraps
// into its own message ("could not read the document from x: …"), so it is
// written to be read at the end of one.
var errPathsOverHTTP = errors.New("this MCP server runs over HTTP, where a path names a file on the server's machine " +
	"rather than the caller's; local paths are available over stdio, or over HTTP when the operator starts the " +
	"server with --http-allow-paths <dir>")

// deniedFiles refuses every path: `mcp serve --http` without
// --http-allow-paths.
type deniedFiles struct{}

func deny(op, name string) error { return &fs.PathError{Op: op, Path: name, Err: errPathsOverHTTP} }

func (deniedFiles) ReadFile(name string) ([]byte, error) { return nil, deny("read", name) }
func (deniedFiles) WriteFile(name string, _ []byte, _ fs.FileMode) error {
	return deny("write", name)
}
func (deniedFiles) MkdirAll(name string, _ fs.FileMode) error  { return deny("mkdir", name) }
func (deniedFiles) ReadDir(name string) ([]fs.DirEntry, error) { return nil, deny("readdir", name) }
func (deniedFiles) Stat(name string) (fs.FileInfo, error)      { return nil, deny("stat", name) }
func (deniedFiles) Lstat(name string) (fs.FileInfo, error)     { return nil, deny("lstat", name) }
func (deniedFiles) Abs(name string) (string, error)            { return "", deny("resolve", name) }
func (deniedFiles) WorkingDir() (string, error)                { return "", deny("getwd", ".") }

// errOutsideRoot is a path that names something outside the allowed
// directory before a symbolic link is even followed.
var errOutsideRoot = errors.New("the path is outside the directory this MCP server allows (--http-allow-paths)")

// rootedFiles confines every path to one directory.
//
// A relative path is relative to that directory, not to the working directory
// the server was started in: the directory is the caller's whole world, and a
// path that meant something else depending on where the operator stood would
// be one the caller could not predict. An absolute path is accepted when it
// lies inside the directory. Everything is then opened through os.Root, which
// refuses a `..` that climbs out and a symbolic link that leads out — the
// lexical check here only turns an absolute path into the relative one os.Root
// takes, and gives the obvious escapes a clearer message; it is not what
// confines.
type rootedFiles struct {
	root *os.Root
	// dirs are the absolute spellings of the root an absolute path may start
	// with: the directory as the operator gave it, and with its symbolic
	// links resolved, so /tmp/x and /private/tmp/x both work where one is a
	// link to the other.
	dirs []string
	// dir is the canonical spelling, the one Abs answers with.
	dir string
}

// openRootedFiles opens dir as the root of a confined filesystem.
func openRootedFiles(dir string) (*rootedFiles, error) {
	given, err := filepath.Abs(strings.TrimSpace(dir))
	if err != nil {
		return nil, err
	}
	canonical, err := filepath.EvalSymlinks(given)
	if err != nil {
		return nil, err
	}
	info, err := os.Stat(canonical)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("%s is not a directory", dir)
	}

	root, err := os.OpenRoot(canonical)
	if err != nil {
		return nil, err
	}

	dirs := []string{canonical}
	if given != canonical {
		dirs = append(dirs, given)
	}

	return &rootedFiles{root: root, dirs: dirs, dir: canonical}, nil
}

// holds reports whether path, as the operating system resolves it, is the
// root or lies under it: the test for a file of the operator's own (the CLI
// configuration, a token file) that a tool call must not be able to reach.
//
// The file need not exist — `auth login` creates the configuration file later
// — so the symbolic links of the longest part of the path that does exist are
// resolved and the rest is appended, and the path as written is checked too.
func (r *rootedFiles) holds(path string) bool {
	if strings.TrimSpace(path) == "" {
		return false
	}
	absolute, err := filepath.Abs(path)
	if err != nil {
		return false
	}

	spellings := []string{absolute}
	existing, rest := absolute, []string(nil)
	for {
		if resolved, err := filepath.EvalSymlinks(existing); err == nil {
			spellings = append(spellings, filepath.Join(append([]string{resolved}, rest...)...))

			break
		}
		parent := filepath.Dir(existing)
		if parent == existing {
			break
		}
		rest = append([]string{filepath.Base(existing)}, rest...)
		existing = parent
	}

	for _, spelling := range spellings {
		for _, dir := range r.dirs {
			if inside, err := filepath.Rel(dir, spelling); err == nil && (inside == "." || filepath.IsLocal(inside)) {
				return true
			}
		}
	}

	return false
}

// relative is name as a path inside the root, or an error that says it is
// not one.
func (r *rootedFiles) relative(op, name string) (string, error) {
	if strings.TrimSpace(name) == "" {
		return "", &fs.PathError{Op: op, Path: name, Err: fs.ErrInvalid}
	}

	clean := filepath.Clean(name)
	if filepath.IsAbs(clean) {
		for _, dir := range r.dirs {
			if inside, err := filepath.Rel(dir, clean); err == nil && (inside == "." || filepath.IsLocal(inside)) {
				return inside, nil
			}
		}

		return "", &fs.PathError{Op: op, Path: name, Err: errOutsideRoot}
	}
	if clean != "." && !filepath.IsLocal(clean) {
		return "", &fs.PathError{Op: op, Path: name, Err: errOutsideRoot}
	}

	return clean, nil
}

func (r *rootedFiles) ReadFile(name string) ([]byte, error) {
	inside, err := r.relative("read", name)
	if err != nil {
		return nil, err
	}

	return r.root.ReadFile(inside)
}

func (r *rootedFiles) WriteFile(name string, data []byte, perm fs.FileMode) error {
	inside, err := r.relative("write", name)
	if err != nil {
		return err
	}

	return r.root.WriteFile(inside, data, perm)
}

func (r *rootedFiles) MkdirAll(name string, perm fs.FileMode) error {
	inside, err := r.relative("mkdir", name)
	if err != nil {
		return err
	}

	return r.root.MkdirAll(inside, perm)
}

func (r *rootedFiles) ReadDir(name string) ([]fs.DirEntry, error) {
	inside, err := r.relative("readdir", name)
	if err != nil {
		return nil, err
	}

	dir, err := r.root.Open(inside)
	if err != nil {
		return nil, err
	}
	defer dir.Close()

	entries, err := dir.ReadDir(-1)
	slices.SortFunc(entries, func(a, b fs.DirEntry) int { return strings.Compare(a.Name(), b.Name()) })

	return entries, err
}

func (r *rootedFiles) Stat(name string) (fs.FileInfo, error) {
	inside, err := r.relative("stat", name)
	if err != nil {
		return nil, err
	}

	return r.root.Stat(inside)
}

func (r *rootedFiles) Lstat(name string) (fs.FileInfo, error) {
	inside, err := r.relative("lstat", name)
	if err != nil {
		return nil, err
	}

	return r.root.Lstat(inside)
}

// WorkingDir is the root: a confined caller's relative locations — a skills
// target's project scope among them — resolve inside it, never under the
// directory the operator happened to start the server in.
func (r *rootedFiles) WorkingDir() (string, error) { return r.dir, nil }

func (r *rootedFiles) Abs(name string) (string, error) {
	inside, err := r.relative("resolve", name)
	if err != nil {
		return "", err
	}

	return filepath.Join(r.dir, inside), nil
}

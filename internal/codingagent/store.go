package codingagent

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

func itoa(value int) string { return strconv.Itoa(value) }

// plainName reports whether a tenant ID is one plain directory name.
func plainName(name string) bool {
	return name != "" && len(name) <= 200 && name != "." && name != ".." && !strings.ContainsAny(name, "/\\\x00")
}

// store is where runs keep what outlives them:
//
//	<workspaces>/<tenant>/<folder>   what the agent works on
//	<state>/sessions/<tenant>/<id>/  a conversation: meta.json, and home/, the
//	                                 agent's own home directory
//	<state>/threads/<tenant>/<hash>  which session a memory's conversation is in
//	<state>/runs/<tenant>/<key>      a run that has started, or its result
//	<state>/tmp/<random>/            a run's scratch, removed when it ends
//	<state>/locks/<hash>             held while a run is in a folder
//
// Only home, tmp and the folder are ever the agent's to write.
type store struct {
	workspaces string
	state      string
	// shared drops the tenant from a folder's path, for an operator whose one
	// tenant works on folders that are already there.
	shared bool
}

func newStore(workspaces, state string, shared bool) (*store, error) {
	made := &store{shared: shared}
	for _, directory := range []struct {
		path string
		into *string
	}{{workspaces, &made.workspaces}, {state, &made.state}} {
		absolute, err := filepath.Abs(directory.path)
		if err != nil {
			return nil, err
		}
		if err := os.MkdirAll(absolute, 0o700); err != nil {
			return nil, err
		}
		// Resolved once, so a rule on the path and the path a run is given
		// name the same directory.
		if *directory.into, err = filepath.EvalSymlinks(absolute); err != nil {
			return nil, err
		}
	}
	if made.workspaces == made.state || within(made.workspaces, made.state) || within(made.state, made.workspaces) {
		return nil, errors.New("the workspace folder and the state folder must not hold one another")
	}
	return made, nil
}

func within(inner, outer string) bool {
	relative, err := filepath.Rel(outer, inner)
	return err == nil && relative != "." && relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator))
}

// tenantRoot is where a tenant's folders are.
func (store *store) tenantRoot(tenant string) string {
	if store.shared {
		return store.workspaces
	}
	return filepath.Join(store.workspaces, tenant)
}

// lockName is what two runs on overlapping folders share: the first part of the
// path. An agent in `app` may move `app/web` while another starts in it.
func (store *store) lockName(tenant, folder string) string {
	top, _, _ := strings.Cut(folder, "/")
	return store.tenantRoot(tenant) + "\x00" + top
}

// lockPath is lockName as a file, for the server's other processes here.
func (store *store) lockPath(tenant, folder string) string {
	sum := sha256.Sum256([]byte(store.lockName(tenant, folder)))
	return filepath.Join(store.state, "locks", hex.EncodeToString(sum[:]))
}

// folder makes the run's folder and returns its path. No part below the
// workspace root may be a symbolic link: an agent can make one, and the next
// run's rules would be written about wherever it points. The caller holds the
// folder's lock, so no agent is there to change a part once it is checked.
func (store *store) folder(tenant, folder string) (string, error) {
	path := store.workspaces
	parts := strings.Split(folder, "/")
	if !store.shared {
		parts = append([]string{tenant}, parts...)
	}
	for _, part := range parts {
		path = filepath.Join(path, part)
		info, err := os.Lstat(path)
		if errors.Is(err, fs.ErrNotExist) {
			if err = os.Mkdir(path, 0o700); err == nil || errors.Is(err, fs.ErrExist) {
				info, err = os.Lstat(path)
			}
		}
		if err != nil {
			return "", failf(CodeRefused, "the folder %q could not be made", folder)
		}
		if !info.IsDir() {
			return "", failf(CodeRefused, "the folder %q is, or passes through, something that is not a folder", folder)
		}
	}
	return path, nil
}

// session is a conversation an agent can continue.
type session struct {
	ID            string  `json:"id"`
	Agent         Agent   `json:"agent"`
	Folder        string  `json:"folder"`
	NativeSession string  `json:"nativeSession"`
	TotalCost     float64 `json:"totalCost,omitempty"`
	// CostUnknown says a run ended before the agent told its cost.
	CostUnknown bool      `json:"costUnknown,omitempty"`
	UsedAt      time.Time `json:"usedAt"`

	directory string
}

func (session *session) home() string { return filepath.Join(session.directory, "home") }

func (store *store) sessions(tenant string) string {
	return filepath.Join(store.state, "sessions", tenant)
}

func (store *store) newSession(tenant string, agent Agent, folder string) (*session, error) {
	made := &session{ID: "cas_" + randomHex(16), Agent: agent, Folder: folder}
	made.directory = filepath.Join(store.sessions(tenant), made.ID)
	if err := os.MkdirAll(made.home(), 0o700); err != nil {
		return nil, err
	}
	return made, nil
}

// openSession finds a conversation to continue. Every way of not having it is
// one answer, so an ID says nothing about another tenant's.
func (store *store) openSession(tenant, id string, agent Agent, folder string) (*session, error) {
	missing := failf(CodeRefused, "there is no such session to continue for %s in the folder %q; it may have expired", agent.Label(), folder)
	directory := filepath.Join(store.sessions(tenant), id)
	raw, err := os.ReadFile(filepath.Join(directory, "meta.json"))
	if err != nil {
		return nil, missing
	}
	found := &session{}
	if json.Unmarshal(raw, found) != nil || found.ID != id || found.Agent != agent || found.Folder != folder || found.NativeSession == "" {
		return nil, missing
	}
	found.directory = directory
	if err := tidyHome(found.home()); err != nil {
		return nil, err
	}
	return found, nil
}

// keptInHome is what each agent continues a conversation from, by the path below
// its home.
var keptInHome = map[string]func(name string) bool{
	".claude/projects":      func(string) bool { return true },
	".local/share/opencode": func(name string) bool { return strings.HasPrefix(name, "opencode.db") || name == "storage" },
}

// tidyHome deletes everything else from a session's home. The agent could write
// all of it, and a settings file, a plugin or a shell profile left there would
// be read by the next run, which may be given less than the one that left it.
func tidyHome(home string) error {
	var visit func(relative string) error
	visit = func(relative string) error {
		_ = os.Chmod(filepath.Join(home, relative), 0o700)
		if keep := keptInHome[relative]; keep != nil {
			entries, err := os.ReadDir(filepath.Join(home, relative))
			for _, entry := range entries {
				if entry.Type()&fs.ModeSymlink != 0 || !keep(entry.Name()) {
					err = errors.Join(err, removeTree(filepath.Join(home, relative, entry.Name())))
				}
			}
			return err
		}
		entries, err := os.ReadDir(filepath.Join(home, relative))
		for _, entry := range entries {
			child := filepath.ToSlash(filepath.Join(relative, entry.Name()))
			// A link is not a directory here, so it is deleted and never
			// followed.
			if entry.IsDir() && leadsToKept(child) {
				err = errors.Join(err, visit(child))
				continue
			}
			err = errors.Join(err, removeTree(filepath.Join(home, child)))
		}
		return err
	}
	return visit("")
}

func leadsToKept(path string) bool {
	for kept := range keptInHome {
		if kept == path || strings.HasPrefix(kept, path+"/") {
			return true
		}
	}
	return false
}

// charge is what a run cost, taken from what its agent told. Claude Code tells
// the whole conversation's cost, so the difference is the run's.
func (session *session) charge(agent Agent, made outcome) *float64 {
	if made.TotalCost == nil {
		if agent == ClaudeCode {
			// What it spent stays in the conversation's own count, which the
			// next run is told, so the difference would be laid to that one.
			session.CostUnknown = true
		}
		return made.CostUSD
	}
	cost := max(*made.TotalCost-session.TotalCost, 0)
	known := !session.CostUnknown
	session.CostUnknown, session.TotalCost = false, *made.TotalCost
	if !known {
		return nil
	}
	return &cost
}

func (session *session) save(now time.Time) error {
	session.UsedAt = now
	encoded, err := json.Marshal(session)
	if err != nil {
		return err
	}
	pending := filepath.Join(session.directory, "meta.json.new")
	if err := os.WriteFile(pending, encoded, 0o600); err != nil {
		return err
	}
	return os.Rename(pending, filepath.Join(session.directory, "meta.json"))
}

func (session *session) remove() { _ = removeTree(session.directory) }

// scratch makes a run's temporary directory.
func (store *store) scratch() (string, error) {
	directory := filepath.Join(store.state, "tmp", randomHex(8))
	return directory, os.MkdirAll(directory, 0o700)
}

func (store *store) marker(tenant, key string) string {
	sum := sha256.Sum256([]byte(key))
	return filepath.Join(store.state, "runs", tenant, hex.EncodeToString(sum[:]))
}

// begin notes that a run has started. A note already there answers for it: one
// with a result is a run that ended, whose step is being done again because
// another item of it was not, and one without is a run that never ended, since
// the process that held it died. That is refused every time it is asked for: a
// node set to retry asks again at once. The key names one execution, so running
// the workflow again is a new run.
func (store *store) begin(tenant, key string) (earlier *Result, end func(*Result), err error) {
	if key == "" {
		return nil, func(*Result) {}, nil
	}
	marker := store.marker(tenant, key)
	if err := os.MkdirAll(filepath.Dir(marker), 0o700); err != nil {
		return nil, nil, err
	}
	file, err := os.OpenFile(marker, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if errors.Is(err, fs.ErrExist) {
		var result Result
		if raw, err := os.ReadFile(marker); err == nil && json.Unmarshal(raw, &result) == nil {
			return &result, nil, nil
		}
		return nil, nil, failf(CodeInterrupted, "this step was already running when the server stopped, so the agent was not started a second time; look at what it left in the folder, then run the workflow again")
	}
	if err != nil {
		return nil, nil, err
	}
	_ = file.Close()
	return nil, func(result *Result) {
		if result != nil {
			pending := marker + ".new"
			if encoded, err := json.Marshal(result); err == nil && os.WriteFile(pending, encoded, 0o600) == nil && os.Rename(pending, marker) == nil {
				return
			}
		}
		_ = os.Remove(marker)
	}, nil
}

// sweep deletes sessions unused since before, and notes and scratch as old, which
// only a process that died leaves.
func (store *store) sweep(before time.Time, busy func(tenant, id string) bool) {
	tenants, _ := os.ReadDir(filepath.Join(store.state, "sessions"))
	for _, tenant := range tenants {
		entries, _ := os.ReadDir(store.sessions(tenant.Name()))
		for _, entry := range entries {
			info, err := entry.Info()
			if err != nil || busy(tenant.Name(), entry.Name()) {
				continue
			}
			used := info.ModTime()
			if meta, err := os.Stat(filepath.Join(store.sessions(tenant.Name()), entry.Name(), "meta.json")); err == nil {
				used = meta.ModTime()
			}
			if used.Before(before) {
				_ = removeTree(filepath.Join(store.sessions(tenant.Name()), entry.Name()))
			}
		}
	}
	for _, leftovers := range []string{"runs/*/*", "threads/*/*", "tmp/*"} {
		found, _ := filepath.Glob(filepath.Join(store.state, leftovers))
		for _, path := range found {
			if info, err := os.Lstat(path); err == nil && info.ModTime().Before(before) {
				_ = removeTree(path)
			}
		}
	}
}

// purge deletes everything a tenant has. A shared workspace is the operator's
// own folder and stays.
func (store *store) purge(tenant string) error {
	directories := []string{store.sessions(tenant), filepath.Join(store.state, "runs", tenant), filepath.Join(store.state, "threads", tenant)}
	if !store.shared {
		directories = append(directories, store.tenantRoot(tenant))
	}
	var failed error
	for _, directory := range directories {
		failed = errors.Join(failed, removeTree(directory))
	}
	return failed
}

// removeTree deletes a directory an agent may have closed to its own user, or a
// tool of its: Go lets nobody write the modules it keeps in the home.
func removeTree(root string) error {
	if os.RemoveAll(root) == nil {
		return nil
	}
	_ = filepath.WalkDir(root, func(path string, entry fs.DirEntry, _ error) error {
		if entry != nil && entry.IsDir() {
			_ = os.Chmod(path, 0o700)
		}
		return nil
	})
	return os.RemoveAll(root)
}

// locks holds one place per name, given to one holder at a time.
type locks struct {
	mu   sync.Mutex
	held map[string]*lock
}

type lock struct {
	place   chan struct{}
	waiting int
}

// acquire waits for a name until ctx ends.
func (locks *locks) acquire(ctx context.Context, name string) (release func(), err error) {
	locks.mu.Lock()
	if locks.held == nil {
		locks.held = map[string]*lock{}
	}
	entry := locks.held[name]
	if entry == nil {
		entry = &lock{place: make(chan struct{}, 1)}
		locks.held[name] = entry
	}
	entry.waiting++
	locks.mu.Unlock()
	leave := func() {
		locks.mu.Lock()
		defer locks.mu.Unlock()
		if entry.waiting--; entry.waiting == 0 {
			delete(locks.held, name)
		}
	}
	select {
	case entry.place <- struct{}{}:
		return func() { <-entry.place; leave() }, nil
	case <-ctx.Done():
		leave()
		return nil, ctx.Err()
	}
}

const (
	maxSnapshotFiles = 200_000
	maxChangedFiles  = 500
)

// skippedDirectories hold what tools write by the thousand, and nobody asks a
// run about: a list of changes with them in it hides the ones that matter.
var skippedDirectories = map[string]bool{".git": true, "node_modules": true, ".venv": true, "__pycache__": true}

type fileState struct {
	size    int64
	mode    fs.FileMode
	changed time.Time
}

// gitRuns are the files of a repository's own directory that make the next git
// command in it run a program.
func gitRuns(directory string) []string {
	files := []string{filepath.Join(directory, "config")}
	hooks, _ := os.ReadDir(filepath.Join(directory, "hooks"))
	for _, hook := range hooks {
		if !strings.HasSuffix(hook.Name(), ".sample") {
			files = append(files, filepath.Join(directory, "hooks", hook.Name()))
		}
	}
	return files
}

func note(files map[string]fileState, root, path string) {
	info, err := os.Lstat(path)
	if err != nil || info.IsDir() {
		return
	}
	if relative, err := filepath.Rel(root, path); err == nil {
		files[filepath.ToSlash(relative)] = fileState{size: info.Size(), mode: info.Mode(), changed: changeTime(info)}
	}
}

// snapshot notes every file below root. Links are noted and never followed.
func snapshot(ctx context.Context, root string) (files map[string]fileState, complete bool) {
	files = map[string]fileState{}
	complete = true
	_ = filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if ctx.Err() != nil || len(files) >= maxSnapshotFiles {
			complete = false
			return fs.SkipAll
		}
		if err != nil {
			// A directory closed to this user holds files it does not say.
			complete = complete && errors.Is(err, fs.ErrNotExist)
			return nil
		}
		if entry.IsDir() {
			if path != root && skippedDirectories[entry.Name()] {
				if entry.Name() == ".git" {
					for _, file := range gitRuns(path) {
						note(files, root, file)
					}
				}
				return fs.SkipDir
			}
			return nil
		}
		note(files, root, path)
		return nil
	})
	return files, complete
}

// changes lists what differs between two snapshots, by path. A file missing from
// a snapshot that was cut short may only not have been reached.
func changes(before, after map[string]fileState, wholeBefore, wholeAfter bool) (changed []FileChange, truncated bool) {
	changed = []FileChange{}
	for path, state := range after {
		if old, existed := before[path]; !existed {
			if !wholeBefore {
				continue
			}
			changed = append(changed, FileChange{Path: path, Change: "added"})
		} else if old != state {
			changed = append(changed, FileChange{Path: path, Change: "modified"})
		}
	}
	for path := range before {
		if _, exists := after[path]; !exists && wholeAfter {
			changed = append(changed, FileChange{Path: path, Change: "deleted"})
		}
	}
	sort.Slice(changed, func(i, j int) bool { return changed[i].Path < changed[j].Path })
	if len(changed) > maxChangedFiles {
		return changed[:maxChangedFiles], true
	}
	return changed, false
}

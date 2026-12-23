package nodes

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/kilaslab/kilas-flow/internal/credentials"
	"github.com/kilaslab/kilas-flow/internal/engine"
)

// The Supabase node's OAuth2 sign-in. The credential holds a Supabase
// account's token, which goes to the Management API alone; the node reads the
// chosen project's key with it and calls that project with the key. Whoever
// edits the workflow chooses the project's reference and never a host, and a
// project of their own is not one the account can read a key of.

const (
	// supabaseKeyTTL is how long a project's key is used before it is read
	// again, so a key deleted in Supabase is not looked for on every item.
	supabaseKeyTTL = 5 * time.Minute
	// supabaseKeyRetryGap is how long a key that replaced a refused one stands
	// even if it is refused too, so a project that refuses every key does not
	// cost two Management API calls for each item of a run.
	supabaseKeyRetryGap = 30 * time.Second
	// supabaseKeyLimit bounds how many keys are kept.
	supabaseKeyLimit = 1000
	// supabaseKeyTimeout bounds one read of a key, which outlives the run that
	// began it when others wait for the same one.
	supabaseKeyTimeout = time.Minute
)

// supabaseKeyID says whose key an entry is. The login is a digest of what
// Connect stored, so a credential connected again, changed or refreshed never
// finds a key its earlier login read, and two tenants never share one.
type supabaseKeyID struct {
	tenant, credential, ref string
	login                   [sha256.Size]byte
}

type supabaseKeyEntry struct {
	key  string
	read time.Time
	// replacement marks a key read because another was refused.
	replacement bool
}

// supabaseKeyRead is a read in progress, so runs that need the same key at once
// wait for one.
type supabaseKeyRead struct {
	done chan struct{}
	key  string
	err  error
}

// supabaseKeys holds the projects' keys read lately, in memory only.
type supabaseKeys struct {
	now func() time.Time

	mu      sync.Mutex
	entries map[supabaseKeyID]supabaseKeyEntry
	reads   map[supabaseKeyID]*supabaseKeyRead
}

func newSupabaseKeys() *supabaseKeys {
	return &supabaseKeys{now: time.Now, entries: map[supabaseKeyID]supabaseKeyEntry{}, reads: map[supabaseKeyID]*supabaseKeyRead{}}
}

// get answers the key kept for id, or reads it. refused is a key the project
// answered 401 to, or "": it is dropped, and the answer is another key, or ""
// when it was itself read a moment ago to replace one.
func (keys *supabaseKeys) get(ctx context.Context, id supabaseKeyID, refused string, read func(context.Context) (string, error)) (string, error) {
	keys.mu.Lock()
	if entry, found := keys.entries[id]; found {
		age := keys.now().Sub(entry.read)
		switch {
		case age >= supabaseKeyTTL:
			delete(keys.entries, id)
		case refused == "" || entry.key != refused:
			keys.mu.Unlock()
			return entry.key, nil
		case entry.replacement && age < supabaseKeyRetryGap:
			keys.mu.Unlock()
			return "", nil
		default:
			delete(keys.entries, id)
		}
	}
	current, running := keys.reads[id]
	if !running {
		current = &supabaseKeyRead{done: make(chan struct{})}
		keys.reads[id] = current
		go keys.run(context.WithoutCancel(ctx), id, refused != "", current, read)
	}
	keys.mu.Unlock()
	select {
	case <-current.done:
		return current.key, current.err
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

// run reads a key for everyone waiting for it and keeps it. A failure is not
// kept: the next run asks again.
func (keys *supabaseKeys) run(ctx context.Context, id supabaseKeyID, replacement bool, current *supabaseKeyRead, read func(context.Context) (string, error)) {
	ctx, cancel := context.WithTimeout(ctx, supabaseKeyTimeout)
	defer cancel()
	key, err := read(ctx)
	keys.mu.Lock()
	defer keys.mu.Unlock()
	current.key, current.err = key, err
	delete(keys.reads, id)
	if err == nil {
		keys.makeRoom()
		keys.entries[id] = supabaseKeyEntry{key: key, read: keys.now(), replacement: replacement}
	}
	close(current.done)
}

// makeRoom drops the entries past their time, and the oldest one while there
// are too many. The caller holds the lock.
func (keys *supabaseKeys) makeRoom() {
	now := keys.now()
	for id, entry := range keys.entries {
		if now.Sub(entry.read) >= supabaseKeyTTL {
			delete(keys.entries, id)
		}
	}
	for len(keys.entries) >= supabaseKeyLimit {
		var (
			oldest supabaseKeyID
			since  time.Time
			found  bool
		)
		for id, entry := range keys.entries {
			if !found || entry.read.Before(since) {
				oldest, since, found = id, entry.read, true
			}
		}
		delete(keys.entries, oldest)
	}
}

// supabaseProjectLogin is the account and project one item's key is read from.
type supabaseProjectLogin struct {
	ref     string
	account engine.Credential
	id      supabaseKeyID
}

// connectAccount is connect for the OAuth2 sign-in: the attached account, the
// project, and the project's key and address.
func (call *supabaseCall) connectAccount() error {
	account, found, err := call.request.ResolveAttachedCredential(call.ctx, call.ir, SupabaseOAuthCredentialType)
	if err != nil {
		return err
	}
	if !found {
		return fmt.Errorf("node %q: no %s credential is attached to it; attach a Supabase account signed in with Connect", call.ir.Name, SupabaseOAuthCredentialType)
	}
	if err := account.CheckType(SupabaseOAuthCredentialType); err != nil {
		return fmt.Errorf("node %q: %w", call.ir.Name, err)
	}
	ref := strings.TrimSpace(textValue(call.ir.Parameters["projectRef"], ""))
	if ref == "" {
		return fmt.Errorf("node %q: projectRef: choose the Supabase project to work in", call.ir.Name)
	}
	host, err := credentials.SupabaseProjectURL(ref)
	if err != nil {
		return fmt.Errorf("node %q: projectRef: %w", call.ir.Name, err)
	}
	base, err := supabaseEndpoint(host, nil)
	if err != nil {
		return fmt.Errorf("node %q: projectRef: %w", call.ir.Name, err)
	}
	call.base = base
	call.project = &supabaseProjectLogin{ref: ref, account: account, id: supabaseKeyID{
		tenant:     call.request.Execution.TenantID,
		credential: call.ir.Credentials[SupabaseOAuthCredentialType],
		ref:        ref,
		login:      supabaseLogin(account),
	}}
	key, err := call.projectKey("")
	if err != nil {
		return err
	}
	call.useKey(host, key)
	return nil
}

// supabaseLogin is a digest of the login a credential holds, and of where it
// may be sent.
func supabaseLogin(account engine.Credential) [sha256.Size]byte {
	digest := sha256.New()
	fields := account.Fields
	for _, value := range append([]string{
		fields["clientId"], fields["clientSecret"], fields["access_token"], fields["refresh_token"],
	}, account.AllowedDomains...) {
		fmt.Fprintf(digest, "%d:%s", len(value), value)
	}
	var login [sha256.Size]byte
	digest.Sum(login[:0])
	return login
}

// projectKey is the project's key, kept or read; see supabaseKeys.get.
func (call *supabaseCall) projectKey(refused string) (string, error) {
	login := call.project
	record := credentials.Record{Name: login.account.Name, Type: login.account.Type, Fields: login.account.Fields, AllowedDomains: login.account.AllowedDomains}
	key, err := call.executor.keys.get(call.ctx, login.id, refused, func(ctx context.Context) (string, error) {
		return call.executor.management.ProjectKey(ctx, record, login.account.Fields, login.ref)
	})
	if err != nil {
		if ended := call.ctx.Err(); ended != nil && errors.Is(err, ended) {
			return "", fmt.Errorf("node %q: %w", call.ir.Name, err)
		}
		return "", fmt.Errorf("node %q: could not read the key of Supabase project %s: %w", call.ir.Name, login.ref, call.scrub(err))
	}
	return key, nil
}

// useKey signs with the project's key as a pasted one is: a supabaseApi
// credential of this call alone, whose host, and so its scope, is the project.
func (call *supabaseCall) useKey(host, key string) {
	call.key = key
	call.credential = engine.Credential{
		Name: call.project.account.Name, Type: SupabaseCredentialType,
		Fields: map[string]string{"host": host, "serviceRole": key},
	}
}

// renewKey replaces the key the project refused. It reports false when the
// refused one was already a replacement read a moment ago.
func (call *supabaseCall) renewKey() (bool, error) {
	key, err := call.projectKey(call.key)
	if err != nil || key == "" {
		return false, err
	}
	call.useKey(call.credential.Fields["host"], key)
	return true, nil
}

// redirectAdvice is what to check when a project's address answers with a
// redirect.
func (call *supabaseCall) redirectAdvice() string {
	if call.project != nil {
		return "Check the project's status in the Supabase dashboard"
	}
	return "Check that the credential's host is the project URL, such as https://<project>.supabase.co"
}

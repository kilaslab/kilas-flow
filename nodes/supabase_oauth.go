package nodes

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"strings"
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
	// cost a Management API call for each item of a run.
	supabaseKeyRetryGap = 30 * time.Second
	// supabaseProjectsTTL is how long an account's list of projects stands. A
	// reference may come from a webhook's caller, and one the account does not
	// know, or a paused project, is answered from the list. It is short, so a
	// project just created or restored works soon.
	supabaseProjectsTTL = 10 * time.Second
	// supabaseMemoLimit bounds how many keys, and how many lists, are held.
	supabaseMemoLimit = 1000
	// supabaseReadTimeout bounds one read, which outlives the run that began it
	// when others wait for the same one.
	supabaseReadTimeout = time.Minute
)

// supabaseLoginID says whose login an answer was read with. The digest is of
// what Connect stored, so a credential connected again, changed or refreshed
// never finds what its earlier login read, and two tenants never share
// anything.
type supabaseLoginID struct {
	tenant, credential string
	login              [sha256.Size]byte
}

type supabaseKeyID struct {
	supabaseLoginID
	ref string
}

type supabaseKey struct {
	text string
	// replacement marks a key read because another was refused.
	replacement bool
}

// supabaseKeys holds the accounts' projects and the projects' keys read lately.
type supabaseKeys struct {
	management *credentials.SupabaseManagement
	projects   *supabaseMemo[supabaseLoginID, []credentials.SupabaseProject]
	keys       *supabaseMemo[supabaseKeyID, supabaseKey]
}

func newSupabaseKeys(management *credentials.SupabaseManagement) *supabaseKeys {
	return &supabaseKeys{
		management: management,
		projects:   newSupabaseMemo[supabaseLoginID, []credentials.SupabaseProject](),
		keys:       newSupabaseMemo[supabaseKeyID, supabaseKey](),
	}
}

// get answers the key held for id, or reads it. refused is a key the project
// answered 401 to, or "": it is dropped, and the answer is another key, or ""
// when it was itself read a moment ago to replace one.
func (keys *supabaseKeys) get(ctx context.Context, id supabaseKeyID, refused string, account credentials.Record) (string, error) {
	if refused != "" {
		justRead := false
		keys.keys.drop(id, func(key supabaseKey, age time.Duration) bool {
			if key.text != refused {
				return false
			}
			justRead = key.replacement && age < supabaseKeyRetryGap
			return !justRead
		})
		if justRead {
			return "", nil
		}
	}
	key, err := keys.keys.get(ctx, id, func(ctx context.Context) (supabaseKey, time.Duration, error) {
		text, stands, err := keys.read(ctx, id, account)
		return supabaseKey{text: text, replacement: refused != ""}, stands, err
	})
	return key.text, err
}

// read asks the Management API for a project's key, and for the account's
// projects when their list is not held.
func (keys *supabaseKeys) read(ctx context.Context, id supabaseKeyID, account credentials.Record) (string, time.Duration, error) {
	projects, err := keys.projects.get(ctx, id.supabaseLoginID, func(ctx context.Context) ([]credentials.SupabaseProject, time.Duration, error) {
		projects, err := keys.management.Projects(ctx, account, account.Fields)
		if err != nil {
			return nil, supabaseRefusalStands(err), err
		}
		return projects, supabaseProjectsTTL, nil
	})
	if err != nil {
		// Held for the login, not once more for each reference asked for.
		return "", 0, err
	}
	project, err := credentials.FindSupabaseProject(projects, id.ref)
	if err != nil {
		// The list says so for as long as it stands. Holding this too would let
		// made-up references push the keys out.
		return "", 0, err
	}
	key, err := keys.management.ProjectKey(ctx, account, account.Fields, project)
	if err == nil {
		return key, supabaseKeyTTL, nil
	}
	stands := supabaseRefusalStands(err)
	if refusal := (*credentials.SupabaseRefusal)(nil); errors.As(err, &refusal) && refusal.Throttled {
		// The limit is the account's, so no other project is asked for either.
		keys.projects.put(id.supabaseLoginID, nil, err, stands)
	}
	return "", stands, err
}

// supabaseRefusalStands is how long a failed read is not repeated: none for one
// that asking again may well mend, such as a lost connection.
func supabaseRefusalStands(err error) time.Duration {
	if refusal := (*credentials.SupabaseRefusal)(nil); errors.As(err, &refusal) {
		return refusal.Wait
	}
	return 0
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
	call.project = &supabaseProjectLogin{ref: ref, account: account, id: supabaseKeyID{ref: ref, supabaseLoginID: supabaseLoginID{
		tenant:     call.request.Execution.TenantID,
		credential: call.ir.Credentials[SupabaseOAuthCredentialType],
		login:      supabaseLogin(account),
	}}}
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
	key, err := call.executor.keys.get(call.ctx, login.id, refused, record)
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

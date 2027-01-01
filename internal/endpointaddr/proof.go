package endpointaddr

import (
	"context"
	"errors"
	"fmt"
	"net"
	"slices"
	"strings"
	"sync"
	"time"

	"golang.org/x/sync/semaphore"
)

// A workspace proves that a host is its own with a DNS record, which only the
// host's owner can make.

// Proof is the DNS record that proves a host for one workspace.
type Proof struct {
	Name  string
	Value string
}

// proofLabel begins the name of every record.
const proofLabel = "_kilasflow."

// ProofOf is the record for a workspace, which its handle names.
func ProofOf(host, handle string) Proof {
	return Proof{Name: proofLabel + host, Value: "kilasflow=" + strings.ToLower(handle)}
}

// NeedsProof reports whether a workspace has to prove a host. exempt is the
// workspace that does not: the server's own where that is the operator's alone to
// speak for, or empty. Nor does a name under .localhost, which reaches nobody's
// machine but the caller's.
func NeedsProof(host, tenantID, exempt string) bool {
	return tenantID != exempt && !strings.HasSuffix(host, ".localhost")
}

// Resolver looks up TXT records. net.Resolver is one.
type Resolver interface {
	LookupTXT(ctx context.Context, name string) ([]string, error)
}

// lookupTimeout bounds one look at the DNS.
const lookupTimeout = 5 * time.Second

// Found looks the record up. A name without records is an answer, no; its error
// is a DNS that gives none.
func (proof Proof) Found(ctx context.Context, resolver Resolver) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, lookupTimeout)
	defer cancel()
	// The dot at the end keeps the resolver from trying the name under the
	// machine's own domains, which are not the workspace's.
	records, err := resolver.LookupTXT(ctx, proof.Name+".")
	var missing *net.DNSError
	switch {
	case errors.As(err, &missing) && missing.IsNotFound:
		return false, nil
	case err != nil:
		return false, fmt.Errorf("look up %s: %w", proof.Name, err)
	}
	return slices.ContainsFunc(records, func(record string) bool { return strings.TrimSpace(record) == proof.Value }), nil
}

// Lookups of the DNS that run side by side, in all and for one workspace: a slow
// DNS holds a request for lookupTimeout, and whoever asks for many names must not
// take every place.
const (
	lookupsAtOnce          = 32
	workspaceLookupsAtOnce = 4
)

// Limited is a resolver that looks up only so many names at once. A look-up
// waits for its turn within its own time limit.
type Limited struct {
	resolver Resolver
	places   *semaphore.Weighted

	mu         sync.Mutex
	workspaces map[string]*workspaceTurn
}

type workspaceTurn struct {
	places *semaphore.Weighted
	users  int
}

// Limit puts a limit on a resolver.
func Limit(resolver Resolver) *Limited {
	return &Limited{resolver: resolver, places: semaphore.NewWeighted(lookupsAtOnce), workspaces: map[string]*workspaceTurn{}}
}

// For is the resolver as one workspace uses it.
func (limited *Limited) For(tenantID string) Resolver {
	return workspaceResolver{limited: limited, tenantID: tenantID}
}

type workspaceResolver struct {
	limited  *Limited
	tenantID string
}

// LookupTXT waits for the workspace's place first, so that one with many
// look-ups waiting holds none of the places the others need.
func (workspace workspaceResolver) LookupTXT(ctx context.Context, name string) ([]string, error) {
	limited := workspace.limited
	turn := limited.enter(workspace.tenantID)
	defer limited.leave(workspace.tenantID)
	for _, places := range []*semaphore.Weighted{turn.places, limited.places} {
		if err := places.Acquire(ctx, 1); err != nil {
			return nil, fmt.Errorf("too many look-ups at once: %w", err)
		}
		defer places.Release(1)
	}
	return limited.resolver.LookupTXT(ctx, name)
}

func (limited *Limited) enter(tenantID string) *workspaceTurn {
	limited.mu.Lock()
	defer limited.mu.Unlock()
	turn := limited.workspaces[tenantID]
	if turn == nil {
		turn = &workspaceTurn{places: semaphore.NewWeighted(workspaceLookupsAtOnce)}
		limited.workspaces[tenantID] = turn
	}
	turn.users++
	return turn
}

func (limited *Limited) leave(tenantID string) {
	limited.mu.Lock()
	defer limited.mu.Unlock()
	if turn := limited.workspaces[tenantID]; turn != nil {
		if turn.users--; turn.users == 0 {
			delete(limited.workspaces, tenantID)
		}
	}
}

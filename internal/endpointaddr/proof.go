package endpointaddr

import (
	"context"
	"errors"
	"fmt"
	"net"
	"slices"
	"strings"
	"time"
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

package datastore

import (
	"errors"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/embed"
)

// GrantsName reports whether a confinement grants a data table addressed by
// its name.
//
// The grants are compared by ResolveByName, the rule a run resolves the name
// by, so a check and the run cannot disagree about which names are the same.
// The check lives here rather than on embed.Confinement because this package
// already depends on that one.
//
// A name two grants share is still granted. Each grant that matches would allow
// the name on its own, so allowing it widens nothing, and refusing it would
// refuse a name the owner's own published document used. Whether the name
// picks out one table is a different question — the run's — and it is asked
// against the tenant's live list, where a name two tables share is refused.
func GrantsName(confinement embed.Confinement, name string) bool {
	// A kind its host opened to the whole tenant grants every name: it is
	// resolved against the session tenant's own list, so it can only ever
	// find one of that tenant's tables.
	if confinement.TenantDatastores {
		return strings.TrimSpace(name) != ""
	}
	granted := make([]Datastore, 0, len(confinement.Datastores))
	for _, ref := range confinement.Datastores {
		// A grant by id carries no name, and an empty name matches nothing.
		granted = append(granted, Datastore{ID: ref.ID, Name: ref.Name})
	}
	_, err := ResolveByName(granted, name)
	return err == nil || errors.Is(err, ErrAmbiguousName)
}

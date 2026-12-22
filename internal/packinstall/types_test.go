package packinstall

import (
	"testing"

	"github.com/kilaslab/kilas-flow/internal/credentials"
)

// copyOfTypes is the credential types a server starts with, in a registry of
// its own.
func copyOfTypes(t *testing.T) *credentials.Registry {
	t.Helper()
	types := credentials.NewRegistry()
	for _, credentialType := range credentials.Default().List() {
		if err := types.Register(credentialType); err != nil {
			t.Fatal(err)
		}
	}

	return types
}

package credentials_test

import (
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/credentials"
)

// Every shipped credential type whose default scope is read from one of its
// own fields (DefaultDomainsFrom) keeps its stored secrets where they were
// saved for: an update that points that field at another server, leaving the
// secrets as the form sends them (the placeholder), is refused on every stored
// secret. The table in TestRequireSecretsOnNewTarget walks a few types by
// hand; this one walks the registry, so a type added later is held to the same
// rule without anyone remembering to list it.
func TestEveryTypeScopedByAFieldRefusesMovingItsSecrets(t *testing.T) {
	t.Parallel()
	checked := 0
	for _, credentialType := range credentials.Default().List() {
		key := credentialType.DefaultDomainsFrom
		if key == "" || len(credentialType.Secrets) == 0 {
			continue
		}
		if isSecret(credentialType, key) {
			t.Errorf("%s: DefaultDomainsFrom %q is a secret field; its scope would follow a value nobody can read back", credentialType.ID, key)
			continue
		}
		checked++
		t.Run(credentialType.ID, func(t *testing.T) {
			t.Parallel()
			stored := credentialType.WithDefaults(map[string]string{})
			stored[key] = scopeValue(credentialType, "stored")
			sent := map[string]string{key: scopeValue(credentialType, "attacker")}
			for _, secret := range credentialType.Secrets {
				stored[secret] = "stored-secret-" + secret
				sent[secret] = credentials.RedactedValue
			}
			merged := map[string]string{}
			for field, value := range stored {
				merged[field] = value
			}
			merged[key] = sent[key]

			err := credentials.RequireSecretsOnNewTarget(
				credentials.Record{Type: credentialType.ID, Fields: stored},
				credentials.Record{Type: credentialType.ID, Fields: merged},
				sent,
			)
			got := refusedFields(t, err)
			want := fieldPaths(credentialType.Secrets...)
			if strings.Join(got, ",") != strings.Join(want, ",") {
				t.Fatalf("moving %s from %q to %q with the secrets kept: refused %v, want every stored secret %v (err: %v)",
					key, stored[key], merged[key], got, want, err)
			}

			// The same move with every secret typed again is accepted.
			for _, secret := range credentialType.Secrets {
				sent[secret] = "typed-again-" + secret
				merged[secret] = sent[secret]
			}
			if err := credentials.RequireSecretsOnNewTarget(
				credentials.Record{Type: credentialType.ID, Fields: stored},
				credentials.Record{Type: credentialType.ID, Fields: merged},
				sent,
			); err != nil {
				t.Fatalf("moving %s with every secret typed again: %v", key, err)
			}
		})
	}
	if checked == 0 {
		t.Fatal("no shipped type reads its scope from a field; the walk checked nothing")
	}
}

func isSecret(credentialType credentials.Type, key string) bool {
	for _, secret := range credentialType.Secrets {
		if secret == key {
			return true
		}
	}
	return false
}

// scopeValue is a value of the type's scope field naming the server `label`:
// a bare label for a type whose field holds one subdomain under a fixed
// suffix (Zendesk's), a host for `host`/`server`-style fields, else a URL.
func scopeValue(credentialType credentials.Type, label string) string {
	if credentialType.DefaultDomainsSuffix != "" {
		return label
	}
	stored := credentialType.WithDefaults(map[string]string{})[credentialType.DefaultDomainsFrom]
	if stored != "" && !strings.Contains(stored, "://") {
		return label + ".example.test"
	}
	return "https://" + label + ".example.test/v1"
}

package api_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/api"
	"github.com/kilaslab/kilas-flow/internal/credentials"
	"github.com/kilaslab/kilas-flow/internal/embed"
	"github.com/kilaslab/kilas-flow/internal/loadoptions"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/nodepack"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
)

// packCredential is one tenant's credential of the pack's type.
type packCredential struct{ tenant string }

func (own packCredential) Resolve(_ context.Context, id string) (credentials.Record, map[string]string, error) {
	if id != "credential_of_"+own.tenant {
		return credentials.Record{}, nil, errors.New("no such credential")
	}
	return credentials.Record{Type: "httpHeaderAuth", Name: "Shop"}, map[string]string{"name": "X-Shop-Key", "value": "key-of-" + own.tenant}, nil
}

// TestAPacksRowLoadsItsListAsItsParametersDo: the list of a field inside a
// pack's rows comes from the service the way a parameter's does. It is signed
// with a credential of the caller's own tenant, and an embed session asks for
// its own workflow or for none.
func TestAPacksRowLoadsItsListAsItsParametersDo(t *testing.T) {
	var asked []string
	shop := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.URL.Path+" "+r.Header.Get("X-Shop-Key"))
		_, _ = w.Write([]byte(`{"data": [{"sku": "KOPI-250", "name": "Coffee 250 g"}, {"sku": "TEH", "name": "Tea"}]}`))
	}))
	defer shop.Close()

	pack, err := nodepack.Decode([]byte(`{
		"type": "pack.shop", "version": 1, "displayName": "Shop", "category": "Apps", "credentialType": "httpHeaderAuth",
		"requestDefaults": {"baseUrl": "` + shop.URL + `"},
		"resources": [{"name": "order", "operations": [{"name": "create", "method": "POST", "url": "/orders",
			"sends": [{"from": "items", "type": "body", "property": "items", "value": "{{ $value.rows }}"}]}]}],
		"parameters": [{"key": "items", "label": "Items", "kind": "fixedCollection", "typeOptions": {"multipleValues": true},
			"groups": [{"key": "rows", "label": "Item", "fields": [
				{"key": "product", "label": "Product", "kind": "options", "required": true, "loadOptions": {
					"source": "http", "endpoint": "` + shop.URL + `/products", "credentialType": "httpHeaderAuth",
					"itemsPath": "data", "valueField": "sku", "labelTemplate": "{{ name }}"}},
				{"key": "quantity", "label": "Quantity", "kind": "number", "default": 1}
			]}]}]
	}`))
	if err != nil {
		t.Fatalf("Decode() error = %v", err)
	}
	definition, _, err := nodepack.Load(pack)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	registry := node.NewRegistry()
	if err := registry.Register(definition); err != nil {
		t.Fatalf("Register() error = %v", err)
	}
	issuer := embedIssuer(t)
	handler := newTestServer(t, api.Deps{
		DB: stubPinger{}, NodeRegistry: registry, EmbedIssuer: issuer,
		// No cache, so that every request below is seen or refused itself.
		OptionLoader: loadoptions.NewResolver(safehttp.Policy{
			MaxResponseBytes: 1 << 20, Timeout: 5 * time.Second, AllowPrivateNetworks: true,
		}, 0),
		CredentialResolverFor: func(tenant repository.TenantScope) loadoptions.CredentialResolver {
			return packCredential{tenant: tenant.ID}
		},
	})
	const path = "/api/v1/node-types/pack.shop/load-options"
	own := "credential_of_" + repository.DefaultTenantID

	list := requestJSON[loadedOptions](t, handler, http.MethodPost, path, map[string]any{"property": "product", "credentialId": own}, http.StatusOK)
	if len(list.Options) != 2 || list.Options[0].Value != "KOPI-250" || list.Options[0].Label != "Coffee 250 g" {
		t.Errorf("options = %+v, want the shop's products", list.Options)
	}
	if want := "/products key-of-" + repository.DefaultTenantID; len(asked) != 1 || asked[0] != want {
		t.Errorf("the shop was asked %q, want %q", asked, want)
	}

	asked = nil
	theirs := requestJSON[loadedOptions](t, handler, http.MethodPost, path, map[string]any{"property": "product", "credentialId": "credential_of_tenant-b"}, http.StatusOK)
	if len(theirs.Options) != 0 || len(asked) != 0 {
		t.Errorf("another tenant's credential listed %+v and asked %q", theirs.Options, asked)
	}

	_, token, err := issuer.Issue(embed.Request{
		TenantID: repository.DefaultTenantID, WorkflowID: "wf_own", Scopes: []embed.Scope{embed.ScopeRead, embed.ScopeWrite}, Origin: hostOrigin,
	})
	if err != nil {
		t.Fatalf("Issue() error = %v", err)
	}
	refused := embedRequest(t, handler, token, http.MethodPost, path, map[string]any{"property": "product", "workflowId": "wf_other", "credentialId": own})
	if refused.Code != http.StatusForbidden || !strings.Contains(refused.Body.String(), "wf_own") || len(asked) != 0 {
		t.Errorf("another workflow: status = %d, body = %s, asked = %q, want a 403 and no request", refused.Code, refused.Body, asked)
	} // Its own workflow is served, but not with a credential its workflow does
	// not use, even one of its tenant.
	served := embedRequest(t, handler, token, http.MethodPost, path, map[string]any{"property": "product", "workflowId": "wf_own"})
	if served.Code != http.StatusOK || !strings.Contains(served.Body.String(), "attach a credential") || len(asked) != 0 {
		t.Errorf("its own workflow: status = %d, body = %s, asked = %q, want an answer that asks for a credential", served.Code, served.Body, asked)
	}
	unbound := embedRequest(t, handler, token, http.MethodPost, path, map[string]any{"property": "product", "credentialId": own})
	if unbound.Code != http.StatusForbidden || len(asked) != 0 {
		t.Errorf("a credential its workflow does not use: status = %d, body = %s, asked = %q, want a 403 and no request", unbound.Code, unbound.Body, asked)
	}
}

package loadoptions_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/credentials"
	"github.com/kilaslab/kilas-flow/internal/loadoptions"
	"github.com/kilaslab/kilas-flow/internal/property"
)

// airtableMetaStub answers Airtable's metadata API for one base.
type airtableMetaStub struct {
	server *httptest.Server
	mu     sync.Mutex
	paths  []string
	auth   string
	status int
}

func newAirtableMetaStub(t *testing.T) *airtableMetaStub {
	t.Helper()
	stub := &airtableMetaStub{}
	stub.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		stub.mu.Lock()
		stub.paths = append(stub.paths, r.URL.Path+"?"+r.URL.RawQuery)
		stub.auth = r.Header.Get("Authorization")
		status := stub.status
		stub.mu.Unlock()
		if status != 0 {
			w.WriteHeader(status)
			_, _ = w.Write([]byte(`{"error":{"type":"INVALID_PERMISSIONS_OR_MODEL_NOT_FOUND","message":"SECRET-DETAIL"}}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/v0/meta/bases" && r.URL.Query().Get("offset") == "":
			_, _ = w.Write([]byte(`{"bases":[{"id":"appAAAAAAAAAAAAAA","name":"Sales"}],"offset":"page2"}`))
		case r.URL.Path == "/v0/meta/bases":
			_, _ = w.Write([]byte(`{"bases":[{"id":"appBBBBBBBBBBBBBB","name":"Hiring"}]}`))
		case r.URL.Path == "/v0/meta/bases/appAAAAAAAAAAAAAA/tables":
			_, _ = w.Write([]byte(`{"tables":[{"id":"tblCCCCCCCCCCCCCC","name":"Leads","fields":[
				{"id":"fld1","name":"Name","type":"singleLineText"},
				{"id":"fld2","name":"Deal size","type":"currency"},
				{"id":"fld3","name":"Won","type":"checkbox"},
				{"id":"fld4","name":"Tags","type":"multipleSelects"},
				{"id":"fld5","name":"Score","type":"formula"},
				{"id":"fld6","name":"Created","type":"createdTime"}]}]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(stub.server.Close)
	t.Cleanup(loadoptions.SetAirtableMetaBaseForTest(stub.server.URL + "/v0/meta"))
	return stub
}

func airtableResolver(t *testing.T, stub *airtableMetaStub) *loadoptions.Resolver {
	t.Helper()
	resolver := loadoptions.NewResolver(grantedPolicy(t, stub.server.URL), time.Minute)
	if err := loadoptions.RegisterAirtable(resolver); err != nil {
		t.Fatalf("RegisterAirtable() error = %v", err)
	}
	return resolver
}

func airtableCredential() *fakeCredentials {
	return &fakeCredentials{
		id:     "cred_airtable",
		record: credentials.Record{ID: "cred_airtable", Name: "Airtable", Type: "airtableTokenApi", AllowedDomains: []string{"127.0.0.1"}},
		fields: map[string]string{"accessToken": "pat.test"},
	}
}

func TestAirtableLoadersAreRegisteredOnce(t *testing.T) {
	t.Parallel()
	resolver := loadoptions.NewResolver(grantedPolicy(t, "http://127.0.0.1:1"), time.Minute)
	if err := loadoptions.RegisterAirtable(resolver); err != nil {
		t.Fatalf("RegisterAirtable() error = %v", err)
	}
	if err := loadoptions.RegisterAirtable(resolver); err == nil {
		t.Error("registering twice succeeded")
	}
	if err := loadoptions.RegisterAirtable(nil); err == nil {
		t.Error("RegisterAirtable(nil) succeeded")
	}
}

func TestAirtableBasesFollowTheOffsetWithTheToken(t *testing.T) {
	stub := newAirtableMetaStub(t)
	result, err := airtableResolver(t, stub).Load(context.Background(),
		internalLoader(loadoptions.AirtableBasesLoader, "airtableTokenApi"), loadoptions.Scope{TenantID: "t1"}, "cred_airtable", airtableCredential())
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if len(result.Options) != 2 || result.Options[0].Value != "appAAAAAAAAAAAAAA" || result.Options[1].Label != "Hiring" {
		t.Fatalf("options = %#v, want both pages of bases", result.Options)
	}
	if stub.auth != "Bearer pat.test" {
		t.Errorf("Authorization = %q, want the token", stub.auth)
	}
	if len(stub.paths) != 2 || !strings.Contains(stub.paths[1], "offset=page2") {
		t.Errorf("paths = %v, want the second page asked for by offset", stub.paths)
	}
}

func TestAirtableTablesAndColumnsReadTheBaseSchema(t *testing.T) {
	stub := newAirtableMetaStub(t)
	resolver := airtableResolver(t, stub)
	scope := func(base, table, operation string) loadoptions.Scope {
		return loadoptions.Scope{TenantID: "t1", Dependencies: map[string]string{"base": base, "table": table, "operation": operation}}
	}
	tables, err := resolver.Load(context.Background(), internalLoader(loadoptions.AirtableTablesLoader, "airtableTokenApi", "base"),
		scope("https://airtable.com/appAAAAAAAAAAAAAA/tblCCCCCCCCCCCCCC", "", ""), "cred_airtable", airtableCredential())
	if err != nil || len(tables.Options) != 1 || tables.Options[0].Value != "tblCCCCCCCCCCCCCC" || tables.Options[0].Label != "Leads" {
		t.Fatalf("tables = %#v, %v, want Leads by ID, with the base read from a link", tables, err)
	}
	if _, err := resolver.Load(context.Background(), internalLoader(loadoptions.AirtableTablesLoader, "airtableTokenApi", "base"),
		scope("../meta", "", ""), "cred_airtable", airtableCredential()); err == nil {
		t.Error("a base that is a path was accepted")
	}

	loader := property.OptionsLoader{Source: property.LoaderInternal, Name: loadoptions.AirtableColumnsLoader,
		CredentialType: "airtableTokenApi", DependsOn: []string{"base", "table", "operation"}}
	for _, table := range []string{"tblCCCCCCCCCCCCCC", "Leads"} {
		schema, err := resolver.LoadSchema(context.Background(), loader, scope("appAAAAAAAAAAAAAA", table, "update"), "cred_airtable", airtableCredential())
		if err != nil {
			t.Fatalf("LoadSchema(%q) error = %v", table, err)
		}
		got := map[string]property.MapperField{}
		for _, field := range schema.Fields {
			got[field.ID] = field
		}
		if id := got["id"]; !id.CanBeUsedToMatch || !id.DefaultMatch || schema.Fields[0].ID != "id" {
			t.Errorf("update schema = %#v, want id first, matched on by default", schema.Fields)
		}
		for name, want := range map[string]string{"Name": "string", "Deal size": "number", "Won": "boolean", "Tags": "array", "Created": "dateTime"} {
			if got[name].Type != want {
				t.Errorf("%s has type %q, want %q", name, got[name].Type, want)
			}
		}
		if !got["Score"].ReadOnly || !got["Created"].ReadOnly || got["Name"].ReadOnly {
			t.Errorf("computed fields are not read-only: %#v", schema.Fields)
		}
	}
	create, err := resolver.LoadSchema(context.Background(), loader, scope("appAAAAAAAAAAAAAA", "Leads", "create"), "cred_airtable", airtableCredential())
	if err != nil || create.Fields[0].ID == "id" {
		t.Errorf("create schema = %#v, %v, want no id column", create.Fields, err)
	}
	missing, err := resolver.LoadSchema(context.Background(), loader, scope("appAAAAAAAAAAAAAA", "Nope", "create"), "cred_airtable", airtableCredential())
	if err != nil || len(missing.Fields) != 0 || missing.Reason == "" {
		t.Errorf("unknown table = %#v, %v, want a reason", missing, err)
	}
	fields, err := resolver.Load(context.Background(), internalLoader(loadoptions.AirtableFieldsLoader, "airtableTokenApi", "base", "table"),
		scope("appAAAAAAAAAAAAAA", "Leads", ""), "cred_airtable", airtableCredential())
	if err != nil || len(fields.Options) != 6 || fields.Options[1].Value != "Deal size" {
		t.Errorf("fields = %#v, %v, want each field by name", fields, err)
	}
}

func TestAirtableLoadersExplainAMissingScope(t *testing.T) {
	stub := newAirtableMetaStub(t)
	stub.status = http.StatusForbidden
	result, err := airtableResolver(t, stub).Load(context.Background(),
		internalLoader(loadoptions.AirtableBasesLoader, "airtableTokenApi"), loadoptions.Scope{TenantID: "t1"}, "cred_airtable", airtableCredential())
	if err != nil || len(result.Options) != 0 || !strings.Contains(result.Reason, "schema.bases:read") {
		t.Fatalf("result = %#v, %v, want the scope named", result, err)
	}
	if strings.Contains(result.Reason, "SECRET-DETAIL") {
		t.Error("the reason echoes Airtable's answer")
	}
}

package embed

import (
	"encoding/base64"
	"strings"
	"testing"
	"time"
)

// A workspace session (FEAT-7t0xks) names a host metadata folder instead of a
// workflow or a datastore. These tests pin what the token may carry; what the
// session may do with it is the gate's and the handlers' (internal/api).

func workspaceRequest(scopes ...Scope) Request {
	if len(scopes) == 0 {
		scopes = []Scope{ScopeRead, ScopeWrite}
	}
	return Request{
		TenantID: "tenant-a", Workspace: &Workspace{Key: "acme:folder", Value: "customer 42"},
		Scopes: scopes, Origin: "https://host.example",
	}
}

func TestAWorkspaceSessionRoundTripsItsFolder(t *testing.T) {
	issuer := confinementIssuer(t)
	request := workspaceRequest()
	minted, token, err := issuer.Issue(request)
	if err != nil {
		t.Fatalf("Issue() error = %v", err)
	}
	// The request's folder is copied, so a caller reusing its struct cannot
	// change a session after the mint.
	request.Workspace.Value = "customer 43"
	if minted.Workspace == nil || minted.Workspace.Value != "customer 42" {
		t.Fatalf("minted workspace = %+v, want the folder as requested", minted.Workspace)
	}
	session, err := issuer.Verify(token)
	if err != nil {
		t.Fatalf("Verify() error = %v", err)
	}
	if session.Workspace == nil || *session.Workspace != (Workspace{Key: "acme:folder", Value: "customer 42"}) {
		t.Fatalf("verified workspace = %+v, want acme:folder=customer 42", session.Workspace)
	}
	if session.WorkflowID != "" || session.DatastoreID != "" {
		t.Errorf("a workspace session names workflow %q and datastore %q, want neither", session.WorkflowID, session.DatastoreID)
	}
	// It confines nothing in by itself: the strict reading, like a blank
	// workflow's session, and no self-reference since there is no self.
	if !session.Confinement.Empty() {
		t.Errorf("confinement = %+v, want empty", session.Confinement)
	}
	if !strings.Contains(decodePayload(t, token), `"wsp":{"k":"acme:folder","v":"customer 42"}`) {
		t.Errorf("token payload %s does not carry the folder under wsp", decodePayload(t, token))
	}
}

func TestATokenWithoutAWorkspaceStillVerifiesAsAWorkflowSession(t *testing.T) {
	issuer := confinementIssuer(t)
	_, token, err := issuer.Issue(Request{
		TenantID: "tenant-a", WorkflowID: "wf_1", Scopes: []Scope{ScopeRead}, Origin: "https://host.example",
	})
	if err != nil {
		t.Fatalf("Issue() error = %v", err)
	}
	if payload := decodePayload(t, token); strings.Contains(payload, "wsp") {
		t.Errorf("a workflow session's payload %s carries a workspace field", payload)
	}
	session, err := issuer.Verify(token)
	if err != nil || session.Workspace != nil || session.WorkflowID != "wf_1" {
		t.Fatalf("Verify() = %+v, %v; want the workflow session unchanged", session, err)
	}
}

func TestAWorkspaceSessionNamesExactlyOneSubject(t *testing.T) {
	issuer := confinementIssuer(t)
	folder := &Workspace{Key: "folder", Value: "sales"}
	for _, test := range []struct {
		name    string
		request Request
	}{
		{"with a workflow", Request{WorkflowID: "wf_1", Workspace: folder}},
		{"with a datastore", Request{DatastoreID: "ds_1", Workspace: folder}},
		{"with none", Request{}},
	} {
		test.request.TenantID, test.request.Origin = "tenant-a", "https://host.example"
		test.request.Scopes = []Scope{ScopeRead}
		if _, _, err := issuer.Issue(test.request); err == nil {
			t.Errorf("%s: Issue() minted a session", test.name)
		}
	}
}

func TestAWorkspaceFolderIsValidatedLikeHostMetadata(t *testing.T) {
	issuer := confinementIssuer(t)
	for _, folder := range []Workspace{
		{Key: "", Value: "sales"},
		{Key: "bad key", Value: "sales"},
		{Key: "a=b", Value: "sales"},
		{Key: strings.Repeat("k", 65), Value: "sales"},
		{Key: "folder", Value: ""},
		{Key: "folder", Value: strings.Repeat("v", 513)},
		{Key: "folder", Value: "\xff"},
	} {
		request := workspaceRequest()
		request.Workspace = &folder
		if _, _, err := issuer.Issue(request); err == nil {
			t.Errorf("Issue() minted a session for folder %q=%q", folder.Key, folder.Value)
		}
	}
	// The limits are metadata's own: the longest key and value still mint.
	request := workspaceRequest()
	request.Workspace = &Workspace{Key: strings.Repeat("k", 64), Value: strings.Repeat("v", 512)}
	if _, _, err := issuer.Issue(request); err != nil {
		t.Errorf("Issue() refused a folder at the limits: %v", err)
	}
}

func TestAWorkspaceSessionCarriesReadAndWriteOnly(t *testing.T) {
	issuer := confinementIssuer(t)
	for _, scope := range []Scope{ScopeRun, ScopePublish, ScopeActivate, ScopeDatastoreRead, ScopeDatastoreWrite} {
		_, _, err := issuer.Issue(workspaceRequest(ScopeRead, scope))
		if err == nil || !strings.Contains(err.Error(), "workspace session") {
			t.Errorf("Issue() with %s = %v, want a refusal naming the workspace session", scope, err)
		}
	}
	for _, scopes := range [][]Scope{{ScopeRead}, {ScopeWrite}, {ScopeRead, ScopeWrite}} {
		if _, _, err := issuer.Issue(workspaceRequest(scopes...)); err != nil {
			t.Errorf("Issue() with %v = %v, want it minted", scopes, err)
		}
	}
}

// A payload is signed before it is trusted, but a signed payload that breaks
// the subject rule — a future or buggy minter — is still refused rather than
// read with one of its subjects silently winning.
func TestVerifyRefusesAWorkspacePayloadWithAnotherSubjectOrNoKey(t *testing.T) {
	issuer := confinementIssuer(t)
	now := time.Now().UTC()
	for name, session := range map[string]Session{
		"workspace and workflow":  {WorkflowID: "wf_1", Workspace: &Workspace{Key: "folder", Value: "sales"}},
		"workspace and datastore": {DatastoreID: "ds_1", Workspace: &Workspace{Key: "folder", Value: "sales"}},
		"workspace without a key": {Workspace: &Workspace{Value: "sales"}},
	} {
		session.ID, session.TenantID, session.Origin = "es_1", "tenant-a", "https://host.example"
		session.Scopes = []Scope{ScopeRead}
		session.IssuedAt, session.ExpiresAt = now, now.Add(time.Minute)
		token, err := issuer.sign(session)
		if err != nil {
			t.Fatalf("%s: sign() error = %v", name, err)
		}
		if _, err := issuer.Verify(token); err == nil {
			t.Errorf("%s: Verify() accepted the token", name)
		}
	}
}

func TestAWorkspaceContainsOnlyItsExactPair(t *testing.T) {
	folder := Workspace{Key: "folder", Value: "sales"}
	for _, test := range []struct {
		metadata map[string]string
		want     bool
	}{
		{map[string]string{"folder": "sales", "other": "x"}, true},
		{map[string]string{"folder": "Sales"}, false},
		{map[string]string{"folder": "sales "}, false},
		{map[string]string{"Folder": "sales"}, false},
		{map[string]string{"other": "sales"}, false},
		{nil, false},
	} {
		if got := folder.Contains(test.metadata); got != test.want {
			t.Errorf("Contains(%v) = %t, want %t", test.metadata, got, test.want)
		}
	}
}

// decodePayload is a token's JSON payload, for asserting what it carries.
func decodePayload(t *testing.T, token string) string {
	t.Helper()
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		t.Fatalf("token %q has %d parts", token, len(parts))
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		t.Fatalf("decode payload: %v", err)
	}
	return string(payload)
}

package embed

import (
	"reflect"
	"testing"
)

// A node-type list restricts rather than grants, so its absence is the whole
// catalogue: a token minted before the field existed must keep every node.
func TestNoNodeTypeListAllowsEveryType(t *testing.T) {
	confinement := Confinement{}
	if confinement.RestrictsNodeTypes() {
		t.Fatal("an empty confinement restricts node types")
	}
	for _, nodeType := range []string{"kilasflow.code", "kilasflow.httpRequest", "@acme/crm.lead"} {
		if !confinement.AllowsNodeType(nodeType) {
			t.Errorf("AllowsNodeType(%q) = false with no list", nodeType)
		}
	}
}

func TestANodeTypeListMatchesExactTypesAndPrefixes(t *testing.T) {
	confinement := Confinement{NodeTypes: []string{"kilasflow.set", "@acme/*"}}
	cases := map[string]bool{
		"kilasflow.set":         true,
		"kilasflow.setX":        false,
		"kilasflow.code":        false,
		"@acme/crm.lead":        true,
		"@acme":                 false,
		"@acmeevil/crm.lead":    false,
		"":                      false,
		"  ":                    false,
		"kilasflow.httpRequest": false,
	}
	for nodeType, want := range cases {
		if got := confinement.AllowsNodeType(nodeType); got != want {
			t.Errorf("AllowsNodeType(%q) = %v, want %v", nodeType, got, want)
		}
	}
	if !(Confinement{NodeTypes: []string{"*"}}).AllowsNodeType("kilasflow.code") {
		t.Error(`"*" does not allow every type`)
	}
}

func TestNodeTypePatternsAreValidated(t *testing.T) {
	for _, pattern := range []string{"kilasflow.set", "kilasflow.*", "@acme/crm-lead_v2", "*"} {
		if !ValidNodeTypePattern(pattern) {
			t.Errorf("ValidNodeTypePattern(%q) = false, want true", pattern)
		}
	}
	for _, pattern := range []string{"", "kilas*flow", "kilasflow.**", "kilasflow set", "a?b", "<script>", string(make([]byte, 129))} {
		if ValidNodeTypePattern(pattern) {
			t.Errorf("ValidNodeTypePattern(%q) = true, want false", pattern)
		}
	}
}

// The union only widens: a side without a list is the whole catalogue, so the
// union is too, and two lists allow what either allows.
func TestTheUnionOfNodeTypeListsOnlyWidens(t *testing.T) {
	listed := Confinement{NodeTypes: []string{"kilasflow.set"}}
	if got := listed.Union(Confinement{}); got.RestrictsNodeTypes() {
		t.Errorf("union with an unrestricted side = %v, want no list", got.NodeTypes)
	}
	got := listed.Union(Confinement{NodeTypes: []string{"kilasflow.if"}})
	if !got.AllowsNodeType("kilasflow.set") || !got.AllowsNodeType("kilasflow.if") || got.AllowsNodeType("kilasflow.code") {
		t.Errorf("union of two lists = %v", got.NodeTypes)
	}
}

func TestANodeTypeListIsNormalisedAndCarriedInTheToken(t *testing.T) {
	issuer := confinementIssuer(t)
	_, token, err := issuer.Issue(Request{
		TenantID: "standalone", WorkflowID: "wf_1",
		Scopes: []Scope{ScopeWrite}, Origin: "https://host.example",
		Confinement: Confinement{NodeTypes: []string{" kilasflow.set ", "kilasflow.*", "kilasflow.set", ""}},
	})
	if err != nil {
		t.Fatalf("Issue() error = %v", err)
	}
	session, err := issuer.Verify(token)
	if err != nil {
		t.Fatalf("Verify() error = %v", err)
	}
	if want := []string{"kilasflow.*", "kilasflow.set"}; !reflect.DeepEqual(session.Confinement.NodeTypes, want) {
		t.Fatalf("token node types = %v, want %v", session.Confinement.NodeTypes, want)
	}
}

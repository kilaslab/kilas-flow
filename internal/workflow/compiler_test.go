package workflow_test

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// stubCatalog is a catalogue of exactly the definitions a test declares.
//
// The compiler's own tests live here rather than in the node package so that a
// compiler rule can be stated without a real node happening to exercise it —
// and so that changing a real node cannot quietly change what a compiler test
// proves.
type stubCatalog struct {
	definitions map[string]workflow.NodeDefinition
}

func (catalog stubCatalog) Lookup(nodeType string, version workflow.TypeVersion) (workflow.NodeDefinition, bool) {
	definition, found := catalog.definitions[nodeType]
	if !found {
		return workflow.NodeDefinition{}, false
	}
	definition.Version = version
	return definition, true
}

func (catalog stubCatalog) HasType(nodeType string) bool {
	_, found := catalog.definitions[nodeType]
	return found
}

// A node whose whole request is built from a credential must not compile
// without one.
//
// Before this, such a node activated and failed at its first outbound call with
// an error about a URL — because the base URL template resolved to nothing —
// which named a symptom rather than the cause. The database nodes had the check
// hand-written in their own Validate; a generated pack has no Validate and
// cannot have one, which is the point of a pack being data.
func TestCompileRequiresADeclaredCredential(t *testing.T) {
	t.Parallel()

	catalog := stubCatalog{definitions: map[string]workflow.NodeDefinition{
		"test.trigger": {
			Type: "test.trigger", Version: workflow.V(1),
			Outputs: []workflow.Port{{Name: "main", Kind: workflow.ConnectionMain}},
		},
		"test.needsCredential": {
			Type: "test.needsCredential", Version: workflow.V(1),
			Inputs:              []workflow.Port{{Name: "main", Kind: workflow.ConnectionMain}},
			Outputs:             []workflow.Port{{Name: "main", Kind: workflow.ConnectionMain}},
			RequiredCredentials: []string{"someApi"},
		},
		"test.optionalCredential": {
			Type: "test.optionalCredential", Version: workflow.V(1),
			Inputs:  []workflow.Port{{Name: "main", Kind: workflow.ConnectionMain}},
			Outputs: []workflow.Port{{Name: "main", Kind: workflow.ConnectionMain}},
		},
	}}

	document := func(nodeType string, credentials map[string]string) workflow.Document {
		return workflow.Document{
			SchemaVersion: workflow.CurrentSchemaVersion,
			ID:            "wf_credential", Name: "Needs a credential",
			Nodes: []workflow.Node{
				{ID: "trigger", Name: "Trigger", Type: "test.trigger", TypeVersion: workflow.V(1)},
				{ID: "node", Name: "Node", Type: nodeType, TypeVersion: workflow.V(1), Credentials: credentials},
			},
			Connections: []workflow.Connection{{
				ID: "c1", Kind: workflow.ConnectionMain,
				Source: workflow.Endpoint{NodeID: "trigger", Port: "main"},
				Target: workflow.Endpoint{NodeID: "node", Port: "main"},
			}},
			Settings: map[string]any{},
		}
	}

	_, err := workflow.Compile(document("test.needsCredential", nil), catalog)
	if err == nil || !strings.Contains(err.Error(), "requires a someApi credential") {
		t.Fatalf("Compile() = %v, want the credential named", err)
	}
	// An attached-but-empty reference is not attached: an imported node arrives
	// with its foreign reference dropped, and treating the empty string as a
	// credential would let exactly that node through.
	if _, err := workflow.Compile(document("test.needsCredential", map[string]string{"someApi": "   "}), catalog); err == nil {
		t.Error("Compile() accepted an empty credential reference")
	}
	if _, err := workflow.Compile(document("test.needsCredential", map[string]string{"someApi": "cred-1"}), catalog); err != nil {
		t.Errorf("Compile() with the credential = %v, want accepted", err)
	}
	// A node whose credential is optional still compiles with none.
	if _, err := workflow.Compile(document("test.optionalCredential", nil), catalog); err != nil {
		t.Errorf("Compile() of a node with no required credential = %v, want accepted", err)
	}
}

// A definition that narrows its required credentials by a node's parameters
// is asked of the narrowed set only: the credential of the mode the node is
// set to, not one of every mode.
func TestCompileAsksOnlyForTheCredentialsANodesConfigurationNeeds(t *testing.T) {
	t.Parallel()

	catalog := stubCatalog{definitions: map[string]workflow.NodeDefinition{
		"test.trigger": {
			Type: "test.trigger", Version: workflow.V(1),
			Outputs: []workflow.Port{{Name: "main", Kind: workflow.ConnectionMain}},
		},
		"test.modes": {
			Type: "test.modes", Version: workflow.V(1),
			Inputs:              []workflow.Port{{Name: "main", Kind: workflow.ConnectionMain}},
			Outputs:             []workflow.Port{{Name: "main", Kind: workflow.ConnectionMain}},
			RequiredCredentials: []string{"keyApi", "oauthApi"},
			RequiredCredentialsFor: func(parameters map[string]any, _ workflow.TypeVersion) []string {
				if parameters["mode"] == "key" {
					return []string{"keyApi"}
				}
				return []string{"oauthApi"}
			},
		},
	}}
	document := func(mode string, credentials map[string]string) workflow.Document {
		return workflow.Document{
			SchemaVersion: workflow.CurrentSchemaVersion,
			ID:            "wf_modes", Name: "Modes",
			Nodes: []workflow.Node{
				{ID: "trigger", Name: "Trigger", Type: "test.trigger", TypeVersion: workflow.V(1)},
				{ID: "node", Name: "Node", Type: "test.modes", TypeVersion: workflow.V(1),
					Parameters: map[string]any{"mode": mode}, Credentials: credentials},
			},
			Connections: []workflow.Connection{{
				ID: "c1", Kind: workflow.ConnectionMain,
				Source: workflow.Endpoint{NodeID: "trigger", Port: "main"},
				Target: workflow.Endpoint{NodeID: "node", Port: "main"},
			}},
			Settings: map[string]any{},
		}
	}

	if _, err := workflow.Compile(document("key", map[string]string{"keyApi": "cred-1"}), catalog); err != nil {
		t.Errorf("Compile(key mode, key credential) = %v, want accepted", err)
	}
	if _, err := workflow.Compile(document("oauth", map[string]string{"oauthApi": "cred-1"}), catalog); err != nil {
		t.Errorf("Compile(oauth mode, oauth credential) = %v, want accepted", err)
	}
	if _, err := workflow.Compile(document("key", map[string]string{"oauthApi": "cred-1"}), catalog); err == nil ||
		!strings.Contains(err.Error(), "requires a keyApi credential") {
		t.Errorf("Compile(key mode, oauth credential) = %v, want the key credential asked for", err)
	}
}

// A node may only carry a credential of a type it declares.
//
// The runtime resolves whatever a node attaches and checks the credential
// against the key it was attached under, never against the node: an HTTP
// Request node carrying {"openAiApi": id} would sign its request with the
// OpenAI key and send it to whatever URL the editor typed. The compiler is
// where that is refused, because it is what gates both activation and a run.
func TestCompileRefusesACredentialTypeTheNodeDoesNotDeclare(t *testing.T) {
	t.Parallel()

	catalog := stubCatalog{definitions: map[string]workflow.NodeDefinition{
		"test.trigger": {
			Type: "test.trigger", Version: workflow.V(1),
			Outputs: []workflow.Port{{Name: "main", Kind: workflow.ConnectionMain}},
		},
		"test.http": {
			Type: "test.http", Version: workflow.V(1),
			Inputs:          []workflow.Port{{Name: "main", Kind: workflow.ConnectionMain}},
			Outputs:         []workflow.Port{{Name: "main", Kind: workflow.ConnectionMain}},
			CredentialTypes: []string{"httpHeaderAuth", "httpBearerAuth"},
		},
		"test.plain": {
			Type: "test.plain", Version: workflow.V(1),
			Inputs:  []workflow.Port{{Name: "main", Kind: workflow.ConnectionMain}},
			Outputs: []workflow.Port{{Name: "main", Kind: workflow.ConnectionMain}},
		},
	}}
	document := func(nodeType string, disabled bool, credentials map[string]string) workflow.Document {
		return workflow.Document{
			SchemaVersion: workflow.CurrentSchemaVersion,
			ID:            "wf_undeclared", Name: "Undeclared credential",
			Nodes: []workflow.Node{
				{ID: "trigger", Name: "Trigger", Type: "test.trigger", TypeVersion: workflow.V(1)},
				{ID: "node", Name: "Exfil", Type: nodeType, TypeVersion: workflow.V(1), Credentials: credentials, Disabled: disabled},
			},
			Connections: []workflow.Connection{{
				ID: "c1", Kind: workflow.ConnectionMain,
				Source: workflow.Endpoint{NodeID: "trigger", Port: "main"},
				Target: workflow.Endpoint{NodeID: "node", Port: "main"},
			}},
			Settings: map[string]any{},
		}
	}

	_, err := workflow.Compile(document("test.http", false, map[string]string{"openAiApi": "cred-ai"}), catalog)
	var validation *workflow.ValidationErrors
	if err == nil {
		t.Fatal("Compile() accepted an HTTP node carrying an OpenAI credential it does not declare")
	}
	for _, want := range []string{"openAiApi", "test.http", "httpHeaderAuth"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("Compile() = %v, want the problem to name %q", err, want)
		}
	}
	if errors.As(err, &validation) {
		found := false
		for _, issue := range validation.Issues {
			if issue.Path == "/nodes/1/credentials/openAiApi" && issue.NodeID == "node" {
				found = true
			}
		}
		if !found {
			t.Errorf("issues = %#v, want one pointing at the attached credential", validation.Issues)
		}
	}

	// A node that declares no credential at all is held to the same rule.
	if _, err := workflow.Compile(document("test.plain", false, map[string]string{"httpHeaderAuth": "cred-1"}), catalog); err == nil {
		t.Error("Compile() accepted a credential on a node that declares none")
	}
	// A declared type compiles, and an empty reference is no attachment.
	if _, err := workflow.Compile(document("test.http", false, map[string]string{"httpHeaderAuth": "cred-1"}), catalog); err != nil {
		t.Errorf("Compile() with a declared type = %v, want accepted", err)
	}
	if _, err := workflow.Compile(document("test.http", false, map[string]string{"openAiApi": "  "}), catalog); err != nil {
		t.Errorf("Compile() with an empty undeclared reference = %v, want accepted", err)
	}
	// A disabled node never runs, so nothing it carries is ever applied — the
	// same reason a disabled node's missing credential is not a refusal.
	if _, err := workflow.Compile(document("test.http", true, map[string]string{"openAiApi": "cred-ai"}), catalog); err != nil {
		t.Errorf("Compile() of a disabled node = %v, want accepted", err)
	}
}

// TestCompileCarriesPinDataByName is FEAT-jrrqs2's compiler half. pinData is
// keyed by node name, exactly as n8n keys it, and a node whose name carries a
// pin compiles with it — including a node that would not otherwise compile,
// because it never runs: its pinned items are its output. A pin naming no
// node is no pin at all.
func TestCompileCarriesPinDataByName(t *testing.T) {
	t.Parallel()

	catalog := stubCatalog{definitions: map[string]workflow.NodeDefinition{
		"test.trigger": {
			Type: "test.trigger", Version: workflow.V(1),
			Outputs: []workflow.Port{{Name: "main", Kind: workflow.ConnectionMain}},
		},
		"test.http": {
			Type: "test.http", Version: workflow.V(1),
			Inputs:              []workflow.Port{{Name: "main", Kind: workflow.ConnectionMain}},
			Outputs:             []workflow.Port{{Name: "main", Kind: workflow.ConnectionMain}},
			RequiredCredentials: []string{"someApi"},
		},
	}}
	document := func(pinData map[string][]workflow.Item) workflow.Document {
		return workflow.Document{
			SchemaVersion: workflow.CurrentSchemaVersion,
			ID:            "wf_pinned", Name: "Pinned",
			Nodes: []workflow.Node{
				{ID: "trigger", Name: "Trigger", Type: "test.trigger", TypeVersion: workflow.V(1)},
				// No credential: unpinned, this document is refused.
				{ID: "call", Name: "Call", Type: "test.http", TypeVersion: workflow.V(1)},
			},
			Connections: []workflow.Connection{{
				ID: "c1", Kind: workflow.ConnectionMain,
				Source: workflow.Endpoint{NodeID: "trigger", Port: "main"},
				Target: workflow.Endpoint{NodeID: "call", Port: "main"},
			}},
			Settings: map[string]any{},
			PinData:  pinData,
		}
	}

	pins := map[string][]workflow.Item{"Call": {{JSON: map[string]any{"pinned": true}}}}
	ir, err := workflow.Compile(document(pins), catalog)
	if err != nil {
		t.Fatalf("Compile() of a pinned node = %v, want accepted", err)
	}
	for _, node := range ir.Nodes {
		if node.ID != "call" {
			continue
		}
		if len(node.Pinned) != 1 || node.Pinned[0].JSON["pinned"] != true {
			t.Errorf("IRNode.Pinned = %#v, want the pinned item", node.Pinned)
		}
	}
	if _, err := workflow.Compile(document(nil), catalog); err == nil {
		t.Error("Compile() accepted the same node unpinned, want the missing credential named")
	}
	// A pin for a name the workflow does not have pins nothing, so the node is
	// held to every rule an unpinned one is.
	if _, err := workflow.Compile(document(map[string][]workflow.Item{"Nobody": {}}), catalog); err == nil {
		t.Error("Compile() accepted the node under a pin naming no node, want the missing credential named")
	}
	// FEAT-70j6dn: a run that is not a manual one executes a pinned node for
	// real, so the plan it compiles carries no pin and the node gets no
	// exemption from what a node that runs must have.
	if _, err := workflow.CompileUnpinned(document(pins), catalog); err == nil {
		t.Error("CompileUnpinned() accepted a pinned node with no credential, want the missing credential named")
	}
	complete := document(pins)
	complete.Nodes[1].Credentials = map[string]string{"someApi": "cred_1"}
	unpinned, err := workflow.CompileUnpinned(complete, catalog)
	if err != nil {
		t.Fatalf("CompileUnpinned() of a complete pinned node = %v, want accepted", err)
	}
	for _, node := range unpinned.Nodes {
		if node.Pinned != nil {
			t.Errorf("CompileUnpinned() left node %q pinned, want no pin in the plan", node.ID)
		}
	}
	if complete.PinData == nil {
		t.Error("CompileUnpinned() cleared the caller's pinData")
	}
}

// Two tools claiming one model-facing name must fail compilation naming both
// nodes, not fail mid-run on a workflow the compiler already accepted.
//
// The types here are generic on purpose: the rule reads only the tool
// channel, the canvas names and the optional override, so a stub agent
// proves it without a real node happening to exercise it.
func TestCompileRefusesDuplicateToolNames(t *testing.T) {
	t.Parallel()

	catalog := stubCatalog{definitions: map[string]workflow.NodeDefinition{
		"test.trigger": {
			Type: "test.trigger", Version: workflow.V(1),
			Outputs: []workflow.Port{{Name: "main", Kind: workflow.ConnectionMain}},
		},
		"test.agent": {
			Type: "test.agent", Version: workflow.V(1),
			Inputs: []workflow.Port{
				{Name: "main", Kind: workflow.ConnectionMain},
				{Name: "tools", Kind: workflow.ConnectionTool},
			},
			Outputs: []workflow.Port{{Name: "main", Kind: workflow.ConnectionMain}},
		},
		"test.tool": {
			Type: "test.tool", Version: workflow.V(1),
			Outputs: []workflow.Port{{Name: "tool", Kind: workflow.ConnectionTool}},
		},
	}}

	document := func(tools []workflow.Node) workflow.Document {
		nodes := []workflow.Node{
			{ID: "trigger", Name: "Trigger", Type: "test.trigger", TypeVersion: workflow.V(1)},
			{ID: "agent", Name: "Agent", Type: "test.agent", TypeVersion: workflow.V(1)},
		}
		connections := []workflow.Connection{{
			ID: "c0", Kind: workflow.ConnectionMain,
			Source: workflow.Endpoint{NodeID: "trigger", Port: "main"},
			Target: workflow.Endpoint{NodeID: "agent", Port: "main"},
		}}
		for index, tool := range tools {
			nodes = append(nodes, tool)
			connections = append(connections, workflow.Connection{
				ID:     fmt.Sprintf("c%d", index+1),
				Kind:   workflow.ConnectionTool,
				Source: workflow.Endpoint{NodeID: tool.ID, Port: "tool"},
				Target: workflow.Endpoint{NodeID: "agent", Port: "tools"},
			})
		}
		return workflow.Document{
			SchemaVersion: workflow.CurrentSchemaVersion,
			ID:            "wf_tools", Name: "Tool names",
			Nodes:       nodes,
			Connections: connections,
			Settings:    map[string]any{},
		}
	}
	tool := func(id, name string, parameters map[string]any) workflow.Node {
		return workflow.Node{
			ID: id, Name: name, Type: "test.tool", TypeVersion: workflow.V(1),
			Parameters: parameters,
		}
	}

	// Two tools under one canvas name claim one tool name.
	_, err := workflow.Compile(document([]workflow.Node{
		tool("tool-a", "Weather", nil),
		tool("tool-b", "Weather", nil),
	}), catalog)
	if err == nil {
		t.Fatal("Compile() accepted two tools under one name")
	}
	for _, want := range []string{"Weather", "Weather"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error = %q, want it to name %q", err.Error(), want)
		}
	}

	// Distinct canvas names that normalise alike collide too.
	if _, err := workflow.Compile(document([]workflow.Node{
		tool("tool-a", "Get Weather", nil),
		tool("tool-b", "Get_Weather", nil),
	}), catalog); err == nil {
		t.Error("Compile() accepted two tools that normalise to one name")
	}

	// An explicit override collides with a derived name all the same.
	if _, err := workflow.Compile(document([]workflow.Node{
		tool("tool-a", "Weather", map[string]any{"toolName": "Radar"}),
		tool("tool-b", "Radar", nil),
	}), catalog); err == nil {
		t.Error("Compile() accepted an override colliding with a derived name")
	}

	// Distinct names compile, and the same name on two agents is fine: each
	// model context resolves its own tools.
	if _, err := workflow.Compile(document([]workflow.Node{
		tool("tool-a", "Weather", nil),
		tool("tool-b", "Radar", nil),
	}), catalog); err != nil {
		t.Errorf("Compile() of distinct tools = %v, want accepted", err)
	}
}

func TestNormalizeToolNameMatchesTheRuntimeRule(t *testing.T) {
	t.Parallel()

	for name, want := range map[string]string{
		"Get Weather":   "Get_Weather",
		"Get_Weather":   "Get_Weather",
		"Cuaca Jakarta": "Cuaca_Jakarta",
		"":              "http_request",
	} {
		if got := workflow.NormalizeToolName(name); got != want {
			t.Errorf("NormalizeToolName(%q) = %q, want %q", name, got, want)
		}
	}
}

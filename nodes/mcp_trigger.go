package nodes

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/ai"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/mcp"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/webhook"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// The MCP Server Trigger publishes the tools attached to it as an MCP server,
// the way n8n's MCP Server Trigger does: an MCP client (Claude Desktop, an IDE,
// another agent) lists and calls them at the workflow's own address.
//
// The endpoint is the webhook boundary's (internal/webhook/mcp.go): published
// while the workflow is active, under the route activation mints, behind the
// webhook rate limit, body limit and authentication. Each tools/list and
// tools/call is one execution of the workflow started from this trigger, so
// its tools are built by the engine exactly as an AI Agent's are and called
// through the same executors: the same outbound policy, the same credential
// scopes, the same limits. The trigger answers with an HTTP response event,
// which is how a Respond to Webhook node answers, so the answer reaches the
// caller from another process too.
const (
	MCPTriggerExecutorID = "core.mcpTrigger"
	MCPTriggerNodeType   = "kilasflow.mcpTrigger"
)

// The authentication modes the trigger offers, in n8n's spelling.
const (
	MCPTriggerAuthNone   = WebhookAuthNone
	MCPTriggerAuthBearer = "bearerAuth"
	MCPTriggerAuthHeader = WebhookAuthHeader
)

// mcpTriggerCredentials is the credential type each mode verifies callers
// with; the webhook boundary holds the same mapping.
var mcpTriggerCredentials = map[string]string{
	MCPTriggerAuthBearer: "httpBearerAuth",
	MCPTriggerAuthHeader: "httpHeaderAuth",
}

func mcpTriggerNode() node.Definition {
	return node.Definition{
		Type: MCPTriggerNodeType,
		Credentials: []node.CredentialRequirement{
			{Type: "httpBearerAuth", VisibleWhen: []node.VisibilityCondition{{Key: "authentication", Equals: MCPTriggerAuthBearer}}},
			{Type: "httpHeaderAuth", VisibleWhen: []node.VisibilityCondition{{Key: "authentication", Equals: MCPTriggerAuthHeader}}},
		},
		Version:     workflow.V(1),
		DisplayName: "MCP Server Trigger",
		Description: "Publishes the tools connected to it as an MCP server, for MCP clients to list and call.",
		Category:    "Triggers",
		Group:       []node.NodeGroup{node.GroupTrigger},
		// POST carries every JSON-RPC message. GET is bound beside it only so
		// a client opening an event stream, which this server has none of, is
		// told so (405) rather than told the endpoint does not exist.
		Webhook: &node.WebhookDeclaration{
			Name:            "default",
			PathParameter:   "path",
			Method:          http.MethodPost,
			HandshakeMethod: http.MethodGet,
		},
		Icon:      &node.NodeIcon{Light: "builtin:wrench"},
		IconColor: "#8b5cf6",
		Subtitle:  "{{ $parameter.path }}",
		// Tools in and nothing out, as n8n's: the trigger's work is answering
		// its caller, and no item ever leaves it.
		Inputs: []workflow.Port{{Name: "tools", DisplayName: "Tools", Kind: workflow.ConnectionTool}},
		Parameters: []node.PropertyDefinition{
			{
				Key: "path", Label: "Path", Kind: node.PropertyString, Required: true,
				Description: "A label for this endpoint. The public URL uses an opaque route minted on activation.",
			},
			{
				Key: "authentication", Label: "Authentication", Kind: node.PropertyOptions, Required: true, Default: MCPTriggerAuthNone,
				Options: []node.PropertyOption{
					{Label: "None", Value: MCPTriggerAuthNone},
					{Label: "Bearer auth", Value: MCPTriggerAuthBearer},
					{Label: "Header auth", Value: MCPTriggerAuthHeader},
				},
				Description: "How MCP clients prove who they are. An authenticated endpoint needs a credential of the " +
					"matching type attached before the workflow can be activated.",
			},
		},
		SharedSettings: sharedSettings(),
		ExecutorID:     MCPTriggerExecutorID,
		Validate:       validateMCPTriggerConfiguration,
	}
}

func validateMCPTriggerConfiguration(n workflow.Node) error {
	if strings.TrimSpace(textParameter(n.Parameters, "path")) == "" {
		return errors.New("path is required")
	}
	authentication := textParameter(n.Parameters, "authentication")
	switch authentication {
	case "", MCPTriggerAuthNone:
	case MCPTriggerAuthBearer, MCPTriggerAuthHeader:
		required := mcpTriggerCredentials[authentication]
		if !hasCredential(n, required) {
			return fmt.Errorf("this MCP server authenticates with %s, so it needs a %s credential attached before it can be activated", authentication, required)
		}
	default:
		return fmt.Errorf("authentication mode %q is not supported; use none, bearerAuth or headerAuth", authentication)
	}
	return nil
}

// MCPTriggerKind is how the webhook boundary serves the trigger's endpoint.
func MCPTriggerKind() webhook.TriggerKind {
	return webhook.TriggerKind{MCP: true}
}

// mcpTriggerExecutor answers one MCP request with the attached tools, built
// by the AI Agent's own executor.
type mcpTriggerExecutor struct {
	agent *AgentExecutor
}

// Execute builds the attached tools and answers the run's MCP request.
//
// A tool that ran and failed is an answer, marked as an error, as the agent
// hands a failed tool back to its model; the run itself still succeeds. A run
// fails only when the tools cannot be built at all, which the caller is told
// as the workflow failing.
func (executor mcpTriggerExecutor) Execute(ctx context.Context, ir workflow.IRNode, input workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
	raw, present := request.Input.JSON[webhook.MCPRequestKey]
	if !present {
		return nil, fmt.Errorf("node %q: an MCP Server Trigger runs when an MCP client calls its URL; "+
			"activate the workflow and connect a client to it", ir.Name)
	}
	var asked webhook.MCPRequest
	encoded, err := json.Marshal(raw)
	if err == nil {
		err = json.Unmarshal(encoded, &asked)
	}
	if err != nil {
		return nil, fmt.Errorf("node %q: the MCP request could not be read: %w", ir.Name, err)
	}

	descriptors := descriptorsFrom(input["tools"])
	if err := CheckDuplicateToolNames(descriptors); err != nil {
		return nil, fmt.Errorf("node %q: %w", ir.Name, err)
	}
	tools := make([]ai.Tool, 0, len(descriptors))
	for _, descriptor := range descriptors {
		tool, err := executor.agent.toolFrom(ctx, ir, descriptor, request)
		if err != nil {
			return nil, err
		}
		tools = append(tools, tool)
	}

	var answer webhook.MCPAnswer
	switch asked.Method {
	case webhook.MCPMethodList:
		answer.Tools = make([]mcp.Tool, 0, len(tools))
		for _, tool := range tools {
			answer.Tools = append(answer.Tools, mcpToolOf(tool.Definition()))
		}
	case webhook.MCPMethodCall:
		answer = callMCPTool(ctx, tools, asked)
	default:
		return nil, fmt.Errorf("node %q: MCP method %q does not run the workflow", ir.Name, asked.Method)
	}

	body, err := json.Marshal(answer)
	if err != nil {
		return nil, fmt.Errorf("node %q: encode the MCP answer: %w", ir.Name, err)
	}
	detail, err := json.Marshal(map[string]any{
		"statusCode": float64(http.StatusOK),
		"headers":    map[string]any{"Content-Type": "application/json"},
		"body":       string(body),
	})
	if err != nil {
		return nil, fmt.Errorf("node %q: encode the MCP answer: %w", ir.Name, err)
	}
	request.Events.Emit(engine.NodeEvent{NodeID: ir.ID, Name: engine.ResponseEventName, Detail: detail})
	return workflow.NodeOutput{}, nil
}

// callMCPTool runs the one tool a tools/call names.
func callMCPTool(ctx context.Context, tools []ai.Tool, asked webhook.MCPRequest) webhook.MCPAnswer {
	for _, tool := range tools {
		if tool.Definition().Name != asked.Name {
			continue
		}
		arguments := asked.Arguments
		if arguments == nil {
			arguments = map[string]any{}
		}
		encoded, err := json.Marshal(arguments)
		if err != nil {
			result := mcp.Text("the arguments could not be read: "+err.Error(), true)
			return webhook.MCPAnswer{Result: &result}
		}
		text, err := tool.Invoke(ctx, encoded)
		if err != nil {
			result := mcp.Text(err.Error(), true)
			return webhook.MCPAnswer{Result: &result}
		}
		result := mcp.Text(text, false)
		return webhook.MCPAnswer{Result: &result}
	}
	return webhook.MCPAnswer{UnknownTool: true}
}

// mcpToolOf publishes a tool's definition as MCP lists one. A tool that takes
// no arguments still publishes an object schema, which the protocol requires.
func mcpToolOf(definition ai.ToolDefinition) mcp.Tool {
	schema := definition.Parameters
	if schema == nil {
		schema = map[string]any{"type": "object", "properties": map[string]any{}}
	}
	return mcp.Tool{Name: definition.Name, Description: definition.Description, InputSchema: schema}
}

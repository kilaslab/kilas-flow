package n8n

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/kilaslab/kilas-flow/nodes"
)

// --- The community MCP client (n8n-nodes-mcp) -----------------------------------
//
// n8n-nodes-mcp is a community package whose MCP Client node, offered to an
// agent as n8n-nodes-mcp.mcpClientTool, is one tool with one operation: List
// Tools (its default) answers the server's tool list, and Execute Tool runs
// the server tool Tool Name names with Tool Parameters as its arguments. Agent
// templates pair the two on one server, both filled by the model through
// $fromAI. Where the server is and how it is reached is in the node's
// credential, never in its parameters: a command, its arguments and its
// environment for stdio (mcpClientApi), a URL and headers for SSE
// (mcpClientSseApi) or streamable HTTP (mcpClientHttpApi). Connection Type
// picks which; packages from before it existed always spoke stdio.
//
// It imports onto KilasFlow's MCP Client Tool, which offers each of a
// server's tools to the agent as a tool of its own, under its own name and
// schema, over streamable HTTP. That is what a List Tools and Execute Tool
// pair gives a model, so the pair imports as one tool: the Execute Tool node
// becomes it, and the List Tools node on the same agent and server is imported
// switched off, because it would offer the same tools a second time.
//
// What does not cross:
//   - stdio. This server never starts a process for a workflow. It is a
//     multi-tenant service other products embed, and a workflow that names a
//     command to spawn would let whoever writes the workflow run anything on
//     the host, with its files, network and credentials. The node imports
//     blocked, saying to serve the MCP server over streamable HTTP.
//   - SSE. The client speaks streamable HTTP only, as the official n8n MCP
//     Client tool's import says.
//   - The server's URL, which was in the credential, and credentials never
//     travel. Every import is blocked on Server URL until it is set.
//   - Operations other than tools (prompts and resources), and arguments the
//     author fixed: here the model fills each server tool's arguments from its
//     schema, and nothing can pin them.

// communityMCPClientToolType is the community package's agent-tool node.
const communityMCPClientToolType = "n8n-nodes-mcp.mcpClientTool"

// The package's operations this import carries, by its names.
const (
	communityMCPListTools   = "listTools"
	communityMCPExecuteTool = "executeTool"
)

// The package's transports (connectionType) and the credential each reads.
var communityMCPTransportCredentials = map[string]string{
	"cmd":  "mcpClientApi",
	"sse":  "mcpClientSseApi",
	"http": "mcpClientHttpApi",
}

// communityMCPTransports is the order a transport is read from a credential
// when Connection Type is absent.
var communityMCPTransports = []string{"cmd", "sse", "http"}

// communityMCPTransport is the transport a community MCP Client node uses:
// its Connection Type, else the one its credential is for, else stdio, which
// is the package's default and the only transport before Connection Type.
func communityMCPTransport(node Node) string {
	if transport := strings.TrimSpace(stringParameter(node.Parameters, "connectionType")); transport != "" {
		return transport
	}
	for _, transport := range communityMCPTransports {
		if _, present := node.Credentials[communityMCPTransportCredentials[transport]]; present {
			return transport
		}
	}
	return "cmd"
}

// communityMCPOperation is the node's operation, n8n's default when absent.
func communityMCPOperation(node Node) string {
	if operation := strings.TrimSpace(stringParameter(node.Parameters, "operation")); operation != "" {
		return operation
	}
	return communityMCPListTools
}

// communityMCPServerKey says which server a node reaches, as far as the
// document can tell: its transport and the credential it named, by id, or by
// name where the id is gone. Two nodes with the same key reach one server.
func communityMCPServerKey(node Node) string {
	transport := communityMCPTransport(node)
	reference := ""
	if raw, ok := node.Credentials[communityMCPTransportCredentials[transport]].(map[string]any); ok {
		if id := strings.TrimSpace(textOf(raw["id"])); id != "" {
			reference = "id:" + id
		} else if name := strings.TrimSpace(textOf(raw["name"])); name != "" {
			reference = "name:" + name
		}
	}
	return transport + "|" + reference
}

// communityMCPToolNameIsModels reports whether Execute Tool's tool name is
// the model's to choose, as the package's agent templates write it.
func communityMCPToolNameIsModels(node Node) bool {
	return holdsFromAICall(node.Parameters["toolName"])
}

// holdsFromAICall reports whether an n8n value is an expression that calls
// $fromAI.
func holdsFromAICall(value any) bool {
	text, ok := value.(string)
	return ok && strings.HasPrefix(text, "=") && strings.Contains(strings.ToLower(text), "$fromai")
}

// communityMCPListingsCovered finds each List Tools node whose listing an
// Execute Tool node on the same agent and server makes redundant once both are
// KilasFlow's MCP Client Tool, which lists the server's tools to the agent by
// offering them. It maps the List Tools node's name to the Execute Tool
// node's.
func communityMCPListingsCovered(source Document) map[string]string {
	agentsOf := func(name string) []string {
		var agents []string
		for _, slot := range source.Connections[name]["ai_tool"] {
			for _, target := range slot {
				agents = append(agents, target.Node)
			}
		}
		return agents
	}
	// The Execute Tool node that offers a server's tools to an agent, by
	// agent and server.
	executing := map[string]string{}
	for _, node := range source.Nodes {
		if node.Type != communityMCPClientToolType || communityMCPOperation(node) != communityMCPExecuteTool {
			continue
		}
		for _, agent := range agentsOf(node.Name) {
			key := agent + "\x00" + communityMCPServerKey(node)
			if _, taken := executing[key]; !taken {
				executing[key] = node.Name
			}
		}
	}
	covered := map[string]string{}
	for _, node := range source.Nodes {
		if node.Type != communityMCPClientToolType || communityMCPOperation(node) != communityMCPListTools || node.Disabled {
			continue
		}
		agents := agentsOf(node.Name)
		if len(agents) == 0 {
			continue
		}
		executor := ""
		for _, agent := range agents {
			sibling, found := executing[agent+"\x00"+communityMCPServerKey(node)]
			if !found || (executor != "" && sibling != executor) {
				executor = ""
				break
			}
			executor = sibling
		}
		if executor != "" {
			covered[node.Name] = executor
		}
	}
	return covered
}

// communityMCPClientToolToKilas maps one community MCP Client tool onto
// KilasFlow's MCP Client Tool. A List Tools node another node covers is
// handled by coveredCommunityMCPListing instead.
func communityMCPClientToolToKilas(node Node) (map[string]any, []Unsupported) {
	parameters := map[string]any{"toolName": nodes.NormalizeToolName(node.Name)}
	description := node.Parameters["toolDescription"]
	if text, isText := description.(string); description != nil && (!isText || strings.TrimSpace(strings.TrimPrefix(text, "=")) != "") {
		parameters["toolDescription"] = fromN8NValue(description)
	} else {
		parameters["toolDescription"] = "Calls the MCP server " + node.Name + "."
	}
	issues := communityMCPTransportIssues(node)

	switch operation := communityMCPOperation(node); operation {
	case communityMCPExecuteTool:
		issues = append(issues, communityMCPExecuteIssues(node, parameters)...)
	case communityMCPListTools:
		issues = append(issues, Unsupported{
			Severity: SeverityBlocking, Field: "operation",
			Reason: "this tool only listed the MCP server's tools; no tool on the same agent and server ran them. " +
				"KilasFlow's MCP Client Tool offers the agent every tool it lists, to call, so imported as it is the agent " +
				"could do more than its author let it: name the tools it may call in Tools to expose before activating.",
		})
	default:
		issues = append(issues, Unsupported{
			Severity: SeverityBlocking, Field: "operation",
			Reason: fmt.Sprintf("this tool ran the MCP operation %q. KilasFlow's MCP Client Tool offers a server's tools "+
				"and nothing else: an MCP server's prompts and resources are not read. Replace the node before activating.", operation),
		})
	}
	return parameters, issues
}

// communityMCPTransportIssues says what keeps the node from reaching its
// server here: always the URL, which was in the credential, and the reason
// when the transport is one this server's client never speaks.
func communityMCPTransportIssues(node Node) []Unsupported {
	transport := communityMCPTransport(node)
	credential := communityMCPTransportCredentials[transport]
	switch transport {
	case "cmd":
		return []Unsupported{{
			Severity: SeverityBlocking, Field: "connectionType",
			Reason: "this tool started its MCP server as a local command (stdio) named in its n8n credential " + credential + ". " +
				"KilasFlow never starts a process for a workflow: it runs many tenants' workflows, embedded in other products, " +
				"and a workflow that names a command would run whatever its author wrote on the server's host. Serve the MCP " +
				"server over streamable HTTP (many servers can, or run it behind an MCP gateway), then set Server URL to that " +
				"endpoint and attach an HTTP credential if it needs a token, before activating.",
		}}
	case "sse":
		return []Unsupported{{
			Severity: SeverityBlocking, Field: "serverUrl",
			Reason: "this tool reached its MCP server over SSE at an address kept in its n8n credential " + credential + ", and " +
				"credentials never travel with a workflow. KilasFlow's client speaks the streamable HTTP transport: set Server " +
				"URL to the server's streamable HTTP endpoint (usually /mcp), and attach an HTTP header or bearer credential if " +
				"the credential carried headers, before activating.",
		}}
	case "http":
		return []Unsupported{{
			Severity: SeverityBlocking, Field: "serverUrl",
			Reason: "this tool's MCP server address was kept in its n8n credential " + credential + ", and credentials never " +
				"travel with a workflow. Set Server URL to the server's streamable HTTP endpoint, and attach an HTTP header or " +
				"bearer credential if the credential carried headers, before activating.",
		}}
	default:
		return []Unsupported{{
			Severity: SeverityBlocking, Field: "connectionType",
			Reason: fmt.Sprintf("this tool reached its MCP server by a connection type %q, which KilasFlow does not know. "+
				"Set Server URL to the server's streamable HTTP endpoint before activating.", transport),
		}}
	}
}

// communityMCPExecuteIssues carries Execute Tool's tool name and arguments.
//
// A tool name the model fills is every tool the server offers, each now its
// own tool. A fixed one is the only tool exposed. Arguments are the model's
// here, filled from the server tool's schema, so arguments the model filled
// in n8n cross as they are; arguments the author fixed cannot.
func communityMCPExecuteIssues(node Node, parameters map[string]any) []Unsupported {
	var issues []Unsupported
	rawName := node.Parameters["toolName"]
	name, isText := rawName.(string)
	switch {
	case communityMCPToolNameIsModels(node):
		issues = append(issues, Unsupported{
			Severity: SeverityLossy, Field: "toolName",
			Reason: "in n8n the model called this one tool with the name of the server tool to run. KilasFlow's MCP Client " +
				"Tool offers each of the server's tools to the agent as a tool of its own, under the server's name for it and " +
				"with its own arguments; a system prompt that tells the model to call " + nodes.NormalizeToolName(node.Name) +
				" should name the server's tools instead.",
		})
	case isText && strings.TrimSpace(name) != "" && !strings.HasPrefix(name, "=") && !strings.Contains(name, "{{"):
		parameters["tools"] = strings.TrimSpace(name)
		issues = append(issues, Unsupported{
			Severity: SeverityLossy, Field: "toolName",
			Reason: fmt.Sprintf("the agent now calls the server's tool %q under that name, not as %s.",
				strings.TrimSpace(name), nodes.NormalizeToolName(node.Name)),
		})
	case rawName == nil || (isText && strings.TrimSpace(name) == ""):
		issues = append(issues, Unsupported{
			Severity: SeverityBlocking, Field: "toolName",
			Reason: "this tool named no server tool to run. Name the tools the agent may call in Tools to expose, or leave it " +
				"empty to expose every tool the server lists, before activating.",
		})
		return issues
	default:
		issues = append(issues, Unsupported{
			Severity: SeverityBlocking, Field: "toolName",
			Reason: "this tool's server tool came from an expression other than $fromAI. KilasFlow's MCP Client Tool exposes " +
				"a fixed set of the server's tools: name them in Tools to expose before activating.",
		})
	}

	arguments := node.Parameters["toolParameters"]
	if arguments == nil || holdsFromAICall(arguments) {
		return issues
	}
	if communityMCPArgumentsEmpty(arguments) {
		if _, fixed := parameters["tools"]; fixed {
			issues = append(issues, Unsupported{
				Severity: SeverityLossy, Field: "toolParameters",
				Reason: "n8n called the tool with no arguments; here the model fills the arguments the server tool's schema " +
					"declares.",
			})
		}
		return issues
	}
	return append(issues, Unsupported{
		Severity: SeverityBlocking, Field: "toolParameters",
		Reason: "this tool called the server with arguments its author fixed. KilasFlow's MCP Client Tool lets the model fill " +
			"every argument a server tool declares and cannot pin any of them: to keep them fixed, run the server tool from a " +
			"sub-workflow behind a Workflow Tool, or accept the model's arguments, before activating.",
	})
}

// communityMCPArgumentsEmpty reports Tool Parameters left at the package's
// default, an empty JSON object.
func communityMCPArgumentsEmpty(value any) bool {
	switch typed := value.(type) {
	case string:
		text := strings.TrimSpace(typed)
		if text == "" {
			return true
		}
		var decoded map[string]any
		return json.Unmarshal([]byte(text), &decoded) == nil && len(decoded) == 0
	case map[string]any:
		return len(typed) == 0
	}
	return false
}

// coveredCommunityMCPListing is the import of a List Tools node whose server
// an Execute Tool node on the same agent offers: it keeps the node, switched
// off, and says why.
func coveredCommunityMCPListing(node Node, executor string) (map[string]any, []Unsupported) {
	parameters := map[string]any{
		"toolName":        nodes.NormalizeToolName(node.Name),
		"toolDescription": "Calls the MCP server " + node.Name + ".",
	}
	if description, ok := node.Parameters["toolDescription"].(string); ok && strings.TrimSpace(strings.TrimPrefix(description, "=")) != "" {
		parameters["toolDescription"] = fromN8NValue(description)
	}
	return parameters, []Unsupported{{
		Severity: SeverityLossy, Field: "operation",
		Reason: fmt.Sprintf("this tool listed the MCP server's tools for the agent, and %q ran them. KilasFlow's MCP Client Tool "+
			"offers the agent each of the server's tools with its description and arguments, so %q now does both, and this node "+
			"was imported switched off: switched on it would offer the agent the same tools a second time.", executor, executor),
	}}
}

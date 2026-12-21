package n8n

import (
	"fmt"

	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// n8n's Respond to Chat node and this server's share their keys: message,
// operation (send or sendAndWait), the first version's waitUserReply flag and
// options.memoryConnection, which gives the node a Memory input in both. The
// import is mostly a copy; what this file adds is what a copy gets wrong.
//
//   - Which key says the node waits depends on the version: n8n's 1.0 reads
//     waitUserReply, which defaults to true and is omitted from the export
//     when it holds that default, and 1.1 onwards read operation alone. The
//     import writes the key the version read, set as n8n ran it, and leaves
//     out the one it ignored, since this server reads both.
//   - The versions shape their output differently. 1.1 puts the visitor's
//     reply under data, and 1.3 passes on the chat's message rather than its
//     items when it only sends; this server does what 1.2 does, and the
//     report says so where the difference reaches a step.
//   - A wait here always lasts 24 hours and ends on a free-text reply, so
//     n8n's wait limit, approval and form replies, and its saving of the
//     reply as highlighted data are reported rather than carried.
//
// Export writes the version the node came in at, or 1.2, the version whose
// behaviour this server's node has, for a node written here.

// RespondToChatNodeType is the Respond to Chat node, mirrored from
// nodes.RespondToChatNodeType.
const RespondToChatNodeType = "kilasflow.respondToChat"

// respondToChatExportVersion is the version a node written here goes out at:
// the first whose reply arrives at the top of the item and whose sending
// passes the node's items on, as this server's node does.
const respondToChatExportVersion = 1.2

// respondToChatPublishedVersions are the versions n8n publishes the node at.
var respondToChatPublishedVersions = []float64{1, 1.1, 1.2, 1.3}

const (
	respondToChatSend        = "send"
	respondToChatSendAndWait = "sendAndWait"
	respondToChatFreeText    = "freeText"
)

// respondToChatToKilas carries n8n's Respond to Chat, every published
// version, onto this server's.
func respondToChatToKilas(node Node) (map[string]any, []Unsupported) {
	issues := make([]Unsupported, 0)
	parameters := map[string]any{}
	version := node.TypeVersion
	if version == 0 {
		version = 1
	}
	if message, present := node.Parameters["message"]; present && message != nil {
		parameters["message"] = fromN8NValue(message)
	}

	// waits is whether the node waited in n8n, as far as can be told.
	waits := false
	if version < 1.1 {
		// 1.0 reads only waitUserReply, which n8n leaves out when it holds
		// its default, true.
		value, present := node.Parameters["waitUserReply"]
		switch typed := value.(type) {
		case nil:
			if !present {
				parameters["waitUserReply"] = true
				waits = true
			}
		case bool:
			parameters["waitUserReply"] = typed
			waits = typed
		default:
			parameters["waitUserReply"] = fromN8NValue(value)
			issues = append(issues, Unsupported{
				Severity: SeverityBlocking, Field: "waitUserReply",
				Reason: fmt.Sprintf("waitUserReply is %v; the node needs true or false to know whether to wait for the reply, "+
					"so the value was carried as written and the workflow cannot be saved until it is set", value),
			})
		}
	} else {
		// 1.1 onwards read only operation, whose default is send.
		switch operation := node.Parameters["operation"].(type) {
		case nil:
			parameters["operation"] = respondToChatSend
		case string:
			parameters["operation"] = fromN8NValue(operation)
			switch operation {
			case respondToChatSend:
			case respondToChatSendAndWait:
				waits = true
			default:
				issues = append(issues, Unsupported{
					Severity: SeverityBlocking, Field: "operation",
					Reason: fmt.Sprintf("operation %q is not one Respond to Chat has (send or sendAndWait), "+
						"so it was carried as written and the workflow cannot be saved until it is changed", operation),
				})
			}
		default:
			parameters["operation"] = operation
			issues = append(issues, Unsupported{
				Severity: SeverityBlocking, Field: "operation",
				Reason: "operation is not text, so it was carried as written and the workflow cannot be saved until it is send or sendAndWait",
			})
		}
	}

	options, _ := node.Parameters["options"].(map[string]any)
	carried := map[string]any{}
	remembers := false
	for _, key := range sortedKeys(options) {
		value := options[key]
		field := "options." + key
		switch key {
		case "memoryConnection":
			switch typed := value.(type) {
			case nil:
			case bool:
				carried[key] = typed
				remembers = typed
			default:
				carried[key] = fromN8NValue(value)
				issues = append(issues, Unsupported{
					Severity: SeverityBlocking, Field: field,
					Reason: "options.memoryConnection is not true or false. It decides whether the node has a Memory input, " +
						"which is settled before any run, so it was carried as written and the workflow cannot be saved until it is set",
				})
			}
		case "limitWaitTime":
			if value == nil {
				continue
			}
			if waits {
				issues = append(issues, Unsupported{
					Severity: SeverityLossy, Field: field,
					Reason: "n8n's limit on how long the node waits for the reply was not carried: a wait here always " +
						"lasts 24 hours, after which the run fails. A visitor who answers later starts a new conversation",
				})
			} else {
				issues = append(issues, Unsupported{
					Severity: SeverityDropped, Field: field,
					Reason: "n8n's limit on how long the node waits was not carried: this node sends without waiting, " +
						"so n8n did not read it either",
				})
			}
		case "autoSaveHighlightedData":
			issues = append(issues, Unsupported{
				Severity: SeverityDropped, Field: field,
				Reason: "n8n's choice of whether to save the message and the reply as highlighted execution data has no " +
					"counterpart: KilasFlow keeps them in the node's output and has no separate highlighted data, " +
					"so the setting was not carried",
			})
		default:
			if value == nil {
				continue
			}
			issues = append(issues, Unsupported{
				Severity: SeverityDropped, Field: field,
				Reason: fmt.Sprintf("n8n's Respond to Chat option %q has no counterpart here and was not carried", key),
			})
		}
	}
	if len(carried) > 0 {
		parameters["options"] = carried
	}
	if replyIssues := respondToChatReplyIssues(node, version, waits); len(replyIssues) > 0 {
		// Carried as written, so the node's own check refuses it on save.
		parameters["responseType"] = fromN8NValue(node.Parameters["responseType"])
		issues = append(issues, replyIssues...)
	}

	if remembers && waits {
		issues = append(issues, Unsupported{
			Severity: SeverityLossy, Field: "options.memoryConnection",
			Reason: "n8n added the visitor's reply to the memory as their turn, besides the message sent; here only " +
				"the message sent is added. An AI Agent that reads the reply from this node's output and uses the same " +
				"memory stores it there itself",
		})
	}
	switch {
	case version >= 1.1 && version < 1.2 && waits:
		issues = append(issues, Unsupported{
			Severity: SeverityLossy, Field: "operation",
			Reason: "n8n's 1.1 put the visitor's reply under data ($json.data.chatInput); here it is at the top of the " +
				"item ($json.chatInput), as from n8n's 1.2. A step that reads the reply under data must read it from the top",
		})
	case version >= 1.3 && !waits:
		issues = append(issues, Unsupported{
			Severity: SeverityLossy, Field: "operation",
			Reason: "n8n's 1.3 passes on the chat's message after sending rather than the items the node was given; " +
				"here the node passes its items on unchanged, as n8n's 1.0 to 1.2 do. A step after it that reads the " +
				"visitor's message must read it from the chat trigger, such as $('When chat message received').item.json.chatInput",
		})
	}
	return parameters, issues
}

// respondToChatReplyIssues reports a reply n8n waited for that is not free
// text, such as an approval or a form, which this server's node cannot wait
// for. A node that does not wait never read the reply type.
func respondToChatReplyIssues(node Node, version float64, waits bool) []Unsupported {
	if version < 1.1 || !waits {
		return nil
	}
	responseType, present := node.Parameters["responseType"]
	if !present || responseType == nil || responseType == respondToChatFreeText {
		return nil
	}
	return []Unsupported{{
		Severity: SeverityBlocking, Field: "responseType",
		Reason: fmt.Sprintf("this node waits for a reply of type %v; Respond to Chat here waits only for a free-text "+
			"reply. The reply type was carried as written and its settings were not, and the workflow cannot be saved "+
			"until responseType is removed: ask the question in the message and read the answer from the visitor's text",
			responseType),
	}}
}

// respondToChatWaitsHere says whether this server's node waits: waitUserReply
// set to true or the sendAndWait operation, as nodes.respondToChatWaits reads.
func respondToChatWaitsHere(parameters map[string]any) bool {
	if waits, _ := parameters["waitUserReply"].(bool); waits {
		return true
	}
	operation, _ := parameters["operation"].(string)
	return operation == respondToChatSendAndWait
}

// respondToChatLegacy says whether a node keeps n8n's 1.0 spelling: the
// waitUserReply flag and no operation. Only such a node goes out at 1.0.
func respondToChatLegacy(node workflow.Node) bool {
	_, flagged := node.Parameters["waitUserReply"].(bool)
	_, operated := node.Parameters["operation"]
	return flagged && !operated
}

// respondToChatVersion is the version written: 1.0 only for a node still in
// that version's spelling, the version it came in at when n8n publishes it,
// and 1.2 for a node written here or moved off 1.0's spelling.
func respondToChatVersion(node workflow.Node) float64 {
	if respondToChatLegacy(node) {
		return 1
	}
	version := node.TypeVersion.Float()
	for _, published := range respondToChatPublishedVersions {
		if published == version && published >= 1.1 {
			return published
		}
	}
	return respondToChatExportVersion
}

// respondToChatToN8N writes the node back under n8n's keys, saying whether it
// waits in the key the written version reads.
func respondToChatToN8N(node workflow.Node) (map[string]any, []Lossy) {
	issues := make([]Lossy, 0)
	parameters := map[string]any{}
	if message, present := node.Parameters["message"]; present && message != nil {
		parameters["message"] = toN8NValue(message)
	} else {
		parameters["message"] = ""
	}
	waits := respondToChatWaitsHere(node.Parameters)
	switch {
	case respondToChatVersion(node) < 1.1:
		parameters["waitUserReply"] = waits
	case waits:
		parameters["operation"] = respondToChatSendAndWait
	default:
		parameters["operation"] = respondToChatSend
	}
	if responseType, present := node.Parameters["responseType"]; present && responseType != nil {
		parameters["responseType"] = toN8NValue(responseType)
	}
	written := map[string]any{}
	if options, ok := node.Parameters["options"].(map[string]any); ok {
		if remember, present := options["memoryConnection"]; present && remember != nil {
			written["memoryConnection"] = toN8NValue(remember)
		}
	}
	parameters["options"] = written
	if waits {
		issues = append(issues, Lossy{
			Severity: SeverityLossy, Field: "operation",
			Reason: "the wait was written with no time limit, n8n's default, where KilasFlow's lasts 24 hours: " +
				"set Limit Wait Time in n8n to end it the same way",
		})
	}
	return parameters, issues
}

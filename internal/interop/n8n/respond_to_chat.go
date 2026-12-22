package n8n

import (
	"fmt"
	"strings"
	"time"

	"github.com/kilaslab/kilas-flow/internal/datetime"
	"github.com/kilaslab/kilas-flow/internal/expression"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// n8n's Respond to Chat node and this server's share their keys: message,
// operation (send or sendAndWait), the first version's waitUserReply flag,
// options.memoryConnection, which gives the node a Memory input in both, and
// options.limitWaitTime, at whose limit the run goes on in both. The import is
// mostly a copy; what this file adds is what a copy gets wrong.
//
//   - Which key says the node waits depends on the version: n8n's 1.0 reads
//     waitUserReply, which defaults to true and is omitted from the export
//     when it holds that default, and 1.1 onwards read operation alone. The
//     import writes operation, set as n8n ran the node, since operation is
//     the one this server's editor shows; the key the version ignored is not
//     carried.
//   - The versions shape their output differently. 1.1 puts the visitor's
//     reply under data, and 1.3 passes on the chat's message rather than its
//     items when it only sends; this server does what 1.2 does, and the
//     report says so where a step reads the node's output, which only the
//     connections show (respondToChatOutputIssues).
//   - A wait here ends at its limit, 7 days away at most, or fails the run
//     after 24 hours, and is answered by a free-text reply. So a longer limit
//     is cut to 7 days, and that, n8n's waiting with no limit, approval and
//     form replies, and its saving of the reply as highlighted data are
//     reported.
//   - options as one expression, or options.memoryConnection as one, leaves
//     unknown whether the node has a Memory input; it is carried as written,
//     reported as blocking, and keeps its memory edge on an optional input.
//
// Export writes the version the node came in at, or 1.2, the version whose
// behaviour this server's node has, for a node written here or imported at
// 1.0 (whose output 1.2 matches for a free-text reply).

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
	message, present := node.Parameters["message"]
	if present && message != nil {
		parameters["message"] = fromN8NValue(message)
	}
	if !present || message == nil || message == "" {
		issues = append(issues, Unsupported{
			Severity: SeverityBlocking, Field: "message",
			Reason: "this node has no message, which n8n sent as an empty one; Respond to Chat here needs one, " +
				"so the workflow cannot be saved until the message is set",
		})
	}

	// waits is whether the node waited in n8n, as far as can be told.
	waits := false
	if version < 1.1 {
		// 1.0 reads only waitUserReply, which n8n leaves out when it holds
		// its default, true. It is written as the operation this server's
		// editor shows, which says the same.
		value, present := node.Parameters["waitUserReply"]
		switch typed := value.(type) {
		case nil:
			waits = !present
			parameters["operation"] = respondToChatSend
			if waits {
				parameters["operation"] = respondToChatSendAndWait
			}
		case bool:
			waits = typed
			parameters["operation"] = respondToChatSend
			if waits {
				parameters["operation"] = respondToChatSendAndWait
			}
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

	rawOptions, optionsPresent := node.Parameters["options"]
	options, optionsMap := rawOptions.(map[string]any)
	if optionsPresent && rawOptions != nil && !optionsMap {
		// One expression in place of the whole options: whether the message
		// goes to memory, and so whether the node has a Memory input, is
		// unknown until a run, and an input is settled before one.
		parameters["options"] = fromN8NValue(rawOptions)
		reason := "the options are not a collection of settings, so whether the message is added to memory, and with " +
			"it whether the node has a Memory input, cannot be read. They were carried as written, a memory connected " +
			"to the node was held back, and the workflow cannot be saved until the options are set"
		if expression.IsExpression(parameters["options"]) {
			reason = "the options are one expression, so whether the message is added to memory, and with it whether " +
				"the node has a Memory input, is unknown before a run. They were carried as written, a memory connected " +
				"to the node was kept, and the workflow cannot be saved until the options are set"
		}
		issues = append(issues, Unsupported{Severity: SeverityBlocking, Field: "options", Reason: reason})
	}
	carried := map[string]any{}
	remembers := false
	limited := false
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
				memory := "held back"
				if expression.IsExpression(carried[key]) {
					memory = "kept"
				}
				issues = append(issues, Unsupported{
					Severity: SeverityBlocking, Field: field,
					Reason: "options.memoryConnection is not true or false. It decides whether the node has a Memory input, " +
						"which is settled before any run, so it was carried as written, a memory connected to the node was " +
						memory + ", and the workflow cannot be saved until it is set",
				})
			}
		case "limitWaitTime":
			if value == nil {
				continue
			}
			if waits {
				limit, limitIssues := respondToChatLimitToKilas(field, value, importClock())
				issues = append(issues, limitIssues...)
				if limit != nil {
					limited = true
					carried[key] = limit
				}
			} else {
				issues = append(issues, Unsupported{
					Severity: SeverityDropped, Field: field,
					Reason: "n8n's limit on how long the node waits was not carried: this node sends without waiting, " +
						"so n8n did not read it either",
				})
			}
		case "autoSaveHighlightedData":
			if value == nil {
				continue
			}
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
	if waits && !limited && (!optionsPresent || rawOptions == nil || optionsMap) {
		issues = append(issues, Unsupported{
			Severity: SeverityLossy, Field: "operation",
			Reason: "n8n waited for the reply with no time limit; a wait here ends after 24 hours, and the run then " +
				"fails. A visitor who answers later starts a new conversation",
		})
	}
	return parameters, issues
}

// respondToChatMaxWait is the longest a wait here lasts, mirrored from
// engine.MaxWaitTTL.
const respondToChatMaxWait = 7 * 24 * time.Hour

// importClock is when an import happens, which decides what is said of a limit
// at a written time. A test sets it.
var importClock = time.Now

// respondToChatUnits are the units a wait limit is counted in.
var respondToChatUnits = map[string]time.Duration{
	"seconds": time.Second, "minutes": time.Minute, "hours": time.Hour, "days": 24 * time.Hour,
}

// respondToChatLimitToKilas carries the limit on a node that waits. nil is a
// limit n8n did not read: one with no values.
//
// What this server's node would refuse is said: an interval past 7 days is cut
// to 7 days, since the run then goes on as n8n's did, only sooner; one that
// ends no wait is carried as written and blocks the save. A specified time
// means something only beside now: one already past, or further off than a
// wait lasts, is carried as written with what a run does with it.
func respondToChatLimitToKilas(field string, value any, now time.Time) (any, []Unsupported) {
	limit, isMap := value.(map[string]any)
	if !isMap {
		if text, isText := value.(string); isText && strings.HasPrefix(text, "=") {
			return fromN8NValue(value), nil
		}
		return nil, []Unsupported{{
			Severity: SeverityDropped, Field: field,
			Reason: "the limit on how long the node waits is no collection of settings, which n8n did not read either, so it was not carried",
		}}
	}
	values, isMap := limit["values"].(map[string]any)
	if !isMap {
		if text, isText := limit["values"].(string); isText && strings.HasPrefix(text, "=") {
			return deepFromN8NValue(value), nil
		}
		return nil, nil
	}
	carried, _ := deepFromN8NValue(values).(map[string]any)
	result := map[string]any{"values": carried}
	refused := func(reason string) (any, []Unsupported) {
		return result, []Unsupported{{
			Severity: SeverityBlocking, Field: field,
			Reason: reason + ", so the limit was carried as written and the workflow cannot be saved until it is set",
		}}
	}
	switch carried["limitType"] {
	case nil, "", "afterTimeInterval":
	case "atSpecifiedTime":
		date := carried["maxDateAndTime"]
		if date == nil || date == "" {
			return refused("the limit on how long the node waits is at a specified time, with no time set")
		}
		if expression.IsExpression(date) {
			return result, nil
		}
		return result, respondToChatLimitTimeIssues(field, date, now)
	default:
		// An expression, or a type neither has.
		return result, nil
	}
	amount, literal := 1.0, true
	if raw := carried["resumeAmount"]; raw != nil {
		amount, literal = raw.(float64)
	}
	unitName := "hours"
	if raw := carried["resumeUnit"]; raw != nil {
		unitName, _ = raw.(string)
	}
	unit, known := respondToChatUnits[unitName]
	switch {
	case !literal || !known:
		return result, nil
	case amount <= 0:
		return refused(fmt.Sprintf("the limit on how long the node waits is %v, which leaves no time to answer", amount))
	case amount*float64(unit) > float64(respondToChatMaxWait):
		carried["resumeAmount"], carried["resumeUnit"] = 7.0, "days"
		return result, []Unsupported{{
			Severity: SeverityLossy, Field: field,
			Reason: fmt.Sprintf("n8n waited up to %v %s for the reply; a wait here lasts 7 days at most, so the limit was set to that. "+
				"The run goes on then, and a visitor who answers later starts a new conversation", amount, unitName),
		}}
	}
	return result, nil
}

// respondToChatLimitTimeIssues says what this server makes of a limit at a
// written time, read as the node reads it (nodes.waitLimit).
func respondToChatLimitTimeIssues(field string, date any, now time.Time) []Unsupported {
	until, err := datetime.Parse(date, time.UTC)
	if err != nil {
		return []Unsupported{{
			Severity: SeverityBlocking, Field: field,
			Reason: fmt.Sprintf("the limit on how long the node waits is at %q, which cannot be read as a date and time, "+
				"so the limit was carried as written and the workflow cannot be saved until it is set, "+
				"such as 2027-01-01T09:00:00+07:00", fmt.Sprint(date)),
		}}
	}
	var issues []Unsupported
	// A time that names its offset is the same moment wherever it is read.
	elsewhere, _ := datetime.Parse(date, time.FixedZone("", 3600))
	if !elsewhere.Equal(until) {
		issues = append(issues, Unsupported{
			Severity: SeverityLossy, Field: field,
			Reason: fmt.Sprintf("the limit %v names no offset: n8n read it in the workflow's timezone, and it is read as UTC here. "+
				"Write the offset, such as +07:00, to keep the moment", date),
		})
	}
	switch {
	case !until.After(now):
		issues = append(issues, Unsupported{
			Severity: SeverityBlocking, Field: field,
			Reason: fmt.Sprintf("the limit %v has already passed. It was carried as written, and every run fails at this node "+
				"before it asks: set a later time, or an interval", date),
		})
	case until.Sub(now) > respondToChatMaxWait:
		issues = append(issues, Unsupported{
			Severity: SeverityLossy, Field: field,
			Reason: fmt.Sprintf("the limit %v is more than 7 days away, and a wait here lasts 7 days at most. It was carried as "+
				"written, and a run that reaches this node before %s fails before it asks: set an earlier time, or an interval",
				date, until.Add(-respondToChatMaxWait).UTC().Format("2006-01-02 15:04 UTC")),
		})
	}
	return issues
}

// respondToChatOutputIssues reports where a Respond to Chat node's output
// differs from n8n's version of it, once the connections are known: only a
// node whose main output reaches a step hands that step anything to misread.
// 1.1 put the visitor's reply under data, and 1.3 passes on the chat's
// message after sending; this server's node does what 1.2 does.
func respondToChatOutputIssues(nodes []workflow.Node, connections []workflow.Connection, sourceByID map[string]Node) []Unsupported {
	feeds := map[string]bool{}
	for _, connection := range connections {
		if connection.Kind == workflow.ConnectionMain {
			feeds[connection.Source.NodeID] = true
		}
	}
	issues := make([]Unsupported, 0)
	for _, candidate := range nodes {
		if candidate.Type != RespondToChatNodeType || candidate.Disabled || !feeds[candidate.ID] {
			continue
		}
		version := sourceByID[candidate.ID].TypeVersion
		if version == 0 {
			version = 1
		}
		waits := respondToChatWaitsHere(candidate.Parameters)
		switch {
		case version >= 1.1 && version < 1.2 && waits:
			issues = append(issues, Unsupported{
				Severity: SeverityLossy, NodeName: candidate.Name, NodeID: candidate.ID, Field: "operation",
				Reason: "n8n's 1.1 put the visitor's reply under data ($json.data.chatInput); here it is at the top of the " +
					"item ($json.chatInput), as from n8n's 1.2. A step that reads the reply under data must read it from the top",
			})
		case version >= 1.3 && !waits:
			issues = append(issues, Unsupported{
				Severity: SeverityLossy, NodeName: candidate.Name, NodeID: candidate.ID, Field: "operation",
				Reason: "n8n's 1.3 passes on the chat's message after sending rather than the items the node was given; " +
					"here the node passes its items on unchanged, as n8n's 1.0 to 1.2 do. A step after it that reads the " +
					"visitor's message must read it from the chat trigger" + chatTriggerReference(nodes),
			})
		}
	}
	return issues
}

// chatTriggerReference is how a step reads the visitor's message from the
// workflow's chat trigger, when it has exactly one whose name an expression
// can quote; otherwise nothing, rather than a name the workflow lacks.
func chatTriggerReference(nodes []workflow.Node) string {
	name := ""
	for _, candidate := range nodes {
		if candidate.Type != ChatTriggerNodeType {
			continue
		}
		if name != "" {
			return ""
		}
		name = candidate.Name
	}
	if name == "" || strings.ContainsAny(name, "'\\\n") {
		return ""
	}
	return fmt.Sprintf(", such as $('%s').item.json.chatInput", name)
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

// respondToChatMemoryOff says whether an imported node's options plainly
// leave its message out of memory: options absent, or memoryConnection absent
// or false. Only then did n8n's node have no Memory input.
func respondToChatMemoryOff(parameters map[string]any) bool {
	raw, present := parameters["options"]
	if !present || raw == nil {
		return true
	}
	options, isMap := raw.(map[string]any)
	if !isMap || expression.IsExpression(raw) {
		return false
	}
	remember, present := options["memoryConnection"]
	if !present || remember == nil {
		return true
	}
	return remember == false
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
	version := respondToChatVersion(node)
	switch {
	case version < 1.1:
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
	limited := false
	if options, ok := node.Parameters["options"].(map[string]any); ok && !expression.IsExpression(options) {
		if remember, present := options["memoryConnection"]; present && remember != nil {
			written["memoryConnection"] = toN8NValue(remember)
		}
		if limit := options["limitWaitTime"]; limit != nil && waits {
			written["limitWaitTime"] = deepToN8NValue(limit)
			limited = respondToChatHasLimit(limit)
		}
	}
	parameters["options"] = written
	if raw := node.Parameters["options"]; raw != nil {
		if _, isMap := raw.(map[string]any); !isMap || expression.IsExpression(raw) {
			// Options carried as one expression, or as something else, go
			// back as they came.
			parameters["options"] = toN8NValue(raw)
		}
	}
	if waits && !limited {
		issues = append(issues, Lossy{
			Severity: SeverityLossy, Field: "operation",
			Reason: "the wait was written with no time limit, n8n's default, where KilasFlow's lasts 24 hours: " +
				"set Limit Wait Time in n8n to end it the same way",
		})
	}
	// The version kept is the one the node came in at, whose output differs
	// from this server's once the node waits at 1.1 or only sends at 1.3, as
	// after its operation was changed here.
	switch {
	case version >= 1.1 && version < 1.2 && waits:
		issues = append(issues, Lossy{
			Severity: SeverityLossy, Field: "operation",
			Reason: "written at n8n's 1.1, the version it came from, which puts the visitor's reply under data " +
				"($json.data.chatInput) where KilasFlow puts it at the top of the item: a step after it that reads " +
				"$json.chatInput needs $json.data.chatInput in n8n, or the node moved to 1.2",
		})
	case version >= 1.3 && !waits:
		issues = append(issues, Lossy{
			Severity: SeverityLossy, Field: "operation",
			Reason: "written at n8n's 1.3, the version it came from, which passes on the chat's message after sending " +
				"where KilasFlow passes the node's items on: a step after it that reads those items gets the message in " +
				"n8n instead, unless the node is moved to 1.2",
		})
	}
	return parameters, issues
}

// respondToChatHasLimit reports whether a node's options.limitWaitTime sets a
// limit: one with no values sets none, here as in n8n.
func respondToChatHasLimit(limit any) bool {
	if expression.IsExpression(limit) {
		return true
	}
	settings, _ := limit.(map[string]any)
	return settings["values"] != nil
}

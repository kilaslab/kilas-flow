package n8n

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/credentials"
	"github.com/kilaslab/kilas-flow/internal/expression"
	"github.com/kilaslab/kilas-flow/internal/webhook"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// --- Agent-tool forms ---------------------------------------------------------
//
// n8n offers every usableAsTool node to an agent as its own type with Tool
// appended (gmail → gmailTool) at the base node's own versions. The tool keeps
// the base node's parameters and adds two: descriptionType, which says
// whether the description is written by the author ("manual") or generated
// from the operation ("auto", the default for a node with a resource or an
// operation), and toolDescription. The model-facing name is the node's own
// canvas name. A tool form here is the same node with the same parameters, so
// its translator is the base node's plus those differences.

// The tool forms' canonical types, mirrored from the nodes package as the
// other node types are. TestMirroredNodeTypesMatchTheNodePack keeps them in
// step.
const (
	GmailToolNodeType    = "kilasflow.gmailTool"
	PostgresToolNodeType = "kilasflow.postgresTool"
	// GoogleSheetsToolNodeType is the Sheets tool form; the node itself is in googlesheets.go.
	GoogleSheetsToolNodeType = "kilasflow.googleSheetsTool"
	TelegramToolNodeType     = "pack.telegramTool"
	// The Date & Time, Slack and Supabase tools, named by the nodes package.
	DateTimeToolNodeType = nodes.DateTimeToolNodeType
	SlackToolNodeType    = nodes.SlackToolNodeType
	SupabaseToolNodeType = nodes.SupabaseToolNodeType
)

// toolOnlyParameters are what n8n adds to a node to make its tool; the base
// translator never sees them.
var toolOnlyParameters = []string{"toolDescription", "descriptionType"}

// toolFormToKilas is the import translator of a tool form: the base node's
// translator, n8n's nested `=` strings made expressions, then the tool's own
// name and description.
func toolFormToKilas(base mapping) func(node Node) (map[string]any, []Unsupported) {
	return func(node Node) (map[string]any, []Unsupported) {
		stripped := node
		stripped.Parameters = make(map[string]any, len(node.Parameters))
		for key, value := range node.Parameters {
			stripped.Parameters[key] = value
		}
		for _, key := range toolOnlyParameters {
			delete(stripped.Parameters, key)
		}
		var parameters map[string]any
		var issues []Unsupported
		if base.toKilas != nil {
			parameters, issues = base.toKilas(stripped)
		}
		if parameters == nil {
			parameters = map[string]any{}
		}
		// n8n evaluates a `=` string at any depth, and the base translators
		// convert only the ones they know about. A tool's $fromAI usually sits
		// in a nested one (a filter, a column value, a query replacement), and
		// left as a plain string it would be filled with the model's text and
		// sent as `=` plus that text.
		parameters, _ = deepFromN8NValue(parameters).(map[string]any)
		issues = append(issues, withToolFields(node, parameters, true)...)
		return parameters, issues
	}
}

// withToolFields writes the tool's name and description.
//
// n8n has no tool-name parameter: the model calls the tool by its canvas
// name, so the name is derived the same way and an imported system prompt
// that names the tool still names it. The description is n8n's when it
// stored one. When it did not, n8n generates one from the operation at run
// time; this server has no generated descriptions, so one is written, and for
// a tool form that is reported, because the model now reads different words.
func withToolFields(node Node, parameters map[string]any, reportWritten bool) []Unsupported {
	parameters["toolName"] = nodes.NormalizeToolName(node.Name)
	description := node.Parameters["toolDescription"]
	if text, isText := description.(string); description != nil && (!isText || strings.TrimSpace(strings.TrimPrefix(text, "=")) != "") {
		parameters["toolDescription"] = fromN8NValue(description)
		return nil
	}
	written := "Calls " + node.Name + "."
	if operation := stringParameter(node.Parameters, "operation"); operation != "" {
		written = fmt.Sprintf("Calls %s, which runs the %q operation.", node.Name, operation)
	}
	parameters["toolDescription"] = written
	if !reportWritten {
		return nil
	}
	return []Unsupported{{
		Severity: SeverityLossy, Field: "toolDescription",
		Reason: fmt.Sprintf("n8n generates this tool's description from its operation when none is written; "+
			"this server needs one written, so it was set to %q. Describe when the model should call the tool.", written),
	}}
}

// toolFormToN8N is the export translator of a tool form: the base node's
// translator, nested expressions back to n8n's `=` strings, then the tool's
// description as a written one.
func toolFormToN8N(base mapping) func(node workflow.Node) (map[string]any, []Lossy) {
	return func(node workflow.Node) (map[string]any, []Lossy) {
		stripped := node
		stripped.Parameters = make(map[string]any, len(node.Parameters))
		for key, value := range node.Parameters {
			stripped.Parameters[key] = value
		}
		delete(stripped.Parameters, "toolName")
		delete(stripped.Parameters, "toolDescription")
		var parameters map[string]any
		var lossy []Lossy
		if base.toN8N != nil {
			parameters, lossy = base.toN8N(stripped)
		}
		if parameters == nil {
			parameters = map[string]any{}
		}
		parameters, _ = deepToN8NValue(parameters).(map[string]any)
		// Written by the author here, so it goes out as n8n's manual mode;
		// left at n8n's default (auto), n8n would replace it with one of its
		// own.
		parameters["descriptionType"] = "manual"
		parameters["toolDescription"] = toN8NValue(node.Parameters["toolDescription"])
		return parameters, append(lossy, toolNameLossy(node)...)
	}
}

// toolNameLossy reports a tool name n8n cannot express: there, a tool is
// called by its node's name.
func toolNameLossy(node workflow.Node) []Lossy {
	name := stringParameter(node.Parameters, "toolName")
	if name == "" || name == nodes.NormalizeToolName(node.Name) {
		return nil
	}
	return []Lossy{{
		Severity: SeverityLossy, Field: "toolName",
		Reason: fmt.Sprintf("the model called this tool %q. n8n derives a tool's name from the node's own name, "+
			"so after export it is called %q; rename the node to keep the old name.", name, nodes.NormalizeToolName(node.Name)),
	}}
}

// deepFromN8NValue converts every `=` string in a parameter tree, at any depth,
// into an expression marker. A marker already there is left as it is.
func deepFromN8NValue(value any) any {
	if expression.IsExpression(value) {
		return value
	}
	switch typed := value.(type) {
	case string:
		return fromN8NValue(typed)
	case map[string]any:
		converted := make(map[string]any, len(typed))
		for key, nested := range typed {
			converted[key] = deepFromN8NValue(nested)
		}
		return converted
	case []any:
		converted := make([]any, len(typed))
		for index, nested := range typed {
			converted[index] = deepFromN8NValue(nested)
		}
		return converted
	default:
		return value
	}
}

// deepToN8NValue is the inverse: every expression marker, at any depth, back
// to n8n's `=` string.
func deepToN8NValue(value any) any {
	if expression.IsExpression(value) {
		return toN8NValue(value)
	}
	switch typed := value.(type) {
	case map[string]any:
		converted := make(map[string]any, len(typed))
		for key, nested := range typed {
			converted[key] = deepToN8NValue(nested)
		}
		return converted
	case []any:
		converted := make([]any, len(typed))
		for index, nested := range typed {
			converted[index] = deepToN8NValue(nested)
		}
		return converted
	default:
		return value
	}
}

// postgresToolToKilas maps n8n's PostgreSQL tool. On top of the generic tool
// translation, SQL the model writes is a blocking issue: n8n splices an
// expression in Query into the statement text, so a $fromAI there is the
// model writing SQL, which this server's tool never runs.
func postgresToolToKilas(node Node) (map[string]any, []Unsupported) {
	// The base translator named directly rather than looked up: the lookup
	// reads toolVariants, which names this function.
	parameters, issues := toolFormToKilas(mapping{toKilas: postgresToKilas})(node)
	if parameters["operation"] == "executeQuery" && expression.IsExpression(parameters["query"]) {
		issues = append(issues, Unsupported{
			Severity: SeverityBlocking, Field: "query",
			Reason: "this tool builds its SQL from an expression, so the model (through $fromAI) or upstream data " +
				"writes part of the statement. This server's PostgreSQL tool only runs SQL the author wrote: put $1, $2 " +
				"placeholders in the query and the values in Query parameters, or use the select, insert, update or " +
				"delete operation, before activating.",
		})
	}
	switch parameters["operation"] {
	case "insert", "update", "upsert":
		if columns, _ := parameters["columns"].(map[string]any); columns["mappingMode"] == "autoMapInputData" {
			issues = append(issues, Unsupported{
				Severity: SeverityBlocking, Field: "columns",
				Reason: "this tool maps its columns automatically from the item it runs on, which for a tool is the " +
					"agent's input rather than a row to write. This server's PostgreSQL tool writes only columns the " +
					"author mapped: map each column, using $fromAI for the values the model supplies, before activating.",
			})
		}
	}
	return parameters, issues
}

// googleSheetsToolToKilas maps n8n's Google Sheets tool: the generic tool
// translation over the Sheets node's own, with the mapper restored from the
// original so the generic `=` pass cannot read a schema label such as "=total"
// as an expression, and two blocking issues for what this server's tool never
// does: clear a sheet, and map its columns from the item it runs on, which for
// a tool is the agent's input.
func googleSheetsToolToKilas(node Node) (map[string]any, []Unsupported) {
	parameters, issues := toolFormToKilas(mapping{toKilas: googleSheetsToKilas})(node)
	if original, ok := node.Parameters["columns"].(map[string]any); ok {
		parameters["columns"] = sheetsMapper(original, fromN8NTree)
	}
	operation, _ := parameters["operation"].(string)
	if resource, _ := parameters["resource"].(string); resource == "spreadsheet" || operation == "create" || operation == "remove" {
		issues = append(issues, Unsupported{
			Severity: SeverityBlocking, Field: "operation",
			Reason: "this tool creates or deletes a whole spreadsheet or tab. This server's Google Sheets tool reads and " +
				"writes the rows of the tab you choose and does not offer a model those operations: use the Google " +
				"Sheets node as a step for them, before activating.",
		})
	}
	if operation == "clear" {
		issues = append(issues, Unsupported{
			Severity: SeverityBlocking, Field: "operation",
			Reason: "this tool clears a sheet, which empties a whole tab or range in one call. This server's Google Sheets tool " +
				"does not offer clear to a model: use delete for rows or columns of a size you set, or the Google Sheets node " +
				"as a step, before activating.",
		})
	}
	if operation == "delete" && parameters["toDelete"] == "columns" {
		issues = append(issues, Unsupported{
			Severity: SeverityBlocking, Field: "toDelete",
			Reason: "this tool deletes columns, and a start column the model chooses can reach the column that holds the " +
				"names. This server's Google Sheets tool deletes rows only: set Delete to Rows, or use the Google Sheets " +
				"node as a step, before activating.",
		})
	}
	switch operation {
	case "append", "appendOrUpdate", "update":
		issues = append(issues, Unsupported{
			Severity: SeverityLossy, Field: "cellFormat",
			Reason: "n8n writes a tool's values as typed, so a value that starts with = becomes a formula. This server's " +
				"Google Sheets tool always writes RAW, whatever Cell format says, so a value a model supplies stays text.",
		})
		if columns, _ := parameters["columns"].(map[string]any); columns["mappingMode"] == "autoMapInputData" {
			issues = append(issues, Unsupported{
				Severity: SeverityBlocking, Field: "columns",
				Reason: "this tool maps its columns automatically from the item it runs on, which for a tool is the agent's " +
					"input rather than a row to write. This server's Google Sheets tool writes only columns the author mapped: " +
					"map each column, using $fromAI for the values the model supplies, before activating.",
			})
		}
	}
	return parameters, issues
}

// googleCalendarToolToKilas maps n8n's Google Calendar tool: the generic tool
// translation over the Calendar node's own, and a blocking issue for what the
// tool form refuses (the model choosing what kind of call it makes).
func googleCalendarToolToKilas(node Node) (map[string]any, []Unsupported) {
	parameters, issues := toolFormToKilas(mapping{toKilas: googleCalendarToKilas})(node)
	return parameters, append(issues, toolFormRefusals(GoogleCalendarToolNodeType, parameters)...)
}

// googleDocsToolToKilas maps n8n's Google Docs tool: the generic tool
// translation over the Docs node's own, and a blocking issue for what the
// tool form refuses (the model choosing an edit's kind or place).
func googleDocsToolToKilas(node Node) (map[string]any, []Unsupported) {
	parameters, issues := toolFormToKilas(mapping{toKilas: googleDocsToKilas})(node)
	return parameters, append(issues, toolFormRefusals(GoogleDocsToolNodeType, parameters)...)
}

// airtableToolToKilas maps n8n's Airtable tool: the generic tool translation
// over the Airtable node's own, with the mapper restored from the original so
// the generic `=` pass cannot read a schema label such as "=total" as an
// expression, and a blocking issue for what the tool form refuses (the model
// choosing the base, the table or what kind of call it makes, and columns
// mapped automatically from the agent's input).
func airtableToolToKilas(node Node) (map[string]any, []Unsupported) {
	parameters, issues := toolFormToKilas(mapping{toKilas: airtableToKilas})(node)
	if original, ok := node.Parameters["columns"].(map[string]any); ok {
		parameters["columns"] = sheetsMapper(original, fromN8NTree)
	}
	return parameters, append(issues, toolFormRefusals(AirtableToolNodeType, parameters)...)
}

// dateTimeToolToKilas maps n8n's Date & Time tool: the generic tool
// translation over the Date & Time node's own, and a blocking issue for what
// the tool form refuses (the model choosing the operation).
//
// The node's own translator imports an operation it does not know, or one an
// expression chooses, as "get current date" with a note. A tool must not
// answer the model with something other than what its author wrote, so here
// either is a blocking issue in place of that note.
func dateTimeToolToKilas(node Node) (map[string]any, []Unsupported) {
	parameters, issues := toolFormToKilas(mapping{toKilas: dateTimeToKilas})(node)
	raw, present := node.Parameters["operation"]
	text, isText := raw.(string)
	var refusal string
	switch {
	case !present || (isText && text == ""):
	case !isText || strings.HasPrefix(text, "="):
		refusal = "the model (through $fromAI) or an expression chooses what this tool computes. This server's Date & Time " +
			"tool runs the operation its author sets: choose one before activating."
	case !nodes.DateTimeSupports(text):
		refusal = fmt.Sprintf("this tool runs the n8n Date & Time operation %q, which this server's Date & Time node does not: "+
			"it reads the current date, adds to, subtracts from, formats, rounds and compares dates, and takes a part of one. "+
			"Choose one of those before activating.", text)
	}
	if refusal != "" {
		kept := issues[:0]
		for _, issue := range issues {
			if issue.Field != "operation" {
				kept = append(kept, issue)
			}
		}
		issues = append(kept, Unsupported{Severity: SeverityBlocking, Field: "operation", Reason: refusal})
	}
	return parameters, append(issues, toolFormRefusals(DateTimeToolNodeType, parameters)...)
}

// slackToolToKilas maps n8n's Slack tool: the generic tool translation over
// the Slack node's own, and a blocking issue for what the tool form refuses
// (the model choosing what kind of call it makes, or who a message appears
// to come from).
func slackToolToKilas(node Node) (map[string]any, []Unsupported) {
	parameters, issues := toolFormToKilas(mapping{toKilas: slackToKilas})(node)
	return parameters, append(issues, toolFormRefusals(SlackToolNodeType, parameters)...)
}

// supabaseToolToKilas maps n8n's Supabase tool: the generic tool translation
// over the Supabase node's own, and a blocking issue for what the tool form
// refuses (the model choosing the table, the filter's columns or a string
// filter's text, and a write that maps its columns from the agent's input).
func supabaseToolToKilas(node Node) (map[string]any, []Unsupported) {
	parameters, issues := toolFormToKilas(mapping{toKilas: supabaseToKilas})(node)
	return parameters, append(issues, toolFormRefusals(SupabaseToolNodeType, parameters)...)
}

// toolFormRefusals reports, as a blocking issue on the parameter each is
// about, everything the tool form would refuse when the imported node is
// validated, so the author learns it at import rather than at activation: one
// issue per refused field, then any $fromAI call activation would refuse.
func toolFormRefusals(toolType string, parameters map[string]any) []Unsupported {
	var issues []Unsupported
	report := func(field string, err error) {
		issues = append(issues, Unsupported{
			Severity: SeverityBlocking, Field: field,
			Reason: "this server's tool would refuse it: " + err.Error() + ". Change it in the tool before activating.",
		})
	}
	for _, err := range nodes.ToolFormRefusals(toolType, parameters) {
		field := "parameters"
		var refusal *nodes.ToolFormParameterError
		if errors.As(err, &refusal) && refusal.Key != "" {
			field = refusal.Key
		}
		report(field, err)
	}
	if err := nodes.ToolFormFromAIRefusal(toolType, parameters); err != nil {
		report("parameters", err)
	}
	return issues
}

// --- Gmail ---------------------------------------------------------------------

// gmailOperations are the operations this server's Gmail node runs, per
// resource, under n8n's names.
var gmailOperations = map[string]map[string]bool{
	"message": {"get": true, "getAll": true, "send": true, "sendAndWait": true, "reply": true, "addLabels": true, "removeLabels": true,
		"markAsRead": true, "markAsUnread": true, "delete": true},
	"thread": {"get": true, "getAll": true, "reply": true, "addLabels": true, "removeLabels": true,
		"trash": true, "untrash": true, "delete": true},
	"draft": {"create": true, "get": true, "getAll": true, "delete": true},
	"label": {"create": true, "get": true, "getAll": true, "delete": true},
}

// gmailDefaultOperations are n8n's default operation per resource, which an
// export omits.
var gmailDefaultOperations = map[string]string{
	"message": "send", "thread": "getAll", "draft": "create", "label": "getAll",
}

// gmailCarriedOptions are the n8n Gmail options and additional fields this
// server's node reads.
var gmailCarriedOptions = map[string]bool{
	"attachmentsUi": true, "ccList": true, "bccList": true, "senderName": true, "replyTo": true,
	"replyToSenderOnly": true, "replyToRecipientsOnly": true, "fromAlias": true, "sendTo": true, "threadId": true,
	"downloadAttachments": true, "dataPropertyAttachmentsPrefixName": true, "includeSpamTrash": true,
	"returnOnlyMessages": true, "labelListVisibility": true, "messageListVisibility": true,
}

// gmailSendAndWaitOptions are the n8n send-and-wait options this server's
// node reads: the wait limit, the attribution line, and the free-text page's
// labels. responseFormCustomCss is not among them: the response page is
// KilasFlow's own, under its hosted-page policy.
var gmailSendAndWaitOptions = map[string]bool{
	"limitWaitTime": true, "appendAttribution": true, "messageButtonLabel": true,
	"responseFormTitle": true, "responseFormDescription": true, "responseFormButtonLabel": true,
}

// gmailReadFilters are the Get Many filters this server's node applies.
var gmailReadFilters = map[string]bool{
	"q": true, "sender": true, "labelIds": true, "readStatus": true,
	"receivedAfter": true, "receivedBefore": true, "includeSpamTrash": true,
}

// gmailMaxListed mirrors the node's cap on one Get Many.
const gmailMaxListed = 500

// gmailToKilas maps n8n's Gmail node.
//
// The recipient is `sendTo` in n8n's version 2 (a `toList` array in version
// 1) and `to` here. n8n's defaults are not this node's: an export omits a
// parameter still at its default, and n8n's Gmail sends by default (version 1
// even defaults to the draft resource) and sends HTML, where this node gets a
// message and sends text. Options and filters keep n8n's names; the ones this
// node does not read are reported.
func gmailToKilas(node Node) (map[string]any, []Unsupported) {
	parameters, _ := packToKilas(node)
	if parameters == nil {
		parameters = map[string]any{}
	}
	issues := make([]Unsupported, 0)
	versionOne := node.TypeVersion > 0 && node.TypeVersion < 2

	googleSignInToKilas(parameters, node, credentials.GmailOAuthType, never)
	if parameters["authentication"] == nodes.GoogleAuthOAuth2 {
		delete(parameters, "authentication")
	}

	resource := stringParameter(node.Parameters, "resource")
	if resource == "" {
		resource = "message"
		if versionOne {
			resource = "draft"
			issues = append(issues, Unsupported{
				Severity: SeverityLossy, Field: "resource",
				Reason: "this version-1 node names no resource, so it works on n8n's version-1 default, the draft resource; " +
					"it imports as a draft operation",
			})
		}
	}
	operation := stringParameter(node.Parameters, "operation")
	if versionOne && resource == "messageLabel" {
		// The labels of a message were a resource of their own in version 1.
		resource = "message"
		operation = map[string]string{"": "addLabels", "add": "addLabels", "remove": "removeLabels"}[operation]
	}
	if operation == "" {
		operation = gmailDefaultOperations[resource]
	}
	parameters["resource"] = resource
	parameters["operation"] = operation
	if resource != "label" && (operation == "get" || operation == "getAll") {
		// The expressions after the node read a mail by n8n's names.
		parameters["messageFields"] = gmailMessageFields
		if resource == "draft" || (versionOne && resource == "message") {
			// n8n has no Simplify for these, and gives the mail as it reads with
			// Simplify off: from.value, text and html.
			parameters["simple"] = false
		}
	}
	switch operations, known := gmailOperations[resource]; {
	case !known:
		issues = append(issues, Unsupported{
			Severity: SeverityBlocking, Field: "resource",
			Reason: fmt.Sprintf("this server's Gmail node works on messages, threads, drafts and labels, and this node works on %q; "+
				"replace it or rebuild the call as an HTTP Request before activating", resource),
		})
	case !operations[operation]:
		issues = append(issues, Unsupported{
			Severity: SeverityBlocking, Field: "operation",
			Reason: fmt.Sprintf("this server's Gmail node has no %q on %s; "+
				"replace it or rebuild the call as an HTTP Request before activating", operation, resource),
		})
	}

	// The recipient, under this node's name.
	delete(parameters, "sendTo")
	delete(parameters, "toList")
	if sendTo, present := node.Parameters["sendTo"]; present {
		parameters["to"] = fromN8NValue(sendTo)
	} else if list, present := node.Parameters["toList"]; present {
		parameters["to"] = gmailRecipients(list)
	}

	if operation == "send" || operation == "reply" || (resource == "draft" && operation == "create") {
		if versionOne {
			parameters["emailType"] = "text"
			if includeHTML, _ := node.Parameters["includeHtml"].(bool); includeHTML {
				issues = append(issues, Unsupported{
					Severity: SeverityDropped, Field: "htmlMessage",
					Reason: "this node also sent an HTML body; this server's Gmail node sends one body, so the plain-text message is sent",
				})
			}
		} else if stringParameter(node.Parameters, "emailType") == "" {
			// n8n's own default, materialised because this node's is text.
			parameters["emailType"] = "html"
		}
	}
	delete(parameters, "includeHtml")
	delete(parameters, "htmlMessage")

	sendAndWait := resource == "message" && operation == "sendAndWait"
	if sendAndWait {
		issues = append(issues, sendAndWaitToKilas("Gmail", true, node, parameters)...)
	}

	// Version 2's options and version 1's additional fields both land in
	// options, which the node reads.
	carried := map[string]any{}
	oldFilters := map[string]any{}
	for _, collection := range []string{"options", "additionalFields"} {
		options, _ := node.Parameters[collection].(map[string]any)
		delete(parameters, collection)
		for _, key := range sortedKeys(options) {
			value := options[key]
			if value == nil {
				continue
			}
			if versionOne && operation == "getAll" && resource == "message" && (key == "q" || key == "labelIds" || key == "includeSpamTrash") {
				// Version 1 keeps a list's filters among its additional fields.
				oldFilters[key] = deepFromN8NValue(value)
				continue
			}
			if sendAndWait {
				if !gmailSendAndWaitOptions[key] {
					issues = append(issues, Unsupported{
						Severity: SeverityDropped, Field: collection + "." + key,
						Reason: fmt.Sprintf("the n8n send-and-wait option %q has no equivalent in this server's Gmail node and was not carried", key),
					})
					continue
				}
				carried[key] = deepFromN8NValue(value)
				continue
			}
			if key == "format" && versionOne && (value == "resolved" || value == "full") {
				continue // what the node gives, in both
			}
			if key == "appendAttribution" {
				if value != false {
					issues = append(issues, Unsupported{
						Severity: SeverityDropped, Field: collection + "." + key,
						Reason: "n8n appends an attribution line to the mail; this server's Gmail node appends none",
					})
				}
				continue
			}
			if !gmailCarriedOptions[key] {
				issues = append(issues, Unsupported{
					Severity: SeverityDropped, Field: collection + "." + key,
					Reason: fmt.Sprintf("the n8n Gmail option %q has no equivalent in this server's Gmail node and was not carried", key),
				})
				continue
			}
			if list, isList := value.([]any); isList && (key == "ccList" || key == "bccList") {
				value = gmailRecipients(list)
			}
			carried[key] = deepFromN8NValue(value)
		}
	}
	if len(carried) > 0 {
		parameters["options"] = carried
	}
	if len(oldFilters) > 0 {
		parameters["filters"] = oldFilters
	}
	if filters, ok := node.Parameters["filters"].(map[string]any); ok {
		parameters["filters"] = deepFromN8NValue(filters)
		for _, key := range sortedKeys(filters) {
			if filters[key] != nil && !gmailReadFilters[key] {
				issues = append(issues, Unsupported{
					Severity: SeverityDropped, Field: "filters." + key,
					Reason: fmt.Sprintf("the n8n Gmail filter %q is not applied by this server's Gmail node", key),
				})
			}
		}
	}
	if operation == "getAll" {
		returnAll, _ := node.Parameters["returnAll"].(bool)
		if limit, ok := numberParameter(node.Parameters, "limit"); returnAll || (ok && limit > gmailMaxListed) {
			issues = append(issues, Unsupported{
				Severity: SeverityLossy, Field: "limit",
				Reason: fmt.Sprintf("this server's Gmail node lists at most %d results per run, which may be fewer than this node asked for", gmailMaxListed),
			})
		}
	}
	return parameters, issues
}

// sendAndWaitToKilas reads a send-and-wait's response settings, for the node
// named by channel. The approval choices keep n8n's fixed-collection shape,
// which the node reads. On a channel whose node answers by a custom form
// (customForm), the form keeps its definition: the field rows, converted as a
// Form node's are, or the JSON that defines them; a field this server's hosted
// form cannot draw blocks the import by name. On a channel whose node answers
// by approval or free text only, a custom form is refused and its fields go
// with it. Form settings on a node that answers by approval or free text are
// named and dropped.
func sendAndWaitToKilas(channel string, customForm bool, node Node, parameters map[string]any) []Unsupported {
	var issues []Unsupported
	if approval, present := node.Parameters["approvalOptions"]; present {
		parameters["approvalOptions"] = deepFromN8NValue(approval)
	}
	responseType := stringParameter(node.Parameters, "responseType")
	if responseType == "customForm" && !customForm {
		issues = append(issues, Unsupported{
			Severity: SeverityBlocking, Field: "responseType",
			Reason: "this server's " + channel + " send and wait answers by approval or free text, and this node asks for a custom form; " +
				"switch it to free text, or send the form's link with a Wait set to resume on a form, before activating",
		})
	}
	for _, key := range []string{"defineForm", "formFields", "jsonOutput"} {
		if _, present := parameters[key]; present {
			delete(parameters, key)
			if responseType != "customForm" {
				issues = append(issues, Unsupported{
					Severity: SeverityDropped, Field: key,
					Reason: "a custom form's field, which no response type this node has reads; not carried",
				})
			}
		}
	}
	if responseType != "customForm" || !customForm {
		return issues
	}
	define := defaultString(stringParameter(node.Parameters, "defineForm"), "fields")
	parameters["defineForm"] = define
	var rows []any
	switch define {
	case "json":
		value, present := node.Parameters["jsonOutput"]
		if !present || value == nil {
			issues = append(issues, Unsupported{
				Severity: SeverityBlocking, Field: "jsonOutput",
				Reason: "this custom form is defined using JSON and holds no fields; add them before activating",
			})
			return issues
		}
		value, fileIssues := jsonFormFilesToKilas(value)
		issues = append(issues, fileIssues...)
		parameters["jsonOutput"] = fromN8NValue(value)
		literal := false
		if text, isText := value.(string); isText && !strings.HasPrefix(strings.TrimSpace(text), "=") {
			// Literal JSON is checked now; an expression is checked when the
			// node runs, against the data it resolves.
			if err := json.Unmarshal([]byte(strings.TrimSpace(text)), &rows); err != nil {
				issues = append(issues, Unsupported{
					Severity: SeverityBlocking, Field: "jsonOutput",
					Reason: "this custom form's JSON is not an array of field objects; fix it before activating",
				})
			} else {
				literal = true
			}
		} else if list, isList := value.([]any); isList {
			rows = list
			literal = true
		}
		if !literal {
			break
		}
		if len(rows) == 0 {
			issues = append(issues, Unsupported{
				Severity: SeverityBlocking, Field: "jsonOutput",
				Reason: "this custom form's JSON holds no fields, so its answer would carry nothing; add them before activating",
			})
			return issues
		}
		for index, entry := range rows {
			if row, isRow := entry.(map[string]any); isRow {
				issues = append(issues, droppedFormFieldSettings(row, fmt.Sprintf("jsonOutput[%d]", index))...)
			}
		}
		if !keysByFieldName(node) {
			if stripped := gmailStripJSONFieldNames(rows); len(stripped) > 0 {
				parameters["jsonOutput"] = gmailJSONOutput(value, rows)
				issues = append(issues, Unsupported{
					Severity: SeverityLossy, Field: "jsonOutput",
					Reason: fmt.Sprintf("the n8n "+channel+" node keys a custom form's answer by each field's label at this version and ignores its "+
						"fieldName; the fieldName of %s was dropped so the answer keeps n8n's keys, and does not go back out on export",
						quotedList(stripped)),
				})
			}
		}
	case "fields":
		fields, fieldIssues := formFieldsToKilas(node.Parameters["formFields"], "formFields")
		issues = append(issues, fieldIssues...)
		gmailCarryFieldNames(node, fields)
		if len(fields) == 0 {
			issues = append(issues, Unsupported{
				Severity: SeverityBlocking, Field: "formFields",
				Reason: "this custom form has no fields, so its answer would carry nothing; add them before activating",
			})
			return issues
		}
		parameters["formFields"] = map[string]any{"values": fields}
		rows = fields
	default:
		issues = append(issues, Unsupported{
			Severity: SeverityBlocking, Field: "defineForm",
			Reason: fmt.Sprintf("this custom form is defined by %q; this server reads fields or json", define),
		})
		return issues
	}
	for index, entry := range rows {
		row, _ := entry.(map[string]any)
		kind := stringParameter(row, "fieldType")
		if row == nil || kind == "" || webhook.FormFieldKindRendered(kind) {
			continue
		}
		label := defaultString(stringParameter(row, "fieldLabel"), stringParameter(row, "fieldName"))
		at := fmt.Sprintf("formFields.values[%d].fieldType", index)
		if define == "json" {
			at = "jsonOutput"
		}
		issues = append(issues, Unsupported{
			Severity: SeverityBlocking, Field: at,
			Reason: fmt.Sprintf("the custom form's field %q is a %q field, which this server's hosted form cannot show; "+
				"change or remove it before activating", label, kind),
		})
	}
	return issues
}

// The first version of each n8n node whose custom form keys a field's answer by
// its Custom Field Name. Before it the label is the key and the name is not read.
const (
	gmailFieldNameVersion     = 2.3
	emailSendFieldNameVersion = 2.2
)

func keysByFieldName(node Node) bool {
	if node.Type == "n8n-nodes-base.emailSend" {
		return node.TypeVersion >= emailSendFieldNameVersion
	}
	return node.TypeVersion >= gmailFieldNameVersion
}

// gmailCarryFieldNames keeps each field's custom name beside its label, which
// this server's node keys the answer by as n8n does.
func gmailCarryFieldNames(node Node, fields []any) {
	if !keysByFieldName(node) {
		return
	}
	wrapper, _ := node.Parameters["formFields"].(map[string]any)
	rows, _ := wrapper["values"].([]any)
	next := 0
	for _, entry := range rows {
		row, ok := entry.(map[string]any)
		if !ok {
			continue
		}
		// formFieldsToKilas keeps a row in order unless it reads nothing
		// from it; the same test on one row says which rows those are.
		if single, _ := formFieldsToKilas(map[string]any{"values": []any{row}}, ""); len(single) == 0 {
			continue
		}
		if next >= len(fields) {
			return
		}
		field, _ := fields[next].(map[string]any)
		next++
		name := stringParameter(row, "fieldName")
		if field == nil || name == "" || stringParameter(row, "fieldLabel") == "" {
			continue
		}
		switch row["fieldType"] {
		case "html", "hiddenField":
			continue
		}
		field["fieldName"] = fromN8NValue(row["fieldName"])
	}
}

// gmailStripJSONFieldNames removes the custom name from each literal JSON row
// that also has a label, the rows whose answer n8n keys by label before Gmail
// 2.3; this server's form keys by the name whenever a row carries one. A
// hidden field is named by its fieldName at every version, and a block of
// HTML submits nothing, so both keep theirs. It returns the labels of the rows
// it changed.
func gmailStripJSONFieldNames(rows []any) []string {
	var stripped []string
	for _, entry := range rows {
		row, ok := entry.(map[string]any)
		if !ok {
			continue
		}
		switch row["fieldType"] {
		case "hiddenField", "html":
			continue
		}
		label := strings.TrimSpace(textOf(row["fieldLabel"]))
		if label == "" || strings.TrimSpace(textOf(row["fieldName"])) == "" {
			continue
		}
		delete(row, "fieldName")
		stripped = append(stripped, label)
	}
	return stripped
}

// gmailJSONOutput writes changed JSON rows back in the form they came in:
// JSON text for a string, the list itself for a list.
func gmailJSONOutput(original any, rows []any) any {
	if _, isText := original.(string); !isText {
		return rows
	}
	var buffer bytes.Buffer
	encoder := json.NewEncoder(&buffer)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(rows); err != nil {
		return fromN8NValue(original)
	}
	return strings.TrimSpace(buffer.String())
}

// gmailLiteralJSONRows reads a custom form's JSON rows when they are written
// out rather than supplied by an expression.
func gmailLiteralJSONRows(raw any) []any {
	switch typed := raw.(type) {
	case []any:
		return typed
	case string:
		var rows []any
		if err := json.Unmarshal([]byte(strings.TrimSpace(typed)), &rows); err == nil {
			return rows
		}
	}
	return nil
}

// gmailToolToKilas is the Gmail tool's import: the tool form of the base
// node's, refusing a send and wait, which parks a whole run on a person's mail
// and is nothing a tool call can answer its agent with.
func gmailToolToKilas(node Node) (map[string]any, []Unsupported) {
	parameters, issues := toolFormToKilas(mapping{toKilas: gmailToKilas})(node)
	// A model reads the mail as it is: the same parts twice only cost tokens.
	delete(parameters, "messageFields")
	if parameters["resource"] == "draft" {
		delete(parameters, "simple")
	}
	if stringParameter(node.Parameters, "operation") == "sendAndWait" {
		issues = append(issues, Unsupported{
			Severity: SeverityBlocking, Field: "operation",
			Reason: "a send and wait cannot run as an agent's tool here: the agent would wait on a person's mail; " +
				"move it into the workflow as a Gmail node before activating",
		})
	}
	return parameters, issues
}

// telegramToolToKilas is the Telegram tool's import: the tool form of the
// base node's, refusing a send and wait, which parks a whole run on a
// person's answer and is nothing a tool call can answer its agent with.
func telegramToolToKilas(node Node) (map[string]any, []Unsupported) {
	parameters, issues := toolFormToKilas(mapping{toKilas: telegramToKilas})(node)
	if stringParameter(node.Parameters, "operation") == "sendAndWait" {
		issues = append(issues, Unsupported{
			Severity: SeverityBlocking, Field: "operation",
			Reason: "a send and wait cannot run as an agent's tool here: the agent would wait on a person's answer; " +
				"move it into the workflow as a Telegram node before activating",
		})
	}
	return parameters, issues
}

// gmailWriteFieldNames puts back the custom names gmailCarryFieldNames kept:
// formFieldsToN8N writes one row for each row it is given, in order.
func gmailWriteFieldNames(raw any, values []any) {
	wrapper, _ := raw.(map[string]any)
	rows, _ := wrapper["values"].([]any)
	next := 0
	for _, entry := range rows {
		row, ok := entry.(map[string]any)
		if !ok {
			continue
		}
		if next >= len(values) {
			return
		}
		written, _ := values[next].(map[string]any)
		next++
		// A name is text or, carried from an n8n expression, an
		// expression; either goes back out.
		if name := row["fieldName"]; gmailFormValueSet(name) && written != nil {
			if _, named := written["fieldName"]; !named {
				written["fieldName"] = toN8NValue(row["fieldName"])
			}
		}
	}
}

// gmailMinimumExportVersion and emailSendMinimumExportVersion write a custom form
// whose fields carry custom names at the first version whose form keys an answer
// by them: at an older one n8n would key it by label and the workflow reading the
// names would read nothing.
func gmailMinimumExportVersion(node workflow.Node) float64 {
	if namesFormFields(node) {
		return gmailFieldNameVersion
	}
	return 0
}

func emailSendMinimumExportVersion(node workflow.Node) float64 {
	if stringParameter(node.Parameters, "operation") == "sendAndWait" && namesFormFields(node) {
		return emailSendFieldNameVersion
	}
	return 0
}

// namesFormFields reports a custom form with a field that has both a label and a
// custom name.
func namesFormFields(node workflow.Node) bool {
	wrapper, _ := node.Parameters["formFields"].(map[string]any)
	rows, _ := wrapper["values"].([]any)
	if stringParameter(node.Parameters, "defineForm") == "json" {
		rows = gmailLiteralJSONRows(node.Parameters["jsonOutput"])
	}
	for _, entry := range rows {
		row, _ := entry.(map[string]any)
		if gmailFormValueSet(row["fieldName"]) && gmailFormValueSet(row["fieldLabel"]) &&
			row["fieldType"] != "hiddenField" && row["fieldType"] != "html" {
			return true
		}
	}
	return false
}

// gmailFormValueSet reports a field setting that holds something: text that
// is not blank, or an expression.
func gmailFormValueSet(value any) bool {
	if text, isText := value.(string); isText {
		return strings.TrimSpace(text) != ""
	}
	return value != nil
}

// gmailRecipients joins version 1's recipient list into one address line.
func gmailRecipients(value any) any {
	list, ok := value.([]any)
	if !ok {
		return fromN8NValue(value)
	}
	addresses := make([]string, 0, len(list))
	for _, entry := range list {
		if text, isText := entry.(string); isText && strings.TrimSpace(text) != "" {
			addresses = append(addresses, strings.TrimSpace(text))
		}
	}
	return strings.Join(addresses, ", ")
}

// gmailMessageFields is the Message fields setting of an import: n8n's names
// for the parts of a mail.
const gmailMessageFields = "detailed"

// gmailTriggerToKilas carries the trigger's parameters, whose names are n8n's.
func gmailTriggerToKilas(node Node) (map[string]any, []Unsupported) {
	parameters, issues := packToKilas(node)
	if parameters == nil {
		parameters = map[string]any{}
	}
	parameters["messageFields"] = gmailMessageFields
	googleSignInToKilas(parameters, node, credentials.GmailOAuthType, never)
	return parameters, issues
}

// gmailTriggerToN8N writes the trigger back, but for the setting that says
// which names a mail's parts come under.
func gmailTriggerToN8N(node workflow.Node) (map[string]any, []Lossy) {
	parameters, issues := packToN8N(node)
	delete(parameters, "messageFields")
	return parameters, issues
}

// gmailToN8N writes the node back in n8n's version 2 shape.
func gmailToN8N(node workflow.Node) (map[string]any, []Lossy) {
	parameters, _ := packToN8N(node)
	if parameters == nil {
		parameters = map[string]any{}
	}
	delete(parameters, "messageFields")
	for _, collection := range []string{"options", "filters", "approvalOptions"} {
		if nested, present := parameters[collection]; present {
			parameters[collection] = deepToN8NValue(nested)
		}
	}
	if _, present := node.Parameters["formFields"]; present {
		// A custom form's rows go out as a Form node's do, with each
		// field's custom name beside its label.
		delete(parameters, "formFields")
		if values := formFieldsToN8N(node.Parameters["formFields"]); len(values) > 0 {
			gmailWriteFieldNames(node.Parameters["formFields"], values)
			parameters["formFields"] = map[string]any{"values": values}
		}
	}
	if value, present := parameters["jsonOutput"]; present {
		parameters["jsonOutput"] = jsonFormFilesToN8N(value)
	}
	issues := multipleChoiceLossy(node, "Gmail", gmailFieldNameVersion)
	resource := stringParameter(node.Parameters, "resource")
	if resource == "" {
		resource = "message"
	}
	operation := stringParameter(node.Parameters, "operation")
	if operation == "" {
		// This node's default; n8n's is send.
		operation = "get"
		parameters["operation"] = operation
	}
	if resource == "draft" && (operation == "get" || operation == "getAll") {
		delete(parameters, "simple")
		if simple, set := node.Parameters["simple"]; simple != false && (set || node.Type == GmailNodeType) {
			issues = append(issues, Lossy{
				Severity: SeverityLossy, Field: "simple",
				Reason: "n8n gives every draft as this node does with Simplify off: a later node that reads From or To has to read from and to there",
			})
		}
	}
	if to, present := parameters["to"]; present {
		delete(parameters, "to")
		if resource == "draft" {
			// A draft's recipient is one of n8n's draft options.
			options := copyOptions(parameters["options"])
			if _, named := options["sendTo"]; !named {
				options["sendTo"] = to
			}
			parameters["options"] = options
		} else {
			parameters["sendTo"] = to
		}
	}
	if operation == "send" || operation == "reply" || (resource == "draft" && operation == "create") {
		if _, present := parameters["emailType"]; !present {
			// This node's default; n8n's is html.
			parameters["emailType"] = "text"
		}
	}
	if (resource == "message" || resource == "thread") && (operation == "send" || operation == "reply") {
		// n8n appends an attribution line to a sent mail from 2.1 unless told
		// not to; this node sends none, so the export says not to.
		options := copyOptions(parameters["options"])
		options["appendAttribution"] = false
		parameters["options"] = options
	}
	return parameters, issues
}

// multipleChoiceLossy names the multiple-choice dropdowns of a custom form
// written at the version since. From there n8n's custom form follows the
// Form node's 2.5 fields, which no longer offer a dropdown's Multiple Choice
// switch, so n8n's editor neither shows nor keeps it. The form goes out at
// since when it was imported there or its fields carry custom names; a form
// defined using JSON is not shown through the editor's fields and keeps it.
func multipleChoiceLossy(node workflow.Node, channel string, since float64) []Lossy {
	if stringParameter(node.Parameters, "defineForm") == "json" {
		return nil
	}
	if node.TypeVersion.Float() != since && !namesFormFields(node) {
		return nil
	}
	wrapper, _ := node.Parameters["formFields"].(map[string]any)
	rows, _ := wrapper["values"].([]any)
	var issues []Lossy
	for index, entry := range rows {
		row, _ := entry.(map[string]any)
		if row["fieldType"] != "dropdown" || row["multiselect"] != true {
			continue
		}
		issues = append(issues, Lossy{
			Severity: SeverityLossy, Field: fmt.Sprintf("formFields.values[%d].multiselect", index),
			Reason: fmt.Sprintf("the field %q is a multiple-choice dropdown; this form goes out at %s %g, whose custom form "+
				"has no Multiple choice switch, so n8n's editor drops it: make it a Checkboxes field instead", textOf(row["fieldLabel"]), channel, since),
		})
	}
	return issues
}

func copyOptions(raw any) map[string]any {
	options, _ := raw.(map[string]any)
	copied := make(map[string]any, len(options)+1)
	for key, value := range options {
		copied[key] = value
	}
	return copied
}

// sortedToolVariantKeys lists the base types with a tool form, in order.
func sortedToolVariantKeys() []string {
	keys := make([]string, 0, len(toolVariants))
	for key := range toolVariants {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

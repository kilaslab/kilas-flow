package n8n

import (
	"fmt"
	"maps"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// YouTube (n8n-nodes-base.youTube, version 1). The native node reads n8n's own
// resource, operation and parameter names, so the translators carry the
// parameters across as they are and write down the defaults an export leaves
// out. n8n's channel update and banner upload, and any filter, option or field
// the native node does not apply to an operation, make the source node arrive
// as the unsupported placeholder with the reason naming it.

// YouTubeNodeType is the YouTube node's canonical type, mirrored from the
// nodes package as every other type here is.
// TestYouTubeImportAgreesWithTheNode keeps the two in step.
const YouTubeNodeType = "kilasflow.youTube"

const youTubeRefusalTail = "; it was imported as an unsupported placeholder so the workflow does not change a channel, video or playlist other than how it was written to"

// n8n's defaults for the YouTube node, which an export leaves out.
const (
	youTubeDefaultResource = "channel"
	youTubeDefaultLimit    = 25
)

var (
	// youTubeOperations are the resource and operation pairs the native node
	// runs, and youTubeDefaultOperation n8n's default operation per resource.
	youTubeOperations = map[string]map[string]bool{
		"channel":       {"get": true, "getAll": true},
		"playlist":      {"create": true, "delete": true, "get": true, "getAll": true, "update": true},
		"playlistItem":  {"add": true, "delete": true, "get": true, "getAll": true},
		"video":         {"delete": true, "get": true, "getAll": true, "rate": true, "update": true, "upload": true},
		"videoCategory": {"getAll": true},
	}
	youTubeDefaultOperation = map[string]string{
		"channel": "getAll", "playlist": "getAll", "playlistItem": "add", "video": "getAll", "videoCategory": "getAll",
	}

	// youTubeVideoWrite are the members of an upload's options and an update's
	// updateFields.
	youTubeVideoWrite = map[string]bool{
		"defaultLanguage": true, "description": true, "embeddable": true, "license": true, "notifySubscribers": true,
		"privacyStatus": true, "publicStatsViewable": true, "publishAt": true, "recordingDate": true,
		"selfDeclaredMadeForKids": true, "tags": true,
	}

	// youTubeCollections are the members of each collection the native node
	// applies, by resource and operation.
	youTubeCollections = map[string]map[string]map[string]map[string]bool{
		"channel": {
			"getAll": {
				"filters": {"categoryId": true, "forUsername": true, "id": true, "managedByMe": true},
				"options": {"h1": true, "hl": true, "onBehalfOfContentOwner": true},
			},
		},
		"playlist": {
			"create": {"options": {
				"description": true, "privacyStatus": true, "tags": true, "defaultLanguage": true,
				"onBehalfOfContentOwner": true, "onBehalfOfContentOwnerChannel": true,
			}},
			"get":    {"options": {"onBehalfOfContentOwner": true, "onBehalfOfContentOwnerChannel": true}},
			"getAll": {"filters": {"channelId": true, "id": true}, "options": {"onBehalfOfContentOwner": true, "onBehalfOfContentOwnerChannel": true}},
			"update": {"updateFields": {
				"defaultLanguage": true, "description": true, "onBehalfOfContentOwner": true, "privacyStatus": true, "tags": true,
			}},
			"delete": {"options": {"onBehalfOfContentOwner": true}},
		},
		"playlistItem": {
			"add":    {"options": {"endAt": true, "note": true, "onBehalfOfContentOwner": true, "position": true, "startAt": true}},
			"get":    {"options": {"onBehalfOfContentOwner": true}},
			"getAll": {"options": {"onBehalfOfContentOwner": true}},
			"delete": {"options": {"onBehalfOfContentOwner": true}},
		},
		"video": {
			"get": {"options": {"onBehalfOfContentOwner": true}},
			"getAll": {
				"filters": {
					"channelId": true, "forDeveloper": true, "publishedAfter": true, "publishedBefore": true, "q": true,
					"regionCode": true, "relatedToVideoId": true, "videoCategoryId": true, "videoSyndicated": true, "videoType": true,
				},
				"options": {"order": true, "safeSearch": true},
			},
			"update": {"updateFields": withKeys(youTubeVideoWrite, "onBehalfOfContentOwner")},
			"upload": {"options": youTubeVideoWrite},
			"delete": {"options": {"onBehalfOfContentOwner": true}},
		},
	}

	// youTubeTopLevel are the parameters the native node reads at its top level.
	youTubeTopLevel = map[string]bool{
		"resource": true, "operation": true, "channelId": true, "playlistId": true, "playlistItemId": true, "videoId": true,
		"title": true, "regionCode": true, "categoryId": true, "binaryProperty": true, "rating": true, "part": true,
		"returnAll": true, "limit": true, "filters": true, "options": true, "updateFields": true,
	}

	// youTubeUsesPart are the operations n8n reads Fields (part) for.
	youTubeUsesPart = map[string]map[string]bool{
		"channel": {"get": true, "getAll": true}, "playlist": {"get": true, "getAll": true},
		"playlistItem": {"get": true, "getAll": true}, "video": {"get": true},
	}

	// youTubeUpdateSwitches are the video update fields n8n sends only when
	// they are on: one it holds as off is never sent, so the import leaves it
	// out rather than have the native node switch the video's setting off.
	youTubeUpdateSwitches = []string{"embeddable", "publicStatsViewable", "selfDeclaredMadeForKids"}
)

// youTubeSelection reads the node's resource and operation with n8n's
// defaults, and says whether either is an expression.
func youTubeSelection(node Node) (resource, operation string, expression bool) {
	resource, resourceIsExpression := chatSelector(node, "resource", youTubeDefaultResource)
	if resourceIsExpression {
		return "", "", true
	}
	operation, operationIsExpression := chatSelector(node, "operation", youTubeDefaultOperation[resource])
	return resource, operation, operationIsExpression
}

// refuseUnsupportedYouTube names what the native node does not do: n8n's
// channel update and banner upload, a resource it does not know, and a
// filter, option or field it does not apply to the operation.
func refuseUnsupportedYouTube(node Node) string {
	const runs = "it reads channels; creates, reads, lists, updates and deletes playlists; adds, reads, lists and deletes playlist items; " +
		"reads, searches, updates, uploads, rates and deletes videos; and lists video categories"
	resource, operation, expression := youTubeSelection(node)
	if expression {
		return ""
	}
	if youTubeOperations[resource] == nil {
		return fmt.Sprintf("this YouTube node works on the %s resource, which KilasFlow's YouTube node does not: %s", resource, runs) + youTubeRefusalTail
	}
	if !youTubeOperations[resource][operation] {
		return fmt.Sprintf("this YouTube node runs %s: %s, which KilasFlow's YouTube node does not: %s", resource, operation, runs) + youTubeRefusalTail
	}
	for _, collection := range []string{"filters", "options", "updateFields"} {
		if unknown := unknownKeys(node.Parameters[collection], youTubeCollections[resource][operation][collection]); len(unknown) > 0 {
			return fmt.Sprintf("this YouTube node sets %s.%s, which KilasFlow's YouTube node does not apply to %s: %s",
				collection, strings.Join(unknown, ", "+collection+"."), resource, operation) + youTubeRefusalTail
		}
	}
	return ""
}

// youTubeToKilas carries the parameters across under their own names, with
// every expression marked however deep it sits, and writes down the defaults
// an export leaves out so the native node never leans on sharing them.
func youTubeToKilas(node Node) (map[string]any, []Unsupported) {
	parameters := make(map[string]any, len(node.Parameters)+4)
	issues := make([]Unsupported, 0)
	for _, key := range sortedKeys(node.Parameters) {
		if !youTubeTopLevel[key] {
			issues = append(issues, Unsupported{
				Severity: SeverityDropped, Field: key,
				Reason: fmt.Sprintf("the YouTube node does not read a parameter named %s, so it was left behind", key),
			})
			continue
		}
		parameters[key] = fromN8NTree(node.Parameters[key])
	}
	resource, operation, expression := youTubeSelection(node)
	if expression {
		return parameters, issues
	}
	if _, present := parameters["resource"]; !present {
		parameters["resource"] = resource
	}
	if _, present := parameters["operation"]; !present {
		parameters["operation"] = operation
	}
	if youTubeUsesPart[resource][operation] {
		if _, present := parameters["part"]; !present {
			parameters["part"] = []any{"*"}
		}
	}
	if operation == "getAll" {
		if _, present := parameters["returnAll"]; !present {
			parameters["returnAll"] = false
		}
		if returnAll, _ := parameters["returnAll"].(bool); !returnAll {
			if _, present := parameters["limit"]; !present {
				parameters["limit"] = float64(youTubeDefaultLimit)
			}
		}
	}
	if resource != "video" {
		return parameters, issues
	}
	switch operation {
	case "upload":
		if _, present := parameters["binaryProperty"]; !present {
			parameters["binaryProperty"] = "data"
		}
	case "update":
		if fields, isMap := parameters["updateFields"].(map[string]any); isMap {
			for _, key := range youTubeUpdateSwitches {
				if on, isBool := fields[key].(bool); isBool && !on {
					delete(fields, key)
				}
			}
		}
		if youTubeBlank(node.Parameters["categoryId"]) {
			// YouTube refuses a video's snippet without its category, in n8n
			// too. The import does not invent one: the node is kept, and says
			// what it needs.
			issues = append(issues, Unsupported{
				Severity: SeverityBlocking, Field: "categoryId",
				Reason: "this YouTube video update has no category, which YouTube needs to update a video's title; set categoryId before activating",
			})
		}
	}
	return parameters, issues
}

// youTubeToN8N writes the parameters back as n8n saves them: expressions with
// their `=`, and n8n's defaults left out, so a workflow that came in from n8n
// goes back out as it was.
func youTubeToN8N(node workflow.Node) (map[string]any, []Lossy) {
	parameters := make(map[string]any, len(node.Parameters))
	for key, value := range node.Parameters {
		parameters[key] = toN8NTree(value)
	}
	resource, _ := parameters["resource"].(string)
	if resource == "" {
		resource = youTubeDefaultResource
	}
	if operation, isText := parameters["operation"].(string); isText {
		if youTubeOperations[resource][operation] {
			read := map[string]map[string]bool{"filters": nil, "options": nil, "updateFields": nil}
			maps.Copy(read, youTubeCollections[resource][operation])
			keepRead(parameters, nil, read)
		}
		if operation == youTubeDefaultOperation[resource] {
			delete(parameters, "operation")
		}
	}
	if resource == youTubeDefaultResource {
		delete(parameters, "resource")
	}
	if returnAll, isBool := parameters["returnAll"].(bool); isBool && !returnAll {
		delete(parameters, "returnAll")
	}
	switch limit := parameters["limit"].(type) {
	case float64:
		if limit == youTubeDefaultLimit {
			delete(parameters, "limit")
		}
	case int:
		if limit == youTubeDefaultLimit {
			delete(parameters, "limit")
		}
	}
	if part, isList := parameters["part"].([]any); isList && len(part) == 1 && part[0] == "*" {
		delete(parameters, "part")
	}
	if binaryProperty, isText := parameters["binaryProperty"].(string); isText && binaryProperty == "data" {
		delete(parameters, "binaryProperty")
	}
	var lossy []Lossy
	if fields, isMap := parameters["updateFields"].(map[string]any); isMap && resource == "video" {
		for _, key := range youTubeUpdateSwitches {
			if fields[key] == false {
				lossy = append(lossy, Lossy{
					Severity: SeverityLossy, Field: "updateFields." + key,
					Reason: "this switches the setting off on YouTube; n8n's YouTube node sends it only when it is on, so the video keeps what it has",
				})
			}
		}
		if _, present := fields["onBehalfOfContentOwner"]; present {
			lossy = append(lossy, Lossy{
				Severity: SeverityLossy, Field: "updateFields.onBehalfOfContentOwner",
				Reason: "n8n's YouTube node offers no content owner on a video update; n8n will not send it",
			})
		}
	}
	return parameters, lossy
}

// youTubeBlank reports a parameter that is absent, empty, or an expression
// with nothing in it.
func youTubeBlank(value any) bool {
	if value == nil {
		return true
	}
	text, isText := value.(string)
	return isText && strings.TrimSpace(strings.TrimPrefix(text, "=")) == ""
}

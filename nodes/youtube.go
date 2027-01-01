package nodes

import (
	"fmt"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/expression"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// The YouTube node: YouTube Data API v3 under n8n's resource, operation and
// parameter names, signed with n8n's youTubeOAuth2Api credential type. The
// executor is in youtube_exec.go.
const (
	YouTubeExecutorID = "core.youTube"
	YouTubeNodeType   = "kilasflow.youTube"
	// YouTubeCredentialType is n8n's ID for it.
	YouTubeCredentialType = "youTubeOAuth2Api"
)

// youTubeOperations are the resource and operation pairs the node runs. n8n's
// channel update and banner upload are not among them.
var youTubeOperations = map[string]map[string]bool{
	"channel":       {"get": true, "getAll": true},
	"playlist":      {"create": true, "delete": true, "get": true, "getAll": true, "update": true},
	"playlistItem":  {"add": true, "delete": true, "get": true, "getAll": true},
	"video":         {"delete": true, "get": true, "getAll": true, "rate": true, "update": true, "upload": true},
	"videoCategory": {"getAll": true},
}

// youTubeDefaultRating is the rating of a step that stores none, in the form
// and in the run.
const youTubeDefaultRating = "like"

// youTubeDefaultOperation is n8n's default operation for each resource, which
// an export leaves out.
var youTubeDefaultOperation = map[string]string{
	"channel": "getAll", "playlist": "getAll", "playlistItem": "add", "video": "getAll", "videoCategory": "getAll",
}

// YouTubeSupports reports whether the node runs a resource and operation. The
// importer's list is kept equal to this one by a test.
func YouTubeSupports(resource, operation string) bool {
	return youTubeOperations[resource][operation]
}

// YouTubeDefaultOperation is n8n's default operation for a resource.
func YouTubeDefaultOperation(resource string) string {
	return youTubeDefaultOperation[resource]
}

// youTubeFieldsRead are the members of each collection an operation applies,
// by resource, operation and collection. A member outside its list fails the
// item by name rather than being left out of the request.
var youTubeFieldsRead = map[string]map[string]map[string]map[string]bool{
	"channel": {
		"get": {},
		"getAll": {
			"filters": {"categoryId": true, "forUsername": true, "id": true, "managedByMe": true},
			// n8n names the language option h1 (for the API's hl); both are read.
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
		"add": {"options": {
			"endAt": true, "note": true, "onBehalfOfContentOwner": true, "position": true, "startAt": true,
		}},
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
		// YouTube's update takes a content owner too; n8n's does not offer it.
		"update": {"updateFields": youTubeWith(youTubeVideoWriteFields, "onBehalfOfContentOwner")},
		"upload": {"options": youTubeVideoWriteFields},
		"delete": {"options": {"onBehalfOfContentOwner": true}},
		"rate":   {},
	},
	"videoCategory": {"getAll": {}},
}

// youTubeVideoWriteFields are the video fields an upload's Options and an
// update's Update Fields offer.
var youTubeVideoWriteFields = map[string]bool{
	"defaultLanguage": true, "description": true, "embeddable": true, "license": true, "notifySubscribers": true,
	"privacyStatus": true, "publicStatsViewable": true, "publishAt": true, "recordingDate": true,
	"selfDeclaredMadeForKids": true, "tags": true,
}

func youTubeWith(base map[string]bool, keys ...string) map[string]bool {
	out := make(map[string]bool, len(base)+len(keys))
	for key := range base {
		out[key] = true
	}
	for _, key := range keys {
		out[key] = true
	}
	return out
}

// YouTubeFieldsRead returns the members of a collection (filters, options or
// updateFields) the node applies for a resource and operation.
func YouTubeFieldsRead(resource, operation, collection string) map[string]bool {
	return youTubeFieldsRead[resource][operation][collection]
}

// youTubeShownFor shows a property for the resources and operations named;
// the two lists are ANDed, and the entries within each ORed.
func youTubeShownFor(resources []string, operations ...string) []node.VisibilityCondition {
	conditions := make([]node.VisibilityCondition, 0, len(resources)+len(operations))
	for _, resource := range resources {
		conditions = append(conditions, node.VisibilityCondition{Key: "resource", Equals: resource})
	}
	for _, operation := range operations {
		conditions = append(conditions, node.VisibilityCondition{Key: "operation", Equals: operation})
	}
	return conditions
}

func youTubePrivacyOptions() []node.PropertyOption {
	return []node.PropertyOption{
		{Label: "Private", Value: "private"}, {Label: "Public", Value: "public"}, {Label: "Unlisted", Value: "unlisted"},
	}
}

// youTubeVideoFields are the members of a video upload's Options and a video
// update's Update Fields, under n8n's keys.
func youTubeVideoFields(update bool) []node.PropertyDefinition {
	fields := []node.PropertyDefinition{
		{Key: "defaultLanguage", Label: "Default language", Kind: node.PropertyString,
			Description: "The language of the title and description, as a language code such as en or id."},
		{Key: "description", Label: "Description", Kind: node.PropertyString, TypeOptions: &node.TypeOptions{Rows: 3}},
		{Key: "embeddable", Label: "Embeddable", Kind: node.PropertyBoolean, Default: false,
			Description: "Whether the video may be embedded on other websites."},
		{Key: "license", Label: "License", Kind: node.PropertyOptions,
			Options: []node.PropertyOption{{Label: "Creative Commons", Value: "creativeCommon"}, {Label: "YouTube", Value: "youtube"}}},
		{Key: "privacyStatus", Label: "Privacy status", Kind: node.PropertyOptions, Options: youTubePrivacyOptions()},
		{Key: "publicStatsViewable", Label: "Public stats viewable", Kind: node.PropertyBoolean, Default: true},
		{Key: "publishAt", Label: "Publish at", Kind: node.PropertyDateTime,
			Description: "When a private video becomes public. A time without an offset is read in the workflow's time zone."},
		{Key: "recordingDate", Label: "Recording date", Kind: node.PropertyDateTime},
		{Key: "selfDeclaredMadeForKids", Label: "Self declared made for kids", Kind: node.PropertyBoolean, Default: false},
		{Key: "tags", Label: "Tags", Kind: node.PropertyString, Description: "Keyword tags, separated by commas."},
	}
	if !update {
		fields = append(fields, node.PropertyDefinition{Key: "notifySubscribers", Label: "Notify subscribers", Kind: node.PropertyBoolean, Default: false,
			Description: "Whether the channel's subscribers are told about the new video. Off unless set."})
	} else {
		fields = append(fields, node.PropertyDefinition{Key: "notifySubscribers", Label: "Notify subscribers", Kind: node.PropertyBoolean, Default: false,
			Description: "YouTube tells subscribers only about an upload, so this changes nothing for an update."})
	}
	return fields
}

func youTubeNode() node.Definition {
	all := func(operations ...string) []node.VisibilityCondition { return youTubeShownFor(nil, operations...) }
	return node.Definition{
		Type:        YouTubeNodeType,
		Version:     workflow.V(1),
		DisplayName: "YouTube",
		Description: "Uploads, finds, reads, updates, rates and deletes YouTube videos, manages playlists and their items, and reads channels and video categories.",
		Category:    "Marketing",
		Group:       []node.NodeGroup{node.GroupOutput},
		Icon:        &node.NodeIcon{Light: "builtin:square-play"},
		IconColor:   "#ff0000",
		Subtitle:    "{{ $parameter.operation }}: {{ $parameter.resource }}",
		Inputs:      mainInput(),
		Outputs:     mainOutput(),
		Credentials: []node.CredentialRequirement{{Type: YouTubeCredentialType, Required: true}},
		Parameters: []node.PropertyDefinition{
			{
				Key: "resource", Label: "Resource", Kind: node.PropertyOptions, Default: "channel",
				Options: []node.PropertyOption{
					{Label: "Channel", Value: "channel"},
					{Label: "Playlist", Value: "playlist"},
					{Label: "Playlist item", Value: "playlistItem"},
					{Label: "Video", Value: "video"},
					{Label: "Video category", Value: "videoCategory"},
				},
			},
			{
				Key: "operation", Label: "Operation", Kind: node.PropertyOptions, Default: "getAll",
				Options: offeredBy(operationLists(youTubeOperations), []node.PropertyOption{
					{Label: "Add", Value: "add"},
					{Label: "Create", Value: "create"},
					{Label: "Delete", Value: "delete"},
					{Label: "Get", Value: "get"},
					{Label: "Get many", Value: "getAll"},
					{Label: "Rate", Value: "rate"},
					{Label: "Update", Value: "update"},
					{Label: "Upload", Value: "upload"},
				}),
			},
			{
				Key: "channelId", Label: "Channel ID", Kind: node.PropertyString, Required: true,
				VisibleWhen: youTubeShownFor([]string{"channel"}, "get"),
			},
			{
				// Not Required, which would ask for it where the form shows it
				// and nothing reads it: see youTubeNeeds.
				Key: "playlistId", Label: "Playlist ID", Kind: node.PropertyString,
				Description: "The playlist to read, change or delete, or to add an item to or list the items of. " +
					"Not needed to get many playlists, or to get or delete a playlist item.",
				VisibleWhen: youTubeShownFor([]string{"playlist", "playlistItem"}, "get", "update", "delete", "add", "getAll"),
			},
			{
				Key: "playlistItemId", Label: "Playlist item ID", Kind: node.PropertyString, Required: true,
				VisibleWhen: youTubeShownFor([]string{"playlistItem"}, "get", "delete"),
			},
			{
				Key: "videoId", Label: "Video ID", Kind: node.PropertyString,
				Description: "Not needed to get or delete a playlist item.",
				VisibleWhen: youTubeShownFor([]string{"video", "playlistItem"}, "get", "update", "delete", "rate", "add"),
			},
			{
				Key: "title", Label: "Title", Kind: node.PropertyString, Required: true,
				VisibleWhen: youTubeShownFor([]string{"playlist", "video"}, "create", "update", "upload"),
			},
			{
				Key: "regionCode", Label: "Region code", Kind: node.PropertyString,
				Description: "A two-letter country code such as US. Video category: the region whose categories are listed (required). " +
					"Video Upload and Update: only which region's categories the editor offers; it is not sent.",
				VisibleWhen: all("upload", "update", "getAll"),
			},
			{
				Key: "categoryId", Label: "Category ID", Kind: node.PropertyString,
				Description: "The video's category, such as 22 for People & Blogs. YouTube needs it to update a video's title and description.",
				VisibleWhen: youTubeShownFor([]string{"video"}, "upload", "update"),
			},
			{
				Key: "binaryProperty", Label: "Input binary field", Kind: node.PropertyString, Required: true, Default: "data",
				Description: "The item's binary field that holds the video file.",
				VisibleWhen: youTubeShownFor([]string{"video"}, "upload"),
			},
			{
				Key: "rating", Label: "Rating", Kind: node.PropertyOptions, Required: true, Default: youTubeDefaultRating,
				Options: []node.PropertyOption{
					{Label: "Dislike", Value: "dislike"}, {Label: "Like", Value: "like"}, {Label: "None", Value: "none"},
				},
				Description: "None removes the signed-in account's rating.",
				VisibleWhen: youTubeShownFor([]string{"video"}, "rate"),
			},
			{
				Key: "part", Label: "Fields", Kind: node.PropertyMultiOptions, Default: []any{"*"},
				Options: []node.PropertyOption{
					{Label: "All", Value: "*"},
					{Label: "Branding settings", Value: "brandingSettings"},
					{Label: "Content details", Value: "contentDetails"},
					{Label: "Content owner details", Value: "contentOwnerDetails"},
					{Label: "ID", Value: "id"},
					{Label: "Live streaming details", Value: "liveStreamingDetails"},
					{Label: "Localizations", Value: "localizations"},
					{Label: "Player", Value: "player"},
					{Label: "Recording details", Value: "recordingDetails"},
					{Label: "Snippet", Value: "snippet"},
					{Label: "Statistics", Value: "statistics"},
					{Label: "Status", Value: "status"},
					{Label: "Topic details", Value: "topicDetails"},
				},
				Description: "The parts of each resource the answer holds; * is every part the resource has. Not used by a video Get many, which searches.",
				VisibleWhen: youTubeShownFor([]string{"channel", "playlist", "playlistItem", "video"}, "get", "getAll"),
			},
			{
				Key: "returnAll", Label: "Return all", Kind: node.PropertyBoolean, Default: false,
				VisibleWhen: all("getAll"),
			},
			{
				Key: "limit", Label: "Limit", Kind: node.PropertyNumber, Default: 25,
				Description: "How many to return at most. More than 50 are read a page at a time.",
				VisibleWhen: []node.VisibilityCondition{{Key: "operation", Equals: "getAll"}, {Key: "returnAll", Equals: false}},
			},
			{
				Key: "filters", Label: "Filters", Kind: node.PropertyCollection,
				Description: "Channel Get many: categoryId, forUsername, id, managedByMe. Playlist Get many: channelId, id. " +
					"Video Get many (a search): any filter searches all of YouTube instead of the signed-in account's own videos.",
				VisibleWhen: youTubeShownFor([]string{"channel", "playlist", "video"}, "getAll"),
				Fields: []node.PropertyDefinition{
					{Key: "categoryId", Label: "Category ID", Kind: node.PropertyString},
					{Key: "channelId", Label: "Channel ID", Kind: node.PropertyString},
					{Key: "forDeveloper", Label: "For developer", Kind: node.PropertyBoolean, Default: false,
						Description: "Only videos uploaded through this application's Google Cloud project."},
					{Key: "forUsername", Label: "For username", Kind: node.PropertyString},
					{Key: "id", Label: "ID", Kind: node.PropertyString, Description: "IDs separated by commas."},
					{Key: "managedByMe", Label: "Managed by me", Kind: node.PropertyBoolean, Default: false},
					{Key: "publishedAfter", Label: "Published after", Kind: node.PropertyDateTime},
					{Key: "publishedBefore", Label: "Published before", Kind: node.PropertyDateTime},
					{Key: "q", Label: "Query", Kind: node.PropertyString},
					{Key: "regionCode", Label: "Region code", Kind: node.PropertyString},
					{Key: "relatedToVideoId", Label: "Related to video ID", Kind: node.PropertyString},
					{Key: "videoCategoryId", Label: "Video category ID", Kind: node.PropertyString},
					{Key: "videoSyndicated", Label: "Video syndicated", Kind: node.PropertyBoolean, Default: false,
						Description: "Only videos that can be played outside youtube.com."},
					{Key: "videoType", Label: "Video type", Kind: node.PropertyOptions,
						Options: []node.PropertyOption{{Label: "Any", Value: "any"}, {Label: "Episode", Value: "episode"}, {Label: "Movie", Value: "movie"}}},
				},
			},
			{
				Key: "options", Label: "Options", Kind: node.PropertyCollection,
				Description: "Each operation reads the options that apply to it; one that does not apply fails the item by name.",
				VisibleWhen: all("get", "getAll", "create", "delete", "add", "upload"),
				Fields: append(youTubeVideoFields(false),
					node.PropertyDefinition{Key: "endAt", Label: "End at", Kind: node.PropertyString,
						Description: "Playlist item: when the video stops playing in the playlist."},
					node.PropertyDefinition{Key: "hl", Label: "Language", Kind: node.PropertyString,
						Description: "Channel Get many: the language localized metadata is answered in."},
					node.PropertyDefinition{Key: "note", Label: "Note", Kind: node.PropertyString,
						Description: "Playlist item: a note of up to 280 characters."},
					node.PropertyDefinition{Key: "onBehalfOfContentOwner", Label: "On behalf of content owner", Kind: node.PropertyString,
						Description: "For YouTube content partners: the content owner the signed-in account acts for."},
					node.PropertyDefinition{Key: "onBehalfOfContentOwnerChannel", Label: "On behalf of content owner channel", Kind: node.PropertyString},
					node.PropertyDefinition{Key: "order", Label: "Order", Kind: node.PropertyOptions, Default: "relevance",
						Options: []node.PropertyOption{{Label: "Date", Value: "date"}, {Label: "Relevance", Value: "relevance"}}},
					node.PropertyDefinition{Key: "position", Label: "Position", Kind: node.PropertyNumber,
						Description: "Playlist item: where it goes, 0 for first."},
					node.PropertyDefinition{Key: "safeSearch", Label: "Safe search", Kind: node.PropertyOptions,
						Options: []node.PropertyOption{{Label: "Moderate", Value: "moderate"}, {Label: "None", Value: "none"}, {Label: "Strict", Value: "strict"}}},
					node.PropertyDefinition{Key: "startAt", Label: "Start at", Kind: node.PropertyString,
						Description: "Playlist item: when the video starts playing in the playlist."},
				),
			},
			{
				Key: "updateFields", Label: "Update fields", Kind: node.PropertyCollection,
				Description: "Update replaces the parts it sends: a description or tags left out of a video's or playlist's update are cleared, as YouTube's update does.",
				VisibleWhen: youTubeShownFor([]string{"playlist", "video"}, "update"),
				Fields: append(youTubeVideoFields(true),
					node.PropertyDefinition{Key: "onBehalfOfContentOwner", Label: "On behalf of content owner", Kind: node.PropertyString}),
			},
		},
		SharedSettings: sharedSettings(),
		ExecutorID:     YouTubeExecutorID,
		Validate:       validateYouTube,
	}
}

// validateYouTube refuses, at save, a literal resource and operation the node
// does not run.
func validateYouTube(n workflow.Node) error {
	if !chatSelectionIsLiteral(n.Parameters, "resource", "operation") {
		return nil
	}
	resource := strings.TrimSpace(textValue(n.Parameters["resource"], "channel"))
	operation := strings.TrimSpace(textValue(n.Parameters["operation"], youTubeDefaultOperation[resource]))
	if !YouTubeSupports(resource, operation) {
		return fmt.Errorf("the YouTube node does not implement %s: %s; it runs %s", resource, operation, youTubeRuns)
	}
	for _, needed := range youTubeNeeds {
		if needed.operations[resource+" "+operation] && !expression.IsExpression(n.Parameters[needed.key]) &&
			strings.TrimSpace(textValue(n.Parameters[needed.key], "")) == "" {
			return fmt.Errorf("%s is required", needed.key)
		}
	}
	return nil
}

// youTubeNeeds are the operations that the playlist's and the video's ID are
// required for.
var youTubeNeeds = []struct {
	key        string
	operations map[string]bool
}{
	{"playlistId", map[string]bool{
		"playlist get": true, "playlist update": true, "playlist delete": true, "playlistItem add": true, "playlistItem getAll": true,
	}},
	{"videoId", map[string]bool{
		"playlistItem add": true, "video get": true, "video update": true, "video delete": true, "video rate": true,
	}},
}

const youTubeRuns = "channel get and get many; playlist create, get, get many, update and delete; " +
	"playlist item add, get, get many and delete; video get, get many, update, upload, rate and delete; video category get many"

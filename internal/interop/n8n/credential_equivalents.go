package n8n

import "slices"

// credentialEquivalent says which credential types here can hold what an n8n
// credential of another name held, on the node type an import lands on.
//
// Credentials never travel with an import: the node arrives unbound and the
// user attaches a local credential. Most n8n credential types have a local
// type of the same name, so "attach the same kind" is obvious. These do not,
// and the right local type depends on where the node landed: a Gemini key on
// the OpenAI-compatible chat model is sent as a bearer token, while the same
// key on the Embeddings node lives in a Google Gemini credential.
type credentialEquivalent struct {
	n8nType   string
	kilasType string
	local     []string
	// note, when set, is said in place of the usual "holding the same
	// secret", for a local type that holds something else to the same end.
	note string
}

// credentialEquivalents is the table. A pair is listed only where this
// server's node really authenticates that way with the same secret, so a
// listing is a promise that attaching the named credential makes the node
// run.
var credentialEquivalents = []credentialEquivalent{
	// Gemini, Mistral, Groq, DeepSeek and xAI all accept their API key as a
	// bearer token on their OpenAI-compatible endpoints, which is where
	// providerModelToKilas points the chat model.
	{n8nType: "googlePalmApi", kilasType: "kilasflow.chatModel", local: []string{"httpBearerAuth"}},
	{n8nType: "mistralCloudApi", kilasType: "kilasflow.chatModel", local: []string{"httpBearerAuth"}},
	{n8nType: "groqApi", kilasType: "kilasflow.chatModel", local: []string{"httpBearerAuth"}},
	{n8nType: "deepSeekApi", kilasType: "kilasflow.chatModel", local: []string{"httpBearerAuth"}},
	{n8nType: "xAiApi", kilasType: "kilasflow.chatModel", local: []string{"httpBearerAuth"}},
	// The Embeddings and Google Gemini nodes take the Gemini key in a
	// credential of its own.
	{n8nType: "googlePalmApi", kilasType: EmbeddingsNodeType, local: []string{"googleGeminiApi"}},
	{n8nType: "googlePalmApi", kilasType: GoogleGeminiAppNodeType, local: []string{"googleGeminiApi"}},
	// n8n's LinkedIn node signs in with one of two OAuth2 credentials by the
	// kind of LinkedIn app. Neither's sign-in carries over: the local type
	// holds a member access token pasted by hand, which for a Community
	// Management app is a token issued to that app.
	{n8nType: "linkedInCommunityManagementOAuth2Api", kilasType: "kilasflow.linkedIn", local: []string{"linkedInOAuth2Api"},
		note: "n8n's linkedInCommunityManagementOAuth2Api signed in through LinkedIn's OAuth2 flow, which does not carry over: " +
			"attach a local linkedInOAuth2Api credential in its place, holding a member access token issued to that Community management app"},
	// n8n's Google Analytics credential type is named googleAnalyticsOAuth2,
	// without the Api suffix; the local type of the same kind has it.
	{n8nType: "googleAnalyticsOAuth2", kilasType: GoogleAnalyticsNodeType, local: []string{"googleAnalyticsOAuth2Api"},
		note: "n8n's googleAnalyticsOAuth2 credential is the read-only Google Analytics sign-in; " +
			"attach a local googleAnalyticsOAuth2Api credential, connected to the same Google account, in its place"},
	// n8n's MySQL credential is spelled mySql; the fields are the same.
	{n8nType: "mySql", kilasType: "kilasflow.mysql", local: []string{"mysql"}},
}

// LocalCredentialTypes returns the credential types here that can hold what
// an n8n credential of type n8nType held, for a node imported as kilasType:
// the same name first, then the equivalents the table lists. Whether a type
// of that name is registered, and whether the node takes it, is the caller's
// to check.
func LocalCredentialTypes(n8nType, kilasType string) []string {
	types := []string{n8nType}
	for _, equivalent := range credentialEquivalents {
		if equivalent.n8nType != n8nType || equivalent.kilasType != kilasType {
			continue
		}
		for _, local := range equivalent.local {
			if !slices.Contains(types, local) {
				types = append(types, local)
			}
		}
	}
	return types
}

// localCredentialNote names the local credential to attach in place of the
// n8n one, or returns "" when the table has nothing for the pair.
func localCredentialNote(n8nType, kilasType string) string {
	local := LocalCredentialTypes(n8nType, kilasType)[1:]
	if len(local) == 0 {
		return ""
	}
	for _, equivalent := range credentialEquivalents {
		if equivalent.n8nType == n8nType && equivalent.kilasType == kilasType && equivalent.note != "" {
			return equivalent.note
		}
	}
	note := "attach a local " + local[0]
	for _, other := range local[1:] {
		note += " or " + other
	}
	return note + " credential holding the same secret n8n kept in " + n8nType
}

// credentialNotes lists, for each credential the n8n node used that has an
// equivalent here under another name, a note naming the local type to attach.
// The node still imports unbound, as every credentialed node does; the note
// only says which credential fills the gap.
func credentialNotes(node Node, kilasType string) []string {
	notes := make([]string, 0)
	for _, n8nType := range sortedKeys(node.Credentials) {
		if note := localCredentialNote(n8nType, kilasType); note != "" {
			notes = append(notes, note)
		}
	}
	return notes
}

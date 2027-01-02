package nodes

import "testing"

// Only what refuses the session itself lets a call go again: the call was not made then.
func TestA400IsReadAsTheEndOfASessionOnlyWhenItSaysSo(t *testing.T) {
	t.Parallel()
	for answer, over := range map[string]bool{
		`{"jsonrpc":"2.0","error":{"code":-32000,"message":"Bad Request: No valid session ID provided"},"id":null}`: true,
		"Bad Request: Mcp-Session-Id header is required":                                                            true,
		"Invalid or missing session ID":                                                                             true,
		"no such session":                                                                                           true,
		"Session not found":                                                                                         true,
		"session 3f2a-91 has expired":                                                                               true,
		`unknown MCP session "s1"`:                                                                                  true,
		"Session ID does not exist":                                                                                 true,
		"Bad Request: Server not initialized":                                                                       true,

		"query is too short": false,
		"no response body":   false,
		"session s1: tool lookup failed: file not found":           false,
		`{"session":"s1","error":"the argument query is invalid"}`: false,
		"the class session is full":                                false,
	} {
		if got := mcpSessionOver.MatchString(answer); got != over {
			t.Errorf("%q: over = %v, want %v", answer, got, over)
		}
	}
}

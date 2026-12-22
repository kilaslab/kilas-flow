package codingagent

import (
	"fmt"
	"regexp"
	"strings"
)

// describeExit is how a program ended, in words.
func describeExit(ended exit) string {
	if ended.Signal != "" {
		return ended.Signal
	}
	return fmt.Sprintf("exit code %d", ended.Code)
}

var terminalCodes = regexp.MustCompile("\x1b\\[[0-9;]*[A-Za-z]")

// saying quotes the end of what a program said, or nothing when it said none.
func saying(text string) string {
	text = strings.TrimSpace(terminalCodes.ReplaceAllString(text, ""))
	if text == "" {
		return ""
	}
	if len(text) > 500 {
		text = "…" + strings.ToValidUTF8(text[len(text)-500:], "")
	}
	return ": " + clip(text, 600)
}

// providerFailure words an HTTP status the model provider answered.
func providerFailure(status int, detail string) *Error {
	switch status {
	case 401, 403:
		return failf(CodeProvider, "the model provider refused the API key or the sign-in (HTTP %d)%s", status, saying(detail))
	case 404:
		return failf(CodeProvider, "the model provider does not know the model or the address (HTTP 404)%s", saying(detail))
	case 429:
		return failf(CodeProvider, "the model provider's rate limit was reached (HTTP 429)%s", saying(detail))
	}
	return failf(CodeProvider, "the model provider answered HTTP %d%s", status, saying(detail))
}

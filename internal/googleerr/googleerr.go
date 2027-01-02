// Package googleerr reads what a Google API says when it refuses a call, and
// words it for the person who set the step up: what was asked, Google's own
// message, the status, and for the usual refusals what to do. The Google nodes
// and the editor's Google lists share it.
package googleerr

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"unicode"
)

// Call is the call Google refused.
type Call struct {
	// Node is the step's name, or "" for a list the editor asked for.
	Node string
	// Service is what people call the service: "Google Drive".
	Service string
	// API is the name it is enabled under in a Cloud project: "Google Drive API".
	API string
	// Action is what was being done, as it reads after "refused".
	Action string
	// Scope is the OAuth scope the call needs.
	Scope string
	// Account is who the call was signed as, when that was a service account.
	Account *Account
}

// Account is a service account.
type Account struct {
	Email string
	// Subject is the Workspace user it acts as, or "" for itself.
	Subject string
}

// Error is a refusal from a Google API, kept apart so a caller can
// tell a missing event from a broken credential.
type Error struct {
	Node    string
	Service string
	Action  string
	Status  int
	Message string
	Hint    string
	// Reason is the kind of refusal, where the status alone does not say it.
	Reason Reason
	// Account is the service account the call was signed as, if one was.
	Account *Account
}

func (failure *Error) Error() string {
	text := fmt.Sprintf("%s refused %s (%d)", failure.Service, failure.Action, failure.Status)
	if failure.Node != "" {
		text = fmt.Sprintf("node %q: %s", failure.Node, text)
	}
	if failure.Message != "" {
		text += ": " + failure.Message
	}
	if failure.Hint != "" {
		text += ". " + failure.Hint
	}
	return text
}

// Reason is the kind of a refusal.
type Reason int

const (
	Other Reason = iota
	// MissingScope is a sign-in without the scope the call needs.
	MissingScope
	// APIOff is an API that is not enabled in the Cloud project.
	APIOff
	// NoStorage is an account with no storage left, or none at all.
	NoStorage
	// TooOften is a 403 that is about the rate alone.
	TooOften
	// QuotaUsed is a quota, most often one of a day, that is used up.
	QuotaUsed
)

// read reads Google's error document in each form it takes: an error
// object, the same inside a list, and the sign-in service's two texts.
func read(contents []byte) (message string, reason Reason, known bool) {
	contents = bytes.TrimSpace(contents)
	var list []json.RawMessage
	if json.Unmarshal(contents, &list) == nil && len(list) > 0 {
		contents = list[0]
	}
	var document struct {
		Error       json.RawMessage `json:"error"`
		Description string          `json:"error_description"`
	}
	if json.Unmarshal(contents, &document) != nil {
		var text string
		_ = json.Unmarshal(contents, &text)
		return oneLine(text), Other, json.Valid(contents)
	}
	var failure struct {
		Message string `json:"message"`
		Errors  []struct {
			Reason string `json:"reason"`
		} `json:"errors"`
		Details []struct {
			Reason string `json:"reason"`
		} `json:"details"`
	}
	if json.Unmarshal(document.Error, &failure) != nil {
		// {"error": "invalid_grant", "error_description": "…"}
		_ = json.Unmarshal(document.Error, &failure.Message)
		if document.Description != "" {
			failure.Message = strings.TrimPrefix(failure.Message+": "+document.Description, ": ")
		}
	}
	reasons := make([]string, 0, len(failure.Errors)+len(failure.Details))
	for _, entry := range failure.Errors {
		reasons = append(reasons, entry.Reason)
	}
	for _, entry := range failure.Details {
		reasons = append(reasons, entry.Reason)
	}
	has := func(names ...string) bool {
		return slices.ContainsFunc(names, func(name string) bool { return slices.Contains(reasons, name) })
	}
	switch {
	case has("accessNotConfigured", "SERVICE_DISABLED"):
		reason = APIOff
	case has("storageQuotaExceeded") || strings.Contains(failure.Message, "storage quota"):
		reason = NoStorage
	case has("quotaExceeded", "dailyLimitExceeded"):
		reason = QuotaUsed
	case has("rateLimitExceeded", "userRateLimitExceeded", "RATE_LIMIT_EXCEEDED"):
		reason = TooOften
	case has("ACCESS_TOKEN_SCOPE_INSUFFICIENT") || strings.Contains(failure.Message, "insufficient authentication scopes"):
		reason = MissingScope
	}
	return oneLine(failure.Message), reason, true
}

// oneLine is a message on one line, of a length a person reads.
func oneLine(message string) string {
	message = strings.Join(strings.FieldsFunc(message, func(letter rune) bool {
		return unicode.IsSpace(letter) || unicode.IsControl(letter)
	}), " ")
	if len(message) > 600 {
		message = strings.ToValidUTF8(message[:600], "") + "…"
	}
	return strings.TrimRight(message, ".")
}

// Refused is a refused call as an error.
func (call Call) Refused(status int, contents []byte) *Error {
	message, reason, known := read(contents)
	if !known && !bytes.HasPrefix(bytes.TrimSpace(contents), []byte("<")) {
		// Plain text. A web page is left out.
		message = oneLine(string(contents))
	}
	if message == "" {
		message = http.StatusText(status)
	}
	failure := &Error{
		Node: call.Node, Service: call.Service, Action: call.Action, Status: status, Message: message, Reason: reason, Account: call.Account,
	}
	failure.Hint = failure.hint(call)
	return failure
}

// hint is what to do about a refusal, or "" where Google's message is all there
// is to say.
func (failure *Error) hint(call Call) string {
	account := failure.Account
	itself := account != nil && account.Subject == ""
	switch {
	case failure.Reason == APIOff:
		whose := "this credential's OAuth client"
		if account != nil {
			whose = "the service account"
		}
		return fmt.Sprintf("Enable %s in the Google Cloud project of %s, wait a few minutes and try again", call.API, whose)
	case failure.Reason == NoStorage && itself:
		return fmt.Sprintf("A service account has no storage of its own. Choose a folder in a shared drive that %s is a member of, or sign in with OAuth2", account.Email)
	case failure.Reason == NoStorage:
		return "The Google account's storage is full"
	case failure.Reason == QuotaUsed:
		return "A quota at Google is used up. Most start again the next day"
	case failure.Reason == MissingScope && account == nil && call.Scope != "":
		return fmt.Sprintf("The credential's sign-in does not cover this step, which needs the scope %s. Add it to Scope in the credential if it is not there, and press Connect again", call.Scope)
	}
	later := "; retry later or turn on Retry On Fail"
	if call.Node == "" {
		later = "; try again later"
	}
	tooOften := "Google is rate-limiting this account" + later
	if failure.Reason == TooOften {
		return tooOften
	}
	switch failure.Status {
	case http.StatusUnauthorized:
		if account != nil {
			return fmt.Sprintf("Google does not accept the service account %s. Check in Google Cloud that it still exists, and its key too", account.Email)
		}
		return "The credential's sign-in has expired or was revoked: open the credential and Connect again"
	case http.StatusForbidden:
		switch {
		case itself:
			return fmt.Sprintf("Share it with the service account, %s, with the access this step needs", account.Email)
		case account != nil:
			return fmt.Sprintf("The service account acts as %s, who may not do this", account.Subject)
		}
		return "The signed-in account may not do this, or the credential was connected without the scope it needs"
	case http.StatusNotFound:
		switch {
		case itself:
			return fmt.Sprintf("Nothing with that ID exists, or it is not shared with the service account, %s", account.Email)
		case account != nil:
			return fmt.Sprintf("Nothing with that ID exists, or %s, whom the service account acts as, cannot see it", account.Subject)
		}
		return "Nothing with that ID exists, or the signed-in account cannot see it"
	case http.StatusConflict:
		return "Something with that ID already exists"
	case http.StatusGone:
		return "It has been deleted"
	case http.StatusTooManyRequests:
		return tooOften
	}
	if failure.Status >= http.StatusInternalServerError {
		return "The fault is at Google's side" + later
	}
	return ""
}

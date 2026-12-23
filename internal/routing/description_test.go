package routing

import "testing"

func TestTheServicesOwnWordsAreFound(t *testing.T) {
	for body, want := range map[string]string{
		`{"ok":false,"description":"Bad Request: chat not found"}`:                        ": Bad Request: chat not found",
		`{"error":"invalid_grant","error_description":"Token expired"}`:                   ": Token expired",
		`{"error":{"code":"chat.busy","message":"Another workflow holds this chat"}}`:     ": Another workflow holds this chat",
		`{"message":"outer","error":{"message":"inner"}}`:                                 ": outer",
		`{"type":"about:blank","title":"Conflict","status":409,"detail":"Slot is taken"}`: ": Slot is taken",
		`{"error":{"code":12}}`: "",
		`{"error":null}`:        "",
		`["no"]`:                "",
		`<html>`:                "",
		``:                      "",
	} {
		if got := serviceDescription([]byte(body)); got != want {
			t.Errorf("serviceDescription(%s) = %q, want %q", body, got, want)
		}
	}
}

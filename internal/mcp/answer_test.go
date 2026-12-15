package mcp

import (
	"encoding/json"
	"errors"
	"testing"
)

// lister is a Handler whose tool list is built and can fail, as a workflow's
// is.
type lister struct {
	tools []Tool
	err   error
}

func (lister) Tools() []Tool { panic("a ToolLister is listed through ListTools") }

func (handler lister) ListTools() ([]Tool, error) { return handler.tools, handler.err }

func (lister) Call(string, map[string]any) (Result, error) { return Text("called", false), nil }

func answerOf(t *testing.T, server *Server, message string) map[string]any {
	t.Helper()
	raw, answered := server.Answer([]byte(message))
	if !answered {
		t.Fatalf("Answer(%s) answered nothing", message)
	}
	var decoded map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("the answer is not JSON: %v: %s", err, raw)
	}
	return decoded
}

// Answer is the stdio loop's message handling for a transport that delivers a
// message whole: the same answers, and none for a notification.
func TestAnswerHandlesOneMessageAsTheLoopDoes(t *testing.T) {
	server := NewServer(Info{Name: "t", Version: "1"}, fixture{})

	initialize := answerOf(t, server, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}`)
	if got := initialize["result"].(map[string]any)["protocolVersion"]; got != "2025-06-18" {
		t.Errorf("protocolVersion = %v, want the client's own", got)
	}
	call := answerOf(t, server, `{"jsonrpc":"2.0","id":"a","method":"tools/call","params":{"name":"read","arguments":{}}}`)
	if call["id"] != "a" || call["result"].(map[string]any)["content"].([]any)[0].(map[string]any)["text"] != "read ok" {
		t.Errorf("tools/call = %v", call)
	}
	if raw, answered := server.Answer([]byte(`{"jsonrpc":"2.0","method":"notifications/initialized"}`)); answered {
		t.Errorf("a notification was answered with %s", raw)
	}
	for message, code := range map[string]float64{"   ": CodeParseError, "[1]": CodeInvalidRequest, "{nope": CodeParseError} {
		failure := answerOf(t, server, message)
		if got := failure["error"].(map[string]any)["code"]; got != code {
			t.Errorf("Answer(%q) code = %v, want %v", message, got, code)
		}
	}
}

func TestAToolListerIsListedThroughItsOwnError(t *testing.T) {
	failing := NewServer(Info{Name: "t", Version: "1"}, lister{err: errors.New("the workflow could not list its tools")})
	failure := answerOf(t, failing, `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)
	errorObject, _ := failure["error"].(map[string]any)
	if errorObject["code"] != float64(CodeInternalError) || errorObject["message"] != "the workflow could not list its tools" {
		t.Fatalf("tools/list = %v, want the lister's error as an internal error", failure)
	}

	empty := answerOf(t, NewServer(Info{Name: "t", Version: "1"}, lister{}), `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)
	if tools, ok := empty["result"].(map[string]any)["tools"].([]any); !ok || len(tools) != 0 {
		t.Fatalf("tools/list = %v, want an empty list rather than null", empty)
	}
}

// counting is a Handler that records every list and call it is asked for.
type counting struct{ lists, calls int }

func (handler *counting) Tools() []Tool { return nil }

func (handler *counting) ListTools() ([]Tool, error) {
	handler.lists++
	return nil, nil
}

func (handler *counting) Call(string, map[string]any) (Result, error) {
	handler.calls++
	return Text("called", false), nil
}

// A request method sent without an id is a notification: JSON-RPC forbids
// answering it, and running it would do work whose answer nobody can
// correlate. On the HTTP transport a tools/call without an id used to run the
// workflow and answer with no id at all.
func TestARequestSentAsANotificationIsNeitherRunNorAnswered(t *testing.T) {
	handler := &counting{}
	server := NewServer(Info{Name: "t", Version: "1"}, handler)
	for _, message := range []string{
		`{"jsonrpc":"2.0","method":"tools/call","params":{"name":"read","arguments":{}}}`,
		`{"jsonrpc":"2.0","method":"tools/list"}`,
		`{"jsonrpc":"2.0","method":"initialize","params":{"protocolVersion":"2025-06-18"}}`,
		`{"jsonrpc":"2.0","method":"ping"}`,
	} {
		if raw, answered := server.Answer([]byte(message)); answered {
			t.Errorf("Answer(%s) answered a notification with %s", message, raw)
		}
	}
	if handler.lists != 0 || handler.calls != 0 {
		t.Fatalf("notifications ran %d lists and %d calls, want none", handler.lists, handler.calls)
	}

	// The same requests with an id still run and are answered, a null id
	// included, which JSON-RPC allows and the answer echoes.
	for _, message := range []string{
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"read","arguments":{}}}`,
		`{"jsonrpc":"2.0","id":null,"method":"tools/list"}`,
	} {
		if _, answered := server.Answer([]byte(message)); !answered {
			t.Errorf("Answer(%s) answered nothing", message)
		}
	}
	if handler.lists != 1 || handler.calls != 1 {
		t.Fatalf("requests ran %d lists and %d calls, want one of each", handler.lists, handler.calls)
	}
}

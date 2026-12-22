package cli

import (
	"encoding/json"
	"flag"
	"net/http"
	"strings"
)

// execArtifactVerbs read what a run left behind besides its record, and answer
// a run that is waiting for a chat message.
func execArtifactVerbs() []Verb {
	return []Verb{
		{
			Path:      "exec document",
			Example:   `kilasflow exec document "$EXECUTION_ID"`,
			Operation: "get-execution-document",
			Summary:   "read the workflow document an execution ran, including an unsaved draft's",
			Args:      []Arg{arg("execution id")},
			Run:       runExecDocument,
			Human:     printResponse,
		},
		{
			Path:      "exec binary",
			Example:   `kilasflow exec binary "$EXECUTION_ID" "$BINARY_ID" --out orders.json`,
			Operation: "get-execution-binary",
			Summary:   "read a file one of the execution's items carries (`--out <path>` saves it)",
			Args:      []Arg{arg("execution id"), arg("binary id")},
			Flags:     registerFileOutFlags,
			Run:       runExecBinary,
			Human:     humanFile,
		},
		{
			Path:      "exec chat-reply",
			Example:   `kilasflow exec chat-reply "$EXECUTION_ID" --session chat-1 --message "Yes, ship it"`,
			Operation: "reply-to-execution-chat",
			Summary:   "answer the question a Respond to Chat node is waiting on in a run of the editor's chat (`--session`, `--message`)",
			Args:      []Arg{arg("execution id")},
			Flags:     registerChatReplyFlags,
			Run:       runExecChatReply,
			Human:     humanExecution,
		},
	}
}

// fileOutFlags say where a file goes.
type fileOutFlags struct{ out string }

// registerFileOutFlags attaches --out.
func registerFileOutFlags(fs *flag.FlagSet) any {
	flags := &fileOutFlags{}
	fs.StringVar(&flags.out, "out", "", fileOutUsage)

	return flags
}

// runExecDocument reads the document an execution ran.
func runExecDocument(ctx *Context, args []string) error {
	id, err := requireOneID(args, "execution id")
	if err != nil {
		return err
	}

	return ctx.send(apiRequest{method: http.MethodGet, path: apiPathOf("executions", id, "document")}, id)
}

// runExecBinary reads one file of an execution.
func runExecBinary(ctx *Context, args []string) error {
	id, binaryID, err := requireTwoIDs(args, "execution id", "binary id")
	if err != nil {
		return err
	}
	flags, err := verbFlags[fileOutFlags](ctx)
	if err != nil {
		return err
	}
	resp, err := ctx.Client.Do(ctx.Ctx, http.MethodGet, apiPath(apiPathOf("executions", id, "binary", binaryID)), nil, nil, nil)
	if err != nil {
		return err
	}

	return writeFile(ctx, flags.out, resp)
}

// chatReplyFlags carry the reply and the session it belongs to.
type chatReplyFlags struct{ session, message string }

// registerChatReplyFlags attaches --session and --message.
func registerChatReplyFlags(fs *flag.FlagSet) any {
	flags := &chatReplyFlags{}
	fs.StringVar(&flags.session, "session", "", "the chat session: the sessionId of the message that started the run (required)")
	fs.StringVar(&flags.message, "message", "", "the reply, which the waiting node passes on as chatInput (required)")

	return flags
}

// runExecChatReply answers a run waiting on the editor's chat.
//
// The server takes the answer only from whoever can use that chat: a signed-in
// member, or anyone on an instance with sign-in off. An API key is refused with
// 403, which arrives here as exit 3 like any other refusal.
func runExecChatReply(ctx *Context, args []string) error {
	id, err := requireOneID(args, "execution id")
	if err != nil {
		return err
	}
	flags, err := verbFlags[chatReplyFlags](ctx)
	if err != nil {
		return err
	}
	if strings.TrimSpace(flags.session) == "" {
		return usageError("no session: pass --session with the sessionId of the message that started the run")
	}
	if strings.TrimSpace(flags.message) == "" {
		return usageError("no reply: pass --message")
	}
	body, err := json.Marshal(map[string]string{"sessionId": flags.session, "chatInput": flags.message})
	if err != nil {
		return usageError("could not render the reply: %v", err)
	}

	return ctx.send(apiRequest{method: http.MethodPost, path: apiPathOf("executions", id, "chat-reply"), body: body}, id)
}

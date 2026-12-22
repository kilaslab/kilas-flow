package cli

import (
	"encoding/json"
	"flag"
	"net/http"
	"net/url"
	"strings"
)

// toolVerbs read and call the tools active workflows publish with a Tool
// Trigger. The call is unguarded for the reason `run` and `event publish` are:
// what it can start has already been activated.
func toolVerbs() []Verb {
	return []Verb{
		{
			Path:      "tool list",
			Example:   `kilasflow tool list`,
			Operation: "list-tools",
			Summary:   "list the tools active workflows publish: their names, descriptions and input schemas",
			Run:       endpointRead("tool list", "tools"),
			Human:     printResponse,
		},
		{
			Path:      "tool call",
			NotBlank:  []string{"idempotency-key"},
			Example:   `kilasflow tool call check_order_status --input '{"receipt":"SRV-0012"}'`,
			Operation: "call-tool",
			Summary:   "run the workflow that publishes a tool and print its answer (`--input`, `--context`)",
			Args:      []Arg{arg("tool name")},
			Flags:     registerToolCallFlags,
			Run:       runToolCall,
			Human:     printResponse,
		},
	}
}

type toolCallFlags struct {
	input          string
	context        string
	idempotencyKey string
}

func registerToolCallFlags(fs *flag.FlagSet) any {
	flags := &toolCallFlags{}
	fs.StringVar(&flags.input, "input", "", "the tool's input as a JSON object, @<file>, or - for stdin; checked against the tool's schema before anything runs")
	fs.StringVar(&flags.context, "context", "", "what you know about the call beside its input, as a JSON object, @<file>, or - for stdin; the workflow reads it as $json.context")
	registerIdempotencyFlag(fs, &flags.idempotencyKey)

	return flags
}

func runToolCall(ctx *Context, args []string) error {
	name, err := requireOneID(args, "tool name")
	if err != nil {
		return err
	}
	flags, err := verbFlags[toolCallFlags](ctx)
	if err != nil {
		return err
	}
	call := map[string]json.RawMessage{}
	for key, value := range map[string]string{"input": flags.input, "context": flags.context} {
		if strings.TrimSpace(value) == "" {
			continue
		}
		if call[key], err = ctx.jsonObjectFlag(key, value); err != nil {
			return err
		}
	}
	body, err := json.Marshal(call)
	if err != nil {
		return usageError("could not render the call: %v", err)
	}

	return ctx.send(apiRequest{
		method: http.MethodPost, path: "/tools/" + url.PathEscape(name) + "/call",
		header: idempotencyHeader(flags.idempotencyKey), body: body,
	}, "")
}

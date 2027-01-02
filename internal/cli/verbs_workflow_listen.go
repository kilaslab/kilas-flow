package cli

import (
	"encoding/json"
	"flag"
	"fmt"
	"net/http"
	"time"
)

// listenPoll is how often a waiting `workflow listen` asks for the request.
const listenPoll = time.Second

type listenFlags struct {
	seconds int
	restart bool
	wait    bool
}

func registerListenFlags(fs *flag.FlagSet) any {
	flags := &listenFlags{}
	fs.IntVar(&flags.seconds, "seconds", 0, "how long the trigger waits for the request, 10 to 900; 300 when left out")
	fs.BoolVar(&flags.restart, "restart", false, "forget a request that came already and wait for the next one")
	fs.BoolVar(&flags.wait, "wait", false, "stay until the request comes or the time is over")

	return flags
}

func listenPath(args []string) (string, error) {
	id, nodeID, err := requireTwoIDs(args, "workflow id", "node id")
	if err != nil {
		return "", err
	}

	return apiPathOf("workflows", id, "webhooks", nodeID, "listen"), nil
}

// runWorkflowListen opens the window and, when asked, waits for the request.
func runWorkflowListen(ctx *Context, args []string) error {
	path, err := listenPath(args)
	if err != nil {
		return err
	}
	flags, ok := ctx.VerbFlags.(*listenFlags)
	if !ok {
		return usageError("the workflow listen verb was registered without its flags")
	}

	var body []byte
	if flags.seconds != 0 || flags.restart {
		body, err = json.Marshal(struct {
			Seconds int  `json:"seconds,omitempty"`
			Restart bool `json:"restart,omitempty"`
		}{flags.seconds, flags.restart})
		if err != nil {
			return usageError("could not write the request: %v", err)
		}
	}
	if err := ctx.send(apiRequest{method: http.MethodPost, path: path, body: body}, "url"); err != nil {
		return err
	}
	raw, _ := ctx.Data.(json.RawMessage)
	ctx.Primary = fieldValue(raw, "url")
	if !flags.wait {
		return nil
	}

	return waitForListen(ctx, path, raw)
}

// waitForListen asks for the request until it is there. The server ends the
// wait: it says "none" once the window is over.
func waitForListen(ctx *Context, path string, state json.RawMessage) error {
	address := fieldValue(state, "url")
	// Where to send the request is needed while this waits, so it can't be part
	// of the answer alone.
	if fieldValue(state, "state") == "waiting" {
		_, _ = fmt.Fprintln(stderr(ctx.Env), "waiting for a request to "+address)
	}
	cancel := ctx.bound(0)
	if ctx.Flags.wasProvided("timeout") {
		cancel = ctx.bound(ctx.Flags.Timeout)
	}
	defer cancel()
	ticker := time.NewTicker(listenPoll)
	defer ticker.Stop()

	for fieldValue(state, "state") == "waiting" {
		select {
		case <-ctx.Ctx.Done():
			return listenTimedOut(address)
		case <-ticker.C:
		}
		resp, err := ctx.Client.Do(ctx.Ctx, http.MethodGet, apiPath(path), nil, nil, nil)
		if err != nil {
			if ctx.deadlineExceeded() {
				return listenTimedOut(address)
			}

			return err
		}
		state = json.RawMessage(resp.Body)
	}
	if fieldValue(state, "state") != "received" {
		return listenTimedOut(address)
	}
	ctx.Data = jsonOrText(state)

	return nil
}

func listenTimedOut(address string) *ExitError {
	return &ExitError{
		Code:    ExitFailure,
		ErrCode: "timeout",
		Message: "no request came to " + address,
		Next:    "check that the sender uses this address and one of the trigger's methods, then run `kilasflow workflow listen` again",
	}
}

func runWorkflowListenStatus(ctx *Context, args []string) error {
	path, err := listenPath(args)
	if err != nil {
		return err
	}

	return ctx.send(apiRequest{method: http.MethodGet, path: path}, "")
}

func runWorkflowListenStop(ctx *Context, args []string) error {
	path, err := listenPath(args)
	if err != nil {
		return err
	}

	return ctx.send(apiRequest{method: http.MethodDelete, path: path}, args[1])
}

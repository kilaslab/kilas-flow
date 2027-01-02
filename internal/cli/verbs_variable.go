package cli

import (
	"encoding/json"
	"flag"
	"io"
	"net/http"
	"net/url"
)

// variableVerbs are the tenant's variables, which every workflow reads as
// $vars.KEY.
//
// The writes ask for --yes, because one changes what every workflow of the
// tenant reads from its next run on. They need no tenant-wide key: the server
// lets a scoped token holding workflow:write change a variable, so turning it
// away here would refuse what it was minted for.
func variableVerbs() []Verb {
	return []Verb{
		{
			Path:      "variable list",
			Example:   `kilasflow variable list`,
			Operation: "list-variables",
			Summary:   "list the variables workflows read as $vars.KEY, with their values",
			Run:       runVariableList,
			Human:     humanResourceList("id", "key", "value", "stagingValue", "updatedAt"),
		},
		{
			Path:        "variable create",
			Example:     `kilasflow variable create REGION --value jakarta --yes`,
			Operation:   "create-variable",
			Summary:     "add a variable (`--value`, `--staging-value`, guarded)",
			Args:        []Arg{arg("variable key")},
			Guarded:     true,
			ConsentOnly: true,
			Refusal:     "adds a variable every workflow can read",
			Flags:       registerVariableCreateFlags,
			Run:         runVariableCreate,
			Human:       humanVariable,
		},
		{
			Path:        "variable update",
			Example:     `kilasflow variable update "$VARIABLE_ID" --value bandung --yes`,
			Operation:   "update-variable",
			Summary:     "change a variable's values or key; what is left out stays (`--value`, `--staging-value`, `--key`, guarded)",
			Args:        []Arg{arg("variable id")},
			Guarded:     true,
			ConsentOnly: true,
			Refusal:     "changes what every workflow that reads the variable gets",
			Flags:       registerVariableUpdateFlags,
			Run:         runVariableUpdate,
			Human:       humanVariable,
		},
		{
			Path:        "variable delete",
			Example:     `kilasflow variable delete "$VARIABLE_ID" --yes`,
			Operation:   "delete-variable",
			Summary:     "remove a variable; a workflow that still reads it gets an empty value (guarded)",
			Args:        []Arg{arg("variable id")},
			Guarded:     true,
			ConsentOnly: true,
			Refusal:     "removes a variable workflows may still read",
			Run:         runVariableDelete,
			Human:       humanDeletion,
		},
	}
}

// variableFlags carry a variable's fields.
type variableFlags struct{ key, value, stagingValue string }

// staging is the staging value the caller gave, nil for none.
func (flags *variableFlags) staging(ctx *Context) *string {
	if !ctx.Flags.wasProvided("staging-value") {
		return nil
	}

	return &flags.stagingValue
}

// variableBody is the body both writes send.
type variableBody struct {
	Key   string `json:"key"`
	Value string `json:"value"`
	// StagingValue is left out where the caller names none, which keeps it.
	StagingValue *string `json:"stagingValue,omitempty"`
}

const variableStagingUsage = "what a run on staging reads in its place, such as the address of a test server; empty has staging read the value"

const variableValueUsage = "the value, as plain text; it is stored unencrypted, so a secret belongs in a credential"

// registerVariableCreateFlags attaches --value.
func registerVariableCreateFlags(fs *flag.FlagSet) any {
	flags := &variableFlags{}
	fs.StringVar(&flags.value, "value", "", variableValueUsage+" (required, may be empty)")
	fs.StringVar(&flags.stagingValue, "staging-value", "", variableStagingUsage)

	return flags
}

// registerVariableUpdateFlags attaches --value and --key.
func registerVariableUpdateFlags(fs *flag.FlagSet) any {
	flags := &variableFlags{}
	fs.StringVar(&flags.value, "value", "", variableValueUsage+"; omit to keep the current one")
	fs.StringVar(&flags.stagingValue, "staging-value", "", variableStagingUsage+"; omit to keep the current one")
	fs.StringVar(&flags.key, "key", "", "a new name to read it by; omit to keep the current one")

	return flags
}

// runVariableList reads every variable. The operation is not paged.
func runVariableList(ctx *Context, args []string) error {
	if err := refusePositional(args, "variable list"); err != nil {
		return err
	}
	list, err := ctx.listPage("/variables", nil)
	if err != nil {
		return err
	}

	return listPageResult(ctx, list)
}

// runVariableCreate adds a variable. A missing --value is refused, because an
// empty value is a value and a forgotten flag is not.
func runVariableCreate(ctx *Context, args []string) error {
	key, err := requireOneID(args, "variable key")
	if err != nil {
		return err
	}
	flags, err := verbFlags[variableFlags](ctx)
	if err != nil {
		return err
	}
	if !ctx.Flags.wasProvided("value") {
		return usageError(`no value: pass --value, or --value "" for an empty one`)
	}
	body, err := json.Marshal(variableBody{Key: key, Value: flags.value, StagingValue: flags.staging(ctx)})
	if err != nil {
		return usageError("could not render the variable: %v", err)
	}

	return ctx.send(apiRequest{method: http.MethodPost, path: "/variables", body: body}, "")
}

// runVariableUpdate changes a variable. The operation replaces both fields, so
// the one the caller left out is read back first and sent as it stands.
func runVariableUpdate(ctx *Context, args []string) error {
	id, err := requireOneID(args, "variable id")
	if err != nil {
		return err
	}
	flags, err := verbFlags[variableFlags](ctx)
	if err != nil {
		return err
	}
	newKey, newValue := ctx.Flags.wasProvided("key"), ctx.Flags.wasProvided("value")
	if !newKey && !newValue && flags.staging(ctx) == nil {
		return usageError("nothing to change: pass --value, --staging-value or --key")
	}

	next := variableBody{Key: flags.key, Value: flags.value}
	if !newKey || !newValue {
		current, err := findVariable(ctx, id)
		if err != nil {
			return err
		}
		if !newKey {
			next.Key = current.Key
		}
		if !newValue {
			next.Value = current.Value
		}
	}
	next.StagingValue = flags.staging(ctx)
	body, err := json.Marshal(next)
	if err != nil {
		return usageError("could not render the variable: %v", err)
	}

	return ctx.send(apiRequest{method: http.MethodPut, path: apiPathOf("variables", id), body: body}, id)
}

// findVariable reads one variable out of the listing, which is the only read
// the API has.
func findVariable(ctx *Context, id string) (variableBody, error) {
	var (
		found  variableBody
		exists bool
	)
	err := ctx.walkPages("/variables", url.Values{}, func(item json.RawMessage) bool {
		if fieldText(item, "id") != id {
			return true
		}
		exists = json.Unmarshal(item, &found) == nil

		return false
	})
	if err != nil {
		return variableBody{}, err
	}
	if !exists {
		return variableBody{}, &ExitError{
			Code: ExitNotFound, ErrCode: "not_found", Message: "no variable " + id,
			Next: "run `kilasflow variable list` for the ids",
		}
	}

	return found, nil
}

// runVariableDelete removes a variable.
func runVariableDelete(ctx *Context, args []string) error {
	id, err := requireOneID(args, "variable id")
	if err != nil {
		return err
	}

	return ctx.deleteResource(apiPathOf("variables", id), id)
}

// humanVariable prints one variable.
func humanVariable(w io.Writer, data any) {
	raw, ok := data.(json.RawMessage)
	if !ok {
		printJSONValue(w, data)

		return
	}
	printKV(w, [][2]string{{"id", fieldText(raw, "id")}, {"key", fieldText(raw, "key")}, {"value", fieldText(raw, "value")}, {"stagingValue", fieldText(raw, "stagingValue")}})
}

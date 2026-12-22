package cli

import (
	"flag"
	"net/http"
	"net/url"
	"strings"
)

// nodeDetailVerbs read what the catalogue entry of a node leaves out: a
// resource mapper's columns, a node's artwork, and the expression language its
// parameters are written in.
func nodeDetailVerbs() []Verb {
	return []Verb{
		{
			Path:      "node schema",
			Example:   `kilasflow node schema kilasflow.datastore --property columns --param dataTableId="$DATASTORE_ID"`,
			Operation: "load-node-property-schema",
			Summary:   "load the columns a resource mapper maps onto, with types and required flags (`--property`, `--version`, `--mode`, `--credential`, `--param`, `--parameters`)",
			Args:      []Arg{arg("node type")},
			Flags:     registerNodeOptionsFlags,
			Run:       runNodeSchema,
			Human:     printResponse,
		},
		{
			Path:      "node icon",
			Example:   `kilasflow node icon kilasflow.openAi --theme dark --out icon.svg`,
			Operation: "get-node-icon",
			Summary:   "read the artwork a node ships (`--version`, `--theme`, `--out <path>` saves it)",
			Args:      []Arg{arg("node type")},
			Flags:     registerNodeIconFlags,
			Choices:   map[string]Choice{"theme": choice("light", "dark")},
			Run:       runNodeIcon,
			Human:     humanFile,
		},
		{
			Path:      "node grammar",
			Example:   `kilasflow node grammar`,
			Operation: "get-expression-grammar",
			Summary:   "list the roots and functions an expression in a node parameter may use",
			Run:       runNodeGrammar,
			Human:     printResponse,
		},
	}
}

// runNodeSchema resolves a resource mapper's columns, with the request
// `node options` sends.
func runNodeSchema(ctx *Context, args []string) error {
	return loadNodeProperty(ctx, args, "load-schema")
}

// nodeIconFlags pick the variant and say where it goes.
type nodeIconFlags struct{ version, theme, out string }

// registerNodeIconFlags attaches --version, --theme and --out.
func registerNodeIconFlags(fs *flag.FlagSet) any {
	flags := &nodeIconFlags{}
	fs.StringVar(&flags.version, "version", "", "node type version; defaults to the registered one")
	fs.StringVar(&flags.theme, "theme", "", "the variant to read: light or dark; a node with one variant answers it for both")
	fs.StringVar(&flags.out, "out", "", fileOutUsage)

	return flags
}

// runNodeIcon reads the artwork a node ships. A node that ships none answers
// 404, which is also what an unknown type answers.
func runNodeIcon(ctx *Context, args []string) error {
	nodeType, err := requireOneID(args, "node type")
	if err != nil {
		return err
	}
	flags, err := verbFlags[nodeIconFlags](ctx)
	if err != nil {
		return err
	}
	query := url.Values{}
	if version := strings.TrimSpace(flags.version); version != "" {
		query.Set("version", version)
	}
	if theme := strings.TrimSpace(flags.theme); theme != "" {
		query.Set("theme", theme)
	}
	resp, err := ctx.Client.Do(ctx.Ctx, http.MethodGet, apiPath(apiPathOf("node-types", nodeType, "icon")), query, nil, nil)
	if err != nil {
		return err
	}

	return writeFile(ctx, flags.out, resp)
}

// runNodeGrammar reads the expression allowlist.
func runNodeGrammar(ctx *Context, args []string) error {
	if err := refusePositional(args, "node grammar"); err != nil {
		return err
	}

	return ctx.send(apiRequest{method: http.MethodGet, path: "/expression-grammar"}, "")
}

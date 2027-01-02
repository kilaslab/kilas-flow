package cli

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/docedit"
)

// workflowCanvasVerbs are what the editor does with one button and a caller
// without it would do by hand, a whole document at a time: rename a node
// everywhere, tidy up, and compare two revisions.
func workflowCanvasVerbs() []Verb {
	return []Verb{
		{
			Path:      "workflow rename-node",
			Example:   `kilasflow workflow rename-node "$WORKFLOW_ID" "HTTP Request" "Get orders"`,
			Operation: "update-workflow",
			Summary:   "rename a node, by its name or id, and every expression and script that reads it by name; saves a new revision",
			Args:      []Arg{arg("workflow id"), arg("node"), arg("new node name")},
			Run:       runWorkflowRenameNode,
			Human:     humanCanvasEdit,
		},
		{
			Path:      "workflow tidy",
			Example:   `kilasflow workflow tidy "$WORKFLOW_ID"`,
			Operation: "update-workflow",
			Summary:   "lay a workflow's nodes out from left to right, none on another; saves a new revision when one moved",
			Args:      []Arg{arg("workflow id")},
			Run:       runWorkflowTidy,
			Human:     humanCanvasEdit,
		},
		{
			Path:      "workflow diff",
			NotBlank:  []string{"from", "to"},
			Example:   `kilasflow workflow diff "$WORKFLOW_ID"`,
			Operation: "get-workflow-version",
			Summary: "say what differs between two revisions: nodes, parameters, connections, settings (`--from`, `--to`); " +
				"without them, what was saved since the revision that is live, or since the one before",
			Args:  []Arg{arg("workflow id")},
			Flags: registerDiffFlags,
			Run:   runWorkflowDiff,
			Human: humanWorkflowDiff,
		},
	}
}

// canvasEdit is the answer of an edit that the CLI made itself.
type canvasEdit struct {
	WorkflowID string `json:"workflowId"`
	VersionID  string `json:"versionId"`
	Revision   int    `json:"revision"`
	// Changed is false when the workflow was already as asked and nothing was
	// saved.
	Changed bool `json:"changed"`
	// References is how many places read the node by its old name.
	References *int `json:"referencesRewritten,omitempty"`
}

// canvasRevision is a revision as the API answers it, its document untouched.
type canvasRevision struct {
	ID        string          `json:"id"`
	Revision  int             `json:"revision"`
	CreatedAt string          `json:"createdAt"`
	Document  json.RawMessage `json:"document"`
}

type canvasWorkflow struct {
	Latest canvasRevision  `json:"latestVersion"`
	Active *canvasRevision `json:"activeVersion"`
}

// fetchJSON reads one resource into target.
func (ctx *Context) fetchJSON(path string, query url.Values, target any) error {
	resp, err := ctx.Client.Do(ctx.Ctx, http.MethodGet, apiPath(path), query, nil, nil)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(resp.Body, target); err != nil {
		return fmt.Errorf("read the server's answer: %w", err)
	}

	return nil
}

// editLatest changes a workflow's latest document and saves it. Somebody who
// saved meanwhile makes it a conflict.
func editLatest(ctx *Context, id string, edit func(docedit.Document) (bool, error)) (canvasEdit, error) {
	var held canvasWorkflow
	if err := ctx.fetchJSON(apiPathOf("workflows", id), nil, &held); err != nil {
		return canvasEdit{}, err
	}
	source, err := workflowDocumentOf(held.Latest.Document)
	if err != nil {
		return canvasEdit{}, err
	}
	document, err := docedit.Read(source.document)
	if err != nil {
		return canvasEdit{}, err
	}
	answer := canvasEdit{WorkflowID: id, VersionID: held.Latest.ID, Revision: held.Latest.Revision}
	if answer.Changed, err = edit(document); err != nil || !answer.Changed {
		return answer, err
	}
	body, err := json.Marshal(document)
	if err != nil {
		return canvasEdit{}, fmt.Errorf("write the workflow document: %w", err)
	}
	resp, err := ctx.Client.Do(ctx.Ctx, http.MethodPut, apiPath(apiPathOf("workflows", id)), nil,
		http.Header{"If-Match": []string{held.Latest.ID}}, body)
	if err != nil {
		return canvasEdit{}, err
	}
	if err := json.Unmarshal(resp.Body, &held); err != nil {
		return canvasEdit{}, fmt.Errorf("read the server's answer: %w", err)
	}
	answer.VersionID, answer.Revision = held.Latest.ID, held.Latest.Revision

	return answer, nil
}

// runWorkflowRenameNode renames a node and what reads it.
func runWorkflowRenameNode(ctx *Context, args []string) error {
	id, node, to, err := requireThreeIDs(args, "workflow id", "node", "new node name")
	if err != nil {
		return err
	}
	references := 0
	answer, err := editLatest(ctx, id, func(document docedit.Document) (bool, error) {
		before, err := json.Marshal(document)
		if err != nil {
			return false, err
		}
		if references, err = docedit.Rename(document, node, to); err != nil {
			return false, renameProblem(err, node, to)
		}
		after, err := json.Marshal(document)

		return string(before) != string(after), err
	})
	if err != nil {
		return err
	}
	answer.References = &references
	ctx.Data, ctx.Primary = answer, answer.VersionID

	return nil
}

func renameProblem(err error, node, to string) error {
	switch {
	case errors.Is(err, docedit.ErrNoNode):
		return usageError("the workflow has no node with the name or id %q", node)
	case errors.Is(err, docedit.ErrAmbiguous):
		return usageError("several nodes are named %q: give the node's id", node)
	case errors.Is(err, docedit.ErrNameTaken):
		return usageError("another node is named %q already, and expressions read nodes by name", strings.TrimSpace(to))
	case errors.Is(err, docedit.ErrNoName):
		return usageError("the new name is empty")
	}

	return err
}

// runWorkflowTidy lays the nodes out.
func runWorkflowTidy(ctx *Context, args []string) error {
	id, err := requireOneID(args, "workflow id")
	if err != nil {
		return err
	}
	answer, err := editLatest(ctx, id, func(document docedit.Document) (bool, error) { return docedit.Tidy(document), nil })
	if err != nil {
		return err
	}
	ctx.Data, ctx.Primary = answer, answer.VersionID

	return nil
}

func humanCanvasEdit(w io.Writer, data any) {
	answer, ok := data.(canvasEdit)
	if !ok {
		printResponse(w, data)

		return
	}
	if !answer.Changed {
		_, _ = fmt.Fprintf(w, "nothing to change, revision %d stays the latest\n", answer.Revision)

		return
	}
	_, _ = fmt.Fprintf(w, "saved revision %d (%s)\n", answer.Revision, answer.VersionID)
	if answer.References != nil {
		_, _ = fmt.Fprintf(w, "rewrote %d mentions of the old name\n", *answer.References)
	}
}

// diffFlags name the two revisions.
type diffFlags struct{ from, to string }

// registerDiffFlags attaches --from and --to.
func registerDiffFlags(fs *flag.FlagSet) any {
	flags := &diffFlags{}
	fs.StringVar(&flags.from, "from", "", "the earlier revision's id (default: the live one, or the one before --to when that is live)")
	fs.StringVar(&flags.to, "to", "", "the later revision's id (default: the latest)")

	return flags
}

// workflowDiff is two revisions and what differs.
type workflowDiff struct {
	WorkflowID string        `json:"workflowId"`
	From       diffedVersion `json:"from"`
	To         diffedVersion `json:"to"`
	docedit.Diff
}

type diffedVersion struct {
	ID        string `json:"id"`
	Revision  int    `json:"revision"`
	CreatedAt string `json:"createdAt"`
}

// runWorkflowDiff compares two revisions.
func runWorkflowDiff(ctx *Context, args []string) error {
	id, err := requireOneID(args, "workflow id")
	if err != nil {
		return err
	}
	flags, err := verbFlags[diffFlags](ctx)
	if err != nil {
		return err
	}
	var held canvasWorkflow
	if err := ctx.fetchJSON(apiPathOf("workflows", id), nil, &held); err != nil {
		return err
	}
	read := func(versionID string) (canvasRevision, error) {
		if versionID == held.Latest.ID {
			return held.Latest, nil
		}
		var found canvasRevision

		return found, ctx.fetchJSON(apiPathOf("workflows", id, "versions", versionID), nil, &found)
	}
	later := held.Latest
	if flags.to != "" {
		if later, err = read(flags.to); err != nil {
			return err
		}
	}
	fromID := flags.from
	if fromID == "" {
		if held.Active != nil && held.Active.Revision < later.Revision {
			fromID = held.Active.ID
		} else if fromID, err = revisionBefore(ctx, id, later.Revision); err != nil {
			return err
		}
	}
	earlier, err := read(fromID)
	if err != nil {
		return err
	}
	before, err := docedit.Read(earlier.Document)
	if err != nil {
		return err
	}
	after, err := docedit.Read(later.Document)
	if err != nil {
		return err
	}
	version := func(of canvasRevision) diffedVersion {
		return diffedVersion{ID: of.ID, Revision: of.Revision, CreatedAt: of.CreatedAt}
	}
	ctx.Data = workflowDiff{WorkflowID: id, From: version(earlier), To: version(later), Diff: docedit.Compare(before, after)}
	ctx.Primary = id

	return nil
}

// revisionBefore is the id of the newest revision older than one.
func revisionBefore(ctx *Context, id string, revision int) (string, error) {
	found := ""
	err := ctx.walkPages(apiPathOf("workflows", id, "versions"), nil, func(item json.RawMessage) bool {
		var entry canvasRevision
		if json.Unmarshal(item, &entry) == nil && entry.Revision < revision {
			found = entry.ID
		}

		return found == ""
	})
	if err == nil && found == "" {
		err = usageError("revision %d is the workflow's first: there is none to compare it with", revision)
	}

	return found, err
}

func humanWorkflowDiff(w io.Writer, data any) {
	diff, ok := data.(workflowDiff)
	if !ok {
		printResponse(w, data)

		return
	}
	line := func(format string, args ...any) { _, _ = fmt.Fprintf(w, format+"\n", args...) }
	line("revision %d to %d", diff.From.Revision, diff.To.Revision)
	switch {
	case diff.Identical:
		line("no difference")
	case diff.CosmeticOnly:
		line("only positions and notes differ")
	}
	if diff.Name != nil {
		line("name: %v -> %v", diff.Name.Before, diff.Name.After)
	}
	for _, node := range diff.Nodes {
		line("%s node %q (%s)", node.Status, node.Name, node.Type)
		for _, change := range node.Changes {
			line("  %s: %s -> %s", change.Field, shortJSON(change.Before), shortJSON(change.After))
		}
	}
	for _, each := range diff.Connections {
		line("%s connection %s.%s -> %s.%s", each.Status, each.Source, each.SourcePort, each.Target, each.TargetPort)
	}
	for _, change := range diff.Settings {
		line("setting %s: %s -> %s", change.Field, shortJSON(change.Before), shortJSON(change.After))
	}
	for _, name := range diff.PinnedOutput {
		line("pinned output of %q differs", name)
	}
	for _, name := range diff.Other {
		line("%s differ", name)
	}
}

// shortJSON is a value on one line, cut where it gets long.
func shortJSON(value any) string {
	if value == nil {
		return "nothing"
	}
	raw, err := json.Marshal(value)
	if err != nil {
		return fmt.Sprint(value)
	}
	const most = 120
	if text := []rune(string(raw)); len(text) > most {
		return string(text[:most]) + "…"
	}

	return string(raw)
}

package cli

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// workflowImportAllVerb moves a whole n8n export. It stands beside `workflow
// import`, which sends one workflow: this one connects the workflows with each
// other, goes on past the ones that can't be imported and answers one report.
func workflowImportAllVerb() Verb {
	return Verb{
		Path:      "workflow import-all",
		Example:   `kilasflow workflow import-all --file export.json --preview`,
		Operation: "import-workflows",
		Summary: "import every workflow of an n8n export as drafts and connect their calls with each other " +
			"(`--file <path>|-` or `--dir <directory>`; `--preview` saves nothing) (guarded)",
		Flags:         registerImportAllFlags,
		Guarded:       true,
		Refusal:       "creates workflows from an n8n export",
		Preview:       "preview",
		DocumentArray: true,
		Usage:         workflowImportAllUsage,
		Run:           runWorkflowImportAll,
		Human:         humanWorkflowImportAll,
	}
}

// importAllMaxBytes is the largest body the operation takes.
const importAllMaxBytes = 16 << 20

type importAllFlags struct {
	file, dir                               string
	preview, connectByName, includeArchived bool
	workflows                               *pairFlags
	credentials                             stringListFlag
}

func registerImportAllFlags(fs *flag.FlagSet) any {
	flags := &importAllFlags{workflows: newPairFlags()}
	fs.StringVar(&flags.file, "file", "", "n8n export to import, with one or more workflows: a path, or - for stdin")
	fs.StringVar(&flags.dir, "dir", "", "import every .json file in this directory")
	fs.BoolVar(&flags.preview, "preview", false, "show the report and save nothing")
	fs.BoolVar(&flags.connectByName, "connect-by-name", false, "attach the credentials and use the data tables here that have the same name as in n8n")
	fs.Var(&flags.credentials, "credential", "attach a credential in place of one of n8n's, as n8nType:n8nName=credentialId (repeatable)")
	fs.Var(flags.workflows, "workflow", "a workflow that is here already, as n8nId=workflowId: calls go to it, and it is not imported again (repeatable)")
	fs.BoolVar(&flags.includeArchived, "include-archived", false, "import the workflows that are archived in n8n too")

	return flags
}

func workflowImportAllUsage(ctx *Context, args []string) error {
	if err := refusePositional(args, "workflow import-all"); err != nil {
		return err
	}
	flags, err := verbFlags[importAllFlags](ctx)
	if err != nil {
		return err
	}
	switch file, dir := strings.TrimSpace(flags.file), strings.TrimSpace(flags.dir); {
	case file != "" && dir != "":
		return usageError("--file and --dir are mutually exclusive; pass one or the other")
	case file == "" && dir == "":
		return usageError("no document: pass --file <path> (or - for stdin), or --dir <directory>")
	}
	_, err = flags.credentialChoices()

	return err
}

type importAllCredentialChoice struct {
	Type         string `json:"type"`
	Name         string `json:"name"`
	CredentialID string `json:"credentialId"`
}

// credentialChoices reads each --credential. A name may hold both marks, and
// neither a type nor an id can.
func (flags *importAllFlags) credentialChoices() ([]importAllCredentialChoice, error) {
	choices := make([]importAllCredentialChoice, 0, len(flags.credentials))
	for _, raw := range flags.credentials {
		kind, rest, typed := strings.Cut(raw, ":")
		at := strings.LastIndex(rest, "=")
		if !typed || strings.TrimSpace(kind) == "" || at < 0 || strings.TrimSpace(rest[at+1:]) == "" {
			return nil, usageError("--credential %q: want n8nType:n8nName=credentialId, such as telegramApi:Shop bot=cred_1", raw)
		}
		choices = append(choices, importAllCredentialChoice{strings.TrimSpace(kind), rest[:at], strings.TrimSpace(rest[at+1:])})
	}

	return choices, nil
}

type importAllFile struct {
	Name    string          `json:"name,omitempty"`
	Content json.RawMessage `json:"content"`
}

func runWorkflowImportAll(ctx *Context, _ []string) error {
	flags, err := verbFlags[importAllFlags](ctx)
	if err != nil {
		return err
	}
	files, err := flags.read(ctx)
	if err != nil {
		return err
	}
	choices, err := flags.credentialChoices()
	if err != nil {
		return err
	}
	body, err := json.Marshal(struct {
		Files           []importAllFile             `json:"files"`
		Preview         bool                        `json:"preview,omitempty"`
		WorkflowIDs     map[string]string           `json:"workflowIds,omitempty"`
		Credentials     []importAllCredentialChoice `json:"credentials,omitempty"`
		ConnectByName   bool                        `json:"connectByName,omitempty"`
		IncludeArchived bool                        `json:"includeArchived,omitempty"`
	}{files, flags.preview, flags.workflows.first(), choices, flags.connectByName, flags.includeArchived})
	if err != nil {
		return usageError("could not render the import request: %v", err)
	}
	if len(body) > importAllMaxBytes {
		return usageError("the export is %d MB, and one import takes 16: import it in parts, and give each part the earlier ones' workflowIds with --workflow", len(body)>>20)
	}
	resp, err := ctx.Client.Do(ctx.Ctx, http.MethodPost, apiPath("/workflows/import-all"), nil, nil, body)
	if err != nil {
		return err
	}

	ctx.Data = jsonOrText(resp.Body)
	var report importAllReport
	if json.Unmarshal(resp.Body, &report) == nil {
		ids := []string{}
		for _, one := range report.Workflows {
			if one.Status == "imported" {
				ids = append(ids, one.WorkflowID)
			}
		}
		ctx.Primary = strings.Join(ids, "\n")
	}

	return nil
}

// read is what --file or --dir names. A file of a directory that isn't JSON goes
// along as its text, so that the report lists it beside the others.
func (flags *importAllFlags) read(ctx *Context) ([]importAllFile, error) {
	if path := strings.TrimSpace(flags.file); path != "" {
		document, err := readDocument(ctx.Env.localFS(), path, ctx.Env.Stdin)
		if err != nil {
			return nil, err
		}
		name := ""
		if path != "-" {
			name = filepath.Base(path)
		}

		return []importAllFile{{name, document}}, nil
	}

	dir := strings.TrimSpace(flags.dir)
	entries, err := ctx.Env.localFS().ReadDir(dir)
	if err != nil {
		return nil, usageError("could not read the directory %s: %v", dir, err)
	}
	files := []importAllFile{}
	for _, entry := range entries {
		if entry.IsDir() || !strings.EqualFold(filepath.Ext(entry.Name()), ".json") {
			continue
		}
		raw, err := ctx.Env.localFS().ReadFile(filepath.Join(dir, entry.Name()))
		if err != nil {
			return nil, usageError("could not read %s: %v", filepath.Join(dir, entry.Name()), err)
		}
		if !json.Valid(raw) {
			if raw, err = json.Marshal(string(raw)); err != nil {
				return nil, usageError("could not render %s: %v", entry.Name(), err)
			}
		}
		files = append(files, importAllFile{entry.Name(), raw})
	}
	if len(files) == 0 {
		return nil, usageError("the directory %s holds no .json file to import", dir)
	}
	sort.Slice(files, func(a, b int) bool { return files[a].Name < files[b].Name })

	return files, nil
}

// importAllReport is the part of the answer that a terminal shows.
type importAllReport struct {
	Preview   bool `json:"preview"`
	Found     int  `json:"found"`
	Imported  int  `json:"imported"`
	Blocked   int  `json:"blocked"`
	Failed    int  `json:"failed"`
	Skipped   int  `json:"skipped"`
	Workflows []struct {
		Name       string `json:"name"`
		Status     string `json:"status"`
		Reason     string `json:"reason"`
		WorkflowID string `json:"workflowId"`
		Blocking   int    `json:"blocking"`
		Lossy      int    `json:"lossy"`
		Dropped    int    `json:"dropped"`
	} `json:"workflows"`
	Credentials []struct {
		Type       string   `json:"type"`
		Name       string   `json:"name"`
		LocalTypes []string `json:"localTypes"`
		Nodes      int      `json:"nodes"`
		Attached   int      `json:"attached"`
	} `json:"credentials"`
	DataTables []struct {
		Name      string `json:"name"`
		Nodes     int    `json:"nodes"`
		Connected int    `json:"connected"`
	} `json:"dataTables"`
	UnsupportedNodes []struct {
		Type        string `json:"type"`
		Nodes       int    `json:"nodes"`
		Replacement string `json:"replacement"`
	} `json:"unsupportedNodes"`
	MissingWorkflows []struct {
		N8NWorkflowID string   `json:"n8nWorkflowId"`
		Name          string   `json:"name"`
		CalledBy      []string `json:"calledBy"`
	} `json:"missingWorkflows"`
}

// humanWorkflowImportAll prints the counts, a line for each workflow in the order
// they need attention, and what several of them wait for.
func humanWorkflowImportAll(w io.Writer, data any) {
	raw, ok := data.(json.RawMessage)
	var report importAllReport
	if !ok || json.Unmarshal(raw, &report) != nil {
		printJSONValue(w, data)

		return
	}
	imported := "imported"
	if report.Preview {
		imported = "would import"
	}
	printKV(w, [][2]string{
		{"found", strconv.Itoa(report.Found)},
		{imported, strconv.Itoa(report.Imported)},
		{"blocked", strconv.Itoa(report.Blocked)},
		{"failed", strconv.Itoa(report.Failed)},
		{"skipped", strconv.Itoa(report.Skipped)},
	})
	fmt.Fprintln(w)
	rows := make([][]string, 0, len(report.Workflows))
	for _, one := range report.Workflows {
		rows = append(rows, []string{one.Status, one.WorkflowID, one.Name, strconv.Itoa(one.Blocking), strconv.Itoa(one.Lossy + one.Dropped), one.Reason})
	}
	printTable(w, []string{"status", "id", "name", "blocking", "other", "reason"}, rows)
	if len(report.Credentials) > 0 {
		fmt.Fprintln(w)
		rows = rows[:0]
		for _, one := range report.Credentials {
			rows = append(rows, []string{one.Name, one.Type, strings.Join(one.LocalTypes, ", "), fmt.Sprintf("%d of %d", one.Attached, one.Nodes)})
		}
		printTable(w, []string{"credential", "type in n8n", "type here", "attached"}, rows)
	}
	if len(report.DataTables) > 0 {
		fmt.Fprintln(w)
		rows = rows[:0]
		for _, one := range report.DataTables {
			rows = append(rows, []string{one.Name, fmt.Sprintf("%d of %d", one.Connected, one.Nodes)})
		}
		printTable(w, []string{"data table", "connected"}, rows)
	}
	if len(report.UnsupportedNodes) > 0 {
		fmt.Fprintln(w)
		for _, one := range report.UnsupportedNodes {
			fmt.Fprintf(w, "to replace: %s (%d)\n", one.Type, one.Nodes)
			printReplacement(w, one.Replacement)
		}
	}
	if len(report.MissingWorkflows) > 0 {
		fmt.Fprintln(w)
		for _, one := range report.MissingWorkflows {
			name := one.N8NWorkflowID
			if one.Name != "" {
				name = one.Name + " (" + name + ")"
			}
			fmt.Fprintf(w, "not imported: %s, called by %s\n", name, strings.Join(one.CalledBy, ", "))
		}
	}
}

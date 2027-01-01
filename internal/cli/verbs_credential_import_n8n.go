package cli

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
)

// credentialImportN8NVerb moves the credentials of an n8n server. The file is read on
// this machine, and each credential goes to the server like one that `credential create`
// sends. Nothing the verb prints repeats a value of the file.
func credentialImportN8NVerb() Verb {
	return Verb{
		Path:      "credential import-n8n",
		Example:   `kilasflow credential import-n8n --file credentials.json --preview`,
		Operation: "create-credential",
		Summary: "store the credentials of `n8n export:credentials --all --decrypted` " +
			"(`--file <path>|-`; `--preview` stores nothing) (guarded)",
		Guarded: true,
		Refusal: "stores every credential of an n8n export",
		Preview: "preview",
		Flags: func(fs *flag.FlagSet) any {
			flags := &credentialImportFlags{}
			fs.StringVar(&flags.file, "file", "", "the decrypted credentials export of n8n: a path, or - for stdin")
			fs.BoolVar(&flags.preview, "preview", false, "show what would be stored, without any value, and store nothing")

			return flags
		},
		Usage: func(ctx *Context, args []string) error {
			if err := refusePositional(args, "credential import-n8n"); err != nil {
				return err
			}
			flags, err := verbFlags[credentialImportFlags](ctx)
			if err == nil && strings.TrimSpace(flags.file) == "" {
				return usageError("no document: pass --file <path>, or --file - to read it from stdin")
			}

			return err
		},
		Run:   runCredentialImportN8N,
		Human: humanCredentialImportN8N,
	}
}

type credentialImportFlags struct {
	file    string
	preview bool
}

// credentialImportReport is the answer. It names fields and never what they hold.
type credentialImportReport struct {
	Preview     bool                    `json:"preview"`
	Found       int                     `json:"found"`
	Created     int                     `json:"created"`
	Existing    int                     `json:"existing"`
	Skipped     int                     `json:"skipped"`
	Failed      int                     `json:"failed"`
	Credentials []credentialImportEntry `json:"credentials"`
}

// The states of a credential in the report. With --preview "created" is what a real
// import would create.
const (
	credentialCreated  = "created"
	credentialExisting = "existing"
	credentialSkipped  = "skipped"
	credentialFailed   = "failed"
)

type credentialImportEntry struct {
	Name    string   `json:"name"`
	N8NType string   `json:"n8nType"`
	Type    string   `json:"type,omitempty"`
	Status  string   `json:"status"`
	ID      string   `json:"id,omitempty"`
	Reason  string   `json:"reason,omitempty"`
	Notes   []string `json:"notes,omitempty"`
}

func runCredentialImportN8N(ctx *Context, _ []string) error {
	flags, err := verbFlags[credentialImportFlags](ctx)
	if err != nil {
		return err
	}
	document, err := readDocument(ctx.Env.localFS(), flags.file, ctx.Env.Stdin)
	if err != nil {
		return err
	}
	types, err := credentialTypesHere(ctx)
	if err != nil {
		return err
	}
	credentials, err := n8n.MoveCredentials(document, types)
	if err != nil {
		return usageError("%v", err)
	}
	here, err := credentialsHere(ctx)
	if err != nil {
		return err
	}

	report := credentialImportReport{Preview: flags.preview, Found: len(credentials), Credentials: []credentialImportEntry{}}
	ids := []string{}
	for _, credential := range credentials {
		entry := credentialImportEntry{Name: credential.Name, N8NType: credential.N8NType, Type: credential.Type, Notes: credential.Notes}
		switch id, exists := here[credentialKey{credential.Type, credential.Name}]; {
		case credential.Problem != "":
			entry.Status, entry.Reason = credentialSkipped, credential.Problem
			report.Skipped++
		case exists:
			// A second try after one that broke off must not store the first ones again.
			entry.Status, entry.ID, entry.Notes = credentialExisting, id, nil
			report.Existing++
		case flags.preview:
			entry.Status = credentialCreated
			report.Created++
		default:
			if entry.ID, err = createMovedCredential(ctx, credential); err != nil {
				if !aboutOneCredential(err) {
					return stoppedImport(err, report.Created)
				}
				entry.Status, entry.Reason = credentialFailed, withoutValues(err, credential)
				report.Failed++

				break
			}
			entry.Status = credentialCreated
			report.Created++
			ids = append(ids, entry.ID)
		}
		report.Credentials = append(report.Credentials, entry)
	}
	ctx.Data, ctx.Primary = report, strings.Join(ids, "\n")

	return nil
}

func credentialTypesHere(ctx *Context) ([]n8n.CredentialType, error) {
	resp, err := ctx.Client.Do(ctx.Ctx, http.MethodGet, apiPath("/credential-types"), nil, nil, nil)
	if err != nil {
		return nil, err
	}
	var served []struct {
		ID     string `json:"id"`
		Fields []struct {
			Key      string `json:"key"`
			Required bool   `json:"required"`
		} `json:"fields"`
	}
	if err := json.Unmarshal(resp.Body, &served); err != nil {
		return nil, fmt.Errorf("read the credential types of the server: %w", err)
	}
	types := make([]n8n.CredentialType, 0, len(served))
	for _, kind := range served {
		one := n8n.CredentialType{ID: kind.ID}
		for _, field := range kind.Fields {
			one.Fields = append(one.Fields, field.Key)
			if field.Required {
				one.Required = append(one.Required, field.Key)
			}
		}
		types = append(types, one)
	}

	return types, nil
}

type credentialKey struct{ kind, name string }

// credentialsHere is the id of each stored credential by its type and name.
func credentialsHere(ctx *Context) (map[credentialKey]string, error) {
	here := map[credentialKey]string{}
	query := url.Values{"limit": {"500"}}
	for {
		page, err := ctx.listPage("/credentials", query)
		if err != nil {
			return nil, err
		}
		for _, raw := range page.Items {
			here[credentialKey{fieldValue(raw, "type"), fieldValue(raw, "name")}] = fieldValue(raw, "id")
		}
		if page.NextCursor == "" {
			return here, nil
		}
		query.Set("cursor", page.NextCursor)
	}
}

func createMovedCredential(ctx *Context, credential n8n.MovedCredential) (string, error) {
	body, err := json.Marshal(struct {
		Name           string            `json:"name"`
		Type           string            `json:"type"`
		Fields         map[string]string `json:"fields"`
		AllowedDomains []string          `json:"allowedDomains,omitempty"`
	}{credential.Name, credential.Type, credential.Fields, credential.AllowedDomains})
	if err != nil {
		return "", err
	}
	resp, err := ctx.Client.Do(ctx.Ctx, http.MethodPost, apiPath("/credentials"), nil, nil, body)
	if err != nil {
		return "", err
	}

	return fieldValue(resp.Body, "id"), nil
}

// aboutOneCredential says whether the server refused what one credential holds. Anything
// else, such as a key that may not store credentials, would meet the next one too.
func aboutOneCredential(err error) bool {
	var refused *ExitError

	return errors.As(err, &refused) && (refused.Status == http.StatusUnprocessableEntity || refused.Status == http.StatusBadRequest)
}

func stoppedImport(err error, created int) error {
	var refused *ExitError
	if created > 0 && errors.As(err, &refused) {
		stopped := *refused
		stopped.Message = fmt.Sprintf("%s (%d credentials were stored before this; run it again and they are left alone)", refused.Message, created)

		return &stopped
	}

	return err
}

// withoutValues is why the server refused a credential, in its words less any value of
// the credential that they repeat.
func withoutValues(err error, credential n8n.MovedCredential) string {
	reason := err.Error()
	var refused *ExitError
	if errors.As(err, &refused) {
		reason = refused.Message
	}
	for field, value := range credential.Fields {
		if len(value) > 2 {
			reason = strings.ReplaceAll(reason, value, "<"+field+">")
		}
	}

	return reason
}

func humanCredentialImportN8N(w io.Writer, data any) {
	report, ok := data.(credentialImportReport)
	if !ok {
		printJSONValue(w, data)

		return
	}
	created := "created"
	if report.Preview {
		created = "would create"
	}
	printKV(w, [][2]string{
		{"found", strconv.Itoa(report.Found)},
		{created, strconv.Itoa(report.Created)},
		{"already here", strconv.Itoa(report.Existing)},
		{"skipped", strconv.Itoa(report.Skipped)},
		{"failed", strconv.Itoa(report.Failed)},
	})
	if len(report.Credentials) > 0 {
		fmt.Fprintln(w)
		rows := make([][]string, 0, len(report.Credentials))
		for _, one := range report.Credentials {
			status := one.Status
			if report.Preview && status == credentialCreated {
				status = "would create"
			}
			rows = append(rows, []string{status, one.ID, one.Name, one.N8NType, one.Type, one.Reason})
		}
		printTable(w, []string{"status", "id", "name", "type in n8n", "type here", "reason"}, rows)
	}
	first := true
	for _, one := range report.Credentials {
		for _, note := range one.Notes {
			if first {
				fmt.Fprintln(w)
				first = false
			}
			fmt.Fprintf(w, "%s: %s\n", one.Name, note)
		}
	}
	if !report.Preview {
		fmt.Fprintln(w, "\nThe export holds every secret as plain text: delete it now.\n"+
			"Import the workflows with workflow import-all --connect-by-name, and their nodes get these credentials.")
	}
}

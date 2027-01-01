package loadoptions

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/credentials"
	"github.com/kilaslab/kilas-flow/internal/property"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
)

// The loaders behind the Airtable node's pickers. They read Airtable's
// metadata API, which needs the schema.bases:read scope; a token without it
// gets an explanation and the By ID modes, not a failure.
const (
	// AirtableBasesLoader lists the bases the token was granted.
	AirtableBasesLoader = "airtable.bases"
	// AirtableTablesLoader lists the tables of one base, valued by table ID.
	AirtableTablesLoader = "airtable.tables"
	// AirtableFieldsLoader lists the fields of one table, valued by name.
	AirtableFieldsLoader = "airtable.fields"
	// AirtableColumnsLoader is the schema loader behind the columns mapper.
	AirtableColumnsLoader = "airtable.columns"
)

const airtableCredentialType = "airtableTokenApi"

// airtableMetaBase is a variable only so a test can aim it at a stub.
var airtableMetaBase = "https://api.airtable.com/v0/meta"

var (
	airtableBaseID     = regexp.MustCompile(`^app[A-Za-z0-9]{14}$`)
	airtableBaseInLink = regexp.MustCompile(`airtable\.com/(app[A-Za-z0-9]{14})(?:[/?#]|$)`)
	airtableTableLink  = regexp.MustCompile(`airtable\.com/app[A-Za-z0-9]{14}/(tbl[A-Za-z0-9]{14})(?:[/?#]|$)`)
)

// airtableScopeAdvice is what a picker says when the token may not read a
// base's structure.
const airtableScopeAdvice = "Airtable did not let this token read the base's structure. " +
	"Give the token the schema.bases:read scope and access to the base, or choose By ID."

// RegisterAirtable installs the Airtable pickers' loaders. Each call carries
// the checks a run's request would: the egress policy, the credential's
// allowed hosts, the redirect scope and the credential's own authentication.
func RegisterAirtable(resolver *Resolver) error {
	if resolver == nil {
		return fmt.Errorf("an options resolver is required")
	}
	for name, loader := range map[string]InternalLoader{
		AirtableBasesLoader:  airtableBases(resolver.policy),
		AirtableTablesLoader: airtableTables(resolver.policy),
		AirtableFieldsLoader: airtableFields(resolver.policy),
	} {
		if err := resolver.RegisterInternal(name, loader); err != nil {
			return err
		}
	}
	return resolver.RegisterSchema(AirtableColumnsLoader, airtableColumns(resolver.policy))
}

// airtableGet reads one metadata URL as the scope's token.
func airtableGet(ctx context.Context, policy safehttp.Policy, scope Scope, rawURL string, query url.Values) ([]byte, int, error) {
	if scope.Credential == nil {
		return nil, 0, fmt.Errorf("this field needs an Airtable Personal Access Token credential before it can be filled in")
	}
	record := scope.Credential.Record
	if record.Type != airtableCredentialType {
		return nil, 0, fmt.Errorf("%q is not an Airtable Personal Access Token credential", record.Name)
	}
	target, err := url.Parse(rawURL)
	if err != nil {
		return nil, 0, fmt.Errorf("this field's request is not a valid URL")
	}
	if query != nil {
		target.RawQuery = query.Encode()
	}
	if err := policy.CheckURL(target); err != nil {
		return nil, 0, err
	}
	if !record.AllowsHost(target.Hostname()) {
		return nil, 0, fmt.Errorf("request target is not allowed: this credential cannot reach that host")
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
	if err != nil {
		return nil, 0, fmt.Errorf("this field's request could not be built")
	}
	request = request.WithContext(safehttp.WithCredentialScope(request.Context(), record.RedirectScope()))
	credentialType, known := credentials.Default().Get(record.Type)
	if !known {
		return nil, 0, fmt.Errorf("this credential's type is not registered on this server")
	}
	if err := credentials.ApplyAuthentication(request, credentialType, scope.Credential.Fields); err != nil {
		return nil, 0, err
	}
	response, err := safehttp.NewClient(policy).Do(request)
	if err != nil {
		return nil, 0, safehttp.RedactError(err)
	}
	defer response.Body.Close()
	body, _, err := policy.ReadResponse(response)
	if err != nil {
		return nil, 0, fmt.Errorf("Airtable's answer could not be read")
	}
	return body, response.StatusCode, nil
}

// airtableBaseOf reads the base a dependency names: an ID, or a link that
// holds one. "" means none is chosen yet.
func airtableBaseOf(value string) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "", nil
	}
	if match := airtableBaseInLink.FindStringSubmatch(value); match != nil {
		return match[1], nil
	}
	if !airtableBaseID.MatchString(value) {
		return "", fmt.Errorf("that base is neither a base ID (app…) nor a link to a base")
	}
	return value, nil
}

func airtableBases(policy safehttp.Policy) InternalLoader {
	return func(ctx context.Context, scope Scope) (Result, error) {
		options := []Option{}
		offset := ""
		// Ten pages of a thousand bases is more than a picker can show.
		for page := 0; page < 10; page++ {
			query := url.Values{}
			if offset != "" {
				query.Set("offset", offset)
			}
			body, status, err := airtableGet(ctx, policy, scope, airtableMetaBase+"/bases", query)
			if err != nil {
				return Result{}, err
			}
			if refusedForScope(status) {
				return Result{Options: []Option{}, Reason: airtableScopeAdvice}, nil
			}
			if status >= 400 {
				return Result{}, fmt.Errorf("Airtable answered %d", status)
			}
			var payload struct {
				Bases []struct {
					ID   string `json:"id"`
					Name string `json:"name"`
				} `json:"bases"`
				Offset string `json:"offset"`
			}
			if err := json.Unmarshal(body, &payload); err != nil {
				return Result{}, fmt.Errorf("Airtable's list of bases was not JSON")
			}
			for _, base := range payload.Bases {
				options = append(options, Option{Label: base.Name, Value: base.ID})
			}
			if payload.Offset == "" {
				return Result{Options: options}, nil
			}
			offset = payload.Offset
		}
		return Result{Options: options, Reason: "Showing the first bases only. For another one, choose By ID."}, nil
	}
}

type airtableField struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Type string `json:"type"`
}

type airtableTable struct {
	ID     string          `json:"id"`
	Name   string          `json:"name"`
	Fields []airtableField `json:"fields"`
}

// airtableBaseTables reads a base's tables, or a reason the picker can show.
func airtableBaseTables(ctx context.Context, policy safehttp.Policy, scope Scope) ([]airtableTable, string, error) {
	baseID, err := airtableBaseOf(scope.Dependencies["base"])
	if err != nil {
		return nil, "", err
	}
	if baseID == "" {
		return nil, "choose a base first", nil
	}
	body, status, err := airtableGet(ctx, policy, scope, airtableMetaBase+"/bases/"+url.PathEscape(baseID)+"/tables", nil)
	if err != nil {
		return nil, "", err
	}
	switch {
	case status == http.StatusNotFound || refusedForScope(status):
		return nil, airtableScopeAdvice, nil
	case status >= 400:
		return nil, "", fmt.Errorf("Airtable answered %d", status)
	}
	var payload struct {
		Tables []airtableTable `json:"tables"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, "", fmt.Errorf("Airtable's list of tables was not JSON")
	}
	return payload.Tables, "", nil
}

func airtableTables(policy safehttp.Policy) InternalLoader {
	return func(ctx context.Context, scope Scope) (Result, error) {
		tables, reason, err := airtableBaseTables(ctx, policy, scope)
		if err != nil {
			return Result{}, err
		}
		options := make([]Option, 0, len(tables))
		for _, table := range tables {
			options = append(options, Option{Label: table.Name, Value: table.ID})
		}
		return Result{Options: options, Reason: reason}, nil
	}
}

// airtableTableNamed finds the table a dependency names: a table ID, a link
// holding one, or a table's name.
func airtableTableNamed(tables []airtableTable, value string) (airtableTable, bool) {
	value = strings.TrimSpace(value)
	if match := airtableTableLink.FindStringSubmatch(value); match != nil {
		value = match[1]
	}
	for _, table := range tables {
		if table.ID == value {
			return table, true
		}
	}
	for _, table := range tables {
		if table.Name == value {
			return table, true
		}
	}
	return airtableTable{}, false
}

// airtableTableFields reads the fields of the table the scope names.
func airtableTableFields(ctx context.Context, policy safehttp.Policy, scope Scope) ([]airtableField, string, error) {
	tables, reason, err := airtableBaseTables(ctx, policy, scope)
	if err != nil || reason != "" {
		return nil, reason, err
	}
	name := strings.TrimSpace(scope.Dependencies["table"])
	if name == "" {
		return nil, "choose a table first", nil
	}
	table, found := airtableTableNamed(tables, name)
	if !found {
		return nil, "The base has no table with that ID or name.", nil
	}
	return table.Fields, "", nil
}

func airtableFields(policy safehttp.Policy) InternalLoader {
	return func(ctx context.Context, scope Scope) (Result, error) {
		fields, reason, err := airtableTableFields(ctx, policy, scope)
		if err != nil {
			return Result{}, err
		}
		options := make([]Option, 0, len(fields))
		for _, field := range fields {
			options = append(options, Option{Label: field.Name, Value: field.Name})
		}
		return Result{Options: options, Reason: reason}, nil
	}
}

// airtableComputed are the field types Airtable fills in itself, which a write
// may not set.
var airtableComputed = map[string]bool{
	"autoNumber": true, "button": true, "count": true, "createdBy": true, "createdTime": true,
	"externalSyncSource": true, "formula": true, "lastModifiedBy": true, "lastModifiedTime": true,
	"lookup": true, "multipleLookupValues": true, "rollup": true, "aiText": true,
}

// airtableMapperType is the mapper's type for an Airtable field type.
func airtableMapperType(fieldType string) string {
	switch fieldType {
	case "number", "currency", "percent", "rating", "duration", "autoNumber", "count":
		return "number"
	case "checkbox":
		return "boolean"
	case "date", "dateTime", "createdTime", "lastModifiedTime":
		return "dateTime"
	case "multipleSelects", "multipleRecordLinks", "multipleAttachments", "multipleCollaborators", "multipleLookupValues":
		return "array"
	case "singleCollaborator", "barcode", "createdBy", "lastModifiedBy", "button":
		return "object"
	default:
		return "string"
	}
}

// airtableColumns answers the columns mapper: one column per field, named by
// the field's name as records carry it. Update and Create or Update also offer
// the record's id, which addresses a record directly.
func airtableColumns(policy safehttp.Policy) SchemaLoader {
	return func(ctx context.Context, scope Scope) (property.MapperSchema, error) {
		fields, reason, err := airtableTableFields(ctx, policy, scope)
		if err != nil {
			return property.MapperSchema{}, err
		}
		schema := property.MapperSchema{Reason: reason}
		operation := strings.TrimSpace(scope.Dependencies["operation"])
		if operation == "update" || operation == "upsert" {
			schema.Fields = append(schema.Fields, property.MapperField{
				ID: "id", DisplayName: "id", Type: "string", CanBeUsedToMatch: true, DefaultMatch: true,
			})
		}
		for _, field := range fields {
			computed := airtableComputed[field.Type]
			schema.Fields = append(schema.Fields, property.MapperField{
				ID: field.Name, DisplayName: field.Name, Type: airtableMapperType(field.Type),
				ReadOnly: computed, CanBeUsedToMatch: !computed || field.Type == "autoNumber" || field.Type == "formula",
			})
		}
		return schema, nil
	}
}

// refusedForScope is the status a token that lacks a scope is answered with.
func refusedForScope(status int) bool {
	return status == http.StatusUnauthorized || status == http.StatusForbidden
}

package cli

import (
	"net/http"
	"strconv"
)

// credentialTypeVerbs are the credential verbs that need no stored credential:
// the catalogue of types, and a probe of fields that have not been saved.
//
// Deliberately absent: the OAuth sign-in. `start-credential-oauth` answers an
// address and a cookie that binds the sign-in to the client that asked, and the
// provider's callback is accepted only from a browser holding that cookie. An
// address this CLI obtained would fail for whoever opened it, so a person
// presses Connect in the editor.
func credentialTypeVerbs() []Verb {
	return []Verb{
		{
			Path:      "credential types",
			Example:   `kilasflow credential types`,
			Operation: "list-credential-types",
			Summary:   "list the credential types the server knows, with the fields each takes",
			Run:       runCredentialTypes,
			Human:     humanResourceList("id", "displayName"),
		},
		{
			Path:      "credential test-payload",
			Example:   `kilasflow credential test-payload httpHeaderAuth --file credential-fields.json`,
			Operation: "test-credential-payload",
			Summary:   "probe credential fields without saving them (`--file <path>|-`)",
			Args:      []Arg{arg("credential type")},
			Flags:     registerCreateFlags("credential payload"),
			Run:       runCredentialTestPayload,
			Human:     humanCredentialTest,
		},
	}
}

// runCredentialTypes reads the catalogue of credential types.
func runCredentialTypes(ctx *Context, args []string) error {
	if err := refusePositional(args, "credential types"); err != nil {
		return err
	}
	list, err := ctx.listPage("/credential-types", nil)
	if err != nil {
		return err
	}

	return listPageResult(ctx, list)
}

// runCredentialTestPayload probes fields that have not been saved. The verdict
// is the answer, as it is for `credential test`: a probe that fails exits 0 and
// --quiet prints false.
func runCredentialTestPayload(ctx *Context, args []string) error {
	credentialType, err := requireOneID(args, "credential type")
	if err != nil {
		return err
	}
	document, err := credentialDocument(ctx, "credential test-payload")
	if err != nil {
		return err
	}
	resp, err := ctx.Client.Do(ctx.Ctx, http.MethodPost, apiPath(apiPathOf("credential-types", credentialType, "test")), nil, nil, document)
	if err != nil {
		return err
	}
	ctx.Data = jsonOrText(resp.Body)
	ctx.Primary = strconv.FormatBool(credentialVerdict(resp.Body))

	return nil
}

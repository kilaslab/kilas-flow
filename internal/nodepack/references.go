package nodepack

import (
	"fmt"
	"slices"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/credentials"
	"github.com/kilaslab/kilas-flow/internal/triggerfilter"
	"github.com/kilaslab/kilas-flow/internal/webhook"
)

// This file checks the names a pack points at something with: a delivery
// shape, a credential type, a field a lifecycle request writes into its
// template. A wrong one used to register like a right one and fail in use —
// a misspelt shape gives every item the envelope, a credential type nobody
// declares leaves a node nobody can configure, and a template sends the
// placeholder's own text to the customer's service.
//
// `pack validate` and `pack install` refuse them. A server that starts with
// such a pack already in its packs directory only logs them (DirIssues): the
// pack loaded before this check existed, and an upgrade that then refused to
// start would take down every workflow beside the one that is wrong.

// What an unknown credential type means depends on how much is known: one pack
// on its own cannot tell what a sibling declares, and a whole server can.
const (
	unknownTypeAlone = "credential type %q is neither built in nor declared by this pack: unless another installed pack declares it, nobody can attach a credential to the node"
	unknownTypeHere  = "credential type %q is declared by nothing on this server, so nobody can attach a credential to the node"
)

// checkReferences reports each name in the pack that points at nothing, with
// credential types resolved by lookup and an unknown one worded by unknown.
func checkReferences(pack *Pack, lookup credentialLookup, unknown string) []Issue {
	var issues []Issue
	fail := func(path, format string, args ...any) {
		issues = append(issues, Issue{Path: path, Message: fmt.Sprintf(format, args...)})
	}
	for _, required := range credentialReferences(pack) {
		if _, known := lookup(required.id); !known {
			issues = append(issues, Issue{Path: required.path, Warning: true, Message: fmt.Sprintf(unknown, required.id)})
		}
	}
	trigger := pack.Trigger
	if trigger == nil || trigger.picksEvents() {
		return issues
	}

	if shape := webhook.Shape(trigger.Shape); shape != "" && !slices.Contains(webhook.Shapes(), shape) {
		fail("$.trigger.shape", "unknown shape %q: want one of %s", trigger.Shape, joinNames(webhook.Shapes()))
	}
	// A type the pack declares itself is checkCredentialTypes' to compare.
	if hmac := trigger.HMAC; hmac != nil && hmac.SecretCredential != nil && !declaresCredentialType(pack, hmac.SecretCredential.Type) {
		if missing := missingField(lookup, hmac.SecretCredential.Type, hmac.SecretCredential.Field); missing != "" {
			fail("$.trigger.hmac.secretCredential.field", "%s", missing)
		}
	}
	if trigger.Lifecycle == nil {
		return issues
	}
	for _, request := range []struct {
		name       string
		descriptor *webhook.RequestDescriptor
	}{{"check", trigger.Lifecycle.Check}, {"set", trigger.Lifecycle.Set}, {"remove", trigger.Lifecycle.Remove}} {
		if request.descriptor != nil {
			checkLifecycleRequest(pack, request.descriptor, lookup, "$.trigger.lifecycle."+request.name, fail)
		}
	}
	return issues
}

// checkLifecycleRequest checks what one request of a lifecycle reads. What it
// captured is RequestLifecycle.Validate's to check.
func checkLifecycleRequest(pack *Pack, request *webhook.RequestDescriptor, lookup credentialLookup, at string, fail func(path, format string, args ...any)) {
	// A node carries credentials of the types its pack requires and no other,
	// the rule RegisterTrigger holds an HMAC's credential to.
	if request.CredentialType != "" && request.CredentialType != pack.CredentialType {
		fail(at+".credentialType", "the request names credential type %q, but the pack's credentialType is %q, and a node carries only that one",
			request.CredentialType, pack.CredentialType)
		return
	}
	for _, read := range request.References() {
		where := at + "." + read.Place
		switch {
		case read.Family == "Parameter" || read.Family == "ParameterJSON":
			if !slices.ContainsFunc(pack.Parameters, func(parameter Parameter) bool { return parameter.Key == read.Name }) &&
				read.Name != triggerfilter.ParameterKey {
				fail(where, "the template reads {{ .%s.%s }}, and the pack declares no parameter %q", read.Family, read.Name, read.Name)
			}
		case read.Family != "" || read.Name == "PublicURL" || read.Name == "Route":
		case request.CredentialType == "":
			fail(where, "the template reads {{ .%s }}, which could only be a field of a credential, and the request names no credentialType", read.Name)
		default:
			if missing := missingField(lookup, request.CredentialType, read.Name); missing != "" {
				fail(where, "the template reads {{ .%s }}, and %s", read.Name, missing)
			}
		}
	}
}

// missingField says that a credential type has no field of that name, or "".
// It says nothing of a type that is not known, nor of one an OAuth sign-in
// fills, which holds more than its form shows.
func missingField(lookup credentialLookup, id, field string) string {
	credentialType, known := lookup(id)
	if !known || credentials.IsOAuth(id) {
		return ""
	}
	fields := make([]string, 0, len(credentialType.Properties))
	for _, declared := range credentialType.Properties {
		if declared.Key == field {
			return ""
		}
		fields = append(fields, declared.Key)
	}
	return fmt.Sprintf("credential type %q has no field %q: want one of %s", id, field, joinNames(fields))
}

func declaresCredentialType(pack *Pack, id string) bool {
	return slices.ContainsFunc(pack.CredentialTypes, func(declared CredentialType) bool { return declared.ID == id })
}

// credentialReference is a credential type a pack asks for, and where.
type credentialReference struct{ path, id string }

func credentialReferences(pack *Pack) []credentialReference {
	var found []credentialReference
	if id := strings.TrimSpace(pack.CredentialType); id != "" {
		found = append(found, credentialReference{"$.credentialType", id})
	}
	if pack.Module != nil {
		for index, credential := range pack.Module.Credentials {
			if id := strings.TrimSpace(credential.Type); id != "" {
				found = append(found, credentialReference{fmt.Sprintf("$.module.credentials[%d].type", index), id})
			}
		}
	}
	return found
}

func joinNames[Name ~string](names []Name) string {
	texts := make([]string, len(names))
	for index, name := range names {
		texts[index] = string(name)
	}
	return strings.Join(texts, ", ")
}

// DirIssues lists the names in the given packs that point at nothing, judged
// against every credential type the server knows. The packs have loaded: this
// is for the log line that says what in them cannot work.
func DirIssues(types *credentials.Registry, dirs []PackDir) ([]Issue, error) {
	var issues []Issue
	for _, dir := range dirs {
		pack, err := readPackDir(dir.Parent, dir.Name)
		if err != nil {
			return issues, err
		}
		for _, issue := range checkReferences(pack, registryCredentialLookup(types), unknownTypeHere) {
			issue.File = dir.Name
			issues = append(issues, issue)
		}
	}
	return issues, nil
}

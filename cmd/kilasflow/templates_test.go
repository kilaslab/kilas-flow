package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/shippedcatalogue"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// The templates in the documentation are copied into servers as they stand, so
// each has to be a workflow that this version takes: every node type and version
// is there, every setting is one the node knows, and every connection fits.
func TestEveryTemplateIsAWorkflowThisVersionTakes(t *testing.T) {
	registry := node.NewRegistry()
	if err := shippedcatalogue.Register(registry); err != nil {
		t.Fatalf("shippedcatalogue.Register() error = %v", err)
	}
	files, err := filepath.Glob("../../examples/templates/*.json")
	if err != nil || len(files) == 0 {
		t.Fatalf("no templates found: %v", err)
	}
	for _, file := range files {
		slug := strings.TrimSuffix(filepath.Base(file), ".json")
		t.Run(slug, func(t *testing.T) {
			raw, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			// The one placeholder that stands where only an address may.
			raw = bytes.ReplaceAll(raw, []byte("YOUR_API_ADDRESS"), []byte("https://api.example.com"))
			var document workflow.Document
			decoder := json.NewDecoder(bytes.NewReader(raw))
			decoder.DisallowUnknownFields()
			if err := decoder.Decode(&document); err != nil {
				t.Fatalf("it is not a workflow document: %v", err)
			}
			// The server gives a workflow its id when it is created.
			document.ID = slug
			if err := workflow.ValidateDraft(document); err != nil {
				t.Errorf("ValidateDraft() error = %v", err)
			}
			for _, step := range document.Nodes {
				if len(step.Credentials) > 0 {
					t.Errorf("%q names a credential of the server it was made on", step.Name)
				}
			}
			// Whoever copies it chooses the credentials, so what is left to find
			// is anything else that is wrong.
			for range document.Nodes {
				_, err = workflow.CompileUnpinned(document, registry)
				if !chooseCredentials(document, err) {
					break
				}
			}
			if err != nil {
				t.Errorf("CompileUnpinned() error = %v", err)
			}
			page, err := os.ReadFile("../../docs/src/content/docs/templates/" + slug + ".mdx")
			if err != nil {
				t.Fatalf("it has no page in the documentation: %v", err)
			}
			if want := `<Template slug="` + slug + `" />`; !strings.Contains(string(page), want) {
				t.Errorf("its page does not show it: %s is missing", want)
			}
		})
	}
}

var missingCredential = regexp.MustCompile(`(?:requires|needs) a (\S+) credential`)

// chooseCredentials gives each node the credential that err says it lacks, and
// reports whether there was one to give.
func chooseCredentials(document workflow.Document, err error) bool {
	var refused *workflow.ValidationErrors
	if !errors.As(err, &refused) {
		return false
	}
	chosen := false
	for _, issue := range refused.Issues {
		missing := missingCredential.FindStringSubmatch(issue.Message)
		for index := range document.Nodes {
			if missing != nil && document.Nodes[index].ID == issue.NodeID {
				document.Nodes[index].Credentials = map[string]string{missing[1]: "chosen"}
				chosen = true
			}
		}
	}
	return chosen
}

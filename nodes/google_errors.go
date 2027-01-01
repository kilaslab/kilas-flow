package nodes

import (
	"fmt"
	"net/http"
	"strings"
	"unicode"

	"github.com/kilaslab/kilas-flow/internal/googleerr"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// GoogleAPIError is a refusal from a Google API, kept apart so a caller can
// tell a missing event from a broken credential.
type GoogleAPIError = googleerr.Error

// googleStepResources are the words for a resource that its value does not say.
var googleStepResources = map[string]string{
	"fileFolder": "file or folder", "drive": "shared drive",
}

// googleStep says what a step was doing, for a node that names its API calls no
// better: "append or update" on a sheet.
func googleStep(ir workflow.IRNode, method string) string {
	if strings.HasSuffix(ir.Type, "Trigger") {
		return "the trigger's look for news"
	}
	name := func(key string) string {
		value := strings.TrimSpace(textValue(ir.Parameters[key], ""))
		if words, known := googleStepResources[value]; known && key == "resource" {
			return words
		}
		var words strings.Builder
		for index, letter := range truncateUTF8(value, 40) {
			if unicode.IsUpper(letter) && index > 0 {
				words.WriteRune(' ')
			}
			words.WriteRune(unicode.ToLower(letter))
		}
		return words.String()
	}
	operation, resource := name("operation"), name("resource")
	if operation == "" {
		operation = "write"
		if method == http.MethodGet {
			operation = "read"
		}
	}
	if resource == "" {
		return fmt.Sprintf("%q", operation)
	}
	return fmt.Sprintf("%q on a %s", operation, resource)
}

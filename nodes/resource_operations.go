package nodes

import (
	"sort"
	"strings"
	"unicode"

	"github.com/kilaslab/kilas-flow/internal/node"
)

// offeredBy marks each operation with the resources that have it, so the
// editor lists only those the chosen resource can run. The pairs are the ones
// the executor accepts. An operation every resource has carries no condition,
// and one no resource has is left out, since nothing could run it.
func offeredBy(operations map[string][]string, options []node.PropertyOption) []node.PropertyOption {
	resources := make([]string, 0, len(operations))
	for resource := range operations {
		resources = append(resources, resource)
	}
	sort.Strings(resources)
	offered := make([]node.PropertyOption, 0, len(options))
	for _, option := range options {
		var having []node.VisibilityCondition
		for _, resource := range resources {
			for _, operation := range operations[resource] {
				if operation == option.Value {
					having = append(having, node.VisibilityCondition{Key: "resource", Equals: resource})
					break
				}
			}
		}
		if len(having) == 0 {
			continue
		}
		if len(having) < len(resources) {
			option.VisibleWhen = having
		}
		offered = append(offered, option)
	}
	return offered
}

// operationLists turns an executor's set of supported pairs into the lists
// offeredBy reads.
func operationLists(supported map[string]map[string]bool) map[string][]string {
	lists := make(map[string][]string, len(supported))
	for resource, operations := range supported {
		for operation, runs := range operations {
			if runs {
				lists[resource] = append(lists[resource], operation)
			}
		}
		sort.Strings(lists[resource])
	}
	return lists
}

// plainLabel writes a service's own identifier (to_do, toRecipients) the way
// a list for a person reads it: To do, To recipients.
func plainLabel(identifier string) string {
	var words strings.Builder
	for index, letter := range identifier {
		switch {
		case letter == '_':
			words.WriteRune(' ')
		case index == 0:
			words.WriteRune(unicode.ToUpper(letter))
		case unicode.IsUpper(letter):
			words.WriteRune(' ')
			words.WriteRune(unicode.ToLower(letter))
		default:
			words.WriteRune(letter)
		}
	}
	return words.String()
}
